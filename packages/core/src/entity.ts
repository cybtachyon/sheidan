// Canonical EntityID handling, mirroring the Go entity package:
// urn:dc:<region>:<segment>:... with at least one segment after the
// region. Pinia state in @sheidan/core is keyed by these strings,
// e.g. urn:dc:iad1:rack-04:srv-12.

import { isPlainObject } from './util.js';

/** ENTITY_ID_PREFIX is the fixed head of every canonical EntityID. */
export const ENTITY_ID_PREFIX = 'urn:dc:';

/**
 * EntityID is a validated canonical URN. It is a branded string so
 * unvalidated strings do not type-check where an EntityID is
 * required; use parseEntityId / makeEntityId to construct one.
 */
export type EntityID = string & { readonly __sheidanEntityId: unique symbol };

/** EntityId is an alias for EntityID. */
export type EntityId = EntityID;

const CONTROL = /[\u0000-\u001f\u007f-\u009f]/;

function validateSegment(segment: string): void {
  if (segment === '') throw new Error('empty segment');
  if (segment === '.' || segment === '..') throw new Error(`segment ${JSON.stringify(segment)} is not allowed`);
  if (/\s/.test(segment) || CONTROL.test(segment)) {
    throw new Error(`segment ${JSON.stringify(segment)} contains whitespace or control characters`);
  }
  if (/[/ ?#\\%]/.test(segment)) {
    throw new Error(`segment ${JSON.stringify(segment)} contains a reserved character`);
  }
}

function segmentsOf(value: string): string[] {
  if (!value.startsWith(ENTITY_ID_PREFIX)) {
    throw new Error(`entity: ${JSON.stringify(value)} does not start with ${JSON.stringify(ENTITY_ID_PREFIX)}`);
  }
  const segments = value.slice(ENTITY_ID_PREFIX.length).split(':');
  if (segments.length < 2) {
    throw new Error(`entity: ${JSON.stringify(value)} needs a region and at least one more segment`);
  }
  for (const segment of segments) {
    try {
      validateSegment(segment);
    } catch (err) {
      throw new Error(`entity: ${JSON.stringify(value)}: ${(err as Error).message}`);
    }
  }
  return segments;
}

/** isValidEntityId reports whether value is a canonical EntityID. */
export function isValidEntityId(value: unknown): value is EntityID {
  if (typeof value !== 'string') return false;
  try {
    segmentsOf(value);
    return true;
  } catch {
    return false;
  }
}

/** parseEntityId validates value and returns it as an EntityID, or throws. */
export function parseEntityId(value: string): EntityID {
  if (typeof value !== 'string') {
    throw new Error(`entity: EntityID must be a string, got ${typeof value}`);
  }
  segmentsOf(value);
  return value as EntityID;
}

/** makeEntityId builds an EntityID from a region and at least one segment. */
export function makeEntityId(region: string, ...parts: string[]): EntityID {
  if (parts.length === 0) throw new Error('entity: makeEntityId needs at least one segment after the region');
  const segments = [region, ...parts];
  for (const segment of segments) {
    try {
      validateSegment(segment);
    } catch (err) {
      throw new Error(`entity: ${(err as Error).message}`);
    }
  }
  return (ENTITY_ID_PREFIX + segments.join(':')) as EntityID;
}

/**
 * makeEntityIdForPlugin builds an EntityID scoped to a plugin, with
 * the plugin as the first segment after the region:
 * makeEntityIdForPlugin('notes', 'iad1', 'note-1') returns
 * urn:dc:iad1:notes:note-1.
 */
export function makeEntityIdForPlugin(plugin: string, region: string, ...parts: string[]): EntityID {
  if (parts.length === 0) throw new Error('entity: makeEntityIdForPlugin needs at least one segment after the plugin');
  return makeEntityId(region, plugin, ...parts);
}

/** entityIdSegments returns the colon-separated segments after the prefix, or [] when invalid. */
export function entityIdSegments(id: string): string[] {
  try {
    return segmentsOf(id);
  } catch {
    return [];
  }
}

/** entityIdRegion returns the first segment after the prefix, or '' when invalid. */
export function entityIdRegion(id: string): string {
  return entityIdSegments(id)[0] ?? '';
}

/** entityIdPlugin returns the second segment after the prefix, or '' when absent or invalid. */
export function entityIdPlugin(id: string): string {
  return entityIdSegments(id)[1] ?? '';
}

/** isEntityRecord reports whether value is a plain object of field values. */
export function isEntityRecord(value: unknown): value is Record<string, unknown> {
  return isPlainObject(value);
}
