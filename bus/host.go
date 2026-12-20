package bus

import (
	"context"

	"github.com/cybtachyon/sheidan/sdk"
)

// Host adapts a Bus to sdk.HostAPI, the surface Go accelerators
// receive in Register(vm, host). It is the NATS-backed implementation
// TASK-003's sdk package was written against: accelerators compile
// against the interface, and a pool bound with this host talks to
// the real bus. The reply address of an inbound message is dropped
// here; request/reply is a bus-level concern, not an accelerator
// one.
type Host struct {
	bus      Bus
	ctx      context.Context
	profiler *sdk.Profiler
}

// NewHost returns a Host backed by b. A nil profiler creates a new
// one; a nil ctx means context.Background(). A nil bus is tolerated
// so a pool can be built before the bus exists, but Publish and
// Subscribe then fail with ErrClosed.
func NewHost(b Bus, ctx context.Context, profiler *sdk.Profiler) *Host {
	if ctx == nil {
		ctx = context.Background()
	}
	if profiler == nil {
		profiler = sdk.NewProfiler()
	}
	return &Host{bus: b, ctx: ctx, profiler: profiler}
}

// Context returns the context bound at construction.
func (h *Host) Context() context.Context { return h.ctx }

// Publish delivers payload to subject through the bus.
func (h *Host) Publish(subject string, payload []byte) error {
	if h.bus == nil {
		return ErrClosed
	}
	return h.bus.Publish(subject, payload)
}

// Subscribe registers handler for subject. The handler receives
// only subject and payload; the bus-level reply address is not
// exposed to accelerators.
func (h *Host) Subscribe(subject string, handler sdk.MessageHandler) (sdk.Subscription, error) {
	if h.bus == nil {
		return nil, ErrClosed
	}
	sub, err := h.bus.Subscribe(subject, func(subject, _ string, payload []byte) error {
		return handler(subject, payload)
	})
	if err != nil {
		return nil, err
	}
	return &hostSubscription{sub: sub}, nil
}

// Profiler returns the profiler bound at construction.
func (h *Host) Profiler() *sdk.Profiler { return h.profiler }

// Compile-time check that Host satisfies the accelerator surface.
var _ sdk.HostAPI = (*Host)(nil)

// hostSubscription adapts a bus.Subscription to sdk.Subscription.
type hostSubscription struct{ sub Subscription }

// Unsubscribe stops delivery of future messages.
func (s *hostSubscription) Unsubscribe() error { return s.sub.Unsubscribe() }
