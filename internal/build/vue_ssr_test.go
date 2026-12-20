package build_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/internal/build"
)

func TestBuildVueSSRMissingEntry(t *testing.T) {
	_, err := build.BuildVueSSR(context.Background(), build.VueSSROptions{Entry: filepath.Join(t.TempDir(), "nope.vue"), Out: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("BuildVueSSR missing entry error = %v, want 'does not exist'", err)
	}
}

func TestBuildVueSSRNonVueEntry(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	_, err := build.BuildVueSSR(context.Background(), build.VueSSROptions{Entry: filepath.Join(dir, "testdata", "note.ts"), Out: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "not a .vue file") {
		t.Fatalf("BuildVueSSR non-vue entry error = %v, want 'not a .vue file'", err)
	}
}

func TestBuildVueSSREndToEnd(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "@vue", "compiler-sfc", "package.json")); err != nil {
		t.Skip("Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
	}
	out := t.TempDir()
	d, err := build.BuildVueSSR(context.Background(), build.VueSSROptions{
		Entry:  filepath.Join(dir, "testdata", "vue", "fixture.vue"),
		Plugin: "fixture",
		View:   "fixture",
		Out:    out,
	})
	if err != nil {
		t.Fatalf("BuildVueSSR: %v", err)
	}
	if d.Plugin != "fixture" {
		t.Fatalf("descriptor plugin = %q, want fixture", d.Plugin)
	}
	server, err := os.ReadFile(filepath.Join(out, "server.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(server), "__sheidanRender") || !strings.Contains(string(server), "__sheidanViews") {
		t.Errorf("server.js missing __sheidanRender/__sheidanViews registration")
	}
	client, err := os.ReadFile(filepath.Join(out, "client.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(client), "hydrateView") || !strings.Contains(string(client), "function mount") {
		t.Errorf("client.js missing hydrateView mount entry")
	}
}
