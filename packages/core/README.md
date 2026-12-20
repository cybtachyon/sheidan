# @sheidan/core

The TypeScript surface Sheidan plugin authors write against. The
TASK-007 transform strips the decorators from built client/server
bundles and records their metadata in `descriptor.json`; this
package is the runtime half of that contract plus the Pinia sync
store.

## Setup

```sh
pnpm install            # from the repo root (workspace: packages/*)
pnpm --filter @sheidan/core build
pnpm --filter @sheidan/core typecheck
pnpm --filter @sheidan/core test
```

Pinned: Vue 3.5.48, Pinia 4.1.1, TypeScript 5.9.3 (the same
TypeScript pin as `internal/build`). Tests run with the built-in
`node:test` runner against the TypeScript-compiled output — no
network access is needed after `pnpm install`. The package is
consumed from other workspace packages with `"@sheidan/core":
"workspace:*"`; nothing needs to be published.

## Components

```ts
import { Component, sync, server, client, SheidanComponent } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class Note extends SheidanComponent {
  @sync({ persist: true }) title: string = '';
  @sync({ persist: true }) body: string = '';
  @server rawInternalMemo: string = '';
  @client isEditing: boolean = false;
}
```

- `@sync` — SSR-hydrated and delta-synced via the Pinia store.
- `@server` — stripped from the client bundle.
- `@client` — kept on the client; replaced by a bare declaration on
  the server. `persist: true` on `@client` is rejected.
- `Component` also works bare (`@Component`); `sync`/`server`/
  `client` work bare or called. Metadata is readable with
  `getSheidanMetadata(cls)` (legacy and standard decorator
  signatures are both supported).
- `SheidanComponent` is the optional base class providing a
  validated `entityId` via `setEntityId()`.

## Pinia sync store

State is keyed by canonical `EntityID` (`urn:dc:<region>:...`):

```ts
import { createPinia } from 'pinia';
import { useSheidanStore } from '@sheidan/core';

const store = useSheidanStore(); // after createPinia()/setActivePinia()
store.hydrate({ 'urn:dc:iad1:notes:note-1': { title: 'Hello' } }); // SSR payload
store.applyDelta({ entityId: 'urn:dc:iad1:notes:note-1', fields: { title: 'Hi' } });
store.getEntity('urn:dc:iad1:notes:note-1');
```

`hydrate()` also accepts `{ entities: ... }` and array forms, and
replaces state atomically. Optimistic mutations snapshot the
current record: `beginOptimistic` returns a mutation ID that
`applyOptimistic` / `commitOptimistic` / `rollbackOptimistic`
require — a rollback with a stale or wrong ID is a no-op, so it
cannot clobber a newer optimistic state.

## Hydration (TASK-010)

The Go host embeds the SSR payload as

```html
<script id="__sheidan-state" type="application/json">{...}</script>
```

The client adopts it with `hydrateView` instead of refetching,
then registers interest for deltas:

```ts
import { hydrateView } from '@sheidan/core';
import FixtureView from './fixture.vue';

const view = hydrateView({
  component: FixtureView,
  plugin: 'notes',
  scope: 'main',
  transport: natsTransport, // { subscribe(subject, handler) }
  // document / selector default to the browser globals and '#app'
});
view.adopted; // true when an SSR payload was present
view.unsubscribe();
```

`readInitialState()` / `hydrateFromDocument(store, document)`
read the payload (or `window.__sheidanInitialState`) without
mounting. There is no fetch path: without a payload the store
starts empty and only subscriptions are registered.

## Interest subscriptions

```ts
import { InterestManager, sheidanDeltaHandler } from '@sheidan/core';

const manager = new InterestManager(natsTransport, sheidanDeltaHandler(store));
const deactivate = manager.activateView('notes', 'main');
// ... view active: pinia.sync.notes.main.> is subscribed once,
// however many views share it ...
deactivate(); // last view tears the transport subscription down
```

`syncSubject(plugin, scope)` builds `pinia.sync.<plugin>.<scope>.>`;
`parseSyncSubject` and `concreteSyncSubject` mirror the Go
`interest` package. A transport is any object with
`subscribe(subject, handler)` returning `{ unsubscribe() }`.

## Transform-generated helpers

Client bundles use these directly (do not call them by hand unless
you know the shape):

- `__sheidanTrackMutation(label, target?)` / `__sheidanRollbackMutation(mutation)`
  / `__sheidanCommitMutation(mutation)` — optimistic mutation
  journal with snapshot rollback and undo callbacks
  (`__sheidanOnRollback`). Rollback of an unknown, committed, or
  already-rolled-back mutation returns `false`.
- `__sheidanRpc(subject, args)` — invokes a `server:` method.
  Install the transport with `setSheidanRpcTransport(fn)` (the
  TASK-011 host does this); without one, calls reject.
- `onClientInit(fn)` / `runClientInit()` — run client-only
  initialization once on mount; `@client` fields are stubbed
  during SSR, so initialize client state here.
