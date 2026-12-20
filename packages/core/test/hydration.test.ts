import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createPinia, setActivePinia } from 'pinia';
import { useSheidanStore } from '../src/store.js';
import {
  readInitialState,
  hydrateFromDocument,
  hydrateView,
  STATE_SCRIPT_ID,
  type HydrationDocument,
  type HydrationWindow,
} from '../src/hydration.js';
import type { SheidanSubscriptionTransport, SubscriptionHandle } from '../src/subscriptions.js';

const NOTE_1 = 'urn:dc:iad1:notes:note-1';
const NOTE_2 = 'urn:dc:iad1:notes:note-2';

function freshStore() {
  setActivePinia(createPinia());
  return useSheidanStore();
}

function fakeDocument(payload: string | null): HydrationDocument {
  return {
    getElementById(id: string) {
      if (id !== STATE_SCRIPT_ID || payload === null) return null;
      return { textContent: payload };
    },
  };
}

class FakeTransport implements SheidanSubscriptionTransport {
  readonly subjects: string[] = [];
  handlers = new Map<string, (subject: string, payload: unknown) => void>();
  unsubscribeCalls = 0;

  subscribe(subject: string, handler: (subject: string, payload: unknown) => void): SubscriptionHandle {
    this.subjects.push(subject);
    this.handlers.set(subject, handler);
    return {
      unsubscribe: () => {
        this.unsubscribeCalls++;
        this.handlers.delete(subject);
      },
    };
  }

  deliver(subject: string, payload: unknown): void {
    this.handlers.get(subject)?.(subject, payload);
  }
}

describe('hydration', () => {
  it('reads the embedded JSON state payload from the document', () => {
    const payload = JSON.stringify({ [NOTE_1]: { title: 'Hello' } });
    assert.deepEqual(readInitialState(fakeDocument(payload)), { [NOTE_1]: { title: 'Hello' } });
    assert.equal(readInitialState(fakeDocument(null)), undefined);
    assert.equal(readInitialState(fakeDocument('  ')), undefined);
  });

  it('reads window.__sheidanInitialState when no document payload exists', () => {
    const win: HydrationWindow = {
      __sheidanInitialState: { [NOTE_1]: { title: 'From window' } },
      document: fakeDocument(null),
    };
    assert.deepEqual(readInitialState(null, win), { [NOTE_1]: { title: 'From window' } });
  });

  it('throws on a malformed state payload instead of ignoring it', () => {
    assert.throws(() => readInitialState(fakeDocument('{not json')), /cannot parse/);
  });

  it('hydrateFromDocument adopts the payload and reports false without one', () => {
    const store = freshStore();
    assert.equal(hydrateFromDocument(store, fakeDocument(JSON.stringify({ [NOTE_1]: { title: 'SSR' } }))), true);
    assert.equal(store.getEntity(NOTE_1)?.title, 'SSR');

    const empty = freshStore();
    assert.equal(hydrateFromDocument(empty, fakeDocument(null)), false);
    assert.equal(empty.entityCount, 0);
  });

  it('hydrateView adopts SSR state, subscribes for deltas, and never refetches', () => {
    const transport = new FakeTransport();
    // No fetch-like callback exists in the API: adoption comes solely
    // from the embedded payload, and a later delta merges over it.
    const view = hydrateView({
      component: { render: () => null },
      plugin: 'notes',
      scope: 'main',
      transport,
      document: fakeDocument(JSON.stringify({ [NOTE_1]: { title: 'SSR', body: 'first' } })),
      mount: false,
    });
    assert.equal(view.adopted, true);
    assert.equal(view.store.getEntity(NOTE_1)?.title, 'SSR');
    assert.deepEqual(transport.subjects, ['pinia.sync.notes.main.>']);

    transport.deliver('pinia.sync.notes.main.>', {
      entityId: NOTE_1,
      fields: { title: 'Delta' },
    });
    assert.equal(view.store.getEntity(NOTE_1)?.title, 'Delta');
    assert.equal(view.store.getEntity(NOTE_1)?.body, 'first', 'untouched fields survive the delta');

    view.unsubscribe();
    assert.equal(transport.unsubscribeCalls, 1);
    view.unsubscribe();
    assert.equal(transport.unsubscribeCalls, 1, 'unsubscribe is idempotent');
  });

  it('hydrateView without a payload starts empty and still subscribes', () => {
    const transport = new FakeTransport();
    const view = hydrateView({
      component: { render: () => null },
      plugin: 'notes',
      scope: 'main',
      transport,
      document: fakeDocument(null),
      mount: false,
    });
    assert.equal(view.adopted, false);
    assert.equal(view.store.entityCount, 0);
    assert.deepEqual(transport.subjects, ['pinia.sync.notes.main.>']);
  });

  it('hydrateView without a transport adopts state without subscribing', () => {
    const view = hydrateView({
      component: { render: () => null },
      plugin: 'notes',
      scope: 'main',
      document: fakeDocument(JSON.stringify({ [NOTE_1]: { title: 'Solo' } })),
      mount: false,
    });
    assert.equal(view.adopted, true);
    assert.equal(view.store.getEntity(NOTE_1)?.title, 'Solo');
    view.unsubscribe();
  });

  it('hydrateView validates its options', () => {
    assert.throws(
      () => hydrateView({ component: null as never, plugin: 'notes', scope: 'main', mount: false }),
      /requires a component/,
    );
  });
});
