# TASK-003 — Sobek runtime pool, host API, timeouts and profiler

**Dependencies:** TASK-001. **Phase:** 1 — Foundations.

## Objective

Implement the unified JS runtime from `docs/architecture.md`: pooled
`sobek.Runtime` instances, Go functions bound with `vm.Set()`, a per-
invocation interrupt timeout, and a profiler wrapping `sobek.Callable`
invocations so hot TS systems can later be promoted to Go accelerators.

## Scope

- Runtime pool (`sync.Pool` per the architecture) with a configurable
  size; runtimes are reset/cleaned between checkouts so one request's
  globals do not leak into the next. Document the reset strategy chosen.
- Host API surface: a small, explicit `HostAPI` interface (context,
  publish/subscribe helpers, profiler access) passed to Go accelerators
  exactly as `Register(vm *sobek.Runtime, host sdk.HostAPI)` in the
  architecture examples. Do not invent a second, divergent binding style.
- Interrupt: each invocation enforces `execTimeoutMs` (manifest default
  50) via `vm.Interrupt`, returning a typed timeout error instead of
  hanging the goroutine.
- Profiler: records per-system call count, total/max duration; exposes
  a snapshot and a handler-friendly form for the debug route in
  TASK-011. Threshold helper: flags systems above a configurable
  duration/count so "hot path" promotion is data-driven.
- Go accelerator registration helper: bind a Go function by name, record
  it as an accelerator, and let TS call it by that name.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: pool reuse + isolation between checkouts, `vm.Set`
  accelerator callable from JS, timeout interrupts an infinite JS loop,
  profiler counts/durations and hot-path flagging.

## Verification

Run build/vet/test as above.
