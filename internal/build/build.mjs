// Node-side build driver for `sheidan build` (TASK-007).
//
//   node build.mjs --entry <file.ts|file.tsx|file.vue> [--plugin <id>] --out <dir>
//
// Runs two esbuild builds with sheidanSplitPlugin — one client
// (browser, ESM) and one server (node, ESM) — writing
//   <out>/client.js
//   <out>/server.js
//   <out>/descriptor.json
// The descriptors recorded during the two passes must agree;
// a disagreement fails the build. This is the only place esbuild
// is invoked, and it is invoked from Node, never from Go.
//
// Prerequisite: pnpm install --dir <this directory> (see package.json).

import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import * as esbuild from 'esbuild';
import { sheidanSplitPlugin, getPluginDescriptors } from './plugin.mjs';

function parseArgs(argv) {
  const opts = { entry: null, plugin: null, out: null };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    const next = () => argv[++i];
    if (flag === '--entry') opts.entry = next();
    else if (flag === '--plugin') opts.plugin = next();
    else if (flag === '--out') opts.out = next();
    else if (flag === '--help' || flag === '-h') {
      console.log('Usage: node build.mjs --entry <file> [--plugin <id>] --out <dir>');
      process.exit(0);
    } else {
      throw new Error(`unknown argument: ${flag}`);
    }
  }
  if (!opts.entry) throw new Error('--entry is required');
  if (!opts.out) throw new Error('--out is required');
  return opts;
}

export async function runBuild(opts) {
  const entry = path.resolve(opts.entry);
  await mkdir(opts.out, { recursive: true });
  const passes = [
    { target: 'client', platform: 'browser', outfile: path.join(opts.out, 'client.js') },
    { target: 'server', platform: 'node', outfile: path.join(opts.out, 'server.js') },
  ];
  const descriptorsByPass = [];
  for (const pass of passes) {
    const plugin = sheidanSplitPlugin({ target: pass.target, pluginId: opts.plugin ?? undefined });
    await esbuild.build({
      entryPoints: [entry],
      outfile: pass.outfile,
      bundle: true,
      format: 'esm',
      platform: pass.platform,
      target: 'es2022',
      // @sheidan/core is the workspace package from TASK-008; it is
      // supplied at runtime rather than bundled here.
      external: ['@sheidan/core'],
      logLevel: 'silent',
      plugins: [plugin],
    });
    descriptorsByPass.push(getPluginDescriptors(plugin));
  }
  // Merge by entry path; the two passes describe the same sources
  // and must produce identical descriptors.
  const merged = new Map();
  for (const byPath of descriptorsByPass) {
    for (const [filePath, descriptor] of byPath) {
      if (merged.has(filePath)) {
        if (JSON.stringify(merged.get(filePath)) !== JSON.stringify(descriptor)) {
          throw new Error(`descriptor for ${filePath} differs between client and server passes`);
        }
      } else {
        merged.set(filePath, descriptor);
      }
    }
  }
  const descriptor = { version: 1 };
  if (opts.plugin) descriptor.plugin = opts.plugin;
  const components = [];
  for (const d of merged.values()) components.push(...d.components);
  descriptor.components = components;
  await writeFile(path.join(opts.out, 'descriptor.json'), JSON.stringify(descriptor, null, 2) + '\n', 'utf8');
  return { descriptor, outDir: opts.out };
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  try {
    const opts = parseArgs(process.argv.slice(2));
    const { outDir } = await runBuild(opts);
    console.log(`sheidan build: wrote client.js, server.js, descriptor.json to ${outDir}`);
  } catch (err) {
    console.error(`sheidan build: ${err.message}`);
    process.exit(1);
  }
}
