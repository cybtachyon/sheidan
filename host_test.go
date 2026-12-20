package sheidan_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan"
	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/render"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/gin-gonic/gin"
)

// testConfig returns a monolith config rooted in a temp dir, so
// the embedded bus and the file: db never touch the repo tree.
func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.DB.DSN = "file:" + filepath.Join(t.TempDir(), "sheidan.db")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("test config invalid: %v", err)
	}
	return &cfg
}

func newTestHost(t *testing.T, cfg *config.Config, opts sheidan.Options) *sheidan.Host {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if opts.Logger == nil {
		var buf bytes.Buffer
		opts.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	}
	h, err := sheidan.New(cfg, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = h.Stop(context.Background()) })
	return h
}

func serve(t *testing.T, h *sheidan.Host, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	h := newTestHost(t, testConfig(t), sheidan.Options{})
	if err := h.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	rec := serve(t, h, http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["status"] != "ok" {
		t.Fatalf("body = %s, want {\"status\":\"ok\"}", rec.Body.String())
	}
}

func TestDebugRoutesAbsentByDefault(t *testing.T) {
	h := newTestHost(t, testConfig(t), sheidan.Options{})
	if h.DebugEnabled() {
		t.Fatal("DebugEnabled = true, want false by default")
	}
	for _, path := range []string{"/debug/pprof/heap", "/debug/pprof/", "/debug/sobek"} {
		rec := serve(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, rec.Code)
		}
	}
}

func TestDebugRoutesPresentWhenEnabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.Debug = true
	profiler := sdk.NewProfiler()
	profiler.Record("Echo", time.Millisecond, nil)
	h := newTestHost(t, cfg, sheidan.Options{Profiler: profiler})
	if !h.DebugEnabled() {
		t.Fatal("DebugEnabled = false, want true")
	}
	rec := serve(t, h, http.MethodGet, "/debug/pprof/heap", "")
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("heap status = %d, body len = %d, want 200 with content", rec.Code, rec.Body.Len())
	}
	rec = serve(t, h, http.MethodGet, "/debug/pprof/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("pprof index status = %d, want 200", rec.Code)
	}
	rec = serve(t, h, http.MethodGet, "/debug/pprof/bogus", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bogus profile status = %d, want 404", rec.Code)
	}
	rec = serve(t, h, http.MethodGet, "/debug/sobek", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sobek status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"name":"Echo"`) {
		t.Fatalf("sobek snapshot missing recorded system:\n%s", rec.Body.String())
	}
}

func TestDebugTokenGate(t *testing.T) {
	cfg := testConfig(t)
	cfg.Debug = true
	h := newTestHost(t, cfg, sheidan.Options{DebugToken: "sekrit"})

	for _, tc := range []struct {
		name   string
		header string
		want   int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"wrong token", "Bearer wrong", http.StatusUnauthorized},
		{"right token", "Bearer sekrit", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/debug/pprof/heap", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("heap status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
	req := httptest.NewRequest(http.MethodGet, "/debug/sobek", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sobek without token status = %d, want 401", rec.Code)
	}
}

func TestDebugEnabledFromEnv(t *testing.T) {
	t.Setenv("SHEIDAN_DEBUG", "1")
	h := newTestHost(t, testConfig(t), sheidan.Options{})
	if !h.DebugEnabled() {
		t.Fatal("SHEIDAN_DEBUG=1 did not enable debug routes")
	}
	t.Setenv("SHEIDAN_DEBUG", "0")
	cfg := testConfig(t)
	cfg.Debug = true
	h2 := newTestHost(t, cfg, sheidan.Options{})
	if h2.DebugEnabled() {
		t.Fatal("SHEIDAN_DEBUG=0 should override cfg.Debug")
	}
}

// fakeEngine is a minimal render.Engine for SSR route tests.
type fakeEngine struct{}

func (fakeEngine) Render(_ context.Context, _ render.Request) (*render.Result, error) {
	return &render.Result{HTML: "<p>hello</p>", Payload: "{}"}, nil
}

func TestSSRRouteDelegatesToRenderHandler(t *testing.T) {
	h := newTestHost(t, testConfig(t), sheidan.Options{
		Engine: fakeEngine{},
		Views: []sheidan.SSRView{{
			Path: "/notes",
			Config: render.HandlerConfig{
				View: render.View{Name: "NoteList", MountSelector: "#app"},
				State: func(context.Context) (render.InitialState, error) {
					return render.InitialState{}, nil
				},
			},
		}},
	})
	rec := serve(t, h, http.MethodGet, "/notes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `<div id="app"><p>hello</p></div>`) {
		t.Fatalf("SSR document missing rendered markup:\n%s", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", rec.Header().Get("Content-Type"))
	}
}

func TestSSRViewRequiresEngine(t *testing.T) {
	_, err := sheidan.New(testConfig(t), sheidan.Options{
		Views: []sheidan.SSRView{{Path: "/notes", Config: render.HandlerConfig{}}},
	})
	if err == nil {
		t.Fatal("New with Views but no Engine = nil error")
	}
}

func TestMonolithBootWithStubPlugin(t *testing.T) {
	cfg := testConfig(t)
	h := newTestHost(t, cfg, sheidan.Options{
		Registry: mustRegistry(t, stubManifest),
	})
	// Stub responder: echo the payload back on the reply subject.
	sub, err := h.Bus().Subscribe("stub.Echo.say", func(_ string, reply string, payload []byte) error {
		if reply == "" {
			return context.Canceled
		}
		return h.Bus().Publish(reply, append([]byte("echo:"), payload...))
	})
	if err != nil {
		t.Fatalf("Subscribe responder: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	if err := h.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := h.Start(context.Background()); err != nil {
		t.Fatalf("second Start should be a no-op: %v", err)
	}
	rec := serve(t, h, http.MethodPost, "/rpc/stub.Echo.say", "hello")
	if rec.Code != http.StatusOK || rec.Body.String() != "echo:hello" {
		t.Fatalf("RPC status = %d body = %q, want 200 echo:hello", rec.Code, rec.Body.String())
	}
	if rec := serve(t, h, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", rec.Code)
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop should be idempotent: %v", err)
	}
	if err := h.Start(context.Background()); err == nil {
		t.Fatal("Start after Stop = nil error")
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	if _, err := sheidan.New(nil, sheidan.Options{}); err == nil {
		t.Fatal("New(nil) = nil error")
	}
	cfg := config.Default()
	cfg.Mode = "bogus"
	if _, err := sheidan.New(&cfg, sheidan.Options{}); err == nil {
		t.Fatal("New with bad mode = nil error")
	}
}
