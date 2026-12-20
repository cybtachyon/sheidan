package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/plugin"
)

// chdir switches the test process into dir and restores the
// previous directory at cleanup. Tests using it must not run in
// parallel.
func chdir(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNewInvalidNamesExit2(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "-x", "has space", "a:b", "ünïcode"} {
		code, _, stderr := invoke(t, "new", name)
		if code != exitUsage {
			t.Errorf("new %q = %d, want 2 (stderr %q)", name, code, stderr)
		}
	}
}

func TestNewRefusesNonEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	if err := os.MkdirAll("taken", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("taken", "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := invoke(t, "new", "taken")
	if code != exitError {
		t.Fatalf("new taken = %d, want 1 (stderr %q)", code, stderr)
	}
	if !strings.Contains(stderr, "not empty") {
		t.Errorf("stderr = %q, want refusal mentioning non-empty directory", stderr)
	}
	if got := readFile(t, filepath.Join("taken", "keep.txt")); got != "keep" {
		t.Errorf("existing file was modified: %q", got)
	}
}

func TestNewRefusesExistingFile(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	if err := os.WriteFile("plain", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := invoke(t, "new", "plain"); code != exitError {
		t.Errorf("new plain = %d, want 1", code)
	}
}

func TestNewIntoExistingEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	if err := os.MkdirAll("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, "new", "empty"); code != exitOK {
		t.Fatalf("new empty = %d, want 0 (stderr %q)", code, stderr)
	}
	if _, err := os.Stat(filepath.Join("empty", "main.go")); err != nil {
		t.Errorf("scaffold into empty dir missing main.go: %v", err)
	}
}

func TestNewScaffoldsParseableTree(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	code, stdout, stderr := invoke(t, "new", "myapp")
	if code != exitOK {
		t.Fatalf("new myapp = %d, want 0 (stdout %q, stderr %q)", code, stdout, stderr)
	}
	for _, rel := range []string{
		"go.mod",
		"sheidan.yaml",
		"main.go",
		".gitignore",
		"README.md",
		"plugins/myapp/sheidan.plugin.yaml",
		"plugins/myapp/src/systems/hello.ts",
		"plugins/myapp/src/components/.gitkeep",
		"plugins/myapp/src/ui/.gitkeep",
	} {
		if _, err := os.Stat(filepath.Join("myapp", filepath.FromSlash(rel))); err != nil {
			t.Errorf("scaffold missing %s: %v", rel, err)
		}
	}
	goMod := readFile(t, filepath.Join("myapp", "go.mod"))
	if !strings.Contains(goMod, "module example.com/myapp") {
		t.Errorf("go.mod missing module line:\n%s", goMod)
	}
	if root := sheidanCheckoutRoot(); root != "" {
		if !strings.Contains(goMod, "replace github.com/cybtachyon/sheidan => "+root) {
			t.Errorf("go.mod missing replace to %s:\n%s", root, goMod)
		}
		if strings.Contains(goMod, "\\") {
			t.Errorf("go.mod replace must use forward slashes:\n%s", goMod)
		}
	}
	mainGo := readFile(t, filepath.Join("myapp", "main.go"))
	if !strings.Contains(mainGo, "sheidan.New(cfg, sheidan.Options{})") || !strings.Contains(mainGo, `config.Load("sheidan.yaml")`) {
		t.Errorf("main.go does not boot sheidan.New from sheidan.yaml:\n%s", mainGo)
	}
	cfg, err := config.Load(filepath.Join("myapp", "sheidan.yaml"))
	if err != nil || cfg.Mode != config.ModeMonolith {
		t.Errorf("scaffolded sheidan.yaml does not load as monolith: %v", err)
	}
	loaded, err := plugin.Scan(filepath.Join("myapp", "plugins"))
	if err != nil {
		t.Fatalf("plugin.Scan scaffolded plugins: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Manifest.ID != "myapp" || len(loaded[0].Manifest.Systems) != 1 {
		t.Errorf("scaffolded plugin = %+v, want one myapp plugin with one system", loaded)
	}
	readme := readFile(t, filepath.Join("myapp", "README.md"))
	if strings.Contains(readme, "TASK-012") || strings.Contains(readme, "TASK-014") || strings.Contains(readme, "placeholder") {
		t.Errorf("scaffolded README still carries a template placeholder/handoff notice:\n%s", readme)
	}
	if !strings.Contains(readme, "examples/notes") {
		t.Errorf("scaffolded README does not point at examples/notes as the full reference:\n%s", readme)
	}
}

// TestNewScaffoldBuilds proves the scaffolded project compiles:
// `go mod tidy` then `go build ./...` in a temp project. It is
// skipped without a Go toolchain or a C compiler (the framework
// needs CGO for SQLite).
func TestNewScaffoldBuilds(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
	if _, err := exec.LookPath("gcc"); err != nil {
		if _, err := exec.LookPath("cc"); err != nil {
			t.Skip("no C compiler on PATH (CGO required)")
		}
	}
	dir := t.TempDir()
	chdir(t, dir)
	if code, _, stderr := invoke(t, "new", "myapp"); code != exitOK {
		t.Fatalf("new myapp = %d (stderr %q)", code, stderr)
	}
	proj := filepath.Join(dir, "myapp")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = proj
		cmd.Env = append(os.Environ(), "CGO_ENABLED=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v in scaffolded project: %v\n%s", args, err, out)
		}
	}
	run("mod", "tidy")
	run("build", "./...")
}
