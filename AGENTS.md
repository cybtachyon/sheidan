# Sheidan

- Go 1.27.5 module `github.com/cybtachyon/sheidan`. The host is
  pure Go (Gin, Sobek, NATS, GORM); plugins are TypeScript/Vue.
  The full architecture is in [docs/architecture.md](docs/architecture.md)
  and the work plan is [PLAN-sheidan.md](PLAN-sheidan.md).
- Layout: `config/` loads and validates `sheidan.yaml`; `entity/`
  defines the canonical `urn:dc:<region>:...` EntityID. Later
  tasks add `db/`, `internal/`, `cmd/sheidan`, and
  `examples/notes`. Keep packages small and `internal/` for
  host-only code.
- Dependencies are pinned in `go.mod` and retained by `tools.go`
  (build tag `tools`). Verify every API against the pinned
  version in the module cache before using it. The draft at
  `C:\Users\Derek\src\sheidan-draft` is reference for patterns
  only; do not copy its source verbatim.
- Frontend toolchain is pnpm with esbuild invoked from Node, not
  the Go API. The pnpm workspace and `@sheidan/core` land in
  TASK-008; do not add an esbuild Go dependency.
- `mode: monolith` must stay runnable with no external services:
  embedded NATS server and a local `file:` SQLite DSN. Env
  overrides follow the `SHEIDAN_DB` / `SHEIDAN_DEBUG` pattern and
  are documented in the `config` package.
- Doc comments start with the name and state what it does. Tests
  ship with new behavior; run `go build ./...`, `go vet ./...`,
  and `go test ./...` before committing.
