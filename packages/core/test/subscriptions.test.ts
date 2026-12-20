import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { createPinia, setActivePinia } from 'pinia';
import {
  InterestManager,
  concreteSyncSubject,
  parseSyncSubject,
  syncSubject,
  type SheidanSubscriptionTransport,
  type SubscriptionHandle,
} from '../src/subscriptions.js';
import { sheidanDeltaHandler, useSheidanStore } from '../src/store.js';

const NOTE_1 = 'urn:dc:iad1:notes:note-1';

class FakeTransport implements SheidanSubscriptionTransport {
  subscribeCalls: string[] = [];
  unsubscribeCalls: string[] = [];
  private handlers = new Map<string, (subject: string, payload: unknown) => void>();

  subscribe(subject: string, handler: (subject: string, payload: unknown) => void): SubscriptionHandle {
    this.subscribeCalls.push(subject);
    this.handlers.set(subject, handler);
    return {
      unsubscribe: () => {
        this.unsubscribeCalls.push(subject);
        this.handlers.delete(subject);
      },
    };
  }

  // Like NATS, a `... .>` pattern receives every subject under its
  // prefix, so emitting a concrete subject reaches wildcard subs.
  emit(subject: string, payload: unknown): void {
    for (const [pattern, handler] of this.handlers) {
      if (pattern === subject || (pattern.endsWith('.>') && subject.startsWith(pattern.slice(0, -2) + '.'))) {
        handler(subject, payload);
      }
    }
  }
}

describe('sync subjects', () => {
  it('builds and parses interest and concrete subjects', () => {
    assert.equal(syncSubject('notes', 'main'), 'pinia.sync.notes.main.>');
    assert.deepEqual(parseSyncSubject('pinia.sync.notes.main.>'), { plugin: 'notes', scope: 'main' });
    assert.equal(concreteSyncSubject('notes', 'main', NOTE_1), `pinia.sync.notes.main.${NOTE_1}`);
    assert.equal(parseSyncSubject('pinia.sync.notes.main'), null);
    assert.equal(parseSyncSubject('pinia.sync.notes.main.extra.>'), null);
    assert.equal(parseSyncSubject('other.sync.notes.main.>'), null);
  });

  it('rejects tokens with dots, wildcards, or whitespace', () => {
    assert.throws(() => syncSubject('no.tes', 'main'), /single subject token/);
    assert.throws(() => syncSubject('notes', '*'), /single subject token/);
    assert.throws(() => syncSubject('', 'main'), /must not be empty/);
    assert.throws(() => concreteSyncSubject('notes', 'main', 'a.b'), /single subject token/);
  });
});

describe('InterestManager', () => {
  it('shares one transport subscription per (plugin, scope) and tears it down on the last unsubscribe', () => {
    const transport = new FakeTransport();
    const manager = new InterestManager(transport);

    const off1 = manager.subscribe('notes', 'main');
    const off2 = manager.subscribe('notes', 'main');
    const offOther = manager.subscribe('notes', 'detail');
    assert.deepEqual(transport.subscribeCalls, ['pinia.sync.notes.main.>', 'pinia.sync.notes.detail.>']);
    assert.equal(manager.count('notes', 'main'), 2);
    assert.equal(manager.count('notes', 'detail'), 1);
    assert.equal(manager.isActive('notes', 'main'), true);
    assert.deepEqual(manager.subjects(), ['pinia.sync.notes.detail.>', 'pinia.sync.notes.main.>']);

    off1();
    assert.equal(manager.count('notes', 'main'), 1);
    assert.deepEqual(transport.unsubscribeCalls, [], 'shared subscription survives while a view remains');

    off1();
    assert.equal(manager.count('notes', 'main'), 1, 'unsubscribe is idempotent');

    off2();
    assert.equal(manager.count('notes', 'main'), 0);
    assert.deepEqual(transport.unsubscribeCalls, ['pinia.sync.notes.main.>']);

    // Re-subscribing after teardown creates a fresh transport subscription.
    const off3 = manager.activateView('notes', 'main');
    assert.deepEqual(transport.subscribeCalls, [
      'pinia.sync.notes.main.>',
      'pinia.sync.notes.detail.>',
      'pinia.sync.notes.main.>',
    ]);
    off3();
    offOther();
    assert.equal(manager.subjects().length, 0);
  });

  it('fans messages out to every handler and keeps going when one throws', () => {
    const transport = new FakeTransport();
    const manager = new InterestManager(transport);
    const received: string[] = [];
    manager.subscribe('notes', 'main', (_subject, payload) => {
      received.push(`first:${String(payload)}`);
      throw new Error('handler failed');
    });
    manager.subscribe('notes', 'main', (_subject, payload) => {
      received.push(`second:${String(payload)}`);
    });
    assert.throws(() => transport.emit('pinia.sync.notes.main.>', 'hello'), /handler failed/);
    assert.deepEqual(received, ['first:hello', 'second:hello']);
  });

  it('uses the default handler when none is supplied and close() tears down all groups', () => {
    const transport = new FakeTransport();
    const seen: unknown[] = [];
    const manager = new InterestManager(transport, (_subject, payload) => seen.push(payload));
    manager.subscribe('notes', 'main');
    transport.emit('pinia.sync.notes.main.>', { title: 'hi' });
    assert.deepEqual(seen, [{ title: 'hi' }]);
    manager.subscribe('notes', 'detail');
    manager.close();
    assert.equal(manager.subjects().length, 0);
    assert.deepEqual(transport.unsubscribeCalls, ['pinia.sync.notes.main.>', 'pinia.sync.notes.detail.>']);
    manager.close();
    assert.equal(transport.unsubscribeCalls.length, 2, 'close is idempotent');
  });

  it('routes sync messages into the Pinia store via sheidanDeltaHandler', () => {
    setActivePinia(createPinia());
    const store = useSheidanStore();
    const transport = new FakeTransport();
    const manager = new InterestManager(transport, sheidanDeltaHandler(store));
    const off = manager.activateView('notes', 'main');
    transport.emit(`pinia.sync.notes.main.${NOTE_1}`, {
      entityId: NOTE_1,
      fields: { title: 'From bus' },
    });
    assert.equal(store.getEntity(NOTE_1)?.title, 'From bus');
    off();
    assert.equal(manager.count('notes', 'main'), 0);
  });
});
