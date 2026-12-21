export type SseBatchMode = "microtask" | "raf";
export interface SseBatcherOptions { mode?: SseBatchMode; maxBatchSize?: number; }
export interface SseBatcherStats { readonly enqueued: number; readonly flushes: number; readonly maxBatchObserved: number; }
export interface SseBatcher<T> { push: (item: T) => void; pushMany: (items: readonly T[]) => void; flush: () => void; cancel: () => void; pending: () => number; readonly stats: SseBatcherStats; }

/** Coalesces burst stream events into batched microtask or animation-frame deliveries. */
export function createSseBatcher<T>(onFlush: (batch: readonly T[]) => void, options: SseBatcherOptions = {}): SseBatcher<T> {
  const mode = options.mode ?? "microtask", max = options.maxBatchSize && options.maxBatchSize > 0 ? options.maxBatchSize : 0;
  let q: T[] = [], scheduled = false, rafId: number | null = null, gen = 0, enqueued = 0, flushes = 0, maxBatchObserved = 0;
  const clear = () => { scheduled = false; gen += 1; if (rafId !== null && typeof cancelAnimationFrame === "function") cancelAnimationFrame(rafId); rafId = null; };
  const deliver = () => {
    if (!q.length) { scheduled = false; rafId = null; return; }
    const batch = q; q = []; scheduled = false; rafId = null; flushes += 1;
    if (batch.length > maxBatchObserved) maxBatchObserved = batch.length;
    onFlush(batch);
  };
  const schedule = () => {
    if (scheduled) return;
    scheduled = true; const tok = ++gen;
    if (mode === "raf" && typeof requestAnimationFrame === "function") rafId = requestAnimationFrame(() => { if (tok === gen) { rafId = null; deliver(); } });
    else queueMicrotask(() => { if (tok === gen) deliver(); });
  };
  const flush = () => { clear(); if (q.length) deliver(); };
  const enqueue = (n: number) => { enqueued += n; if (max > 0 && q.length >= max) flush(); else schedule(); };
  return { push: (x) => { q.push(x); enqueue(1); }, pushMany: (xs) => { if (xs.length) { q.push(...xs); enqueue(xs.length); } }, flush, cancel: () => { q = []; clear(); }, pending: () => q.length, get stats() { return { enqueued, flushes, maxBatchObserved }; } };
}
