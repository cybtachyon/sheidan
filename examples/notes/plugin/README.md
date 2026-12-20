# Notes plugin

The sample plugin from TASK-013: a unified `Note` component, three
onDemand CRUD systems, Vue list/detail views, and one Go accelerator
for slug derivation. It uses only `@sheidan/core` and the TASK-007
split semantics; the Go host that serves it is TASK-014.

## Layout decision

This directory is the plugin itself:

```
examples/notes/plugin/
├── sheidan.plugin.yaml      # manifest (id: notes)
├── src/components/Note.ts   # unified @Component
├── src/systems/             # create.ts, update.ts, delete.ts
├── src/ui/                  # NoteList.vue, NoteDetail.vue
└── pkg/accel/               # NoteSlug accelerator (Go)
```

`plugin.Scan` accepts a directory containing `sheidan.plugin.yaml`
or a parent whose immediate subdirectories contain one, so both
`plugin.Scan("examples/notes")` and
`plugin.Scan("examples/notes/plugin")` load this plugin, and the
TASK-014 host can scan `examples/notes`. This is *not* the layout
`sheidan new` scaffolds (`plugins/<id>/` under a new project root);
that per-project layout is distinct, and TASK-014 is expected to
keep the example in this `examples/notes/plugin/` position.

## The Note component

| Field | Visibility | Meaning |
| --- | --- | --- |
| `title`, `body`, `updatedAt` | `@sync({ persist: true })` | SSR-hydrated, delta-synced, persisted |
| `storageKey` | `@server` | Server-side storage location (`notes/<slug>`); stripped from client bundles and hydrated state |
| `isEditing` | `@client` | Ephemeral UI flag; stubbed during SSR |

Methods use labeled blocks: `synced:` applies the optimistic edit
(client, wrapped in mutation tracking) and the authoritative edit
(server); `server:` derives/persists (on the client it becomes an
`__sheidanRpc("notes.Note.<method>")` stub); `client:` resets
editing state (stripped from the server bundle). Entity IDs are
canonical URNs via `makeEntityIdForPlugin('notes', 'local', slug)`
→ `urn:dc:local:notes:<slug>`.

## Systems and the accelerator

All three systems are `onDemand` and thin delegations to `Note`
methods. There is no `onStream` system: notes CRUD is
request-driven, and no producer publishes note events yet —
adding a stream system would be decoration.

The one Go accelerator, `NoteSlug` (`pkg/accel`), earns its place:
deriving the slug from a free-form title fixes the EntityID and
storage key, so it must run server-side, identically on every
host, and never be recomputed client-side. `CreateNote` declares
it as its `goAccel`; `UpdateNote` reuses the `storageKey` derived
at creation. The manifest's `goModule` is the real in-module
import path `github.com/cybtachyon/sheidan/examples/notes/plugin`,
so the generated registry imports
`…/examples/notes/plugin/pkg/accel` directly (URLs are rejected
by manifest validation).

## Host contract

The server bundle expects two host-provided globals, bound before
it runs (the client bundle never references them):

- `NoteSlug(title)` — bound by `accel.Register` via `vm.Set`.
- `noteHost.persist(entityId, storageKey, fields)` and
  `noteHost.remove(entityId, storageKey)` — the host's
  persistence bridge (TASK-014). The plugin declares both with
  `declare` statements; it bundles no host implementation.

The Vue views are read-only projections of `@sync` state from the
Pinia store; they read no `@server`/`@client` state and link by
EntityID, not by the server-only `storageKey`. `NoteDetail`
takes an optional `entityId` prop; when rendered without one,
the host should hydrate it with a single-entity payload (the
most recently updated note in the payload is shown).

## Building and verifying

```sh
pnpm install --dir internal/build   # once, if not installed
go test ./examples/notes/...        # manifest + descriptor + split + Vue SSR
```

`examples/notes/plugin_test.go` loads the manifest via
`plugin.LoadDir`/`plugin.Scan`, builds every system through
`internal/build.Build`, asserts the descriptor (fields, block
kinds, `notes.Note.*` subjects), and asserts `@server` markers
(`storageKey`, `noteHost`, `NoteSlug`) are absent from the
client bundle and present in the server bundle. The views build
through `internal/build.BuildVueSSR`. Direct Node equivalents:

```sh
node internal/build/build.mjs --entry examples/notes/plugin/src/systems/create.ts --plugin notes --out dist/notes/CreateNote
node internal/build/vue-ssr.mjs --entry examples/notes/plugin/src/ui/NoteList.vue --plugin notes --view NoteList --out dist/notes/NoteList
```

Note: `sheidan build` bundles manifest systems only (the TS
entries); Vue views are built with `BuildVueSSR` / `vue-ssr.mjs`,
as in TASK-010 — a `.vue` entry through `build.mjs` would keep
only its `<script>` block.
