// Shared helpers for @sheidan/core: deep cloning for snapshots and
// NATS subject-token validation. The token rules mirror the Go
// interest package (no dots, wildcards, whitespace, or control
// characters) so a subject built here is one the host accepts.

/** CONTROL matches C0/C1 control characters, shared by subject-token and EntityID segment validation. */
export const CONTROL = /[\u0000-\u001f\u007f-\u009f]/;

/** validateSubjectToken throws unless token is a single NATS subject token. */
export function validateSubjectToken(what: string, token: unknown): asserts token is string {
  if (typeof token !== 'string' || token === '') {
    throw new Error(`sheidan: ${what} must not be empty`);
  }
  for (const ch of token) {
    if (ch === '.' || ch === '*' || ch === '>' || /\s/.test(ch) || CONTROL.test(ch)) {
      throw new Error(
        `sheidan: ${what} ${JSON.stringify(token)} must be a single subject token without dots, wildcards, whitespace, or control characters`,
      );
    }
  }
}

/** isPlainObject reports whether value is a non-array object with a plain prototype. */
export function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const proto: unknown = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

/**
 * deepClone copies JSON-shaped data (primitives, arrays, plain
 * objects, Dates). Other values (class instances, functions) are
 * returned by reference: component field data is expected to be
 * JSON-shaped, matching the ECS payload model.
 */
export function deepClone<T>(value: T): T {
  if (Array.isArray(value)) {
    return value.map((item) => deepClone(item)) as T;
  }
  if (value instanceof Date) {
    return new Date(value.getTime()) as T;
  }
  if (isPlainObject(value)) {
    const out: Record<string, unknown> = {};
    for (const [key, item] of Object.entries(value)) {
      out[key] = deepClone(item);
    }
    return out as T;
  }
  return value;
}
