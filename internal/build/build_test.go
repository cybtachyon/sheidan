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

func TestBuildMissingEntry(t *testing.T) {
	_, err := build.Build(context.Background(), build.Options{Entry: filepath.Join(t.TempDir(), "nope.ts"), Out: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("Build missing entry error = %v, want 'does not exist'", err)
	}
}

func TestBuildEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "esbuild", "package.json")); err != nil {
		t.Skip("Node dependencies not installed in internal/build (run pnpm install --dir internal/build)")
	}
	out := t.TempDir()
	d, err := build.Build(context.Background(), build.Options{
		Entry:  filepath.Join(dir, "testdata", "note.ts"),
		Plugin: "notes",
		Out:    out,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	note, ok := d.Component("Note")
	if !ok || note.SchemaVersion != 2 || len(note.Fields) != 5 || len(note.Methods) != 3 {
		t.Fatalf("descriptor Note = %+v, %v", note, ok)
	}
	client, err := os.ReadFile(filepath.Join(out, "client.js"))
	if err != nil {
		t.Fatal(err)
	}
	server, err := os.ReadFile(filepath.Join(out, "server.js"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(client), "rawInternalMemo") || strings.Contains(string(client), "auditLog.record") {
		t.Errorf("client bundle leaks server-only code:\n%s", client)
	}
	if !strings.Contains(string(client), `__sheidanRpc("notes.Note.rename"`) || !strings.Contains(string(client), "__sheidanTrackMutation") {
		t.Errorf("client bundle missing RPC stub / mutation tracking:\n%s", client)
	}
	if !strings.Contains(string(server), "auditLog.record") || strings.Contains(string(server), "this.isEditing = false") {
		t.Errorf("server bundle wrong: server: body missing or client: body leaked:\n%s", server)
	}
	raw, err := os.ReadFile(filepath.Join(out, "descriptor.json"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := build.ParseDescriptor(raw)
	if err != nil {
		t.Fatalf("re-parse descriptor.json: %v", err)
	}
	if again.Plugin != "notes" {
		t.Errorf("descriptor.json plugin = %q", again.Plugin)
	}
}
