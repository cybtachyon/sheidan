package ecs

import (
	"errors"
	"sync"
	"testing"

	"github.com/cybtachyon/sheidan/entity"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore()
	if err := s.Register(noteDescriptor()); err != nil {
		t.Fatalf("Register Note: %v", err)
	}
	if err := s.Register(telemetryDescriptor()); err != nil {
		t.Fatalf("Register Telemetry: %v", err)
	}
	return s
}

func noteID(t *testing.T, name string) entity.EntityID {
	t.Helper()
	id, err := entity.NewForPlugin("notes", "iad1", name)
	if err != nil {
		t.Fatalf("NewForPlugin: %v", err)
	}
	return id
}

func TestCRUD(t *testing.T) {
	s := newTestStore(t)
	id := noteID(t, "note-1")

	if err := s.Create(id, "Note", map[string]any{"title": "hello", "updatedAt": 42}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Create(id, "Note", map[string]any{"title": "again"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate Create = %v, want ErrExists", err)
	}
	got, err := s.Get(id, "Note")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Entity != id || got.Type != "Note" || got.SchemaVersion != 2 {
		t.Fatalf("Get = %+v", got)
	}
	if got.Payload["title"] != "hello" {
		t.Fatalf("Payload title = %v", got.Payload["title"])
	}
	if got.Payload["updatedAt"] != float64(42) {
		t.Fatalf("Payload updatedAt = %T %v, want float64(42)", got.Payload["updatedAt"], got.Payload["updatedAt"])
	}

	// Update merges: title changes, updatedAt survives.
	if err := s.Update(id, "Note", map[string]any{"title": "edited"}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, err = s.Get(id, "Note")
	if err != nil {
		t.Fatalf("Get after Update: %v", err)
	}
	if got.Payload["title"] != "edited" || got.Payload["updatedAt"] != float64(42) {
		t.Fatalf("merged Payload = %v", got.Payload)
	}

	if err := s.Delete(id, "Note"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(id, "Note"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(id, "Note"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete = %v, want ErrNotFound", err)
	}
	if err := s.Update(id, "Note", map[string]any{"title": "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update missing = %v, want ErrNotFound", err)
	}
}

func TestStoreValidation(t *testing.T) {
	s := newTestStore(t)
	id := noteID(t, "note-1")

	if err := s.Create("not-a-urn", "Note", nil); err == nil {
		t.Fatal("Create with invalid EntityID succeeded")
	}
	if err := s.Create(id, "Unregistered", nil); !errors.Is(err, ErrUnknownType) {
		t.Fatalf("Create unregistered = %v, want ErrUnknownType", err)
	}
	if _, err := s.Get(id, "Unregistered"); !errors.Is(err, ErrUnknownType) {
		t.Fatalf("Get unregistered = %v, want ErrUnknownType", err)
	}
	if err := s.Create(id, "Note", map[string]any{"nope": 1}); err == nil {
		t.Fatal("Create with unknown field succeeded")
	}
	if err := s.Create(id, "Note", map[string]any{"title": func() {}}); err == nil {
		t.Fatal("Create with non-JSON value succeeded")
	}
}

func TestDirtyOnlyPersistableFields(t *testing.T) {
	s := newTestStore(t)
	id := noteID(t, "note-1")

	// Ephemeral-only create (persist:false sync + client) stays clean.
	if err := s.Create(id, "Note", map[string]any{"views": 3, "editing": true}); err != nil {
		t.Fatalf("Create ephemeral: %v", err)
	}
	if s.DirtyCount() != 0 {
		t.Fatalf("DirtyCount after ephemeral Create = %d, want 0", s.DirtyCount())
	}
	// Persistable write marks dirty with a full snapshot.
	if err := s.Update(id, "Note", map[string]any{"title": "persisted"}); err != nil {
		t.Fatalf("Update persistable: %v", err)
	}
	if s.DirtyCount() != 1 {
		t.Fatalf("DirtyCount = %d, want 1", s.DirtyCount())
	}
	// Ephemeral-only update adds nothing.
	if err := s.Update(id, "Note", map[string]any{"views": 4}); err != nil {
		t.Fatalf("Update ephemeral: %v", err)
	}
	if s.DirtyCount() != 1 {
		t.Fatalf("DirtyCount after ephemeral Update = %d, want 1", s.DirtyCount())
	}

	pending := s.DrainDirty()
	if len(pending) != 1 {
		t.Fatalf("DrainDirty len = %d, want 1", len(pending))
	}
	rec := pending[0]
	if rec.Entity != id || rec.Type != "Note" || rec.SchemaVersion != 2 || rec.Deleted {
		t.Fatalf("dirty record = %+v", rec)
	}
	if rec.Payload["title"] != "persisted" || rec.Payload["views"] != float64(3) {
		t.Fatalf("dirty snapshot = %v", rec.Payload)
	}
	if s.DirtyCount() != 0 || s.DrainDirty() != nil {
		t.Fatal("second DrainDirty should be empty/nil")
	}
}

func TestDirtySnapshotIsolation(t *testing.T) {
	s := newTestStore(t)
	id := noteID(t, "note-1")
	payload := map[string]any{"title": "original", "tags": []any{"a", "b"}}
	if err := s.Create(id, "Note", payload); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Mutating the caller's map and nested slice must not leak in.
	payload["title"] = "mutated"
	payload["tags"].([]any)[0] = "mutated"
	got, err := s.Get(id, "Note")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Payload["title"] != "original" || got.Payload["tags"].([]any)[0] != "a" {
		t.Fatalf("stored payload leaked caller mutation: %v", got.Payload)
	}
	// Mutating a returned copy must not corrupt the store.
	got.Payload["title"] = "mutated-again"
	got.Payload["tags"].([]any)[0] = "mutated-again"
	again, err := s.Get(id, "Note")
	if err != nil {
		t.Fatalf("Get again: %v", err)
	}
	if again.Payload["title"] != "original" || again.Payload["tags"].([]any)[0] != "a" {
		t.Fatalf("stored payload corrupted via returned copy: %v", again.Payload)
	}
	// The dirty snapshot is independent of later writes.
	if err := s.Update(id, "Note", map[string]any{"title": "second"}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	pending := s.DrainDirty()
	if len(pending) != 2 || pending[0].Payload["title"] != "original" || pending[1].Payload["title"] != "second" {
		t.Fatalf("dirty snapshots = %v", pending)
	}
}

func TestDirtyDeleteTombstone(t *testing.T) {
	s := newTestStore(t)
	id := noteID(t, "note-1")
	other := noteID(t, "note-2")
	if err := s.Create(id, "Note", map[string]any{"title": "x"}); err != nil {
		t.Fatalf("Create Note: %v", err)
	}
	if err := s.Create(other, "Telemetry", map[string]any{"samples": []any{1, 2}}); err != nil {
		t.Fatalf("Create Telemetry: %v", err)
	}
	_ = s.DrainDirty()

	if err := s.Delete(other, "Telemetry"); err != nil {
		t.Fatalf("Delete Telemetry: %v", err)
	}
	if s.DirtyCount() != 0 {
		t.Fatalf("ephemeral Delete dirtied store: %d", s.DirtyCount())
	}
	if err := s.Delete(id, "Note"); err != nil {
		t.Fatalf("Delete Note: %v", err)
	}
	pending := s.DrainDirty()
	if len(pending) != 1 || !pending[0].Deleted || pending[0].Payload != nil || pending[0].Type != "Note" {
		t.Fatalf("delete dirty = %+v, want single tombstone", pending)
	}
}

func TestListByTypeAndPlugin(t *testing.T) {
	s := newTestStore(t)
	a := noteID(t, "note-b")
	b := noteID(t, "note-a")
	c, err := entity.NewForPlugin("metrics", "iad1", "m-1")
	if err != nil {
		t.Fatalf("NewForPlugin metrics: %v", err)
	}
	for _, tc := range []struct {
		id, typ string
		payload map[string]any
	}{
		{a.String(), "Note", map[string]any{"title": "b"}},
		{b.String(), "Note", map[string]any{"title": "a"}},
		{c.String(), "Telemetry", map[string]any{"samples": []any{1}}},
	} {
		if err := s.Create(entity.EntityID(tc.id), tc.typ, tc.payload); err != nil {
			t.Fatalf("Create %s %s: %v", tc.id, tc.typ, err)
		}
	}
	notes := s.ListByType("Note")
	if len(notes) != 2 || notes[0].Entity != b || notes[1].Entity != a {
		t.Fatalf("ListByType Note = %v, want sorted by EntityID", notes)
	}
	if s.ListByType("Unregistered") != nil {
		t.Fatal("ListByType unregistered should be nil")
	}
	byPlugin := s.ListByPlugin("notes")
	if len(byPlugin) != 2 || byPlugin[0].Entity != b || byPlugin[1].Entity != a {
		t.Fatalf("ListByPlugin notes = %v", byPlugin)
	}
	metrics := s.ListByPlugin("metrics")
	if len(metrics) != 1 || metrics[0].Type != "Telemetry" {
		t.Fatalf("ListByPlugin metrics = %v", metrics)
	}
	if got := s.ListByPlugin("nope"); len(got) != 0 {
		t.Fatalf("ListByPlugin nope = %v, want empty", got)
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := newTestStore(t)
	var wg sync.WaitGroup
	done := make(chan struct{})
	drained := make(chan int, 1)

	// A drainer races all writers: draining must never lose or
	// duplicate records relative to writes completed before it.
	go func() {
		total := 0
		for {
			select {
			case <-done:
				total += len(s.DrainDirty())
				drained <- total
				return
			default:
				total += len(s.DrainDirty())
			}
		}
	}()

	const workers = 8
	const iterations = 25
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			id, err := entity.NewForPlugin("notes", "iad1", "note-"+string(rune('a'+w)))
			if err != nil {
				t.Errorf("NewForPlugin: %v", err)
				return
			}
			for i := 0; i < iterations; i++ {
				if i == 0 {
					if err := s.Create(id, "Note", map[string]any{"title": "v0", "views": 0}); err != nil {
						t.Errorf("Create %s: %v", id, err)
						return
					}
				} else if err := s.Update(id, "Note", map[string]any{"title": i, "views": i}); err != nil {
					t.Errorf("Update %s: %v", id, err)
					return
				}
				if _, err := s.Get(id, "Note"); err != nil {
					t.Errorf("Get %s: %v", id, err)
					return
				}
				_ = s.ListByType("Note")
				_ = s.ListByPlugin("notes")
			}
			if err := s.Delete(id, "Note"); err != nil {
				t.Errorf("Delete %s: %v", id, err)
			}
		}(w)
	}
	wg.Wait()
	close(done)
	total := <-drained
	// Each worker produces one create + (iterations-1) updates + one
	// delete tombstone, all persistable-touching.
	want := workers * (iterations + 1)
	if total != want {
		t.Fatalf("drained %d dirty records, want %d", total, want)
	}
	if s.DirtyCount() != 0 {
		t.Fatalf("DirtyCount after final drain = %d", s.DirtyCount())
	}
}
