import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  entityIdPlugin,
  entityIdRegion,
  isValidEntityId,
  makeEntityId,
  makeEntityIdForPlugin,
  parseEntityId,
} from '../src/entity.js';

describe('EntityID', () => {
  it('accepts canonical ids and extracts region and plugin', () => {
    const id = parseEntityId('urn:dc:iad1:rack-04:srv-12');
    assert.equal(id, 'urn:dc:iad1:rack-04:srv-12');
    assert.equal(entityIdRegion(id), 'iad1');
    assert.equal(entityIdPlugin(id), 'rack-04');
    assert.ok(isValidEntityId(id));
  });

  it('rejects malformed ids', () => {
    for (const bad of [
      '',
      'iad1:note-1',
      'urn:dc:iad1',
      'urn:dc:iad1:',
      'urn:dc::note-1',
      'urn:dc:iad1:..',
      'urn:dc:iad1:note/1',
      'urn:dc:iad1:note 1',
      'urn:dc:iad1:note%20',
    ]) {
      assert.throws(() => parseEntityId(bad), /entity:/, bad);
      assert.equal(isValidEntityId(bad), false, bad);
    }
    assert.equal(isValidEntityId(42), false);
  });

  it('builds ids from segments and for plugins', () => {
    assert.equal(makeEntityId('iad1', 'rack-04', 'srv-12'), 'urn:dc:iad1:rack-04:srv-12');
    assert.equal(makeEntityIdForPlugin('notes', 'iad1', 'note-1'), 'urn:dc:iad1:notes:note-1');
    assert.throws(() => makeEntityId('iad1'), /at least one segment/);
    assert.throws(() => makeEntityId('iad1', ''), /empty segment/);
    assert.throws(() => makeEntityIdForPlugin('notes', 'iad1'), /at least one segment/);
  });
});
