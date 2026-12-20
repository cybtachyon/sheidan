package db_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/db"
	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
)

func TestDirtyRecordWireRoundTrip(t *testing.T) {
	id := mustEntity(t, "notes", "iad1", "note-1")
	rec := ecs.DirtyRecord{
		Entity: id, Type: "Note", SchemaVersion: 2,
		Payload: map[string]any{"title": "hi", "done": true, "count": float64(3)},
	}
	data, err := db.EncodeDirtyRecord(rec)
	if err != nil {
		t.Fatalf("EncodeDirtyRecord: %v", err)
	}
	got, err := db.DecodeDirtyRecord(data)
	if err != nil {
		t.Fatalf("DecodeDirtyRecord: %v", err)
	}
	if got.Entity != rec.Entity || got.Type != rec.Type ||
		got.SchemaVersion != rec.SchemaVersion || got.Deleted != rec.Deleted ||
		!reflect.DeepEqual(got.Payload, rec.Payload) {
		t.Fatalf("round trip = %+v, want %+v", got, rec)
	}

	tombstone, err := db.EncodeDirtyRecord(ecs.DirtyRecord{
		Entity: id, Type: "Note", SchemaVersion: 2, Deleted: true,
	})
	if err != nil {
		t.Fatalf("EncodeDirtyRecord tombstone: %v", err)
	}
	got, err = db.DecodeDirtyRecord(tombstone)
	if err != nil {
		t.Fatalf("DecodeDirtyRecord tombstone: %v", err)
	}
	if !got.Deleted || got.Payload != nil {
		t.Fatalf("tombstone round trip = %+v, want Deleted with nil payload", got)
	}
}

func TestDecodeDirtyRecordRejectsBadPayloads(t *testing.T) {
	for _, data := range []string{
		"",
		"not json",
		`{"entity":"not-a-urn","type":"Note","schema_version":1}`,
		`{"entity":"urn:dc:iad1:notes:note-1","type":"","schema_version":1}`,
		`{"entity":"urn:dc:iad1:notes:note-1","type":"Note","schema_version":0}`,
	} {
		if _, err := db.DecodeDirtyRecord([]byte(data)); err == nil {
			t.Errorf("DecodeDirtyRecord(%q) = nil error, want rejection", data)
		}
	}
}

func TestDirtySubject(t *testing.T) {
	subject, err := db.DirtySubject(mustEntity(t, "notes", "iad1", "note-1"))
	if err != nil {
		t.Fatalf("DirtySubject: %v", err)
	}
	if subject != "sheidan.dirty.notes.note-1" {
		t.Fatalf("DirtySubject = %q, want sheidan.dirty.notes.note-1", subject)
	}

	// Wildcards and dots in segments would corrupt the subject.
	if _, err := db.DirtySubject(entity.EntityID("urn:dc:iad1:notes:note.*")); err == nil {
		t.Fatal("DirtySubject with wildcard segment = nil error")
	}
	if _, err := db.DirtySubject(entity.EntityID("urn:dc:iad1:notes:note.1")); err == nil {
		t.Fatal("DirtySubject with dot segment = nil error")
	}
	if _, err := db.DirtySubject(entity.EntityID("")); err == nil {
		t.Fatal("DirtySubject empty id = nil error")
	}
}

func TestPublishDirtyRecords(t *testing.T) {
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

	id := mustEntity(t, "notes", "iad1", "note-1")
	records := []ecs.DirtyRecord{
		{Entity: id, Type: "Note", SchemaVersion: 1, Payload: map[string]any{"title": "one"}},
		{Entity: id, Type: "Note", SchemaVersion: 1, Deleted: true},
	}
	if err := db.PublishDirtyRecords(stream, records); err != nil {
		t.Fatalf("PublishDirtyRecords: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msgs, err := stream.Fetch(ctx, 2)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("Fetch returned %d messages, want 2", len(msgs))
	}
	for i, m := range msgs {
		if m.Subject() != "sheidan.dirty.notes.note-1" {
			t.Errorf("message %d subject = %q", i, m.Subject())
		}
		rec, err := db.DecodeDirtyRecord(m.Data())
		if err != nil {
			t.Fatalf("DecodeDirtyRecord message %d: %v", i, err)
		}
		if rec.Entity != records[i].Entity || rec.Type != records[i].Type || rec.Deleted != records[i].Deleted {
			t.Errorf("message %d decoded = %+v, want %+v", i, rec, records[i])
		}
		if err := m.Ack(); err != nil {
			t.Fatalf("Ack: %v", err)
		}
	}
}
