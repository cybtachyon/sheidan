import { describe, it, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { createPinia, setActivePinia } from 'pinia';
import { __sheidanRollbackMutation, resetSheidanMutations } from '../src/runtime.js';
import { useSheidanStore } from '../src/store.js';

const NOTE_1 = 'urn:dc:iad1:notes:note-1';
const NOTE_2 = 'urn:dc:iad1:notes:note-2';

function freshStore() {
  setActivePinia(createPinia());
  return useSheidanStore();
}

describe('sheidan store', () => {
  beforeEach(() => resetSheidanMutations());

  it('keys state by canonical EntityID', () => {
    const store = freshStore();
    store.setEntity(NOTE_1, { title: 'One', body: 'first' });
    store.setEntity(NOTE_2, { title: 'Two', body: 'second' });
    assert.deepEqual(store.getEntity(NOTE_1), { title: 'One', body: 'first' });
    assert.deepEqual(store.getEntity(NOTE_2), { title: 'Two', body: 'second' });
    assert.equal(store.entityCount, 2);
    assert.equal(store.hasEntity(NOTE_1), true);
    assert.equal(store.hasEntity('urn:dc:iad1:notes:note-3'), false);
    assert.throws(() => store.setEntity('note-1', { title: 'x' }), /entity:/);
    assert.throws(() => store.getEntity('urn:dc:iad1'), /entity:/);
  });

  it('hydrates from an SSR payload, replacing stale state with a deep copy', () => {
    const store = freshStore();
    store.setEntity(NOTE_2, { title: 'stale' });
    const payload = { [NOTE_1]: { title: 'Hello', tags: ['a'] } };
    store.hydrate(payload);
    assert.deepEqual(store.getEntity(NOTE_1), { title: 'Hello', tags: ['a'] });
    assert.equal(store.hasEntity(NOTE_2), false, 'hydration replaces, not merges');
    (payload[NOTE_1]!.tags as string[]).push('mutated');
    assert.deepEqual(store.getEntity(NOTE_1), { title: 'Hello', tags: ['a'] }, 'store must not alias the payload');
  });

  it('hydrates from { entities } and array payload forms', () => {
    const store = freshStore();
    store.hydrate({ entities: { [NOTE_1]: { title: 'Wrapped' } } });
    assert.equal(store.getEntity(NOTE_1)?.title, 'Wrapped');
    store.hydrate([
      { entityId: NOTE_1, fields: { title: 'Array' } },
      { entityId: NOTE_2, data: { title: 'Second' } },
    ]);
    assert.equal(store.getEntity(NOTE_1)?.title, 'Array');
    assert.equal(store.getEntity(NOTE_2)?.title, 'Second');
    assert.throws(() => store.hydrate({ 'not-an-id': { title: 'x' } }), /entity:/);
  });

  it('applies deltas, creating entities and preserving untouched fields', () => {
    const store = freshStore();
    assert.equal(store.applyDelta({ entityId: NOTE_1, fields: { title: 'Draft', viewCount: 1 } }), true);
    assert.deepEqual(store.getEntity(NOTE_1), { title: 'Draft', viewCount: 1 });
    store.applyDelta({ entityId: NOTE_1, fields: { title: 'Final' } });
    assert.deepEqual(store.getEntity(NOTE_1), { title: 'Final', viewCount: 1 });
    assert.throws(() => store.applyDelta({ entityId: NOTE_1 }), /fields object/);
  });

  it('supports the transform-generated synced pattern with rollback on throw', () => {
    const store = freshStore();
    store.setEntity(NOTE_1, { title: 'old' });
    // Mirrors the client code the transform emits for a synced: block
    // that goes through the store: track, apply optimistically, and
    // roll back via __sheidanRollbackMutation when the body throws.
    const mutationId = store.beginOptimistic(NOTE_1, 'Note.rename');
    assert.throws(() => {
      try {
        assert.equal(store.applyOptimistic(NOTE_1, mutationId, { title: 'new' }), true);
        throw new Error('rpc failed');
      } catch (err) {
        __sheidanRollbackMutation(mutationId);
        throw err;
      }
    }, /rpc failed/);
    assert.equal(store.getEntity(NOTE_1)?.title, 'old');
    assert.equal(store.isPending(NOTE_1), false);
  });

  it('commits matching optimistic mutations and rolls back matching ones', () => {
    const store = freshStore();
    store.setEntity(NOTE_1, { title: 'old' });
    const commitId = store.beginOptimistic(NOTE_1, 'Note.rename');
    store.applyOptimistic(NOTE_1, commitId, { title: 'committed' });
    assert.equal(store.commitOptimistic(NOTE_1, commitId), true);
    assert.equal(store.getEntity(NOTE_1)?.title, 'committed');
    assert.equal(store.isPending(NOTE_1), false);

    const rollbackId = store.beginOptimistic(NOTE_1, 'Note.rename');
    store.applyOptimistic(NOTE_1, rollbackId, { title: 'optimistic' });
    assert.equal(store.rollbackOptimistic(NOTE_1, rollbackId), true);
    assert.equal(store.getEntity(NOTE_1)?.title, 'committed', 'rollback restores the pre-mutation snapshot');
  });

  it('rollback on a mutation-ID mismatch is a no-op and does not clobber newer state', () => {
    const store = freshStore();
    store.setEntity(NOTE_1, { title: 'original' });
    const first = store.beginOptimistic(NOTE_1, 'Note.rename');
    store.applyOptimistic(NOTE_1, first, { title: 'first' });
    // A second optimistic mutation supersedes the first.
    const second = store.beginOptimistic(NOTE_1, 'Note.rename');
    store.applyOptimistic(NOTE_1, second, { title: 'second' });

    assert.equal(store.rollbackOptimistic(NOTE_1, first), false, 'stale rollback must not restore');
    assert.equal(store.getEntity(NOTE_1)?.title, 'second');
    assert.equal(store.applyOptimistic(NOTE_1, first, { title: 'stale' }), false);
    assert.equal(store.commitOptimistic(NOTE_1, 'm-999'), false);

    assert.equal(store.rollbackOptimistic(NOTE_1, second), true);
    assert.equal(store.getEntity(NOTE_1)?.title, 'original', 'rollback restores the pre-first-mutation snapshot');
  });

  it('rollback of a mutation for a previously absent entity removes the entity', () => {
    const store = freshStore();
    const id = store.beginOptimistic(NOTE_1, 'Note.create');
    store.applyOptimistic(NOTE_1, id, { title: 'unsaved' });
    assert.equal(store.hasEntity(NOTE_1), true);
    assert.equal(store.rollbackOptimistic(NOTE_1, id), true);
    assert.equal(store.hasEntity(NOTE_1), false);
  });

  it('removeEntity and clear drop state', () => {
    const store = freshStore();
    store.setEntity(NOTE_1, { title: 'One' });
    store.setEntity(NOTE_2, { title: 'Two' });
    assert.equal(store.removeEntity(NOTE_1), true);
    assert.equal(store.removeEntity(NOTE_1), false);
    store.clear();
    assert.equal(store.entityCount, 0);
  });
});
