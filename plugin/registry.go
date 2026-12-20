package plugin

import (
	"fmt"
	"sort"
	"time"
)

// Registry is the validated, in-memory set of plugins a host will
// run. It is built from manifests (directly, from Scan, or from the
// generated registry file) and rejects duplicate plugin ids.
type Registry struct {
	byID  map[string]Manifest
	order []string // plugin ids, sorted
}

// NewRegistry validates every manifest and returns a Registry keyed
// by plugin id. Duplicate ids and any invalid manifest are errors.
// The input manifests are copied; later mutation of the caller's
// slices does not affect the registry.
func NewRegistry(manifests ...Manifest) (*Registry, error) {
	r := &Registry{byID: make(map[string]Manifest, len(manifests))}
	for _, m := range manifests {
		if err := m.Validate(); err != nil {
			return nil, err
		}
		if _, dup := r.byID[m.ID]; dup {
			return nil, fmt.Errorf("plugin: duplicate plugin id %q", m.ID)
		}
		r.byID[m.ID] = cloneManifest(m)
		r.order = append(r.order, m.ID)
	}
	sort.Strings(r.order)
	return r, nil
}

// Get returns the manifest for id.
func (r *Registry) Get(id string) (Manifest, bool) {
	m, ok := r.byID[id]
	if !ok {
		return Manifest{}, false
	}
	return cloneManifest(m), true
}

// IDs returns plugin ids in sorted order.
func (r *Registry) IDs() []string { return append([]string(nil), r.order...) }

// Plugins returns manifests sorted by plugin id.
func (r *Registry) Plugins() []Manifest {
	out := make([]Manifest, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, cloneManifest(r.byID[id]))
	}
	return out
}

// System returns the named system of the named plugin.
func (r *Registry) System(pluginID, name string) (System, bool) {
	m, ok := r.byID[pluginID]
	if !ok {
		return System{}, false
	}
	for _, s := range m.Systems {
		if s.Name == name {
			return s, true
		}
	}
	return System{}, false
}

// Enforcer returns the permission Enforcer for a plugin, or ok false
// when the id is unknown. The manifest was validated at
// construction, so no error is possible here.
func (r *Registry) Enforcer(id string) (*Enforcer, bool) {
	m, ok := r.byID[id]
	if !ok {
		return nil, false
	}
	return newEnforcer(m), true
}

// Timeout returns the per-invocation execution timeout for one
// system: the plugin-wide permissions timeout from its manifest.
func (r *Registry) Timeout(pluginID, systemName string) (time.Duration, bool) {
	m, ok := r.byID[pluginID]
	if !ok {
		return 0, false
	}
	if _, ok := m.TimeoutForSystem(systemName); !ok {
		return 0, false
	}
	return m.Timeout(), true
}

// Len returns the number of registered plugins.
func (r *Registry) Len() int { return len(r.order) }

func cloneManifest(m Manifest) Manifest {
	c := m
	if m.Permissions.NATSPublish != nil {
		c.Permissions.NATSPublish = append([]string(nil), m.Permissions.NATSPublish...)
	}
	if m.Permissions.NATSSubscribe != nil {
		c.Permissions.NATSSubscribe = append([]string(nil), m.Permissions.NATSSubscribe...)
	}
	if m.Systems != nil {
		c.Systems = append([]System(nil), m.Systems...)
	}
	return c
}
