// Package bus is the NATS nervous system described in
// docs/architecture.md.
//
// In monolith mode the host boots an embedded nats-server with
// DontListen: true and connects to it in-process; JetStream is enabled
// with a file store under the app data directory so durable dirty
// payloads survive restarts. In distributed mode the host connects to
// an external NATS/JetStream cluster named by config.NATS.URL. Both
// modes expose the same Bus interface, so later tasks program against
// the interface only.
//
// This package uses the legacy JetStreamContext API from
// github.com/nats-io/nats.go (pinned v1.56.0), not the newer
// jetstream subpackage: the legacy PullSubscribe/Fetch/Ack shape maps
// directly onto the pull-consumer flush pipeline, and the pinned
// server (v2.15.4) supports both. The choice is recorded here because
// upstream marks the legacy API as deprecated guidance, not removal.
package bus

import (
	"context"
	"errors"
)

// Handler receives one published message. subject is the subject the
// message was published to; reply is the reply-to subject when the
// publisher requested a reply ("" otherwise), which a handler answers
// with Publish(reply, ...). Returning an error reports delivery
// failure: the bus drops the message for core subscriptions and counts
// it in NATSBus.DeliveryErrors, because a core NATS publisher has no
// acknowledgement channel.
type Handler func(subject, reply string, payload []byte) error

// Subscription is an active Subscribe registration. Unsubscribe is
// idempotent: calling it twice must not panic and reports the first
// call's result.
type Subscription interface {
	// Unsubscribe stops delivery of future messages.
	Unsubscribe() error
}

// Bus is the transport used by every later task: fire-and-forget
// publish, wildcard subscribe, and request/reply RPC.
type Bus interface {
	// Publish delivers payload to subject. Subjects use NATS dot
	// notation (e.g. "events.hardware.degraded"); wildcards are not
	// allowed in published subjects.
	Publish(subject string, payload []byte) error
	// Subscribe registers handler for subject, which may contain NATS
	// wildcards (* and >).
	Subscribe(subject string, handler Handler) (Subscription, error)
	// Request publishes payload to subject and waits for a reply
	// until ctx is done. A subject with no responder returns an
	// error instead of blocking until ctx expiry.
	Request(ctx context.Context, subject string, payload []byte) ([]byte, error)
	// Close shuts the connection down (and the embedded server, in
	// monolith mode). It is idempotent.
	Close() error
}

// DirtyStreamProvider is implemented by Bus implementations that back
// durable dirty payloads with JetStream. NewDirtyStream uses it so
// callers can work against the Bus interface.
type DirtyStreamProvider interface {
	// DirtyStream ensures the configured JetStream stream exists
	// and returns a pull consumer bound to it.
	DirtyStream(cfg DirtyStreamConfig) (DirtyStream, error)
}

// ErrClosed is returned by operations on a closed Bus or DirtyStream.
var ErrClosed = errors.New("bus: closed")

// ErrNotDirtyStreamProvider is returned by NewDirtyStream when the
// bus does not provide a durable JetStream stream.
var ErrNotDirtyStreamProvider = errors.New("bus: bus does not provide a JetStream dirty stream")

// NewDirtyStream returns a DirtyStream for b, or
// ErrNotDirtyStreamProvider when b is not a DirtyStreamProvider.
func NewDirtyStream(b Bus, cfg DirtyStreamConfig) (DirtyStream, error) {
	provider, ok := b.(DirtyStreamProvider)
	if !ok {
		return nil, ErrNotDirtyStreamProvider
	}
	return provider.DirtyStream(cfg)
}
