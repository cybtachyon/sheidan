package plugin_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/ticks"
)

func fixtureManifests() []plugin.Manifest {
	return []plugin.Manifest{
		{
			ID: "smartctl", Version: "1.2.0", GoModule: "example.com/smartctl",
			Permissions: plugin.Permissions{
				NATSPublish:   []string{"events.hardware.>", "events.hardware.degraded"},
				NATSSubscribe: []string{"telemetry.smartctl.>"},
				ExecTimeoutMs: 25,
			},
			Systems: []plugin.System{
				{Name: "Summarize", Entry: "./src/systems/summarize.ts", Mode: ticks.ModeOnDemand},
				{Name: "IngestSmartReport", Entry: "./src/systems/ingest.ts", GoAccel: "ParseAndScoreSmartJSON", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.*.*"},
			},
		},
		{
			ID: "notes", Version: "0.1.0",
			Systems: []plugin.System{
				{Name: "CreateNote", Entry: "./src/systems/create.ts", Mode: ticks.ModeOnDemand},
				{Name: "IndexNotes", Entry: "./src/systems/index.ts", Mode: ticks.ModeThrottled, Subject: "notes.>", MaxHz: 10},
			},
		},
	}
}

func generate(t *testing.T, manifests []plugin.Manifest) string {
	t.Helper()
	var buf bytes.Buffer
	if err := plugin.Generate(&buf, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return buf.String()
}

func TestGenerateDeterministicAndSorted(t *testing.T) {
	first := generate(t, fixtureManifests())
	second := generate(t, fixtureManifests())
	if first != second {
		t.Fatal("Generate run twice differs")
	}
	// Input order (plugins, systems, permission patterns) must not
	// affect output.
	shuffled := fixtureManifests()
	shuffled[0], shuffled[1] = shuffled[1], shuffled[0]
	shuffled[0].Systems[0], shuffled[0].Systems[1] = shuffled[0].Systems[1], shuffled[0].Systems[0]
	if got := generate(t, shuffled); got != first {
		t.Fatal("Generate with shuffled input differs; output must be sorted")
	}
	// Sorted: notes before smartctl, CreateNote before IndexNotes.
	if strings.Index(first, `ID: "notes"`) > strings.Index(first, `ID: "smartctl"`) {
		t.Error("plugins not sorted by id")
	}
	if strings.Index(first, `Name: "CreateNote"`) > strings.Index(first, `Name: "IndexNotes"`) {
		t.Error("systems not sorted by name")
	}
	if !strings.Contains(first, "package plugins") || !strings.Contains(first, "func Registry() (*plugin.Registry, error)") {
		t.Error("generated file missing package or Registry constructor")
	}
	// The accel plugin contributes one Register call; the TS-only
	// notes plugin contributes none.
	if !strings.Contains(first, `accel_smartctl "example.com/smartctl/pkg/accel"`) {
		t.Error("generated file missing accel import")
	}
	if !strings.Contains(first, "accel_smartctl.Register(vm, host)") {
		t.Error("generated Register missing accel call")
	}
	if strings.Count(first, ".Register(vm, host)") != 1 {
		t.Errorf("generated Register calls = %d, want 1", strings.Count(first, ".Register(vm, host)"))
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "registry_gen.go", first, parser.AllErrors); err != nil {
		t.Fatalf("generated code does not parse: %v", err)
	}
}

func TestGenerateWithoutAccelerators(t *testing.T) {
	got := generate(t, fixtureManifests()[1:])
	if strings.Contains(got, "sobek") || strings.Contains(got, "func Register") {
		t.Errorf("TS-only generation should omit sobek/Register:\n%s", got)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "registry_gen.go", got, parser.AllErrors); err != nil {
		t.Fatalf("generated code does not parse: %v", err)
	}
}

func TestGenerateRejectsInvalidAndDuplicates(t *testing.T) {
	if err := plugin.Generate(ioDiscard{}, []plugin.Manifest{{}}); err == nil {
		t.Fatal("Generate invalid manifest = nil error")
	}
	m := fixtureManifests()
	if err := plugin.Generate(ioDiscard{}, []plugin.Manifest{m[0], m[0]}); err == nil {
		t.Fatal("Generate duplicate ids = nil error")
	}
	if err := plugin.Generate(ioDiscard{}, nil); err != nil {
		t.Fatalf("Generate empty set = %v, want nil (empty registry)", err)
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestBuildAndGenerateToFile(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "smartctl", validYAML, "src/components", "src/systems", "src/ui")
	out := filepath.Join(root, "internal", "plugins", "registry_gen.go")
	if err := plugin.Build(root, out); err != nil {
		t.Fatalf("Build: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"smartctl"`) || !strings.Contains(string(data), "IngestSmartReport") {
		t.Fatalf("generated file missing plugin:\n%s", data)
	}
	// Re-running Build produces byte-identical output.
	if err := plugin.Build(root, out); err != nil {
		t.Fatalf("Build again: %v", err)
	}
	again, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, again) {
		t.Fatal("Build run twice differs")
	}
}

// TestGeneratedCodeCompiles builds the generated registry in a
// throwaway module against a stub plugin accel package, proving
// the emitted imports and Register signature match the real
// sdk.HostAPI / sobek surface.
func TestGeneratedCodeCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
	manifests := []plugin.Manifest{{
		ID: "stubplugin", Version: "1.0.0", GoModule: "example.com/stubplugin",
		Permissions: plugin.Permissions{NATSSubscribe: []string{"stub.>"}},
		Systems: []plugin.System{
			{Name: "RunStub", Entry: "./src/systems/run.ts", GoAccel: "StubAccel", Mode: ticks.ModeOnStream, Subject: "stub.>"},
		},
	}}
	generated := generate(t, manifests)

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), ".."))

	mod := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(mod, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/stubplugin\n\ngo 1.27.5\n\nrequire github.com/cybtachyon/sheidan v0.0.0\n\nreplace github.com/cybtachyon/sheidan => "+repoRoot+"\n")
	write("pkg/accel/accel.go", `package accel

import (
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/grafana/sobek"
)

// Register binds the stub accelerator, in the architecture shape.
func Register(vm *sobek.Runtime, host sdk.HostAPI) {
	_ = host
	_ = vm.Set("StubAccel", func() int { return 42 })
}
`)
	write("plugins/registry_gen.go", generated)

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = mod
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
	}
	run("mod", "tidy")
	run("build", "./...")
}
