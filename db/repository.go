package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DefaultBatchSize is the number of dirty records written per
// transaction when a Repository is constructed with a non-positive
// batch size.
const DefaultBatchSize = 100

// ErrNotFound is returned by Repository reads for a component with
// no stored row.
var ErrNotFound = errors.New("db: component row not found")

// ErrSchemaMismatch is returned by Repository.Get when the stored
// row's schema_version differs from the caller's expected version.
// The row is reported, never silently upgraded.
type ErrSchemaMismatch struct {
	// Entity and Type identify the row.
	Entity entity.EntityID
	Type   string
	// Stored is the schema_version on the row.
	Stored int
	// Expected is the schema_version the caller required.
	Expected int
}

func (e *ErrSchemaMismatch) Error() string {
	return fmt.Sprintf("db: %s %s: stored schema_version %d, want %d", e.Entity, e.Type, e.Stored, e.Expected)
}

// Repository reads and writes ComponentRow state on a *gorm.DB.
// Writes happen only through Upsert, which applies a chunk of
// dirty records in one transaction: clause.OnConflict upserts for
// live components and deletes for tombstones, all committed or
// all rolled back.
type Repository struct {
	db        *gorm.DB
	batchSize int
}

// NewRepository returns a Repository on gdb. A batchSize of zero
// or less selects DefaultBatchSize.
func NewRepository(gdb *gorm.DB, batchSize int) *Repository {
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	return &Repository{db: gdb, batchSize: batchSize}
}

// BatchSize returns the number of dirty records per transaction.
func (r *Repository) BatchSize() int { return r.batchSize }

// Upsert applies records in chunks of the repository batch size,
// each chunk in its own transaction. Upserts use
// clause.OnConflict on (entity_id, component_type); tombstones
// delete the row. A failure inside a chunk rolls that chunk back
// and reports the error; already-committed chunks stay committed.
func (r *Repository) Upsert(records []ecs.DirtyRecord) error {
	if len(records) == 0 {
		return nil
	}
	for _, rec := range records {
		if err := validateDirtyRecord(rec); err != nil {
			return err
		}
	}
	for start := 0; start < len(records); start += r.batchSize {
		end := start + r.batchSize
		if end > len(records) {
			end = len(records)
		}
		if err := r.upsertChunk(records[start:end]); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) upsertChunk(chunk []ecs.DirtyRecord) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		rows := make([]ComponentRow, 0, len(chunk))
		for _, rec := range chunk {
			if rec.Deleted {
				if err := tx.Where("entity_id = ? AND component_type = ?",
					rec.Entity, rec.Type).Delete(&ComponentRow{}).Error; err != nil {
					return fmt.Errorf("db: delete tombstone %s %s: %w", rec.Entity, rec.Type, err)
				}
				continue
			}
			payload, err := json.Marshal(rec.Payload)
			if err != nil {
				return fmt.Errorf("db: marshal payload %s %s: %w", rec.Entity, rec.Type, err)
			}
			rows = append(rows, ComponentRow{
				EntityID:      rec.Entity,
				ComponentType: rec.Type,
				Payload:       string(payload),
				SchemaVersion: rec.SchemaVersion,
				UpdatedAt:     time.Now().UTC(),
			})
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "entity_id"},
				{Name: "component_type"},
			},
			UpdateAll: true,
		}).CreateInBatches(rows, r.batchSize).Error
	})
}

// Get returns the stored instance for id and typ, decoding its
// JSON payload. A positive expectedSchemaVersion must match the
// stored schema_version or Get returns *ErrSchemaMismatch. A
// missing row returns ErrNotFound.
func (r *Repository) Get(id entity.EntityID, typ string, expectedSchemaVersion int) (ecs.Instance, error) {
	if !id.Valid() {
		return ecs.Instance{}, fmt.Errorf("db: invalid EntityID %q", string(id))
	}
	var row ComponentRow
	err := r.db.Where("entity_id = ? AND component_type = ?", id, typ).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ecs.Instance{}, fmt.Errorf("%w: %s %s", ErrNotFound, id, typ)
		}
		return ecs.Instance{}, fmt.Errorf("db: get %s %s: %w", id, typ, err)
	}
	if expectedSchemaVersion > 0 && row.SchemaVersion != expectedSchemaVersion {
		return ecs.Instance{}, &ErrSchemaMismatch{
			Entity: id, Type: typ, Stored: row.SchemaVersion, Expected: expectedSchemaVersion,
		}
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return ecs.Instance{}, fmt.Errorf("db: decode payload %s %s: %w", id, typ, err)
	}
	return ecs.Instance{
		Entity:        id,
		Type:          typ,
		SchemaVersion: row.SchemaVersion,
		Payload:       payload,
	}, nil
}

// ListByType returns all stored instances of typ, sorted by
// EntityID. An absent type returns an empty slice.
func (r *Repository) ListByType(typ string) ([]ecs.Instance, error) {
	var rows []ComponentRow
	if err := r.db.Where("component_type = ?", typ).
		Order("entity_id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("db: list %q: %w", typ, err)
	}
	out := make([]ecs.Instance, 0, len(rows))
	for _, row := range rows {
		var payload map[string]any
		if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
			return nil, fmt.Errorf("db: decode payload %s %s: %w", row.EntityID, row.ComponentType, err)
		}
		out = append(out, ecs.Instance{
			Entity:        row.EntityID,
			Type:          row.ComponentType,
			SchemaVersion: row.SchemaVersion,
			Payload:       payload,
		})
	}
	return out, nil
}

// Delete drops the stored row for id and typ. Deleting a row that
// does not exist is a no-op.
func (r *Repository) Delete(id entity.EntityID, typ string) error {
	if !id.Valid() {
		return fmt.Errorf("db: invalid EntityID %q", string(id))
	}
	if err := r.db.Where("entity_id = ? AND component_type = ?", id, typ).
		Delete(&ComponentRow{}).Error; err != nil {
		return fmt.Errorf("db: delete %s %s: %w", id, typ, err)
	}
	return nil
}

// RecordSchema upserts the component type's schema version into
// the metadata registry.
func (r *Repository) RecordSchema(typ string, schemaVersion int) error {
	if typ == "" {
		return errors.New("db: component type must not be empty")
	}
	if schemaVersion < 1 {
		return fmt.Errorf("db: schema version %d for %q must be at least 1", schemaVersion, typ)
	}
	return r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "component_type"}},
		UpdateAll: true,
	}).Create(&SchemaRegistry{
		ComponentType: typ,
		SchemaVersion: schemaVersion,
		UpdatedAt:     time.Now().UTC(),
	}).Error
}

func validateDirtyRecord(rec ecs.DirtyRecord) error {
	if !rec.Entity.Valid() {
		return fmt.Errorf("db: invalid EntityID %q", string(rec.Entity))
	}
	if rec.Type == "" {
		return fmt.Errorf("db: dirty record for %s has an empty component type", rec.Entity)
	}
	if rec.SchemaVersion < 1 {
		return fmt.Errorf("db: dirty record %s %s has schema version %d, want at least 1", rec.Entity, rec.Type, rec.SchemaVersion)
	}
	if !rec.Deleted && rec.Payload == nil {
		return fmt.Errorf("db: dirty record %s %s has no payload", rec.Entity, rec.Type)
	}
	return nil
}
