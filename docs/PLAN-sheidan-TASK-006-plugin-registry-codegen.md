# TASK-006 — Plugin manifests, registry and `sheidan build` codegen

**Dependencies:** TASK-001, TASK-003, TASK-004. **Phase:** 2 — Runtime and sync.

## Objective

Make plugins first-class: parse and validate `sheidan.plugin.yaml`,
enforce permissions, and generate `internal/plugins/registry_gen.go`
from the plugin set at `sheidan build` time, exactly as
`docs/architecture.md` prescribes.

## Scope

- Manifest schema per the architecture: `id`, `version` (semver),
  optional `goModule`, `permissions` (`natsPublish`, `natsSubscribe`,
  `execTimeoutMs` default 50), `systems[]` (`name`, `entry`,
  optional `goAccel`, `mode`, `subject`, `maxHz`). Validate tick
  requirements (TASK-004 rules) and semver shape; reject duplicate
  system names within a plugin and duplicate plugin ids across a build.
- Permission enforcement at runtime: publishes/subscriptions outside
  the allowlists are refused with a typed error; per-system execution
  uses the manifest timeout (TASK-003). Enforcement is a checkable
  function, not documentation.
- Registry + codegen: `sheidan build` scans plugin directories,
  validates, and writes `internal/plugins/registry_gen.go` registering
  each plugin's systems and Go accelerators. Generated file must be
  deterministic (sorted) so re-running build produces no diff. The
  generated package compiles against a stub plugin fixture in tests.
- Plugin directory layout validation: `src/components`, `src/systems`,
  `src/ui`, optional `pkg/accel`, optional `migrations` — warn on
  missing optional dirs, error on missing required ones.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: valid manifest parse, each validation failure, permission
  allow/deny for publish and subscribe, deterministic codegen (run twice,
  byte-identical), generated code compiles.

## Verification

Run build/vet/test as above; show the fixture generated file in the report.
