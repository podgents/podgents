import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EventEnvelope } from "@contracts/event-envelope";

import { createSseBatcher } from "./sseBatcher";
import { useEventStream } from "./useControlPlane";
import { LOG_BUFFER_LIMIT, useLogStream } from "./useLogStream";
import type { StreamFrame } from "@/lib/sse";

const streamWorkspaceMock = vi.fn();

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, streamWorkspaceEvents: (...args: unknown[]) => streamWorkspaceMock(...args) };
});

interface MockStreamOptions {
  afterSequence?: number;
  signal: AbortSignal;
  onStatus?: (status: "connecting" | "open" | "reconnecting" | "closed" | "error", failure?: unknown) => void;
  onFrame?: (frame: StreamFrame) => void;
  onFailure?: (failure: unknown) => void;
}

const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "tok-1" };

function makeEventFrame(sequence: number): StreamFrame {
  const envelope: EventEnvelope = {
    sequence,
    event_id: `ev-${sequence}`,
    type: "message.created",
    subject: { topic_id: "topic-1" },
    workspace_id: "ws-1",
    schema_version: "v1",
    occurred_at: "2026-12-18T00:00:00Z",
    source: { kind: "agent", id: "agent-1" },
    causality: { trace_id: `trace-${sequence}` },
    payload: {},
    versions: {},
  };
  return { kind: "event", sequence, id: String(sequence), envelope };
}

function makeSseResponse(chunks: string[]) {
  const encoder = new TextEncoder();
  const queue = chunks.map((chunk) => encoder.encode(chunk));
  return {
    ok: true,
    status: 200,
    body: {
      getReader: () => ({
        read: async () => (queue.length > 0 ? { value: queue.shift(), done: false } : { value: undefined, done: true }),
        cancel: async () => undefined,
      }),
    },
    json: async () => ({}),
  } as unknown as Response;
}

beforeEach(() => {
  streamWorkspaceMock.mockReset();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("createSseBatcher", () => {
  it("coalesces 50 burst events into 1 microtask flush preserving FIFO order", async () => {
    const batches: number[][] = [];
    const batcher = createSseBatcher<number>((batch) => {
      batches.push([...batch]);
    });

    for (let i = 1; i <= 50; i += 1) {
      batcher.push(i);
    }

    expect(batcher.pending()).toBe(50);
    expect(batches).toHaveLength(0);

    await Promise.resolve();

    expect(batches).toHaveLength(1);
    expect(batches[0]).toHaveLength(50);
    expect(batches[0]?.[0]).toBe(1);
    expect(batches[0]?.[49]).toBe(50);
    expect(batcher.pending()).toBe(0);
    expect(batcher.stats).toEqual({ enqueued: 50, flushes: 1, maxBatchObserved: 50 });
  });

  it("supports synchronous flush and suppresses redundant deferred microtask flush", async () => {
    const onFlush = vi.fn();
    const batcher = createSseBatcher<string>(onFlush);

    batcher.push("a");
    batcher.push("b");
    batcher.flush();

    expect(onFlush).toHaveBeenCalledTimes(1);
    expect(onFlush).toHaveBeenCalledWith(["a", "b"]);
    expect(batcher.pending()).toBe(0);

    await Promise.resolve();
    expect(onFlush).toHaveBeenCalledTimes(1);
  });

  it("cancels queued items and pending scheduled callbacks cleanly", async () => {
    const onFlush = vi.fn();
    const batcher = createSseBatcher<number>(onFlush);

    batcher.pushMany([1, 2, 3, 4]);
    expect(batcher.pending()).toBe(4);
    batcher.cancel();
    expect(batcher.pending()).toBe(0);

    await Promise.resolve();
    expect(onFlush).not.toHaveBeenCalled();
  });

  it("coalesces events in raf mode and cancels pending animation frames", () => {
    const callbacks = new Map<number, FrameRequestCallback>();
    let nextId = 1;
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      const id = nextId++;
      callbacks.set(id, cb);
      return id;
    });
    vi.stubGlobal("cancelAnimationFrame", (id: number) => {
      callbacks.delete(id);
    });

    const batches: number[][] = [];
    const batcher = createSseBatcher<number>((batch) => batches.push([...batch]), { mode: "raf" });

    for (let i = 1; i <= 25; i += 1) batcher.push(i);
    expect(callbacks.size).toBe(1);
    expect(batches).toHaveLength(0);

    const pending = [...callbacks.values()];
    callbacks.clear();
    for (const cb of pending) cb(16.67);
    expect(batches).toHaveLength(1);
    expect(batches[0]).toHaveLength(25);

    batcher.push(99);
    expect(callbacks.size).toBe(1);
    batcher.cancel();
    expect(callbacks.size).toBe(0);
    expect(batches).toHaveLength(1);
  });

  it("flushes eagerly at maxBatchSize and defers remainder", async () => {
    const batches: number[][] = [];
    const batcher = createSseBatcher<number>((batch) => batches.push([...batch]), { maxBatchSize: 10 });

    for (let i = 1; i <= 23; i += 1) batcher.push(i);
    expect(batches).toHaveLength(2);
    expect(batches[0]).toHaveLength(10);
    expect(batches[1]).toHaveLength(10);
    expect(batcher.pending()).toBe(3);

    await Promise.resolve();
    expect(batches).toHaveLength(3);
    expect(batches[2]).toEqual([21, 22, 23]);
  });

  it("handles re-entrant push calls triggered inside onFlush", async () => {
    const batches: number[][] = [];
    const batcher = createSseBatcher<number>((batch) => {
      batches.push([...batch]);
      if (batch[0] === 1) {
        batcher.push(2);
      }
    });

    batcher.push(1);
    await Promise.resolve();
    await Promise.resolve();

    expect(batches).toEqual([[1], [2]]);
  });
});

describe("useEventStream SSE burst batching", () => {
  it("coalesces 50 burst SSE events into 1 React render (vs 50 unbatched)", async () => {
    let captured: MockStreamOptions | null = null;
    streamWorkspaceMock.mockImplementation((_cfg: unknown, options: MockStreamOptions) => {
      captured = options;
      options.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });

    let renders = 0;
    const { result } = renderHook(() => {
      renders += 1;
      return useEventStream(CONFIG, true);
    });

    expect(result.current.status).toBe("open");
    const baselineRenders = renders;

    await act(async () => {
      for (let seq = 1; seq <= 50; seq += 1) {
        captured?.onFrame?.(makeEventFrame(seq));
      }
    });

    const burstRenders = renders - baselineRenders;
    expect(burstRenders).toBe(1);
    expect(result.current.events).toHaveLength(50);
    expect(result.current.cursor).toBe(50);
    expect(result.current.events[0]?.sequence).toBe(1);
    expect(result.current.events[49]?.sequence).toBe(50);
  });

  it("preserves reset, deduplication, and heartbeat semantics inside a mixed burst", async () => {
    let captured: MockStreamOptions | null = null;
    streamWorkspaceMock.mockImplementation((_cfg: unknown, options: MockStreamOptions) => {
      captured = options;
      options.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });

    const { result } = renderHook(() => useEventStream(CONFIG, true));

    await act(async () => {
      captured?.onFrame?.(makeEventFrame(1));
      captured?.onFrame?.(makeEventFrame(2));
      captured?.onFrame?.({ kind: "reset", latestSequence: 10, reason: "cursor_expired" });
      captured?.onFrame?.(makeEventFrame(10)); // duplicate of reset cursor -> skipped
      captured?.onFrame?.(makeEventFrame(11));
      captured?.onFrame?.(makeEventFrame(11)); // duplicate -> skipped
      captured?.onFrame?.(makeEventFrame(12));
      captured?.onFrame?.({ kind: "heartbeat", latestSequence: 12 });
    });

    expect(result.current.resetReason).toBe("cursor_expired");
    expect(result.current.resetCount).toBe(1);
    expect(result.current.cursor).toBe(12);
    expect(result.current.events.map((e) => e.sequence)).toEqual([11, 12]);
  });

  it("cancels pending burst flush cleanly on unmount", async () => {
    const captured: { current: MockStreamOptions | null } = { current: null };
    streamWorkspaceMock.mockImplementation((_cfg: unknown, options: MockStreamOptions) => {
      captured.current = options;
      options.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });

    const { unmount } = renderHook(() => useEventStream(CONFIG, true));

    for (let seq = 1; seq <= 20; seq += 1) {
      captured.current?.onFrame?.(makeEventFrame(seq));
    }
    unmount();
    await Promise.resolve();
    expect(captured.current?.signal.aborted).toBe(true);
  });
});

describe("useLogStream SSE line batching", () => {
  it("coalesces 50 burst log lines into 1 batched state update and flushes before eof", async () => {
    const burstChunk = Array.from({ length: 50 }, (_, idx) => {
      const ts = `2026-12-18T00:00:${String(idx).padStart(2, "0")}Z`;
      return `event: line\nid: ${ts}\ndata: ${JSON.stringify({ timestamp: ts, text: `line-${idx + 1}` })}\n\n`;
    }).join("");
    const eofChunk = 'event: eof\ndata: {"retention_note":"24h"}\n\n';

    vi.stubGlobal(
      "fetch",
      vi.fn(async () => makeSseResponse([burstChunk, eofChunk])),
    );

    const lineSnapshots: number[] = [];
    const { result } = renderHook(() => {
      const state = useLogStream(
        CONFIG,
        { appId: "app-1", environmentId: "env-1", pod: "pod-0", query: { tail: 100 } },
        true,
      );
      if (state.lines.length > 0) {
        lineSnapshots.push(state.lines.length);
      }
      return state;
    });

    await waitFor(() => expect(result.current.status).toBe("ended"));
    expect(result.current.lines).toHaveLength(50);
    expect(result.current.lines[0]?.text).toBe("line-1");
    expect(result.current.lines[49]?.text).toBe("line-50");
    // All 50 lines arrived in a single batched update rather than 1, 2, 3...50 incremental renders.
    expect(new Set(lineSnapshots)).toEqual(new Set([50]));
  });

  it("enforces LOG_BUFFER_LIMIT when a burst exceeds buffer capacity", async () => {
    const total = LOG_BUFFER_LIMIT + 30;
    const hugeChunk = Array.from({ length: total }, (_, idx) => {
      const ts = `2026-12-18T00:00:00.${String(idx).padStart(3, "0")}Z`;
      return `event: line\nid: ${ts}\ndata: ${JSON.stringify({ timestamp: ts, text: `row-${idx + 1}` })}\n\n`;
    }).join("");

    vi.stubGlobal(
      "fetch",
      vi.fn(async () => makeSseResponse([hugeChunk, 'event: eof\ndata: {}\n\n'])),
    );

    const { result } = renderHook(() =>
      useLogStream(CONFIG, { appId: "app-1", environmentId: "env-1", pod: "pod-cap", query: { tail: 500 } }, true),
    );

    await waitFor(() => expect(result.current.status).toBe("ended"));
    expect(result.current.lines).toHaveLength(LOG_BUFFER_LIMIT);
    expect(result.current.lines[0]?.text).toBe("row-31");
    expect(result.current.lines[LOG_BUFFER_LIMIT - 1]?.text).toBe(`row-${total}`);
  });
});
