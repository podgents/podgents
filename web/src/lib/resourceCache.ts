export const DEFAULT_REUSE_MS = 5_000, DEFAULT_MAX_ENTRIES = 200;
interface Entry { promise: Promise<unknown>; controller: AbortController; settledAt: number | null; value: unknown; subscribers: number }
export interface SharedReadHandle<T> { promise: Promise<T>; release: () => void }
export interface SharedReadOptions { reuseMs?: number; maxEntries?: number }

const entries = new Map<string, Entry>(), listeners = new Map<string, Set<() => void>>();

function evictOldest(max: number) {
  if (entries.size <= max) return;
  let oldKey: string | null = null, oldAt = Infinity;
  for (const [k, e] of entries) if (e.settledAt !== null && e.subscribers === 0 && e.settledAt < oldAt) { oldAt = e.settledAt; oldKey = k; }
  if (oldKey !== null) entries.delete(oldKey);
}
export function readShared<T>(key: string, load: (signal: AbortSignal) => Promise<T>, { reuseMs = DEFAULT_REUSE_MS, maxEntries = DEFAULT_MAX_ENTRIES }: SharedReadOptions = {}): SharedReadHandle<T> {
  let entry = entries.get(key);
  if (entry && entry.settledAt !== null && Date.now() - entry.settledAt > reuseMs) { entries.delete(key); entry = undefined; }
  if (!entry) {
    const controller = new AbortController();
    const created: Entry = { promise: Promise.resolve(), controller, settledAt: null, value: undefined, subscribers: 0 };
    created.promise = load(controller.signal).then(
      (v) => { created.settledAt = Date.now(); created.value = v; evictOldest(maxEntries); return v; },
      (err: unknown) => { if (entries.get(key) === created) entries.delete(key); throw err; },
    );
    created.promise.catch(() => undefined);
    entries.set(key, created); entry = created;
  }
  entry.subscribers += 1;
  const sub = entry;
  let released = false;
  return {
    promise: sub.promise as Promise<T>,
    release: () => {
      if (released || entries.get(key) !== sub) return;
      released = true; sub.subscribers = Math.max(0, sub.subscribers - 1);
      if (sub.subscribers === 0 && sub.settledAt === null) { entries.delete(key); sub.controller.abort(); }
    },
  };
}
export function peekShared<T>(key: string, { reuseMs = DEFAULT_REUSE_MS }: SharedReadOptions = {}): { value: T } | null {
  const e = entries.get(key);
  if (!e || e.settledAt === null) return null;
  if (Date.now() - e.settledAt > reuseMs) { entries.delete(key); return null; }
  return { value: e.value as T };
}
export function invalidateShared(key: string) { entries.delete(key); for (const fn of [...(listeners.get(key) ?? [])]) fn(); }
export function subscribeSharedInvalidation(key: string, fn: () => void): () => void {
  (listeners.get(key) ?? listeners.set(key, new Set()).get(key)!).add(fn);
  return () => { const cur = listeners.get(key); if (cur) { cur.delete(fn); if (!cur.size) listeners.delete(key); } };
}
export function resetSharedReads() { for (const e of entries.values()) if (e.settledAt === null) e.controller.abort(); entries.clear(); listeners.clear(); }
export const sharedReadCount = () => entries.size;
