package db_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/db"
	"github.com/cybtachyon/sheidan/ecs"
)

// flushEnv wires a monolith DirtyStream, a temp-file repository,
// and a Flusher. Tests run Flusher.Run in a goroutine and stop it
// with cancel.
type flushEnv struct {
	stream bus.DirtyStream
	repo   *db.Repository
	flush  *db.Flusher
	cancel context.CancelFunc
	done   chan error
}

func newFlushEnv(t *testing.T) *flushEnv {
	t.Helper()
	b, err := bus.NewMonolith(bus.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewMonolith: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	stream, err := bus.NewDirtyStream(b, bus.DirtyStreamConfig{})
	if err != nil {
		t.Fatalf("NewDirtyStream: %v", err)
	}
	t.Cleanup(func() { _ = stream.Close() })

	gdb, err := db.Open("file:"+filepath.Join(t.TempDir(), "flush.db"), db.WithMigrate(true))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })

	env := &flushEnv{
		stream: stream,
		repo:   db.NewRepository(gdb, 10),
		done:   make(chan error, 1),
	}
	env.flush = db.NewFlusher(stream, env.repo, db.FlusherConfig{
		Batch:        10,
		FetchTimeout: 50 * time.Millisecond,
		RetryDelay:   10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	env.cancel = cancel
	go func() { env.done <- env.flush.Run(ctx) }()
	return env
}

func (e *flushEnv) stop(t *testing.T) {
	t.Helper()
	e.cancel()
	select {
	case err := <-e.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Flusher.Run returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Flusher.Run did not exit after cancel")
	}
}

// waitForRows polls until fn reports the expected state.
func waitForRows(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestFlushPersistsPublishedRecords(t *testing.T) {
	env := newFlushEnv(t)
	defer env.stop(t)

	id := mustEntity(t, "notes", "iad1", "note-1")
	records := []ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "flushed"}},
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "flushed again"}},
	}
	if err := db.PublishDirtyRecords(env.stream, records); err != nil {
		t.Fatalf("PublishDirtyRecords: %v", err)
	}

	waitForRows(t, "flushed row", func() bool {
		got, err := env.repo.Get(id, "Note", 1)
		return err == nil && got.Payload["title"] == "flushed again"
	})

	// ACKed messages are not redelivered.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	msgs, _ := env.stream.Fetch(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("Fetch after flush returned %d messages, want 0 (ACKed)", len(msgs))
	}
}

func TestFlushTombstoneDeletesRow(t *testing.T) {
	env := newFlushEnv(t)
	defer env.stop(t)

	id := mustEntity(t, "notes", "iad1", "note-2")
	if err := db.PublishDirtyRecords(env.stream, []ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "here"}},
	}); err != nil {
		t.Fatalf("PublishDirtyRecords: %v", err)
	}
	waitForRows(t, "initial row", func() bool {
		_, err := env.repo.Get(id, "Note", 1)
		return err == nil
	})

	if err := db.PublishDirtyRecords(env.stream, []ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Deleted: true},
	}); err != nil {
		t.Fatalf("PublishDirtyRecords tombstone: %v", err)
	}
	waitForRows(t, "tombstone delete", func() bool {
		_, err := env.repo.Get(id, "Note", 0)
		return errors.Is(err, db.ErrNotFound)
	})
}

func TestFlushSkipsEphemeralComponents(t *testing.T) {
	env := newFlushEnv(t)
	defer env.stop(t)

	// An ephemeral-only component never produces a dirty record,
	// so nothing reaches the stream and nothing is persisted.
	store := ecs.NewStore()
	if err := store.Register(ecs.Descriptor{
		Type:          "Telemetry",
		SchemaVersion: 1,
		Fields: []ecs.Field{
			{Name: "cpu", Type: "number", Visibility: ecs.VisibilitySync, Persist: false},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	id := mustEntity(t, "notes", "iad1", "host-1")
	if err := store.Create(id, "Telemetry", map[string]any{"cpu": 42.0}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if dirty := store.DrainDirty(); len(dirty) != 0 {
		t.Fatalf("DrainDirty returned %d records, want 0 for ephemeral component", len(dirty))
	}
	if err := db.PublishDirtyRecords(env.stream, nil); err != nil {
		t.Fatalf("PublishDirtyRecords(nil): %v", err)
	}

	// Give the flusher a chance to (incorrectly) write something.
	time.Sleep(300 * time.Millisecond)
	if _, err := env.repo.Get(id, "Telemetry", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Get ephemeral = %v, want ErrNotFound", err)
	}
}

func TestFlushDropsPoisonAndContinues(t *testing.T) {
	env := newFlushEnv(t)
	defer env.stop(t)

	if err := env.stream.Publish("sheidan.dirty.notes.bad", []byte("{not json")); err != nil {
		t.Fatalf("Publish poison: %v", err)
	}
	id := mustEntity(t, "notes", "iad1", "note-3")
	if err := db.PublishDirtyRecords(env.stream, []ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "after poison"}},
	}); err != nil {
		t.Fatalf("PublishDirtyRecords: %v", err)
	}
	waitForRows(t, "row after poison message", func() bool {
		got, err := env.repo.Get(id, "Note", 1)
		return err == nil && got.Payload["title"] == "after poison"
	})
}

func TestFlusherConfigDefaults(t *testing.T) {
	cfg := db.FlusherConfig{}.Normalized()
	if cfg.Batch != db.DefaultFlushBatch ||
		cfg.FetchTimeout != db.DefaultFetchTimeout ||
		cfg.RetryDelay != db.DefaultRetryDelay {
		t.Fatalf("Normalized defaults = %+v", cfg)
	}
}
