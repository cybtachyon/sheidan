# TASK-017 — End-to-end verification and smoke test

**Dependencies:** TASK-016. **Phase:** 4 — Notes example and docs.

## Objective

Prove the whole thing from a clean checkout state: fresh build, full
test suite, scaffold a project with the CLI, and run the notes
example's create/list/patch/delete flow including restart persistence.

## Scope

- Script the smoke test as `scripts/smoke.sh` (or `.ps1` if that fits
  this Windows-first repo — choose one and document it): `go build
  ./...`, `go vet ./...`, `go test ./...`, JS package tests, `sheidan
  new` into a temp dir + build that project, boot `examples/notes`
  on an ephemeral port with a temp DB, exercise the HTTP flow with
  curl, restart, and confirm persistence. The script must clean up
  its temp state and exit non-zero on any failure.
- Fix any defects the smoke test surfaces (in a follow-up commit
  referencing this task), or if a defect is out of scope, stop and
  report it as a blocker instead of weakening the script.
- Confirm `git status` is clean apart from intended commits; generated
  files are either committed (per TASK-006/007 rules) or gitignored
  consistently.

## Definition of Done

- Smoke script passes end-to-end from a clean state.
- `go build ./...`, `go vet ./...`, `go test ./...` all green.
- Final report lists: what shipped, deviations from
  `docs/architecture.md`, and remaining gaps.

## Verification

Run the smoke script once and paste its summary into the report.
