package db

import (
	"time"

	"github.com/cybtachyon/sheidan/entity"
	"gorm.io/gorm"
)

// ComponentRow is the durable form of one ECS component instance:
// one (entity_id, component_type) row carrying a JSON payload and
// the schema version it was written under. The composite primary
// key makes flush upserts address exactly one instance.
type ComponentRow struct {
	// EntityID is the canonical URN keying the instance.
	EntityID entity.EntityID `gorm:"column:entity_id;type:text;primaryKey"`
	// ComponentType is the registered component type name.
	ComponentType string `gorm:"column:component_type;type:text;primaryKey"`
	// Payload is the component's fields as a JSON object.
	Payload string `gorm:"column:payload;type:text;not null"`
	// SchemaVersion is the descriptor's schema version at write
	// time. Reads report a mismatch instead of upgrading.
	SchemaVersion int `gorm:"column:schema_version;not null"`
	// UpdatedAt is when the flush last wrote the row.
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName returns the ECS rows table name.
func (ComponentRow) TableName() string { return "ecs_components" }

// SchemaRegistry records the schema version a host has seen for a
// component type, alongside the ECS rows themselves. It is the
// metadata counterpart of ComponentRow: relational metadata for
// the component catalog, kept in the same database as the state.
type SchemaRegistry struct {
	// ComponentType is the registered component type name.
	ComponentType string `gorm:"column:component_type;type:text;primaryKey"`
	// SchemaVersion is the latest schema version recorded for the
	// type.
	SchemaVersion int `gorm:"column:schema_version;not null"`
	// UpdatedAt is when the entry last changed.
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName returns the schema registry table name.
func (SchemaRegistry) TableName() string { return "schema_registry" }

// Migrate AutoMigrates the ECS row and metadata models on gdb. It
// creates tables when absent and adds missing columns; it never
// drops data. Open calls it when WithMigrate(true) is given.
func Migrate(gdb *gorm.DB) error {
	return gdb.AutoMigrate(&ComponentRow{}, &SchemaRegistry{})
}
