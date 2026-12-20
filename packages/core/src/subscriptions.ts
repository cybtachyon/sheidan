// Interest-based Pinia subscriptions: views subscribe to
// pinia.sync.<plugin>.<scope>.> while active and unsubscribe on
// deactivation. The subject scheme mirrors the Go interest package;
// this module owns the client-side refcounting, so one underlying
// transport subscription serves every view of a (plugin, scope)
// and is torn down only when the last view leaves.

import { validateSubjectToken } from './util.js';

/** SyncHandler receives one sync message delivered on a subject. */
export type SyncHandler = (subject: string, payload: unknown) => void;

/** SubscriptionHandle is what a transport returns from subscribe. */
export interface SubscriptionHandle {
  unsubscribe(): void | Promise<void>;
}

/** SheidanSubscriptionTransport is the client-side NATS-like subscription surface. */
export interface SheidanSubscriptionTransport {
  subscribe(subject: string, handler: (subject: string, payload: unknown) => void): SubscriptionHandle;
}

/** Unsubscribe removes one interest registration. Idempotent. */
export type Unsubscribe = () => void;

/** syncSubject returns the interest pattern for plugin and scope: pinia.sync.<plugin>.<scope>.> */
export function syncSubject(plugin: string, scope: string): string {
  validateSubjectToken('plugin', plugin);
  validateSubjectToken('scope', scope);
  return `pinia.sync.${plugin}.${scope}.>`;
}

/**
 * concreteSyncSubject returns the subject a publisher uses for one
 * synced key within plugin/scope: pinia.sync.<plugin>.<scope>.<key>.
 * An EntityID is passed verbatim: its colons are legal in subjects.
 */
export function concreteSyncSubject(plugin: string, scope: string, key: string): string {
  validateSubjectToken('plugin', plugin);
  validateSubjectToken('scope', scope);
  validateSubjectToken('key', key);
  return `pinia.sync.${plugin}.${scope}.${key}`;
}

/** parseSyncSubject splits an interest pattern into plugin and scope, or null. */
export function parseSyncSubject(subject: string): { plugin: string; scope: string } | null {
  if (typeof subject !== 'string') return null;
  const tokens = subject.split('.');
  if (tokens.length !== 5 || tokens[0] !== 'pinia' || tokens[1] !== 'sync' || tokens[4] !== '>') return null;
  try {
    validateSubjectToken('plugin', tokens[2]!);
    validateSubjectToken('scope', tokens[3]!);
  } catch {
    return null;
  }
  return { plugin: tokens[2]!, scope: tokens[3]! };
}

interface Registration {
  id: number;
  handler: SyncHandler;
}

interface Group {
  subject: string;
  transportSubscription: SubscriptionHandle;
  registrations: Registration[];
}

let nextRegistrationId = 1;

/**
 * InterestManager refcounts subscriptions per (plugin, scope).
 * The first subscriber creates the underlying transport
 * subscription; later subscribers share it. Messages fan out to
 * every registered handler.
 */
export class InterestManager {
  private readonly transport: SheidanSubscriptionTransport;
  private readonly defaultHandler: SyncHandler | undefined;
  private readonly groups = new Map<string, Group>();

  constructor(transport: SheidanSubscriptionTransport, defaultHandler?: SyncHandler) {
    if (!transport || typeof transport.subscribe !== 'function') {
      throw new Error('sheidan: InterestManager requires a transport with subscribe()');
    }
    this.transport = transport;
    this.defaultHandler = defaultHandler;
  }

  private static key(plugin: string, scope: string): string {
    return `${plugin}\0${scope}`;
  }

  /**
   * subscribe registers interest in pinia.sync.<plugin>.<scope>.>
   * and returns an Unsubscribe closure for this registration. When
   * handler is omitted, the manager's default handler is used, or
   * messages are ignored (subscription counting still applies).
   */
  subscribe(plugin: string, scope: string, handler?: SyncHandler): Unsubscribe {
    const subject = syncSubject(plugin, scope);
    if (handler !== undefined && typeof handler !== 'function') {
      throw new Error('sheidan: interest handler must be a function');
    }
    const key = InterestManager.key(plugin, scope);
    let group = this.groups.get(key);
    if (!group) {
      const transportSubscription = this.transport.subscribe(subject, (msgSubject, payload) => {
        this.fanout(key, msgSubject, payload);
      });
      group = { subject, transportSubscription, registrations: [] };
      this.groups.set(key, group);
    }
    const registration: Registration = {
      id: nextRegistrationId++,
      handler: handler ?? this.defaultHandler ?? (() => undefined),
    };
    group.registrations.push(registration);
    let active = true;
    return () => {
      if (!active) return;
      active = false;
      this.remove(key, registration.id);
    };
  }

  /**
   * activateView is subscribe() under its view-lifecycle name: call
   * it when a view mounts and call the returned function when the
   * view deactivates.
   */
  activateView(plugin: string, scope: string, handler?: SyncHandler): Unsubscribe {
    return this.subscribe(plugin, scope, handler);
  }

  /** count returns how many views hold interest in (plugin, scope). */
  count(plugin: string, scope: string): number {
    syncSubject(plugin, scope);
    return this.groups.get(InterestManager.key(plugin, scope))?.registrations.length ?? 0;
  }

  /** isActive reports whether at least one view holds interest in (plugin, scope). */
  isActive(plugin: string, scope: string): boolean {
    return this.count(plugin, scope) > 0;
  }

  /** subjects returns the active interest patterns, sorted. */
  subjects(): string[] {
    return [...this.groups.values()].map((group) => group.subject).sort();
  }

  /** close unsubscribes every underlying transport subscription. Idempotent. */
  close(): void {
    const groups = [...this.groups.values()];
    this.groups.clear();
    for (const group of groups) {
      void group.transportSubscription.unsubscribe();
    }
  }

  private remove(key: string, registrationId: number): void {
    const group = this.groups.get(key);
    if (!group) return;
    group.registrations = group.registrations.filter((reg) => reg.id !== registrationId);
    if (group.registrations.length > 0) return;
    this.groups.delete(key);
    void group.transportSubscription.unsubscribe();
  }

  private fanout(key: string, subject: string, payload: unknown): void {
    const group = this.groups.get(key);
    if (!group) return;
    // Snapshot so a handler may unsubscribe without skewing fan-out.
    const handlers = group.registrations.map((reg) => reg.handler);
    let firstError: unknown;
    let hasError = false;
    for (const handler of handlers) {
      try {
        handler(subject, payload);
      } catch (err) {
        if (!hasError) {
          hasError = true;
          firstError = err;
        }
      }
    }
    if (hasError) throw firstError;
  }
}

/** createInterestManager builds an InterestManager over transport. */
export function createInterestManager(
  transport: SheidanSubscriptionTransport,
  defaultHandler?: SyncHandler,
): InterestManager {
  return new InterestManager(transport, defaultHandler);
}
