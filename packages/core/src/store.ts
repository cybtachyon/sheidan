// The Pinia sync store: ECS state as a projection keyed by
// canonical EntityID, hydrated from an SSR payload and kept fresh
// with @sync deltas. The store is never authoritative: the server
// owns ECS state and publishes deltas on pinia.sync.<plugin>.
// <scope>.> subjects (see subscriptions.ts).

import { defineStore } from 'pinia';
import { parseEntityId, type EntityID } from './entity.js';
import { __sheidanCommitMutation, __sheidanOnRollback, __sheidanRollbackMutation, __sheidanTrackMutation } from './runtime.js';
import type { SyncHandler } from './subscriptions.js';
import { deepClone, isPlainObject } from './util.js';

/** EntityRecord is one entity's @sync field values. */
export type EntityRecord = Record<string, unknown>;

/**
 * SheidanDelta is one authoritative update for @sync fields of one
 * entity. `fields` (alias `patch` or `data`) carries only the
 * changed fields; untouched fields are preserved.
 */
export interface SheidanDelta {
  entityId: string;
  component?: string;
  fields?: EntityRecord;
  patch?: EntityRecord;
  data?: EntityRecord;
  mutationId?: string;
}

/** HydrationEntry is one entity in an array-form SSR payload. */
export interface HydrationEntry {
  entityId: string;
  component?: string;
  fields?: EntityRecord;
  data?: EntityRecord;
}

/**
 * HydrationPayload is the initial state the SSR host serializes for
 * the client store: a map from EntityID to field values, a
 * `{ entities: ... }` wrapper around either form, or an array of
 * entries. hydrate() adopts it atomically.
 */
export type HydrationPayload =
  | Record<string, EntityRecord>
  | { entities: Record<string, EntityRecord> | HydrationEntry[] }
  | HydrationEntry[];

/** PendingOptimistic records a snapshot taken before an optimistic mutation. */
export interface PendingOptimistic {
  mutationId: string;
  label?: string;
  snapshot: EntityRecord | undefined;
}

export interface SheidanStoreState {
  entities: Record<string, EntityRecord>;
  pending: Record<string, PendingOptimistic>;
}

function fieldsOfDelta(delta: SheidanDelta): EntityRecord {
  const fields = delta.fields ?? delta.patch ?? delta.data;
  if (!isPlainObject(fields)) {
    throw new Error(`sheidan: delta for ${delta.entityId} requires a fields object`);
  }
  return fields;
}

function normalizeHydration(payload: HydrationPayload): Record<string, EntityRecord> {
  let source: unknown = payload;
  if (isPlainObject(payload) && 'entities' in payload) {
    source = payload.entities;
  }
  // Flatten both accepted shapes into [entityId, fields] pairs, then
  // validate and copy once.
  const pairs: Array<[string, unknown]> = [];
  if (Array.isArray(source)) {
    for (const entry of source as HydrationEntry[]) {
      if (!isPlainObject(entry) || typeof entry.entityId !== 'string') {
        throw new Error('sheidan: hydration entries require an entityId string');
      }
      pairs.push([entry.entityId, entry.fields ?? entry.data]);
    }
  } else if (isPlainObject(source)) {
    pairs.push(...Object.entries(source));
  } else {
    throw new Error('sheidan: hydration payload must be a map, { entities }, or an array of entries');
  }
  const next: Record<string, EntityRecord> = {};
  for (const [entityId, fields] of pairs) {
    if (!isPlainObject(fields)) {
      throw new Error(`sheidan: hydration entry for ${entityId} requires a fields object`);
    }
    next[parseEntityId(entityId)] = deepClone(fields);
  }
  return next;
}

/** mergeRecord returns a deep-cloned copy of existing with fields merged over it. */
function mergeRecord(existing: EntityRecord | undefined, fields: EntityRecord): EntityRecord {
  return { ...(existing ?? {}), ...deepClone(fields) };
}

function resolveMutationId(mutationId: string | { id: string }): string {
  return typeof mutationId === 'string' ? mutationId : mutationId.id;
}

/**
 * useSheidanStore is the Pinia store plugins project @sync state
 * through. Use it inside a Vue component or after
 * createPinia()/setActivePinia() in tests.
 */
export const useSheidanStore = defineStore('sheidan', {
  state: (): SheidanStoreState => ({ entities: {}, pending: {} }),

  getters: {
    /** getEntity returns the stored record for entityId, or undefined. */
    getEntity: (state: SheidanStoreState) => (entityId: string): EntityRecord | undefined => {
      parseEntityId(entityId);
      return state.entities[entityId];
    },
    /** hasEntity reports whether a record exists for entityId. */
    hasEntity: (state: SheidanStoreState) => (entityId: string): boolean => {
      parseEntityId(entityId);
      return Object.prototype.hasOwnProperty.call(state.entities, entityId);
    },
    /** entityCount is the number of stored entities. */
    entityCount: (state: SheidanStoreState): number => Object.keys(state.entities).length,
    /** isPending reports whether an optimistic mutation is pending for entityId. */
    isPending: (state: SheidanStoreState) => (entityId: string): boolean => {
      parseEntityId(entityId);
      return Boolean(state.pending[entityId]);
    },
    /** pendingMutationId returns the pending mutation ID for entityId, or undefined. */
    pendingMutationId: (state: SheidanStoreState) => (entityId: string): string | undefined => {
      parseEntityId(entityId);
      return state.pending[entityId]?.mutationId;
    },
  },

  actions: {
    /**
     * hydrate adopts an SSR payload as the initial state. It
     * replaces all entities and clears pending optimistic
     * mutations (SSR state is authoritative at mount); validation
     * happens before any state changes.
     */
    hydrate(payload: HydrationPayload): void {
      const next = normalizeHydration(payload);
      this.entities = next;
      this.pending = {};
    },

    /** setEntity replaces the @sync record for entityId with a deep copy of fields. */
    setEntity(entityId: string, fields: EntityRecord): void {
      parseEntityId(entityId);
      if (!isPlainObject(fields)) throw new Error(`sheidan: setEntity for ${entityId} requires a fields object`);
      this.entities[entityId] = deepClone(fields);
    },

    /** removeEntity deletes the record (and any pending mutation) for entityId. */
    removeEntity(entityId: string): boolean {
      parseEntityId(entityId);
      const existed = Object.prototype.hasOwnProperty.call(this.entities, entityId);
      delete this.entities[entityId];
      delete this.pending[entityId];
      return existed;
    },

    /**
     * applyDelta merges the delta's fields into the entity's
     * record, creating the record when absent. Deltas are
     * authoritative server updates and apply regardless of any
     * pending optimistic mutation.
     */
    applyDelta(delta: SheidanDelta): boolean {
      if (!isPlainObject(delta) || typeof delta.entityId !== 'string') {
        throw new Error('sheidan: applyDelta requires a delta with an entityId string');
      }
      parseEntityId(delta.entityId);
      this.entities[delta.entityId] = mergeRecord(this.entities[delta.entityId], fieldsOfDelta(delta));
      return true;
    },

    /**
     * beginOptimistic snapshots the entity's current record and
     * returns a mutation ID for applyOptimistic/commitOptimistic/
     * rollbackOptimistic. Beginning a second mutation for the same
     * entity supersedes the first: the first ID no longer matches,
     * so a stale rollback or commit for it is a no-op, and the
     * snapshot restored by a rollback is always the pre-first-
     * mutation state.
     */
    beginOptimistic(entityId: string, label?: string): string {
      parseEntityId(entityId);
      const previous = this.pending[entityId];
      if (previous) __sheidanCommitMutation(previous.mutationId);
      const mutation = __sheidanTrackMutation(label ?? `optimistic:${entityId}`);
      // Superseding a pending mutation keeps its snapshot: the
      // current record already carries the first optimistic change,
      // so re-snapshotting would lose the pre-mutation state.
      const snapshot = previous
        ? previous.snapshot
        : this.entities[entityId] !== undefined
          ? deepClone(this.entities[entityId])
          : undefined;
      this.pending[entityId] = { mutationId: mutation.id, label, snapshot };
      // Let __sheidanRollbackMutation(mutationId) restore the store
      // too, so transform-generated catch blocks work when the
      // optimistic change went through the store.
      __sheidanOnRollback(mutation.id, () => {
        this.restoreOptimistic(entityId, mutation.id);
      });
      return mutation.id;
    },

    /**
     * applyOptimistic merges fields only when mutationId matches
     * the pending mutation for entityId; a mismatch is a no-op
     * returning false.
     */
    applyOptimistic(entityId: string, mutationId: string | { id: string }, fields: EntityRecord): boolean {
      parseEntityId(entityId);
      if (!isPlainObject(fields)) throw new Error(`sheidan: applyOptimistic for ${entityId} requires a fields object`);
      const pending = this.pending[entityId];
      if (!pending || pending.mutationId !== resolveMutationId(mutationId)) return false;
      this.entities[entityId] = mergeRecord(this.entities[entityId], fields);
      return true;
    },

    /** commitOptimistic keeps the optimistic values and clears the pending mutation. */
    commitOptimistic(entityId: string, mutationId: string | { id: string }): boolean {
      parseEntityId(entityId);
      const pending = this.pending[entityId];
      if (!pending || pending.mutationId !== resolveMutationId(mutationId)) return false;
      __sheidanCommitMutation(pending.mutationId);
      delete this.pending[entityId];
      return true;
    },

    /**
     * rollbackOptimistic restores the snapshot taken by
     * beginOptimistic only when mutationId matches the pending
     * mutation; a mismatch is a no-op returning false.
     */
    rollbackOptimistic(entityId: string, mutationId: string | { id: string }): boolean {
      parseEntityId(entityId);
      const pending = this.pending[entityId];
      if (!pending || pending.mutationId !== resolveMutationId(mutationId)) return false;
      // Delegate to the journal first so its undo callback restores
      // the store; fall back to a direct restore if the journal
      // entry was already settled out of band.
      __sheidanRollbackMutation(pending.mutationId);
      if (this.pending[entityId]?.mutationId === pending.mutationId) {
        this.restoreOptimistic(entityId, pending.mutationId);
      }
      return true;
    },

    /** restoreOptimistic restores the pending snapshot when mutationId matches. */
    restoreOptimistic(entityId: string, mutationId: string): void {
      const pending = this.pending[entityId];
      if (!pending || pending.mutationId !== mutationId) return;
      if (pending.snapshot === undefined) {
        delete this.entities[entityId];
      } else {
        this.entities[entityId] = deepClone(pending.snapshot);
      }
      delete this.pending[entityId];
    },

    /** clear drops every entity and pending optimistic mutation. */
    clear(): void {
      for (const pending of Object.values(this.pending)) {
        __sheidanCommitMutation(pending.mutationId);
      }
      this.entities = {};
      this.pending = {};
    },
  },
});

/** sheidanDeltaHandler adapts a store to an InterestManager handler. */
export function sheidanDeltaHandler(store: ReturnType<typeof useSheidanStore>): SyncHandler {
  return (_subject, payload) => {
    if (!isPlainObject(payload)) {
      throw new Error('sheidan: sync message payload must be an object');
    }
    store.applyDelta(payload as unknown as SheidanDelta);
  };
}

export type SheidanStore = ReturnType<typeof useSheidanStore>;

/** re-export for callers that only import the store module. */
export { parseEntityId, type EntityID };
