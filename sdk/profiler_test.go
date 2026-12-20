package sdk

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/grafana/sobek"
)

func TestProfilerRecordAndSnapshot(t *testing.T) {
	p := NewProfiler()
	p.Record("beta", 10*time.Millisecond, nil)
	p.Record("beta", 30*time.Millisecond, errors.New("boom"))
	p.Record("alpha", 5*time.Millisecond, nil)

	snap := p.Snapshot()
	if len(snap) != 2 || snap[0].Name != "alpha" || snap[1].Name != "beta" {
		t.Fatalf("Snapshot = %+v, want sorted [alpha beta]", snap)
	}
	beta := snap[1]
	if beta.Calls != 2 || beta.Errors != 1 {
		t.Fatalf("beta Calls/Errors = %d/%d, want 2/1", beta.Calls, beta.Errors)
	}
	if beta.Total != 40*time.Millisecond || beta.Max != 30*time.Millisecond || beta.Last != 30*time.Millisecond {
		t.Fatalf("beta durations = total %v max %v last %v, want 40ms/30ms/30ms", beta.Total, beta.Max, beta.Last)
	}
	if beta.Avg() != 20*time.Millisecond {
		t.Fatalf("beta Avg = %v, want 20ms", beta.Avg())
	}
	if _, ok := p.Stats("missing"); ok {
		t.Fatal("Stats(missing) ok = true, want false")
	}
	// Mutating the snapshot must not affect recorded data.
	snap[1].Calls = 999
	if s, _ := p.Stats("beta"); s.Calls != 2 {
		t.Fatalf("snapshot mutation leaked into profiler: Calls = %d", s.Calls)
	}
	p.Reset()
	if got := p.Snapshot(); len(got) != 0 {
		t.Fatalf("Snapshot after Reset = %+v, want empty", got)
	}
}

func TestProfilerWrapRecords(t *testing.T) {
	p := NewProfiler()
	rt := sobek.New()
	v, err := p.Wrap("add", func() (sobek.Value, error) { return rt.ToValue(7), nil })
	_ = v
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	// Duration assertions are intentionally absent: a trivial call
	// can complete within one clock tick, so Total may read zero.
	// Record's explicit durations cover duration accounting.
	if s, ok := p.Stats("add"); !ok || s.Calls != 1 || s.Errors != 0 {
		t.Fatalf("Stats after Wrap = %+v, %v", s, ok)
	}
	// Errors are recorded and returned unchanged.
	want := errors.New("js boom")
	if _, err := p.Wrap("bad", func() (sobek.Value, error) { return nil, want }); !errors.Is(err, want) {
		t.Fatalf("Wrap error = %v, want %v", err, want)
	}
	if s, _ := p.Stats("bad"); s.Errors != 1 {
		t.Fatalf("bad Errors = %d, want 1", s.Errors)
	}
}

func TestProfilerHotThresholds(t *testing.T) {
	p := NewProfiler()
	p.Record("fast", time.Millisecond, nil)
	p.Record("slow", 80*time.Millisecond, nil)
	p.Record("busy", time.Millisecond, nil)
	for i := 0; i < 9; i++ {
		p.Record("busy", time.Millisecond, nil)
	}

	hot := p.Hot(HotThreshold{MaxDuration: 50 * time.Millisecond})
	if len(hot) != 1 || hot[0].Name != "slow" {
		t.Fatalf("Hot by duration = %+v, want [slow]", hot)
	}
	hot = p.Hot(HotThreshold{MaxCalls: 5})
	if len(hot) != 1 || hot[0].Name != "busy" {
		t.Fatalf("Hot by count = %+v, want [busy]", hot)
	}
	hot = p.Hot(HotThreshold{MaxTotal: 5 * time.Millisecond})
	// busy (10ms total) and slow (80ms) qualify, most expensive first.
	if len(hot) != 2 || hot[0].Name != "slow" || hot[1].Name != "busy" {
		t.Fatalf("Hot by total = %+v, want [slow busy]", hot)
	}
	// All-zero threshold disables every criterion.
	if hot := p.Hot(HotThreshold{}); len(hot) != 0 {
		t.Fatalf("Hot with zero threshold = %+v, want empty", hot)
	}
}

func TestPoolCallRecordsProfiler(t *testing.T) {
	p := testPool(t, Options{
		Setup: func(vm *sobek.Runtime, host HostAPI) error {
			_, err := vm.RunString(`function tick() { return 1; }`)
			return err
		},
	})
	for i := 0; i < 3; i++ {
		if _, err := p.Call(context.Background(), "tick"); err != nil {
			t.Fatalf("Call tick %d: %v", i, err)
		}
	}
	s, ok := p.Profiler().Stats("tick")
	if !ok || s.Calls != 3 || s.Errors != 0 {
		t.Fatalf("tick stats = %+v, ok=%v", s, ok)
	}
}

func TestProfilerConcurrentRecord(t *testing.T) {
	p := NewProfiler()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				p.Record("system", time.Microsecond, nil)
			}
		}()
	}
	wg.Wait()
	if s, _ := p.Stats("system"); s.Calls != 800 {
		t.Fatalf("Calls = %d, want 800", s.Calls)
	}
}

// fakeHost is a minimal in-memory HostAPI for pool tests.
type fakeHost struct {
	profiler  *Profiler
	published []publishedMsg
}

type publishedMsg struct {
	subject string
	payload []byte
}

func (h *fakeHost) Context() context.Context { return context.Background() }

func (h *fakeHost) Publish(subject string, payload []byte) error {
	h.published = append(h.published, publishedMsg{subject: subject, payload: append([]byte(nil), payload...)})
	return nil
}

func (h *fakeHost) Subscribe(subject string, handler MessageHandler) (Subscription, error) {
	return fakeSubscription{}, nil
}

func (h *fakeHost) Profiler() *Profiler { return h.profiler }

type fakeSubscription struct{}

func (fakeSubscription) Unsubscribe() error { return nil }
