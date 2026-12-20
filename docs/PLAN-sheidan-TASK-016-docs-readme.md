# TASK-016 — README and documentation reconciliation

**Dependencies:** TASK-015. **Phase:** 4 — Notes example and docs.

## Objective

Bring `README.md` and the docs in line with what actually shipped,
without contradicting its claims where they are true, and record the
honest gaps (e.g. JetStream fallback, SSR engine choice, distributed
mode readiness).

## Scope

- Update `README.md`: keep the pitch, prerequisites (Go, Node, DCDC
  optional), `dcdc sheidan new` and `go install` / `sheidan new`
  flows only where TASK-012 delivers them; feature list mapped to
  shipped subsystems; a runnable `examples/notes` quickstart with
  verified commands; architecture link. Fix the `go install`
  command if the pinned install path differs from what works.
- Add `docs/plugins.md` (manifest, component authoring, labeled
  blocks, accelerators, build) and `docs/architecture.md` addendum
  notes only for deviations — do not rewrite the original spec
  silently; annotate what is implemented, simplified, or deferred.
- Seed `AGENTS.md` with the repo's real conventions learned during
  implementation (module layout, test commands, driver quirks found),
  kept lean.
- Every command in the docs is run once before committing this task.

## Definition of Done

- All documented commands verified by execution in this task.
- No README claim lacks a corresponding shipped feature or an
  explicit "deferred/roadmap" marker.
- Docs render as plain Markdown with correct relative links.

## Verification

Re-run the quickstart from a clean shell (temp data dir); report the
commands and outputs.
