# TASK-007 — Build-time AST splitting (`@sync`/`@server`/`@client`, labeled blocks)

**Dependencies:** TASK-001, TASK-002. **Phase:** 2 — Runtime and sync.

## Objective

Implement the esbuild build step that splits unified TS/Vue sources into
client and server bundles: `@sync` properties are SSR-hydrated and
delta-synced, `@server` is stripped from the client, `@client` is
stubbed during SSR and initialized on mount; labeled blocks
(`synced:` / `server:` / `client:`) split methods, with `synced:`
optimistic on the client, `server:` compiled to a NATS-backed RPC
stub, and `client:` stripped from the server bundle.

## Scope

- Transformation over parsed TS/TSX/Vue script blocks, driven from
  Node: an esbuild JS plugin (invoked via the esbuild Node CLI, per
  the questionnaire decision — not the Go API) using a real TS parser
  for decorators and labeled blocks, not regex. Produce two outputs:
  `client` and `server`
  bundles plus a machine-readable component descriptor (fields, modes,
  persist flags, method block layout) consumed by TASK-008/TASK-010.
- Semantics: `synced:` client code runs optimistically and records a
  Pinia mutation ID for rollback; `server:` client code becomes an RPC
  stub calling the system by subject; `server:` code in the server
  bundle calls registered Go accelerators / host APIs; `client:` code
  is replaced by a no-op stub in the server bundle.
- Unsupported constructs (e.g. labeled blocks in nested functions,
  decorators on unexported fields) fail the build with a located error
  instead of emitting wrong code.
- Fixture plugins under `internal/build/testdata` covering all three
  decorators, all three block kinds, and the error cases.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests assert on generated output: `@server` absent from client bundle
  and vice versa, `synced:` present in both with mutation-ID tracking
  on the client, `server:` client output is an RPC stub, descriptor
  matches the source component.

## Verification

Run build/vet/test as above; include one fixture's client/server
outputs (truncated) in the report.
