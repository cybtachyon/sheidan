// AST splitting transform for Sheidan components.
//
// Parses TypeScript with the TypeScript compiler API (never regex over
// TS constructs) and rewrites one source file for a single target:
// "client" or "server". Decorators are stripped from kept
// declarations; the metadata they carried is returned as a
// machine-readable descriptor consumed by @sheidan/core (TASK-008)
// and the Vue SSR host (TASK-010).
//
// Semantics (docs/architecture.md, TASK-007):
//   @sync    kept on both targets; SSR-hydrated and delta-synced.
//   @server  removed from the client bundle; kept on the server.
//   @client  kept on the client; replaced by a bare declaration
//            (no initializer) on the server, i.e. stubbed for SSR.
//   synced:  kept on both; on the client the block is wrapped in
//            __sheidanTrackMutation / __sheidanRollbackMutation so a
//            failed optimistic update can roll back by mutation ID.
//   server:  kept on the server (calls registered Go accelerators /
//            host APIs); on the client replaced by an
//            __sheidanRpc(subject, args) stub.
//   client:  kept on the client; replaced by a comment on the server.
//
// Helpers are imported from '@sheidan/core' only when the transform
// actually emits them, and only names not already imported by the
// source. The RPC subject for a server: block is
// "<plugin>.<Class>.<method>" when a plugin id is given, otherwise
// "<Class>.<method>".
//
// Unsupported constructs fail the transform with a located
// SheidanTransformError instead of emitting wrong code: labeled
// blocks anywhere except directly inside a @Component method body,
// labeled statements whose body is not a block, visibility
// decorators on unexported fields (private/protected, #private, or
// leading-underscore names), duplicate visibility decorators,
// @sync without a type annotation, decorated fields without an
// initializer, persist:true on @client, and @Component on a
// non-exported class.

import ts from 'typescript';

export const BLOCK_KINDS = ['synced', 'server', 'client'];
export const VISIBILITIES = ['sync', 'server', 'client'];

const HELPER_ORDER = ['__sheidanTrackMutation', '__sheidanRollbackMutation', '__sheidanRpc'];

export class SheidanTransformError extends Error {
  constructor(message, location = {}) {
    super(message);
    this.name = 'SheidanTransformError';
    if (location.file !== undefined) this.file = location.file;
    if (location.line !== undefined) this.line = location.line;
    if (location.column !== undefined) this.column = location.column;
  }

  toString() {
    if (this.line !== undefined) {
      const where = this.file ? `${this.file}:${this.line}:${this.column}` : `${this.line}:${this.column}`;
      return `${where}: sheidan: ${this.message}`;
    }
    return `sheidan: ${this.message}`;
  }
}

function failAt(sourceFile, position, message) {
  const lc = ts.getLineAndCharacterOfPosition(sourceFile, position);
  throw new SheidanTransformError(message, {
    file: sourceFile.fileName,
    line: lc.line + 1,
    column: lc.character + 1,
  });
}

function fail(message) {
  throw new SheidanTransformError(message);
}

// rpcSubject returns the NATS subject a client-side server: stub
// calls, and that the descriptor records for server blocks.
export function rpcSubject(className, methodName, pluginId) {
  return pluginId ? `${pluginId}.${className}.${methodName}` : `${className}.${methodName}`;
}

function scriptKindFor(fileName) {
  const lower = fileName.toLowerCase();
  if (lower.endsWith('.tsx') || lower.endsWith('.vue')) return ts.ScriptKind.TSX;
  return ts.ScriptKind.TS;
}

function parseSource(source, fileName) {
  const sf = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true, scriptKindFor(fileName));
  const diagnostics = sf.parseDiagnostics ?? [];
  if (diagnostics.length > 0) {
    const d = diagnostics[0];
    const lc = ts.getLineAndCharacterOfPosition(sf, d.start ?? 0);
    throw new SheidanTransformError(`parse error: ${ts.flattenDiagnosticMessageText(d.messageText, ' ')}`, {
      file: fileName,
      line: lc.line + 1,
      column: lc.character + 1,
    });
  }
  return sf;
}

function sliceText(sf, node) {
  return sf.text.slice(node.getStart(sf), node.getEnd());
}

function hasModifier(node, kind) {
  return (ts.getModifiers(node) ?? []).some((m) => m.kind === kind);
}

function decoratorName(decorator) {
  const expr = decorator.expression;
  if (ts.isIdentifier(expr)) return expr.text;
  if (ts.isCallExpression(expr) && ts.isIdentifier(expr.expression)) return expr.expression.text;
  return null;
}

function visibilityOf(name) {
  if (name === null) return null;
  const lower = name.toLowerCase();
  return VISIBILITIES.includes(lower) ? lower : null;
}

// parseDecoratorOptions reads an object-literal decorator argument,
// e.g. @sync({ persist: true }). Only `persist` (boolean) and
// `schemaVersion` (numeric) are interpreted; other properties are
// ignored so runtime-only options stay harmless.
function parseDecoratorOptions(sf, decorator, what) {
  if (!ts.isCallExpression(decorator.expression)) return {};
  const args = decorator.expression.arguments;
  if (args.length === 0) return {};
  if (args.length > 1) failAt(sf, decorator.getStart(sf), `${what} takes at most one options object`);
  const arg = args[0];
  if (!ts.isObjectLiteralExpression(arg)) {
    failAt(sf, arg.getStart(sf), `${what} options must be an object literal`);
  }
  const options = {};
  for (const prop of arg.properties) {
    if (!ts.isPropertyAssignment(prop) || !ts.isIdentifier(prop.name) && !ts.isStringLiteral(prop.name)) continue;
    const key = prop.name.text;
    if (key === 'persist') {
      if (prop.initializer.kind === ts.SyntaxKind.TrueKeyword) options.persist = true;
      else if (prop.initializer.kind === ts.SyntaxKind.FalseKeyword) options.persist = false;
      else failAt(sf, prop.initializer.getStart(sf), `${what} persist must be true or false`);
    } else if (key === 'schemaVersion') {
      if (!ts.isNumericLiteral(prop.initializer)) {
        failAt(sf, prop.initializer.getStart(sf), `${what} schemaVersion must be a numeric literal`);
      }
      const value = Number(prop.initializer.text);
      if (!Number.isInteger(value) || value < 1) {
        failAt(sf, prop.initializer.getStart(sf), `${what} schemaVersion must be an integer >= 1`);
      }
      options.schemaVersion = value;
    }
  }
  return options;
}

// removalEnd extends a removed range to swallow same-line trailing
// whitespace and, when the removed node occupied its own line, the
// newline, so removals do not leave orphaned blank lines.
function removalEnd(source, end) {
  let i = end;
  while (i < source.length && (source[i] === ' ' || source[i] === '\t')) i++;
  if (source[i] === '\r' && source[i + 1] === '\n') return i + 2;
  if (source[i] === '\n') return i + 1;
  return i;
}

function removeEdit(source, node) {
  return { start: node.getStart(), end: removalEnd(source, node.getEnd()), replacement: '' };
}

function collectExistingCoreImports(sf) {
  const names = new Set();
  for (const stmt of sf.statements) {
    if (!ts.isImportDeclaration(stmt) || !ts.isStringLiteral(stmt.moduleSpecifier)) continue;
    if (stmt.moduleSpecifier.text !== '@sheidan/core' || !stmt.importClause?.namedBindings) continue;
    const bindings = stmt.importClause.namedBindings;
    if (ts.isNamedImports(bindings)) {
      for (const el of bindings.elements) names.add(el.name.text);
    }
  }
  return names;
}

function transformScript(source, options) {
  const { target, fileName, pluginId } = options;
  const sf = parseSource(source, fileName);
  const edits = [];
  const components = [];
  const helpersNeeded = new Set();
  const allowedLabeled = new Set();

  const processField = (node, component, className) => {
    const decorators = ts.getDecorators(node) ?? [];
    const visibilityDecorators = decorators.filter((d) => visibilityOf(decoratorName(d)) !== null);
    if (visibilityDecorators.length === 0) return;
    if (visibilityDecorators.length > 1) {
      failAt(sf, node.getStart(sf), `field in @Component ${className} has multiple visibility decorators`);
    }
    const decorator = visibilityDecorators[0];
    const visibility = visibilityOf(decoratorName(decorator));
    if (ts.isPrivateIdentifier(node.name)) {
      failAt(sf, node.getStart(sf), `@${visibility} on #private field is not supported: fields must be exported`);
    }
    if (!ts.isIdentifier(node.name)) {
      failAt(sf, node.getStart(sf), `@${visibility} field in @Component ${className} must have a plain identifier name`);
    }
    const fieldName = node.name.text;
    if (fieldName.startsWith('_') || hasModifier(node, ts.SyntaxKind.PrivateKeyword) || hasModifier(node, ts.SyntaxKind.ProtectedKeyword)) {
      failAt(sf, node.getStart(sf), `@${visibility} on unexported field ${className}.${fieldName} is not supported`);
    }
    if (!node.initializer) {
      failAt(sf, node.getStart(sf), `@${visibility} field ${className}.${fieldName} requires an initializer`);
    }
    if (visibility === 'sync' && !node.type) {
      failAt(sf, node.getStart(sf), `@sync field ${className}.${fieldName} requires a type annotation`);
    }
    const opts = parseDecoratorOptions(sf, decorator, `@${visibility} field ${className}.${fieldName}`);
    const persist = opts.persist === true;
    if (visibility === 'client' && persist) {
      failAt(sf, node.getStart(sf), `@client field ${className}.${fieldName} cannot be persistable`);
    }
    component.fields.push({
      name: fieldName,
      type: node.type ? sliceText(sf, node.type) : '',
      visibility,
      persist: visibility === 'client' ? false : persist,
    });

    if (target === 'client') {
      if (visibility === 'server') {
        edits.push(removeEdit(source, node));
      } else {
        edits.push(removeEdit(source, decorator));
      }
    } else {
      if (visibility === 'client') {
        const stub = node.type ? `${fieldName}: ${sliceText(sf, node.type)};` : `${fieldName};`;
        edits.push({ start: node.getStart(sf), end: node.getEnd(), replacement: stub });
      } else {
        edits.push(removeEdit(source, decorator));
      }
    }
  };

  const processMethod = (node, component, className) => {
    const methodName = ts.isIdentifier(node.name) || ts.isStringLiteral(node.name) ? node.name.text : node.name.getText(sf);
    const descriptorMethod = { name: methodName, async: hasModifier(node, ts.SyntaxKind.AsyncKeyword), blocks: [] };
    component.methods.push(descriptorMethod);
    if (!node.body) return;

    const directLabeled = [];
    for (const stmt of node.body.statements) {
      if (!ts.isLabeledStatement(stmt)) continue;
      const label = stmt.label.text;
      if (!BLOCK_KINDS.includes(label)) continue;
      if (!ts.isBlock(stmt.statement)) {
        failAt(sf, stmt.getStart(sf), `labeled block '${label}:' in ${className}.${methodName} must be a block`);
      }
      directLabeled.push(stmt);
      allowedLabeled.add(stmt);
      const block = { kind: label, line: ts.getLineAndCharacterOfPosition(sf, stmt.getStart(sf)).line + 1 };
      if (label === 'server') block.subject = rpcSubject(className, methodName, pluginId);
      descriptorMethod.blocks.push(block);
    }

    for (const stmt of directLabeled) {
      const label = stmt.label.text;
      const block = stmt.statement;
      if (target === 'client') {
        if (label === 'synced') {
          helpersNeeded.add('__sheidanTrackMutation');
          helpersNeeded.add('__sheidanRollbackMutation');
          let replacement = `const __sheidanMutation = __sheidanTrackMutation(${JSON.stringify(`${className}.${methodName}`)});`;
          if (block.statements.length > 0) {
            const inner = source.slice(block.statements[0].getStart(sf), block.statements[block.statements.length - 1].getEnd());
            replacement += `\ntry {\n${inner}\n} catch (__sheidanErr) { __sheidanRollbackMutation(__sheidanMutation); throw __sheidanErr; }`;
          }
          edits.push({ start: stmt.getStart(sf), end: stmt.getEnd(), replacement });
        } else if (label === 'server') {
          helpersNeeded.add('__sheidanRpc');
          const args = node.parameters.map((p) => p.name.getText(sf)).join(', ');
          const call = `__sheidanRpc(${JSON.stringify(rpcSubject(className, methodName, pluginId))}, [${args}]);`;
          edits.push({ start: stmt.getStart(sf), end: stmt.getEnd(), replacement: descriptorMethod.async ? `await ${call}` : call });
        }
        // client: blocks are kept verbatim on the client.
      } else if (label === 'client') {
        edits.push({
          start: stmt.getStart(sf),
          end: stmt.getEnd(),
          replacement: '/* sheidan: client: block stripped from server bundle */',
        });
      }
      // synced: and server: blocks are kept verbatim on the server.
    }
  };

  for (const stmt of sf.statements) {
    if (!ts.isClassDeclaration(stmt)) continue;
    const decorators = ts.getDecorators(stmt) ?? [];
    const componentDecorator = decorators.find((d) => decoratorName(d)?.toLowerCase() === 'component');
    if (!componentDecorator) continue;
    if (!hasModifier(stmt, ts.SyntaxKind.ExportKeyword)) {
      failAt(sf, stmt.getStart(sf), '@Component class must be exported');
    }
    if (!stmt.name) {
      failAt(sf, stmt.getStart(sf), '@Component class must have a name');
    }
    const className = stmt.name.text;
    const opts = parseDecoratorOptions(sf, componentDecorator, `@Component ${className}`);
    const component = {
      name: className,
      schemaVersion: opts.schemaVersion ?? 1,
      fields: [],
      methods: [],
    };
    components.push(component);
    edits.push(removeEdit(source, componentDecorator));
    for (const member of stmt.members) {
      if (ts.isPropertyDeclaration(member)) processField(member, component, className);
      else if (ts.isMethodDeclaration(member)) processMethod(member, component, className);
    }
  }

  // Any remaining kind label is nested inside a function, an
  // if/try/block, or a non-component method: emitting it would
  // produce wrong code, so fail instead.
  const visit = (node) => {
    if (ts.isLabeledStatement(node) && BLOCK_KINDS.includes(node.label.text) && !allowedLabeled.has(node)) {
      failAt(sf, node.getStart(sf), `labeled block '${node.label.text}:' is only supported directly inside a @Component method body`);
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);

  if (target === 'client' && helpersNeeded.size > 0) {
    const existing = collectExistingCoreImports(sf);
    const missing = HELPER_ORDER.filter((h) => helpersNeeded.has(h) && !existing.has(h));
    if (missing.length > 0) {
      edits.push({ start: 0, end: 0, replacement: `import { ${missing.join(', ')} } from '@sheidan/core';\n` });
    }
  }

  edits.sort((a, b) => b.start - a.start || b.end - a.end);
  let code = source;
  let lastStart = Infinity;
  for (const edit of edits) {
    if (edit.end > lastStart) fail(`internal: overlapping edits in ${fileName}`);
    code = code.slice(0, edit.start) + edit.replacement + code.slice(edit.end);
    lastStart = edit.start;
  }
  return { code, components };
}

function scriptLang(attrs) {
  for (const token of attrs.trim().split(/\s+/)) {
    if (token.startsWith('lang=')) {
      return token.slice('lang='.length).replace(/^['"]|['"]$/g, '');
    }
  }
  return null;
}

// findScriptTag locates a <script ...> opening tag at or after
// `from`, returning { start, contentStart, attrs } or null.
function findScriptTag(source, from) {
  const lower = source.toLowerCase();
  let idx = lower.indexOf('<script', from);
  while (idx !== -1) {
    const next = source[idx + '<script'.length];
    if (next === undefined || next === '>' || next === '/' || /\s/.test(next)) {
      const close = source.indexOf('>', idx);
      if (close === -1) return null;
      return { start: idx, contentStart: close + 1, attrs: source.slice(idx + '<script'.length, close) };
    }
    idx = lower.indexOf('<script', idx + 1);
  }
  return null;
}

function transformVue(source, options) {
  const first = findScriptTag(source, 0);
  if (!first) {
    return { code: source, descriptor: descriptorFor([], options.pluginId) };
  }
  if (findScriptTag(source, first.contentStart)) {
    fail('multiple <script> blocks in a Vue file are not supported');
  }
  const lang = scriptLang(first.attrs);
  if (lang !== null && !['ts', 'tsx'].includes(lang.toLowerCase())) {
    fail(`<script lang="${lang}"> is not supported; only ts/tsx script blocks can be split`);
  }
  const lower = source.toLowerCase();
  const endIdx = lower.indexOf('</script>', first.contentStart);
  if (endIdx === -1) fail('unterminated <script> block in Vue file');
  const scriptSource = source.slice(first.contentStart, endIdx);
  const lineOffset = source.slice(0, first.contentStart).split('\n').length - 1;
  let result;
  try {
    result = transformScript(scriptSource, {
      target: options.target,
      fileName: options.fileName.replace(/\.vue$/i, '.tsx'),
      pluginId: options.pluginId,
    });
  } catch (err) {
    if (err instanceof SheidanTransformError && err.line !== undefined) {
      err.line += lineOffset;
      err.file = options.fileName;
    }
    throw err;
  }
  const code = options.vueScriptOnly ? result.code : source.slice(0, first.contentStart) + result.code + source.slice(endIdx);
  return { code, descriptor: descriptorFor(result.components, options.pluginId) };
}

function descriptorFor(components, pluginId) {
  const descriptor = { version: 1 };
  if (pluginId) descriptor.plugin = pluginId;
  descriptor.components = components;
  return descriptor;
}

// transformSource splits one TS/TSX/Vue source for target and
// returns { code, descriptor }. Options: { target, fileName,
// pluginId, vueScriptOnly }. vueScriptOnly returns only the
// transformed <script> contents for .vue inputs (used by the
// esbuild plugin; transformSource otherwise preserves the SFC).
export function transformSource(source, options = {}) {
  const { target, fileName = 'input.ts', pluginId } = options;
  if (target !== 'client' && target !== 'server') {
    fail(`target must be "client" or "server", got ${JSON.stringify(target)}`);
  }
  if (pluginId !== undefined && (typeof pluginId !== 'string' || pluginId.length === 0 || /\s/.test(pluginId))) {
    fail('pluginId must be a non-empty string without whitespace');
  }
  if (/\.vue$/i.test(fileName)) return transformVue(source, options);
  const result = transformScript(source, { target, fileName, pluginId });
  return { code: result.code, descriptor: descriptorFor(result.components, pluginId) };
}
