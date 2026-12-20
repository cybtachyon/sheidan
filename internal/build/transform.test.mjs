import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { transformSource, SheidanTransformError, rpcSubject } from './transform.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixture = (name) => readFileSync(path.join(here, 'testdata', name), 'utf8');
const note = () => fixture('note.ts');

describe('client transform of note.ts', () => {
  const { code, descriptor } = transformSource(note(), { target: 'client', fileName: 'note.ts', pluginId: 'notes' });

  it('strips @server fields and decorators', () => {
    assert.ok(!code.includes('rawInternalMemo'), 'client bundle must not contain @server field');
    assert.ok(!code.includes('@sync'), 'decorators are stripped');
    assert.ok(!code.includes('@Component'), '@Component is stripped');
  });

  it('keeps @sync and @client fields', () => {
    assert.match(code, /title: string = ''/);
    assert.match(code, /isEditing: boolean = false/);
    assert.match(code, /viewCount: number = 0/);
  });

  it('wraps synced: blocks with mutation-ID tracking', () => {
    assert.match(code, /__sheidanTrackMutation\("Note\.rename"\)/);
    assert.match(code, /__sheidanRollbackMutation\(__sheidanMutation\)/);
    assert.match(code, /this\.title = newTitle;/);
    assert.match(code, /import \{ __sheidanTrackMutation, __sheidanRollbackMutation, __sheidanRpc \} from '@sheidan\/core'/);
  });

  it('turns server: blocks into RPC stubs addressed by subject', () => {
    assert.ok(!code.includes('auditLog.record'), 'server-only body must be gone from the client');
    assert.match(code, /__sheidanRpc\("notes\.Note\.rename", \[newTitle\]\)/);
    assert.match(code, /await __sheidanRpc\("notes\.Note\.touch", \[\]\)/, 'async method stub is awaited');
  });

  it('keeps client: blocks verbatim', () => {
    assert.match(code, /this\.isEditing = false;/);
  });

  it('keeps unlabeled methods verbatim', () => {
    assert.match(code, /return `\$\{this\.title\}: \$\{this\.body\}`;/);
  });

  it('produces a descriptor matching the source component', () => {
    assert.deepEqual(descriptor, {
      version: 1,
      plugin: 'notes',
      components: [
        {
          name: 'Note',
          schemaVersion: 2,
          fields: [
            { name: 'title', type: 'string', visibility: 'sync', persist: true },
            { name: 'body', type: 'string', visibility: 'sync', persist: true },
            { name: 'viewCount', type: 'number', visibility: 'sync', persist: false },
            { name: 'rawInternalMemo', type: 'string', visibility: 'server', persist: false },
            { name: 'isEditing', type: 'boolean', visibility: 'client', persist: false },
          ],
          methods: [
            {
              name: 'rename',
              async: false,
              blocks: [
                { kind: 'synced', line: 12 },
                { kind: 'server', line: 15, subject: 'notes.Note.rename' },
                { kind: 'client', line: 18 },
              ],
            },
            {
              name: 'touch',
              async: true,
              blocks: [
                { kind: 'server', line: 24, subject: 'notes.Note.touch' },
                { kind: 'synced', line: 28 },
              ],
            },
            { name: 'describe', async: false, blocks: [] },
          ],
        },
      ],
    });
  });
});

describe('server transform of note.ts', () => {
  const { code, descriptor } = transformSource(note(), { target: 'server', fileName: 'note.ts', pluginId: 'notes' });

  it('keeps @server and @sync fields, stubs @client fields', () => {
    assert.match(code, /rawInternalMemo: string = ''/);
    assert.match(code, /title: string = ''/);
    assert.match(code, /isEditing: boolean;/, '@client field becomes a bare declaration');
    assert.ok(!code.includes('isEditing: boolean = false'), 'client initializer must not leak into the server bundle');
  });

  it('keeps server: and synced: blocks, drops client: blocks', () => {
    assert.match(code, /auditLog\.record\(this\.title, 'rename'\)/);
    assert.match(code, /counters\.increment\('note\.view'\)/);
    assert.match(code, /this\.title = newTitle;/);
    assert.ok(!code.includes('this.isEditing = false'), 'client: body must be stripped from the server');
    assert.ok(!code.includes('__sheidanTrackMutation'), 'no client-side mutation tracking on the server');
    assert.ok(!code.includes('__sheidanRpc'), 'no RPC stub on the server');
  });

  it('has the same descriptor as the client pass', () => {
    const clientDescriptor = transformSource(note(), { target: 'client', fileName: 'note.ts', pluginId: 'notes' }).descriptor;
    assert.deepEqual(descriptor, clientDescriptor);
  });
});

describe('Vue SFC transform', () => {
  it('transforms the script block and preserves template and style', () => {
    const { code, descriptor } = transformSource(fixture('component.vue'), { target: 'client', fileName: 'component.vue', pluginId: 'notes' });
    assert.match(code, /<h2>\{\{ title \}\}<\/h2>/);
    assert.match(code, /<style scoped>/);
    assert.ok(!code.includes('internalTraceId'), '@server field stripped from client script');
    assert.match(code, /this\.expanded = !this\.expanded;/);
    assert.match(code, /__sheidanTrackMutation\("NoteCard\.toggle"\)/);
    assert.equal(descriptor.components[0].name, 'NoteCard');
    assert.deepEqual(descriptor.components[0].fields.map((f) => f.name), ['title', 'internalTraceId', 'expanded']);
    assert.deepEqual(descriptor.components[0].methods[0].blocks.map((b) => b.kind), ['client', 'synced']);
  });

  it('stubs @client and drops client: blocks on the server', () => {
    const { code } = transformSource(fixture('component.vue'), { target: 'server', fileName: 'component.vue' });
    assert.match(code, /internalTraceId: string = ''/);
    assert.match(code, /expanded: boolean;/);
    assert.ok(!code.includes('this.expanded = !this.expanded'));
  });
});

describe('error cases fail with a located error', () => {
  const cases = [
    ['errors/nested-labeled.ts', /only supported directly inside a @Component method/],
    ['errors/unexported-field.ts', /unexported field/],
    ['errors/client-persist.ts', /cannot be persistable/],
    ['errors/label-not-block.ts', /must be a block/],
    ['errors/sync-without-type.ts', /requires a type annotation/],
    ['errors/duplicate-visibility.ts', /multiple visibility decorators/],
  ];
  for (const [name, pattern] of cases) {
    it(name, () => {
      assert.throws(
        () => transformSource(fixture(name), { target: 'client', fileName: name }),
        (err) => err instanceof SheidanTransformError && pattern.test(err.message) && typeof err.line === 'number' && err.line >= 1,
      );
    });
  }

  it('rejects a bad target and a syntax error', () => {
    assert.throws(() => transformSource(note(), { target: 'both' }), /target must be/);
    assert.throws(
      () => transformSource('export class Broken {', { target: 'client', fileName: 'broken.ts' }),
      (err) => err instanceof SheidanTransformError && err.line !== undefined,
    );
  });
});

describe('rpcSubject', () => {
  it('namespaces by plugin when given, else uses Class.method', () => {
    assert.equal(rpcSubject('Note', 'rename', 'notes'), 'notes.Note.rename');
    assert.equal(rpcSubject('Note', 'rename'), 'Note.rename');
  });
});
