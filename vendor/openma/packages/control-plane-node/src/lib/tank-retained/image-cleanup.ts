import { createHash } from 'node:crypto';
import { open, readFile, readdir, rename, rm, statfs } from 'node:fs/promises';
import { basename, join } from 'node:path';
import type { SqlClient } from '@open-managed-agents/sql-client';
import type { NativeBoxInfo } from './boxlite-provider.js';
import type { NodeRetainedLifecycle } from './node-lifecycle.js';
import type { Candidate } from './retained-session.js';

const sha256 = (value: string) => createHash('sha256').update(value).digest('hex');
const names = async (directory: string): Promise<string[]> => {
  try { return await readdir(directory); }
  catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return []; throw error; }
};

/** Names BoxLite 0.10 gives to the disk image and the unpacked layout of a local OCI bundle (ImageObject::compute_image_digest, local_bundle_cache_dir). */
async function currentImage(rootfsPath: string) {
  let { digest } = JSON.parse(await readFile(join(rootfsPath, 'index.json'), 'utf8')).manifests[0];
  const read = async () => JSON.parse(await readFile(join(rootfsPath, 'blobs', digest.replace(':', '/')), 'utf8'));
  let manifest = await read();
  if (manifest.manifests) {
    const architecture = process.arch === 'x64' ? 'amd64' : process.arch;
    digest = manifest.manifests.find((item: { platform?: { os: string; architecture: string } }) =>
      item.platform?.os === 'linux' && item.platform.architecture === architecture).digest;
    manifest = await read();
  }
  const bundle = sha256(rootfsPath).slice(0, 8) + '-';
  return { disk: 'sha256-' + sha256(manifest.layers.map((layer: { digest: string }) => layer.digest).join('')) + '-r',
    bundle, layout: bundle + digest.slice('sha256:'.length).slice(0, 8) };
}

async function backingName(path: string): Promise<string | null> {
  const file = await open(path);
  try {
    const header = Buffer.alloc(20);
    if ((await file.read(header, 0, 20, 0)).bytesRead !== 20 || header.readUInt32BE(0) !== 0x514649fb) throw Error('sandbox_disk_header_unreadable');
    const offset = Number(header.readBigUInt64BE(8)), size = header.readUInt32BE(16);
    if (!offset || !size) return null;
    if (size > 4096) throw Error('sandbox_disk_header_unreadable');
    const name = Buffer.alloc(size);
    if ((await file.read(name, 0, size, offset)).bytesRead !== size) throw Error('sandbox_disk_header_unreadable');
    return basename(name.toString('utf8'));
  } finally { await file.close(); }
}

/** Backing file names of every qcow2 of every box and of the shared bases; an unreadable one fails the whole cleanup. */
async function backingNames(home: string): Promise<Map<string, string>> {
  const backing = new Map<string, string>();
  const add = async (directory: string) => {
    for (const name of await names(directory)) {
      if (name.endsWith('.ext4')) continue;
      const found = await backingName(join(directory, name));
      if (found) backing.set(join(directory, name), found);
    }
  };
  await add(join(home, 'bases'));
  for (const box of await names(join(home, 'boxes'))) {
    await add(join(home, 'boxes', box, 'disks'));
    for (const snapshot of await names(join(home, 'boxes', box, 'snapshots'))) await add(join(home, 'boxes', box, 'snapshots', snapshot));
  }
  return backing;
}

/** Removes stopped runtimes of older images that can only be replaced, then the disk images and layouts nothing uses. BoxLite has no image removal of its own and trusts any layout directory that exists, so a layout is renamed before its files go. */
export async function removeUnusedImages(input: {
  home: string; rootfsPath: string; sql: SqlClient;
  client: { listInfo(): Promise<NativeBoxInfo[]> };
  lifecycle: Pick<NodeRetainedLifecycle, 'retire'>;
  executableImage(): Promise<string>;
  failed(error: unknown): void;
}): Promise<{ runtimes: number; images: number; layouts: number; freedBytes: number }> {
  const { home } = input;
  const current = await currentImage(input.rootfsPath);
  const available = async () => { const { bavail, bsize } = await statfs(home); return bavail * bsize; };
  const before = await available();
  const removed = { runtimes: 0, images: 0, layouts: 0 };
  const backing = await backingNames(home);
  const boxes = await input.client.listInfo();
  const old = new Set(boxes.filter(box => {
    const image = backing.get(join(home, 'boxes', box.id, 'disks', 'disk.qcow2'));
    return image?.startsWith('sha256-') && !image.startsWith(current.disk)
      && !box.state.running && ['stopped', 'exited', 'failed'].includes(box.state.status.toLowerCase());
  }).map(box => box.id));
  if (old.size) {
    const kept = new Set(boxes.filter(box => !old.has(box.id)).flatMap(box => [box.id, box.name]));
    const executableImage = await input.executableImage();
    const { results } = await input.sql.prepare(`
      SELECT workspace_id, environment_id, session_id, publication_json
      FROM runtime_resource_fences
      WHERE work_id = ? AND publication_json IS NOT NULL
    `).bind('tank-retained-session-v1').all<{ workspace_id: string; environment_id: string; session_id: string; publication_json: string }>();
    for (const row of results ?? []) {
      try {
        const { workspaceCandidate } = JSON.parse(row.publication_json) as { workspaceCandidate: Candidate };
        if (!old.has(String(workspaceCandidate.metadata?.runtimeId))) continue;
        if (await input.lifecycle.retire(
          { workspaceId: row.workspace_id, environmentId: row.environment_id, sessionId: row.session_id },
          manifest => old.has(manifest.handle.runtimeId) && !manifest.retired?.some(handle => kept.has(handle.runtimeId))
            && manifest.identity?.image !== executableImage,
        )) removed.runtimes++;
      } catch (error) { input.failed(error); }
    }
  }
  const used = new Set((await backingNames(home)).values());
  for (const name of await names(join(home, 'images', 'disk-images'))) {
    if (!/^sha256-[a-f0-9]{64}-r\d+\.ext4$/.test(name) || name.startsWith(current.disk) || used.has(name)) continue;
    await rm(join(home, 'images', 'disk-images', name));
    removed.images++;
  }
  const layouts = join(home, 'images', 'local');
  for (const name of await names(layouts)) {
    const [layout, suffix] = name.split('.', 2);
    if (!/^[a-f0-9]{8}-[a-f0-9]{8}(\.removed)?$/.test(name) || !name.startsWith(current.bundle) || name === current.layout) continue;
    const unused = join(layouts, layout + '.removed');
    if (!suffix) {
      await rm(unused, { recursive: true, force: true });
      await rename(join(layouts, name), unused);
    }
    await rm(unused, { recursive: true, force: true });
    removed.layouts++;
  }
  return { ...removed, freedBytes: Math.max(0, await available() - before) };
}
