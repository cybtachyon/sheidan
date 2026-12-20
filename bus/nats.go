package bus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cybtachyon/sheidan/config"
	natsserver "github.com/nats-io/nats-server/v2/server"
	nats "github.com/nats-io/nats.go"
)

// embeddedServerTimeout bounds both readiness and connection flush
// for the in-process server in NewMonolith.
const embeddedServerTimeout = 5 * time.Second

// DefaultClientName is the name embedded and external connections
// present to the server when Options.Name is unset.
const DefaultClientName = "sheidan"

// DefaultReconnectWait is the delay between reconnect attempts for
// external connections when Options.ReconnectWait is unset.
const DefaultReconnectWait = 200 * time.Millisecond

// DefaultPingInterval is how often external connections ping the
// server when Options.PingInterval is unset.
const DefaultPingInterval = 30 * time.Second

// Options configures a NATSBus. Zero values select defaults; see
// each field.
type Options struct {
	// Name is the client name sent on CONNECT. Unset means
	// DefaultClientName.
	Name string
	// DataDir is the JetStream file-store directory for the embedded
	// monolith server. Unset means a temporary directory that is
	// removed on Close; NewFromConfig derives one from the file:
	// DB DSN when this is unset. It is ignored in distributed mode,
	// where the external cluster owns storage.
	DataDir string
	// ReconnectWait is the delay between reconnect attempts for
	// external connections. Unset means DefaultReconnectWait.
	// Embedded connections never reconnect: the server is in-process.
	ReconnectWait time.Duration
	// MaxReconnects caps reconnect attempts for external connections.
	// Unset (0) means unlimited, matching nats.MaxReconnects(-1).
	// A negative value also means unlimited; a positive value caps.
	MaxReconnects int
	// PingInterval is how often external connections ping the server.
	// Unset means DefaultPingInterval.
	PingInterval time.Duration
}

// NATSBus is a Bus backed by a single *nats.Conn, either to an
// embedded server (monolith) or an external cluster (distributed).
// It is safe for concurrent use.
type NATSBus struct {
	mu           sync.Mutex
	nc           *nats.Conn
	server       *natsserver.Server // nil in distributed mode
	ownedDataDir string             // temp store dir to remove on Close; "" when caller-owned
	closed       bool
	deliveryErrs atomic.Int64
}

// NewMonolith starts an embedded nats-server with DontListen: true and
// JetStream enabled, then connects to it in-process via
// nats.InProcessServer. DontListen means the server opens no TCP
// listener at all; clients reach it only through InProcessConn, which
// is exactly the monolith topology. The JetStream store is a file
// store under Options.DataDir (a removed-on-Close temp directory when
// unset). The returned bus owns the server: Close shuts both down.
func NewMonolith(opts Options) (*NATSBus, error) {
	dataDir, owned, err := resolveDataDir(opts.DataDir)
	if err != nil {
		return nil, err
	}
	name := clientName(opts)
	srv := natsserver.New(&natsserver.Options{
		ServerName: "sheidan",
		Host:       "127.0.0.1",
		Port:       -1,
		DontListen: true,
		JetStream:  true,
		StoreDir:   dataDir,
		NoLog:      true,
		NoSigs:     true,
	})
	srv.Start()
	if !srv.ReadyForConnections(embeddedServerTimeout) {
		srv.Shutdown()
		cleanupOwnedDir(owned, dataDir)
		return nil, errors.New("bus: embedded nats-server did not become ready")
	}
	nc, err := nats.Connect("", nats.InProcessServer(srv), nats.Name(name), nats.NoReconnect())
	if err != nil {
		srv.Shutdown()
		cleanupOwnedDir(owned, dataDir)
		return nil, fmt.Errorf("bus: connect to embedded nats-server: %w", err)
	}
	if err := nc.FlushTimeout(embeddedServerTimeout); err != nil {
		nc.Close()
		srv.Shutdown()
		cleanupOwnedDir(owned, dataDir)
		return nil, fmt.Errorf("bus: flush embedded connection: %w", err)
	}
	return &NATSBus{nc: nc, server: srv, ownedDataDir: owned}, nil
}

// NewExternal connects to the external NATS cluster at url
// (distributed mode). Reconnects are enabled; see Options. The
// connection does not configure JetStream: DirtyStream creation
// against a server without JetStream fails with the server's error.
func NewExternal(url string, opts Options) (*NATSBus, error) {
	if err := validateExternalURL(url); err != nil {
		return nil, err
	}
	name := clientName(opts)
	reconnectWait := opts.ReconnectWait
	if reconnectWait <= 0 {
		reconnectWait = DefaultReconnectWait
	}
	pingInterval := opts.PingInterval
	if pingInterval <= 0 {
		pingInterval = DefaultPingInterval
	}
	maxReconnects := opts.MaxReconnects
	if maxReconnects == 0 {
		maxReconnects = -1 // unlimited
	}
	nc, err := nats.Connect(url,
		nats.Name(name),
		nats.MaxReconnects(maxReconnects),
		nats.ReconnectWait(reconnectWait),
		nats.PingInterval(pingInterval),
	)
	if err != nil {
		return nil, fmt.Errorf("bus: connect to %s: %w", url, err)
	}
	return &NATSBus{nc: nc}, nil
}

// NewFromConfig builds a bus from a validated config: embedded in
// monolith mode, external at cfg.NATS.URL in distributed mode. In
// monolith mode an unset Options.DataDir is derived from the file:
// DB DSN (its parent directory), falling back to a temporary
// directory when the DSN is remote or has no directory part.
func NewFromConfig(cfg *config.Config, opts Options) (*NATSBus, error) {
	if cfg == nil {
		return nil, errors.New("bus: nil config")
	}
	switch {
	case cfg.IsMonolith():
		if opts.DataDir == "" {
			if dir, ok := dataDirFromDSN(cfg.DB.DSN); ok {
				opts.DataDir = dir
			}
		}
		return NewMonolith(opts)
	case cfg.IsDistributed():
		return NewExternal(cfg.NATS.URL, opts)
	default:
		return nil, fmt.Errorf("bus: unknown mode %q", cfg.Mode)
	}
}

// Publish delivers payload to subject on the core NATS subject space.
func (b *NATSBus) Publish(subject string, payload []byte) error {
	if strings.TrimSpace(subject) == "" {
		return errors.New("bus: publish subject must not be empty")
	}
	nc, err := b.conn()
	if err != nil {
		return err
	}
	if err := nc.Publish(subject, payload); err != nil {
		return fmt.Errorf("bus: publish %q: %w", subject, err)
	}
	return nil
}

// Subscribe registers handler for subject, which may contain NATS
// wildcards (* and >).
func (b *NATSBus) Subscribe(subject string, handler Handler) (Subscription, error) {
	if strings.TrimSpace(subject) == "" {
		return nil, errors.New("bus: subscribe subject must not be empty")
	}
	if handler == nil {
		return nil, errors.New("bus: subscribe handler must not be nil")
	}
	nc, err := b.conn()
	if err != nil {
		return nil, err
	}
	sub, err := nc.Subscribe(subject, func(msg *nats.Msg) {
		if herr := handler(msg.Subject, msg.Reply, msg.Data); herr != nil {
			b.deliveryErrs.Add(1)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("bus: subscribe %q: %w", subject, err)
	}
	return &subscription{sub: sub}, nil
}

// Request publishes payload to subject and waits for a reply until
// ctx is done.
func (b *NATSBus) Request(ctx context.Context, subject string, payload []byte) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("bus: request context must not be nil")
	}
	if strings.TrimSpace(subject) == "" {
		return nil, errors.New("bus: request subject must not be empty")
	}
	nc, err := b.conn()
	if err != nil {
		return nil, err
	}
	msg, err := nc.RequestWithContext(ctx, subject, payload)
	if err != nil {
		return nil, fmt.Errorf("bus: request %q: %w", subject, err)
	}
	return msg.Data, nil
}

// Close shuts the connection and, in monolith mode, the embedded
// server, then removes a temp store directory this bus created.
// Close is idempotent.
func (b *NATSBus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	nc, srv, owned := b.nc, b.server, b.ownedDataDir
	b.mu.Unlock()

	if nc != nil {
		nc.Close()
	}
	if srv != nil {
		srv.Shutdown()
		srv.WaitForShutdown()
	}
	if owned != "" {
		_ = os.RemoveAll(owned)
	}
	return nil
}

// IsEmbedded reports whether this bus is backed by an embedded
// server (monolith mode).
func (b *NATSBus) IsEmbedded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.server != nil
}

// DeliveryErrors reports how many handler invocations returned an
// error since the bus was created. Core NATS delivery has no
// acknowledgement channel, so handler errors are counted here rather
// than returned to the publisher.
func (b *NATSBus) DeliveryErrors() int64 { return b.deliveryErrs.Load() }

// conn returns the live connection, or ErrClosed after Close.
func (b *NATSBus) conn() (*nats.Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if !b.nc.IsConnected() {
		return nil, fmt.Errorf("bus: nats connection is not connected (%s)", b.nc.Status())
	}
	return b.nc, nil
}

func resolveDataDir(dir string) (string, string, error) {
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", "", fmt.Errorf("bus: create JetStream store dir %s: %w", dir, err)
		}
		return dir, "", nil
	}
	tmp, err := os.MkdirTemp("", "sheidan-jetstream-*")
	if err != nil {
		return "", "", fmt.Errorf("bus: create temp JetStream store dir: %w", err)
	}
	return tmp, tmp, nil
}

func cleanupOwnedDir(owned, dir string) {
	if owned != "" {
		_ = os.RemoveAll(dir)
	}
}

// dataDirFromDSN returns the parent directory of a file: DSN, e.g.
// "file:./data/sheidan.db" -> "./data". It reports false for remote
// DSNs and for file: DSNs with no directory part.
func dataDirFromDSN(dsn string) (string, bool) {
	if !strings.HasPrefix(dsn, "file:") {
		return "", false
	}
	dir := filepath.Dir(filepath.FromSlash(strings.TrimPrefix(dsn, "file:")))
	if dir == "." || dir == string(filepath.Separator) || dir == "" {
		return "", false
	}
	return dir, true
}

func validateExternalURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("bus: external nats url must not be empty")
	}
	if err := config.NATSURLProblem(raw); err != nil {
		return fmt.Errorf("bus: nats url %q: %w", raw, err)
	}
	return nil
}

// clientName returns opts.Name, or DefaultClientName when unset.
func clientName(opts Options) string {
	if opts.Name == "" {
		return DefaultClientName
	}
	return opts.Name
}

// subscription wraps a *nats.Subscription with an idempotent
// Unsubscribe.
type subscription struct {
	once sync.Once
	sub  *nats.Subscription
	err  error
}

// Unsubscribe stops delivery of future messages. It is safe to call
// more than once; only the first call reaches the server.
func (s *subscription) Unsubscribe() error {
	s.once.Do(func() { s.err = s.sub.Unsubscribe() })
	return s.err
}
