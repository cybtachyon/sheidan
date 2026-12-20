# TASK-011 — Gin host, RPC routes, health and debug profiling

**Dependencies:** TASK-001, TASK-003, TASK-004, TASK-010. **Phase:** 3 — Rendering and host.

## Objective

Assemble the runnable host: a Gin engine factory, SSR routes, NATS-
backed RPC routes for `server:` stubs, health, and debug-gated pprof
plus the Sobek profiler snapshot.

## Scope

- `sheidan.New(config, deps...)` returns a Gin engine wired with the
  core middleware in a documented, fixed order: request ID, structured
  request logging, recovery (outside the logger so panics are
  recorded, per draft AGENTS.md lesson), then routes. Keep this chain
  small — the draft's 21-slot chain is reference, not a requirement
  here; do not port unfinished slices 17–21.
- RPC: HTTP endpoints that dispatch a system call onto the bus
  (request/reply) and translate timeouts (TASK-003) to 504 and
  permission denials (TASK-006) to 403. SSR routes delegate to
  TASK-010.
- `GET /healthz` (200, no deps) and, only when `SHEIDAN_DEBUG=1`,
  `/debug/pprof/*` (optionally guarded by `SHEIDAN_DEBUG_TOKEN`) plus
  `/debug/sobek` profiler JSON (TASK-003). Unset means the routes
  answer 404, as in the draft.
- Host boots in `monolith` mode end-to-end with a stub plugin: bus,
  store, flush consumer, and engine all start and stop cleanly.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: health, RPC success/timeout/permission mapping, debug
  routes absent by default and present when enabled, panic recovery
  returns 500 and logs once.

## Verification

Run build/vet/test as above; boot the stub host once manually and
curl `/healthz`.
