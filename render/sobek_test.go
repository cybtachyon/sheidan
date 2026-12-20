package render_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/cybtachyon/sheidan/render"
)

// fixtureBundle builds the fixture view's server.js with the
// real Node toolchain, the same way a host build would. It
// skips (rather than fails) when Node or the build deps are
// missing, mirroring internal/build's end-to-end test.
func fixtureBundle(t *testing.T) []byte {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// render/ is at the repo root, next to internal/build.
	buildDir := filepath.Join(filepath.Dir(thisFile), "..", "internal", "build")
	if _, err := os.Stat(filepath.Join(buildDir, "node_modules", "@vue", "compiler-sfc", "package.json")); err != nil {
		t.Skip("Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
	}
	out := t.TempDir()
	if _, err := build.BuildVueSSR(context.Background(), build.VueSSROptions{
		Entry:  filepath.Join(buildDir, "testdata", "vue", "fixture.vue"),
		Plugin: "fixture",
		View:   "fixture",
		Out:    out,
	}); err != nil {
		t.Fatalf("BuildVueSSR fixture: %v", err)
	}
	bundle, err := os.ReadFile(filepath.Join(out, "server.js"))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestNewSobekEngineRequiresBundle(t *testing.T) {
	if _, err := render.NewSobekEngine(render.SobekOptions{}); err == nil {
		t.Fatal("empty bundle = nil error")
	}
	if _, err := render.NewSobekEngine(render.SobekOptions{Bundle: []byte("not javascript")}); err == nil {
		t.Fatal("invalid bundle = nil error, want Setup load failure")
	}
}

func TestSobekEngineRendersFixture(t *testing.T) {
	engine, err := render.NewSobekEngine(render.SobekOptions{Bundle: fixtureBundle(t), PoolSize: 2})
	if err != nil {
		t.Fatalf("NewSobekEngine: %v", err)
	}
	result, err := engine.Render(context.Background(), render.Request{
		View: render.View{Name: "fixture", Plugin: "fixture", Scope: "main", Component: "FixtureItem"},
		State: render.InitialState{
			mustEntity(t, "urn:dc:iad1:fixture:item-1"): {
				"title":     "Hello <b>",
				"body":      "World & friends",
				"secret":    "do-not-leak",
				"localOnly": true,
			},
			mustEntity(t, "urn:dc:iad1:fixture:item-2"): {
				"title": "Second",
				"body":  "note",
			},
		},
		Descriptor: fixtureDescriptor(),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(result.HTML, "<h2>Hello &lt;b&gt;</h2>") {
		t.Errorf("HTML missing escaped first title:\n%s", result.HTML)
	}
	if !strings.Contains(result.HTML, "<p>World &amp; friends</p>") {
		t.Errorf("HTML missing escaped first body:\n%s", result.HTML)
	}
	if !strings.Contains(result.HTML, "<h2>Second</h2>") {
		t.Errorf("HTML missing second title:\n%s", result.HTML)
	}
	if strings.Contains(result.HTML, "do-not-leak") || strings.Contains(result.HTML, "localOnly") {
		t.Errorf("HTML leaked non-@sync state:\n%s", result.HTML)
	}
	if !strings.Contains(result.CSS, ".fixture[data-v-") {
		t.Errorf("CSS missing scoped fixture rule: %q", result.CSS)
	}
	// The payload is what the client hydrates from: only @sync
	// fields, safely escaped.
	if strings.Contains(result.Payload, "do-not-leak") || strings.Contains(result.Payload, "secret") || strings.Contains(result.Payload, "localOnly") {
		t.Errorf("payload leaked non-@sync state: %s", result.Payload)
	}
	if strings.Contains(result.Payload, "<b>") {
		t.Errorf("payload contains unescaped HTML: %s", result.Payload)
	}
	var payload map[string]map[string]any
	if err := json.Unmarshal([]byte(result.Payload), &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if payload["urn:dc:iad1:fixture:item-1"]["title"] != "Hello <b>" {
		t.Fatalf("payload title = %v, want original value after escape decoding", payload["urn:dc:iad1:fixture:item-1"]["title"])
	}
	if len(payload["urn:dc:iad1:fixture:item-1"]) != 2 {
		t.Fatalf("payload entry = %#v, want only title and body", payload["urn:dc:iad1:fixture:item-1"])
	}

	// A second render on the same engine must not see the first
	// render's state: the pool hands out fresh runtimes.
	again, err := engine.Render(context.Background(), render.Request{
		View: render.View{Name: "fixture", Component: "FixtureItem"},
		State: render.InitialState{
			mustEntity(t, "urn:dc:iad1:fixture:item-3"): {"title": "Fresh", "body": "checkout"},
		},
		Descriptor: fixtureDescriptor(),
	})
	if err != nil {
		t.Fatalf("second Render: %v", err)
	}
	if strings.Contains(again.HTML, "Hello") || !strings.Contains(again.HTML, "<h2>Fresh</h2>") {
		t.Errorf("second render leaked first render's state:\n%s", again.HTML)
	}
}

func TestSobekEngineUnknownView(t *testing.T) {
	engine, err := render.NewSobekEngine(render.SobekOptions{Bundle: fixtureBundle(t)})
	if err != nil {
		t.Fatalf("NewSobekEngine: %v", err)
	}
	_, err = engine.Render(context.Background(), render.Request{
		View:  render.View{Name: "missing"},
		State: render.InitialState{},
	})
	if err == nil || !strings.Contains(err.Error(), "unknown view") {
		t.Fatalf("unknown view error = %v, want 'unknown view'", err)
	}
}

func TestSobekEngineTimeout(t *testing.T) {
	// A bundle whose render never returns: the pool's interrupt
	// must surface as ErrRenderTimeout instead of hanging.
	bundle := []byte(`
		globalThis.__sheidanRender = async () => { while (true) {} };
	`)
	engine, err := render.NewSobekEngine(render.SobekOptions{Bundle: bundle, Timeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewSobekEngine: %v", err)
	}
	start := time.Now()
	_, err = engine.Render(context.Background(), render.Request{
		View:  render.View{Name: "fixture"},
		State: render.InitialState{},
	})
	if !errors.Is(err, render.ErrRenderTimeout) {
		t.Fatalf("spinning render error = %v, want ErrRenderTimeout", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("spinning render took %v; interrupt did not fire", time.Since(start))
	}
}
