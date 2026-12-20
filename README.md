Ambition alone doesn't cut it. Be incisive.

**Sheidan** is the framework for:
 - Solving hard web problems with out-of-the-box tools.
 - Building apps with clearly-written TypeScript plugins.
 - Scaling to cloud-size with profiling and config, not full rewrites.


## Prerequisites

 - [Go](https://go.dev/doc/install) 1.27.5
 - [Node](https://nodejs.org/en/download) 26 and [pnpm](https://pnpm.io) 12
 - A C compiler (for CGO / SQLite), e.g. MinGW's `gcc` on `PATH`
 - [DCDC](https://github.com/cybtachyon/dcdc) _Optional_ CLI tool for cloud projects.

There is no published Go module version yet, so build the CLI from a
source checkout (see below). The Node dependencies for the frontend
build are installed once with:

```bash
pnpm install --dir internal/build
```

## Getting Started

### DCDC (optional, external)

```bash
dcdc sheidan new my-project
```

DCDC is a separate front door for cloud projects; it is not part of
this repository.

### CLI (from a source checkout)

```bash
go build -o sheidan ./cmd/sheidan   # or: go install ./cmd/sheidan
sheidan new my-project
cd my-project
go mod tidy
go build ./...
sheidan build
sheidan run
```

`go install ./cmd/sheidan` installs from the checkout you are in; a
`go install` of a remote URL (e.g. `go install
https://github.com/cybtachyon/sheidan`) is not valid Go syntax and
there is no published version to fetch yet. `sheidan new` emits a
`replace` directive pointing at the checkout the CLI was built from,
so a scaffolded project builds before any release exists.

`sheidan build` writes `internal/plugins/registry_gen.go` and
per-system client/server bundles under `dist/`. It locates its Node
build scripts from the source path embedded when the CLI was built,
so build the CLI from this checkout.

The CLI subcommands are `new <name>`, `build [dir]`, `run [dir]`, and
`help` (exit codes: `0` success, `1` error, `2` usage error).

## Example: notes

A runnable app — a `Note` component, CRUD systems, Vue list/detail
views, and a Go slug accelerator — hosted by a Go main in monolith
mode with no external services:

```bash
pnpm install --dir internal/build   # once, from the repository root
go run ./examples/notes
```

The server listens on `127.0.0.1:8080` (from
`examples/notes/sheidan.yaml`). First boot builds the plugin bundles
(a few seconds); later boots reuse `examples/notes/dist/`.

```bash
curl -X POST localhost:8080/notes -H 'Content-Type: application/json' \
  -d '{"title":"First Note","body":"hello"}'
curl localhost:8080/notes                       # JSON
curl -H 'Accept: text/html' localhost:8080/notes   # SSR list
curl localhost:8080/note/first-note
```

Notes persist in a local SQLite file (`file:./data/sheidan.db`,
relative to `sheidan.yaml`). See
[examples/notes/README.md](examples/notes/README.md) for the full
endpoint table and the write-path walkthrough.

## Configuration

Hosts load `sheidan.yaml` (`mode`, `address`, `port`, `roles`, `db`,
`debug`). `mode: monolith` boots an embedded NATS server with
JetStream and a local `file:` SQLite DSN — no external services.
`mode: distributed` connects to an external NATS/JetStream cluster
via `nats.url`. Environment overrides follow the `SHEIDAN_*` pattern
(`SHEIDAN_MODE`, `SHEIDAN_ADDRESS`, `SHEIDAN_PORT`, `SHEIDAN_NATS_URL`,
`SHEIDAN_DB`, `SHEIDAN_DEBUG`); see the `config` package.

## Features

 - **Plugin-based Design**: Start from an example plugin and build the
   features you need now. Plugins are TypeScript/Vue packages with a
   `sheidan.plugin.yaml` manifest; `sheidan build` generates the Go
   registry (`internal/plugins/registry_gen.go`) and splits each
   system into client and server bundles. See
   [docs/plugins.md](docs/plugins.md).
 - **Vue UI as First-class Components**: Write client components as
   usual and get server-side rendering too — Vue 3 SSR runs inside
   the pooled Sobek runtime, with Pinia hydration and interest-based
   delta sync.
 - **Unified Single Component Features**: Write a feature's business
   logic in one file and specify what synchronizes where with
   `@sync` / `@server` / `@client` annotations and `synced:` /
   `server:` / `client:` labeled blocks, split at build time by an
   esbuild AST transform.
 - **Write for Speed First and Scale Second**: A Sobek profiler wraps
   system calls; hot paths become Go accelerators bound via
   `vm.Set()`. Tick modes (`onDemand`, `onStream`, `throttled`) and
   `mode: distributed` role toggles let you scale without rewriting.
 - **Proven Frameworks Under the Hood**: Gin for HTTP/RPC, GORM for
   persistence (ECS rows keyed by `(entity_id, component_type)` with
   JSON payloads, flushed from JetStream in single transactions), and
   NATS/JetStream as the nervous system.

## Known limits

 - No published Go version; install from a checkout (above).
 - `sheidan build` resolves its Node build scripts via the source
   path embedded when the CLI was built — a checkout build is the
   supported path.
 - Distributed mode is wired to an external NATS/JetStream cluster
   but has only been tested against a locally-started NATS server,
   not a live cluster.
 - Vue views support `<script setup>` SFCs with plain CSS only.
 - The notes example's duplicate-create check is check-then-act, so
   two concurrent creates of the same title can both pass the check.
 - First boot builds plugin bundles (a few seconds).
 - DB tests need `CGO_ENABLED=1` and a C compiler on `PATH`.

## Documentation

 - **[Architecture](docs/architecture.md)** — the design spec, with
   an implementation-status addendum at the end.
 - **[Plugins](docs/plugins.md)** — manifests, component authoring,
   labeled blocks, accelerators, and building.
 - **[Notes example](examples/notes/README.md)** — runnable quickstart
   and endpoint reference.
