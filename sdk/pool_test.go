package sdk

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/grafana/sobek"
)

func testPool(t *testing.T, opts Options) *Pool {
	t.Helper()
	if opts.Size <= 0 {
		opts.Size = 2
	}
	p, err := NewPool(opts)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	return p
}

func TestPoolPrewarmAndReuse(t *testing.T) {
	p := testPool(t, Options{Size: 3})
	if got := p.Created(); got != 3 {
		t.Fatalf("Created after prewarm = %d, want 3", got)
	}
	first := p.Acquire()
	if err := p.Release(first); err != nil {
		t.Fatalf("Release: %v", err)
	}
	second := p.Acquire()
	defer func() { _ = p.Release(second) }()
	if second == first {
		t.Fatalf("Release returned the same runtime; reset must discard used runtimes")
	}
	// The spare is a fresh runtime, ready to run without any setup.
	if v, err := second.RunString(`1 + 2`); err != nil || v.ToInteger() != 3 {
		t.Fatalf("spare RunString = %v, %v; want 3, nil", v, err)
	}
	// Release replaced the discarded runtime with a fresh spare.
	if got := p.Created(); got != 4 {
		t.Fatalf("Created after one Release = %d, want 4", got)
	}
}

func TestPoolIsolationBetweenCheckouts(t *testing.T) {
	p := testPool(t, Options{})
	vm := p.Acquire()
	if _, err := vm.RunString(`var leakedVar = 42; let leakedLet = 43; const leakedConst = 44; globalThis.leakedProp = 45; function leakedFn() { return 1; }`); err != nil {
		t.Fatalf("seed globals: %v", err)
	}
	if err := p.Release(vm); err != nil {
		t.Fatalf("Release: %v", err)
	}

	next := p.Acquire()
	defer func() { _ = p.Release(next) }()
	for _, name := range []string{"leakedVar", "leakedLet", "leakedConst", "leakedProp", "leakedFn"} {
		if v := next.Get(name); v != nil {
			t.Fatalf("global %q leaked into next checkout: %v", name, v)
		}
	}
	// Redeclaring a let from the previous checkout must succeed.
	if _, err := next.RunString(`let leakedLet = 99; leakedLet`); err != nil {
		t.Fatalf("redeclare let after reset: %v", err)
	}
}

func TestPoolConcurrentIsolation(t *testing.T) {
	p := testPool(t, Options{Size: 4})
	const workers = 16
	const rounds = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				vm := p.Acquire()
				src := fmt.Sprintf(`var marker = %d; marker`, w*rounds+r)
				v, err := vm.RunString(src)
				if err == nil && v.ToInteger() != int64(w*rounds+r) {
					err = fmt.Errorf("worker %d round %d: got %v", w, r, v)
				}
				if relErr := p.Release(vm); err == nil {
					err = relErr
				}
				if err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestPoolRunAndCall(t *testing.T) {
	p := testPool(t, Options{
		Setup: func(vm *sobek.Runtime, host HostAPI) error {
			_, err := vm.RunString(`
				function add(a, b) { return a + b; }
				function spin() { while (true) {} }
			`)
			return err
		},
	})
	ctx := context.Background()

	got, err := p.Run(ctx, "expr", `40 + 2`)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got != int64(42) {
		t.Fatalf("Run = %T %v, want int64(42)", got, got)
	}

	got, err = p.Call(ctx, "add", 20, 22)
	if err != nil {
		t.Fatalf("Call add: %v", err)
	}
	if got != int64(42) {
		t.Fatalf("Call add = %T %v, want int64(42)", got, got)
	}

	if _, err := p.Call(ctx, "missing"); err == nil {
		t.Fatal("Call missing = nil error, want not-a-function error")
	}
	if _, err := p.Run(ctx, "bad", `function () {`); err == nil {
		t.Fatal("Run syntax error = nil error, want compile error")
	}
}

func TestPoolCallExportsObjects(t *testing.T) {
	p := testPool(t, Options{
		Setup: func(vm *sobek.Runtime, host HostAPI) error {
			_, err := vm.RunString(`function score() { return { serial: "WD-1", wearLevelPct: 12 }; }`)
			return err
		},
	})
	got, err := p.Call(context.Background(), "score")
	if err != nil {
		t.Fatalf("Call score: %v", err)
	}
	want := map[string]any{"serial": "WD-1", "wearLevelPct": int64(12)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Call score = %#v, want %#v", got, want)
	}
}

func TestPoolTimeoutInterruptsInfiniteLoop(t *testing.T) {
	p := testPool(t, Options{
		Timeout: 30 * time.Millisecond,
		Setup: func(vm *sobek.Runtime, host HostAPI) error {
			_, err := vm.RunString(`function spin() { while (true) {} }`)
			return err
		},
	})
	start := time.Now()
	_, err := p.Call(context.Background(), "spin")
	elapsed := time.Since(start)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Call spin error = %v, want ErrTimeout", err)
	}
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("Call spin error type = %T, want *TimeoutError", err)
	}
	if timeoutErr.Name != "spin" || timeoutErr.Timeout != 30*time.Millisecond {
		t.Fatalf("TimeoutError = %+v, want Name spin, Timeout 30ms", timeoutErr)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("Call spin took %v; interrupt did not fire", elapsed)
	}
	// A Run of an infinite loop times out the same way.
	if _, err := p.Run(context.Background(), "loop", `while (true) {}`); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Run loop error = %v, want ErrTimeout", err)
	}
	// The pool is still usable after an interrupt: Release cleared it.
	if _, err := p.Run(context.Background(), "expr", `1 + 1`); err != nil {
		t.Fatalf("Run after timeout: %v", err)
	}
}

func TestPoolContextCancellationInterrupts(t *testing.T) {
	p := testPool(t, Options{
		Timeout: 10 * time.Second,
		Setup: func(vm *sobek.Runtime, host HostAPI) error {
			_, err := vm.RunString(`function spin() { while (true) {} }`)
			return err
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := p.Call(ctx, "spin")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Call with cancelled ctx error = %v, want context.Canceled", err)
	}
}

func TestAcceleratorCallableFromJS(t *testing.T) {
	p := testPool(t, Options{
		Accelerators: []Accelerator{
			{
				Name: "ParseAndScoreSmartJSON",
				Register: func(vm *sobek.Runtime, host HostAPI) error {
					return BindAccelerator(vm, "ParseAndScoreSmartJSON", func(raw []byte) map[string]any {
						return map[string]any{"serial": string(raw), "wearLevelPct": 7}
					})
				},
			},
			{
				Name: "Double",
				Register: func(vm *sobek.Runtime, host HostAPI) error {
					return BindAccelerator(vm, "Double", func(n int) int { return 2 * n })
				},
			},
		},
	})
	if got := p.AcceleratorNames(); !reflect.DeepEqual(got, []string{"Double", "ParseAndScoreSmartJSON"}) {
		t.Fatalf("AcceleratorNames = %v, want sorted names", got)
	}

	// Callable directly from JS through a checked-out runtime.
	vm := p.Acquire()
	got, err := vm.RunString(`Double(21)`)
	if err != nil || got.ToInteger() != 42 {
		t.Fatalf("Double(21) = %v, %v; want 42", got, err)
	}
	if err := p.Release(vm); err != nil {
		t.Fatalf("Release: %v", err)
	}

	// And through Pool.Call, with the result exported.
	gotAny, err := p.Call(context.Background(), "ParseAndScoreSmartJSON", []byte("WD-42"))
	if err != nil {
		t.Fatalf("Call accelerator: %v", err)
	}
	if m, ok := gotAny.(map[string]any); !ok || m["serial"] != "WD-42" || m["wearLevelPct"] != 7 {
		t.Fatalf("accelerator result = %#v", gotAny)
	}
}

func TestAcceleratorUsesHost(t *testing.T) {
	host := &fakeHost{profiler: NewProfiler()}
	p := testPool(t, Options{
		Host: host,
		Accelerators: []Accelerator{{
			Name: "PublishViaHost",
			Register: func(vm *sobek.Runtime, h HostAPI) error {
				return BindAccelerator(vm, "PublishViaHost", func(subject string, payload string) error {
					return h.Publish(subject, []byte(payload))
				})
			},
		}},
	})
	if _, err := p.Call(context.Background(), "PublishViaHost", "events.hardware.degraded", "WD-1"); err != nil {
		t.Fatalf("Call PublishViaHost: %v", err)
	}
	if len(host.published) != 1 || host.published[0].subject != "events.hardware.degraded" {
		t.Fatalf("host published = %+v", host.published)
	}
}

func TestNilHostReturnsErrNoHost(t *testing.T) {
	p := testPool(t, Options{
		Accelerators: []Accelerator{{
			Name: "PublishViaHost",
			Register: func(vm *sobek.Runtime, h HostAPI) error {
				return BindAccelerator(vm, "PublishViaHost", func(subject string, payload string) error {
					return h.Publish(subject, []byte(payload))
				})
			},
		}},
	})
	if _, err := p.Call(context.Background(), "PublishViaHost", "x", "y"); !errors.Is(err, ErrNoHost) {
		t.Fatalf("Publish with nil host error = %v, want ErrNoHost", err)
	}
	// Profiler and Context still work on the stub host.
	if p.Host().Profiler() != p.Profiler() {
		t.Fatal("stub host profiler is not the pool profiler")
	}
	if p.Host().Context() == nil {
		t.Fatal("stub host Context() returned nil")
	}
}

func TestNewPoolValidation(t *testing.T) {
	if _, err := NewPool(Options{Accelerators: []Accelerator{{Name: ""}}}); err == nil {
		t.Fatal("empty accelerator name = nil error")
	}
	if _, err := NewPool(Options{Accelerators: []Accelerator{{Name: "X"}}}); err == nil {
		t.Fatal("nil Register = nil error")
	}
	if _, err := NewPool(Options{Setup: func(vm *sobek.Runtime, host HostAPI) error {
		return errors.New("boom")
	}}); err == nil {
		t.Fatal("failing Setup = nil error")
	}
}

func TestReleaseNilIsNoop(t *testing.T) {
	p := testPool(t, Options{})
	if err := p.Release(nil); err != nil {
		t.Fatalf("Release(nil) = %v", err)
	}
}

func TestBindAcceleratorValidation(t *testing.T) {
	vm := sobek.New()
	if err := BindAccelerator(vm, " ", func() {}); err == nil {
		t.Fatal("blank name = nil error")
	}
	if err := BindAccelerator(vm, "Answer", func() int { return 42 }); err != nil {
		t.Fatalf("BindAccelerator: %v", err)
	}
	if v := vm.Get("Answer"); v == nil {
		t.Fatal("Answer not bound")
	}
}
