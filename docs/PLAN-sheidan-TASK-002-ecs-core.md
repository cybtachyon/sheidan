# TASK-002 — ECS core: components, sync metadata, store, dirty tracking

**Dependencies:** TASK-001. **Phase:** 1 — Foundations.

## Objective

Provide the Go-side ECS model that mirrors the TS component model in
`docs/architecture.md`: components carry `@sync` / `@server` / `@client`
field metadata, an in-memory store indexes entities by `EntityID`, and
writes mark `@sync(persist: true)` fields dirty for the flush pipeline.

## Scope

- Component descriptor: type name, `schemaVersion`, per-field visibility
  (`sync` / `server` / `client`) and `persist` flag. Registration API
  that rejects duplicate type names and `sync` fields without a type.
- Store: `Create` / `Get` / `Update` / `Delete` by `EntityID` +
  component type; iteration by plugin/type; safe for concurrent use
  (the host serves requests from many goroutines).
- Dirty tracking: writes to persistable fields append a dirty record
  (entity, component, payload snapshot, schema version); ephemeral
  (`persist: false`) writes do not. Draining dirty records is atomic
  with respect to new writes (snapshot-and-clear under one lock).
- No persistence or bus I/O in this package: it is the pure model the
  later tasks plug into. Keep the API small enough that TASK-013's
  notes component maps onto it without special cases.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: registration validation, CRUD + not-found, dirty marking
  only for persistable fields, drain semantics, concurrent access
  (`go test -race ./...` for this package at least).

## Verification

Run build/vet/test as above; report `-race` result for this package.
