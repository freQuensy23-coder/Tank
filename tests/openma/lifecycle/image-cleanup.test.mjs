const openmaSource = process.env.TANK_AUDIT_OPENMA_ROOT ? pathToFileURL(process.env.TANK_AUDIT_OPENMA_ROOT.replace(/\/?$/, '/')) : new URL('../../../vendor/openma/', import.meta.url);
import { pathToFileURL } from 'node:url';
import { registerHooks, syncBuiltinESMExports } from 'node:module';
import { existsSync } from 'node:fs';
import files, { mkdir, mkdtemp, readdir, rm, writeFile } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import assert from 'node:assert/strict';
registerHooks({resolve(specifier, context, nextResolve) {
  if (specifier === '@open-managed-agents/runtime-resource-contract') return {url: new URL('packages/runtime-resource-contract/src/index.ts', openmaSource).href, shortCircuit: true};
  return nextResolve(specifier, context);
}});
const load = path => import(new URL(path, openmaSource));
const { removeUnusedImages } = await load('packages/control-plane-node/src/lib/tank-retained/image-cleanup.ts');
const { NodeRetainedLifecycle } = await load('packages/control-plane-node/src/lib/tank-retained/node-lifecycle.ts');
const { stableDigest } = await load('packages/control-plane-node/src/lib/tank-retained/runtime-identity.ts');
const { SqlRuntimeResourceFencePort, ensureRuntimeResourceFenceSchema } = await load('packages/runtime-resource-fence-sql/src/index.ts');

const sha = value => createHash('sha256').update(value).digest('hex');
const digest = value => 'sha256:' + sha(value);
const diskName = marker => 'sha256-' + sha(digest('layer-' + marker)) + '-r536870912.ext4';
const nameOf = sessionId => 'oma-' + sha('litebox:' + sessionId).slice(0, 32);

function qcow2(backing) {
  const header = Buffer.alloc(104 + backing.length);
  header.writeUInt32BE(0x514649fb, 0); header.writeUInt32BE(3, 4); header.writeBigUInt64BE(104n, 8); header.writeUInt32BE(backing.length, 16);
  header.write(backing, 104);
  return header;
}

async function world(t) {
  const root = await mkdtemp(join(tmpdir(), 'tank-image-cleanup-')), home = join(root, 'boxlite'), rootfsPath = join(root, 'oci');
  const db = new DatabaseSync(':memory:');
  t.after(async () => { db.close(); await rm(root, {recursive: true, force: true}); });
  const prepared = (text, params = []) => ({
    bind: (...values) => prepared(text, values),
    run: async () => db.prepare(text).run(...params),
    first: async () => db.prepare(text).get(...params) ?? null,
    all: async () => ({results: db.prepare(text).all(...params)}),
  });
  const sql = {prepare: text => prepared(text), exec: async text => db.exec(text)};
  await ensureRuntimeResourceFenceSchema(sql);
  const fences = new SqlRuntimeResourceFencePort(sql), boxes = new Map(), warnings = [];
  const images = join(home, 'images', 'disk-images'), layouts = join(home, 'images', 'local');
  for (const directory of [images, layouts, join(home, 'bases'), join(rootfsPath, 'blobs', 'sha256')]) await mkdir(directory, {recursive: true});

  const manifest = JSON.stringify({schemaVersion: 2, layers: [{digest: digest('layer-v3')}]});
  const architecture = process.arch === 'x64' ? 'amd64' : process.arch;
  const index = JSON.stringify({manifests: [{digest: digest('attestation'), platform: {os: 'unknown', architecture: 'unknown'}},
    {digest: digest(manifest), platform: {os: 'linux', architecture}}]});
  for (const blob of [manifest, index]) await writeFile(join(rootfsPath, 'blobs', 'sha256', sha(blob)), blob);
  await writeFile(join(rootfsPath, 'index.json'), JSON.stringify({manifests: [{digest: digest(index)}]}));
  const bundle = sha(rootfsPath).slice(0, 8), layout = bundle + '-' + sha(manifest).slice(0, 8);

  const removeBox = async id => { boxes.delete(id); await rm(join(home, 'boxes', id), {recursive: true}); };
  const client = {
    listInfo: async () => [...boxes.values()],
    getInfo: async id => boxes.get(id) ?? null,
    remove: removeBox,
  };
  const module = {
    createBoxLiteProvider: () => ({}),
    createBoxLiteManagedRuntime: () => ({sandbox: {async reap({lease, scope}) {
      if (!boxes.has(lease.runtimeId)) return;
      assert.equal(boxes.get(lease.runtimeId).name, nameOf(scope.sessionId));
      await removeBox(lease.runtimeId);
    }}}),
  };
  const lifecycle = new NodeRetainedLifecycle({fences, providerModule: module, client, ownerId: 'node_A', leaseTtlMs: 30000});
  const state = {root, home, images, layouts, layout, bundle, boxes, warnings, fences, client, db};
  state.scope = sessionId => ({workspaceId: 'workspace_A', environmentId: 'production_A', sessionId, workId: 'tank-retained-session-v1'});
  state.box = async (id, image, {name = nameOf('session_' + id), status = 'stopped'} = {}) => {
    boxes.set(id, {id, name, state: {status, running: status === 'running'}});
    await mkdir(join(home, 'boxes', id, 'disks'), {recursive: true});
    await writeFile(join(home, 'boxes', id, 'disks', 'disk.qcow2'), qcow2(join('/app/data/boxlite/images/disk-images', diskName(image))));
  };
  state.publish = async (id, {image, schema = 2, retired = [], status = 'retained', hold = false} = {}) => {
    const scope = state.scope('session_' + id), {fence} = await fences.acquire({scope, ownerId: 'node_before', ttlMs: 30000});
    const handle = {provider: 'litebox', runtimeId: id};
    const encoded = JSON.stringify({handle, state: status, archived: status === 'archived', identity: {version: 2, image: digest('image-' + image), compatibility: {scope: digest('scope')}}, retired});
    const opaque = {scope, provider: 'litebox', runtimeId: id, fingerprint: digest('fingerprint'), state: status};
    await fences.publish({fence, outputCandidate: null, workspaceCandidate: schema === 2
      ? {id: 'retained-' + id, contentHash: stableDigest({scope, manifest: encoded}), metadata: {schema, scope: JSON.stringify(scope), manifest: encoded, provider: 'litebox', runtimeId: id, state: status}}
      : {id: 'retained-' + id, contentHash: 'sha256:' + sha(JSON.stringify(opaque)), metadata: {schema, ...opaque, scope: JSON.stringify(scope)}}});
    if (!hold) await fences.release({fence, reason: 'completed'});
  };
  state.publication = async id => JSON.parse(db.prepare('SELECT publication_json FROM runtime_resource_fences WHERE session_id = ?').get('session_' + id).publication_json).workspaceCandidate.metadata;
  state.image = async marker => writeFile(join(images, diskName(marker)), marker);
  state.left = async () => (await readdir(images)).sort();
  state.clean = (changes = {}) => removeUnusedImages({home, rootfsPath, sql, client, lifecycle, failed: error => warnings.push(error.message),
    executableImage: async () => digest('image-v3'), ...changes});
  return state;
}
const disks = (...markers) => markers.map(diskName).sort();

test('stopped runtimes of older images are removed with their images while the current image and its runtime stay', async t => {
  const state = await world(t);
  for (const marker of ['v0', 'v1', 'v2', 'v3']) await state.image(marker);
  await state.box('A', 'v1'); await state.publish('A', {image: 'v1', schema: 1});
  await state.box('B', 'v2'); await state.box('B0', 'v1', {name: nameOf('session_B')});
  await state.publish('B', {image: 'v2', retired: [{provider: 'litebox', runtimeId: 'B0'}, {provider: 'litebox', runtimeId: 'gone'}]});
  await state.box('C', 'v3'); await state.publish('C', {image: 'v3'});
  for (const name of [state.layout, state.bundle + '-00000000']) await mkdir(join(state.layouts, name, 'extracted'), {recursive: true});
  const removed = await state.clean();
  assert.deepEqual({...removed, freedBytes: 0}, {runtimes: 2, images: 3, layouts: 1, freedBytes: 0});
  assert.equal(Number.isSafeInteger(removed.freedBytes), true);
  assert.deepEqual([...state.boxes.keys()], ['C']);
  assert.deepEqual(await state.left(), disks('v3'));
  assert.deepEqual(await readdir(state.layouts), [state.layout]);
  assert.equal((await state.publication('A')).state, 'aborted');
  assert.equal((await state.publication('B')).state, 'aborted');
  assert.equal((await state.publication('C')).state, 'retained');
  assert.deepEqual(state.warnings, []);
  assert.deepEqual({...await state.clean({executableImage: () => assert.fail('nothing old to compare')}), freedBytes: 0}, {runtimes: 0, images: 0, layouts: 0, freedBytes: 0});
});

for (const status of ['stopped', 'Stopped', 'Exited', 'Failed']) test(`an old runtime reported as ${status} is removed`, async t => {
  const state = await world(t);
  await state.image('v1');
  await state.box('A', 'v1', {status}); await state.publish('A', {image: 'v1'});
  const removed = await state.clean();
  assert.deepEqual([removed.runtimes, removed.images, state.boxes.size], [1, 1, 0]);
});

test('a runtime that can still be used or whose owner is unknown keeps its image', async t => {
  const state = await world(t), markers = ['running', 'same', 'held', 'unowned', 'allocating', 'broken'];
  for (const marker of [...markers, 'v3']) await state.image(marker);
  await state.box('A', 'running', {status: 'running'}); await state.publish('A', {image: 'running'});
  await state.box('B', 'same'); await state.publish('B', {image: 'v3'});
  await state.box('C', 'held'); await state.publish('C', {image: 'held', hold: true});
  await state.box('D', 'unowned');
  await state.box('E', 'allocating'); await state.publish('E', {image: 'allocating', status: 'allocating'});
  await state.box('F', 'broken'); await state.publish('F', {image: 'broken'});
  state.db.prepare(`UPDATE runtime_resource_fences SET publication_json = replace(publication_json, '"contentHash":"sha256:', '"contentHash":"sha256:0') WHERE session_id = 'session_F'`).run();
  const removed = await state.clean();
  assert.deepEqual([removed.runtimes, removed.images], [0, 0]);
  assert.equal(state.boxes.size, 6);
  assert.deepEqual(await state.left(), disks(...markers, 'v3'));
  assert.deepEqual(state.warnings, ['retained_manifest_invalid']);
});

test('a retired runtime that is still running keeps the whole session', async t => {
  const state = await world(t);
  await state.image('v1');
  await state.box('A', 'v1'); await state.box('A0', 'v1', {status: 'running'});
  await state.publish('A', {image: 'v1', retired: [{provider: 'litebox', runtimeId: 'A0'}]});
  assert.equal((await state.clean()).runtimes, 0);
  assert.equal(state.boxes.size, 2);
  assert.deepEqual(await state.left(), disks('v1'));
});

test('an unreadable disk header keeps every runtime and image', async t => {
  const state = await world(t);
  await state.image('v1');
  await state.box('A', 'v1'); await state.publish('A', {image: 'v1'});
  await state.box('B', 'v3');
  await writeFile(join(state.home, 'boxes', 'B', 'disks', 'disk.qcow2'), 'not a disk');
  await assert.rejects(state.clean(), /sandbox_disk_header_unreadable/);
  assert.equal(state.boxes.size, 2);
  assert.deepEqual(await state.left(), disks('v1'));
});

test('images named by snapshots and shared bases and files of unknown names stay', async t => {
  const state = await world(t);
  for (const marker of ['snapshot', 'base', 'unused']) await state.image(marker);
  await writeFile(join(state.images, 'operator-note.ext4'), '');
  for (const name of ['notes', '11111111-22222222']) await mkdir(join(state.layouts, name));
  await state.box('A', 'v3');
  await mkdir(join(state.home, 'boxes', 'A', 'snapshots', 'one'), {recursive: true});
  await writeFile(join(state.home, 'boxes', 'A', 'snapshots', 'one', 'disk.qcow2'), qcow2(join(state.images, diskName('snapshot'))));
  await writeFile(join(state.home, 'bases', 'base.qcow2'), qcow2(join(state.images, diskName('base'))));
  await writeFile(join(state.home, 'bases', 'guest.ext4'), 'raw');
  assert.equal((await state.clean()).images, 1);
  assert.deepEqual(await state.left(), [...disks('snapshot', 'base'), 'operator-note.ext4'].sort());
  assert.deepEqual((await readdir(state.layouts)).sort(), ['11111111-22222222', 'notes']);
});

test('an interrupted layout removal leaves nothing under the name BoxLite reads and is finished at the next start', async t => {
  const state = await world(t), old = state.bundle + '-00000000';
  await mkdir(join(state.layouts, old, 'extracted'), {recursive: true});
  const removal = t.mock.method(files, 'rm', async path => { if (existsSync(path)) throw Object.assign(Error('cannot remove'), {code: 'EIO'}); });
  syncBuiltinESMExports();
  try { await assert.rejects(state.clean(), {code: 'EIO'}); }
  finally { removal.mock.restore(); syncBuiltinESMExports(); }
  assert.deepEqual(await readdir(state.layouts), [old + '.removed']);
  assert.equal((await state.clean()).layouts, 1);
  assert.deepEqual(await readdir(state.layouts), []);
});
