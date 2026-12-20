package bus_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/config"
	natsserver "github.com/nats-io/nats-server/v2/server"
)

// testMonolith starts an embedded bus backed by a temp JetStream
// store and registers its cleanup with t.
func testMonolith(t *testing.T) *bus.NATSBus {
	t.Helper()
	b, err := bus.NewMonolith(bus.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewMonolith: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// waitFor fails the test unless fn returns true within timeout.
func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestMonolithIsEmbedded(t *testing.T) {
	if !testMonolith(t).IsEmbedded() {
		t.Fatal("monolith bus IsEmbedded = false, want true")
	}
}

func TestMonolithPubSubRoundTrip(t *testing.T) {
	b := testMonolith(t)

	received := make(chan string, 4)
	sub, err := b.Subscribe("events.hardware.>", func(subject, _ string, payload []byte) error {
		received <- subject + "|" + string(payload)
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	if err := b.Publish("events.hardware.degraded", []byte("WD-1")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	select {
	case got := <-received:
		if got != "events.hardware.degraded|WD-1" {
			t.Fatalf("received %q, want events.hardware.degraded|WD-1", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message received")
	}

	// A non-matching subject must not be delivered.
	if err := b.Publish("telemetry.smartctl.host1.disk0", []byte("x")); err != nil {
		t.Fatalf("Publish non-matching: %v", err)
	}
	select {
	case got := <-received:
		t.Fatalf("unexpected delivery %q", got)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestMonolithWildcardSingleToken(t *testing.T) {
	b := testMonolith(t)
	received := make(chan string, 4)
	sub, err := b.Subscribe("telemetry.smartctl.*", func(subject, _ string, _ []byte) error {
		received <- subject
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	_ = b.Publish("telemetry.smartctl.host1", nil)
	select {
	case got := <-received:
		if got != "telemetry.smartctl.host1" {
			t.Fatalf("received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message received")
	}
	// * matches exactly one token, not two.
	_ = b.Publish("telemetry.smartctl.host1.disk0", nil)
	select {
	case got := <-received:
		t.Fatalf("single-token wildcard delivered %q", got)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestMonolithRequestReply(t *testing.T) {
	b := testMonolith(t)
	sub, err := b.Subscribe("rpc.echo", func(_ string, reply string, payload []byte) error {
		if reply == "" {
			return errors.New("no reply subject")
		}
		return b.Publish(reply, append([]byte("echo:"), payload...))
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := b.Request(ctx, "rpc.echo", []byte("hi"))
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if string(got) != "echo:hi" {
		t.Fatalf("Request = %q, want %q", got, "echo:hi")
	}
}

func TestRequestNoResponderErrors(t *testing.T) {
	b := testMonolith(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := b.Request(ctx, "rpc.nobody", nil); err == nil {
		t.Fatal("Request with no responder = nil error")
	}
}

func TestPublishAfterCloseErrors(t *testing.T) {
	b := testMonolith(t)
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v, want idempotent nil", err)
	}
	if err := b.Publish("events.x", nil); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("Publish after Close = %v, want ErrClosed", err)
	}
	if _, err := b.Subscribe("events.x", func(string, string, []byte) error { return nil }); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("Subscribe after Close = %v, want ErrClosed", err)
	}
}

func TestSubscribeValidation(t *testing.T) {
	b := testMonolith(t)
	if _, err := b.Subscribe("", func(string, string, []byte) error { return nil }); err == nil {
		t.Fatal("empty subject = nil error")
	}
	if _, err := b.Subscribe("events.x", nil); err == nil {
		t.Fatal("nil handler = nil error")
	}
	if err := b.Publish("", nil); err == nil {
		t.Fatal("publish empty subject = nil error")
	}
}

func TestHandlerErrorCounted(t *testing.T) {
	b := testMonolith(t)
	sub, err := b.Subscribe("events.err", func(string, string, []byte) error {
		return errors.New("boom")
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	_ = b.Publish("events.err", nil)
	waitFor(t, 3*time.Second, "delivery error count", func() bool {
		return b.DeliveryErrors() >= 1
	})
}

func TestNewFromConfigMonolith(t *testing.T) {
	cfg := config.Default()
	b, err := bus.NewFromConfig(&cfg, bus.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewFromConfig monolith: %v", err)
	}
	defer func() { _ = b.Close() }()
	if !b.IsEmbedded() {
		t.Fatal("NewFromConfig monolith IsEmbedded = false")
	}
	received := make(chan []byte, 1)
	sub, err := b.Subscribe("ping", func(_ string, _ string, payload []byte) error {
		received <- payload
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if err := b.Publish("ping", []byte("pong")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	select {
	case got := <-received:
		if string(got) != "pong" {
			t.Fatalf("received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message received")
	}
}

func TestNewFromConfigDistributedUnreachable(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeDistributed
	cfg.NATS.URL = "nats://127.0.0.1:1" // port 1: nothing listens
	cfg.Roles = config.Roles{Gateway: true}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	_, err := bus.NewFromConfig(&cfg, bus.Options{ReconnectWait: 10 * time.Millisecond, MaxReconnects: 1})
	if err == nil {
		t.Fatal("NewFromConfig unreachable distributed = nil error")
	}
}

func TestNewExternalValidation(t *testing.T) {
	for _, raw := range []string{"", "http://127.0.0.1:4222", "nats://"} {
		if _, err := bus.NewExternal(raw, bus.Options{}); err == nil {
			t.Errorf("NewExternal(%q) = nil error, want validation error", raw)
		}
	}
	if _, err := bus.NewExternal("nats://127.0.0.1:1", bus.Options{MaxReconnects: 1, ReconnectWait: 10 * time.Millisecond}); err == nil {
		t.Fatal("NewExternal unreachable = nil error")
	}
}

func TestNewExternalAgainstListeningServer(t *testing.T) {
	srv := natsserver.New(&natsserver.Options{
		ServerName: "external-test",
		Host:       "127.0.0.1",
		Port:       -1,
		NoLog:      true,
		NoSigs:     true,
	})
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("external test server did not become ready")
	}
	defer srv.Shutdown()

	b, err := bus.NewExternal(srv.ClientURL(), bus.Options{})
	if err != nil {
		t.Fatalf("NewExternal: %v", err)
	}
	defer func() { _ = b.Close() }()
	if b.IsEmbedded() {
		t.Fatal("external bus IsEmbedded = true, want false")
	}
	received := make(chan []byte, 1)
	sub, err := b.Subscribe("ext.ping", func(_ string, _ string, payload []byte) error {
		received <- payload
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if err := b.Publish("ext.ping", []byte("hello")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	select {
	case got := <-received:
		if string(got) != "hello" {
			t.Fatalf("received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message received from external server")
	}
}
