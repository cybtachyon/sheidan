import { describe, it, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  __sheidanCommitMutation,
  __sheidanOnRollback,
  __sheidanRollbackMutation,
  __sheidanRpc,
  __sheidanTrackMutation,
  getSheidanRpcTransport,
  onClientInit,
  resetClientInit,
  resetSheidanMutations,
  resetSheidanRpcTransport,
  runClientInit,
  setSheidanRpcTransport,
} from '../src/runtime.js';

describe('mutation journal', () => {
  beforeEach(() => resetSheidanMutations());

  it('issues unique handles and rolls back only pending mutations', () => {
    const a = __sheidanTrackMutation('Note.rename');
    const b = __sheidanTrackMutation('Note.rename');
    assert.notEqual(a.id, b.id);
    assert.equal(a.label, 'Note.rename');
    assert.equal(__sheidanRollbackMutation(a), true);
    assert.equal(__sheidanRollbackMutation(a), false, 'second rollback is a no-op');
    assert.equal(__sheidanRollbackMutation('m-999'), false, 'unknown id is a no-op');
    assert.equal(__sheidanRollbackMutation(b), true);
  });

  it('commit settles a mutation so rollback becomes a no-op', () => {
    const m = __sheidanTrackMutation('Note.touch');
    assert.equal(__sheidanCommitMutation(m), true);
    assert.equal(__sheidanCommitMutation(m), false);
    assert.equal(__sheidanRollbackMutation(m), false);
  });

  it('restores a tracked target snapshot, removing keys added in the block', () => {
    const target: Record<string, unknown> = { title: 'old', viewCount: 1 };
    const m = __sheidanTrackMutation('Note.rename', target);
    target.title = 'new';
    target.viewCount = 2;
    target.extra = 'added';
    assert.equal(__sheidanRollbackMutation(m), true);
    assert.deepEqual(target, { title: 'old', viewCount: 1 });
  });

  it('commit keeps target changes', () => {
    const target: Record<string, unknown> = { title: 'old' };
    const m = __sheidanTrackMutation('Note.rename', target);
    target.title = 'new';
    assert.equal(__sheidanCommitMutation(m), true);
    assert.deepEqual(target, { title: 'new' });
  });

  it('runs undo callbacks LIFO and only once', () => {
    const order: string[] = [];
    const m = __sheidanTrackMutation('Note.rename');
    __sheidanOnRollback(m, () => order.push('first'));
    __sheidanOnRollback(m, () => order.push('second'));
    assert.equal(__sheidanRollbackMutation(m), true);
    assert.deepEqual(order, ['second', 'first']);
    assert.throws(() => __sheidanOnRollback(m, () => undefined), /rolled-back/);
    assert.throws(() => __sheidanOnRollback('m-999', () => undefined), /unknown mutation/);
  });

  it('rejects an empty label', () => {
    assert.throws(() => __sheidanTrackMutation(''), /non-empty label/);
  });
});

describe('__sheidanRpc', () => {
  beforeEach(() => resetSheidanRpcTransport());

  it('rejects when no transport is configured', async () => {
    await assert.rejects(() => __sheidanRpc('notes.Note.rename', ['x']), /no RPC transport configured/);
  });

  it('dispatches subject and args through the installed transport', async () => {
    const calls: Array<{ subject: string; args: readonly unknown[] }> = [];
    setSheidanRpcTransport(async (subject, args) => {
      calls.push({ subject, args });
      return { ok: true };
    });
    assert.equal(typeof getSheidanRpcTransport(), 'function');
    const result = await __sheidanRpc<{ ok: boolean }>('notes.Note.rename', ['Hello']);
    assert.deepEqual(result, { ok: true });
    assert.deepEqual(calls, [{ subject: 'notes.Note.rename', args: ['Hello'] }]);
  });

  it('defaults args to an empty array', async () => {
    let seen: readonly unknown[] | undefined;
    setSheidanRpcTransport(async (_subject, args) => {
      seen = args;
      return undefined;
    });
    await __sheidanRpc('notes.Note.touch');
    assert.equal(seen?.length, 0);
  });
});

describe('client init', () => {
  beforeEach(() => resetClientInit());

  it('runs pending callbacks once, in order, on runClientInit', () => {
    const order: string[] = [];
    onClientInit(() => order.push('first'));
    onClientInit(() => order.push('second'));
    assert.deepEqual(order, [], 'callbacks must not run before mount');
    assert.equal(runClientInit(), true);
    assert.deepEqual(order, ['first', 'second']);
    assert.equal(runClientInit(), false, 'second flush is a no-op');
  });

  it('runs callbacks registered after mount immediately and honors deregistration', () => {
    const order: string[] = [];
    const off = onClientInit(() => order.push('removed'));
    off();
    runClientInit();
    // Explicit generic: assert.deepEqual asserts the actual is T,
    // so an untyped [] would narrow order to never[].
    assert.deepEqual<string[]>(order, []);
    onClientInit(() => {
      order.push('late');
    });
    assert.deepEqual(order, ['late']);
  });

  it('runs remaining callbacks even when one throws, then rethrows the first error', () => {
    const order: string[] = [];
    onClientInit(() => {
      order.push('boom');
      throw new Error('init failed');
    });
    onClientInit(() => order.push('after'));
    assert.throws(() => runClientInit(), /init failed/);
    assert.deepEqual(order, ['boom', 'after']);
  });
});
