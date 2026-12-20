import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  Component,
  SheidanComponent,
  client,
  getSheidanMetadata,
  server,
  sync,
} from '../src/decorators.js';

@Component({ schemaVersion: 2 })
class Note {
  @sync({ persist: true }) title: string = '';
  @sync({ persist: true }) body: string = '';
  @sync() viewCount: number = 0;
  @server rawInternalMemo: string = '';
  @client isEditing: boolean = false;
}

@Component
class Bare {
  @sync title: string = '';
}

describe('decorators', () => {
  it('records @Component schemaVersion and field visibility/persist in declaration order', () => {
    const meta = getSheidanMetadata(Note);
    assert.deepEqual(meta, {
      name: 'Note',
      schemaVersion: 2,
      fields: [
        { name: 'title', visibility: 'sync', persist: true },
        { name: 'body', visibility: 'sync', persist: true },
        { name: 'viewCount', visibility: 'sync', persist: false },
        { name: 'rawInternalMemo', visibility: 'server', persist: false },
        { name: 'isEditing', visibility: 'client', persist: false },
      ],
    });
  });

  it('defaults schemaVersion to 1 and supports bare decorators', () => {
    const meta = getSheidanMetadata(Bare);
    assert.equal(meta?.schemaVersion, 1);
    assert.deepEqual(meta?.fields, [{ name: 'title', visibility: 'sync', persist: false }]);
  });

  it('leaves field initializers untouched', () => {
    const note = new Note();
    assert.equal(note.title, '');
    assert.equal(note.viewCount, 0);
    assert.equal(note.isEditing, false);
  });

  it('rejects persist:true on @client and bad schemaVersions', () => {
    assert.throws(() => client({ persist: true }), /cannot be persistable/);
    assert.throws(() => Component({ schemaVersion: 0 }), /schemaVersion/);
    assert.throws(() => sync({ schemaVersion: 1.5 }), /schemaVersion/);
  });

  it('returns undefined metadata for undecorated classes', () => {
    class Plain {}
    assert.equal(getSheidanMetadata(Plain), undefined);
  });

  it('supports the standard decorator signature via addInitializer', () => {
    const initializers: Array<(this: unknown) => void> = [];
    // Standard decorators receive (value, context) rather than the
    // legacy (target, propertyKey), so invoke through a cast.
    const standardSync = sync({ persist: true }) as unknown as (
      value: unknown,
      context: { kind: 'field'; name: string; addInitializer: (fn: (this: unknown) => void) => void },
    ) => void;
    standardSync(undefined, {
      kind: 'field',
      name: 'title',
      addInitializer: (fn) => initializers.push(fn),
    });
    class Standard {}
    initializers[0]!.call(new Standard());
    assert.deepEqual(getSheidanMetadata(Standard)?.fields, [
      { name: 'title', visibility: 'sync', persist: true },
    ]);

    class StandardComponent {}
    const standardComponent = Component({ schemaVersion: 3 }) as unknown as (
      value: Function,
      context: { kind: 'class'; name: string; addInitializer: () => void },
    ) => void;
    standardComponent(StandardComponent, {
      kind: 'class',
      name: 'StandardComponent',
      addInitializer: () => undefined,
    });
    assert.equal(getSheidanMetadata(StandardComponent)?.schemaVersion, 3);
  });

  it('SheidanComponent validates setEntityId', () => {
    const component = new SheidanComponent();
    component.setEntityId('urn:dc:iad1:notes:note-1');
    assert.equal(component.entityId, 'urn:dc:iad1:notes:note-1');
    assert.throws(() => component.setEntityId('note-1'), /entity:/);
  });
});
