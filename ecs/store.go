package ecs

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/cybtachyon/sheidan/entity"
)

// ErrNotFound is returned when no component instance exists for an
// EntityID and component type.
var ErrNotFound = errors.New("ecs: component instance not found")

// ErrExists is returned when creating a component instance that
// already exists.
var ErrExists = errors.New("ecs: component instance already exists")

// ErrUnknownType is returned when operating on a component type that
// has not been registered.
var ErrUnknownType = errors.New("ecs: component type not registered")

// Instance is a stored component: one entity's values for one
// component type. Payload maps field names to JSON values and is a
// copy owned by the caller.
type Instance struct {
	// Entity is the canonical URN keying this instance.
	Entity entity.EntityID
	// Type is the registered component type name.
	Type string
	// SchemaVersion is the descriptor's schema version at write time.
	SchemaVersion int
	// Payload maps field names to JSON values.
	Payload map[string]any
}

// DirtyRecord is one pending flush unit for the persistence
// pipeline: the full payload snapshot of a component after a write
// to a persistable field, or a tombstone when a persistable
// component was deleted. Payload is nil for deletions.
type DirtyRecord struct {
	Entity        entity.EntityID
	Type          string
	SchemaVersion int
	Payload       map[string]any
	Deleted       bool
}

// Store is a concurrency-safe in-memory index of component
// instances keyed by EntityID and component type. It also owns the
// descriptor registry and the pending dirty records. It performs no
// persistence or bus I/O.
type Store struct {
	mu       sync.RWMutex
	registry *Registry
	// instances is keyed by EntityID, then component type.
	instances map[entity.EntityID]map[string]Instance
	dirty     []DirtyRecord
}

// NewStore returns an empty Store with an empty descriptor registry.
func NewStore() *Store {
	return &Store{
		registry:  NewRegistry(),
		instances: make(map[entity.EntityID]map[string]Instance),
	}
}

// Registry returns the Store's descriptor registry. Registration
// through either the registry or Store.Register is equivalent.
func (s *Store) Registry() *Registry { return s.registry }

// Register validates and adds a component descriptor. See
// Registry.Register for the validation rules.
func (s *Store) Register(d Descriptor) error { return s.registry.Register(d) }

// Lookup returns a copy of the descriptor for type name.
func (s *Store) Lookup(name string) (Descriptor, bool) { return s.registry.Lookup(name) }

// Types returns the registered component type names in sorted order.
func (s *Store) Types() []string { return s.registry.Types() }

// Create stores a new component instance. The payload may set any
// subset of the descriptor's fields; unknown fields are rejected.
// A write touching at least one persistable field appends a dirty
// record holding a snapshot of the stored payload.
func (s *Store) Create(id entity.EntityID, typ string, payload map[string]any) error {
	d, err := s.writeDescriptor(id, typ, payload)
	if err != nil {
		return err
	}
	snapshot, dirtyPayload, err := prepareWrite(d, payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	byType, ok := s.instances[id]
	if !ok {
		byType = make(map[string]Instance)
		s.instances[id] = byType
	}
	if _, exists := byType[typ]; exists {
		return fmt.Errorf("%w: %s %s", ErrExists, id, typ)
	}
	byType[typ] = Instance{Entity: id, Type: typ, SchemaVersion: d.SchemaVersion, Payload: snapshot}
	if dirtyPayload != nil {
		s.dirty = append(s.dirty, dirtyRecord(id, typ, d.SchemaVersion, dirtyPayload))
	}
	return nil
}

// Get returns a copy of the component instance for id and typ, or
// ErrNotFound when absent.
func (s *Store) Get(id entity.EntityID, typ string) (Instance, error) {
	if err := entityIDErr(id); err != nil {
		return Instance{}, err
	}
	if _, ok := s.registry.Lookup(typ); !ok {
		return Instance{}, unknownTypeErr(typ)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if byType, ok := s.instances[id]; ok {
		if inst, ok := byType[typ]; ok {
			inst.Payload = cloneStored(inst.Payload)
			return inst, nil
		}
	}
	return Instance{}, notFoundErr(id, typ)
}

// Update merges payload into the existing component instance: only
// the provided fields change. A write touching at least one
// persistable field appends a dirty record holding a snapshot of
// the merged payload.
func (s *Store) Update(id entity.EntityID, typ string, payload map[string]any) error {
	d, err := s.writeDescriptor(id, typ, payload)
	if err != nil {
		return err
	}
	snapshot, err := clonePayload(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	byType, ok := s.instances[id]
	if !ok {
		return notFoundErr(id, typ)
	}
	inst, ok := byType[typ]
	if !ok {
		return notFoundErr(id, typ)
	}
	merged := cloneStored(inst.Payload)
	for key, value := range snapshot {
		merged[key] = value
	}
	// Clone the dirty snapshot before mutating the store, so a
	// clone failure cannot leave a written instance behind.
	var dirtyPayload map[string]any
	if touchesPersistable(d, payload) {
		dirtyPayload, err = clonePayload(merged)
		if err != nil {
			return err
		}
	}
	inst.Payload = merged
	inst.SchemaVersion = d.SchemaVersion
	byType[typ] = inst
	if dirtyPayload != nil {
		s.dirty = append(s.dirty, dirtyRecord(id, typ, d.SchemaVersion, dirtyPayload))
	}
	return nil
}

// Delete removes the component instance for id and typ. Deleting a
// component type with at least one persistable field appends a
// tombstone dirty record so the flush pipeline can drop the row;
// purely ephemeral components leave no dirty record.
func (s *Store) Delete(id entity.EntityID, typ string) error {
	if err := entityIDErr(id); err != nil {
		return err
	}
	d, ok := s.registry.Lookup(typ)
	if !ok {
		return unknownTypeErr(typ)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	byType, ok := s.instances[id]
	if !ok {
		return notFoundErr(id, typ)
	}
	if _, ok := byType[typ]; !ok {
		return notFoundErr(id, typ)
	}
	delete(byType, typ)
	if len(byType) == 0 {
		delete(s.instances, id)
	}
	if d.HasPersistableField() {
		s.dirty = append(s.dirty, DirtyRecord{
			Entity: id, Type: typ, SchemaVersion: d.SchemaVersion, Deleted: true,
		})
	}
	return nil
}

// ListByType returns copies of all instances of the component type,
// sorted by EntityID. An unregistered type returns nil.
func (s *Store) ListByType(typ string) []Instance {
	if _, ok := s.registry.Lookup(typ); !ok {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Instance, 0, len(s.instances))
	for _, byType := range s.instances {
		if inst, ok := byType[typ]; ok {
			inst.Payload = cloneStored(inst.Payload)
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entity < out[j].Entity })
	return out
}

// ListByPlugin returns copies of all instances whose EntityID's
// plugin segment (the second segment after the prefix) equals
// plugin, sorted by EntityID then component type.
func (s *Store) ListByPlugin(plugin string) []Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Instance, 0)
	for id, byType := range s.instances {
		if id.Plugin() != plugin {
			continue
		}
		for _, inst := range byType {
			inst.Payload = cloneStored(inst.Payload)
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Entity != out[j].Entity {
			return out[i].Entity < out[j].Entity
		}
		return out[i].Type < out[j].Type
	})
	return out
}

// DrainDirty atomically snapshots and clears the pending dirty
// records under one lock, so a write racing the drain lands in the
// next batch instead of being lost or duplicated. It returns nil
// when nothing is dirty.
func (s *Store) DrainDirty() []DirtyRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dirty) == 0 {
		return nil
	}
	pending := s.dirty
	s.dirty = nil
	return pending
}

// DirtyCount reports how many dirty records await draining.
func (s *Store) DirtyCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.dirty)
}

func entityIDErr(id entity.EntityID) error {
	if !id.Valid() {
		return fmt.Errorf("ecs: invalid EntityID %q", string(id))
	}
	return nil
}

func unknownTypeErr(typ string) error {
	return fmt.Errorf("%w: %q", ErrUnknownType, typ)
}

func notFoundErr(id entity.EntityID, typ string) error {
	return fmt.Errorf("%w: %s %s", ErrNotFound, id, typ)
}

// writeDescriptor validates id and looks up the registered
// descriptor for typ, shared by Create and Update before their
// differing existence checks.
func (s *Store) writeDescriptor(id entity.EntityID, typ string, payload map[string]any) (Descriptor, error) {
	if err := entityIDErr(id); err != nil {
		return Descriptor{}, err
	}
	d, ok := s.registry.Lookup(typ)
	if !ok {
		return Descriptor{}, unknownTypeErr(typ)
	}
	if err := validatePayload(d, payload); err != nil {
		return Descriptor{}, err
	}
	return d, nil
}

// prepareWrite clones payload through JSON for storage and, when
// the write touches a persistable field, returns a second clone for
// the dirty record. Both clones happen before any store mutation,
// so a non-serializable payload leaves the store untouched.
// dirtyPayload is nil when the write touches no persistable field.
func prepareWrite(d Descriptor, payload map[string]any) (snapshot, dirtyPayload map[string]any, err error) {
	if snapshot, err = clonePayload(payload); err != nil {
		return nil, nil, err
	}
	if touchesPersistable(d, payload) {
		if dirtyPayload, err = clonePayload(snapshot); err != nil {
			return nil, nil, err
		}
	}
	return snapshot, dirtyPayload, nil
}

func dirtyRecord(id entity.EntityID, typ string, schemaVersion int, payload map[string]any) DirtyRecord {
	return DirtyRecord{Entity: id, Type: typ, SchemaVersion: schemaVersion, Payload: payload}
}

func validatePayload(d Descriptor, payload map[string]any) error {
	for key := range payload {
		if _, ok := d.Field(key); !ok {
			return fmt.Errorf("ecs: component %q: unknown field %q", d.Type, key)
		}
	}
	return nil
}

func touchesPersistable(d Descriptor, payload map[string]any) bool {
	for key := range payload {
		if d.Persistable(key) {
			return true
		}
	}
	return false
}

// clonePayload deep-copies payload through JSON, rejecting values
// that cannot be persisted as JSON. The result is never nil for a
// non-nil input.
func clonePayload(payload map[string]any) (map[string]any, error) {
	if payload == nil {
		return nil, nil
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("ecs: payload is not JSON-serializable: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("ecs: payload is not JSON-serializable: %w", err)
	}
	return out, nil
}

// cloneStored deep-copies a payload already stored by this package.
// Stored payloads are JSON-normalized, so the round trip cannot fail;
// a failure would mean internal corruption, hence the nil fallback.
func cloneStored(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out, err := clonePayload(m)
	if err != nil {
		return nil
	}
	return out
}
