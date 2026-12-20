package plugin_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/ticks"
)

const validYAML = `
id: smartctl
version: 1.2.0
goModule: example.com/smartctl
permissions:
  natsPublish:
    - events.hardware.degraded
    - events.hardware.>
  natsSubscribe:
    - telemetry.smartctl.>
    - telemetry.*.alerts
  execTimeoutMs: 25
systems:
  - name: IngestSmartReport
    entry: ./src/systems/ingest.ts
    goAccel: ParseAndScoreSmartJSON
    mode: onStream
    subject: "telemetry.smartctl.*.*"
  - name: Summarize
    entry: ./src/systems/summarize.ts
    mode: onDemand
`

func validManifest() plugin.Manifest {
	return plugin.Manifest{
		ID:       "smartctl",
		Version:  "1.2.0",
		GoModule: "example.com/smartctl",
		Permissions: plugin.Permissions{
			NATSPublish:   []string{"events.hardware.degraded", "events.hardware.>"},
			NATSSubscribe: []string{"telemetry.smartctl.>", "telemetry.*.alerts"},
			ExecTimeoutMs: 25,
		},
		Systems: []plugin.System{
			{Name: "IngestSmartReport", Entry: "./src/systems/ingest.ts", GoAccel: "ParseAndScoreSmartJSON", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.*.*"},
			{Name: "Summarize", Entry: "./src/systems/summarize.ts", Mode: ticks.ModeOnDemand},
		},
	}
}

func TestParseValidManifest(t *testing.T) {
	m, err := plugin.Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.ID != "smartctl" || m.Version != "1.2.0" || m.GoModule != "example.com/smartctl" {
		t.Fatalf("unexpected header: %+v", m)
	}
	if len(m.Systems) != 2 || m.Systems[0].Name != "IngestSmartReport" || m.Systems[0].Mode != ticks.ModeOnStream {
		t.Fatalf("unexpected systems: %+v", m.Systems)
	}
	if got := m.Timeout(); got != 25*time.Millisecond {
		t.Fatalf("Timeout = %v, want 25ms", got)
	}
	if got, ok := m.TimeoutForSystem("Summarize"); !ok || got != 25*time.Millisecond {
		t.Fatalf("TimeoutForSystem(Summarize) = %v, %v", got, ok)
	}
	if _, ok := m.TimeoutForSystem("Missing"); ok {
		t.Fatal("TimeoutForSystem(Missing) ok = true, want false")
	}
	if got := m.Systems[0].Policy(); got.Mode != ticks.ModeOnStream || got.Subject != "telemetry.smartctl.*.*" {
		t.Fatalf("Policy = %+v", got)
	}
}

func TestParseDefaultTimeout(t *testing.T) {
	m, err := plugin.Parse([]byte(`
id: notes
version: 0.1.0
systems:
  - name: CreateNote
    entry: ./src/systems/create.ts
    mode: onDemand
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := m.Timeout(); got != plugin.DefaultExecTimeout {
		t.Fatalf("Timeout = %v, want default %v (50ms)", got, plugin.DefaultExecTimeout)
	}
	if len(m.Permissions.NATSPublish) != 0 {
		t.Fatalf("NATSPublish = %v, want empty", m.Permissions.NATSPublish)
	}
}

func TestParseYAMLFailures(t *testing.T) {
	cases := map[string]string{
		"unknown field":      strings.Replace(validYAML, "id: smartctl", "id: smartctl\nbogus: true", 1),
		"multiple documents": validYAML + "\n---\nid: other\n",
		"bad semver":         strings.Replace(validYAML, "version: 1.2.0", "version: 1.2", 1),
		"v-prefixed semver":  strings.Replace(validYAML, "version: 1.2.0", "version: v1.2.0", 1),
		"empty document":     "",
		"malformed yaml":     "id: [unclosed\n",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := plugin.Parse([]byte(data)); err == nil {
				t.Fatal("Parse = nil error, want failure")
			}
		})
	}
}

func TestManifestValidateFailures(t *testing.T) {
	mutate := func(fn func(*plugin.Manifest)) plugin.Manifest {
		m := validManifest()
		fn(&m)
		return m
	}
	cases := map[string]plugin.Manifest{
		"empty id":              mutate(func(m *plugin.Manifest) { m.ID = "" }),
		"id with dot":           mutate(func(m *plugin.Manifest) { m.ID = "smart.cctl" }),
		"id with space":         mutate(func(m *plugin.Manifest) { m.ID = "smart ctl" }),
		"bad semver":            mutate(func(m *plugin.Manifest) { m.Version = "01.2.0" }),
		"empty version":         mutate(func(m *plugin.Manifest) { m.Version = "" }),
		"goModule url":          mutate(func(m *plugin.Manifest) { m.GoModule = "https://github.com/example" }),
		"goModule no dot":       mutate(func(m *plugin.Manifest) { m.GoModule = "smartctl" }),
		"goModule trailing":     mutate(func(m *plugin.Manifest) { m.GoModule = "example.com/smartctl/" }),
		"negative timeout":      mutate(func(m *plugin.Manifest) { m.Permissions.ExecTimeoutMs = -1 }),
		"bad publish pattern":   mutate(func(m *plugin.Manifest) { m.Permissions.NATSPublish = []string{"a.>.b"} }),
		"bad subscribe pattern": mutate(func(m *plugin.Manifest) { m.Permissions.NATSSubscribe = []string{"a..b"} }),
		"no systems":            mutate(func(m *plugin.Manifest) { m.Systems = nil }),
		"duplicate system": mutate(func(m *plugin.Manifest) {
			m.Systems = append(m.Systems, m.Systems[0])
		}),
		"duplicate goAccel": mutate(func(m *plugin.Manifest) {
			m.Systems[1].GoAccel = "ParseAndScoreSmartJSON"
		}),
		"goAccel without goModule": mutate(func(m *plugin.Manifest) { m.GoModule = "" }),
		"bad goAccel identifier":   mutate(func(m *plugin.Manifest) { m.Systems[0].GoAccel = "Parse-And-Score" }),
		"empty system name":        mutate(func(m *plugin.Manifest) { m.Systems[0].Name = "" }),
		"bad system name":          mutate(func(m *plugin.Manifest) { m.Systems[0].Name = "Ingest Report" }),
		"empty entry":              mutate(func(m *plugin.Manifest) { m.Systems[0].Entry = "" }),
		"absolute entry":           mutate(func(m *plugin.Manifest) { m.Systems[0].Entry = "/src/systems/ingest.ts" }),
		"escaping entry":           mutate(func(m *plugin.Manifest) { m.Systems[0].Entry = "../systems/ingest.ts" }),
		"unknown mode":             mutate(func(m *plugin.Manifest) { m.Systems[0].Mode = ticks.Mode("polling") }),
		"onStream no subject":      mutate(func(m *plugin.Manifest) { m.Systems[0].Subject = "" }),
		"throttled no subject": mutate(func(m *plugin.Manifest) {
			m.Systems[0].Mode = ticks.ModeThrottled
			m.Systems[0].Subject = ""
			m.Systems[0].MaxHz = 5
		}),
		"throttled no maxHz": mutate(func(m *plugin.Manifest) { m.Systems[0].Mode = ticks.ModeThrottled; m.Systems[0].MaxHz = 0 }),
		"throttled bad subject": mutate(func(m *plugin.Manifest) {
			m.Systems[0].Mode = ticks.ModeThrottled
			m.Systems[0].Subject = "a.b*"
			m.Systems[0].MaxHz = 5
		}),
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if err := m.Validate(); err == nil {
				t.Fatalf("Validate(%+v) = nil, want error", m)
			}
		})
	}
	if err := mutate(func(m *plugin.Manifest) { m.Version = "1.0.0-alpha.1+build.5" }).Validate(); err != nil {
		t.Fatalf("Validate prerelease semver = %v, want nil", err)
	}
}

func TestPermissionsAllowDeny(t *testing.T) {
	e, err := plugin.NewEnforcer(validManifest())
	if err != nil {
		t.Fatalf("NewEnforcer: %v", err)
	}
	if e.Timeout() != 25*time.Millisecond {
		t.Fatalf("Enforcer.Timeout = %v, want 25ms", e.Timeout())
	}
	publishOK := []string{"events.hardware.degraded", "events.hardware.rack04.drive1"}
	publishDenied := []string{"events.hardware", "events.other.x", "telemetry.smartctl.host1"}
	for _, s := range publishOK {
		if err := e.CheckPublish(s); err != nil {
			t.Errorf("CheckPublish(%q) = %v, want nil", s, err)
		}
		if !e.AllowPublish(s) {
			t.Errorf("AllowPublish(%q) = false, want true", s)
		}
	}
	for _, s := range publishDenied {
		err := e.CheckPublish(s)
		if err == nil {
			t.Errorf("CheckPublish(%q) = nil, want denial", s)
		} else if !errors.Is(err, plugin.ErrPermissionDenied) {
			t.Errorf("CheckPublish(%q) = %v, want ErrPermissionDenied", s, err)
		}
		var denied *plugin.DeniedError
		if !errors.As(err, &denied) || denied.Plugin != "smartctl" || denied.Action != plugin.ActionPublish || denied.Subject != s {
			t.Errorf("CheckPublish(%q) denied = %+v, want typed DeniedError", s, denied)
		}
	}
	subscribeOK := []string{
		"telemetry.smartctl.host1.drive2",
		"telemetry.smartctl.>",
		"telemetry.smartctl.host1",
		"telemetry.hardware.alerts",
		"telemetry.*.alerts",
	}
	subscribeDenied := []string{
		"telemetry.>",
		"telemetry.smartctl",
		"telemetry.*.>",
		"events.hardware.degraded",
	}
	for _, s := range subscribeOK {
		if err := e.CheckSubscribe(s); err != nil {
			t.Errorf("CheckSubscribe(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range subscribeDenied {
		err := e.CheckSubscribe(s)
		if err == nil {
			t.Errorf("CheckSubscribe(%q) = nil, want denial", s)
		} else if !errors.Is(err, plugin.ErrPermissionDenied) {
			t.Errorf("CheckSubscribe(%q) = %v, want ErrPermissionDenied", s, err)
		}
	}
	// Wildcards in a publish subject and malformed subjects are
	// rejected outright, not merely denied.
	for _, s := range []string{"events.>", "events.*.x", "a..b", ""} {
		if err := e.CheckPublish(s); err == nil {
			t.Errorf("CheckPublish(%q) = nil, want error", s)
		}
	}
	if _, err := plugin.NewEnforcer(plugin.Manifest{}); err == nil {
		t.Fatal("NewEnforcer(zero manifest) = nil error, want validation failure")
	}
}

func TestRegistry(t *testing.T) {
	notes := plugin.Manifest{
		ID: "notes", Version: "0.1.0",
		Systems: []plugin.System{{Name: "CreateNote", Entry: "./src/systems/create.ts", Mode: ticks.ModeOnDemand}},
	}
	r, err := plugin.NewRegistry(validManifest(), notes)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if got := r.IDs(); len(got) != 2 || got[0] != "notes" || got[1] != "smartctl" {
		t.Fatalf("IDs = %v, want sorted", got)
	}
	if got := r.Plugins(); len(got) != 2 || got[0].ID != "notes" {
		t.Fatalf("Plugins = %+v", got)
	}
	if _, ok := r.Get("notes"); !ok {
		t.Fatal("Get(notes) ok = false")
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("Get(missing) ok = true")
	}
	if s, ok := r.System("smartctl", "IngestSmartReport"); !ok || s.Mode != ticks.ModeOnStream {
		t.Fatalf("System = %+v, %v", s, ok)
	}
	if _, ok := r.System("smartctl", "Nope"); ok {
		t.Fatal("System missing ok = true")
	}
	if got, ok := r.Timeout("smartctl", "Summarize"); !ok || got != 25*time.Millisecond {
		t.Fatalf("Timeout = %v, %v", got, ok)
	}
	if _, ok := r.Timeout("smartctl", "Nope"); ok {
		t.Fatal("Timeout for missing system ok = true")
	}
	if e, ok := r.Enforcer("smartctl"); !ok || !e.AllowPublish("events.hardware.degraded") || e.AllowPublish("events.other") {
		t.Fatalf("Enforcer = %v, %v", e, ok)
	}
	if _, ok := r.Enforcer("missing"); ok {
		t.Fatal("Enforcer(missing) ok = true")
	}
	if _, err := plugin.NewRegistry(validManifest(), validManifest()); err == nil {
		t.Fatal("NewRegistry with duplicate ids = nil error")
	}
	if _, err := plugin.NewRegistry(plugin.Manifest{}); err == nil {
		t.Fatal("NewRegistry with invalid manifest = nil error")
	}
}

func writePlugin(t *testing.T, root, name, yaml string, dirs ...string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if yaml != "" {
		if err := os.WriteFile(filepath.Join(dir, plugin.ManifestFileName), []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCheckLayout(t *testing.T) {
	root := t.TempDir()
	dir := writePlugin(t, root, "notes", validYAML, "src/components", "src/systems", "src/ui")
	warnings, err := plugin.CheckLayout(dir)
	if err != nil {
		t.Fatalf("CheckLayout complete: %v", err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 (pkg/accel and migrations)", warnings)
	}
	// Optional dirs present: no warnings.
	dir = writePlugin(t, root, "full", validYAML, "src/components", "src/systems", "src/ui", "pkg/accel", "migrations")
	if warnings, err := plugin.CheckLayout(dir); err != nil || len(warnings) != 0 {
		t.Fatalf("CheckLayout full = %v, %v, want no warnings", warnings, err)
	}
	// Missing required dir.
	dir = writePlugin(t, root, "broken", validYAML, "src/components", "src/ui")
	if _, err := plugin.CheckLayout(dir); err == nil || !strings.Contains(err.Error(), "src/systems") {
		t.Fatalf("CheckLayout missing required = %v, want error naming src/systems", err)
	}
	// Required path present as a file.
	dir = writePlugin(t, root, "filedir", validYAML, "src/systems", "src/ui")
	if err := os.WriteFile(filepath.Join(dir, "src", "components"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.CheckLayout(dir); err == nil {
		t.Fatal("CheckLayout with file as src/components = nil error")
	}
	// Missing manifest.
	dir = writePlugin(t, root, "nomanifest", "", "src/components", "src/systems", "src/ui")
	if _, err := plugin.CheckLayout(dir); err == nil {
		t.Fatal("CheckLayout without manifest = nil error")
	}
}

func TestLoadDirWarnings(t *testing.T) {
	root := t.TempDir()
	dir := writePlugin(t, root, "notes", validYAML, "src/components", "src/systems", "src/ui")
	loaded, err := plugin.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if loaded.Manifest.ID != "smartctl" || loaded.Dir != dir || len(loaded.Warnings) != 2 {
		t.Fatalf("LoadDir = %+v", loaded)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "b-plugin", strings.Replace(validYAML, "id: smartctl", "id: bplugin", 1),
		"src/components", "src/systems", "src/ui", "pkg/accel", "migrations")
	writePlugin(t, root, "a-plugin", strings.Replace(validYAML, "id: smartctl", "id: aplugin", 1),
		"src/components", "src/systems", "src/ui", "pkg/accel", "migrations")
	// A non-plugin directory is skipped.
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	loaded, err := plugin.Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(loaded) != 2 || loaded[0].Manifest.ID != "aplugin" || loaded[1].Manifest.ID != "bplugin" {
		t.Fatalf("Scan = %+v", loaded)
	}
	// A plugin directory itself scans as one plugin.
	if loaded, err := plugin.Scan(loaded[0].Dir); err != nil || len(loaded) != 1 {
		t.Fatalf("Scan(single) = %+v, %v", loaded, err)
	}
	// Duplicate ids across the build fail.
	root2 := t.TempDir()
	writePlugin(t, root2, "one", validYAML, "src/components", "src/systems", "src/ui")
	writePlugin(t, root2, "two", validYAML, "src/components", "src/systems", "src/ui")
	if _, err := plugin.Scan(root2); err == nil {
		t.Fatal("Scan with duplicate ids = nil error")
	}
	// No plugins.
	if _, err := plugin.Scan(t.TempDir()); err == nil {
		t.Fatal("Scan of empty root = nil error")
	}
}

func TestLoadFromFile(t *testing.T) {
	root := t.TempDir()
	dir := writePlugin(t, root, "notes", validYAML, "src/components", "src/systems", "src/ui")
	m, err := plugin.Load(filepath.Join(dir, plugin.ManifestFileName))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m.ID != "smartctl" {
		t.Fatalf("Load id = %q", m.ID)
	}
	if _, err := plugin.Load(filepath.Join(root, "missing.yaml")); err == nil {
		t.Fatal("Load of missing file = nil error")
	}
}
