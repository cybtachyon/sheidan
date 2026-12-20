// Package accel provides the Go accelerator for the notes
// plugin. It exists for exactly one computation: deriving a
// note's slug from its free-form title at creation time. The
// slug fixes the note's EntityID (urn:dc:local:notes:<slug>)
// and its server-only storage key, so it must be derived
// server-side, identically on every host, and never be
// recomputed from a title the client could edit. That is the
// one place a Go binding earns its place; every other notes
// behaviour is plain TypeScript split by the TASK-007
// transform, with no pkg/accel involvement.
package accel

import (
	"strings"
	"unicode"

	"github.com/cybtachyon/sheidan/sdk"
	"github.com/grafana/sobek"
)

// Register binds the notes accelerators into vm via vm.Set,
// in the shape plugin.Generate's registry expects: generated
// code calls accel.Register(vm, host) for this plugin. The
// host argument is unused: slug derivation needs no bus or
// context. Register binds exactly one name, NoteSlug, which
// the CreateNote system declares as its goAccel.
func Register(vm *sobek.Runtime, host sdk.HostAPI) {
	_ = host
	_ = vm.Set("NoteSlug", func(title string) string {
		return Slug(title)
	})
}

// Slug derives a deterministic, EntityID-segment-safe slug
// from a title: Unicode letters and digits are lower-cased and
// kept, every other run of runes collapses to a single '-',
// and leading/trailing hyphens are trimmed. A title with no
// letters or digits at all yields "note", so the result is
// never empty and never a "." or ".." segment. Slug is a pure
// function of its input; the same title always yields the
// same slug.
func Slug(title string) string {
	var b strings.Builder
	pendingSep := false
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingSep && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingSep = false
			b.WriteRune(unicode.ToLower(r))
		} else {
			pendingSep = true
		}
	}
	slug := b.String()
	if slug == "" {
		return "note"
	}
	return slug
}
