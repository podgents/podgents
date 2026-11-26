import { describe, expect, it, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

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

const idleStream = { events: [], cursor: 0, status: "open", attempts: 1, resetReason: null };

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
