import { baseUrl, type ClientConfig } from "./api";

const CACHE_NAME = "podgents-files-v1", MAX_STORED = 300, MAX_MEM_FILES = 48, MAX_MEM_BYTES = 32 * 1024 * 1024, MAX_URLS = 96;
const blobs = new Map<string, Blob>(), pending = new Map<string, Promise<Blob>>(), urls = new Map<string, string>(), urlPending = new Map<string, Promise<string | null>>();
let memBytes = 0, generation = 0;

const keyOf = (c: ClientConfig, id: string) => (c.workspaceId ? `${baseUrl(c)}|${c.workspaceId}|${id}` : null);
const cacheReq = (c: ClientConfig, id: string) => !c.workspaceId ? null : new Request(`${typeof location !== "undefined" ? location.origin : "http://podgents.local"}/__podgents_files__/${[baseUrl(c), c.workspaceId, id].map(encodeURIComponent).join("/")}`);
const openCache = () => (typeof caches === "undefined" ? Promise.resolve(null) : caches.open(CACHE_NAME).catch(() => null));
const blobBytes = (b: Blob): Promise<ArrayBuffer> => typeof b.arrayBuffer === "function" ? b.arrayBuffer() : new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(r.result as ArrayBuffer); r.onerror = () => rej(r.error ?? new Error("read_failed")); r.readAsArrayBuffer(b); });

function remember(key: string, blob: Blob) {
  blobs.delete(key); blobs.set(key, blob); memBytes += blob.size;
  while (blobs.size > MAX_MEM_FILES || memBytes > MAX_MEM_BYTES) {
    const old = blobs.keys().next().value;
    if (old === undefined) break;
    memBytes -= blobs.get(old)?.size ?? 0; blobs.delete(old);
  }
}
async function storeBlob(req: Request, blob: Blob) {
  const cache = await openCache();
  if (!cache) return;
  try {
    await cache.put(req, new Response(await blobBytes(blob), { headers: { "Content-Type": blob.type || "application/octet-stream" } }));
    const keys = await cache.keys();
    for (const k of keys.slice(0, Math.max(0, keys.length - MAX_STORED))) await cache.delete(k);
  } catch { /* ignore */ }
}

export function loadFileBlob(config: ClientConfig, fileId: string, download: () => Promise<Blob>): Promise<Blob> {
  const key = keyOf(config, fileId);
  if (!key) return download();
  if (blobs.has(key)) return Promise.resolve(blobs.get(key)!);
  if (pending.has(key)) return pending.get(key)!;
  const req = cacheReq(config, fileId), started = generation;
  const tracked = (async () => {
    const cache = req ? await openCache() : null;
    const stored = cache && req ? await cache.match(req).then((r) => (r ? r.blob() : null)).catch(() => null) : null;
    const blob = stored ?? (await download());
    if (started === generation) { if (!stored && req) void storeBlob(req, blob); remember(key, blob); }
    return blob;
  })().finally(() => { pending.delete(key); });
  pending.set(key, tracked);
  return tracked;
}

export function fileObjectUrl(config: ClientConfig, fileId: string, download: () => Promise<Blob>): Promise<string | null> {
  const key = keyOf(config, fileId);
  if (!key) return Promise.resolve(null);
  const ready = urls.get(key);
  if (ready) { urls.delete(key); urls.set(key, ready); return Promise.resolve(ready); }
  if (urlPending.has(key)) return urlPending.get(key)!;
  const created = download().then((blob) => {
    const url = URL.createObjectURL(blob);
    urls.set(key, url);
    while (urls.size > MAX_URLS) {
      const old = urls.keys().next().value;
      if (old === undefined) break;
      const oldUrl = urls.get(old); urls.delete(old); if (oldUrl) URL.revokeObjectURL(oldUrl);
    }
    return url;
  }).catch(() => null).finally(() => { urlPending.delete(key); });
  urlPending.set(key, created);
  return created;
}

export async function clearFileCache(): Promise<void> {
  generation += 1; blobs.clear(); pending.clear(); memBytes = 0; urlPending.clear();
  for (const url of urls.values()) URL.revokeObjectURL(url);
  urls.clear();
  if (typeof caches !== "undefined") await caches.delete(CACHE_NAME).catch(() => undefined);
}
