import { afterEach, describe, expect, it, vi } from "vitest";

import {
  invalidateShared,
  peekShared,
  readShared,
  resetSharedReads,
  sharedReadCount,
} from "@/lib/resourceCache";

/** Let the queued promise callbacks run. */
async function flush() {
  await Promise.resolve();
  await Promise.resolve();
}

afterEach(() => {
  resetSharedReads();
  vi.restoreAllMocks();
});

describe("共享读取", () => {
  // Two components asking for the same catalog document on one page must share one request: without it a
  // page open costs two `/meta` and two `/agents` calls, competing with everything else on a slow link.
  it("并发调用只发一次请求", async () => {
    const load = vi.fn(async () => "value");

    const first = readShared("k", load);
    const second = readShared("k", load);

    await expect(first.promise).resolves.toBe("value");
    await expect(second.promise).resolves.toBe("value");
    expect(load).toHaveBeenCalledTimes(1);

    first.release();
    second.release();
  });

  // A freshly settled read is reused for a short window, so remounting a page does not refetch silently.
  it("刚拿到的结果在复用窗口内直接复用", async () => {
    const load = vi.fn(async () => "value");

    const handle = readShared("k", load);
    await handle.promise;
    handle.release();

    expect(peekShared<string>("k")).toEqual({ value: "value" });

    const reused = readShared("k", load);
    await expect(reused.promise).resolves.toBe("value");
    expect(load).toHaveBeenCalledTimes(1);
    reused.release();
  });

  it("显式失效后重新读取", async () => {
    const load = vi.fn(async () => "value");
    const handle = readShared("k", load);
    await handle.promise;
    handle.release();

    invalidateShared("k");
    expect(peekShared("k")).toBeNull();

    const again = readShared("k", load);
    await again.promise;
    expect(load).toHaveBeenCalledTimes(2);
    again.release();
  });

  // A failure is not an answer: the next mount must read again instead of serving the error for the window.
  it("失败结果不缓存", async () => {
    const load = vi.fn(async () => {
      throw new Error("boom");
    });

    const handle = readShared("k", load);
    await expect(handle.promise).rejects.toThrow("boom");
    handle.release();

    expect(peekShared("k")).toBeNull();
    expect(sharedReadCount()).toBe(0);
  });

  // The request is cancelled only when nobody is left waiting; one unmounting component must not abort
  // the read another component is still rendering.
  it("最后一个订阅者离开才取消请求", async () => {
    let signal: AbortSignal | undefined;
    const load = vi.fn((given: AbortSignal) => {
      signal = given;
      return new Promise<string>(() => {});
    });

    const first = readShared("k", load);
    const second = readShared("k", load);
    expect(signal?.aborted).toBe(false);

    first.release();
    await flush();
    expect(signal?.aborted).toBe(false);

    second.release();
    await flush();
    expect(signal?.aborted).toBe(true);
  });
});
