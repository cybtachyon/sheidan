# TASK-010 — Vue SSR and hydration in the Gin host

**Dependencies:** TASK-007, TASK-008. **Phase:** 3 — Rendering and host.

## Objective

Render Vue components server-side (Vue as render projection over ECS
state, not the authority) and hydrate them on the client from the
server bundle's initial Pinia state.

## Scope

- SSR path: given a plugin view + initial `@sync` state keyed by
  `EntityID`, produce HTML plus a serialized initial-state payload the
  client store (TASK-008) hydrates from. State in HTML must be safely
  escaped (no `</script>` breakout from note titles).
- Rendering engine decision, made and documented in this task: prefer
  `@vue/server-renderer` executed in the Sobek pool (TASK-003) when a
  prebuilt Vue SSR bundle can be loaded there; if that proves
  impractical, render server-side with the same Vue build via a
  pre-render step and serve the result from Gin, recording the
  deviation. The public handler API must not change if the engine
  choice is revisited.
- Client hydration: the client bundle mounts the same component,
  adopts the serialized state instead of refetching, then registers
  interest subscriptions for deltas.
- A fixture view (not the notes app) proves SSR + hydration shape.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: SSR HTML contains rendered content and state payload,
  state payload escapes hostile input, hydration adopts initial state
  without a refetch, `@server` fields never appear in SSR payload.

## Verification

Run build/vet/test as above; state which rendering engine was used.
