import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { useTopicResources } from "@/hooks/useTopicResources";
import type { TopicResource } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listTopicResources: vi.fn() };
});

import { listTopicResources } from "@/lib/conversation";

const listResourcesMock = vi.mocked(listTopicResources);
const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "t" };

function fileResource(fileId: string): TopicResource {
  return {
    kind: "file",
    created_at: "2026-11-17T00:00:00Z",
    file: { file_id: fileId, name: "image.png", content_type: "image/png", size_bytes: 10, status: "attached" },
  };
}

type Pending = { resolve: (items: TopicResource[]) => void; reject: (error: Error) => void };

/** Every call stays pending until the test answers it, like a slow network. */
function holdRequests() {
  const calls: Pending[] = [];
  listResourcesMock.mockImplementation((_config, _topicId, signal) => {
    return new Promise<TopicResource[]>((resolve, reject) => {
      calls.push({ resolve, reject });
      signal?.addEventListener("abort", () => reject(Object.assign(new Error("aborted"), { name: "AbortError" })));
    });
  });
  return calls;
}

describe("话题资源读取", () => {
  beforeEach(() => {
    listResourcesMock.mockReset();
  });

  it("首个读取完成前不算就绪，整个侧栏才有一个加载态", async () => {
    const calls = holdRequests();
    const { result } = renderHook(() => useTopicResources(CONFIG, "topic-1", "m1"));

    expect(result.current.settled).toBe(false);
    await act(async () => {
      calls[0]?.resolve([fileResource("file-1")]);
    });
    expect(result.current.settled).toBe(true);
    expect(result.current.items).toHaveLength(1);
  });

  it("被新读取取消的请求不标记就绪，避免侧栏提前显示半份内容", async () => {
    const calls = holdRequests();
    const { result, rerender } = renderHook(({ key }) => useTopicResources(CONFIG, "topic-1", key), {
      initialProps: { key: "m1" },
    });

    rerender({ key: "m2" });
    await waitFor(() => expect(calls).toHaveLength(2));
    // The first read is aborted when a new message arrives; its rejection must not settle the panel.
    await act(async () => {
      await Promise.resolve();
    });
    expect(result.current.settled).toBe(false);

    await act(async () => {
      calls[1]?.resolve([fileResource("file-2")]);
    });
    expect(result.current.settled).toBe(true);
    expect(result.current.items[0]?.file?.file_id).toBe("file-2");
  });

  it("切换话题时清空上一个话题的资源与就绪状态", async () => {
    const calls = holdRequests();
    const { result, rerender } = renderHook(({ topicId }) => useTopicResources(CONFIG, topicId, "m1"), {
      initialProps: { topicId: "topic-1" },
    });
    await act(async () => {
      calls[0]?.resolve([fileResource("file-1")]);
    });
    expect(result.current.items).toHaveLength(1);

    rerender({ topicId: "topic-2" });
    expect(result.current.items).toHaveLength(0);
    expect(result.current.settled).toBe(false);
  });
});
