# TASK-014 — Notes host app in `examples/notes` with `sheidan.yaml`

**Dependencies:** TASK-011, TASK-013. **Phase:** 4 — Notes example and docs.

## Objective

Make `examples/notes` a runnable app: a Go `main` that loads
`sheidan.yaml` (monolith mode), registers the notes plugin, serves
SSR list/detail pages, JSON CRUD endpoints, and the client bundle.

## Scope

- `examples/notes/main.go` + `sheidan.yaml` + README: default
  `file:./data/sheidan.db`, port configurable, `SHEIDAN_DB` /
  `SHEIDAN_DEBUG` honored. Boot order: config → db → bus → store →
  flush consumer → engine → serve; clean shutdown on signal.
- Routes: `GET /` and `GET /notes` (SSR HTML for browsers, JSON for
  API clients, as in the draft's content negotiation), `POST /notes`,
  `GET /note/:id`, `PATCH /note/:id`, `DELETE /note/:id` with the
  draft's status mapping (400 malformed id, 404 missing, 201 create,
  204 delete, 500 other). JSON handlers operate through the ECS
  store/flush path, not a bypass model.
- The client bundle is served and hydrates the SSR pages; a note
  created via the API appears in the SSR list and survives a restart
  (persistence proof).
- `go run ./examples/notes` from the repo root must work after the
  documented first-time build steps only.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Integration test boots the host on an ephemeral port with a temp
  DB and exercises create → list (JSON + HTML contains the title) →
  patch → get → delete → 404, plus a restart-persistence check.
- Example README documents prerequisites and exact run commands.

## Verification

Run build/vet/test as above, then manually boot once and curl the
list/create flow.
