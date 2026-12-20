package db_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/cybtachyon/sheidan/db"
	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := db.Open("file:"+filepath.Join(t.TempDir(), "repo.db"), db.WithMigrate(true))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })
	return gdb
}

func mustEntity(t *testing.T, plugin, region, name string) entity.EntityID {
	t.Helper()
	id, err := entity.NewForPlugin(plugin, region, name)
	if err != nil {
		t.Fatalf("NewForPlugin: %v", err)
	}
	return id
}

func TestUpsertInsertsThenUpdatesSameRow(t *testing.T) {
	gdb := openTestDB(t)
	repo := db.NewRepository(gdb, 0)
	id := mustEntity(t, "notes", "iad1", "note-1")

	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "first", "done": false}},
	}); err != nil {
		t.Fatalf("Upsert insert: %v", err)
	}
	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "second", "done": true}},
	}); err != nil {
		t.Fatalf("Upsert update: %v", err)
	}

	rows, err := repo.ListByType("Note")
	if err != nil {
		t.Fatalf("ListByType: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("ListByType returned %d rows, want 1 after upsert", len(rows))
	}
	if rows[0].Payload["title"] != "second" || rows[0].Payload["done"] != true {
		t.Fatalf("row payload = %v, want updated payload", rows[0].Payload)
	}

	// A second component type on the same entity is a separate row.
	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Meta", SchemaVersion: 1, Payload: map[string]any{"owner": "derek"}},
	}); err != nil {
		t.Fatalf("Upsert Meta: %v", err)
	}
	if got := dbRowCount(t, gdb, "ecs_components"); got != 2 {
		t.Fatalf("row count = %d, want 2", got)
	}
}

func TestUpsertTombstoneDeletesRow(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 0)
	id := mustEntity(t, "notes", "iad1", "note-2")

	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "gone"}},
	}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Deleted: true},
	}); err != nil {
		t.Fatalf("Upsert tombstone: %v", err)
	}
	if _, err := repo.Get(id, "Note", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Get after tombstone = %v, want ErrNotFound", err)
	}
	// Deleting an absent row is a no-op, not an error.
	if err := repo.Delete(id, "Note"); err != nil {
		t.Fatalf("Delete absent row: %v", err)
	}
}

func TestUpsertChunkFailureLeavesChunkUnwritten(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 10)
	good1 := mustEntity(t, "notes", "iad1", "note-1")
	good2 := mustEntity(t, "notes", "iad1", "note-2")
	bad := mustEntity(t, "notes", "iad1", "note-3")

	err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: good1, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "ok"}},
		// A func value cannot marshal to JSON; the chunk must fail
		// inside the transaction with no partial writes.
		{Entity: bad, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"fn": func() {}}},
		{Entity: good2, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "ok"}},
	})
	if err == nil {
		t.Fatal("Upsert with unmarshalable payload = nil error")
	}
	for _, id := range []entity.EntityID{good1, good2, bad} {
		if _, err := repo.Get(id, "Note", 0); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("Get %s after failed chunk = %v, want ErrNotFound", id, err)
		}
	}
}

func TestUpsertBatchSizeSplitsChunks(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 2)
	records := make([]ecs.DirtyRecord, 0, 5)
	for i := 0; i < 5; i++ {
		records = append(records, ecs.DirtyRecord{
			Entity:        mustEntity(t, "notes", "iad1", "note-"+string(rune('0'+i))),
			Type:          "Note",
			SchemaVersion: 1,
			Payload:       map[string]any{"i": i},
		})
	}
	if err := repo.Upsert(records); err != nil {
		t.Fatalf("Upsert 5 records with batch 2: %v", err)
	}
	rows, err := repo.ListByType("Note")
	if err != nil {
		t.Fatalf("ListByType: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("ListByType returned %d rows, want 5", len(rows))
	}
}

func TestUpsertValidation(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 0)
	id := mustEntity(t, "notes", "iad1", "note-1")
	cases := map[string]ecs.DirtyRecord{
		"invalid entity": {Entity: entity.EntityID("not-a-urn"), Type: "Note", SchemaVersion: 1, Payload: map[string]any{}},
		"empty type":     {Entity: id, SchemaVersion: 1, Payload: map[string]any{}},
		"schema zero":    {Entity: id, Type: "Note", SchemaVersion: 0, Payload: map[string]any{}},
		"nil payload":    {Entity: id, Type: "Note", SchemaVersion: 1},
	}
	for name, rec := range cases {
		if err := repo.Upsert([]ecs.DirtyRecord{rec}); err == nil {
			t.Errorf("Upsert %s = nil error, want validation error", name)
		}
	}
	// An empty batch is a no-op.
	if err := repo.Upsert(nil); err != nil {
		t.Fatalf("Upsert(nil) = %v, want nil", err)
	}
}

func TestGetSchemaVersionRoundTripAndMismatch(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 0)
	id := mustEntity(t, "notes", "iad1", "note-1")
	if err := repo.Upsert([]ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 2, Payload: map[string]any{"title": "v2"}},
	}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	got, err := repo.Get(id, "Note", 2)
	if err != nil {
		t.Fatalf("Get matching schema: %v", err)
	}
	if got.SchemaVersion != 2 || got.Payload["title"] != "v2" {
		t.Fatalf("Get = %+v, want schema 2 payload v2", got)
	}
	// No expectation reads regardless of stored version.
	if _, err := repo.Get(id, "Note", 0); err != nil {
		t.Fatalf("Get without expectation: %v", err)
	}

	var mismatch *db.ErrSchemaMismatch
	if _, err := repo.Get(id, "Note", 1); !errors.As(err, &mismatch) {
		t.Fatalf("Get stale schema = %v, want *ErrSchemaMismatch", err)
	}
	if mismatch.Stored != 2 || mismatch.Expected != 1 {
		t.Fatalf("mismatch = %+v, want Stored 2 Expected 1", mismatch)
	}
}

func TestGetMissingReturnsErrNotFound(t *testing.T) {
	repo := db.NewRepository(openTestDB(t), 0)
	id := mustEntity(t, "notes", "iad1", "absent")
	if _, err := repo.Get(id, "Note", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Get absent = %v, want ErrNotFound", err)
	}
}

func TestRecordSchemaUpserts(t *testing.T) {
	gdb := openTestDB(t)
	repo := db.NewRepository(gdb, 0)
	if err := repo.RecordSchema("Note", 1); err != nil {
		t.Fatalf("RecordSchema v1: %v", err)
	}
	if err := repo.RecordSchema("Note", 3); err != nil {
		t.Fatalf("RecordSchema v3: %v", err)
	}
	var entries []db.SchemaRegistry
	if err := gdb.Find(&entries).Error; err != nil {
		t.Fatalf("Find schema_registry: %v", err)
	}
	if len(entries) != 1 || entries[0].SchemaVersion != 3 {
		t.Fatalf("schema_registry = %+v, want one entry at version 3", entries)
	}
	if err := repo.RecordSchema("Note", 0); err == nil {
		t.Fatal("RecordSchema version 0 = nil error")
	}
}

// dbRowCount counts rows in table through a fresh handle to the
// repository's database, used where the repository API has no
// count method.
func dbRowCount(t *testing.T, gdb *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := gdb.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}
