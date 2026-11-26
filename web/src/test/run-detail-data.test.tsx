import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useTopicRun } from "@/hooks/useRunDetail";
import { ApiFailure } from "@/lib/errors";
import type { Run } from "@/lib/conversation";

vi.mock("@/hooks/useControlPlane", () => ({ useMeta: () => ({ meta: null }), useEventStream: () => ({ cursor: 0, events: [] }) }));
vi.mock("@/lib/conversation", () => ({ getRun: vi.fn() }));
import { getRun } from "@/lib/conversation";
const get = vi.mocked(getRun);
const config = { baseUrl: "", workspaceId: "ws", token: "test" };
const run = (id: string, topic_id = "topic") => ({ id, topic_id, state: "succeeded" } as Run);

beforeEach(() => { get.mockReset(); });

describe("运行详情数据", () => {
  it("直接按 ID 读取历史运行，不受最近列表窗口限制", async () => {
    get.mockResolvedValue(run("historical"));
    const { result } = renderHook(() => useTopicRun(config, "topic", "historical"));
    await waitFor(() => expect(result.current.run?.id).toBe("historical"));
    expect(get).toHaveBeenCalledWith(config, "historical", expect.any(AbortSignal));
  });
  it("跨话题结果与不存在的运行不冒充可见详情", async () => {
    get.mockResolvedValue(run("wrong", "other"));
    const { result } = renderHook(() => useTopicRun(config, "topic", "wrong"));
    await waitFor(() => expect(result.current.missing).toBe(true));
    expect(result.current.run).toBeNull();
    get.mockRejectedValue(new ApiFailure({ code: "not_found", message_key: "error.not_found", retryable: false, schema_version: "v1" }));
    await act(async () => { await result.current.reload(); });
    expect(result.current.missing).toBe(true);
    expect(result.current.run).toBeNull();
  });
  it("切换和关闭中断旧请求，迟到结果不会盖住当前运行", async () => {
    let resolveOld!: (value: Run) => void;
    let oldSignal: AbortSignal | undefined;
    get.mockImplementationOnce((_config, _id, signal) => {
      oldSignal = signal;
      return new Promise((resolve) => { resolveOld = resolve; });
    }).mockResolvedValue(run("new"));
    const { result, rerender, unmount } = renderHook(({ id }) => useTopicRun(config, "topic", id), { initialProps: { id: "old" } });
    rerender({ id: "new" });
    await waitFor(() => expect(result.current.run?.id).toBe("new"));
    expect(oldSignal?.aborted).toBe(true);
    await act(async () => resolveOld(run("old")));
    expect(result.current.run?.id).toBe("new");
    const lastSignal = get.mock.calls.at(-1)?.[2];
    unmount();
    expect(lastSignal?.aborted).toBe(true);
  });
});
