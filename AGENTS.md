# Sheidan

- Go 1.27.5 module `github.com/cybtachyon/sheidan`. The host is
  pure Go (Gin, Sobek, NATS, GORM); plugins are TypeScript/Vue.
  The architecture is in [docs/architecture.md](docs/architecture.md)
  (original spec plus an implementation-status addendum), the plugin
  contract in [docs/plugins.md](docs/plugins.md), and the work plan
  in [PLAN-sheidan.md](PLAN-sheidan.md).
- Layout: `config/` loads and validates `sheidan.yaml` (env overrides
  `SHEIDAN_MODE`, `SHEIDAN_ADDRESS`, `SHEIDAN_PORT`,
  `SHEIDAN_NATS_URL`, `SHEIDAN_DB`, `SHEIDAN_DEBUG`); `entity/`
  defines the canonical `urn:dc:<region>:...` EntityID; `ecs/` is the
  component store; `db/` is the GORM/Turso persistence layer; `bus/`
  and `ticks/` are the NATS nervous system and tick scheduling;
  `sdk/` is the Sobek pool, profiler, and accelerator bindings;
  `render/` does Vue SSR in Sobek; `plugin/` parses manifests,
  enforces permissions, and generates the registry; `internal/build`
  is the Node/esbuild AST splitter; `internal/strictyaml` is shared
  strict-YAML loading; `cmd/sheidan` is the CLI (`new`/`build`/`run`);
  `packages/core` is `@sheidan/core` (decorators, Pinia sync store,
  hydration); `examples/notes` is the runnable example. Keep
  packages small and `internal/` for host-only code.
- Dependencies are pinned in `go.mod` and retained by `tools.go`
  (build tag `tools`). Verify every API against the pinned version
  in the module cache before using it. The draft at
  `C:\Users\Derek\src\sheidan-draft` is reference for patterns only;
  do not copy its source verbatim.
- Frontend toolchain is pnpm with esbuild invoked from Node, not the
  Go API — never add an esbuild Go dependency. Install the build
  dependencies once with `pnpm install --dir internal/build`; the
  `@sheidan/core` workspace package is consumed via `workspace:*`.
- `mode: monolith` must stay runnable with no external services:
  embedded NATS server (JetStream, `DontListen`) and a local
  `file:` SQLite DSN.
- CGO is required for SQLite: `CGO_ENABLED=1` plus a C compiler on
  `PATH` (CLion's MinGW `gcc` on this machine). `go build ./...`,
  `go vet ./...`, and `go test ./...` run from the repo root;
  also run `pnpm --filter @sheidan/core test` for TS changes and
  `node --test` in `internal/build` for splitter changes.
- `sheidan build` resolves `internal/build` via `runtime.Caller`
  from the source path embedded when the CLI was built — build the
  CLI from this checkout, and `sheidan new` emits a `replace`
  directive at the checkout so scaffolds build pre-release. The
  notes host builds plugin bundles at startup (first boot ~3s);
  generated `dist/` and `data/` are gitignored.
- Generated code (`internal/plugins/registry_gen.go`) is written by
  `sheidan build`; do not edit it by hand.
- Doc comments start with the name and state what it does. Tests
  ship with new behavior; run `go build ./...`, `go vet ./...`, and
  `go test ./...` before committing.
