# TASK-008 — `@sheidan/core` TypeScript package and Pinia sync store

**Dependencies:** TASK-002, TASK-007. **Phase:** 2 — Runtime and sync.

## Objective

Ship the TypeScript surface plugin authors write against: decorators
and component base, labeled-block runtime helpers, a Pinia store keyed
by canonical `EntityID`, and NATS interest-subscription helpers.

## Scope

- Package at `packages/core` in a pnpm workspace (pinned Vue 3 + Pinia
  versions):
  `Component`, `sync`, `server`, `client` decorators; method helpers
  that the TASK-007 transform targets (optimistic mutation with
  mutation-ID rollback, RPC stub invocation, client-only init).
- Pinia store: state keyed by `EntityID` (e.g.
  `urn:dc:iad1:rack-04:srv-12`); hydration from SSR payload; delta
  application for `@sync` fields; subscription management for
  `pinia.sync.<plugin>.<scope>.>` subjects with subscribe/unsubscribe
  on view activation/deactivation (interest-based sync from
  `docs/architecture.md`).
- A small JS test runner available offline after install (vitest or
  node:test — choose and pin). No network-dependent test steps beyond
  `pnpm install`.
- The package must be importable as `@sheidan/core` from the notes
  plugin (TASK-013) via a workspace/file reference that works without
  publishing.

## Definition of Done

- `pnpm install` succeeds; the package's test command passes; a type
  check passes.
- Tests cover: store keyed by EntityID, hydration, delta apply,
  optimistic rollback on mutation-ID mismatch, interest
  subscribe/unsubscribe counts.

## Verification

Report exact commands run and their output. If Node tooling cannot run
in this environment, stop and flag it — do not fake a pass.
