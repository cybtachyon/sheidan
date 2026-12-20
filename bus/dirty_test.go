package bus_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
)

func testDirtyStream(t *testing.T) bus.DirtyStream {
	t.Helper()
	b := testMonolith(t)
	ds, err := bus.NewDirtyStream(b, bus.DirtyStreamConfig{})
	if err != nil {
		t.Fatalf("NewDirtyStream: %v", err)
	}
	t.Cleanup(func() { _ = ds.Close() })
	return ds
}

func TestDirtyStreamPublishFetchAck(t *testing.T) {
	ds := testDirtyStream(t)

	for _, payload := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		if err := ds.Publish("sheidan.dirty.notes.note-1", []byte(payload)); err != nil {
			t.Fatalf("dirty Publish: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msgs, err := ds.Fetch(ctx, 10)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("Fetch returned %d messages, want 3", len(msgs))
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.Subject() != "sheidan.dirty.notes.note-1" {
			t.Errorf("message subject = %q", m.Subject())
		}
		seen[string(m.Data())] = true
		if err := m.Ack(); err != nil {
			t.Fatalf("Ack: %v", err)
		}
	}
	for _, want := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		if !seen[want] {
			t.Errorf("missing payload %s", want)
		}
	}

	// ACKed messages are not redelivered.
	ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	msgs, err = ds.Fetch(ctx, 10)
	if len(msgs) != 0 {
		t.Fatalf("Fetch after Ack returned %d messages, want 0", len(msgs))
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Fetch after Ack error = %v, want DeadlineExceeded", err)
	}
}

func TestDirtyStreamNakRedelivers(t *testing.T) {
	ds := testDirtyStream(t)
	if err := ds.Publish("sheidan.dirty.notes.note-2", []byte("redeliver-me")); err != nil {
		t.Fatalf("dirty Publish: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msgs, err := ds.Fetch(ctx, 1)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("first Fetch = %d messages, %v; want 1, nil", len(msgs), err)
	}
	if err := msgs[0].Nak(); err != nil {
		t.Fatalf("Nak: %v", err)
	}

	// The NAKed message comes back; ACK it this time.
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msgs, err = ds.Fetch(ctx, 1)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("second Fetch = %d messages, %v; want 1, nil", len(msgs), err)
	}
	if string(msgs[0].Data()) != "redeliver-me" {
		t.Fatalf("redelivered payload = %q", msgs[0].Data())
	}
	if err := msgs[0].Ack(); err != nil {
		t.Fatalf("Ack: %v", err)
	}
}

func TestDirtyStreamPublishOutsideStreamErrors(t *testing.T) {
	ds := testDirtyStream(t)
	if err := ds.Publish("events.hardware.degraded", []byte("x")); err == nil {
		t.Fatal("Publish outside stream subject = nil error, want JetStream rejection")
	}
	if err := ds.Publish("sheidan.dirty.*", []byte("x")); err == nil {
		t.Fatal("wildcard dirty Publish = nil error")
	}
	if err := ds.Publish("", []byte("x")); err == nil {
		t.Fatal("empty dirty Publish = nil error")
	}
}

func TestDirtyStreamFetchValidationAndClose(t *testing.T) {
	ds := testDirtyStream(t)
	if _, err := ds.Fetch(context.Background(), 0); err == nil {
		t.Fatal("Fetch batch 0 = nil error")
	}
	if _, err := ds.Fetch(nil, 1); err == nil {
		t.Fatal("Fetch nil ctx = nil error")
	}
	if err := ds.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := ds.Close(); err != nil {
		t.Fatalf("second Close: %v, want idempotent nil", err)
	}
	if err := ds.Publish("sheidan.dirty.notes.note-1", nil); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("Publish after Close = %v, want ErrClosed", err)
	}
	if _, err := ds.Fetch(context.Background(), 1); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("Fetch after Close = %v, want ErrClosed", err)
	}
}

func TestDirtyStreamConfigDefaults(t *testing.T) {
	cfg := bus.DirtyStreamConfig{}.Normalized()
	if cfg.Name != bus.DefaultDirtyStreamName || cfg.Subject != bus.DefaultDirtySubject ||
		cfg.Consumer != bus.DefaultDirtyConsumer || cfg.AckWait != bus.DefaultDirtyAckWait {
		t.Fatalf("Normalized defaults = %+v", cfg)
	}
}

func TestNewDirtyStreamNonProvider(t *testing.T) {
	if _, err := bus.NewDirtyStream(fakeBus{}, bus.DirtyStreamConfig{}); !errors.Is(err, bus.ErrNotDirtyStreamProvider) {
		t.Fatalf("NewDirtyStream(fake) = %v, want ErrNotDirtyStreamProvider", err)
	}
}

// fakeBus is a Bus without JetStream support.
type fakeBus struct{}

func (fakeBus) Publish(string, []byte) error                            { return nil }
func (fakeBus) Subscribe(string, bus.Handler) (bus.Subscription, error) { return nil, nil }
func (fakeBus) Request(context.Context, string, []byte) ([]byte, error) { return nil, nil }
func (fakeBus) Close() error                                            { return nil }
