import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { compileVueSfc } from './vue.mjs';

const dir = path.dirname(fileURLToPath(import.meta.url));

async function fixture() {
  return readFile(path.join(dir, 'testdata/vue/fixture.vue'), 'utf8');
}

describe('compileVueSfc', () => {
  it('compiles template, scoped style, and script setup into one module', async () => {
    const result = compileVueSfc(await fixture(), {
      target: 'server', fileName: 'fixture.vue', pluginId: 'fixture', viewName: 'fixture',
    });
    assert.match(result.code, /export function render/);
    assert.match(result.code, /_renderList\(\$setup\.entities/);
    assert.match(result.code, /__sheidanViewName = "fixture"/);
    assert.match(result.code, /export default \{ \.\.\.__sheidanComponent, render \}/);
    assert.doesNotMatch(result.code, /\bas Record</, 'TypeScript syntax must be stripped');
    assert.match(result.css, /\.fixture\[data-v-[0-9a-f]+\] \{/);
    assert.equal(result.viewName, 'fixture');
  });

  it('produces the same component shape for client and server', async () => {
    const source = await fixture();
    const server = compileVueSfc(source, { target: 'server', fileName: 'fixture.vue' });
    const client = compileVueSfc(source, { target: 'client', fileName: 'fixture.vue' });
    assert.equal(server.css, client.css);
    assert.match(client.code, /export function render/);
  });

  it('rejects plain script blocks, missing templates, and preprocessed styles', async () => {
    const plainScript = `<template><p/></template><script>export default {}</script>`;
    assert.throws(() => compileVueSfc(plainScript, { target: 'server', fileName: 'x.vue' }), /<script setup>/);

    const noTemplate = `<script setup lang="ts">const x = 1;</script>`;
    assert.throws(() => compileVueSfc(noTemplate, { target: 'server', fileName: 'x.vue' }), /missing <template>/);

    const scss = `<template><p/></template><script setup lang="ts">const x = 1;</script><style lang="scss">.a {}</style>`;
    assert.throws(() => compileVueSfc(scss, { target: 'server', fileName: 'x.vue' }), /not supported/);
  });

  it('rejects an invalid target', async () => {
    const source = await fixture();
    assert.throws(
      () => compileVueSfc(source, { target: 'browser', fileName: 'fixture.vue' }),
      /target must be/,
    );
  });
});
