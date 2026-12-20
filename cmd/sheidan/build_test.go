package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bundleCall records one fake bundler invocation.
type bundleCall struct {
	node, entry, pluginID, out string
}

// withFakeBundler replaces bundleFunc with a recorder and restores
// it at cleanup.
func withFakeBundler(t *testing.T, fail error) *[]bundleCall {
	t.Helper()
	var calls []bundleCall
	prev := bundleFunc
	bundleFunc = func(_ context.Context, node, entry, pluginID, out string) error {
		calls = append(calls, bundleCall{node: node, entry: entry, pluginID: pluginID, out: out})
		return fail
	}
	t.Cleanup(func() { bundleFunc = prev })
	return &calls
}

const demoManifest = `
id: demo
version: 0.1.0
permissions:
  natsSubscribe:
    - demo.>
systems:
  - name: Hello
    entry: ./src/systems/hello.ts
    mode: onDemand
  - name: Watch
    entry: ./src/systems/watch.ts
    mode: onStream
    subject: "demo.>"
`

// writeDemoProject creates a project fixture with one valid plugin
// and returns its root.
func writeDemoProject(t *testing.T) string {
	t.Helper()
	proj := t.TempDir()
	pluginDir := filepath.Join(proj, "plugins", "demo")
	for _, d := range []string{"src/components", "src/systems", "src/ui"} {
		if err := os.MkdirAll(filepath.Join(pluginDir, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "sheidan.plugin.yaml"), []byte(demoManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"hello.ts", "watch.ts"} {
		if err := os.WriteFile(filepath.Join(pluginDir, "src", "systems", entry), []byte("// fixture\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return proj
}

func TestBuildFixtureGeneratesRegistryAndBundles(t *testing.T) {
	proj := writeDemoProject(t)
	calls := withFakeBundler(t, nil)
	code, stdout, stderr := invoke(t, "build", proj)
	if code != exitOK {
		t.Fatalf("build = %d, want 0 (stdout %q, stderr %q)", code, stdout, stderr)
	}
	registry := filepath.Join(proj, "internal", "plugins", "registry_gen.go")
	data := readFile(t, registry)
	if !strings.Contains(data, `"demo"`) || !strings.Contains(data, `"Hello"`) || !strings.Contains(data, `"Watch"`) {
		t.Errorf("registry_gen.go missing demo systems:\n%s", data)
	}
	if len(*calls) != 2 {
		t.Fatalf("bundler calls = %v, want 2 (one per system)", *calls)
	}
	for _, c := range *calls {
		if c.pluginID != "demo" {
			t.Errorf("bundle call pluginID = %q, want demo", c.pluginID)
		}
		switch filepath.Base(c.entry) {
		case "hello.ts":
			if !strings.HasSuffix(c.out, filepath.Join("dist", "demo", "Hello")) {
				t.Errorf("hello.ts bundle out = %q, want .../dist/demo/Hello", c.out)
			}
		case "watch.ts":
			if !strings.HasSuffix(c.out, filepath.Join("dist", "demo", "Watch")) {
				t.Errorf("watch.ts bundle out = %q, want .../dist/demo/Watch", c.out)
			}
		default:
			t.Errorf("unexpected bundle entry %q", c.entry)
		}
	}
}

func TestBuildDistFlag(t *testing.T) {
	proj := writeDemoProject(t)
	calls := withFakeBundler(t, nil)
	if code, _, stderr := invoke(t, "build", "-dist", "bundles", proj); code != exitOK {
		t.Fatalf("build -dist = %d (stderr %q)", code, stderr)
	}
	for _, c := range *calls {
		if !strings.Contains(filepath.ToSlash(c.out), "/bundles/demo/") {
			t.Errorf("bundle out %q does not use -dist bundles", c.out)
		}
	}
}

func TestBuildMissingPluginsDir(t *testing.T) {
	code, _, stderr := invoke(t, "build", t.TempDir())
	if code != exitError {
		t.Fatalf("build without plugins = %d, want 1", code)
	}
	if !strings.Contains(stderr, "no plugins directory") {
		t.Errorf("stderr = %q, want 'no plugins directory'", stderr)
	}
}

func TestBuildBundleFailureKeepsRegistry(t *testing.T) {
	proj := writeDemoProject(t)
	withFakeBundler(t, errors.New("node boom"))
	code, _, stderr := invoke(t, "build", proj)
	if code != exitError {
		t.Fatalf("build with failing bundler = %d, want 1", code)
	}
	if !strings.Contains(stderr, "node boom") {
		t.Errorf("stderr = %q, want bundler error", stderr)
	}
	// Codegen runs before bundling, so the registry is still written.
	if _, err := os.Stat(filepath.Join(proj, "internal", "plugins", "registry_gen.go")); err != nil {
		t.Errorf("registry missing after bundle failure: %v", err)
	}
}
