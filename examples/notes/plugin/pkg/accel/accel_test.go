package accel_test

import (
	"testing"

	"github.com/cybtachyon/sheidan/examples/notes/plugin/pkg/accel"
	"github.com/grafana/sobek"
)

func TestSlug(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"Hello, World!", "hello-world"},
		{"  Leading and trailing  ", "leading-and-trailing"},
		{"Already-a-slug-123", "already-a-slug-123"},
		{"Multiple   separators---here", "multiple-separators-here"},
		{"Café Notes", "café-notes"},
		{"42 Answers", "42-answers"},
		{"!!!", "note"},
		{"", "note"},
		{"   ", "note"},
		{"-dash-", "dash"},
	}
	for _, tc := range cases {
		if got := accel.Slug(tc.title); got != tc.want {
			t.Errorf("Slug(%q) = %q, want %q", tc.title, got, tc.want)
		}
		if accel.Slug(tc.title) != accel.Slug(tc.title) {
			t.Errorf("Slug(%q) is not deterministic", tc.title)
		}
	}
}

func TestRegisterBindsNoteSlug(t *testing.T) {
	vm := sobek.New()
	accel.Register(vm, nil)
	got, err := vm.RunString(`NoteSlug("Hello, World!")`)
	if err != nil {
		t.Fatalf("NoteSlug from JS: %v", err)
	}
	if got.String() != "hello-world" {
		t.Fatalf("NoteSlug from JS = %q, want %q", got.String(), "hello-world")
	}
	// The binding must not leak the Slug helper name itself.
	if _, err := vm.RunString(`Slug("x")`); err == nil {
		t.Fatal("Slug unexpectedly bound as a JS global")
	}
}
