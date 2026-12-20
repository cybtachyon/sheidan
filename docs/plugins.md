# Plugins

A Sheidan plugin is a TypeScript/Vue package with a
`sheidan.plugin.yaml` manifest, optionally paired with a Go module
that provides accelerators. `sheidan build` generates the Go plugin
registry (`internal/plugins/registry_gen.go`) and splits each declared
system into client and server bundles. The working example is
[`examples/notes/plugin`](../examples/notes/plugin/) — read its
[README](../examples/notes/plugin/README.md) for a complete, running
plugin before writing your own.

## Layout

```text
@org/sheidan-plugin-<name>/
├── sheidan.plugin.yaml      # Manifest: id, permissions, systems
├── go.mod                   # Optional Go module for accelerators
├── pkg/accel/               # Optional: Go functions bound into Sobek
├── src/
│   ├── components/          # ECS components (@sync / @server / @client)
│   ├── systems/             # TS systems (delegating to accelerators)
│   └── ui/                  # Vue 3 views bound to ECS entities
└── migrations/              # Optional SQLite/Turso index changes
```

`src/components`, `src/systems`, and `src/ui` are required;
`pkg/accel` and `migrations` are optional (absence is a warning).
`sheidan new` scaffolds this shape under `plugins/<name>/`; the notes
example keeps its plugin directly at `examples/notes/plugin/`. Either
works: `plugin.Scan` accepts a directory containing a manifest or a
parent whose immediate subdirectories contain one.

## Manifest

```yaml
id: notes                      # Unique namespace prefix (one NATS token)
version: 0.1.0                 # Strict semver
goModule: github.com/cybtachyon/sheidan/examples/notes/plugin  # Optional
permissions:
  natsPublish:                 # Outbound subject patterns
    - notes.>
  natsSubscribe:               # Inbound subject patterns
    - notes.>
    - pinia.sync.notes.>
  execTimeoutMs: 50            # Sobek interrupt threshold (default 50)
systems:
  - name: CreateNote
    entry: ./src/systems/create.ts
    goAccel: NoteSlug          # Optional Go symbol bound via vm.Set()
    mode: onDemand             # onDemand | onStream | throttled
    # subject: required for onStream / throttled
    # maxHz: required for throttled
```

Notes on the fields:

- `goModule` must be a real Go import path, not a URL — it is joined
  with `/pkg/accel` to form the generated import. URLs are rejected
  by manifest validation.
- Permissions are enforced at runtime by `plugin.Enforcer`: publish
  subjects must be concrete (no wildcards) and covered by a
  `natsPublish` pattern; subscriptions may not be broader than a
  `natsSubscribe` pattern.
- `execTimeoutMs` sets the per-invocation Sobek interrupt threshold
  (default 50 ms, from `sdk.DefaultTimeout`).
- Tick rules (`subject` required for `onStream`/`throttled`, `maxHz >
  0` for `throttled`) are validated by the `ticks` package.

## Components

Components are `@Component` classes from `@sheidan/core`. Field
visibility decorators decide which bundle each field lands in:

```ts
import { Component, sync, server, client } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Note {
  @sync({ persist: true }) title: string = '';
  @sync({ persist: true }) body: string = '';
  @server storageKey: string = '';        // Server bundle only
  @client isEditing: boolean = false;     // Client only, stubbed on server
}
```

- `@sync` — kept on both targets: SSR-hydrated and delta-synced via
  the Pinia store, keyed by canonical EntityID
  (`urn:dc:<region>:<plugin>:<id>`). `persist: true` marks the field
  dirty for the GORM flush.
- `@server` — removed from the client bundle and from hydrated state.
- `@client` — kept on the client; replaced by a bare declaration on
  the server. `persist: true` on `@client` is rejected.

Methods use labeled blocks, split by the build-time AST transform:

```ts
async create(title: string, body: string) {
  synced: {
    this.title = title;                  // Optimistic client, authoritative server
  }
  server: {
    this.storageKey = `notes/${NoteSlug(title)}`;  // RPC stub on client
  }
  client: {
    this.isEditing = false;              // Stripped from server bundle
  }
}
```

`synced:` runs optimistically on the client (with mutation-ID
rollback on failure) and authoritatively on the server. `server:`
becomes a client-side NATS-backed RPC stub
(`__sheidanRpc("<plugin>.<Class>.<method>")`). `client:` is stripped
from the server bundle. The transform records every component, field,
and block in `descriptor.json` alongside the bundles.

Vue views are read-only projections of `@sync` state from the Pinia
store; they never read `@server` or `@client` state. Only
`<script setup>` SFCs with plain CSS are supported.

## Systems and accelerators

A system is a thin TS entry that delegates to component methods. The
manifest's `mode` schedules it: `onDemand` runs on RPC/view hydration,
`onStream` is triggered by NATS subjects, and `throttled` conflates
high-frequency streams via NATS KV / ring buffers capped at `maxHz`.

A Go accelerator is a function bound into Sobek with `vm.Set()` by a
`Register(vm, host)` function in `pkg/accel`. The manifest declares
the binding with `goAccel`; `sheidan build` generates registry code
that calls each plugin's `pkg/accel.Register`. Reserve accelerators
for computations that must run server-side, identically on every
host — the notes example uses `NoteSlug` to derive the EntityID
segment from a title. See
[`examples/notes/plugin/pkg/accel`](../examples/notes/plugin/pkg/accel/accel.go).

## Building

```bash
pnpm install --dir internal/build   # once, from the repository root
sheidan build                       # registry + client/server bundles
```

`sheidan build [dir]` scans `<dir>/plugins`, writes
`internal/plugins/registry_gen.go` first (so a bundle failure still
leaves a current registry), then writes each system's `client.js`,
`server.js`, and `descriptor.json` under
`<dir>/dist/<plugin-id>/<system>`. Flags: `-plugins`, `-out`,
`-dist`, `-node`. The Node dependencies (esbuild, TypeScript, Vue,
Pinia) must be installed in `internal/build` first; the CLI reports
that before attempting a build. The CLI locates `internal/build`
from the source path embedded when it was built, so build the CLI
from a source checkout.

Vue views are built separately from TS system entries: use
`internal/build.BuildVueSSR` or `node internal/build/vue-ssr.mjs`
(the notes host does this at startup, building into
`examples/notes/dist/`). `sheidan build` bundles manifest systems
only.

## Host contract

Server bundles run in the Sobek pool and may reference host-provided
globals the host binds before execution (e.g. the `noteHost`
persistence bridge and accelerator functions). Declare them with
`declare` statements in the plugin — they are erased by esbuild and
bundle no host implementation. The client bundle never sees them,
because the transform replaces `server:` blocks with RPC stubs.
