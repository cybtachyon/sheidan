// Vue SSR bundle driver for `sheidan build` (TASK-010).
//
//   node vue-ssr.mjs --entry <file.vue> [--plugin <id>] [--view <name>] --out <dir>
//
// Compiles one <script setup> .vue view into three artifacts:
//   <out>/server.js       IIFE bundle for the Sobek pool: embeds
//                         Vue, @vue/server-renderer, Pinia and
//                         @sheidan/core, registers the view, and
//                         exposes globalThis.__sheidanRender(view,
//                         stateJson) -> Promise<{ html, css }>.
//                         The Go render package loads it into a
//                         fresh sdk.Pool runtime per checkout.
//   <out>/client.js       ESM browser bundle exporting mount(),
//                         which hydrates from the embedded SSR
//                         payload and registers interest deltas.
//   <out>/descriptor.json TASK-007 descriptors for the view's
//                         <script setup> block and any .ts imports.
//
// vue and pinia are aliased to single realpath-resolved copies
// under this directory's node_modules. Without that, @sheidan/core
// (bundled from packages/core/src) would resolve its own copies
// of vue/pinia from packages/core/node_modules and the Pinia
// instance created by the entry would not be the one the store
// reads. Prerequisite: pnpm install --dir <this directory>.

import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { existsSync, realpathSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import * as esbuild from 'esbuild';
import { sheidanSplitPlugin, getPluginDescriptors } from './plugin.mjs';
import { sheidanVuePlugin, getVuePluginDescriptors } from './vue.mjs';

const buildDir = path.dirname(fileURLToPath(import.meta.url));

function parseArgs(argv) {
  const opts = { entry: null, plugin: null, view: null, out: null };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    const next = () => argv[++i];
    if (flag === '--entry') opts.entry = next();
    else if (flag === '--plugin') opts.plugin = next();
    else if (flag === '--view') opts.view = next();
    else if (flag === '--out') opts.out = next();
    else if (flag === '--help' || flag === '-h') {
      console.log('Usage: node vue-ssr.mjs --entry <file.vue> [--plugin <id>] [--view <name>] --out <dir>');
      process.exit(0);
    } else {
      throw new Error(`unknown argument: ${flag}`);
    }
  }
  if (!opts.entry) throw new Error('--entry is required');
  if (!opts.out) throw new Error('--out is required');
  return opts;
}

function singleCopyAliases() {
  const resolve = (pkg, rel) => {
    const dir = path.join(buildDir, 'node_modules', pkg);
    if (!existsSync(dir)) {
      throw new Error(`vue-ssr: Node dependencies are not installed in ${buildDir}: run \`pnpm install --dir ${buildDir}\` first`);
    }
    const file = path.join(realpathSync(dir), rel);
    if (!existsSync(file)) {
      throw new Error(`vue-ssr: expected ${rel} under ${dir} but it is missing`);
    }
    return file;
  };
  const coreEntry = path.resolve(buildDir, '..', '..', 'packages', 'core', 'src', 'index.ts');
  if (!existsSync(coreEntry)) {
    throw new Error(`vue-ssr: @sheidan/core source not found at ${coreEntry}`);
  }
  return {
    vue: resolve('vue', 'dist/vue.runtime.esm-bundler.js'),
    pinia: resolve('pinia', 'dist/pinia.js'),
    '@vue/server-renderer': resolve('@vue/server-renderer', 'dist/server-renderer.esm-bundler.js'),
    '@sheidan/core': coreEntry,
  };
}

function serverEntrySource(entryPath) {
  return `import { createSSRApp } from 'vue';
import { renderToString } from '@vue/server-renderer';
import { createPinia, setActivePinia } from 'pinia';
import { useSheidanStore } from '@sheidan/core';
import View, { __sheidanCss, __sheidanViewName } from ${JSON.stringify(entryPath)};

globalThis.__sheidanViews = globalThis.__sheidanViews || {};
globalThis.__sheidanViews[__sheidanViewName] = { component: View, css: __sheidanCss };

globalThis.__sheidanRender = async (view, stateJson) => {
  const registered = globalThis.__sheidanViews[view];
  if (!registered) throw new Error('sheidan: unknown view ' + JSON.stringify(view));
  const app = createSSRApp(registered.component);
  const pinia = createPinia();
  app.use(pinia);
  setActivePinia(pinia);
  const store = useSheidanStore();
  store.hydrate(JSON.parse(stateJson));
  const html = await renderToString(app);
  return { html, css: registered.css };
};
`;
}

function clientEntrySource(entryPath, pluginId) {
  return `import { hydrateView } from '@sheidan/core';
import View, { __sheidanCss, __sheidanViewName } from ${JSON.stringify(entryPath)};

const __sheidanPlugin = ${JSON.stringify(pluginId ?? '')};

export function mount(options = {}) {
  return hydrateView({
    component: View,
    plugin: options.plugin ?? __sheidanPlugin,
    scope: options.scope ?? 'main',
    transport: options.transport,
    document: options.document,
    window: options.window,
    selector: options.selector,
    mount: options.mount,
  });
}

export { __sheidanCss, __sheidanViewName };
export default mount;
`;
}

export async function runVueSsrBuild(opts) {
  if (!opts.entry) throw new Error('vue-ssr: entry is required');
  if (!opts.out) throw new Error('vue-ssr: out is required');
  const entry = path.resolve(opts.entry);
  if (!/\.vue$/i.test(entry)) throw new Error(`vue-ssr: entry must be a .vue file, got ${entry}`);
  if (!existsSync(entry)) throw new Error(`vue-ssr: entry ${entry} does not exist`);
  const out = path.resolve(opts.out);
  await mkdir(out, { recursive: true });
  const aliases = singleCopyAliases();
  const entriesDir = await mkdtemp(path.join(tmpdir(), 'sheidan-vue-'));
  try {
    const serverEntry = path.join(entriesDir, 'server-entry.mjs');
    const clientEntry = path.join(entriesDir, 'client-entry.mjs');
    await writeFile(serverEntry, serverEntrySource(entry), 'utf8');
    await writeFile(clientEntry, clientEntrySource(entry, opts.plugin), 'utf8');

    const passes = [
      { target: 'server', format: 'iife', platform: 'neutral', entry: serverEntry, outfile: path.join(out, 'server.js') },
      { target: 'client', format: 'esm', platform: 'browser', entry: clientEntry, outfile: path.join(out, 'client.js') },
    ];
    const byTarget = new Map();
    for (const pass of passes) {
      const vuePlugin = sheidanVuePlugin({ target: pass.target, pluginId: opts.plugin ?? undefined, viewName: opts.view ?? undefined });
      const splitPlugin = sheidanSplitPlugin({ target: pass.target, pluginId: opts.plugin ?? undefined, includeVue: false });
      await esbuild.build({
        entryPoints: [pass.entry],
        outfile: pass.outfile,
        bundle: true,
        format: pass.format,
        platform: pass.platform,
        target: 'es2022',
        alias: aliases,
        define: { 'process.env.NODE_ENV': '"production"' },
        logLevel: 'silent',
        plugins: [vuePlugin, splitPlugin],
      });
      byTarget.set(pass.target, { vue: getVuePluginDescriptors(vuePlugin), split: getPluginDescriptors(splitPlugin) });
    }
    // The two passes describe the same sources and must agree.
    const merged = new Map();
    for (const [target, stores] of byTarget) {
      for (const store of [stores.vue, stores.split]) {
        for (const [filePath, descriptor] of store) {
          if (merged.has(filePath) && JSON.stringify(merged.get(filePath)) !== JSON.stringify(descriptor)) {
            throw new Error(`vue-ssr: descriptor for ${filePath} differs between client and server passes`);
          }
          merged.set(filePath, descriptor);
        }
      }
    }
    const descriptor = { version: 1 };
    if (opts.plugin) descriptor.plugin = opts.plugin;
    descriptor.components = [];
    for (const d of merged.values()) descriptor.components.push(...d.components);
    await writeFile(path.join(out, 'descriptor.json'), JSON.stringify(descriptor, null, 2) + '\n', 'utf8');
    return { descriptor, outDir: out };
  } finally {
    await rm(entriesDir, { recursive: true, force: true });
  }
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  try {
    const { outDir } = await runVueSsrBuild(parseArgs(process.argv.slice(2)));
    console.log(`sheidan vue-ssr: wrote server.js, client.js, descriptor.json to ${outDir}`);
  } catch (err) {
    console.error(`sheidan vue-ssr: ${err.message}`);
    process.exit(1);
  }
}
