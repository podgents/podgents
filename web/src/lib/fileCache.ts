import { baseUrl, type ClientConfig } from "./api";

/**
 * File bytes kept on this device.
 *
 * File content needs the session token, so the browser's HTTP cache cannot store it: every
 * thumbnail, full-size preview, text preview or avatar used to download the same bytes again.
 * Bytes read once are kept in Cache Storage and served from disk on later mounts, page reloads
 * and repeated previews, so an image that has been seen is not loaded twice.
 *
 * Keys are workspace + file id; uploaded content never changes. The in-memory layer dedupes
 * concurrent reads and keeps the hottest blobs for the current session, and object URLs are
 * reused between mounts instead of being revoked on unmount. The whole bucket is dropped on
 * sign-out so a later account never sees bytes cached for the previous one.
 */

const CACHE_NAME = "podgents-files-v1";
const CACHE_PATH = "/__podgents_files__";
/** Upper bound for stored files; older entries are dropped so many large files cannot fill the quota. */
const MAX_STORED_FILES = 300;
/** Upper bound for the in-memory blob layer; evicted files stay available from disk. */
const MAX_MEMORY_FILES = 48;
const MAX_MEMORY_BYTES = 32 * 1024 * 1024;
const MAX_OBJECT_URLS = 96;

function keyOf(config: ClientConfig, fileId: string): string | null {
  const workspaceId = config.workspaceId;
  if (!workspaceId) return null;
  return `${baseUrl(config)}|${workspaceId}|${fileId}`;
}

/** Cache Storage is keyed by request URL; the value never leaves the client. */
function cacheRequest(config: ClientConfig, fileId: string): Request | null {
  const workspaceId = config.workspaceId;
  if (!workspaceId) return null;
  const origin = typeof location !== "undefined" ? location.origin : "http://podgents.local";
  const scope = [baseUrl(config), workspaceId, fileId].map(encodeURIComponent).join("/");
  return new Request(`${origin}${CACHE_PATH}/${scope}`);
}

const blobs = new Map<string, Blob>();
const pending = new Map<string, Promise<Blob>>();
let memoryBytes = 0;
/** Bumped by `clearFileCache` so reads started before a sign-out never repopulate the bucket. */
let generation = 0;

function remember(key: string, blob: Blob) {
  blobs.delete(key);
  blobs.set(key, blob);
  memoryBytes += blob.size;
  while (blobs.size > MAX_MEMORY_FILES || memoryBytes > MAX_MEMORY_BYTES) {
    const oldest = blobs.keys().next().value;
    if (oldest === undefined) break;
    const dropped = blobs.get(oldest);
    blobs.delete(oldest);
    memoryBytes -= dropped?.size ?? 0;
  }
}

async function openCache(): Promise<Cache | null> {
  if (typeof caches === "undefined") return null;
  try {
    return await caches.open(CACHE_NAME);
  } catch {
    // Private mode or an insecure origin: the in-memory layer still avoids repeat reads.
    return null;
  }
}

async function readStored(request: Request): Promise<Blob | null> {
  const cache = await openCache();
  if (!cache) return null;
  try {
    const response = await cache.match(request);
    return response ? await response.blob() : null;
  } catch {
    return null;
  }
}

/** Reads bytes for storage; `Blob.arrayBuffer` is unavailable in older engines, so FileReader is the fallback. */
function blobBytes(blob: Blob): Promise<ArrayBuffer> {
  if (typeof blob.arrayBuffer === "function") return blob.arrayBuffer();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as ArrayBuffer);
    reader.onerror = () => reject(reader.error ?? new Error("read_failed"));
    reader.readAsArrayBuffer(blob);
  });
}

async function store(request: Request, blob: Blob) {
  const cache = await openCache();
  if (!cache) return;
  try {
    const response = new Response(await blobBytes(blob), {
      headers: { "Content-Type": blob.type || "application/octet-stream" },
    });
    await cache.put(request, response);
    const keys = await cache.keys();
    for (const key of keys.slice(0, Math.max(0, keys.length - MAX_STORED_FILES))) await cache.delete(key);
  } catch {
    // Quota exceeded or storage disabled: the bytes are still served from memory.
  }
}

/**
 * Reads file bytes from the local cache, downloading only on a miss.
 *
 * `download` runs at most once per file while the first read is in flight; failures are not
 * cached, so a retry can succeed after a network or permission fix.
 */
export function loadFileBlob(config: ClientConfig, fileId: string, download: () => Promise<Blob>): Promise<Blob> {
  const key = keyOf(config, fileId);
  if (!key) return download();

  const cached = blobs.get(key);
  if (cached) return Promise.resolve(cached);
  const inFlight = pending.get(key);
  if (inFlight) return inFlight;

  const request = cacheRequest(config, fileId);
  const started = generation;
  const read = (async () => {
    const stored = request ? await readStored(request) : null;
    const blob = stored ?? (await download());
    if (started === generation) {
      if (!stored && request) void store(request, blob);
      remember(key, blob);
    }
    return blob;
  })();
  const tracked = read.then(
    (blob) => {
      pending.delete(key);
      return blob;
    },
    (error: unknown) => {
      pending.delete(key);
      throw error;
    },
  );
  pending.set(key, tracked);
  return tracked;
}

const urls = new Map<string, string>();
const urlPending = new Map<string, Promise<string | null>>();

function forgetUrl(key: string) {
  const url = urls.get(key);
  if (!url) return;
  urls.delete(key);
  URL.revokeObjectURL(url);
}

/**
 * Renderable URL for a file, shared by every mount of that file.
 *
 * Reusing the address keeps `<img src>` stable across list updates and revisits, so the browser
 * paints from its own image cache instead of decoding the blob again. The loader owns byte
 * caching: production callers pass `fetchFileBlob`, which reads through `loadFileBlob`.
 */
export function fileObjectUrl(
  config: ClientConfig,
  fileId: string,
  download: () => Promise<Blob>,
): Promise<string | null> {
  const key = keyOf(config, fileId);
  if (!key) return Promise.resolve(null);

  const ready = urls.get(key);
  if (ready) {
    // Refresh recency so an image on screen is not the first to be evicted.
    urls.delete(key);
    urls.set(key, ready);
    return Promise.resolve(ready);
  }
  const inFlight = urlPending.get(key);
  if (inFlight) return inFlight;

  const created = download()
    .then((blob) => {
      const url = URL.createObjectURL(blob);
      urls.set(key, url);
      while (urls.size > MAX_OBJECT_URLS) {
        const oldest = urls.keys().next().value;
        if (oldest === undefined) break;
        forgetUrl(oldest);
      }
      return url;
    })
    .catch(() => null)
    .then((url) => {
      urlPending.delete(key);
      return url;
    });
  urlPending.set(key, created);
  return created;
}

/** Drops cached bytes and addresses; called on sign-out and account switch. */
export async function clearFileCache(): Promise<void> {
  generation += 1;
  blobs.clear();
  pending.clear();
  memoryBytes = 0;
  urlPending.clear();
  for (const url of urls.values()) URL.revokeObjectURL(url);
  urls.clear();
  if (typeof caches === "undefined") return;
  try {
    await caches.delete(CACHE_NAME);
  } catch {
    // Nothing to clean up when the bucket is unavailable.
  }
}
