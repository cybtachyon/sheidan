// Client hydration: the browser half of the SSR contract (TASK-010).
//
// The Go host renders a view server-side and embeds the projected
// initial state in the document as
//
//	<script id="__sheidan-state" type="application/json">{...}</script>
//
// (or, when a host sets it, as window.__sheidanInitialState). The
// client bundle mounts the same component, adopts that payload with
// useSheidanStore().hydrate() instead of refetching state, and then
// registers interest subscriptions so later @sync deltas stream in.
// There is deliberately no fetch/refetch path here: if the payload
// is absent the store stays empty and only subscriptions are
// registered, so a missing payload can never silently turn into a
// second source of truth.

import { createApp, type Component as VueComponent } from 'vue';
import { createPinia, setActivePinia, type Pinia } from 'pinia';
import { useSheidanStore, sheidanDeltaHandler, type HydrationPayload, type SheidanStore } from './store.js';
import { InterestManager, type SheidanSubscriptionTransport } from './subscriptions.js';

/** StateScriptId is the id of the inline script carrying the SSR payload. */
export const STATE_SCRIPT_ID = '__sheidan-state';

/** Minimal document surface hydration reads: no DOM dependency in tests. */
export interface HydrationDocument {
  getElementById(id: string): { textContent: string | null } | null;
}

/** Minimal window surface hydration reads. */
export interface HydrationWindow {
  __sheidanInitialState?: HydrationPayload;
  document: HydrationDocument;
}

/**
 * readInitialState returns the SSR payload embedded in doc (or in
 * win.__sheidanInitialState when doc is omitted), or undefined when
 * no payload is present. A present-but-malformed payload throws:
 * silently ignoring corrupt SSR state would hide a host bug.
 */
export function readInitialState(
  doc?: HydrationDocument | null,
  win?: HydrationWindow | null,
): HydrationPayload | undefined {
  if (win && win.__sheidanInitialState !== undefined) {
    return win.__sheidanInitialState;
  }
  if (!doc) return undefined;
  const el = doc.getElementById(STATE_SCRIPT_ID);
  if (!el || el.textContent === null || el.textContent.trim() === '') return undefined;
  try {
    return JSON.parse(el.textContent) as HydrationPayload;
  } catch (err) {
    throw new Error(`sheidan: cannot parse #${STATE_SCRIPT_ID} payload: ${(err as Error).message}`);
  }
}

/**
 * hydrateFromDocument adopts the embedded SSR payload into store
 * and returns true. When no payload is present it returns false and
 * leaves the store untouched; it never fetches state.
 */
export function hydrateFromDocument(
  store: SheidanStore,
  doc?: HydrationDocument | null,
  win?: HydrationWindow | null,
): boolean {
  const payload = readInitialState(doc, win);
  if (payload === undefined) return false;
  store.hydrate(payload);
  return true;
}

export interface HydrateViewOptions {
  /** Vue component to mount (the same component the host SSR'd). */
  component: VueComponent;
  /** Pinia instance; a fresh one is created when omitted. */
  pinia?: Pinia;
  /** Store to hydrate; created from pinia when omitted. */
  store?: SheidanStore;
  /** Plugin id for interest subjects, e.g. "notes". */
  plugin: string;
  /** Scope for interest subjects, e.g. "main". */
  scope: string;
  /** Subscription transport; when omitted, no interest is registered. */
  transport?: SheidanSubscriptionTransport;
  /** Document to read the payload from; defaults to globalThis.document. */
  document?: HydrationDocument | null;
  /** Window to read the payload from; defaults to globalThis. */
  window?: HydrationWindow | null;
  /** Mount target; defaults to '#app'. Ignored when mount is false. */
  selector?: string;
  /** Set false to hydrate and subscribe without mounting (tests, SSR-less hosts). */
  mount?: boolean;
}

export interface HydratedView {
  store: SheidanStore;
  pinia: Pinia;
  /** True when an SSR payload was adopted; false when the store started empty. */
  adopted: boolean;
  /** Unsubscribe from interest deltas; idempotent. No-op when no transport was given. */
  unsubscribe: () => void;
}

/**
 * hydrateView adopts the embedded SSR state (never refetching),
 * registers interest for pinia.sync.<plugin>.<scope>.> deltas when
 * a transport is supplied, and mounts the component. Hydration and
 * subscription happen before mount so the first render already
 * projects the SSR state.
 */
export function hydrateView(options: HydrateViewOptions): HydratedView {
  if (!options || (typeof options.component !== 'object' && typeof options.component !== 'function') || options.component === null) {
    throw new Error('sheidan: hydrateView requires a component');
  }
  if (typeof options.plugin !== 'string' || typeof options.scope !== 'string') {
    throw new Error('sheidan: hydrateView requires plugin and scope');
  }
  const pinia = options.pinia ?? createPinia();
  setActivePinia(pinia);
  const store = options.store ?? useSheidanStore();
  const doc = options.document === undefined
    ? (globalThis as { document?: HydrationDocument }).document
    : options.document;
  const win = options.window === undefined
    ? (globalThis as unknown as HydrationWindow | undefined)
    : options.window;
  const adopted = hydrateFromDocument(store, doc ?? null, win ?? null);

  let unsubscribe: () => void = () => undefined;
  if (options.transport) {
    const manager = new InterestManager(options.transport, sheidanDeltaHandler(store));
    const deactivate = manager.activateView(options.plugin, options.scope);
    let active = true;
    unsubscribe = () => {
      if (!active) return;
      active = false;
      deactivate();
    };
  }

  if (options.mount !== false) {
    const app = createApp(options.component);
    app.use(pinia);
    app.mount(options.selector ?? '#app');
  }
  return { store, pinia, adopted, unsubscribe };
}
