# internal/build — AST splitting (TASK-007)

Splits unified TS/Vue component sources into `client` and `server`
esbuild bundles plus a machine-readable `descriptor.json`.

## Layout

| File | Role |
| --- | --- |
| `transform.mjs` | Pure transform over the TypeScript compiler API. No regex over TS constructs. Exports `transformSource(source, { target, fileName, pluginId })` → `{ code, descriptor }`. |
| `plugin.mjs` | `sheidanSplitPlugin({ target, pluginId })` — esbuild `onLoad` plugin; records descriptors via `getPluginDescriptors(plugin)`. |
| `build.mjs` | Node CLI driver: two esbuild passes (client/browser, server/node) writing `client.js`, `server.js`, `descriptor.json`. |
| `descriptor.go`, `build.go` | Go validation of `descriptor.json` and orchestration of `build.mjs` (Node, never the Go esbuild API). |
| `testdata/` | Fixture plugins: `note.ts`, `component.vue`, and `errors/` cases that must fail the build. |

## Setup and use

```sh
pnpm install --dir internal/build   # esbuild 0.25.12, typescript 5.9.3 (pinned)
node --test transform.test.mjs plugin.test.mjs   # JS tests
node build.mjs --entry testdata/note.ts --plugin notes --out dist
```

Go callers use `build.Build(ctx, build.Options{Entry, Plugin, Out})`,
which returns the validated `*build.Descriptor`.

## Semantics

- `@sync` — kept on both targets (SSR-hydrated, delta-synced).
- `@server` — removed from the client bundle; kept on the server.
- `@client` — kept on the client; replaced by a bare declaration
  (no initializer) on the server, i.e. stubbed for SSR.
- `synced:` — kept on both; on the client it is wrapped in
  `__sheidanTrackMutation` / `__sheidanRollbackMutation` from
  `@sheidan/core` so a failed optimistic update rolls back by
  mutation ID.
- `server:` — kept on the server (calls registered Go accelerators /
  host APIs); on the client it becomes
  `__sheidanRpc("<plugin>.<Class>.<method>", [...args])` (awaited
  when the method is `async`). Without a plugin id the subject is
  `<Class>.<method>`.
- `client:` — kept on the client; replaced by a comment on the
  server.

Decorators are stripped from kept declarations; their metadata is
carried by the descriptor. `descriptor.json` has
`{ version: 1, plugin?, components: [{ name, schemaVersion,
fields: [{ name, type, visibility, persist }],
methods: [{ name, async, blocks: [{ kind, line, subject? }] }] }] }`.

Unsupported constructs fail the build with a located error instead
of emitting wrong code: labeled blocks anywhere except directly
inside a `@Component` method body, labeled statements whose body is
not a block, visibility decorators on unexported fields, duplicate
visibility decorators, `@sync` without a type, decorated fields
without an initializer, `persist: true` on `@client`, and
`@Component` on a non-exported class.

## Handoff notes

- `@sheidan/core` (TASK-008) must export `__sheidanTrackMutation`,
  `__sheidanRollbackMutation`, and `__sheidanRpc`, plus the
  `Component`, `sync`, `server`, and `client` decorators. The
  bundles mark `@sheidan/core` external.
- For `.vue` entries the esbuild plugin returns only the
  transformed `<script>` block (loader `tsx`); template/style
  compilation is the Vue plugin's job in TASK-010.
  `transformSource` on a `.vue` file preserves the full SFC and is
  how Vue script splitting is tested here.
