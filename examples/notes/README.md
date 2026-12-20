# Notes example

A runnable Sheidan app: the notes plugin from
[`plugin/`](plugin/) (a `Note` component, `CreateNote` /
`UpdateNote` / `DeleteNote` systems, `NoteList` / `NoteDetail` Vue
views, and the `NoteSlug` Go accelerator) hosted by a Go main that
boots in monolith mode with no external services.

## Prerequisites

- Go 1.27.5 and Node 26 (see the repo root `go.mod` / toolchain).
- A C compiler for CGO (SQLite): e.g. CLion's MinGW `gcc` on PATH.
- `pnpm` 12, for the one-time frontend dependency install.

## First-time setup

```sh
pnpm install --dir internal/build   # once, from the repository root
```

The host builds the plugin's TypeScript systems and Vue views at
startup with `internal/build`, so `go run` needs those Node
dependencies present. `go run` itself needs no prior `sheidan build`:
bundles land in `examples/notes/dist/` (gitignored).

## Run

```sh
cd examples/notes
go run .
# or, from the repository root:
go run ./examples/notes
```

The server listens on `127.0.0.1:8080` from `sheidan.yaml` (a
relative `file:` DSN resolves against the config file, so both
invocations open the same `examples/notes/data/sheidan.db`).
Environment overrides follow the framework pattern:

- `SHEIDAN_DB` — override the database DSN.
- `SHEIDAN_PORT` / `SHEIDAN_ADDRESS` — override the listen address.
- `SHEIDAN_DEBUG=1` — enable `/debug/pprof/*` and `/debug/sobek`.

## Endpoints

| Route | Behaviour |
| --- | --- |
| `GET /`, `GET /notes` | Content-negotiated: `Accept: text/html` renders the SSR `NoteList` view; anything else returns the notes as JSON. |
| `POST /notes` | Create from `{"title", "body"}`. The slug (and EntityID `urn:dc:local:notes:<slug>`) is derived server-side by the `NoteSlug` accelerator. `201` with the created note; `400` malformed body or empty title; `409` a note with that slug already exists. |
| `GET /note/:id` | One note: SSR `NoteDetail` for `Accept: text/html`, JSON otherwise. `:id` is a slug or a full EntityID. |
| `PATCH /note/:id` | Update `title` and/or `body` (absent fields keep their values). `200` with the updated note. |
| `DELETE /note/:id` | Delete. `204` with no body. |
| `GET /dist/notes/...` | The built client bundles the SSR pages hydrate from. |

Across the note routes: malformed `:id` answers `400`, a missing
note `404`, and unexpected host errors `500` (the draft's status
mapping).

```sh
curl -X POST localhost:8080/notes -H 'Content-Type: application/json' \
  -d '{"title":"First Note","body":"hello"}'
curl localhost:8080/notes                      # JSON
curl -H 'Accept: text/html' localhost:8080/notes   # SSR list
curl localhost:8080/note/first-note            # JSON
curl -X PATCH localhost:8080/note/first-note -H 'Content-Type: application/json' \
  -d '{"body":"edited"}'
curl -X DELETE localhost:8080/note/first-note
```

## How the write path works

1. A handler runs the system's server bundle in a Sobek pool
   (`app.callSystem`). Every fresh runtime binds `NoteSlug` via
   `plugin/pkg/accel.Register`, the `noteHost` bridge, and the
   adapted bundle. Server bundles are ESM; the host adapts them for
   Sobek (no module loader) by defining the two `@sheidan/core`
   symbols they import (`SheidanComponent`,
   `makeEntityIdForPlugin`) as host globals and exposing the
   bundle's exports as globals.
2. The bundle's `server:` block calls `noteHost.persist` /
   `noteHost.remove`, which write the ECS store (`app` registers the
   `Note` descriptor from the build descriptor) and drain its dirty
   records onto the JetStream DirtyStream.
3. The host's flush consumer (started by `Host.Start`) applies those
   records to the GORM repository in one transaction per batch.
   Reads project from the ECS store, so a created note appears
   immediately; the database row follows within about a second.

On boot, `Serve` rehydrates the ECS store from the repository, so
notes survive a restart. The plugin's own README documents the
component, systems, and host contract in detail.

## Tests

```sh
go test ./examples/notes/...   # plugin build/split + host integration
```

`app/host_test.go` boots the real host on an ephemeral port with a
temp DB and exercises create → list (JSON and HTML) → patch → get →
delete → 404, waits for the JetStream flush to land, restarts on
the same DB, and proves the note persisted.
