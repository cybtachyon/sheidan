// Package sheidan assembles the runnable host: a Gin engine wired
// with the core middleware chain, bus-backed RPC routes, SSR
// routes, health, and debug-gated profiling, over an embedded or
// external NATS bus and a GORM store with the JetStream dirty
// flush consumer.
//
// Middleware order (outermost first, fixed): RequestID, Recovery,
// Logger, then routes. Recovery sits outside Logger so a panic
// unwinds through the logger without a second record: the logger
// only records after c.Next() returns normally, and Recovery
// logs the panic exactly once and answers 500. This is the draft
// AGENTS.md lesson, kept deliberately small — no sessions, CSRF,
// rate limiting, or static/i18n slots from the unfinished draft
// slices 17-21.
//
// Boot order in Start mirrors TASK-014: config (validated in New),
// db, bus, store, flush consumer, engine. New builds the bus and
// store eagerly so misconfiguration fails at construction; Start
// only starts the flush consumer goroutine. Stop cancels the
// consumer, then closes the dirty stream, the db, and the bus, in
// that order, and is idempotent.
package sheidan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/db"
	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/render"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// shutdownTimeout bounds the graceful HTTP shutdown in Run after
// the serving context is cancelled.
const shutdownTimeout = 5 * time.Second

// SSRView binds one GET path to a render.HandlerConfig.
type SSRView struct {
	// Path is the GET route, e.g. "/notes".
	Path string
	// Config is passed to render.NewHandler with the host's
	// render engine.
	Config render.HandlerConfig
}

// Route is an extra route mounted after the host's own routes.
// It is the extension point for example apps (TASK-014) that add
// JSON CRUD handlers on top of health/RPC/SSR.
type Route struct {
	// Method is an HTTP method, e.g. http.MethodGet.
	Method string
	// Path is the Gin route pattern.
	Path string
	// Handler serves the route.
	Handler gin.HandlerFunc
}

// Options configures New. Zero values select defaults derived
// from cfg and the environment; Bus and DB may be injected to
// test the host without a real NATS server or database.
type Options struct {
	// Bus is used instead of bus.NewFromConfig when non-nil.
	Bus bus.Bus
	// DB is used instead of db.Open when non-nil. Injected
	// databases are assumed already migrated; New does not
	// AutoMigrate them.
	DB *gorm.DB
	// Profiler records Sobek invocations and backs
	// /debug/sobek. Nil creates one.
	Profiler *sdk.Profiler
	// Registry gates RPC dispatch and supplies permission
	// enforcers. Nil leaves RPC ungated.
	Registry *plugin.Registry
	// Logger receives request and panic records. Nil selects
	// slog.Default().
	Logger *slog.Logger
	// Engine is the SSR render engine for Views. Required
	// when Views is non-empty.
	Engine render.Engine
	// Views are SSR routes mounted as GET Path.
	Views []SSRView
	// Routes are extra routes mounted after the host's own.
	Routes []Route
	// RPCTimeout bounds one RPC dispatch. Unset means
	// DefaultRPCTimeout.
	RPCTimeout time.Duration
	// Debug forces debug routes on when true. cfg.Debug or
	// SHEIDAN_DEBUG=1 enables them regardless; there is no
	// way to force them off here because config already
	// validated the environment.
	Debug bool
	// DebugToken guards /debug/* when non-empty. Unset means
	// SHEIDAN_DEBUG_TOKEN.
	DebugToken string
}

// Host is a wired Sheidan application: Gin engine plus the bus,
// store, and flush consumer it serves. Use New, then Start (or
// Run), and Stop when done. A Host is single-use: Start after
// Stop returns an error.
type Host struct {
	cfg       *config.Config
	engine    *gin.Engine
	bus       bus.Bus
	gdb       *gorm.DB
	repo      *db.Repository
	profiler  *sdk.Profiler
	registry  *plugin.Registry
	hostAPI   sdk.HostAPI
	debugOn   bool
	debugTok  string
	rpcTimeout time.Duration

	mu       sync.Mutex
	started  bool
	stopped  bool
	ownsBus  bool // bus created by New; injected buses stay the caller's
	ownsDB   bool // db opened by New; injected handles stay the caller's
	cancel  context.CancelFunc
	flushWg sync.WaitGroup
	stream  bus.DirtyStream
	flusher *db.Flusher
}

// New validates cfg, builds the bus and store, and returns a Host
// whose Engine is the Gin engine. Bus and DB are built eagerly;
// the flush consumer starts in Start. A nil cfg is an error.
func New(cfg *config.Config, opts Options) (*Host, error) {
	if cfg == nil {
		return nil, errors.New("sheidan: nil config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Profiler == nil {
		opts.Profiler = sdk.NewProfiler()
	}
	rpcTimeout := opts.RPCTimeout
	if rpcTimeout <= 0 {
		rpcTimeout = DefaultRPCTimeout
	}
	h := &Host{
		cfg:        cfg,
		profiler:   opts.Profiler,
		registry:   opts.Registry,
		debugTok:   opts.DebugToken,
		rpcTimeout: rpcTimeout,
	}
	if h.debugTok == "" {
		h.debugTok = os.Getenv("SHEIDAN_DEBUG_TOKEN")
	}
	h.debugOn = debugEnabled(cfg, opts.Debug)

	b := opts.Bus
	if b == nil {
		var err error
		b, err = bus.NewFromConfig(cfg, bus.Options{})
		if err != nil {
			return nil, fmt.Errorf("sheidan: build bus: %w", err)
		}
		h.ownsBus = true
	}
	h.bus = b
	h.hostAPI = bus.NewHost(b, context.Background(), opts.Profiler)
	// closeOwnedBus undoes the eager bus build on any later
	// construction failure; an injected bus stays the caller's.
	closeOwnedBus := func() {
		if h.ownsBus {
			_ = b.Close()
		}
	}

	// Build the engine before opening the db so a bad view or
	// route fails without leaving an open database behind.
	if err := h.buildEngine(opts); err != nil {
		closeOwnedBus()
		return nil, err
	}

	gdb := opts.DB
	if gdb == nil {
		var err error
		gdb, err = db.Open(cfg.DB.DSN,
			db.WithAuthToken(cfg.DB.AuthToken),
			db.WithMigrate(true),
		)
		if err != nil {
			closeOwnedBus()
			return nil, fmt.Errorf("sheidan: open db: %w", err)
		}
		h.ownsDB = true
	}
	h.gdb = gdb
	h.repo = db.NewRepository(gdb, 0)
	return h, nil
}

// buildEngine creates the Gin engine, installs the fixed
// middleware chain, and mounts health, RPC, SSR, extra, and
// (when enabled) debug routes.
func (h *Host) buildEngine(opts Options) error {
	engine := gin.New()
	_ = engine.SetTrustedProxies(nil)
	// Order is fixed and documented in the package doc:
	// request ID, recovery outside the logger, then logging.
	engine.Use(RequestID(), Recovery(opts.Logger), Logger(opts.Logger))

	engine.GET("/healthz", healthHandler)
	engine.POST("/rpc/*subject", NewRPCHandler(h.bus, h.registry, h.rpcTimeout))

	if len(opts.Views) > 0 {
		if opts.Engine == nil {
			return errors.New("sheidan: Options.Engine is required when Views is set")
		}
		for _, view := range opts.Views {
			if strings.TrimSpace(view.Path) == "" {
				return errors.New("sheidan: SSR view path must not be empty")
			}
			handler, err := render.NewHandler(opts.Engine, view.Config)
			if err != nil {
				return fmt.Errorf("sheidan: SSR view %s: %w", view.Path, err)
			}
			engine.GET(view.Path, handler)
		}
	}
	for _, route := range opts.Routes {
		if strings.TrimSpace(route.Method) == "" || strings.TrimSpace(route.Path) == "" || route.Handler == nil {
			return errors.New("sheidan: Route requires Method, Path, and Handler")
		}
		engine.Handle(route.Method, route.Path, route.Handler)
	}
	registerDebugRoutes(engine, h.debugOn, h.debugTok, h.profiler)
	h.engine = engine
	return nil
}

// Start launches the dirty flush consumer. It is a no-op success
// when the bus does not provide a JetStream dirty stream (for
// example an injected fake bus in tests); the engine and RPC
// routes work either way. Start after Stop returns an error.
func (h *Host) Start(ctx context.Context) error {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return errors.New("sheidan: host already stopped")
	}
	if h.started {
		h.mu.Unlock()
		return nil
	}
	h.started = true
	h.mu.Unlock()

	if h.repo == nil {
		return errors.New("sheidan: host has no repository")
	}
	stream, err := bus.NewDirtyStream(h.bus, bus.DirtyStreamConfig{})
	if err != nil {
		h.mu.Lock()
		h.started = false
		h.mu.Unlock()
		if errors.Is(err, bus.ErrNotDirtyStreamProvider) {
			return nil
		}
		return fmt.Errorf("sheidan: open dirty stream: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.stream = stream
	h.flusher = db.NewFlusher(stream, h.repo, db.FlusherConfig{})
	h.cancel = cancel
	h.mu.Unlock()
	h.flushWg.Add(1)
	go func() {
		defer h.flushWg.Done()
		_ = h.flusher.Run(ctx)
	}()
	return nil
}

// Stop cancels the flush consumer and closes the dirty stream,
// db, and bus, in that order. It is idempotent and safe to call
// without Start.
func (h *Host) Stop(ctx context.Context) error {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return nil
	}
	h.stopped = true
	cancel := h.cancel
	stream := h.stream
	gdb := h.gdb
	b := h.bus
	ownsDB, ownsBus := h.ownsDB, h.ownsBus
	h.mu.Unlock()
	// Stop is synchronous; ctx is accepted for symmetry with
	// Start and Run, which do bound their waits.

	if cancel != nil {
		cancel()
	}
	h.flushWg.Wait()
	if stream != nil {
		_ = stream.Close()
	}
	if gdb != nil && ownsDB {
		_ = db.Close(gdb)
	}
	if b != nil && ownsBus {
		_ = b.Close()
	}
	return nil
}

// Run starts the host and serves the engine on cfg.Addr until ctx
// is done, then shuts the HTTP server down gracefully. It returns
// nil on a clean shutdown via ctx cancellation.
func (h *Host) Run(ctx context.Context) error {
	if err := h.Start(ctx); err != nil {
		return err
	}
	srv := &http.Server{Addr: h.cfg.Addr(), Handler: h.engine}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	select {
	case err := <-errCh:
		_ = h.Stop(ctx)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		_ = h.Stop(ctx)
		return nil
	}
}

// Engine returns the Gin engine. It is safe to serve with
// http.Server directly when lifecycle is managed by hand.
func (h *Host) Engine() *gin.Engine { return h.engine }

// Config returns the validated configuration the host was built
// from.
func (h *Host) Config() *config.Config { return h.cfg }

// Bus returns the host's bus.
func (h *Host) Bus() bus.Bus { return h.bus }

// DB returns the host's GORM handle.
func (h *Host) DB() *gorm.DB { return h.gdb }

// Repository returns the ECS repository over DB.
func (h *Host) Repository() *db.Repository { return h.repo }

// Profiler returns the profiler backing /debug/sobek.
func (h *Host) Profiler() *sdk.Profiler { return h.profiler }

// Registry returns the plugin registry, or nil when none was
// supplied.
func (h *Host) Registry() *plugin.Registry { return h.registry }

// HostAPI returns the bus-backed sdk.HostAPI for accelerator
// registrations.
func (h *Host) HostAPI() sdk.HostAPI { return h.hostAPI }

// DebugEnabled reports whether /debug/* routes were registered.
func (h *Host) DebugEnabled() bool { return h.debugOn }

// ServeHTTP forwards to the engine so a Host can be used as an
// http.Handler in tests.
func (h *Host) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.engine.ServeHTTP(w, r)
}

// debugEnabled resolves the debug gate: an explicit SHEIDAN_DEBUG
// environment value wins (mirroring config's "1" convention),
// then Options.Debug, then cfg.Debug.
func debugEnabled(cfg *config.Config, force bool) bool {
	if v, ok := os.LookupEnv("SHEIDAN_DEBUG"); ok && v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes":
			return true
		case "0", "false", "no":
			return false
		}
	}
	return force || cfg.Debug
}
