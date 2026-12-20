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

## Refactor report

Completed with `go build ./...`, `go vet ./...`, `go test ./...`
(CGO_ENABLED=1, CLion MinGW gcc on PATH), `pnpm --filter
@sheidan/core test` (37 pass), and `pnpm --dir internal/build test`
(23 pass). No public behavior changed; error strings preserved.

- **Multiple Sources of Truth — fixed.** The DSN scheme list
  (`file:`, `libsql://`, `http(s)://`, `ws(s)://`) was enumerated in
  both `config.validateDSN` and `db.classifyDSN`; it now lives once in
  `config.ClassifyDSN` and `db.Open` reuses it. The NATS URL grammar
  (`nats`/`tls` scheme, host required) was duplicated in
  `config.validateNATSURL` and `bus.validateExternalURL`; it now lives
  once in `config.NATSURLProblem`, wrapped under each package's
  prefix. The 50ms exec-timeout default was stated in `sdk` and
  `plugin`; `plugin.DefaultExecTimeout(Ms)` now derives from
  `sdk.DefaultTimeout`. The TS control-character class was defined
  twice in `@sheidan/core`; `entity.ts` now imports `CONTROL` from
  `util.ts`.
- **Duplicate Code — fixed.** `config.Parse` and `plugin.Parse`
  carried identical strict-YAML + second-document rejection; both now
  use `internal/strictyaml.Decode` (new, with its own tests).
  `sdk.Pool.Run`/`Call` duplicated acquire/profile/timeout/export via
  a new `invokeOn` helper. `ticks` `invoke`/`call` merged into
  `call`, and the onStream/throttled subscribe-or-rollback blocks
  merged into `Scheduler.subscribe`. `bus.DirtyMessage` Ack/Nak/Term
  merged into `settle`. `plugin.Enforcer` CheckPublish/CheckSubscribe
  merged into `check`. `plugin.CheckLayout`'s required/optional loops
  merged via `checkPluginDir`. `db.Repository` Get/ListByType share
  `instanceFromRow`. `ecs.Store` Create/Update share
  `writeDescriptor`/`prepareWrite` and `unknownTypeErr`/`notFoundErr`;
  `Descriptor.Persistable`/`HasPersistableField` share
  `isPersistableField`. `store.ts` `applyDelta`/`applyOptimistic`
  share `mergeRecord`; `normalizeHydration` flattens both payload
  shapes into one validation pass.
- **Bloaters — accepted, with one split.** `Manifest.Validate`,
  `Policy.Validate`, `CheckLayout`, and `ecs.Store` methods are long
  but cohesive validation / single-responsibility flows; splitting
  them further would scatter invariants. The genuinely long,
  duplicated bodies above were split out instead.
- **Data Clumps — accepted.** `(plugin, scope)` already has a `Key`
  type in Go and a keyed `Map` in TS; `(entityId, mutationId)` is a
  natural pair of action arguments, not a shared struct. Config
  defaults already use `Normalized()` structs (`DirtyStreamConfig`,
  `FlusherConfig`).
- **Shotgun Edits — accepted.** Visibility rules necessarily mirror
  across Go (`ecs`, `internal/build` descriptor), TS decorators, and
  the transform — separate languages, pinned by cross-tests. The
  root `.gitignore` `test/` trap (a Vue-template leftover) was
  removed after verifying `packages/core/.gitignore` negations keep
  the tracked `packages/core/test/` visible; no other `test/`
  directory relied on the rule.
- **Feature Envy — none found.** Adapters (`bus.Host`,
  `hostSubscription`, `subscription` wrappers) delegate to their own
  types; `ticks.Policy.Validate` uses its own package's
  `validateSubject`. No method spends >50% manipulating another
  type's internals.
- **Magic Numbers — fixed where context-free.** `nats.MaxAckPending(256)`
  became `dirtyMaxAckPending`; the two `5 * time.Second` embedded-
  server bounds became `embeddedServerTimeout`. Accepted: `0o755`/
  `0o644` file modes (conventional), the `5`-token sync-subject shape
  (scheme structure, documented), and descriptor `version: 1` in JS
  (no Go constant is importable from Node; Go's
  `DescriptorVersion` is the pinned source and tests check agreement).
- **Overengineering — accepted.** One-line wrappers
  (`invoke`, `AllowPublish`, `TimeoutForSystem`, `__sheidan*`
  aliases, `stubHost`) are public API surface, transform-emitted
  names, or idempotency adapters; removing them would change the
  contract. `Repository.upsertChunk`'s `CreateInBatches(rows,
  r.batchSize)` on an already-bounded chunk is redundant but
  harmless; left in place to avoid churn.

Latent issue fixed opportunistically (unreachable in practice):
`ecs.Store.Create`/`Update` cloned the dirty payload *after*
mutating the store, so a clone failure would have returned an error
while leaving a written instance behind. The clone now happens
before mutation; success-path behavior is unchanged.

Pre-existing issues noted for review (not fixed, out of scope):
`config.config()` and `applyEnv` repeat pointer-deref handling
per field (idiomatic, left as-is); `entity.Segments()` re-parses via
`Valid()` before splitting (minor double work); `db.Open` sets
`SetMaxOpenConns(1)` only for file DSNs, silently ignoring the
`gdb.DB()` error (pre-existing).
