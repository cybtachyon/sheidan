// Package sdk is the host API surface shared by Go accelerators and
// the Sobek runtime pool.
//
// Plugin Go modules bind accelerators with the shape from
// docs/architecture.md:
//
//	func Register(vm *sobek.Runtime, host sdk.HostAPI) {
//		vm.Set("ParseAndScoreSmartJSON", func(raw []byte) map[string]any { ... })
//	}
//
// The pool in this package applies that registration to every fresh
// runtime it hands out. The bus behind Publish and Subscribe is the
// NATS-backed implementation added in TASK-004; this package defines
// only the transport-agnostic interface, so accelerators compile and
// test against a fake host before any bus exists.
//
// Reset strategy (documented because Sobek has no reset API): a
// sobek.Runtime cannot be cleaned back to a pristine state. `var` and
// function declarations create non-configurable properties on the
// global object, and `let`/`const` live in a per-runtime lexical
// stash that survives even SetGlobalObject (verified against the
// pinned Sobek version). The Pool therefore discards a checked-out
// runtime on Release and puts a freshly created, re-bound runtime
// into the pool. A checkout never sees another checkout's globals;
// the cost is one sobek.New() per Release, which is cheap because
// Sobek caches its prototype templates.
package sdk

import (
	"context"
	"errors"
)

// MessageHandler receives one published message. Returning an error
// reports delivery failure to the publisher's caller; the bus
// implementation decides whether to retry or drop.
type MessageHandler func(subject string, payload []byte) error

// Subscription is an active Subscribe registration. Unsubscribe is
// idempotent-safe to call once; calling it twice must not panic.
type Subscription interface {
	// Unsubscribe stops delivery of future messages.
	Unsubscribe() error
}

// HostAPI is the narrow surface Go accelerators may use. It is passed
// to Register functions exactly as in docs/architecture.md and must
// not grow a second, divergent binding style.
type HostAPI interface {
	// Context returns the host context for the current invocation.
	// Implementations return context.Background() when no request
	// context is active.
	Context() context.Context
	// Publish delivers payload to subject. Subjects use NATS dot
	// notation (e.g. "events.hardware.degraded").
	Publish(subject string, payload []byte) error
	// Subscribe registers handler for subject, which may contain
	// NATS wildcards (* and >).
	Subscribe(subject string, handler MessageHandler) (Subscription, error)
	// Profiler returns the process-wide system profiler so
	// accelerators can record work that bypasses a JS invocation.
	Profiler() *Profiler
}

// ErrNoHost is returned by the stub host used when a Pool is created
// with a nil HostAPI.
var ErrNoHost = errors.New("sdk: no host bound to this pool")

// stubHost is the HostAPI used when Options.Host is nil. Context and
// Profiler work; bus operations fail with ErrNoHost instead of
// silently dropping messages.
type stubHost struct {
	profiler *Profiler
}

// Context returns context.Background().
func (h *stubHost) Context() context.Context { return context.Background() }

// Publish always returns ErrNoHost.
func (h *stubHost) Publish(subject string, payload []byte) error { return ErrNoHost }

// Subscribe always returns ErrNoHost.
func (h *stubHost) Subscribe(subject string, handler MessageHandler) (Subscription, error) {
	return nil, ErrNoHost
}

// Profiler returns the pool's profiler.
func (h *stubHost) Profiler() *Profiler { return h.profiler }
