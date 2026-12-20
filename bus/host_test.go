package bus_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/grafana/sobek"
)

func TestHostPublishSubscribe(t *testing.T) {
	b := testMonolith(t)
	host := bus.NewHost(b, nil, nil)
	if host.Context() == nil {
		t.Fatal("Host.Context() = nil")
	}
	if host.Profiler() == nil {
		t.Fatal("Host.Profiler() = nil")
	}

	received := make(chan string, 1)
	sub, err := host.Subscribe("events.hardware.>", func(subject string, payload []byte) error {
		received <- subject + "|" + string(payload)
		return nil
	})
	if err != nil {
		t.Fatalf("Host.Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	if err := host.Publish("events.hardware.degraded", []byte("WD-9")); err != nil {
		t.Fatalf("Host.Publish: %v", err)
	}
	select {
	case got := <-received:
		if got != "events.hardware.degraded|WD-9" {
			t.Fatalf("received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message received through host")
	}
}

func TestHostNilBusFailsClosed(t *testing.T) {
	host := bus.NewHost(nil, nil, nil)
	if err := host.Publish("x", nil); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("nil-bus Publish = %v, want ErrClosed", err)
	}
	if _, err := host.Subscribe("x", func(string, []byte) error { return nil }); !errors.Is(err, bus.ErrClosed) {
		t.Fatalf("nil-bus Subscribe = %v, want ErrClosed", err)
	}
}

// TestPoolAcceleratorPublishesThroughBus is the TASK-003/TASK-004
// seam: an accelerator bound via sdk.Options.Accelerators uses
// sdk.HostAPI.Publish, and the bus host delivers it to a real
// subscriber on the embedded server.
func TestPoolAcceleratorPublishesThroughBus(t *testing.T) {
	b := testMonolith(t)
	received := make(chan []byte, 1)
	sub, err := b.Subscribe("events.hardware.degraded", func(_ string, _ string, payload []byte) error {
		received <- payload
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	pool, err := sdk.NewPool(sdk.Options{
		Size: 1,
		Host: bus.NewHost(b, nil, nil),
		Accelerators: []sdk.Accelerator{{
			Name: "PublishDegraded",
			Register: func(vm *sobek.Runtime, host sdk.HostAPI) error {
				return sdk.BindAccelerator(vm, "PublishDegraded", func(serial string) error {
					return host.Publish("events.hardware.degraded", []byte(serial))
				})
			},
		}},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	if _, err := pool.Call(context.Background(), "PublishDegraded", "WD-42"); err != nil {
		t.Fatalf("Call PublishDegraded: %v", err)
	}
	select {
	case got := <-received:
		if string(got) != "WD-42" {
			t.Fatalf("received %q, want WD-42", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("accelerator publish did not reach bus subscriber")
	}
}
