# TASK-013 — Notes plugin (manifest, Note component, systems, Vue UI)

**Dependencies:** TASK-007, TASK-008. **Phase:** 4 — Notes example and docs.

## Objective

Write the sample plugin the way a real author would: manifest,
unified `Note` component, systems for CRUD, and Vue list/detail UI —
using only `@sheidan/core` and the split semantics of TASK-007.

## Scope

- `examples/notes/plugin/` (or the layout TASK-012's `new` template
  expects — agree on one and record it): `sheidan.plugin.yaml`
  (`id: notes`, onDemand create/update/delete systems, an onStream
  system only if it adds real value), `src/components/Note.ts`,
  `src/systems/*`, `src/ui/NoteList.vue` + `NoteDetail.vue`.
- `Note` component: `@sync({ persist: true })` title/body/updatedAt,
  `@server` internal field(s) (e.g. storage key), `@client`
  ephemeral UI state (editing flag). Methods use labeled blocks:
  `synced:` optimistic edit, `server:` persist + RPC, `client:`
  local UI reset. Entity IDs follow the canonical URN form.
- A Go accelerator only if it earns its place (e.g. title slug/ID
  derivation bound via `vm.Set`); otherwise no `pkg/accel` and the
  manifest says so. Do not add an accelerator for show.
- Plugin builds through TASK-007 and its descriptor is asserted by a
  test (server fields absent from the client bundle).

## Definition of Done

- Plugin builds via the TASK-007 pipeline; Go and JS tests pass.
- Manifest validates under TASK-006 rules.

## Verification

Run the plugin build + tests; show the descriptor and confirm
`@server` fields are absent from client output.
