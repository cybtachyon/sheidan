// Package main_test holds the notes plugin tests. The package is
// main_test (not notes_test) because TASK-014 added main.go to this
// directory; external test packages must be named <package>_test.
package main_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/ticks"
)

// pluginDir returns the examples/notes/plugin directory of this
// test file's own checkout.
func pluginDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "plugin")
}

func TestNotesManifestLoadsAndScans(t *testing.T) {
	dir := pluginDir(t)
	loaded, err := plugin.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir(%s): %v", dir, err)
	}
	m := loaded.Manifest
	if m.ID != "notes" || m.Version != "0.1.0" {
		t.Fatalf("manifest header = %+v, want id notes version 0.1.0", m)
	}
	// A real Go import path inside this module, not a URL: the
	// generated registry imports "<goModule>/pkg/accel".
	if m.GoModule != "github.com/cybtachyon/sheidan/examples/notes/plugin" || strings.Contains(m.GoModule, "://") {
		t.Fatalf("GoModule = %q, want the in-module notes plugin import path", m.GoModule)
	}
	if m.Timeout() != plugin.DefaultExecTimeout {
		t.Fatalf("Timeout = %v, want default %v", m.Timeout(), plugin.DefaultExecTimeout)
	}
	want := []struct {
		name    string
		entry   string
		goAccel string
	}{
		{"CreateNote", "./src/systems/create.ts", "NoteSlug"},
		{"UpdateNote", "./src/systems/update.ts", ""},
		{"DeleteNote", "./src/systems/delete.ts", ""},
	}
	if len(m.Systems) != len(want) {
		t.Fatalf("systems = %+v, want %d onDemand systems", m.Systems, len(want))
	}
	for i, w := range want {
		s := m.Systems[i]
		if s.Name != w.name || s.Entry != w.entry || s.GoAccel != w.goAccel || s.Mode != ticks.ModeOnDemand {
			t.Errorf("system[%d] = %+v, want name %s entry %s goAccel %q onDemand", i, s, w.name, w.entry, w.goAccel)
		}
	}
	// Scan from the plugin directory itself and from its parent
	// (examples/notes) must both find exactly this plugin.
	for _, root := range []string{dir, filepath.Dir(dir)} {
		loaded, err := plugin.Scan(root)
		if err != nil {
			t.Fatalf("Scan(%s): %v", root, err)
		}
		if len(loaded) != 1 || loaded[0].Manifest.ID != "notes" {
			t.Fatalf("Scan(%s) = %+v, want one notes plugin", root, loaded)
		}
	}
	// pkg/accel exists, so only the optional migrations warning
	// remains.
	if len(loaded.Warnings) != 1 || !strings.Contains(loaded.Warnings[0], "migrations") {
		t.Errorf("LoadDir warnings = %v, want only the migrations warning", loaded.Warnings)
	}
}

func requireBuildDeps(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// This test lives in examples/notes, two levels below the
	// repository root that holds internal/build.
	buildDir := filepath.Join(filepath.Dir(file), "..", "..", "internal", "build")
	if _, err := os.Stat(filepath.Join(buildDir, "node_modules", "esbuild", "package.json")); err != nil {
		t.Skip("Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
	}
	return buildDir
}

func TestNotesSystemsBuildAndSplit(t *testing.T) {
	requireBuildDeps(t)
	dir := pluginDir(t)
	for _, system := range []string{"create", "update", "delete"} {
		out := t.TempDir()
		d, err := build.Build(context.Background(), build.Options{
			Entry:  filepath.Join(dir, "src", "systems", system+".ts"),
			Plugin: "notes",
			Out:    out,
		})
		if err != nil {
			t.Fatalf("Build %s: %v", system, err)
		}
		if d.Plugin != "notes" {
			t.Fatalf("descriptor plugin = %q, want notes", d.Plugin)
		}
		note, ok := d.Component("Note")
		if !ok {
			t.Fatalf("descriptor from %s has no Note component: %+v", system, d.Components)
		}
		assertNoteDescriptor(t, note)

		client, err := os.ReadFile(filepath.Join(out, "client.js"))
		if err != nil {
			t.Fatal(err)
		}
		// @server state and host-only calls must be absent from
		// the client bundle; the RPC stub and optimistic
		// mutation tracking must be present.
		// ("notes/" is deliberately not checked: it appears in
		// the bundle's path comment; the storageKey template
		// literal is already covered by the storageKey check.)
		for _, leak := range []string{"storageKey", "noteHost", "NoteSlug"} {
			if strings.Contains(string(client), leak) {
				t.Errorf("%s client bundle leaks server-only %q:\n%s", system, leak, client)
			}
		}
		if !strings.Contains(string(client), "__sheidanRpc(") || !strings.Contains(string(client), "__sheidanTrackMutation") {
			t.Errorf("%s client bundle missing RPC stub / mutation tracking:\n%s", system, client)
		}

		server, err := os.ReadFile(filepath.Join(out, "server.js"))
		if err != nil {
			t.Fatal(err)
		}
		// Each system entry bundles the whole Note class, so the
		// server bundle always carries every method's server:
		// body, including the create-only accelerator call.
		for _, want := range []string{"storageKey", "NoteSlug", "noteHost.persist", "noteHost.remove"} {
			if !strings.Contains(string(server), want) {
				t.Errorf("%s server bundle missing %q:\n%s", system, want, server)
			}
		}
		// client: blocks are stripped from the server bundle
		// (the strip-marker comment itself is dropped by
		// esbuild, so the absence of the assignments is the
		// observable evidence).
		if strings.Contains(string(server), "isEditing = true") || strings.Contains(string(server), "isEditing = false") {
			t.Errorf("%s server bundle leaked a client: block:\n%s", system, server)
		}
	}
}

func assertNoteDescriptor(t *testing.T, note build.Component) {
	t.Helper()
	if note.SchemaVersion != 1 {
		t.Errorf("Note schemaVersion = %d, want 1", note.SchemaVersion)
	}
	wantFields := []build.Field{
		{Name: "title", Type: "string", Visibility: "sync", Persist: true},
		{Name: "body", Type: "string", Visibility: "sync", Persist: true},
		{Name: "updatedAt", Type: "string", Visibility: "sync", Persist: true},
		{Name: "storageKey", Type: "string", Visibility: "server"},
		{Name: "isEditing", Type: "boolean", Visibility: "client"},
	}
	if len(note.Fields) != len(wantFields) {
		t.Fatalf("Note fields = %+v, want %+v", note.Fields, wantFields)
	}
	for i, want := range wantFields {
		if note.Fields[i] != want {
			t.Errorf("Note field[%d] = %+v, want %+v", i, note.Fields[i], want)
		}
	}
	wantBlocks := map[string][]string{
		"create":     {"synced", "server", "client"},
		"update":     {"synced", "server", "client"},
		"remove":     {"server", "client"},
		"beginEdit":  {"client"},
		"cancelEdit": {"client"},
		"label":      {},
	}
	if len(note.Methods) != len(wantBlocks) {
		t.Fatalf("Note methods = %+v, want %d", note.Methods, len(wantBlocks))
	}
	for _, m := range note.Methods {
		want, ok := wantBlocks[m.Name]
		if !ok {
			t.Errorf("unexpected Note method %q", m.Name)
			continue
		}
		if len(m.Blocks) != len(want) {
			t.Errorf("Note.%s blocks = %+v, want kinds %v", m.Name, m.Blocks, want)
			continue
		}
		for i, kind := range want {
			if m.Blocks[i].Kind != kind {
				t.Errorf("Note.%s block[%d] kind = %q, want %q", m.Name, i, m.Blocks[i].Kind, kind)
			}
			if kind == "server" && m.Blocks[i].Subject != "notes.Note."+m.Name {
				t.Errorf("Note.%s server subject = %q, want notes.Note.%s", m.Name, m.Blocks[i].Subject, m.Name)
			}
		}
		if (m.Name == "create" || m.Name == "update" || m.Name == "remove") && !m.Async {
			t.Errorf("Note.%s async = false, want true", m.Name)
		}
	}
}

func TestNotesViewsBuildAsVueSSR(t *testing.T) {
	buildDir := requireBuildDeps(t)
	if _, err := os.Stat(filepath.Join(buildDir, "node_modules", "@vue", "compiler-sfc", "package.json")); err != nil {
		t.Skip("Vue SSR Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
	}
	dir := pluginDir(t)
	for _, view := range []struct{ file, name string }{
		{"NoteList.vue", "NoteList"},
		{"NoteDetail.vue", "NoteDetail"},
	} {
		out := t.TempDir()
		d, err := build.BuildVueSSR(context.Background(), build.VueSSROptions{
			Entry:  filepath.Join(dir, "src", "ui", view.file),
			Plugin: "notes",
			View:   view.name,
			Out:    out,
		})
		if err != nil {
			t.Fatalf("BuildVueSSR %s: %v", view.file, err)
		}
		if d.Plugin != "notes" {
			t.Errorf("%s descriptor plugin = %q, want notes", view.file, d.Plugin)
		}
		server, err := os.ReadFile(filepath.Join(out, "server.js"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(server), "__sheidanRender") || !strings.Contains(string(server), "__sheidanViews") {
			t.Errorf("%s server.js missing __sheidanRender/__sheidanViews", view.file)
		}
		client, err := os.ReadFile(filepath.Join(out, "client.js"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(client), "hydrateView") || !strings.Contains(string(client), "function mount") {
			t.Errorf("%s client.js missing hydrateView mount entry", view.file)
		}
	}
}
