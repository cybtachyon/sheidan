// Package ticks schedules per-system execution on stream-driven
// ticks instead of a global game loop, per docs/architecture.md.
//
//   - onDemand: the system runs only when invoked directly (RPC or
//     view hydration in later tasks), never from the bus.
//   - onStream: the system runs once per message on Policy.Subject.
//   - throttled: messages on Policy.Subject accumulate in a bounded
//     ring buffer and are conflated: at most one execution per
//     1/maxHz interval, delivering only the latest pending message.
//     Bursts collapse instead of queueing unbounded work.
//
// Policy.Validate enforces the manifest rules from TASK-006: a
// subject is required for onStream and throttled, and maxHz must be
// positive for throttled.
package ticks

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cybtachyon/sheidan/bus"
)

// Mode selects how a system is triggered.
type Mode string

const (
	// ModeOnDemand runs only on direct invocation (RPC/view
	// hydration). It subscribes to nothing.
	ModeOnDemand Mode = "onDemand"
	// ModeOnStream runs once per message on Policy.Subject.
	ModeOnStream Mode = "onStream"
	// ModeThrottled conflates messages on Policy.Subject into at
	// most MaxHz executions per second.
	ModeThrottled Mode = "throttled"
)

// Policy declares how one system is scheduled. Name identifies the
// system to Scheduler.Invoke and to manifests; Subject and MaxHz are
// required only for the modes that use them.
type Policy struct {
	// Name is the unique system name.
	Name string
	// Mode is onDemand, onStream, or throttled.
	Mode Mode
	// Subject is the trigger subject for onStream and throttled.
	Subject string
	// MaxHz caps executions per second for throttled.
	MaxHz int
}

// Validate reports whether p is a well-formed scheduling policy.
func (p Policy) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("ticks: system name must not be empty")
	}
	switch p.Mode {
	case ModeOnDemand:
		// Subject and MaxHz are unused for onDemand.
	case ModeOnStream:
		if strings.TrimSpace(p.Subject) == "" {
			return fmt.Errorf("ticks: system %q: onStream requires a subject", p.Name)
		}
		if err := validateSubject(p.Subject); err != nil {
			return fmt.Errorf("ticks: system %q: %w", p.Name, err)
		}
	case ModeThrottled:
		if strings.TrimSpace(p.Subject) == "" {
			return fmt.Errorf("ticks: system %q: throttled requires a subject", p.Name)
		}
		if err := validateSubject(p.Subject); err != nil {
			return fmt.Errorf("ticks: system %q: %w", p.Name, err)
		}
		if p.MaxHz <= 0 {
			return fmt.Errorf("ticks: system %q: throttled requires maxHz > 0, got %d", p.Name, p.MaxHz)
		}
	default:
		return fmt.Errorf("ticks: system %q: unknown mode %q, want %q, %q, or %q",
			p.Name, p.Mode, ModeOnDemand, ModeOnStream, ModeThrottled)
	}
	return nil
}

// ValidateSubject checks a NATS subject pattern: non-empty dot
// tokens, with * and > only as whole tokens, and > only as the last
// token. This mirrors the server's subject grammar closely enough
// for manifest validation; the server remains authoritative. The
// plugin package reuses it for permission patterns so manifest
// subjects are checked by one grammar.
func ValidateSubject(subject string) error { return validateSubject(subject) }

// validateSubject checks a NATS subject pattern: non-empty dot
// tokens, with * and > only as whole tokens, and > only as the last
// token. This mirrors the server's subject grammar closely enough
// for manifest validation; the server remains authoritative.
func validateSubject(subject string) error {
	if subject == "" {
		return errors.New("subject must not be empty")
	}
	tokens := strings.Split(subject, ".")
	for i, token := range tokens {
		if token == "" {
			return fmt.Errorf("subject %q has an empty token", subject)
		}
		if token == "*" {
			continue
		}
		if token == ">" {
			if i != len(tokens)-1 {
				return fmt.Errorf("subject %q: > wildcard must be the last token", subject)
			}
			continue
		}
		if strings.ContainsAny(token, "*>") {
			return fmt.Errorf("subject %q: wildcard in token %q must be a whole token", subject, token)
		}
	}
	return nil
}

// Handler is invoked when a system's tick fires. subject and payload
// are the triggering message for onStream and throttled, and the
// caller-supplied values for onDemand.
type Handler func(subject string, payload []byte) error

// ErrUnknownSystem is returned by Invoke and Unregister for a name
// that is not registered.
var ErrUnknownSystem = errors.New("ticks: unknown system")

// ErrNotOnDemand is returned by Invoke for a system whose mode is
// not onDemand; streamed systems are triggered by the bus.
var ErrNotOnDemand = errors.New("ticks: system is not onDemand")

// Stats reports counters for one registered system.
type Stats struct {
	// Invocations counts handler calls.
	Invocations int64
	// Conflated counts pending messages dropped because a newer
	// message superseded them (throttled only).
	Conflated int64
	// HandlerErrors counts handler calls that returned an error.
	HandlerErrors int64
	// Pending is the number of messages currently in the throttled
	// ring buffer. Always 0 for onDemand and onStream.
	Pending int
}

type pendingMessage struct {
	subject string
	payload []byte
}

// entry holds one registered system's runtime state.
type entry struct {
	policy  Policy
	handler Handler

	sub bus.Subscription // nil for onDemand

	// Throttled state, guarded by mu.
	mu      sync.Mutex
	pending []pendingMessage // ring buffer, capacity MaxHz
	stopCh  chan struct{}    // closed by stop
	stopped bool

	invocations   atomic.Int64
	conflated     atomic.Int64
	handlerErrors atomic.Int64
}

// Scheduler owns the bus subscriptions and throttle workers for a
// set of systems. It is safe for concurrent use.
type Scheduler struct {
	bus bus.Bus

	mu      sync.Mutex
	entries map[string]*entry
	closed  bool
}

// New returns a Scheduler publishing and subscribing through b.
func New(b bus.Bus) *Scheduler {
	if b == nil {
		panic("ticks: New requires a non-nil bus")
	}
	return &Scheduler{bus: b, entries: make(map[string]*entry)}
}

// Register validates p and starts the system's tick. onStream and
// throttled systems subscribe to p.Subject; throttled systems also
// start a worker goroutine. Registering the same name twice, or
// registering after Close, returns an error.
func (s *Scheduler) Register(p Policy, handler Handler) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if handler == nil {
		return fmt.Errorf("ticks: system %q: handler must not be nil", p.Name)
	}
	e := &entry{policy: p, handler: handler}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("ticks: scheduler is closed")
	}
	if _, exists := s.entries[p.Name]; exists {
		s.mu.Unlock()
		return fmt.Errorf("ticks: system %q already registered", p.Name)
	}
	// Reserve the name before subscribing so a racing Register
	// cannot double-subscribe; roll back on subscribe failure.
	s.entries[p.Name] = e
	s.mu.Unlock()

	switch p.Mode {
	case ModeOnDemand:
		return nil
	case ModeOnStream:
		return s.subscribe(e, func(subject, _ string, payload []byte) error {
			e.invoke(subject, payload)
			return nil
		})
	case ModeThrottled:
		e.pending = make([]pendingMessage, 0, p.MaxHz)
		e.stopCh = make(chan struct{})
		if err := s.subscribe(e, func(subject, _ string, payload []byte) error {
			e.push(subject, payload)
			return nil
		}); err != nil {
			return err
		}
		go e.run(time.Second / time.Duration(p.MaxHz))
	}
	return nil
}

// subscribe binds handler for e.policy.Subject and records the
// subscription on e. A subscribe or bind failure rolls the
// registration back so a failed Register leaves no entry behind.
func (s *Scheduler) subscribe(e *entry, handler bus.Handler) error {
	sub, err := s.bus.Subscribe(e.policy.Subject, handler)
	if err != nil {
		s.remove(e.policy.Name)
		return err
	}
	if !e.bind(sub) {
		_ = sub.Unsubscribe()
		s.remove(e.policy.Name)
		return fmt.Errorf("ticks: system %q unregistered during registration", e.policy.Name)
	}
	return nil
}

// Unregister stops a system's tick: it unsubscribes from the bus and
// stops any throttle worker. Unregistering an unknown name returns
// ErrUnknownSystem.
func (s *Scheduler) Unregister(name string) error {
	s.mu.Lock()
	e, ok := s.entries[name]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrUnknownSystem, name)
	}
	delete(s.entries, name)
	s.mu.Unlock()
	return e.stop()
}

// Invoke runs an onDemand system synchronously with the caller's
// subject and payload. It returns ErrNotOnDemand for streamed
// systems and ErrUnknownSystem for unknown names.
func (s *Scheduler) Invoke(name, subject string, payload []byte) error {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownSystem, name)
	}
	if e.policy.Mode != ModeOnDemand {
		return fmt.Errorf("%w: %q is %s", ErrNotOnDemand, name, e.policy.Mode)
	}
	return e.call(subject, payload)
}

// Stats returns counters for a registered system.
func (s *Scheduler) Stats(name string) (Stats, bool) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return Stats{}, false
	}
	e.mu.Lock()
	pending := len(e.pending)
	e.mu.Unlock()
	return Stats{
		Invocations:   e.invocations.Load(),
		Conflated:     e.conflated.Load(),
		HandlerErrors: e.handlerErrors.Load(),
		Pending:       pending,
	}, true
}

// Names returns registered system names in sorted order.
func (s *Scheduler) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.entries))
	for name := range s.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Close unregisters every system and stops every worker. It is
// idempotent.
func (s *Scheduler) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	entries := make([]*entry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.entries = make(map[string]*entry)
	s.mu.Unlock()

	var firstErr error
	for _, e := range entries {
		if err := e.stop(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Scheduler) remove(name string) {
	s.mu.Lock()
	delete(s.entries, name)
	s.mu.Unlock()
}

// invoke records counters around a handler call, discarding the
// handler error: streamed triggers are bus callbacks that must not
// report handler errors back as delivery failures.
func (e *entry) invoke(subject string, payload []byte) {
	_ = e.call(subject, payload)
}

// call records counters and returns the handler error, for the
// synchronous onDemand path.
func (e *entry) call(subject string, payload []byte) error {
	e.invocations.Add(1)
	if err := e.handler(subject, payload); err != nil {
		e.handlerErrors.Add(1)
		return err
	}
	return nil
}

// push appends a message to the ring buffer, evicting the oldest
// message when the buffer is full. Evicted and superseded messages
// are counted as conflated.
func (e *entry) push(subject string, payload []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return
	}
	if len(e.pending) >= cap(e.pending) {
		// Ring is full: drop the oldest so the latest state wins.
		e.pending = append(e.pending[1:], pendingMessage{subject: subject, payload: payload})
		e.conflated.Add(1)
		return
	}
	e.pending = append(e.pending, pendingMessage{subject: subject, payload: payload})
}

// run is the throttled worker: every interval it drains the ring
// buffer and invokes the handler once with the latest message.
func (e *entry) run(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			e.drainLatest()
		}
	}
}

// drainLatest invokes the handler once with the newest pending
// message, discarding every older pending message as conflated.
func (e *entry) drainLatest() {
	e.mu.Lock()
	if len(e.pending) == 0 {
		e.mu.Unlock()
		return
	}
	latest := e.pending[len(e.pending)-1]
	dropped := int64(len(e.pending) - 1)
	e.pending = e.pending[:0]
	e.mu.Unlock()
	if dropped > 0 {
		e.conflated.Add(dropped)
	}
	e.invoke(latest.subject, latest.payload)
}

// bind records sub under e.mu, reporting false when the entry was
// already stopped by a racing Unregister, in which case the caller
// must unsubscribe sub itself.
func (e *entry) bind(sub bus.Subscription) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return false
	}
	e.sub = sub
	return true
}

// stop unsubscribes and halts the worker. It is safe to call more
// than once.
func (e *entry) stop() error {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return nil
	}
	e.stopped = true
	stopCh := e.stopCh
	sub := e.sub
	e.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if sub != nil {
		return sub.Unsubscribe()
	}
	return nil
}
