package build_test

import (
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/internal/build"
)

const validDescriptorJSON = `{
  "version": 1,
  "plugin": "notes",
  "components": [
    {
      "name": "Note",
      "schemaVersion": 2,
      "fields": [
        {"name": "title", "type": "string", "visibility": "sync", "persist": true},
        {"name": "rawInternalMemo", "type": "string", "visibility": "server", "persist": false},
        {"name": "isEditing", "type": "boolean", "visibility": "client", "persist": false}
      ],
      "methods": [
        {
          "name": "rename",
          "async": false,
          "blocks": [
            {"kind": "synced", "line": 12},
            {"kind": "server", "line": 15, "subject": "notes.Note.rename"},
            {"kind": "client", "line": 18}
          ]
        }
      ]
    }
  ]
}`

func TestParseDescriptorValid(t *testing.T) {
	d, err := build.ParseDescriptor([]byte(validDescriptorJSON))
	if err != nil {
		t.Fatalf("ParseDescriptor: %v", err)
	}
	if d.Version != 1 || d.Plugin != "notes" || len(d.Components) != 1 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	note, ok := d.Component("Note")
	if !ok || note.SchemaVersion != 2 || len(note.Fields) != 3 || len(note.Methods) != 1 {
		t.Fatalf("Component(Note) = %+v, %v", note, ok)
	}
	if note.Methods[0].Blocks[1].Subject != "notes.Note.rename" {
		t.Errorf("server block subject = %q", note.Methods[0].Blocks[1].Subject)
	}
	if _, ok := d.Component("Missing"); ok {
		t.Error("Component(Missing) should not be found")
	}
}

func TestParseDescriptorRejects(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{"version", `{"version": 2, "components": []}`, "version"},
		{"unknown field", `{"version": 1, "components": [], "surprise": true}`, "unknown field"},
		{"trailing value", `{"version": 1, "components": []} {"version": 1}`, "more than one JSON value"},
		{"duplicate component", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1}, {"name": "A", "schemaVersion": 1}]}`, "duplicate component"},
		{"schema version zero", `{"version": 1, "components": [{"name": "A", "schemaVersion": 0}]}`, "schemaVersion"},
		{"sync without type", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "fields": [{"name": "x", "visibility": "sync"}]}]}`, "requires a type"},
		{"client persist", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "fields": [{"name": "x", "type": "string", "visibility": "client", "persist": true}]}]}`, "cannot be persistable"},
		{"bad visibility", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "fields": [{"name": "x", "type": "string", "visibility": "everywhere"}]}]}`, "unknown visibility"},
		{"bad block kind", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "methods": [{"name": "m", "blocks": [{"kind": "sometimes", "line": 1}]}]}]}`, "unknown block kind"},
		{"server block without subject", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "methods": [{"name": "m", "blocks": [{"kind": "server", "line": 1}]}]}]}`, "requires an RPC subject"},
		{"synced block with subject", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "methods": [{"name": "m", "blocks": [{"kind": "synced", "line": 1, "subject": "A.m"}]}]}]}`, "must not have a subject"},
		{"block line zero", `{"version": 1, "components": [{"name": "A", "schemaVersion": 1, "methods": [{"name": "m", "blocks": [{"kind": "client", "line": 0}]}]}]}`, "line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := build.ParseDescriptor([]byte(tc.json)); err == nil {
				t.Fatal("ParseDescriptor succeeded, want error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
