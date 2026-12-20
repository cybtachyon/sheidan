// Package ecs is the pure Go-side ECS model mirroring the TypeScript
// component model in docs/architecture.md.
//
// A Descriptor declares a component type: its name, schema version,
// and per-field visibility (@sync, @server, or @client) plus whether
// a field is persistable. The Store indexes component instances by
// EntityID and component type in memory and records writes to
// persistable fields as dirty records for the flush pipeline.
//
// This package performs no persistence or bus I/O. Payloads are
// JSON values (map[string]any), normalized through JSON on write so
// the same snapshot can be stored as a (entity_id, component_type,
// payload, schema_version) row by later tasks.
package ecs

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Visibility selects where a component field lives, mirroring the
// @sync / @server / @client decorators on the TypeScript side.
type Visibility string

const (
	// VisibilitySync marks a field hydrated and delta-synced to clients.
	VisibilitySync Visibility = "sync"
	// VisibilityServer marks a field kept only on the host.
	VisibilityServer Visibility = "server"
	// VisibilityClient marks a field kept only in the browser.
	VisibilityClient Visibility = "client"
)

// Field declares one component field and its sync metadata.
type Field struct {
	// Name is the field key used in payload maps.
	Name string
	// Type is the TypeScript type of the field, e.g. "string" or
	// "number". Required for sync fields, optional for server and
	// client fields.
	Type string
	// Visibility is sync, server, or client.
	Visibility Visibility
	// Persist reports whether writes to this field mark the
	// component dirty for flushing. It is rejected for client
	// fields, which never reach the host.
	Persist bool
}

// Descriptor declares a component type and its fields.
type Descriptor struct {
	// Type is the unique component type name, e.g. "Note".
	Type string
	// SchemaVersion is the payload schema version, at least 1.
	SchemaVersion int
	// Fields declares the component's fields, in declaration order.
	Fields []Field
}

// Field returns the field named name, or ok false when absent.
func (d Descriptor) Field(name string) (Field, bool) {
	for _, f := range d.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// Persistable reports whether writes to name mark the component
// dirty. Unknown fields are not persistable.
func (d Descriptor) Persistable(name string) bool {
	f, ok := d.Field(name)
	return ok && isPersistableField(f)
}

// HasPersistableField reports whether any field of the descriptor
// can mark the component dirty.
func (d Descriptor) HasPersistableField() bool {
	for _, f := range d.Fields {
		if isPersistableField(f) {
			return true
		}
	}
	return false
}

// isPersistableField reports whether a field's writes mark the
// component dirty: persistable and not client-only, which never
// reaches the host.
func isPersistableField(f Field) bool {
	return f.Persist && f.Visibility != VisibilityClient
}

// clone returns a copy of d with an independent Fields slice.
func (d Descriptor) clone() Descriptor {
	fields := make([]Field, len(d.Fields))
	copy(fields, d.Fields)
	d.Fields = fields
	return d
}

// ErrDuplicateType is returned when registering a component type
// name that is already registered.
var ErrDuplicateType = errors.New("ecs: component type already registered")

// Registry holds the component descriptors known to a Store. It is
// safe for concurrent use.
type Registry struct {
	mu          sync.RWMutex
	descriptors map[string]Descriptor
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{descriptors: make(map[string]Descriptor)}
}

// Register validates d and adds it to the registry. It rejects
// duplicate type names, empty or malformed descriptors, sync fields
// without a type, and persistable client fields.
func (r *Registry) Register(d Descriptor) error {
	if err := validateDescriptor(d); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.descriptors[d.Type]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateType, d.Type)
	}
	r.descriptors[d.Type] = d.clone()
	return nil
}

// Lookup returns a copy of the descriptor for type name, or ok false
// when the type is not registered.
func (r *Registry) Lookup(name string) (Descriptor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.descriptors[name]
	if !ok {
		return Descriptor{}, false
	}
	return d.clone(), true
}

// Types returns the registered type names in sorted order.
func (r *Registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.descriptors))
	for name := range r.descriptors {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func validateDescriptor(d Descriptor) error {
	if strings.TrimSpace(d.Type) == "" {
		return errors.New("ecs: component type name must not be empty")
	}
	if d.SchemaVersion < 1 {
		return fmt.Errorf("ecs: component %q: schemaVersion %d must be at least 1", d.Type, d.SchemaVersion)
	}
	if len(d.Fields) == 0 {
		return fmt.Errorf("ecs: component %q: at least one field is required", d.Type)
	}
	seen := make(map[string]bool, len(d.Fields))
	for _, f := range d.Fields {
		if strings.TrimSpace(f.Name) == "" {
			return fmt.Errorf("ecs: component %q: field name must not be empty", d.Type)
		}
		if seen[f.Name] {
			return fmt.Errorf("ecs: component %q: duplicate field %q", d.Type, f.Name)
		}
		seen[f.Name] = true
		switch f.Visibility {
		case VisibilitySync:
			if strings.TrimSpace(f.Type) == "" {
				return fmt.Errorf("ecs: component %q: sync field %q requires a type", d.Type, f.Name)
			}
		case VisibilityServer:
		case VisibilityClient:
			if f.Persist {
				return fmt.Errorf("ecs: component %q: client field %q cannot be persistable", d.Type, f.Name)
			}
		default:
			return fmt.Errorf("ecs: component %q: field %q has unknown visibility %q, want %q, %q, or %q",
				d.Type, f.Name, f.Visibility, VisibilitySync, VisibilityServer, VisibilityClient)
		}
	}
	return nil
}
