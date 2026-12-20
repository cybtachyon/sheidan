# TASK-005 — Persistence: GORM/Turso store, ECS rows, batched dirty flush

**Dependencies:** TASK-001, TASK-002, TASK-004. **Phase:** 2 — Runtime and sync.

## Objective

Persist ECS state as `(entity_id, component_type)` rows with JSON
payloads and `schema_version`, plus standard GORM metadata models, and
flush dirty components in single-transaction batches.

## Scope

- `db` package adapted from the draft's proven pattern (reimplemented,
  not copied verbatim): `Open(dsn, opts...)` handling `file:` local
  SQLite and `libsql://` / `http(s)://` / `ws(s)://` remote DSNs with a
  `WithAuthToken` option; parent-directory creation for `file:` DSNs.
  Verify the driver APIs against the pinned versions.
- ECS row model: composite primary key `(entity_id, component_type)`,
  `payload` JSON, `schema_version`, updated timestamp. AutoMigrate on
  open where the host requests it.
- Dirty flush consumer: drains dirty records from TASK-002 via the
  TASK-004 stream, then writes with `clause.OnConflict` upserts in
  `CreateInBatches` inside one transaction per batch; ACK only after
  commit. Ephemeral (`persist: false`) components never reach the store.
  `schema_version` mismatches on read are reported, not silently
  upgraded.
- A small repository for notes-shaped metadata is out of scope here;
  TASK-013/014 build on these primitives.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests (against a temp `file:` SQLite DB) cover: DSN dispatch incl.
  auth-token path construction, upsert updates an existing row instead
  of duplicating, batch flush commits all-or-nothing, ephemeral
  components are not persisted, schema version round-trips.

## Verification

Run build/vet/test as above.
