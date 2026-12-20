# TASK-001 — Scaffold, dependency pinning, config and EntityID

**Dependencies:** none. **Phase:** 1 — Foundations.

## Objective

Turn the empty repo into a buildable Go module with the dependency floor
pinned, a `sheidan.yaml` config loader, and the canonical `EntityID` type.

## Scope

- Pin direct dependencies needed by later tasks (gin, sobek, nats client +
  embedded server, gorm + sqlite/libsql drivers, yaml). The JS side is a
  pnpm workspace (TASK-008/007): esbuild runs via its Node CLI, not the
  Go API, so no esbuild Go dependency is needed.
  Prefer versions already proven in the draft where compatible; verify
  APIs against the exact pinned versions, not memory. Do not import draft
  code verbatim.
- `config` package: load `sheidan.yaml` with `mode: monolith|distributed`,
  address/port, NATS URL and role toggles (`gateway`, `ecs_worker`,
  `persister`), DB DSN. Defaults must make `monolith` runnable with no
  external services. Unknown mode / missing required distributed fields
  fail with a clear error. Env overrides where the draft used them
  (`SHEIDAN_DB`, `SHEIDAN_DEBUG` pattern) are acceptable if documented.
- `EntityID`: parse/validate canonical `urn:dc:<region>:<...>` form used
  in `docs/architecture.md`, plus a plugin-scoped construction helper.
  Reject empty segments / wrong prefix.
- Repo hygiene: Makefile targets (`test`, `vet`, `build`), `.gitignore`
  additions for generated bundles / local DBs / node_modules (preserve
  existing entries), a short `AGENTS.md` seed only if it aids later
  subagents (style: declarative, doc comments starting with the name).

## Definition of Done

- `go build ./...` and `go vet ./...` pass; `go test ./...` passes.
- Config tests cover monolith defaults, distributed validation, malformed
  YAML; EntityID tests cover valid/invalid forms.
- `git status` shows only intentional new files.

## Verification

Run `go build ./...`, `go vet ./...`, `go test ./...` and report results.
