# TASK-012 — CLI: `new`, `build`, `run`

**Dependencies:** TASK-006, TASK-011. **Phase:** 3 — Rendering and host.

## Objective

Deliver the CLI the README promises: `sheidan new <name>` scaffolds a
project, `sheidan build` generates the plugin registry, and
`sheidan run` boots the app. DCDC stays the optional external
front door named in the README; this task does not reimplement DCDC.

## Scope

- `cmd/sheidan`: subcommands `new`, `build`, `run`, `help` with usage
  text. Unknown subcommand exits 2 (draft convention). `run` loads
  `sheidan.yaml`, builds the host via TASK-011, and serves.
- `new <name>`: copies a template derived from `examples/notes`
  (TASK-013/014, or a minimal placeholder template if those land
  after this task — but then TASK-014 must regenerate it from the
  finished example; state which happened), renames module/plugin ids,
  and leaves the project buildable with the documented commands.
  Refuse to overwrite a non-empty directory.
- `build`: runs TASK-006 codegen + TASK-007 bundle splitting for the
  project's plugins, writing `internal/plugins/registry_gen.go` and
  client/server bundles under a documented output dir.
- Exit codes and error messages are stable enough to document in
  TASK-016.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: `new` scaffolds a buildable tree and refuses overwrite,
  `build` on a fixture produces the registry file, `help`/unknown
  command exit codes.

## Verification

Run build/vet/test as above; scaffold a throwaway project in a temp
dir and show it builds.
