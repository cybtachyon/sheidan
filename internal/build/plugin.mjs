// esbuild plugin that splits Sheidan component sources for one
// target ("client" or "server"). Invoke via the esbuild Node CLI /
// JS API (never the Go API), e.g. through build.mjs:
//
//   import { sheidanSplitPlugin } from './plugin.mjs';
//   await esbuild.build({ entryPoints: [...], plugins: [sheidanSplitPlugin({ target: 'client', pluginId: 'notes' })] });
//
// .ts/.tsx files are transformed in place via onLoad. A .vue file
// contributes only its transformed <script> block (loader ts/tsx)
// when includeVue is set (the default); template/style
// compilation is owned by vue.mjs (TASK-010), which composes
// downstream with includeVue: false. The
// descriptor produced for every loaded file is recorded in a side
// table keyed by the plugin object (esbuild validates plugin object
// keys, so extra properties are not allowed) and read back with
// getPluginDescriptors(), so build.mjs can write descriptor.json
// after the build.
//
// Transform errors surface as esbuild build errors with the source
// location, not as silently emitted wrong code.

import { readFile } from 'node:fs/promises';
import { transformSource, SheidanTransformError } from './transform.mjs';

const descriptorStores = new WeakMap();

// getPluginDescriptors returns the Map<path, descriptor> recorded
// by a plugin from sheidanSplitPlugin during its builds.
export function getPluginDescriptors(plugin) {
  return descriptorStores.get(plugin) ?? new Map();
}

export function sheidanSplitPlugin(options = {}) {
  const { target, pluginId, includeVue = true } = options;
  if (target !== 'client' && target !== 'server') {
    throw new Error(`sheidanSplitPlugin: target must be "client" or "server", got ${JSON.stringify(target)}`);
  }
  const descriptors = new Map();
  const plugin = {
    name: `sheidan-split-${target}`,
    setup(build) {
      // When a sheidanVuePlugin (TASK-010) owns .vue compilation,
      // the split plugin must not also claim those files.
      build.onLoad({ filter: includeVue ? /\.(ts|tsx|vue)$/ : /\.(ts|tsx)$/ }, async (args) => {
        let source;
        try {
          source = await readFile(args.path, 'utf8');
        } catch (err) {
          return { errors: [{ text: `sheidan: cannot read ${args.path}: ${err.message}`, location: { file: args.path } }] };
        }
        try {
          const { code, descriptor } = transformSource(source, {
            target,
            fileName: args.path,
            pluginId,
            vueScriptOnly: args.path.toLowerCase().endsWith('.vue'),
          });
          descriptors.set(args.path, descriptor);
          const loader = args.path.toLowerCase().endsWith('.tsx') || args.path.toLowerCase().endsWith('.vue')
            ? 'tsx'
            : 'ts';
          return { contents: code, loader };
        } catch (err) {
          if (err instanceof SheidanTransformError) {
            return {
              errors: [{
                text: `sheidan: ${err.message}`,
                location: err.line !== undefined
                  ? { file: err.file ?? args.path, line: err.line, column: err.column }
                  : { file: err.file ?? args.path },
              }],
            };
          }
          return { errors: [{ text: `sheidan: ${err.message}`, location: { file: args.path } }] };
        }
      });
    },
  };
  descriptorStores.set(plugin, descriptors);
  return plugin;
}

export default sheidanSplitPlugin;
