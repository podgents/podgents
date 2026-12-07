import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useEventStream } from "@/hooks/useControlPlane";
import {
  STALL_HEARTBEAT_PERIODS,
  eventStreamHeartbeatSeconds,
  eventStreamStallTimeoutMs,
} from "@/lib/streamHealth";

/**
 * Stall watchdog for half-open SSE connections.
 *
 * - Read the heartbeat period only from `limits.event_stream_heartbeat_seconds`; if missing, disable without guessing a default.
 * - Mark the stream stalled only after 3 consecutive periods with no frame (event/heartbeat/reset) to avoid false alarms.
 * - On trigger, abort the current request and use the existing 2s reconnect with after_sequence resume; do not create a new link.
 */

const streamMock = vi.fn();

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, streamWorkspaceEvents: (...args: unknown[]) => streamMock(...args) };
});

const CONFIG = { baseUrl: "", workspaceId: "w1", token: "t1" };

interface MockOptions {
  afterSequence?: number;
  signal: AbortSignal;
  onStatus?: (status: string, failure?: unknown) => void;
  onFrame?: (frame: unknown) => void;
  onFailure?: (failure: unknown) => void;
}

beforeEach(() => {
  vi.useFakeTimers();
  streamMock.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
});

function openNeverEndingStream() {
  streamMock.mockImplementation((_config: unknown, options: MockOptions) => {
    options.onStatus?.("open");
    return new Promise<void>(() => undefined);
  });
}

describe("心跳周期来自契约", () => {
  it("读取 limits.event_stream_heartbeat_seconds 并乘以周期数", () => {
    expect(eventStreamHeartbeatSeconds({ limits: { event_stream_heartbeat_seconds: 20 } })).toBe(20);
    expect(eventStreamStallTimeoutMs({ limits: { event_stream_heartbeat_seconds: 20 } })).toBe(20_000 * STALL_HEARTBEAT_PERIODS);
    expect(eventStreamStallTimeoutMs({ limits: { event_stream_heartbeat_seconds: 15 } }, 2)).toBe(30_000);
  });

  it("字段缺失或非法时不启用看门狗，不猜 20s", () => {
    expect(eventStreamHeartbeatSeconds(null)).toBeNull();
    expect(eventStreamHeartbeatSeconds({ limits: {} })).toBeNull();
    expect(eventStreamHeartbeatSeconds({ limits: { event_stream_heartbeat_seconds: 0 } })).toBeNull();
    expect(eventStreamHeartbeatSeconds({ limits: { event_stream_heartbeat_seconds: "20" } })).toBeNull();
    expect(eventStreamStallTimeoutMs({ limits: {} })).toBeNull();
  });
});

describe("停滞看门狗", () => {
  it("超过 3 个心跳周期没有帧时中止并进入重连", async () => {
    openNeverEndingStream();
    const { result } = renderHook(() => useEventStream(CONFIG, true, { stallTimeoutMs: 3000 }));

    expect(result.current.status).toBe("open");
    expect(streamMock).toHaveBeenCalledTimes(1);

    // Below threshold: stay open without a false alarm.
    await act(async () => {
      vi.advanceTimersByTime(2000);
    });
    expect(result.current.status).toBe("open");

    // Above threshold: enter error and use the existing reconnect path.
    await act(async () => {
      vi.advanceTimersByTime(2000);
    });
    expect(result.current.status).toBe("error");
    expect(result.current.failure?.code).toBe("unavailable");

    // Auto-reconnect after 2s with the same config (after_sequence is set by the hook).
    await act(async () => {
      vi.advanceTimersByTime(2100);
    });
    expect(streamMock).toHaveBeenCalledTimes(2);
    const secondOptions = streamMock.mock.calls[1]?.[1] as MockOptions;
    expect(secondOptions.afterSequence).toBe(0);
  });

  it("收到心跳会重置计时，不会因为安静但健康的连接重连", async () => {
    let options: MockOptions | null = null;
    streamMock.mockImplementation((_config: unknown, next: MockOptions) => {
      options = next;
      next.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });
    const { result } = renderHook(() => useEventStream(CONFIG, true, { stallTimeoutMs: 3000 }));
    expect(result.current.status).toBe("open");

    for (let index = 0; index < 3; index += 1) {
      await act(async () => {
        vi.advanceTimersByTime(2000);
      });
      await act(async () => {
        options?.onFrame?.({ kind: "heartbeat", latestSequence: 0 });
      });
    }
    expect(result.current.status).toBe("open");
    expect(streamMock).toHaveBeenCalledTimes(1);
  });

  it("没有契约周期（stallTimeoutMs 为空）时不启动看门狗", async () => {
    openNeverEndingStream();
    const { result } = renderHook(() => useEventStream(CONFIG, true, { stallTimeoutMs: null }));
    expect(result.current.status).toBe("open");
    await act(async () => {
      vi.advanceTimersByTime(60_000);
    });
    expect(result.current.status).toBe("open");
    expect(streamMock).toHaveBeenCalledTimes(1);
  });

  it("重复收到相同 reason 的 reset 帧时会递增 resetCount", async () => {
    let options: MockOptions | null = null;
    streamMock.mockImplementation((_config: unknown, next: MockOptions) => {
      options = next;
      next.onStatus?.("open");
      return new Promise<void>(() => undefined);
    });
    const { result } = renderHook(() => useEventStream(CONFIG, true, { stallTimeoutMs: null }));
    expect(result.current.resetCount).toBe(0);

    await act(async () => {
      options?.onFrame?.({ kind: "reset", latestSequence: 12, reason: "subscriber_overflow" });
    });
    expect(result.current.resetReason).toBe("subscriber_overflow");
    expect(result.current.resetCount).toBe(1);

    await act(async () => {
      options?.onFrame?.({ kind: "reset", latestSequence: 24, reason: "subscriber_overflow" });
    });
    expect(result.current.resetReason).toBe("subscriber_overflow");
    expect(result.current.resetCount).toBe(2);
    expect(result.current.cursor).toBe(24);
  });
});
