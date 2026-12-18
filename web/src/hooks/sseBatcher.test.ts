import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { StreamFrame } from "@/lib/sse";
import { createSseBatcher } from "./sseBatcher";
import { useEventStream } from "./useControlPlane";
import { LOG_BUFFER_LIMIT, useLogStream } from "./useLogStream";

const streamMock = vi.fn();
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<typeof import("@/lib/api")>()), streamWorkspaceEvents: (...a: unknown[]) => streamMock(...a) }));
interface MockOpts { signal: AbortSignal; onStatus?: (s: "open") => void; onFrame?: (f: StreamFrame) => void; }
const CFG = { baseUrl: "", workspaceId: "ws-1", token: "tok-1" };
const evFrame = (s: number): StreamFrame => ({ kind: "event", sequence: s, id: String(s), envelope: { sequence: s, event_id: `ev-${s}`, type: "message.created", subject: { topic_id: "topic-1" }, workspace_id: "ws-1", schema_version: "v1", occurred_at: "2026-12-18T00:00:00Z", source: { kind: "agent", id: "agent-1" }, causality: { trace_id: `trace-${s}` }, payload: {}, versions: {} } as EventEnvelope });
const sseRes = (chunks: string[]) => { const q = chunks.map((c) => new TextEncoder().encode(c)); return { ok: true, status: 200, json: async () => ({}), body: { getReader: () => ({ read: async () => (q.length ? { value: q.shift(), done: false } : { value: undefined, done: true }), cancel: async () => undefined }) } } as unknown as Response; };

beforeEach(() => streamMock.mockReset());
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

describe("createSseBatcher", () => {
  it("coalesces microtask/raf bursts, flushes sync, cancels, caps maxBatchSize, and handles re-entrant pushes", async () => {
    const out: number[][] = [], b1 = createSseBatcher<number>((b) => out.push([...b]));
    for (let i = 1; i <= 50; i++) b1.push(i);
    expect(b1.pending()).toBe(50); await Promise.resolve();
    expect([out.length, out[0]?.[0], out[0]?.[49], b1.pending(), b1.stats]).toEqual([1, 1, 50, 0, { enqueued: 50, flushes: 1, maxBatchObserved: 50 }]);
    const f1 = vi.fn(), b2 = createSseBatcher<string>(f1); b2.pushMany(["a", "b"]);
    b2.flush(); await Promise.resolve();
    expect(f1).toHaveBeenCalledTimes(1); expect(f1).toHaveBeenCalledWith(["a", "b"]);
    const f2 = vi.fn(), b3 = createSseBatcher<number>(f2); b3.pushMany([1, 2, 3]);
    b3.cancel(); await Promise.resolve();
    expect([b3.pending(), f2.mock.calls.length]).toEqual([0, 0]);
    const cap: number[][] = [], b4 = createSseBatcher<number>((b) => cap.push([...b]), { maxBatchSize: 10 });
    for (let i = 1; i <= 23; i++) b4.push(i);
    expect(cap.map((x) => x.length)).toEqual([10, 10]); await Promise.resolve();
    expect(cap[2]).toEqual([21, 22, 23]);
    const re: number[][] = [], b5 = createSseBatcher<number>((b) => { re.push([...b]); if (b[0] === 1) b5.push(2); });
    b5.push(1); await Promise.resolve();
    await Promise.resolve(); expect(re).toEqual([[1], [2]]);
    const cbs = new Map<number, FrameRequestCallback>(); let id = 1;
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => { cbs.set(id, cb); return id++; });
    vi.stubGlobal("cancelAnimationFrame", (k: number) => cbs.delete(k));
    const rafOut: number[][] = [], b6 = createSseBatcher<number>((x) => rafOut.push([...x]), { mode: "raf" });
    for (let i = 1; i <= 25; i++) b6.push(i);
    expect(cbs.size).toBe(1);
    for (const cb of [...cbs.values()]) { cbs.clear(); cb(16.67); }
    b6.push(99); b6.cancel();
    expect([rafOut[0]?.length, cbs.size, rafOut.length]).toEqual([25, 0, 1]);
  });
});

describe("useEventStream & useLogStream SSE batching", () => {
  it("batches bursts into 1 render, handles reset/dedupe/heartbeat, and cancels on unmount", async () => {
    const cap = { current: null as MockOpts | null };
    streamMock.mockImplementation((_c: unknown, o: MockOpts) => {
      cap.current = o; o.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });
    let renders = 0;
    const h1 = renderHook(() => { renders += 1; return useEventStream(CFG, true); });
    const base = renders;
    await act(async () => { for (let s = 1; s <= 50; s++) cap.current?.onFrame?.(evFrame(s)); });
    expect([renders - base, h1.result.current.events.length, h1.result.current.cursor]).toEqual([1, 50, 50]);
    h1.unmount();
    const h2 = renderHook(() => useEventStream(CFG, true));
    await act(async () => {
      for (const f of [evFrame(1), evFrame(2), { kind: "reset", latestSequence: 10, reason: "cursor_expired" } as StreamFrame, evFrame(10), evFrame(11), evFrame(11), evFrame(12), { kind: "heartbeat", latestSequence: 12 } as StreamFrame]) cap.current?.onFrame?.(f);
    });
    expect([h2.result.current.resetReason, h2.result.current.resetCount, h2.result.current.cursor, h2.result.current.events.map((e) => e.sequence)]).toEqual(["cursor_expired", 1, 12, [11, 12]]);
    for (let s = 13; s <= 20; s++) cap.current?.onFrame?.(evFrame(s));
    h2.unmount(); await Promise.resolve();
    expect(cap.current!.signal.aborted).toBe(true);
  });

  it.each([
    { total: 50, expected: 50, first: "line-1", last: "line-50", single: true },
    { total: LOG_BUFFER_LIMIT + 30, expected: LOG_BUFFER_LIMIT, first: "line-31", last: `line-${LOG_BUFFER_LIMIT + 30}`, single: false },
  ])("batches $total log lines and enforces buffer limit", async ({ total, expected, first, last, single }) => {
    const chunk = Array.from({ length: total }, (_, i) => `event: line\nid: t${i}\ndata: ${JSON.stringify({ timestamp: `t${i}`, text: `line-${i + 1}` })}\n\n`).join("");
    vi.stubGlobal("fetch", vi.fn(async () => sseRes([chunk, 'event: eof\ndata: {"retention_note":"24h"}\n\n'])));
    const snaps: number[] = [];
    const { result } = renderHook(() => {
      const s = useLogStream(CFG, { appId: "a", environmentId: "e", pod: "p", query: { tail: 500 } }, true);
      if (s.lines.length) snaps.push(s.lines.length);
      return s;
    });
    await waitFor(() => expect(result.current.status).toBe("ended"));
    expect([result.current.lines.length, result.current.lines[0]?.text, result.current.lines.at(-1)?.text]).toEqual([expected, first, last]);
    if (single) expect(new Set(snaps)).toEqual(new Set([50]));
  });
});
