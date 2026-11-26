import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MIN_ACTION_MS, MIN_LOADING_MS, useMinimumHeld, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useResource } from "@/hooks/useCatalog";

/**
 * Minimum display duration for loading states.
 * Fast requests must not flash skeletons or spinners, and slow requests must not be delayed.
 */
describe("useMinimumVisible", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("加载在最小时长内结束时，继续保持到下限再收起", () => {
    const { result, rerender } = renderHook(({ active }) => useMinimumVisible(active), {
      initialProps: { active: true },
    });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(80);
    });
    rerender({ active: false });
    // Data arrived at 80ms, but the loading state is still under 320ms, so it cannot be cleared yet.
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(MIN_LOADING_MS - 80 - 1);
    });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(false);
  });

  it("加载已超过最小时长时立即收起，不额外延迟", () => {
    const { result, rerender } = renderHook(({ active }) => useMinimumVisible(active), {
      initialProps: { active: true },
    });

    act(() => {
      vi.advanceTimersByTime(MIN_LOADING_MS + 200);
    });
    rerender({ active: false });

    expect(result.current).toBe(false);
  });

  it("从未进入加载态时保持 false", () => {
    const { result } = renderHook(() => useMinimumVisible(false));
    expect(result.current).toBe(false);
  });

  it("最小时长内重新进入加载态时不重复计算起点的等待", () => {
    const { result, rerender } = renderHook(({ active }) => useMinimumVisible(active, MIN_ACTION_MS), {
      initialProps: { active: true },
    });

    act(() => {
      vi.advanceTimersByTime(100);
    });
    rerender({ active: false });
    act(() => {
      vi.advanceTimersByTime(50);
    });
    rerender({ active: true });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(100);
    });
    rerender({ active: false });
    // Visible for 250ms total; 150ms remains until 400ms.
    expect(result.current).toBe(true);
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(result.current).toBe(false);
  });

  it("多态忙碌标记收起时保留最后一个值，避免转圈提前消失", () => {
    const { result, rerender } = renderHook(
      ({ value }: { value: "test" | "connect" | null }) => useMinimumHeld(value, null),
      { initialProps: { value: "test" as "test" | "connect" | null } },
    );
    expect(result.current).toBe("test");

    act(() => {
      vi.advanceTimersByTime(60);
    });
    rerender({ value: null });
    expect(result.current).toBe("test");

    act(() => {
      vi.advanceTimersByTime(MIN_ACTION_MS - 60);
    });
    expect(result.current).toBeNull();
  });
});

describe("目录读取接入最小时长", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("useResource 秒回时 loading 仍保持到下限，骨架屏不会一闪而过", async () => {
    const { result } = renderHook(() => useResource<string[]>("k", async () => ["a"], true));
    expect(result.current.loading).toBe(true);

    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.data).toEqual(["a"]);
    expect(result.current.loading).toBe(true);

    act(() => {
      vi.advanceTimersByTime(MIN_LOADING_MS);
    });
    expect(result.current.loading).toBe(false);
  });
});

