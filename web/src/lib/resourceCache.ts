/**
 * Shared reads for catalog and instance metadata.
 *
 * Several components independently ask for the same document on one page — the sidebar's "new topic"
 * button, the page itself, a sheet that opens on demand. Without a shared layer every one of them issues
 * its own request, so a single page open costs two `/meta` calls and two `/agents` calls; on a slow link
 * each of those competes with the rest of the page for bandwidth.
 *
 * This module keeps one entry per read key:
 * - concurrent callers share the in-flight request instead of starting another (deduplication);
 * - a freshly settled response is reused for a short window, so mounting three components reuses one read;
 * - the request is aborted only when the last subscriber releases it, and a failure is never cached;
 * - `invalidate` drops the entry so an explicit reload goes to the server.
 *
 * Reads are reads: nothing here writes, and the returned promise carries the same value and the same
 * `ApiFailure` the caller would have received from its own request.
 */

/** How long a settled response may be reused by a later mount, in milliseconds. */
export const DEFAULT_REUSE_MS = 5_000;

/** Upper bound on cached reads so per-entity keys (agent, machine) cannot grow without limit. */
export const DEFAULT_MAX_ENTRIES = 200;

interface Entry {
  promise: Promise<unknown>;
  controller: AbortController;
  /** Null while the request is in flight; the settle time once it resolved. */
  settledAt: number | null;
  /** Value kept so a later mount can render without flipping through a loading state. */
  value: unknown;
  subscribers: number;
}

const entries = new Map<string, Entry>();
const invalidationListeners = new Map<string, Set<() => void>>();

export interface SharedReadHandle<T> {
  promise: Promise<T>;
  /** Detach this caller; the request is aborted when nobody is left and it has not settled. */
  release: () => void;
}

export interface SharedReadOptions {
  reuseMs?: number;
  maxEntries?: number;
}

/**
 * Subscribe to a shared read: reuse a fresh settled value or join the in-flight request,
 * otherwise start one with `load`.
 */
export function readShared<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
  options: SharedReadOptions = {},
): SharedReadHandle<T> {
  const reuseMs = options.reuseMs ?? DEFAULT_REUSE_MS;
  const maxEntries = options.maxEntries ?? DEFAULT_MAX_ENTRIES;
  const now = Date.now();

  let entry = entries.get(key);
  if (entry && entry.settledAt !== null && now - entry.settledAt > reuseMs) {
    entries.delete(key);
    entry = undefined;
  }
  if (!entry) {
    const controller = new AbortController();
    const created: Entry = {
      // Assigned below; the closure records its own settle time and value.
      promise: Promise.resolve(),
      controller,
      settledAt: null,
      value: undefined,
      subscribers: 0,
    };
    created.promise = load(controller.signal).then(
      (value) => {
        created.settledAt = Date.now();
        created.value = value;
        evictOldest(maxEntries);
        return value;
      },
      (error: unknown) => {
        // A rejection is not an answer: drop it so the next mount reads again.
        if (entries.get(key) === created) entries.delete(key);
        throw error;
      },
    );
    // Nobody may be left to await this promise after an abort; keep the rejection handled.
    created.promise.catch(() => undefined);
    entries.set(key, created);
    entry = created;
  }

  entry.subscribers += 1;
  const subscriber = entry;
  let released = false;

  return {
    promise: subscriber.promise as Promise<T>,
    release: () => {
      if (released) return;
      released = true;
      if (entries.get(key) !== subscriber) return;
      subscriber.subscribers = Math.max(0, subscriber.subscribers - 1);
      if (subscriber.subscribers === 0 && subscriber.settledAt === null) {
        entries.delete(key);
        subscriber.controller.abort();
      }
    },
  };
}

/** A settled value that may still be reused, or null when the caller must read from the server. */
export function peekShared<T>(key: string, options: SharedReadOptions = {}): { value: T } | null {
  const reuseMs = options.reuseMs ?? DEFAULT_REUSE_MS;
  const entry = entries.get(key);
  if (!entry || entry.settledAt === null) return null;
  if (Date.now() - entry.settledAt > reuseMs) {
    entries.delete(key);
    return null;
  }
  return { value: entry.value as T };
}

/**
 * Forget a read so the next call goes to the server. A request still in flight is left running for its
 * current subscribers, but it is no longer findable by key.
 */
export function invalidateShared(key: string): void {
  entries.delete(key);
  const listeners = invalidationListeners.get(key);
  if (!listeners) return;
  for (const listener of [...listeners]) {
    listener();
  }
}

/** Subscribes to explicit cache invalidations for one read key and returns an unsubscribe callback. */
export function subscribeSharedInvalidation(key: string, listener: () => void): () => void {
  let set = invalidationListeners.get(key);
  if (!set) {
    set = new Set();
    invalidationListeners.set(key, set);
  }
  set.add(listener);
  return () => {
    const current = invalidationListeners.get(key);
    if (!current) return;
    current.delete(listener);
    if (current.size === 0) invalidationListeners.delete(key);
  };
}

/** Drop every cached read; used on workspace or instance switches and by tests. */
export function resetSharedReads(): void {
  for (const entry of entries.values()) {
    if (entry.settledAt === null) entry.controller.abort();
  }
  entries.clear();
  invalidationListeners.clear();
}

/** Evict the least recently settled entry when the cache grows past its bound. */
function evictOldest(maxEntries: number) {
  if (entries.size <= maxEntries) return;
  let oldestKey: string | null = null;
  let oldestSettledAt = Number.POSITIVE_INFINITY;
  for (const [key, entry] of entries) {
    if (entry.settledAt === null || entry.subscribers > 0) continue;
    if (entry.settledAt < oldestSettledAt) {
      oldestSettledAt = entry.settledAt;
      oldestKey = key;
    }
  }
  if (oldestKey !== null) entries.delete(oldestKey);
}

/** Test seam: current entry count. */
export function sharedReadCount(): number {
  return entries.size;
}
