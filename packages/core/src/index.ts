// @sheidan/core — the TypeScript surface plugin authors write
// against. Decorators and component base, the EntityID-keyed Pinia
// sync store, interest-based subscription helpers, and the
// __sheidan* runtime helpers the TASK-007 transform emits into
// client bundles.

export {
  ENTITY_ID_PREFIX,
  isValidEntityId,
  parseEntityId,
  makeEntityId,
  makeEntityIdForPlugin,
  entityIdSegments,
  entityIdRegion,
  entityIdPlugin,
  isEntityRecord,
  type EntityID,
  type EntityId,
} from './entity.js';

export {
  Component,
  sync,
  server,
  client,
  SheidanComponent,
  ComponentBase,
  getSheidanMetadata,
  getComponentMetadata,
  type Visibility,
  type ComponentOptions,
  type VisibilityOptions,
  type FieldMetadata,
  type ComponentMetadata,
} from './decorators.js';

export {
  __sheidanTrackMutation,
  __sheidanRollbackMutation,
  __sheidanCommitMutation,
  __sheidanOnRollback,
  __sheidanRegisterRollback,
  __sheidanRpc,
  __sheidanClientInit,
  setSheidanRpcTransport,
  getSheidanRpcTransport,
  resetSheidanRpcTransport,
  resetSheidanMutations,
  onClientInit,
  runClientInit,
  resetClientInit,
  isClient,
  type SheidanMutation,
  type SheidanRpcTransport,
} from './runtime.js';

export {
  syncSubject,
  concreteSyncSubject,
  parseSyncSubject,
  InterestManager,
  createInterestManager,
  type SyncHandler,
  type SubscriptionHandle,
  type SheidanSubscriptionTransport,
  type Unsubscribe,
} from './subscriptions.js';

export {
  STATE_SCRIPT_ID,
  readInitialState,
  hydrateFromDocument,
  hydrateView,
  type HydrationDocument,
  type HydrationWindow,
  type HydrateViewOptions,
  type HydratedView,
} from './hydration.js';

export {
  useSheidanStore,
  sheidanDeltaHandler,
  type EntityRecord,
  type SheidanDelta,
  type HydrationEntry,
  type HydrationPayload,
  type PendingOptimistic,
  type SheidanStoreState,
  type SheidanStore,
} from './store.js';
