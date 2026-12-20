package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/entity"
	"github.com/cybtachyon/sheidan/examples/notes/app"
	"github.com/gin-gonic/gin"
)

// requireBuildDeps skips the integration test when the Node build
// toolchain is unavailable, mirroring the plugin tests.
func requireBuildDeps(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// examples/notes/app -> repo root -> internal/build.
	buildDir := filepath.Join(filepath.Dir(file), "..", "..", "..", "internal", "build")
	for _, rel := range []string{"node_modules/esbuild/package.json", "node_modules/@vue/compiler-sfc/package.json"} {
		if _, err := os.Stat(filepath.Join(buildDir, rel)); err != nil {
			t.Skip("Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
		}
	}
}

func pluginDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "plugin")
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func testConfig(t *testing.T, port int, dsn string) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Address = "127.0.0.1"
	cfg.Port = port
	cfg.DB.DSN = dsn
	if err := cfg.Validate(); err != nil {
		t.Fatalf("test config invalid: %v", err)
	}
	return &cfg
}

// runningHost is one boot of the notes app on a real port.
type runningHost struct {
	base   string
	cancel context.CancelFunc
	done   chan error
	app    *app.App
	once   sync.Once
}

func boot(t *testing.T, dsn string) *runningHost {
	t.Helper()
	port := freePort(t)
	cfg := testConfig(t, port, dsn)
	notesApp, err := app.New(cfg, app.Options{
		PluginDir: pluginDir(t),
		DistDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- notesApp.Serve(ctx) }()
	rh := &runningHost{base: fmt.Sprintf("http://127.0.0.1:%d", port), cancel: cancel, done: done, app: notesApp}
	// Whatever the test does, the embedded server must be shut
	// down before the temp JetStream store dir is cleaned up.
	t.Cleanup(func() { _ = rh.shutdown() })
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(rh.base + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return rh
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := rh.shutdown(); err != nil {
		t.Fatalf("host did not become healthy: %v", err)
	}
	t.Fatal("host did not become healthy")
	return nil
}

func (rh *runningHost) stop(t *testing.T) {
	t.Helper()
	if err := rh.shutdown(); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

// shutdown cancels the host exactly once and waits for Serve to
// return, reporting a non-nil Serve error.
func (rh *runningHost) shutdown() error {
	var err error
	rh.once.Do(func() {
		rh.cancel()
		select {
		case err = <-rh.done:
		case <-time.After(30 * time.Second):
			err = fmt.Errorf("Serve did not shut down after cancel")
		}
	})
	return err
}

func (rh *runningHost) do(t *testing.T, method, path, accept, body string) (int, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, rh.base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// waitPersisted polls the host's repository until the note row is
// durably flushed from the JetStream dirty stream.
func (rh *runningHost) waitPersisted(t *testing.T, id string) {
	t.Helper()
	parsed, err := entity.Parse(id)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := rh.app.Host().Repository().Get(parsed, "Note", 1); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("note %s was not flushed to the database within 15s", id)
}

func TestNotesHostEndToEnd(t *testing.T) {
	requireBuildDeps(t)
	gin.SetMode(gin.TestMode)
	for _, key := range []string{"SHEIDAN_MODE", "SHEIDAN_ADDRESS", "SHEIDAN_PORT", "SHEIDAN_NATS_URL", "SHEIDAN_DB", "SHEIDAN_DEBUG"} {
		t.Setenv(key, "")
	}
	dsn := "file:" + filepath.Join(t.TempDir(), "sheidan.db")
	rh := boot(t, dsn)

	// Create -> 201 with the slug-derived EntityID.
	status, body := rh.do(t, http.MethodPost, "/notes", "application/json", `{"title":"First Note","body":"hello world"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST /notes = %d, want 201: %s", status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.ID != "urn:dc:local:notes:first-note" {
		t.Fatalf("created = %s, want id urn:dc:local:notes:first-note", body)
	}
	// The same title slugifies to the same EntityID: a conflict.
	if status, _ := rh.do(t, http.MethodPost, "/notes", "application/json", `{"title":"First Note","body":"again"}`); status != http.StatusConflict {
		t.Fatalf("duplicate POST /notes = %d, want 409", status)
	}
	// List as JSON and as HTML (SSR), plus the home page.
	status, body = rh.do(t, http.MethodGet, "/notes", "application/json", "")
	if status != http.StatusOK || !strings.Contains(body, `"First Note"`) {
		t.Fatalf("GET /notes JSON = %d %s", status, body)
	}
	status, body = rh.do(t, http.MethodGet, "/notes", "text/html", "")
	if status != http.StatusOK || !strings.Contains(body, "First Note") || !strings.Contains(body, `<div id="app"`) || !strings.Contains(body, "/dist/notes/NoteList/client.js") {
		t.Fatalf("GET /notes HTML = %d, missing SSR markup or client bundle:\n%s", status, body)
	}
	if status, _ := rh.do(t, http.MethodGet, "/", "text/html", ""); status != http.StatusOK {
		t.Fatalf("GET / HTML = %d, want 200", status)
	}
	// Malformed and missing ids.
	if status, _ := rh.do(t, http.MethodGet, "/note/-bad-", "application/json", ""); status != http.StatusBadRequest {
		t.Fatalf("GET /note/-bad- = %d, want 400", status)
	}
	if status, _ := rh.do(t, http.MethodGet, "/note/no-such-note", "application/json", ""); status != http.StatusNotFound {
		t.Fatalf("GET /note/no-such-note = %d, want 404", status)
	}
	if status, _ := rh.do(t, http.MethodPost, "/notes", "application/json", `{"title":"  "}`); status != http.StatusBadRequest {
		t.Fatalf("POST empty title = %d, want 400", status)
	}
	if status, _ := rh.do(t, http.MethodPost, "/notes", "application/json", `{not json`); status != http.StatusBadRequest {
		t.Fatalf("POST malformed JSON = %d, want 400", status)
	}

	// Patch -> get (JSON and HTML).
	status, body = rh.do(t, http.MethodPatch, "/note/first-note", "application/json", `{"title":"First Note Edited"}`)
	if status != http.StatusOK || !strings.Contains(body, "First Note Edited") || !strings.Contains(body, "hello world") {
		t.Fatalf("PATCH /note/first-note = %d %s", status, body)
	}
	status, body = rh.do(t, http.MethodGet, "/note/first-note", "text/html", "")
	if status != http.StatusOK || !strings.Contains(body, "First Note Edited") {
		t.Fatalf("GET /note/first-note HTML = %d, missing edited title:\n%s", status, body)
	}

	// A second note proves restart persistence once its flush lands.
	status, body = rh.do(t, http.MethodPost, "/notes", "application/json", `{"title":"Persistent Note","body":"survives restart"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST persistent = %d, want 201: %s", status, body)
	}
	rh.waitPersisted(t, "urn:dc:local:notes:persistent-note")

	// Delete -> 204, then 404.
	if status, _ := rh.do(t, http.MethodDelete, "/note/first-note", "application/json", ""); status != http.StatusNoContent {
		t.Fatalf("DELETE /note/first-note = %d, want 204", status)
	}
	if status, _ := rh.do(t, http.MethodGet, "/note/first-note", "application/json", ""); status != http.StatusNotFound {
		t.Fatalf("GET deleted note = %d, want 404", status)
	}
	rh.stop(t)

	// Restart on the same DB: the persisted note is back, the
	// deleted one stays gone.
	rh = boot(t, dsn)
	defer rh.stop(t)
	status, body = rh.do(t, http.MethodGet, "/note/persistent-note", "application/json", "")
	if status != http.StatusOK || !strings.Contains(body, "survives restart") {
		t.Fatalf("after restart GET /note/persistent-note = %d %s", status, body)
	}
	if status, _ := rh.do(t, http.MethodGet, "/note/first-note", "application/json", ""); status != http.StatusNotFound {
		t.Fatalf("after restart GET deleted note = %d, want 404", status)
	}
	status, body = rh.do(t, http.MethodGet, "/notes", "application/json", "")
	if status != http.StatusOK || !strings.Contains(body, "Persistent Note") || strings.Contains(body, "First Note Edited") {
		t.Fatalf("after restart GET /notes = %d %s", status, body)
	}
}
