import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import type { EventEnvelope } from "@contracts/event-envelope";

import { useConversation } from "@/hooks/useConversation";

/**
 * The first connection replays from `after_sequence=0`, which a long-lived workspace answers with
 * `stream.reset{cursor_expired}`. That frame used to start a second full sync while the first was still
 * running, so opening a topic read the topic, messages, work items and runs twice — doubling the most
 * expensive request burst on every page open. These tests pin the behaviour.
 */

const api = vi.hoisted(() => ({
  getTopic: vi.fn(),
  listMessages: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  listOperations: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getTopic: api.getTopic,
    listMessages: api.listMessages,
    listTopicWorkItems: api.listTopicWorkItems,
    listTopicRuns: api.listTopicRuns,
    listOperations: api.listOperations,
  };
});

const config = { baseUrl: "https://instance.test", workspaceId: "w1", token: "t" };
const topicId = "topic-1";

const topic = {
  id: topicId,
  workspace_id: "w1",
  title: "T",
  visibility: "public",
  status: "done",
  mode: "free",
  owner: { kind: "user", id: "u1", name: "u" },
  participants: [],
  subtopics: [],
  subtopic_progress: { total: 0, todo: 0, in_progress: 0, awaiting_feedback: 0, done: 0, cancelled: 0 },
  round: {
    id: "r1",
    topic_id: topicId,
    state: "open",
    mode: "free",
    opened_at: "2026-11-20T00:00:00Z",
    in_flight: 0,
    cancelled_free_replies: 0,
    watermark: 3,
    silent: true,
  },
  watermark: 3,
  pending_work: 0,
  version: 1,
  created_at: "2026-11-20T00:00:00Z",
  updated_at: "2026-11-20T00:00:00Z",
  created_by: "u1",
  started_at: "2026-11-20T00:00:00Z",
  started_by: "u1",
};

function Probe({ stream }: { stream: Parameters<typeof useConversation>[2] }) {
  const conversation = useConversation(config, topicId, stream);
  return (
    <div>
      <span data-testid="loading">{String(conversation.loading)}</span>
      <span data-testid="messages">{conversation.messages.length}</span>
    </div>
  );
}

const idleStream: Parameters<typeof useConversation>[2] = {
  events: [], cursor: 0, status: "open", attempts: 1, resetReason: null,
};

beforeEach(() => {
  api.getTopic.mockReset().mockResolvedValue(topic);
  api.listMessages.mockReset().mockResolvedValue({ items: [], has_more: false });
  api.listTopicWorkItems.mockReset().mockResolvedValue([]);
  api.listTopicRuns.mockReset().mockResolvedValue([]);
  api.listOperations.mockReset().mockResolvedValue([]);
});

describe("话题初次加载", () => {
  it("首连返回 cursor_expired 不会重复整轮拉取", async () => {
    const resetStream = { ...idleStream, resetReason: "cursor_expired" };
    const { rerender } = render(<Probe stream={resetStream} />);

    await waitFor(() => expect(api.getTopic).toHaveBeenCalled());
    // The stream keeps reporting the same reset frame while the initial load completes.
    rerender(<Probe stream={{ ...resetStream }} />);
    await waitFor(() => expect(screen.getByTestId("messages")).toBeInTheDocument());
    await waitFor(() => expect(api.listTopicRuns).toHaveBeenCalled());

    expect(api.getTopic).toHaveBeenCalledTimes(1);
    expect(api.listMessages).toHaveBeenCalledTimes(1);
    expect(api.listTopicWorkItems).toHaveBeenCalledTimes(1);
    expect(api.listTopicRuns).toHaveBeenCalledTimes(1);
  });

  // A reset that arrives after the page settled is a real rebuild signal and must still reconcile.
  it("初次加载完成后收到 reset 会重新对账", async () => {
    const { rerender } = render(<Probe stream={idleStream} />);
    await waitFor(() => expect(api.listTopicRuns).toHaveBeenCalledTimes(1));

    rerender(<Probe stream={{ ...idleStream, attempts: 3, resetReason: "cursor_expired" }} />);

    await waitFor(() => expect(api.getTopic).toHaveBeenCalledTimes(2));
    expect(api.listTopicRuns).toHaveBeenCalledTimes(2);
  });

  // A plain reconnect (no reset) catches up incrementally instead of re-reading the whole window.
  it("重连后走增量补拉", async () => {
    const message = {
      id: "m1",
      topic_id: topicId,
      state: "processed" as const,
      sequence: 3,
      author_kind: "user" as const,
      author_id: "u1",
      body_format: "markdown" as const,
      body: "hi",
      created_at: "2026-11-20T00:00:01Z",
    };
    api.listMessages.mockResolvedValue({ items: [message], after_sequence: 3, has_more: false });

    const { rerender } = render(<Probe stream={idleStream} />);
    await waitFor(() => expect(api.listTopicRuns).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByTestId("messages").textContent).toBe("1"));

    rerender(<Probe stream={{ ...idleStream, attempts: 2 }} />);

    await waitFor(() => expect(api.getTopic).toHaveBeenCalledTimes(2));
    // Incremental: one catch-up page after the loaded watermark, never a second "latest window" read.
    expect(api.listMessages).toHaveBeenCalledTimes(2);
    const catchUp = api.listMessages.mock.calls[1]?.[2] as { afterSequence: number } | undefined;
    expect(catchUp?.afterSequence).toBe(3);
  });
});

function messageStream(sequence: number, id: string) {
  const event: EventEnvelope = {
    sequence,
    event_id: `event-${sequence}`,
    type: "message.created",
    subject: { topic_id: id },
    workspace_id: "w1",
    schema_version: "v1",
    occurred_at: topic.created_at,
    source: { kind: "user", id: "u1" },
    causality: { trace_id: "trace" },
    payload: {},
    versions: {},
  };
  return { ...idleStream, cursor: sequence, events: [event] };
}

describe("话题事件增量同步", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    api.listMessages.mockResolvedValueOnce({ items: [{ id: "m3", sequence: 3 }], has_more: false });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("其他话题的事件不会取消或推迟当前话题的增量同步", async () => {
    const { result, rerender } = renderHook((stream) => useConversation(config, topicId, stream), {
      initialProps: idleStream,
    });
    await act(() => vi.advanceTimersByTimeAsync(0));
    api.listMessages.mockResolvedValueOnce({ items: [{ id: "m4", sequence: 4 }], has_more: false });
    rerender(messageStream(1, topicId));
    await act(() => vi.advanceTimersByTimeAsync(150));
    rerender(messageStream(2, "topic-2"));
    await act(() => vi.advanceTimersByTimeAsync(150));

    expect(api.listMessages).toHaveBeenLastCalledWith(config, topicId, { afterSequence: 3, limit: 100 });
    expect(result.current.messages.map((item) => item.id)).toEqual(["m3", "m4"]);
    await act(() => vi.advanceTimersByTimeAsync(300));
    expect(api.listMessages).toHaveBeenCalledTimes(2);
  });

  it("合并同话题突发事件，切换话题或卸载时清理待执行的同步", async () => {
    const { rerender, unmount } = renderHook(
      ({ id, stream }) => useConversation(config, id, stream),
      { initialProps: { id: topicId, stream: idleStream } },
    );
    await act(() => vi.advanceTimersByTimeAsync(0));
    rerender({ id: topicId, stream: messageStream(1, topicId) });
    await act(() => vi.advanceTimersByTimeAsync(150));
    rerender({ id: topicId, stream: messageStream(2, topicId) });
    await act(() => vi.advanceTimersByTimeAsync(299));
    expect(api.listMessages).toHaveBeenCalledTimes(1);
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(api.listMessages).toHaveBeenCalledTimes(2);

    rerender({ id: topicId, stream: messageStream(3, topicId) });
    rerender({ id: "topic-2", stream: idleStream });
    await act(() => vi.advanceTimersByTimeAsync(300));
    expect(api.listMessages).toHaveBeenCalledTimes(3);
    rerender({ id: "topic-2", stream: messageStream(4, "topic-2") });
    unmount();
    await act(() => vi.advanceTimersByTimeAsync(300));
    expect(api.listMessages).toHaveBeenCalledTimes(3);
  });
});
