package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cybtachyon/sheidan/sdk"
	"github.com/grafana/sobek"
)

// DefaultRenderTimeout bounds one Sobek render when
// SobekOptions.Timeout is unset. The sdk pool default (50ms)
// is too small: loading the Vue IIFE and rendering a view
// takes an order of magnitude longer, so SSR gets its own
// explicit budget rather than inheriting a system-invocation
// limit.
const DefaultRenderTimeout = 2 * time.Second

// ErrRenderTimeout is matched by errors.Is for renders
// interrupted by SobekOptions.Timeout or a cancelled context.
var ErrRenderTimeout = errors.New("render: render timed out")

// SobekOptions configures a SobekEngine.
type SobekOptions struct {
	// Bundle is the IIFE server.js produced by
	// internal/build's vue-ssr.mjs. Required.
	Bundle []byte
	// Timeout bounds one Render call. Unset means
	// DefaultRenderTimeout.
	Timeout time.Duration
	// PoolSize is the number of runtimes pre-warmed. Unset
	// means sdk.DefaultSize.
	PoolSize int
}

// SobekEngine renders views by executing a prebuilt Vue SSR
// bundle inside the sdk Sobek pool. Each Render checks out a
// fresh runtime (the bundle is installed by the pool's Setup
// on every fresh runtime), so no JS state leaks between
// requests. The engine's public behaviour is Engine; the pool
// and bundle are an implementation detail.
type SobekEngine struct {
	pool    *sdk.Pool
	timeout time.Duration
}

// NewSobekEngine builds a SobekEngine around opts.Bundle. The
// bundle is loaded into pre-warmed runtimes at construction,
// so a malformed bundle fails here instead of on first request.
func NewSobekEngine(opts SobekOptions) (*SobekEngine, error) {
	if len(opts.Bundle) == 0 {
		return nil, errors.New("render: SobekOptions.Bundle is required")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultRenderTimeout
	}
	bundle := make([]byte, len(opts.Bundle))
	copy(bundle, opts.Bundle)
	pool, err := sdk.NewPool(sdk.Options{
		Size:    opts.PoolSize,
		Timeout: timeout,
		Setup: func(vm *sobek.Runtime, _ sdk.HostAPI) error {
			// The bundle references console; Sobek has none.
			// Install a no-op stub before loading it.
			if _, err := vm.RunString(`globalThis.console = { log(){}, warn(){}, error(){}, info(){}, debug(){} };`); err != nil {
				return fmt.Errorf("render: install console stub: %w", err)
			}
			if _, err := vm.RunString(string(bundle)); err != nil {
				return fmt.Errorf("render: load Vue SSR bundle: %w", err)
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return &SobekEngine{pool: pool, timeout: timeout}, nil
}

// Pool returns the underlying sdk pool, for hosts that want to
// observe profiler data or share the pool's host.
func (e *SobekEngine) Pool() *sdk.Pool { return e.pool }

// Timeout returns the per-render limit.
func (e *SobekEngine) Timeout() time.Duration { return e.timeout }

type renderInterrupt struct{}

// Render projects req.State, calls the bundle's
// __sheidanRender(view, stateJson) on a checked-out runtime,
// and returns the HTML, CSS and escaped payload. Sobek drains
// its promise job queue when the top-level call returns, so
// the promise's settlement is captured synchronously by
// reading the globals the .then handlers wrote.
func (e *SobekEngine) Render(ctx context.Context, req Request) (*Result, error) {
	if strings.TrimSpace(req.View.Name) == "" {
		return nil, errors.New("render: Request.View.Name is required")
	}
	projected, err := ProjectState(req.State, req.Descriptor, req.View.Component)
	if err != nil {
		return nil, err
	}
	stateJSON, payload, err := MarshalPayload(projected)
	if err != nil {
		return nil, err
	}
	viewJSON, err := json.Marshal(req.View.Name)
	if err != nil {
		return nil, err
	}
	// The bundle's __sheidanRender(view, stateJson) takes a JSON
	// string and JSON.parse's it, so embed the state as a quoted
	// JS string, not as an object literal.
	stateArg, err := json.Marshal(string(stateJSON))
	if err != nil {
		return nil, err
	}

	vm := e.pool.Acquire()
	defer func() { _ = e.pool.Release(vm) }()

	// Capture the async result synchronously: the .then handlers
	// run when Sobek drains its promise job queue at the end of
	// the top-level RunString below.
	script := fmt.Sprintf(`
		globalThis.__sheidanSSRResult = undefined;
		globalThis.__sheidanSSRError = undefined;
		__sheidanRender(%s, %s).then(
			(r) => { globalThis.__sheidanSSRResult = JSON.stringify(r); },
			(e) => { globalThis.__sheidanSSRError = String((e && e.stack) || e); }
		);
	`, viewJSON, stateArg)
	if err := e.runWithTimeout(ctx, vm, script); err != nil {
		return nil, err
	}
	if v := vm.Get("__sheidanSSRError"); v != nil && !sobek.IsUndefined(v) && !sobek.IsNull(v) {
		return nil, fmt.Errorf("render: view %q: %s", req.View.Name, v.String())
	}
	resultValue := vm.Get("__sheidanSSRResult")
	if resultValue == nil || sobek.IsUndefined(resultValue) || sobek.IsNull(resultValue) {
		return nil, fmt.Errorf("render: view %q did not settle", req.View.Name)
	}
	var rendered struct {
		HTML string `json:"html"`
		CSS  string `json:"css"`
	}
	if err := json.Unmarshal([]byte(resultValue.String()), &rendered); err != nil {
		return nil, fmt.Errorf("render: view %q: decode result: %w", req.View.Name, err)
	}
	if rendered.HTML == "" {
		return nil, fmt.Errorf("render: view %q rendered empty HTML", req.View.Name)
	}
	return &Result{
		HTML:      rendered.HTML,
		CSS:       rendered.CSS,
		Payload:   payload,
		StateJSON: stateJSON,
	}, nil
}

func (e *SobekEngine) runWithTimeout(ctx context.Context, vm *sobek.Runtime, script string) error {
	timer := time.AfterFunc(e.timeout, func() { vm.Interrupt(&renderInterrupt{}) })
	done := make(chan struct{})
	var watchDone chan struct{}
	if ctx != nil {
		watchDone = make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-ctx.Done():
				vm.Interrupt(ctx.Err())
			case <-done:
			}
		}()
	}
	_, err := vm.RunString(script)
	close(done)
	if watchDone != nil {
		<-watchDone
	}
	timer.Stop()
	if err != nil {
		var interrupted *sobek.InterruptedError
		if errors.As(err, &interrupted) {
			switch interrupted.Value().(type) {
			case *renderInterrupt:
				return fmt.Errorf("%w after %s", ErrRenderTimeout, e.timeout)
			}
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	return err
}
