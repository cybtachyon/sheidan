import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import * as esbuild from 'esbuild';
import { sheidanSplitPlugin, getPluginDescriptors } from './plugin.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));

function buildWithPlugin(target) {
  const dir = mkdtempSync(path.join(tmpdir(), 'sheidan-build-'));
  const entry = path.join(dir, 'note.ts');
  writeFileSync(entry, readFileSync(path.join(here, 'testdata', 'note.ts'), 'utf8'));
  const outfile = path.join(dir, `out-${target}.js`);
  const plugin = sheidanSplitPlugin({ target, pluginId: 'notes' });
  return esbuild.build({
    entryPoints: [entry],
    outfile,
    bundle: true,
    format: 'esm',
    platform: target === 'client' ? 'browser' : 'node',
    target: 'es2022',
    external: ['@sheidan/core'],
    logLevel: 'silent',
    plugins: [plugin],
  }).then(() => ({ code: readFileSync(outfile, 'utf8'), plugin }));
}

describe('sheidanSplitPlugin via esbuild', () => {
  it('client bundle drops @server/server: bodies and stubs server: as RPC', async () => {
    const { code, plugin } = await buildWithPlugin('client');
    assert.ok(!code.includes('rawInternalMemo'));
    assert.ok(!code.includes('auditLog.record'));
    assert.match(code, /__sheidanRpc\("notes\.Note\.rename"/);
    assert.match(code, /__sheidanTrackMutation/);
    assert.equal(getPluginDescriptors(plugin).size, 1);
    assert.equal([...getPluginDescriptors(plugin).values()][0].components[0].name, 'Note');
  });

  it('server bundle drops client: bodies and @client initializers', async () => {
    const { code } = await buildWithPlugin('server');
    assert.match(code, /rawInternalMemo/);
    assert.match(code, /auditLog\.record/);
    assert.ok(!code.includes('this.isEditing = false'));
    assert.ok(!code.includes('__sheidanRpc'));
  });

  it('fails the build on unsupported constructs', async () => {
    const dir = mkdtempSync(path.join(tmpdir(), 'sheidan-build-'));
    const entry = path.join(dir, 'bad.ts');
    writeFileSync(entry, readFileSync(path.join(here, 'testdata', 'errors', 'nested-labeled.ts'), 'utf8'));
    await assert.rejects(
      esbuild.build({
        entryPoints: [entry],
        outfile: path.join(dir, 'out.js'),
        bundle: true,
        format: 'esm',
        external: ['@sheidan/core'],
        logLevel: 'silent',
        plugins: [sheidanSplitPlugin({ target: 'client' })],
      }),
      /only supported directly inside a @Component method/,
    );
  });
});
