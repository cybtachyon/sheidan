package sdk

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grafana/sobek"
)

// DefaultTimeout is the per-invocation interrupt threshold when
// Options.Timeout is unset: the manifest default of 50ms in
// docs/architecture.md.
const DefaultTimeout = 50 * time.Millisecond

// DefaultSize is the number of runtimes pre-warmed when
// Options.Size is unset.
const DefaultSize = 4

// ErrTimeout is matched by errors.Is for invocations interrupted by
// the pool's timeout. Use errors.As with *TimeoutError to read the
// system name and limit.
var ErrTimeout = errors.New("sdk: execution timed out")

// TimeoutError reports an invocation interrupted by the pool's
// timeout instead of hanging the goroutine.
type TimeoutError struct {
	// Name is the system (JS function) or script name.
	Name string
	// Timeout is the limit that was exceeded.
	Timeout time.Duration
}

// Error implements error.
func (e *TimeoutError) Error() string {
	return fmt.Sprintf("sdk: %q exceeded execution timeout of %s", e.Name, e.Timeout)
}

// Is reports whether target is ErrTimeout.
func (e *TimeoutError) Is(target error) bool { return target == ErrTimeout }

// Options configures a Pool.
type Options struct {
	// Size is the number of runtimes pre-warmed at construction.
	// Unset (<= 0) means DefaultSize. sync.Pool has no hard idle
	// cap: Size controls pre-warming only, and idle runtimes may
	// be dropped by the GC.
	Size int
	// Timeout is the per-invocation interrupt limit for Run and
	// Call. Unset (<= 0) means DefaultTimeout.
	Timeout time.Duration
	// Host is the HostAPI passed to accelerator registrations.
	// Nil binds a stub host whose bus operations return ErrNoHost.
	Host HostAPI
	// Accelerators are bound into every fresh runtime, in order,
	// and recorded for AcceleratorNames.
	Accelerators []Accelerator
	// Setup, when non-nil, runs after Accelerators on every fresh
	// runtime. It is the extension point for plugin Register
	// functions that bind several globals at once.
	Setup func(vm *sobek.Runtime, host HostAPI) error
	// Profiler records Run and Call invocations. Nil creates one.
	Profiler *Profiler
}

// Pool is a sync.Pool of sobek.Runtime instances. A runtime is
// exclusively owned by its checkout; never share a runtime between
// goroutines.
//
// Reset strategy: Release discards the used runtime and puts a
// freshly created, re-bound runtime in the pool (see the package
// doc for why in-place cleanup is impossible). The pool therefore
// reuses pre-bound spare runtimes, never mutable JS state.
type Pool struct {
	pool         sync.Pool
	timeout      time.Duration
	host         HostAPI
	profiler     *Profiler
	accelerators []Accelerator
	setup        func(vm *sobek.Runtime, host HostAPI) error
	created      atomic.Int64
}

// NewPool creates a Pool and pre-warms Options.Size runtimes,
// binding each with Options.Accelerators and Options.Setup. A
// setup or accelerator error fails construction so a broken binding
// surfaces before the first checkout.
func NewPool(opts Options) (*Pool, error) {
	if opts.Size <= 0 {
		opts.Size = DefaultSize
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Profiler == nil {
		opts.Profiler = NewProfiler()
	}
	for _, a := range opts.Accelerators {
		if err := a.Validate(); err != nil {
			return nil, err
		}
	}
	accels := make([]Accelerator, len(opts.Accelerators))
	copy(accels, opts.Accelerators)

	p := &Pool{
		timeout:      opts.Timeout,
		profiler:     opts.Profiler,
		accelerators: accels,
		setup:        opts.Setup,
	}
	if opts.Host != nil {
		p.host = opts.Host
	} else {
		p.host = &stubHost{profiler: opts.Profiler}
	}
	// The sync.Pool New hook only runs when the GC has dropped all
	// spares. Pre-warming below exercises newRuntime first, so a
	// setup error that would surface here already failed NewPool.
	p.pool.New = func() any {
		vm, err := p.newRuntime()
		if err != nil {
			panic(fmt.Sprintf("sdk: pool runtime setup failed: %v", err))
		}
		return vm
	}
	for i := 0; i < opts.Size; i++ {
		vm, err := p.newRuntime()
		if err != nil {
			return nil, err
		}
		p.pool.Put(vm)
	}
	return p, nil
}

// newRuntime creates a fresh sobek.Runtime and binds accelerators
// and Setup into it.
func (p *Pool) newRuntime() (*sobek.Runtime, error) {
	vm := sobek.New()
	for _, a := range p.accelerators {
		if err := a.Register(vm, p.host); err != nil {
			return nil, fmt.Errorf("sdk: accelerator %q: %w", a.Name, err)
		}
	}
	if p.setup != nil {
		if err := p.setup(vm, p.host); err != nil {
			return nil, fmt.Errorf("sdk: pool setup: %w", err)
		}
	}
	p.created.Add(1)
	return vm, nil
}

// Acquire returns a fresh, pre-bound runtime from the pool. The
// caller must Release it exactly once when done; a runtime is not
// safe for concurrent use.
func (p *Pool) Acquire() *sobek.Runtime {
	return p.pool.Get().(*sobek.Runtime)
}

// Release discards vm and returns a freshly created, re-bound
// runtime to the pool, so the next checkout sees none of vm's
// globals. ClearInterrupt runs first so an interrupt that fired
// after the previous run finished cannot poison the next checkout.
// A nil vm is a no-op. An error from re-binding the spare means the
// pool simply has one fewer spare; the error is returned rather
// than dropping it silently.
func (p *Pool) Release(vm *sobek.Runtime) error {
	if vm == nil {
		return nil
	}
	vm.ClearInterrupt()
	fresh, err := p.newRuntime()
	if err != nil {
		return err
	}
	p.pool.Put(fresh)
	return nil
}

// Host returns the HostAPI bound to this pool's runtimes.
func (p *Pool) Host() HostAPI { return p.host }

// Profiler returns the profiler recording this pool's invocations.
func (p *Pool) Profiler() *Profiler { return p.profiler }

// Timeout returns the per-invocation interrupt limit.
func (p *Pool) Timeout() time.Duration { return p.timeout }

// AcceleratorNames returns the names of the accelerators bound into
// every runtime, sorted.
func (p *Pool) AcceleratorNames() []string {
	names := make([]string, 0, len(p.accelerators))
	for _, a := range p.accelerators {
		names = append(names, a.Name)
	}
	sort.Strings(names)
	return names
}

// Created returns how many runtimes this pool has constructed,
// including pre-warmed spares and Release-time replacements.
func (p *Pool) Created() int64 { return p.created.Load() }

// Run compiles src under name and executes it on a checked-out
// runtime, enforcing the pool timeout and recording the invocation
// in the profiler under name. The result is exported to a Go value
// (nil for undefined) so it stays valid after the runtime is
// released. A timeout returns a *TimeoutError matching ErrTimeout;
// context cancellation interrupts the run and returns the context
// error.
func (p *Pool) Run(ctx context.Context, name, src string) (any, error) {
	vm := p.Acquire()
	defer func() { _ = p.Release(vm) }()
	return p.invokeOn(vm, ctx, name, func() (sobek.Value, error) {
		prog, err := sobek.Compile(name, src, false)
		if err != nil {
			return nil, err
		}
		return vm.RunProgram(prog)
	})
}

// Call invokes the global JS function name on a checked-out runtime
// with args converted via vm.ToValue, enforcing the pool timeout and
// recording the invocation in the profiler. The result is exported
// to a Go value (nil for undefined) so it stays valid after the
// runtime is released. Calling an unknown or non-function global
// returns an error.
func (p *Pool) Call(ctx context.Context, name string, args ...any) (any, error) {
	vm := p.Acquire()
	defer func() { _ = p.Release(vm) }()
	fn, ok := sobek.AssertFunction(vm.Get(name))
	if !ok {
		return nil, fmt.Errorf("sdk: %q is not a function", name)
	}
	vals := make([]sobek.Value, len(args))
	for i, a := range args {
		vals[i] = vm.ToValue(a)
	}
	return p.invokeOn(vm, ctx, name, func() (sobek.Value, error) {
		return fn(sobek.Undefined(), vals...)
	})
}

// invokeOn runs fn on an already-acquired vm under the pool timeout
// and profiler, exporting the result to a Go value so it stays valid
// after the caller Releases the runtime. Callers own Acquire and
// Release; this helper owns only timing, profiling, and export.
func (p *Pool) invokeOn(vm *sobek.Runtime, ctx context.Context, name string, fn func() (sobek.Value, error)) (any, error) {
	v, err := p.profiler.Wrap(name, func() (sobek.Value, error) {
		return p.invokeWithTimeout(vm, ctx, name, fn)
	})
	if err != nil {
		return nil, err
	}
	return exportValue(v), nil
}

// invokeWithTimeout runs fn, interrupting vm after the pool timeout
// or when ctx is cancelled. Interrupts are identified by unique
// marker values passed to vm.Interrupt, so a timeout is never
// confused with an unrelated interrupt. A pending interrupt left by
// a timer that fired as fn returned is cleared by Release.
// timeoutInterrupt and contextInterrupt identify which goroutine
// interrupted a runtime. They are distinct types, not distinct
// pointers: Go may return the same zerobase address for two
// new(struct{}) allocations, so pointer comparison is unreliable.
type timeoutInterrupt struct{}
type contextInterrupt struct{}

func (p *Pool) invokeWithTimeout(vm *sobek.Runtime, ctx context.Context, name string, fn func() (sobek.Value, error)) (sobek.Value, error) {
	timer := time.AfterFunc(p.timeout, func() { vm.Interrupt(&timeoutInterrupt{}) })
	done := make(chan struct{})
	var watchDone chan struct{}
	if ctx != nil {
		watchDone = make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-ctx.Done():
				vm.Interrupt(&contextInterrupt{})
			case <-done:
			}
		}()
	}
	v, err := fn()
	close(done)
	if watchDone != nil {
		<-watchDone
	}
	timer.Stop()
	if err != nil {
		var interrupted *sobek.InterruptedError
		if errors.As(err, &interrupted) {
			switch interrupted.Value().(type) {
			case *timeoutInterrupt:
				return nil, &TimeoutError{Name: name, Timeout: p.timeout}
			case *contextInterrupt:
				if ctx != nil {
					return nil, ctx.Err()
				}
			}
		}
	}
	return v, err
}

func exportValue(v sobek.Value) any {
	if v == nil || sobek.IsUndefined(v) || sobek.IsNull(v) {
		return nil
	}
	return v.Export()
}
