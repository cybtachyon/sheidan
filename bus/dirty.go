package bus

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	nats "github.com/nats-io/nats.go"
)

// DefaultDirtyStreamName is the JetStream stream name used when
// DirtyStreamConfig.Name is unset.
const DefaultDirtyStreamName = "SHEIDAN_DIRTY"

// DefaultDirtySubject is the stream subject when
// DirtyStreamConfig.Subject is unset. Dirty payloads publish to
// concrete subjects under it, e.g. "sheidan.dirty.notes.note-1".
const DefaultDirtySubject = "sheidan.dirty.>"

// DefaultDirtyConsumer is the durable pull-consumer name when
// DirtyStreamConfig.Consumer is unset.
const DefaultDirtyConsumer = "sheidan-persister"

// DefaultDirtyAckWait is the time a fetched dirty message may sit
// un-ACKed before JetStream redelivers it.
const DefaultDirtyAckWait = 30 * time.Second

// dirtyMaxAckPending caps un-ACKed fetched messages on the durable
// pull consumer, bounding how much a stalled persister can hold.
const dirtyMaxAckPending = 256

// DirtyStreamConfig configures the JetStream stream backing dirty
// payloads. Zero values select defaults; see each field.
type DirtyStreamConfig struct {
	// Name is the JetStream stream name. Unset means
	// DefaultDirtyStreamName.
	Name string
	// Subject is the stream's subject pattern. Unset means
	// DefaultDirtySubject.
	Subject string
	// Consumer is the durable pull-consumer name. Unset means
	// DefaultDirtyConsumer. Durability is the point: an un-ACKed
	// message survives a host restart and is redelivered.
	Consumer string
	// AckWait is how long a fetched message may go un-ACKed before
	// redelivery. Unset means DefaultDirtyAckWait.
	AckWait time.Duration
	// MaxMsgs caps stored messages; 0 means unlimited.
	MaxMsgs int64
}

// Normalized returns cfg with defaults applied.
func (c DirtyStreamConfig) Normalized() DirtyStreamConfig {
	if strings.TrimSpace(c.Name) == "" {
		c.Name = DefaultDirtyStreamName
	}
	if strings.TrimSpace(c.Subject) == "" {
		c.Subject = DefaultDirtySubject
	}
	if strings.TrimSpace(c.Consumer) == "" {
		c.Consumer = DefaultDirtyConsumer
	}
	if c.AckWait <= 0 {
		c.AckWait = DefaultDirtyAckWait
	}
	return c
}

// DirtyMessage is one durable dirty payload fetched from a
// DirtyStream. The consumer must Ack it only after the payload is
// durably applied (TASK-005 commits a transaction, then ACKs); Nak
// redelivers it and Term drops it permanently.
type DirtyMessage struct {
	subject string
	data    []byte
	msg     *nats.Msg
}

// Subject returns the subject the payload was published to.
func (m *DirtyMessage) Subject() string { return m.subject }

// Data returns a copy of the payload bytes.
func (m *DirtyMessage) Data() []byte {
	out := make([]byte, len(m.data))
	copy(out, m.data)
	return out
}

// Ack marks the message as applied. It is only meaningful once, from
// the goroutine that fetched the message.
func (m *DirtyMessage) Ack() error { return m.settle("ack", func() error { return m.msg.Ack() }) }

// Nak marks the message for immediate redelivery.
func (m *DirtyMessage) Nak() error { return m.settle("nak", func() error { return m.msg.Nak() }) }

// Term drops the message permanently without redelivery.
func (m *DirtyMessage) Term() error { return m.settle("term", func() error { return m.msg.Term() }) }

// settle runs one JetStream acknowledgement operation, wrapping any
// failure with the operation name and subject.
func (m *DirtyMessage) settle(op string, fn func() error) error {
	if err := fn(); err != nil {
		return fmt.Errorf("bus: %s dirty message %q: %w", op, m.subject, err)
	}
	return nil
}

// DirtyStream is a durable, JetStream-backed queue for dirty
// payloads. Publish is synchronous: it returns only after JetStream
// has stored the message. Fetch pulls a batch for this stream's
// durable consumer, blocking until batch messages arrive or ctx is
// done. It is safe for concurrent use, though a single consumer
// goroutine is the intended shape.
type DirtyStream interface {
	// Publish stores payload under a concrete subject matched by
	// the stream's subject pattern.
	Publish(subject string, payload []byte) error
	// Fetch pulls up to batch messages, blocking until batch
	// messages are available or ctx is done. Pass a deadline: a
	// context without one falls back to the JetStream client's
	// default wait (5s in the pinned nats.go). It returns the
	// messages received so far plus ctx.Err() when ctx ends first;
	// an empty result with nil error means no messages arrived and
	// the fetch was not interrupted.
	Fetch(ctx context.Context, batch int) ([]*DirtyMessage, error)
	// Close unsubscribes the pull consumer. It is idempotent.
	Close() error
}

// jetStreamDirtyStream is the DirtyStream implementation over the
// legacy JetStreamContext. It is a real JetStream stream with a file
// store in monolith mode (or whatever storage the external server
// uses in distributed mode), not an in-process queue.
type jetStreamDirtyStream struct {
	bus  *NATSBus
	js   nats.JetStreamContext
	cfg  DirtyStreamConfig
	mu   sync.Mutex
	sub  *nats.Subscription
	done bool
}

// DirtyStream ensures the configured JetStream stream exists and
// returns a DirtyStream with a durable pull consumer bound to it.
// Re-calling with the same config updates the stream and rebinds;
// messages already stored are preserved.
func (b *NATSBus) DirtyStream(cfg DirtyStreamConfig) (DirtyStream, error) {
	cfg = cfg.Normalized()
	nc, err := b.conn()
	if err != nil {
		return nil, err
	}
	js, err := nc.JetStream()
	if err != nil {
		return nil, fmt.Errorf("bus: jetstream context: %w", err)
	}
	streamCfg := &nats.StreamConfig{
		Name:        cfg.Name,
		Description: "Sheidan durable dirty payloads",
		Subjects:    []string{cfg.Subject},
		Storage:     nats.FileStorage,
		MaxMsgs:     cfg.MaxMsgs,
	}
	if _, err := js.StreamInfo(cfg.Name); err != nil {
		if !errors.Is(err, nats.ErrStreamNotFound) {
			return nil, fmt.Errorf("bus: stream info %q: %w", cfg.Name, err)
		}
		if _, err := js.AddStream(streamCfg); err != nil {
			return nil, fmt.Errorf("bus: add stream %q: %w", cfg.Name, err)
		}
	} else if _, err := js.UpdateStream(streamCfg); err != nil {
		return nil, fmt.Errorf("bus: update stream %q: %w", cfg.Name, err)
	}
	sub, err := js.PullSubscribe(cfg.Subject, cfg.Consumer,
		nats.AckWait(nats.AckWait(cfg.AckWait)),
		nats.MaxAckPending(dirtyMaxAckPending),
	)
	if err != nil {
		return nil, fmt.Errorf("bus: pull subscribe %q: %w", cfg.Subject, err)
	}
	return &jetStreamDirtyStream{bus: b, js: js, cfg: cfg, sub: sub}, nil
}

// Publish stores payload durably under a concrete subject matched by
// the stream's subject pattern.
func (d *jetStreamDirtyStream) Publish(subject string, payload []byte) error {
	if strings.TrimSpace(subject) == "" {
		return errors.New("bus: dirty publish subject must not be empty")
	}
	if strings.ContainsAny(subject, "*>") {
		return fmt.Errorf("bus: dirty publish subject %q must be concrete, not a wildcard", subject)
	}
	if err := d.closedErr(); err != nil {
		return err
	}
	if _, err := d.js.Publish(subject, payload); err != nil {
		return fmt.Errorf("bus: dirty publish %q: %w", subject, err)
	}
	return nil
}

// Fetch pulls up to batch messages for the durable consumer.
func (d *jetStreamDirtyStream) Fetch(ctx context.Context, batch int) ([]*DirtyMessage, error) {
	if ctx == nil {
		return nil, errors.New("bus: dirty fetch context must not be nil")
	}
	if batch < 1 {
		return nil, fmt.Errorf("bus: dirty fetch batch %d must be at least 1", batch)
	}
	if err := d.closedErr(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	sub := d.sub
	d.mu.Unlock()
	msgs, err := sub.Fetch(batch, nats.ContextOpt{Context: ctx})
	if len(msgs) == 0 {
		// Fetch returns ctx.Err() when the deadline fires before
		// any message arrives; surface it (or nil when the fetch
		// completed cleanly with an empty batch).
		return nil, err
	}
	out := make([]*DirtyMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, &DirtyMessage{subject: m.Subject, data: m.Data, msg: m})
	}
	if err != nil {
		// Partial batch before ctx ended: hand the messages back
		// with the error so the caller can still Ack them.
		return out, err
	}
	return out, nil
}

// Close unsubscribes the pull consumer. A durable consumer that
// already existed before this DirtyStream bound to it is left in
// place by the client, preserving un-ACKed messages.
func (d *jetStreamDirtyStream) Close() error {
	d.mu.Lock()
	if d.done {
		d.mu.Unlock()
		return nil
	}
	d.done = true
	sub := d.sub
	d.mu.Unlock()
	if sub == nil {
		return nil
	}
	return sub.Unsubscribe()
}

func (d *jetStreamDirtyStream) closedErr() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		return ErrClosed
	}
	return nil
}
