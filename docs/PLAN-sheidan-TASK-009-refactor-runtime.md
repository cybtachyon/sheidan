# TASK-009 — Refactor: review Phase 1–2

**Dependencies:** TASK-001 through TASK-008. **Phase:** 2 — Runtime and sync.

Review the files touched by the previous 8 commits and identify the following code risks:
 - **Multiple Sources of Truth**: Same calculations done in multiple places.
 - **Duplicate Code**: Nearly-identical code in multiple methods.
 - **Bloaters**: Too many things done in a single method or class.
 - **Data Clumps**: Single variables that travel in a group for multiple methods.
 - **Shotgun Edits**: Commits with singular changes that touch multiple files.
 - **Feature Envy**: Method where over 50% of the code manipulates a different class.
 - **Magic Numbers**: Literals without context in method bodies.
 - **Overengineering**: Methods with single lines of code or slim classes.

Then address and resolve each risk.

## Scope

- Review only files introduced by TASK-001–008. Fix risks found with
  tests still green; do not add features or change public behavior.
  Where a risk is a deliberate trade-off (e.g. a pool reset helper),
  record it as accepted in the report instead of refactoring.
- Re-run `go build ./...`, `go vet ./...`, `go test ./...` (and the
  TASK-008 JS tests if touched) after each fix batch.

## Definition of Done

- Every risk category above is explicitly addressed (fixed or accepted
  with a reason) in the report.
- Full Go test/vet suite green; no behavior changes.

## Verification

Run build/vet/test as above and list each risk and its disposition.
