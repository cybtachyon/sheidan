package ticks_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/ticks"
)

// testScheduler returns a Scheduler over a fresh embedded bus.
func testScheduler(t *testing.T) (*ticks.Scheduler, *bus.NATSBus) {
	t.Helper()
	b, err := bus.NewMonolith(bus.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewMonolith: %v", err)
	}
	s := ticks.New(b)
	t.Cleanup(func() {
		_ = s.Close()
		_ = b.Close()
	})
	return s, b
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPolicyValidation(t *testing.T) {
	valid := []ticks.Policy{
		{Name: "OnDemand", Mode: ticks.ModeOnDemand},
		{Name: "Stream", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.>"},
		{Name: "Throttled", Mode: ticks.ModeThrottled, Subject: "telemetry.smartctl.>", MaxHz: 10},
		{Name: "StreamSingle", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.*"},
	}
	for _, p := range valid {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", p, err)
		}
	}

	invalid := []ticks.Policy{
		{Name: "", Mode: ticks.ModeOnDemand},
		{Name: "BadMode", Mode: ticks.Mode("polling")},
		{Name: "NoSubject", Mode: ticks.ModeOnStream},
		{Name: "NoSubject", Mode: ticks.ModeThrottled, MaxHz: 5},
		{Name: "NoHz", Mode: ticks.ModeThrottled, Subject: "a.b"},
		{Name: "ZeroHz", Mode: ticks.ModeThrottled, Subject: "a.b", MaxHz: 0},
		{Name: "NegativeHz", Mode: ticks.ModeThrottled, Subject: "a.b", MaxHz: -3},
		{Name: "BadSubject", Mode: ticks.ModeOnStream, Subject: "a..b"},
		{Name: "BadWildcard", Mode: ticks.ModeOnStream, Subject: "a.>.b"},
		{Name: "BadPartial", Mode: ticks.ModeOnStream, Subject: "a.b*"},
	}
	for _, p := range invalid {
		if err := p.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want error", p)
		}
	}
}

func TestRegisterValidationAndDuplicates(t *testing.T) {
	s, _ := testScheduler(t)
	if err := s.Register(ticks.Policy{Name: "X", Mode: ticks.ModeOnStream}, func(string, []byte) error { return nil }); err == nil {
		t.Fatal("Register invalid policy = nil error")
	}
	if err := s.Register(ticks.Policy{Name: "X", Mode: ticks.ModeOnDemand}, nil); err == nil {
		t.Fatal("Register nil handler = nil error")
	}
	if err := s.Register(ticks.Policy{Name: "X", Mode: ticks.ModeOnDemand}, func(string, []byte) error { return nil }); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := s.Register(ticks.Policy{Name: "X", Mode: ticks.ModeOnDemand}, func(string, []byte) error { return nil }); err == nil {
		t.Fatal("duplicate Register = nil error")
	}
	if err := s.Unregister("missing"); !errors.Is(err, ticks.ErrUnknownSystem) {
		t.Fatalf("Unregister missing = %v, want ErrUnknownSystem", err)
	}
	if got := s.Names(); len(got) != 1 || got[0] != "X" {
		t.Fatalf("Names = %v", got)
	}
}

func TestOnDemandInvoke(t *testing.T) {
	s, _ := testScheduler(t)
	var mu sync.Mutex
	var got []string
	if err := s.Register(ticks.Policy{Name: "Discover", Mode: ticks.ModeOnDemand}, func(subject string, payload []byte) error {
		mu.Lock()
		got = append(got, subject+"|"+string(payload))
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := s.Invoke("Discover", "rpc.discover", []byte("repo-1")); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != "rpc.discover|repo-1" {
		t.Fatalf("handler got %v", got)
	}
	if err := s.Invoke("missing", "", nil); !errors.Is(err, ticks.ErrUnknownSystem) {
		t.Fatalf("Invoke missing = %v, want ErrUnknownSystem", err)
	}
}

func TestOnDemandHandlerErrorPropagates(t *testing.T) {
	s, _ := testScheduler(t)
	want := errors.New("discovery failed")
	_ = s.Register(ticks.Policy{Name: "Fail", Mode: ticks.ModeOnDemand}, func(string, []byte) error {
		return want
	})
	if err := s.Invoke("Fail", "", nil); !errors.Is(err, want) {
		t.Fatalf("Invoke = %v, want %v", err, want)
	}
	stats, ok := s.Stats("Fail")
	if !ok || stats.Invocations != 1 || stats.HandlerErrors != 1 {
		t.Fatalf("Stats = %+v, %v", stats, ok)
	}
}

func TestInvokeStreamedSystemRejected(t *testing.T) {
	s, b := testScheduler(t)
	_ = s.Register(ticks.Policy{Name: "Ingest", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.>"}, func(string, []byte) error { return nil })
	if err := s.Invoke("Ingest", "telemetry.smartctl.h.d", nil); !errors.Is(err, ticks.ErrNotOnDemand) {
		t.Fatalf("Invoke onStream = %v, want ErrNotOnDemand", err)
	}
	_ = b
}

func TestOnStreamFiresPerMessage(t *testing.T) {
	s, b := testScheduler(t)
	var count atomic.Int64
	var mu sync.Mutex
	var payloads []string
	if err := s.Register(ticks.Policy{Name: "Ingest", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.>"}, func(subject string, payload []byte) error {
		count.Add(1)
		mu.Lock()
		payloads = append(payloads, subject+"|"+string(payload))
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := b.Publish(fmt.Sprintf("telemetry.smartctl.host%d.disk0", i), []byte(fmt.Sprint(i))); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}
	waitFor(t, 3*time.Second, "3 onStream invocations", func() bool { return count.Load() >= 3 })
	mu.Lock()
	defer mu.Unlock()
	if len(payloads) != 3 {
		t.Fatalf("payloads = %v", payloads)
	}
	stats, _ := s.Stats("Ingest")
	if stats.Invocations != 3 {
		t.Fatalf("Stats.Invocations = %d, want 3", stats.Invocations)
	}
}

func TestOnStreamUnregisterStopsDelivery(t *testing.T) {
	s, b := testScheduler(t)
	var count atomic.Int64
	_ = s.Register(ticks.Policy{Name: "Ingest", Mode: ticks.ModeOnStream, Subject: "telemetry.smartctl.>"}, func(string, []byte) error {
		count.Add(1)
		return nil
	})
	_ = b.Publish("telemetry.smartctl.h.d", nil)
	waitFor(t, 3*time.Second, "first invocation", func() bool { return count.Load() >= 1 })
	if err := s.Unregister("Ingest"); err != nil {
		t.Fatalf("Unregister: %v", err)
	}
	before := count.Load()
	_ = b.Publish("telemetry.smartctl.h.d", nil)
	_ = b.Publish("telemetry.smartctl.h.d", nil)
	// Give any (incorrect) delivery a chance to land.
	time.Sleep(200 * time.Millisecond)
	if count.Load() != before {
		t.Fatalf("invocations after Unregister = %d, want %d", count.Load(), before)
	}
}

// TestThrottledConflatesBurst publishes far more than maxHz messages
// in one window and requires the burst to collapse to at most maxHz
// executions, delivering only the latest payload.
func TestThrottledConflatesBurst(t *testing.T) {
	s, b := testScheduler(t)
	var mu sync.Mutex
	var payloads []string
	const maxHz = 5
	if err := s.Register(ticks.Policy{
		Name: "Telemetry", Mode: ticks.ModeThrottled, Subject: "telemetry.smartctl.>", MaxHz: maxHz,
	}, func(_ string, payload []byte) error {
		mu.Lock()
		payloads = append(payloads, string(payload))
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for i := 0; i < 30; i++ {
		if err := b.Publish("telemetry.smartctl.h.d", []byte(fmt.Sprint(i))); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}
	waitFor(t, 3*time.Second, "throttled invocation", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(payloads) >= 1
	})
	// One second window: at most maxHz executions, and the burst
	// must have conflated messages away.
	time.Sleep(time.Second)
	mu.Lock()
	got := append([]string(nil), payloads...)
	mu.Unlock()
	if len(got) == 0 || len(got) > maxHz {
		t.Fatalf("throttled invocations in burst window = %d, want 1..%d", len(got), maxHz)
	}
	if got[len(got)-1] != "29" {
		t.Fatalf("last delivered payload = %q, want latest %q", got[len(got)-1], "29")
	}
	stats, ok := s.Stats("Telemetry")
	if !ok {
		t.Fatal("Stats missing for Telemetry")
	}
	if stats.Conflated == 0 {
		t.Fatalf("Stats.Conflated = 0, want > 0 after burst of 30")
	}
	if stats.Invocations != int64(len(got)) {
		t.Fatalf("Stats.Invocations = %d, payloads = %d", stats.Invocations, len(got))
	}
}

// TestThrottledExecutesOncePerInterval publishes one message per
// interval and requires one execution each, not one per message
// when messages arrive faster than the interval.
func TestThrottledSteadyRate(t *testing.T) {
	s, b := testScheduler(t)
	var count atomic.Int64
	if err := s.Register(ticks.Policy{
		Name: "Slow", Mode: ticks.ModeThrottled, Subject: "slow.>", MaxHz: 4,
	}, func(string, []byte) error {
		count.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// Interval is 250ms; publish every 100ms for ~600ms, then wait
	// for the final drain. 7 messages over ~600ms must produce at
	// most 3 executions (one per interval), not 7.
	for i := 0; i < 7; i++ {
		_ = b.Publish("slow.x", []byte(fmt.Sprint(i)))
		time.Sleep(100 * time.Millisecond)
	}
	waitFor(t, 3*time.Second, "steady throttled invocation", func() bool { return count.Load() >= 1 })
	time.Sleep(300 * time.Millisecond)
	if got := count.Load(); got > 4 {
		t.Fatalf("steady-rate invocations = %d, want <= 4 (conflation)", got)
	}
}

func TestSchedulerCloseIdempotent(t *testing.T) {
	s, _ := testScheduler(t)
	_ = s.Register(ticks.Policy{Name: "A", Mode: ticks.ModeThrottled, Subject: "a.>", MaxHz: 10}, func(string, []byte) error { return nil })
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := s.Register(ticks.Policy{Name: "B", Mode: ticks.ModeOnDemand}, func(string, []byte) error { return nil }); err == nil {
		t.Fatal("Register after Close = nil error")
	}
}
