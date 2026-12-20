import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, readFile, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { runVueSsrBuild } from './vue-ssr.mjs';

const dir = path.dirname(fileURLToPath(import.meta.url));
const entry = path.join(dir, 'testdata/vue/fixture.vue');

describe('runVueSsrBuild', () => {
  it('writes server.js, client.js, and descriptor.json for the fixture view', async () => {
    const out = await mkdtemp(path.join(tmpdir(), 'sheidan-vue-ssr-'));
    const { descriptor } = await runVueSsrBuild({ entry, plugin: 'fixture', view: 'fixture', out });
    assert.equal(descriptor.version, 1);
    assert.equal(descriptor.plugin, 'fixture');
    assert.deepEqual(descriptor.components, []);
    for (const file of ['server.js', 'client.js', 'descriptor.json']) {
      assert.ok((await stat(path.join(out, file))).size > 0, `${file} must be non-empty`);
    }
    const server = await readFile(path.join(out, 'server.js'), 'utf8');
    assert.match(server, /__sheidanRender/);
    assert.match(server, /__sheidanViews/);
    const client = await readFile(path.join(out, 'client.js'), 'utf8');
    assert.match(client, /hydrateView/);
    assert.match(client, /function mount\(options = \{\}\)/);
    assert.match(client, /export \{[^}]*mount/s);
  });

  it('the server bundle renders the fixture view in Node', async () => {
    const out = await mkdtemp(path.join(tmpdir(), 'sheidan-vue-ssr-'));
    await runVueSsrBuild({ entry, plugin: 'fixture', view: 'fixture', out });
    const server = await readFile(path.join(out, 'server.js'), 'utf8');
    // IIFE: evaluate in this scope so globalThis.__sheidanRender is set.
    eval(server);
    const result = await globalThis.__sheidanRender('fixture', JSON.stringify({
      'urn:dc:iad1:fixture:item-1': { title: 'Hello <b>', body: 'World & friends' },
    }));
    assert.match(result.html, /<h2>Hello &lt;b&gt;<\/h2>/);
    assert.match(result.html, /<p>World &amp; friends<\/p>/);
    assert.match(result.css, /\.fixture\[data-v-/);
    await assert.rejects(() => globalThis.__sheidanRender('missing', '{}'), /unknown view/);
  });

  it('rejects non-.vue entries', async () => {
    const out = await mkdtemp(path.join(tmpdir(), 'sheidan-vue-ssr-'));
    await assert.rejects(
      () => runVueSsrBuild({ entry: path.join(dir, 'testdata/note.ts'), out }),
      /must be a \.vue file/,
    );
  });
});
