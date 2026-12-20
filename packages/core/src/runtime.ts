// Runtime helpers emitted by the TASK-007 transform and used by
// plugin code directly.
//
// The transform rewrites a client `synced:` block to:
//
//   const __sheidanMutation = __sheidanTrackMutation("Note.rename");
//   try { ...synced body... }
//   catch (__sheidanErr) { __sheidanRollbackMutation(__sheidanMutation); throw __sheidanErr; }
//
// and a client `server:` block to `__sheidanRpc("notes.Note.rename", [args])`
// (awaited for async methods). This module is the other half of that
// contract: the mutation journal, the rollback/commit protocol, the
// RPC transport indirection, and client-only initialization.

import { deepClone, isPlainObject } from './util.js';

/** SheidanMutation identifies one tracked optimistic mutation. */
export interface SheidanMutation {
  /** Unique mutation ID, e.g. "m-1". */
  readonly id: string;
  /** "Class.method" label passed to __sheidanTrackMutation. */
  readonly label: string;
  /** Current journal state. */
  status: 'pending' | 'committed' | 'rolled-back';
}

interface MutationRecord extends SheidanMutation {
  undo: Array<() => void>;
  target?: Record<string, unknown>;
  snapshot?: Record<string, unknown>;
}

let nextMutationNumber = 1;
const mutations = new Map<string, MutationRecord>();

function lookup(mutation: SheidanMutation | string): MutationRecord | undefined {
  const id = typeof mutation === 'string' ? mutation : mutation?.id;
  if (typeof id !== 'string' || id === '') return undefined;
  return mutations.get(id);
}

/**
 * __sheidanTrackMutation begins tracking an optimistic mutation
 * and returns its handle. When target is given, its own enumerable
 * fields are snapshotted so __sheidanRollbackMutation can restore
 * them; the transform calls this with only a label, in which case
 * rollback runs undo callbacks registered with __sheidanOnRollback
 * (the Pinia store registers one per optimistic mutation).
 */
export function __sheidanTrackMutation(label: string, target?: Record<string, unknown>): SheidanMutation {
  if (typeof label !== 'string' || label === '') {
    throw new Error('sheidan: __sheidanTrackMutation requires a non-empty label');
  }
  const record: MutationRecord = { id: `m-${nextMutationNumber++}`, label, status: 'pending', undo: [] };
  if (target !== undefined) {
    if (!isPlainObject(target)) {
      throw new Error('sheidan: __sheidanTrackMutation target must be a plain object');
    }
    record.target = target;
    record.snapshot = deepClone({ ...target });
  }
  mutations.set(record.id, record);
  return record;
}

/**
 * __sheidanOnRollback registers an undo callback for a pending
 * mutation. Callbacks run in reverse registration order when the
 * mutation is rolled back. Throws for unknown or settled mutations.
 */
export function __sheidanOnRollback(mutation: SheidanMutation | string, undo: () => void): void {
  const record = lookup(mutation);
  if (!record) throw new Error(`sheidan: __sheidanOnRollback for unknown mutation ${JSON.stringify(mutation)}`);
  if (record.status !== 'pending') {
    throw new Error(`sheidan: __sheidanOnRollback for ${record.status} mutation ${record.id}`);
  }
  if (typeof undo !== 'function') throw new Error('sheidan: __sheidanOnRollback undo must be a function');
  record.undo.push(undo);
}

/** __sheidanRegisterRollback is an alias for __sheidanOnRollback. */
export const __sheidanRegisterRollback = __sheidanOnRollback;

/**
 * __sheidanRollbackMutation rolls back a pending mutation: undo
 * callbacks run (LIFO), then a target snapshot taken by
 * __sheidanTrackMutation is restored. Returns true when the
 * mutation was pending and is now rolled back; returns false for
 * unknown, already-committed, or already-rolled-back mutations, so
 * a stale rollback can never clobber newer state.
 */
export function __sheidanRollbackMutation(mutation: SheidanMutation | string): boolean {
  const record = lookup(mutation);
  if (!record || record.status !== 'pending') return false;
  // Settle first so re-entrant rollbacks from undo callbacks no-op.
  record.status = 'rolled-back';
  const undos = record.undo;
  record.undo = [];
  for (let i = undos.length - 1; i >= 0; i--) {
    undos[i]!();
  }
  if (record.target && record.snapshot) {
    const target = record.target;
    const snapshot = record.snapshot;
    for (const key of Object.keys(target)) {
      if (!Object.prototype.hasOwnProperty.call(snapshot, key)) delete target[key];
    }
    for (const [key, value] of Object.entries(snapshot)) {
      target[key] = deepClone(value);
    }
  }
  mutations.delete(record.id);
  return true;
}

/**
 * __sheidanCommitMutation settles a pending mutation as committed,
 * discarding its undo callbacks and snapshot. Returns false for
 * unknown or already-settled mutations.
 */
export function __sheidanCommitMutation(mutation: SheidanMutation | string): boolean {
  const record = lookup(mutation);
  if (!record || record.status !== 'pending') return false;
  record.status = 'committed';
  record.undo = [];
  record.target = undefined;
  record.snapshot = undefined;
  mutations.delete(record.id);
  return true;
}

/** resetSheidanMutations clears the mutation journal (tests and HMR). */
export function resetSheidanMutations(): void {
  mutations.clear();
  nextMutationNumber = 1;
}

/** SheidanRpcTransport sends one RPC request and resolves with its result. */
export type SheidanRpcTransport = (subject: string, args: readonly unknown[]) => Promise<unknown>;

let rpcTransport: SheidanRpcTransport | null = null;

/** setSheidanRpcTransport installs (or clears, with null) the RPC transport. */
export function setSheidanRpcTransport(transport: SheidanRpcTransport | null): void {
  if (transport !== null && typeof transport !== 'function') {
    throw new Error('sheidan: RPC transport must be a function or null');
  }
  rpcTransport = transport;
}

/** getSheidanRpcTransport returns the installed RPC transport, if any. */
export function getSheidanRpcTransport(): SheidanRpcTransport | null {
  return rpcTransport;
}

/** resetSheidanRpcTransport clears the installed RPC transport. */
export function resetSheidanRpcTransport(): void {
  rpcTransport = null;
}

/**
 * __sheidanRpc invokes a server: method by its NATS subject
 * (e.g. "notes.Note.rename") through the installed RPC transport.
 * The TASK-011 host installs the transport; without one this
 * rejects with an error naming the subject instead of silently
 * dropping the call.
 */
export async function __sheidanRpc<T = unknown>(subject: string, args: readonly unknown[] = []): Promise<T> {
  if (typeof subject !== 'string' || subject === '') {
    throw new Error('sheidan: __sheidanRpc requires a non-empty subject');
  }
  if (!Array.isArray(args)) {
    throw new Error(`sheidan: __sheidanRpc args for ${subject} must be an array`);
  }
  if (!rpcTransport) {
    throw new Error(`sheidan: no RPC transport configured for ${subject}; install one with setSheidanRpcTransport`);
  }
  return (await rpcTransport(subject, args)) as T;
}

/** isClient reports whether a DOM-like client environment is present. */
export function isClient(): boolean {
  const globals = globalThis as unknown as Record<string, unknown>;
  return globals.window !== undefined && globals.document !== undefined;
}

type ClientInitCallback = () => void;

let clientInitPending: ClientInitCallback[] = [];
let clientInitRan = false;

/**
 * onClientInit registers a callback to run once on client mount,
 * after runClientInit is called by the host. Callbacks registered
 * after the mount run immediately. Returns a deregistration
 * function. @client fields are stubbed during SSR, so this is the
 * place to initialize client-only state.
 */
export function onClientInit(callback: ClientInitCallback): () => void {
  if (typeof callback !== 'function') throw new Error('sheidan: onClientInit callback must be a function');
  if (clientInitRan) {
    callback();
    return () => undefined;
  }
  clientInitPending.push(callback);
  return () => {
    clientInitPending = clientInitPending.filter((cb) => cb !== callback);
  };
}

/**
 * runClientInit flushes pending client-init callbacks once, in
 * registration order. Returns false when it has already run. All
 * callbacks run even if one throws; the first error is rethrown
 * afterwards.
 */
export function runClientInit(): boolean {
  if (clientInitRan) return false;
  clientInitRan = true;
  const queue = clientInitPending;
  clientInitPending = [];
  let firstError: unknown;
  let hasError = false;
  for (const callback of queue) {
    try {
      callback();
    } catch (err) {
      if (!hasError) {
        hasError = true;
        firstError = err;
      }
    }
  }
  if (hasError) throw firstError;
  return true;
}

/** resetClientInit clears pending client-init callbacks (tests and HMR). */
export function resetClientInit(): void {
  clientInitPending = [];
  clientInitRan = false;
}

/** __sheidanClientInit is an alias for onClientInit. */
export function __sheidanClientInit(callback: ClientInitCallback): () => void {
  return onClientInit(callback);
}
