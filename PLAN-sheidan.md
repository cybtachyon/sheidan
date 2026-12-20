# Plan: Implement Sheidan framework + notes example

> Objective: Implement the framework described in `docs/architecture.md` in this
> repository (`github.com/cybtachyon/sheidan`, Go 1.27.5) and add a small,
> runnable sample notes app under `examples/`, referencing (not duplicating)
> `C:\Users\Derek\src\sheidan-draft` where it solved a problem. Preserve
> `README.md` claims where possible; update it where a claim cannot be met
> honestly.

## Context gathered

- Current repo: only `README.md`, `docs/architecture.md`, an untracked
  `go.mod` (`module github.com/cybtachyon/sheidan`, `go 1.27.5`), `.gitignore`.
  No code yet.
- `docs/architecture.md` specifies: pure-Go host (Gin, Sobek, NATS,
  GORM/Turso); Vue 3 + Pinia SSR with reactive sync; pooled `sobek.Runtime`;
  esbuild AST splitting for `@sync` / `@server` / `@client` and labeled
  blocks (`synced:` / `server:` / `client:`); EntityID-keyed projection;
  `sheidan.yaml` modes `monolith` (embedded `nats-server`, `DontListen`)
  and `distributed` (external NATS/JetStream, role toggles); tick modes
  `onDemand` / `onStream` / `throttled`; interest-based Pinia subscriptions
  (`pinia.sync.<plugin>.<scope>.>`); GORM metadata + ECS
  `(entity_id, component_type, JSON payload, schema_version)` rows;
  batched dirty flush via JetStream pull consumer + single-transaction
  `clause.OnConflict` upserts; Sobek profiler with Go accelerators bound
  via `vm.Set()`; npm plugin packages with `sheidan.plugin.yaml` manifests,
  optional Go modules, `sheidan build` generating
  `internal/plugins/registry_gen.go`.
- Draft (`sheidan-draft`, slices 01-16): Gin + Templ + GopherJS notes app,
  21-slot named middleware chain, `db.Open` handling `file:` / `libsql://` /
  `http(s)://` / `ws(s)://` DSNs with `WithAuthToken`, CLI, pprof debug
  gating. Slices 17-21 (sessions, CSRF, rate-limit, cache, static/i18n)
  are planned but not implemented. The draft diverges from
  `architecture.md` on rendering/client (Templ/GopherJS vs Vue/Sobek/Pinia),
  so its *patterns* (DSN handling, notes CRUD, debug gating, named slots,
  handler status mapping) are reference material, not code to copy.
- Environment: Go 1.27.5, Node 26.15.1, npm 11, pnpm 12, proxy.golang.org
  reachable, a Sobek build already in the module cache.

## Verification guidelines

- Every task ends with `go build ./...` and `go test ./...` green for the
  packages it touches (from the repo root, unless a nested module is
  explicitly created); `go vet ./...` clean.
- New behavior ships with tests in the same task (table tests where the
  draft used them); no task is done on code inspection alone.
- The notes example must be demonstrable end-to-end: build, boot in
  `monolith` mode, create/read/update/delete a note over HTTP, see it
  rendered server-side, and find it persisted after restart.
- Claims added to `README.md` / docs must match shipped behavior. Anything
  deferred is named as deferred, not implied as done.
- Do not copy draft source files verbatim into this repo; reimplement
  patterns and credit the draft only where a task says so.

## Open questions

1. Fidelity vs. vertical slice: implement the full architecture as literally
   as possible (embedded JetStream, real Vue SSR inside Sobek, esbuild AST
   splitting of labeled blocks), accepting a larger first cut, or a
   runnable core that implements each subsystem in a simplified but honest
   form and documents the remaining gaps?
2. Notes example shape: a TS/Vue plugin per the plugin spec (manifest,
   `@sync` component, Vue UI, optional Go accelerator) hosted by a Go app,
   or a Go-native app exercising only the host APIs?
3. Bus / persistence defaults: embedded NATS in monolith mode (with JetStream
   if feasible, else an in-process bus behind the same interface) and local
   `file:` SQLite via GORM as the default, with Turso/libsql DSNs supported
   but not required to run; or require an external NATS/JetStream for
   everything?
4. CLI scope: implement `sheidan new` (scaffold from the notes template)
   and `sheidan build` (registry codegen) plus `run`, and keep DCDC as the
   optional external path named in the README; or defer scaffolding and
   correct the README instead?
5. Frontend toolchain: pin the JS side to npm (simplest, matches Node
   prerequisite) and drive esbuild through its Go API, or use pnpm?

## Task dependencies

- TASK-001 first. TASK-002 depends on 001. TASK-003, TASK-004, TASK-005
  depend on 002. TASK-006 depends on 003 + 004. TASK-007, TASK-008 depend
  on 002 + 005. TASK-009 (Refactor) depends on 001-008. TASK-010 depends
  on 007 + 008. TASK-011 depends on 006 + 010. TASK-012 depends on 011.
  TASK-013 depends on 012. TASK-014 depends on 013. TASK-015 (Refactor)
  depends on 010-014. TASK-016 depends on 015. TASK-017 depends on 016.
- The questionnaire must be answered and the blueprint committed before
  TASK-001 starts.

## Tasks

### Phase 1 - Foundations

 - [x] [TASK-001-scaffold-config](./docs/PLAN-sheidan-TASK-001-scaffold-config.md)
 - [x] [TASK-002-ecs-core](./docs/PLAN-sheidan-TASK-002-ecs-core.md)
 - [x] [TASK-003-sobek-pool-profiler](./docs/PLAN-sheidan-TASK-003-sobek-pool-profiler.md)

### Phase 2 - Runtime and sync

 - [ ] [TASK-004-bus-ticks](./docs/PLAN-sheidan-TASK-004-bus-ticks.md)
 - [ ] [TASK-005-persistence-dirty-flush](./docs/PLAN-sheidan-TASK-005-persistence-dirty-flush.md)
 - [ ] [TASK-006-plugin-registry-codegen](./docs/PLAN-sheidan-TASK-006-plugin-registry-codegen.md)
 - [ ] [TASK-007-ast-splitting](./docs/PLAN-sheidan-TASK-007-ast-splitting.md)
 - [ ] [TASK-008-sheidan-core-ts](./docs/PLAN-sheidan-TASK-008-sheidan-core-ts.md)
 - [ ] [TASK-009-refactor-runtime](./docs/PLAN-sheidan-TASK-009-refactor-runtime.md)

### Phase 3 - Rendering and host

 - [ ] [TASK-010-vue-ssr-hydration](./docs/PLAN-sheidan-TASK-010-vue-ssr-hydration.md)
 - [ ] [TASK-011-gin-host-rpc](./docs/PLAN-sheidan-TASK-011-gin-host-rpc.md)
 - [ ] [TASK-012-cli-new-build-run](./docs/PLAN-sheidan-TASK-012-cli-new-build-run.md)

### Phase 4 - Notes example and docs

 - [ ] [TASK-013-notes-plugin](./docs/PLAN-sheidan-TASK-013-notes-plugin.md)
 - [ ] [TASK-014-notes-host-example](./docs/PLAN-sheidan-TASK-014-notes-host-example.md)
 - [ ] [TASK-015-refactor-host-example](./docs/PLAN-sheidan-TASK-015-refactor-host-example.md)
 - [ ] [TASK-016-docs-readme](./docs/PLAN-sheidan-TASK-016-docs-readme.md)
 - [ ] [TASK-017-e2e-verification](./docs/PLAN-sheidan-TASK-017-e2e-verification.md)

## Answers

1. Fidelity: **Literal full architecture** — embedded JetStream, real Vue
   SSR inside Sobek, full esbuild AST splitting of labeled blocks,
   distributed roles. Larger/riskier cut; any piece that proves blocked
   must be reported as such, not silently stubbed.
2. Notes shape: **TS/Vue plugin + Go host** — `examples/notes` carries a
   `sheidan.plugin.yaml`, `@sync` Note component, systems and Vue UI,
   hosted by a Go main.
3. Defaults: **Embedded monolith + `file:` SQLite** — `mode: monolith`
   boots an embedded `nats-server` (`DontListen`) with JetStream; DB
   defaults to `file:./data/sheidan.db`. Turso/libsql and external NATS
   remain supported via `sheidan.yaml` / `SHEIDAN_DB`.
4. CLI: **Implement `new` / `build` / `run`** — `new` scaffolds from the
   notes template, `build` runs registry codegen + bundle splitting,
   `run` boots the app. DCDC stays the optional external front door.
5. Frontend toolchain: **pnpm + esbuild Node CLI** — pnpm workspace;
   esbuild invoked from Node, not the Go API. `sheidan build`
   orchestrates the Node build step.
