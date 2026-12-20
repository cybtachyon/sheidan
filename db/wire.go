package db

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
)

// dirtyRecordJSON is the wire form of ecs.DirtyRecord carried by
// the JetStream DirtyStream. It mirrors DirtyRecord field-for-
// field so a record drains from the Store, publishes, and lands
// in the repository unchanged.
type dirtyRecordJSON struct {
	Entity        entity.EntityID `json:"entity"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	Payload       map[string]any  `json:"payload,omitempty"`
	Deleted       bool            `json:"deleted,omitempty"`
}

// EncodeDirtyRecord serializes rec for transport on a DirtyStream.
func EncodeDirtyRecord(rec ecs.DirtyRecord) ([]byte, error) {
	data, err := json.Marshal(dirtyRecordJSON{
		Entity:        rec.Entity,
		Type:          rec.Type,
		SchemaVersion: rec.SchemaVersion,
		Payload:       rec.Payload,
		Deleted:       rec.Deleted,
	})
	if err != nil {
		return nil, fmt.Errorf("db: encode dirty record %s %s: %w", rec.Entity, rec.Type, err)
	}
	return data, nil
}

// DecodeDirtyRecord parses a DirtyStream payload back into an
// ecs.DirtyRecord. Payloads that do not decode, carry an invalid
// EntityID, or name an empty component type are rejected; the
// flush consumer treats them as poison and drops them.
func DecodeDirtyRecord(data []byte) (ecs.DirtyRecord, error) {
	var wire dirtyRecordJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return ecs.DirtyRecord{}, fmt.Errorf("db: decode dirty record: %w", err)
	}
	if !wire.Entity.Valid() {
		return ecs.DirtyRecord{}, fmt.Errorf("db: dirty record has invalid EntityID %q", string(wire.Entity))
	}
	if wire.Type == "" {
		return ecs.DirtyRecord{}, fmt.Errorf("db: dirty record %s has an empty component type", wire.Entity)
	}
	if wire.SchemaVersion < 1 {
		return ecs.DirtyRecord{}, fmt.Errorf("db: dirty record %s %s has schema version %d, want at least 1", wire.Entity, wire.Type, wire.SchemaVersion)
	}
	return ecs.DirtyRecord{
		Entity:        wire.Entity,
		Type:          wire.Type,
		SchemaVersion: wire.SchemaVersion,
		Payload:       wire.Payload,
		Deleted:       wire.Deleted,
	}, nil
}

// DirtySubject returns the DirtyStream subject for id:
// "sheidan.dirty." followed by the EntityID segments after the
// region, joined by dots (urn:dc:iad1:notes:note-1 becomes
// "sheidan.dirty.notes.note-1"). It rejects ids whose segments
// contain a dot or a NATS wildcard, which would corrupt the
// subject.
func DirtySubject(id entity.EntityID) (string, error) {
	segments := id.Segments()
	if len(segments) < 2 {
		return "", fmt.Errorf("db: dirty subject needs a valid EntityID, got %q", string(id))
	}
	for _, segment := range segments[1:] {
		if strings.ContainsAny(segment, ".*>") {
			return "", fmt.Errorf("db: EntityID %q segment %q is not valid in a NATS subject", string(id), segment)
		}
	}
	return "sheidan.dirty." + strings.Join(segments[1:], "."), nil
}

// PublishDirtyRecords encodes and publishes each record to the
// DirtyStream under its DirtySubject. It stops at the first
// failure; callers that drained records from a Store should
// re-drain on error, since published records are not rolled
// back.
func PublishDirtyRecords(stream bus.DirtyStream, records []ecs.DirtyRecord) error {
	for _, rec := range records {
		subject, err := DirtySubject(rec.Entity)
		if err != nil {
			return err
		}
		data, err := EncodeDirtyRecord(rec)
		if err != nil {
			return err
		}
		if err := stream.Publish(subject, data); err != nil {
			return fmt.Errorf("db: publish dirty record %s %s: %w", rec.Entity, rec.Type, err)
		}
	}
	return nil
}
