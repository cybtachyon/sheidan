package ecs

import (
	"errors"
	"testing"
)

func noteDescriptor() Descriptor {
	return Descriptor{
		Type:          "Note",
		SchemaVersion: 2,
		Fields: []Field{
			{Name: "title", Type: "string", Visibility: VisibilitySync, Persist: true},
			{Name: "body", Type: "string", Visibility: VisibilitySync, Persist: true},
			{Name: "tags", Type: "string[]", Visibility: VisibilitySync, Persist: true},
			{Name: "updatedAt", Type: "number", Visibility: VisibilitySync, Persist: true},
			{Name: "views", Type: "number", Visibility: VisibilitySync, Persist: false},
			{Name: "storageKey", Type: "string", Visibility: VisibilityServer},
			{Name: "editing", Type: "boolean", Visibility: VisibilityClient},
		},
	}
}

func telemetryDescriptor() Descriptor {
	return Descriptor{
		Type:          "Telemetry",
		SchemaVersion: 1,
		Fields: []Field{
			{Name: "samples", Type: "number[]", Visibility: VisibilitySync, Persist: false},
			{Name: "visible", Type: "boolean", Visibility: VisibilityClient},
		},
	}
}

func TestRegisterAndLookup(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(telemetryDescriptor()); err != nil {
		t.Fatalf("Register Telemetry: %v", err)
	}
	if err := r.Register(noteDescriptor()); err != nil {
		t.Fatalf("Register Note: %v", err)
	}
	d, ok := r.Lookup("Note")
	if !ok || d.SchemaVersion != 2 || len(d.Fields) != 7 {
		t.Fatalf("Lookup Note = %+v, ok=%v", d, ok)
	}
	if _, ok := r.Lookup("Missing"); ok {
		t.Fatal("Lookup Missing succeeded")
	}
	if got := r.Types(); len(got) != 2 || got[0] != "Note" || got[1] != "Telemetry" {
		t.Fatalf("Types() = %v, want sorted [Note Telemetry]", got)
	}
	// Mutating the returned descriptor must not corrupt the registry.
	d.Fields[0].Name = "mutated"
	if again, _ := r.Lookup("Note"); again.Fields[0].Name != "title" {
		t.Fatalf("registry descriptor mutated via Lookup result: %+v", again.Fields[0])
	}
}

func TestRegisterDuplicate(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(noteDescriptor()); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := r.Register(noteDescriptor()); !errors.Is(err, ErrDuplicateType) {
		t.Fatalf("second Register = %v, want ErrDuplicateType", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	base := noteDescriptor()
	cases := []struct {
		name string
		desc Descriptor
	}{
		{"empty type", func() Descriptor { d := base; d.Type = ""; return d }()},
		{"zero schema version", func() Descriptor { d := base; d.SchemaVersion = 0; return d }()},
		{"no fields", Descriptor{Type: "Empty", SchemaVersion: 1}},
		{"empty field name", Descriptor{Type: "Bad", SchemaVersion: 1, Fields: []Field{{Type: "string", Visibility: VisibilitySync}}}},
		{"duplicate field", Descriptor{Type: "Bad", SchemaVersion: 1, Fields: []Field{
			{Name: "x", Type: "string", Visibility: VisibilitySync},
			{Name: "x", Type: "number", Visibility: VisibilitySync},
		}}},
		{"unknown visibility", Descriptor{Type: "Bad", SchemaVersion: 1, Fields: []Field{
			{Name: "x", Type: "string", Visibility: "syncish"},
		}}},
		{"sync field without type", Descriptor{Type: "Bad", SchemaVersion: 1, Fields: []Field{
			{Name: "x", Visibility: VisibilitySync},
		}}},
		{"client field persistable", Descriptor{Type: "Bad", SchemaVersion: 1, Fields: []Field{
			{Name: "x", Type: "boolean", Visibility: VisibilityClient, Persist: true},
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewRegistry().Register(tc.desc); err == nil {
				t.Fatalf("Register(%+v) succeeded, want error", tc.desc)
			}
		})
	}
	// Server and client fields may omit a type.
	ok := Descriptor{Type: "Ok", SchemaVersion: 1, Fields: []Field{
		{Name: "secret", Visibility: VisibilityServer},
		{Name: "ui", Visibility: VisibilityClient},
	}}
	if err := NewRegistry().Register(ok); err != nil {
		t.Fatalf("Register server/client without types: %v", err)
	}
}

func TestDescriptorPersistable(t *testing.T) {
	d := noteDescriptor()
	if !d.Persistable("title") || !d.Persistable("tags") {
		t.Fatal("persistable sync fields not reported")
	}
	if d.Persistable("views") || d.Persistable("editing") || d.Persistable("missing") {
		t.Fatal("ephemeral/unknown fields reported persistable")
	}
	if !d.HasPersistableField() || telemetryDescriptor().HasPersistableField() {
		t.Fatal("HasPersistableField wrong")
	}
}
