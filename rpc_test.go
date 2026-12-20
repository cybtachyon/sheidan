package sheidan_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan"
	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/gin-gonic/gin"
	nats "github.com/nats-io/nats.go"
)

// fakeBus implements bus.Bus with a programmable Request.
type fakeBus struct {
	request func(ctx context.Context, subject string, payload []byte) ([]byte, error)
	closed  bool
}

func (f *fakeBus) Publish(string, []byte) error { return nil }

func (f *fakeBus) Subscribe(string, bus.Handler) (bus.Subscription, error) {
	return fakeSubscription{}, nil
}

func (f *fakeBus) Request(ctx context.Context, subject string, payload []byte) ([]byte, error) {
	return f.request(ctx, subject, payload)
}

func (f *fakeBus) Close() error { f.closed = true; return nil }

type fakeSubscription struct{}

func (fakeSubscription) Unsubscribe() error { return nil }

func rpcEngine(b bus.Bus, registry *plugin.Registry, timeout time.Duration) *gin.Engine {
	engine := gin.New()
	engine.POST("/rpc/*subject", sheidan.NewRPCHandler(b, registry, timeout))
	return engine
}

func doRPC(t *testing.T, engine *gin.Engine, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	engine.ServeHTTP(rec, req)
	return rec
}

func mustRegistry(t *testing.T, yaml string) *plugin.Registry {
	t.Helper()
	m, err := plugin.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("plugin.Parse: %v", err)
	}
	reg, err := plugin.NewRegistry(*m)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg
}

const stubManifest = `id: stub
version: 1.0.0
permissions:
  natsSubscribe: ["stub.>"]
systems:
  - name: Echo
    entry: ./src/systems/echo.ts
    mode: onDemand
`

func TestRPCSuccessTextReply(t *testing.T) {
	var gotSubject string
	var gotPayload string
	b := &fakeBus{request: func(_ context.Context, subject string, payload []byte) ([]byte, error) {
		gotSubject, gotPayload = subject, string(payload)
		return []byte("echo:hi"), nil
	}}
	rec := doRPC(t, rpcEngine(b, mustRegistry(t, stubManifest), time.Second), "/rpc/stub.Echo.say", "hi")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "echo:hi" {
		t.Fatalf("body = %q, want echo:hi", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", ct)
	}
	if gotSubject != "stub.Echo.say" || gotPayload != "hi" {
		t.Fatalf("dispatch = %q %q, want stub.Echo.say hi", gotSubject, gotPayload)
	}
}

func TestRPCSuccessJSONReply(t *testing.T) {
	b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) {
		return []byte(`{"ok":true}`), nil
	}}
	rec := doRPC(t, rpcEngine(b, nil, time.Second), "/rpc/Note.rename", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	if rec.Body.String() != `{"ok":true}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestRPCEmptyReplyIs204(t *testing.T) {
	b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) { return nil, nil }}
	rec := doRPC(t, rpcEngine(b, nil, time.Second), "/rpc/Note.touch", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
}

func TestRPCTimeoutMapsTo504(t *testing.T) {
	b := &fakeBus{request: func(ctx context.Context, _ string, _ []byte) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	rec := doRPC(t, rpcEngine(b, nil, 50*time.Millisecond), "/rpc/Note.slow", "x")
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504: %s", rec.Code, rec.Body.String())
	}
}

func TestRPCErrorMappings(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"sdk timeout", &sdk.TimeoutError{Name: "Echo", Timeout: time.Millisecond}, http.StatusGatewayTimeout},
		{"nats timeout", nats.ErrTimeout, http.StatusGatewayTimeout},
		{"no responders", nats.ErrNoResponders, http.StatusGatewayTimeout},
		{"deadline", context.DeadlineExceeded, http.StatusGatewayTimeout},
		{"closed bus", bus.ErrClosed, http.StatusServiceUnavailable},
		{"other dispatch failure", errors.New("boom"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err
			b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) {
				return nil, err
			}}
			rec := doRPC(t, rpcEngine(b, nil, time.Second), "/rpc/Note.x", "")
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestRPCPermissionDenied(t *testing.T) {
	called := false
	b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) {
		called = true
		return nil, nil
	}}
	reg := mustRegistry(t, `id: stub
version: 1.0.0
permissions:
  natsSubscribe: ["stub.Echo.>"]
systems:
  - name: Echo
    entry: ./src/systems/echo.ts
    mode: onDemand
`)
	rec := doRPC(t, rpcEngine(b, reg, time.Second), "/rpc/stub.Other.x", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("denied RPC was dispatched to the bus")
	}
	// A subject inside the allowlist still dispatches.
	rec = doRPC(t, rpcEngine(b, reg, time.Second), "/rpc/stub.Echo.say", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("allowed status = %d, want 204", rec.Code)
	}
}

func TestRPCUnknownPluginIs403(t *testing.T) {
	b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) {
		t.Fatal("unknown plugin RPC was dispatched")
		return nil, nil
	}}
	rec := doRPC(t, rpcEngine(b, mustRegistry(t, stubManifest), time.Second), "/rpc/nope.X.y", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestRPCInvalidSubjectIs400(t *testing.T) {
	b := &fakeBus{request: func(context.Context, string, []byte) ([]byte, error) {
		t.Fatal("invalid subject was dispatched")
		return nil, nil
	}}
	for _, path := range []string{"/rpc/onlyone", "/rpc/stub.*.x", "/rpc/stub..x", "/rpc/"} {
		rec := doRPC(t, rpcEngine(b, nil, time.Second), path, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", path, rec.Code)
		}
	}
}

func TestRPCHandlerRequiresBus(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewRPCHandler(nil, ...) did not panic")
		}
	}()
	_ = sheidan.NewRPCHandler(nil, nil, 0)
}
