// Package interest implements server-side interest-based sync for
// Pinia stores, per docs/architecture.md.
//
// A view subscribing to pinia.sync.<plugin>.<scope>.> registers
// interest in that plugin/scope; unsubscribing removes it. The
// server keeps one underlying bus subscription per (plugin, scope)
// while at least one view holds interest, and publishers fan out
// only while interest is active: publishing to a scope nobody is
// watching is a no-op rather than a bus message. Client-side
// subscription helpers belong to TASK-008; this package owns the
// subject scheme and the server-side registry.
package interest

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cybtachyon/sheidan/bus"
)

// Prefix is the fixed head of every sync subject.
const Prefix = "pinia.sync"

// SyncSubject returns the interest pattern for plugin and scope:
// pinia.sync.<plugin>.<scope>.>
func SyncSubject(plugin, scope string) (string, error) {
	if err := validateToken("plugin", plugin); err != nil {
		return "", err
	}
	if err := validateToken("scope", scope); err != nil {
		return "", err
	}
	return Prefix + "." + plugin + "." + scope + ".>", nil
}

// ConcreteSubject returns the subject a publisher uses for one
// synced key within plugin/scope: pinia.sync.<plugin>.<scope>.<key>.
// key is one subject token (no dots or wildcards); an EntityID is
// passed verbatim since its colons are legal in NATS subjects.
func ConcreteSubject(plugin, scope, key string) (string, error) {
	if err := validateToken("plugin", plugin); err != nil {
		return "", err
	}
	if err := validateToken("scope", scope); err != nil {
		return "", err
	}
	if err := validateToken("key", key); err != nil {
		return "", err
	}
	return Prefix + "." + plugin + "." + scope + "." + key, nil
}

// ParseSyncSubject splits a sync interest pattern into its plugin
// and scope. It reports ok false for anything that is not exactly
// pinia.sync.<plugin>.<scope>.>
func ParseSyncSubject(subject string) (plugin, scope string, ok bool) {
	tokens := strings.Split(subject, ".")
	if len(tokens) != 5 || tokens[0] != "pinia" || tokens[1] != "sync" || tokens[4] != ">" {
		return "", "", false
	}
	if err := validateToken("plugin", tokens[2]); err != nil {
		return "", "", false
	}
	if err := validateToken("scope", tokens[3]); err != nil {
		return "", "", false
	}
	return tokens[2], tokens[3], true
}

// Key identifies one (plugin, scope) interest group.
type Key struct {
	// Plugin is the plugin namespace, e.g. "notes".
	Plugin string
	// Scope is the view scope within the plugin, e.g. "main".
	Scope string
}

func (k Key) String() string { return k.Plugin + "/" + k.Scope }

// Registry tracks active interests and fans messages out to the
// views holding them. It is safe for concurrent use.
type Registry struct {
	bus bus.Bus

	mu     sync.Mutex
	groups map[Key]*group
	nextID atomic.Uint64
	closed bool
	errs   atomic.Int64
}

// group holds the handlers for one Key and the shared bus
// subscription they fan out from.
type group struct {
	sub      bus.Subscription
	handlers map[uint64]bus.Handler
}

// New returns a Registry publishing and subscribing through b.
func New(b bus.Bus) *Registry {
	if b == nil {
		panic("interest: New requires a non-nil bus")
	}
	return &Registry{bus: b, groups: make(map[Key]*group)}
}

// Subscribe registers handler for pinia.sync.<plugin>.<scope>.> and
// returns a Subscription whose Unsubscribe removes this view's
// interest. The first subscriber for a Key creates the underlying
// bus subscription; later subscribers share it. When the last
// subscriber unsubscribes, the bus subscription is torn down.
func (r *Registry) Subscribe(plugin, scope string, handler bus.Handler) (bus.Subscription, error) {
	if handler == nil {
		return nil, errors.New("interest: handler must not be nil")
	}
	pattern, err := SyncSubject(plugin, scope)
	if err != nil {
		return nil, err
	}
	key := Key{Plugin: plugin, Scope: scope}
	id := r.nextID.Add(1)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("interest: registry is closed")
	}
	g, ok := r.groups[key]
	if !ok {
		// Create the shared subscription outside the lock? The
		// underlying handler needs r, so build it first, then
		// subscribe while holding mu to keep first-subscriber
		// creation atomic. Subscribe is a local in-process call
		// in monolith mode; blocking mu briefly is acceptable
		// and avoids two shared subscriptions for one Key.
		sub, err := r.bus.Subscribe(pattern, func(subject, reply string, payload []byte) error {
			return r.fanout(key, subject, reply, payload)
		})
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		g = &group{sub: sub, handlers: make(map[uint64]bus.Handler)}
		r.groups[key] = g
	}
	g.handlers[id] = handler
	r.mu.Unlock()
	return &subscription{reg: r, key: key, id: id}, nil
}

// Publish delivers payload to one concrete sync subject, but only
// while at least one view holds interest in (plugin, scope). With
// no active interest it returns nil without touching the bus:
// there is nobody to fan out to.
func (r *Registry) Publish(plugin, scope, key string, payload []byte) error {
	subject, err := ConcreteSubject(plugin, scope, key)
	if err != nil {
		return err
	}
	r.mu.Lock()
	_, active := r.groups[Key{Plugin: plugin, Scope: scope}]
	r.mu.Unlock()
	if !active {
		return nil
	}
	return r.bus.Publish(subject, payload)
}

// HasInterest reports whether at least one view is subscribed to
// (plugin, scope).
func (r *Registry) HasInterest(plugin, scope string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.groups[Key{Plugin: plugin, Scope: scope}]
	return ok
}

// Count returns how many views hold interest in (plugin, scope).
func (r *Registry) Count(plugin, scope string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g, ok := r.groups[Key{Plugin: plugin, Scope: scope}]; ok {
		return len(g.handlers)
	}
	return 0
}

// Interests returns the active (plugin, scope) groups, sorted by
// plugin then scope.
func (r *Registry) Interests() []Key {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make([]Key, 0, len(r.groups))
	for k := range r.groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Plugin != keys[j].Plugin {
			return keys[i].Plugin < keys[j].Plugin
		}
		return keys[i].Scope < keys[j].Scope
	})
	return keys
}

// DeliveryErrors reports how many handler invocations during fan-out
// returned an error.
func (r *Registry) DeliveryErrors() int64 { return r.errs.Load() }

// Close unsubscribes every shared bus subscription. It is idempotent.
func (r *Registry) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	groups := make([]*group, 0, len(r.groups))
	for _, g := range r.groups {
		groups = append(groups, g)
	}
	r.groups = make(map[Key]*group)
	r.mu.Unlock()

	var firstErr error
	for _, g := range groups {
		if err := g.sub.Unsubscribe(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// fanout invokes every handler currently registered for key with the
// message. Handlers are snapshotted under the lock and invoked
// outside it, so a handler may unsubscribe without deadlocking.
// The first handler error is returned after all handlers run.
func (r *Registry) fanout(key Key, subject, reply string, payload []byte) error {
	r.mu.Lock()
	g, ok := r.groups[key]
	if !ok {
		r.mu.Unlock()
		return nil
	}
	handlers := make([]bus.Handler, 0, len(g.handlers))
	for _, h := range g.handlers {
		handlers = append(handlers, h)
	}
	r.mu.Unlock()

	var firstErr error
	for _, h := range handlers {
		if err := h(subject, reply, payload); err != nil {
			r.errs.Add(1)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// unsubscribe removes one handler; when the group empties it tears
// down the shared bus subscription.
func (r *Registry) unsubscribe(key Key, id uint64) error {
	r.mu.Lock()
	g, ok := r.groups[key]
	if !ok {
		r.mu.Unlock()
		return nil
	}
	delete(g.handlers, id)
	if len(g.handlers) > 0 {
		r.mu.Unlock()
		return nil
	}
	delete(r.groups, key)
	sub := g.sub
	r.mu.Unlock()
	return sub.Unsubscribe()
}

// subscription is a view's handle on one interest registration.
// Unsubscribe is idempotent.
type subscription struct {
	once sync.Once
	reg  *Registry
	key  Key
	id   uint64
	err  error
}

// Unsubscribe removes this view's interest. Removing the last view
// of a (plugin, scope) group unsubscribes from the bus.
func (s *subscription) Unsubscribe() error {
	s.once.Do(func() { s.err = s.reg.unsubscribe(s.key, s.id) })
	return s.err
}

// validateToken checks a single NATS subject token used for plugin,
// scope, and key: non-empty, no dots, wildcards, whitespace, or
// control characters.
func validateToken(what, token string) error {
	if token == "" {
		return fmt.Errorf("interest: %s must not be empty", what)
	}
	for _, r := range token {
		switch {
		case r == '.' || r == '*' || r == '>' || r == ' ' || r == '\t':
			return fmt.Errorf("interest: %s %q must be a single subject token without dots or wildcards", what, token)
		default:
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("interest: %s %q contains a control character", what, token)
			}
		}
	}
	return nil
}
