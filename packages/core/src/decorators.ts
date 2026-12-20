// Component decorators and metadata for @sheidan/core.
//
// The TASK-007 transform strips these decorators from built
// client/server bundles and records the same metadata in
// descriptor.json, so in production bundles this module mainly
// serves un-split code, tests, and tooling that inspects a class
// before a build. The decorators therefore record metadata on the
// constructor and otherwise leave field initializers untouched.
//
// Both legacy (experimentalDecorators) and standard decorator
// signatures are supported: a field decorator is called either as
// (target, propertyKey) or as (value, context) with
// context.addInitializer, and a class decorator as (constructor)
// or (value, context).

import { parseEntityId, type EntityID } from './entity.js';

export type Visibility = 'sync' | 'server' | 'client';

export interface ComponentOptions {
  /** Schema version of the component, integer >= 1. Defaults to 1. */
  schemaVersion?: number;
}

export interface VisibilityOptions {
  /** Persist the field (only meaningful for @sync/@server). */
  persist?: boolean;
  /** Schema version for the field, integer >= 1. */
  schemaVersion?: number;
}

export interface FieldMetadata {
  name: string;
  visibility: Visibility;
  persist: boolean;
  schemaVersion?: number;
}

export interface ComponentMetadata {
  name: string;
  schemaVersion: number;
  fields: FieldMetadata[];
}

const METADATA_KEY = Symbol.for('sheidan:component-metadata');

type Constructor = new (...args: never[]) => unknown;

function metadataFor(cls: Constructor, create: boolean): ComponentMetadata | undefined {
  const store = cls as unknown as Record<symbol, ComponentMetadata | undefined>;
  let meta = store[METADATA_KEY];
  if (!meta && create) {
    meta = { name: cls.name, schemaVersion: 1, fields: [] };
    store[METADATA_KEY] = meta;
  }
  return meta;
}

/** getSheidanMetadata returns the metadata recorded by decorators on cls, or undefined. */
export function getSheidanMetadata(cls: Constructor): ComponentMetadata | undefined {
  return metadataFor(cls, false);
}

/** getComponentMetadata is an alias for getSheidanMetadata. */
export const getComponentMetadata = getSheidanMetadata;

function validateSchemaVersion(value: unknown, what: string): number | undefined {
  if (value === undefined) return undefined;
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1) {
    throw new Error(`sheidan: ${what} schemaVersion must be an integer >= 1, got ${JSON.stringify(value)}`);
  }
  return value;
}

function validateVisibilityOptions(visibility: Visibility, options: VisibilityOptions, what: string): VisibilityOptions {
  const persist = options.persist;
  if (persist !== undefined && typeof persist !== 'boolean') {
    throw new Error(`sheidan: ${what} persist must be true or false`);
  }
  if (visibility === 'client' && persist === true) {
    throw new Error(`sheidan: @client field ${what} cannot be persistable`);
  }
  const schemaVersion = validateSchemaVersion(options.schemaVersion, what);
  return { ...(persist !== undefined ? { persist } : {}), ...(schemaVersion !== undefined ? { schemaVersion } : {}) };
}

function recordField(cls: Constructor, visibility: Visibility, options: VisibilityOptions, fieldName: string): void {
  if (fieldName.startsWith('_') || fieldName.startsWith('#')) {
    throw new Error(`sheidan: @${visibility} on unexported field ${cls.name}.${fieldName} is not supported`);
  }
  const meta = metadataFor(cls, true)!;
  if (meta.fields.some((field) => field.name === fieldName)) {
    throw new Error(`sheidan: duplicate @${visibility} metadata for ${cls.name}.${fieldName}`);
  }
  meta.fields.push({
    name: fieldName,
    visibility,
    persist: options.persist === true,
    ...(options.schemaVersion !== undefined ? { schemaVersion: options.schemaVersion } : {}),
  });
}

interface StandardFieldContext {
  kind: 'field';
  name: string | symbol;
  addInitializer: (initializer: (this: unknown) => void) => void;
}

function applyVisibilityDecorator(
  visibility: Visibility,
  options: VisibilityOptions,
  args: unknown[],
): void {
  // Legacy: (target, propertyKey).
  if (args.length >= 2 && (typeof args[1] === 'string' || typeof args[1] === 'symbol')) {
    const target = args[0] as object;
    const cls = (target as { constructor?: Constructor }).constructor;
    if (!cls) throw new Error(`sheidan: @${visibility} decorator target has no constructor`);
    recordField(cls, visibility, options, String(args[1]));
    return;
  }
  // Standard: (value, context) with context.addInitializer. There is
  // no class reference at decoration time, so registration is
  // deferred to the first construction via addInitializer.
  const context = args[1] as StandardFieldContext | undefined;
  if (context && context.kind === 'field' && typeof context.addInitializer === 'function') {
    const fieldName = String(context.name);
    context.addInitializer(function (this: unknown) {
      const cls = (this as { constructor?: Constructor }).constructor;
      if (cls) recordField(cls, visibility, options, fieldName);
    });
    return;
  }
  throw new Error(`sheidan: @${visibility} decorator received an unsupported signature`);
}

function makeVisibilityDecorator(visibility: Visibility, args: unknown[]): PropertyDecorator | void {
  if (args.length >= 2) {
    // Direct (bare) application: legacy (target, propertyKey).
    applyVisibilityDecorator(visibility, {}, args);
    return undefined;
  }
  const validated = validateVisibilityOptions(visibility, (args[0] as VisibilityOptions | undefined) ?? {}, `@${visibility}`);
  return (...decoratorArgs: unknown[]) => applyVisibilityDecorator(visibility, validated, decoratorArgs);
}

/**
 * sync marks a field as shared: SSR-hydrated and delta-synced via
 * the Pinia store. Usable bare (@sync) or called (@sync({ persist: true })).
 */
export function sync(target: object, propertyKey: string | symbol): void;
export function sync(options?: VisibilityOptions): PropertyDecorator;
export function sync(...args: unknown[]): PropertyDecorator | void {
  return makeVisibilityDecorator('sync', args);
}

/** server marks a field as server-only: stripped from client bundles. */
export function server(target: object, propertyKey: string | symbol): void;
export function server(options?: VisibilityOptions): PropertyDecorator;
export function server(...args: unknown[]): PropertyDecorator | void {
  return makeVisibilityDecorator('server', args);
}

/** client marks a field as client-only: stubbed during SSR, initialized on mount. */
export function client(target: object, propertyKey: string | symbol): void;
export function client(options?: VisibilityOptions): PropertyDecorator;
export function client(...args: unknown[]): PropertyDecorator | void {
  return makeVisibilityDecorator('client', args);
}

function applyComponentDecorator(options: ComponentOptions, args: unknown[]): void {
  // Legacy: (constructor). Standard: (value, context) where value is
  // the constructor; both are handled by treating args[0] as the class.
  const cls = args[0] as Constructor | undefined;
  if (typeof cls !== 'function') {
    throw new Error('sheidan: @Component decorator received an unsupported signature');
  }
  const meta = metadataFor(cls, true)!;
  meta.name = cls.name;
  const schemaVersion = validateSchemaVersion(options.schemaVersion, `@Component ${cls.name}`);
  if (schemaVersion !== undefined) meta.schemaVersion = schemaVersion;
}

/**
 * Component marks a class as a Sheidan ECS component. Usable bare
 * (@Component) or called (@Component({ schemaVersion: 2 })). The
 * class must be exported; the transform enforces that at build time.
 */
export function Component(constructor: Function): void;
export function Component(options?: ComponentOptions): ClassDecorator;
export function Component(...args: unknown[]): ClassDecorator | void {
  if (typeof args[0] === 'function') {
    applyComponentDecorator({}, args);
    return;
  }
  const options = (args[0] as ComponentOptions | undefined) ?? {};
  validateSchemaVersion(options.schemaVersion, '@Component');
  return (...decoratorArgs: unknown[]) => applyComponentDecorator(options, decoratorArgs);
}

/**
 * SheidanComponent is the optional base class for components that
 * need an EntityID. The transform strips @Component from built
 * bundles, so extending this class is safe on both targets.
 */
export class SheidanComponent {
  /** entityId is unset until setEntityId is called. */
  declare entityId: EntityID;

  /** setEntityId validates id and stores it as this entity's canonical EntityID. */
  setEntityId(id: string): void {
    this.entityId = parseEntityId(id);
  }
}

/** ComponentBase is an alias for SheidanComponent. */
export { SheidanComponent as ComponentBase };
