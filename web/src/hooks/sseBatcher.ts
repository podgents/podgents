import { useEffect, useRef } from "react";

export type SseBatchMode = "microtask" | "raf";

export interface SseBatcherOptions {
  /** Scheduling mechanism for coalesced flushes. Defaults to "microtask". */
  mode?: SseBatchMode;
  /** Optional upper bound that triggers an immediate synchronous flush when reached. */
  maxBatchSize?: number;
}

export interface SseBatcherStats {
  readonly enqueued: number;
  readonly flushes: number;
  readonly maxBatchObserved: number;
}

export interface SseBatcher<T> {
  /** Enqueues a single event and schedules a coalesced flush if one is not pending. */
  push: (item: T) => void;
  /** Enqueues multiple events and schedules at most one flush. */
  pushMany: (items: readonly T[]) => void;
  /** Synchronously delivers all queued events immediately. */
  flush: () => void;
  /** Drops queued events and cancels any scheduled flush. */
  cancel: () => void;
  /** Returns the current count of buffered events awaiting flush. */
  pending: () => number;
  /** Live counters for batching diagnostics and benchmarks. */
  readonly stats: SseBatcherStats;
}

/**
 * Coalesces burst SSE/stream events into batched deliveries scheduled on a microtask or animation frame.
 * Safe against re-entrant pushes during flush and cancels cleanly on unmount or stream abort.
 */
export function createSseBatcher<T>(
  onFlush: (batch: readonly T[]) => void,
  options: SseBatcherOptions = {},
): SseBatcher<T> {
  const mode: SseBatchMode = options.mode ?? "microtask";
  const maxBatchSize = options.maxBatchSize && options.maxBatchSize > 0 ? options.maxBatchSize : 0;

  let queue: T[] = [];
  let scheduled = false;
  let rafId: number | null = null;
  let generation = 0;

  let enqueued = 0;
  let flushes = 0;
  let maxBatchObserved = 0;

  const clearScheduled = () => {
    scheduled = false;
    generation += 1;
    if (rafId !== null && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(rafId);
    }
    rafId = null;
  };

  const deliver = () => {
    if (queue.length === 0) {
      scheduled = false;
      rafId = null;
      return;
    }
    const batch = queue;
    queue = [];
    scheduled = false;
    rafId = null;
    flushes += 1;
    if (batch.length > maxBatchObserved) {
      maxBatchObserved = batch.length;
    }
    onFlush(batch);
  };

  const schedule = () => {
    if (scheduled) return;
    scheduled = true;
    const token = ++generation;
    if (mode === "raf" && typeof requestAnimationFrame === "function") {
      rafId = requestAnimationFrame(() => {
        if (token !== generation) return;
        rafId = null;
        deliver();
      });
      return;
    }
    queueMicrotask(() => {
      if (token !== generation) return;
      deliver();
    });
  };

  const flush = () => {
    if (queue.length === 0) {
      clearScheduled();
      return;
    }
    clearScheduled();
    deliver();
  };

  const cancel = () => {
    queue = [];
    clearScheduled();
  };

  const push = (item: T) => {
    queue.push(item);
    enqueued += 1;
    if (maxBatchSize > 0 && queue.length >= maxBatchSize) {
      flush();
      return;
    }
    schedule();
  };

  const pushMany = (items: readonly T[]) => {
    if (items.length === 0) return;
    for (let i = 0; i < items.length; i += 1) {
      queue.push(items[i]!);
    }
    enqueued += items.length;
    if (maxBatchSize > 0 && queue.length >= maxBatchSize) {
      flush();
      return;
    }
    schedule();
  };

  return {
    push,
    pushMany,
    flush,
    cancel,
    pending: () => queue.length,
    get stats(): SseBatcherStats {
      return { enqueued, flushes, maxBatchObserved };
    },
  };
}

/**
 * React hook wrapper for `createSseBatcher` with stable identity and automatic cancel on unmount.
 */
export function useSseBatcher<T>(
  onFlush: (batch: readonly T[]) => void,
  options: SseBatcherOptions = {},
): SseBatcher<T> {
  const onFlushRef = useRef(onFlush);
  onFlushRef.current = onFlush;

  const mode = options.mode ?? "microtask";
  const maxBatchSize = options.maxBatchSize;
  const batcherRef = useRef<{ mode: SseBatchMode; maxBatchSize?: number; instance: SseBatcher<T> } | null>(null);

  if (
    !batcherRef.current ||
    batcherRef.current.mode !== mode ||
    batcherRef.current.maxBatchSize !== maxBatchSize
  ) {
    batcherRef.current?.instance.cancel();
    batcherRef.current = {
      mode,
      maxBatchSize,
      instance: createSseBatcher<T>((batch) => onFlushRef.current(batch), { mode, maxBatchSize }),
    };
  }

  useEffect(() => {
    const current = batcherRef.current?.instance;
    return () => {
      current?.cancel();
    };
  }, [mode, maxBatchSize]);

  return batcherRef.current.instance;
}
