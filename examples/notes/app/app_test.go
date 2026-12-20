package app

import (
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
)

func TestParseNoteID(t *testing.T) {
	cases := []struct {
		in   string
		want string // "" means error
	}{
		{"first-note", "urn:dc:local:notes:first-note"},
		{"note", "urn:dc:local:notes:note"},
		{"a1-b2", "urn:dc:local:notes:a1-b2"},
		{"urn:dc:local:notes:first-note", "urn:dc:local:notes:first-note"},
		{"", ""},
		{"-bad", ""},
		{"bad-", ""},
		{"bad--slug", ""},
		{"has space", ""},
		{"a/b", ""},
		{".", ""},
		{"..", ""},
		{"urn:dc:bad", ""},
		{"urn:dc:local:notes:", ""},
	}
	for _, tc := range cases {
		got, err := parseNoteID(tc.in)
		if tc.want == "" {
			if err == nil {
				t.Errorf("parseNoteID(%q) = %s, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseNoteID(%q) error: %v", tc.in, err)
			continue
		}
		if string(got) != tc.want {
			t.Errorf("parseNoteID(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestWantsHTML(t *testing.T) {
	cases := []struct {
		accept string
		want   bool
	}{
		{"text/html", true},
		{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", true},
		{"text/html;q=0.9", true},
		{"application/json", false},
		{"*/*", false},
		{"", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/notes", nil)
		req.Header.Set("Accept", tc.accept)
		if got := wantsHTML(&gin.Context{Request: req}); got != tc.want {
			t.Errorf("wantsHTML(Accept: %q) = %v, want %v", tc.accept, got, tc.want)
		}
	}
}

func TestAdaptServerBundle(t *testing.T) {
	src := `import {
  SheidanComponent,
  makeEntityIdForPlugin
} from "@sheidan/core";
var Note = class extends SheidanComponent {};
async function CreateNote(note, title, body) { return note; }
export {
  CreateNote,
  Note
};
`
	adapted, err := adaptServerBundle([]byte(src))
	if err != nil {
		t.Fatalf("adaptServerBundle: %v", err)
	}
	if strings.Contains(adapted, "@sheidan/core") || strings.Contains(adapted, "import ") || strings.Contains(adapted, "export ") {
		t.Errorf("adapted bundle still references ESM syntax:\n%s", adapted)
	}
	for _, want := range []string{
		"class SheidanComponent", "function makeEntityIdForPlugin",
		"globalThis.CreateNote = CreateNote;", "globalThis.Note = Note;",
	} {
		if !strings.Contains(adapted, want) {
			t.Errorf("adapted bundle missing %q:\n%s", want, adapted)
		}
	}
	// An unknown import is an error, not a silent drop.
	if _, err := adaptServerBundle([]byte("import x from \"other\";\nexport { x };\n")); err == nil {
		t.Error("adaptServerBundle with foreign import = nil error")
	}
	// No export list is an error.
	if _, err := adaptServerBundle([]byte("var x = 1;\n")); err == nil {
		t.Error("adaptServerBundle without exports = nil error")
	}
}

func TestECSDescriptorFromBuild(t *testing.T) {
	d := &build.Descriptor{
		Version: build.DescriptorVersion,
		Plugin:  "notes",
		Components: []build.Component{{
			Name:          "Note",
			SchemaVersion: 1,
			Fields: []build.Field{
				{Name: "title", Type: "string", Visibility: "sync", Persist: true},
				{Name: "storageKey", Type: "string", Visibility: "server"},
				{Name: "isEditing", Type: "boolean", Visibility: "client"},
			},
		}},
	}
	got, err := ecsDescriptorFromBuild(d, "Note")
	if err != nil {
		t.Fatalf("ecsDescriptorFromBuild: %v", err)
	}
	if got.Type != "Note" || got.SchemaVersion != 1 || len(got.Fields) != 3 {
		t.Fatalf("descriptor = %+v", got)
	}
	if got.Fields[0].Visibility != "sync" || !got.Fields[0].Persist {
		t.Errorf("title field = %+v, want sync+persist", got.Fields[0])
	}
	if got.Fields[1].Visibility != "server" || got.Fields[2].Visibility != "client" {
		t.Errorf("visibilities = %+v", got.Fields)
	}
	if _, err := ecsDescriptorFromBuild(d, "Missing"); err == nil {
		t.Error("ecsDescriptorFromBuild with unknown component = nil error")
	}
}

func TestNoteJSONFromInstance(t *testing.T) {
	id, err := entity.NewForPlugin("notes", "local", "my-note")
	if err != nil {
		t.Fatal(err)
	}
	inst := ecs.Instance{
		Entity: id,
		Type:   "Note",
		Payload: map[string]any{
			"title": "T", "body": "B", "updatedAt": "2026-01-01T00:00:00Z",
			"storageKey": "notes/my-note", // @server: must not surface
		},
	}
	got := noteJSONFromInstance(inst)
	if got.ID != id || got.Title != "T" || got.Body != "B" || got.UpdatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("noteJSONFromInstance = %+v", got)
	}
}
