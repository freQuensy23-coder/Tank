import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const source = new URL('../../vendor/openma/', import.meta.url);
const root = fileURLToPath(source);
const workspacePackages = new Map();
for (const group of ['packages', 'apps']) for (const name of readdirSync(join(root, group))) {
  const manifest = join(root, group, name, 'package.json');
  if (existsSync(manifest)) { const json = JSON.parse(readFileSync(manifest, 'utf8')); workspacePackages.set(json.name, { dir: join(root, group, name), json }); }
}
const stubs = {
  '@boxlite-ai/boxlite': 'export class SimpleBox {}',
  '@earendil-works/pi-ai': 'export const getSupportedThinkingLevels = () => [];',
  '@earendil-works/pi-ai/providers/all': 'export const builtinProviders = {};',
  '@modelcontextprotocol/client': 'export class Client {} export class StreamableHTTPClientTransport {} export class SSEClientTransport {}',
  '@openma/common/protocol/managed': "export const sessionInputIdentityPrefix = 'session-input:';",
  '@ai-sdk/anthropic': 'export const anthropic = { tools: {} };',
  ai: `const refuse = () => { throw new Error('No model call expected'); };
    export const tool = value => value, dynamicTool = value => value, jsonSchema = value => value;
    export const generateText = refuse, streamText = refuse, stepCountIs = refuse, wrapLanguageModel = refuse;`,
  zod: 'const schema = new Proxy(() => schema, { get: () => schema }); export const z = schema;',
  nanoid: "import { randomBytes } from 'node:crypto'; export const nanoid = (size = 21) => randomBytes(size).toString('hex').slice(0, size); export const customAlphabet = () => nanoid;",
  croner: 'export class Cron {}',
  standardwebhooks: 'export class Webhook {}',
  fflate: 'export const zipSync = () => new Uint8Array();',
  effect: `const policy = new Proxy(() => policy, { get: () => policy });
    export const Schedule = policy, Duration = policy, Fiber = policy;
    export const Exit = { isSuccess: exit => exit.ok };
    export const Option = { isSome: option => option.some };
    export const Cause = { failureOption: cause => ({ some: true, value: cause }), squash: cause => cause };
    export const Data = { TaggedError: tag => class extends Error { constructor(fields) { super(tag); Object.assign(this, fields); this._tag = tag; } } };
    export const Effect = {
      tryPromise: ({ try: run, catch: translate }) => async () => {
        try { return { ok: true, value: await run() }; } catch (error) { return { ok: false, cause: translate(error) }; }
      },
      retry: program => program,
      runPromiseExit: program => program(),
    };`,
};
registerHooks({resolve(specifier, context, nextResolve) {
  if (Object.hasOwn(stubs, specifier)) return {url: 'data:text/javascript,' + encodeURIComponent(stubs[specifier]), shortCircuit: true};
  if (specifier.startsWith('@open-managed-agents/')) {
    const name = specifier.split('/').slice(0, 2).join('/'), found = workspacePackages.get(name);
    let target = found?.json.exports?.['.' + specifier.slice(name.length)];
    while (target && typeof target === 'object') target = target.import ?? target.default ?? target.types;
    if (target) return {url: pathToFileURL(join(found.dir, target)).href, shortCircuit: true};
  }
  return nextResolve(specifier, context);
}});

export const load = path => import(new URL(path, source));

export function sqlite(db) {
  const run = (text, params) => {
    const statement = db.prepare(text);
    if (statement.columns().length) { const results = statement.all(...params); return {results, success: true, meta: {changes: results.length}}; }
    const result = statement.run(...params);
    return {results: [], success: true, meta: {changes: Number(result.changes), last_row_id: Number(result.lastInsertRowid)}};
  };
  const prepared = (text, params = []) => ({
    text, params,
    bind: (...values) => prepared(text, values.map(value => value === undefined ? null : value)),
    run: async () => run(text, params),
    first: async () => run(text, params).results[0] ?? null,
    all: async () => ({results: run(text, params).results}),
  });
  return {
    prepare: text => prepared(text),
    exec: async text => { db.exec(text); },
    batch: async statements => {
      db.exec('BEGIN');
      try { const results = statements.map(statement => run(statement.text, statement.params)); db.exec('COMMIT'); return results; }
      catch (error) { db.exec('ROLLBACK'); throw error; }
    },
  };
}
