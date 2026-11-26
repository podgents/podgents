import { useEffect } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AppFrame } from "@/components/shell/AppShell";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import { listTopics, type Topic } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";
import { UnreadProvider, useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

// Event stream is test-provided: this only verifies watermark refetching on new facts, not real SSE.
const stream = { events: [] as EventEnvelope[], cursor: 0 };
vi.mock("@/hooks/useControlPlane", () => ({
  useEventStream: () => stream,
}));

// Stub the shell command palette; it needs conversation context and is unrelated to notifications.
vi.mock("@/components/shell/CommandPalette", () => ({
  CommandPalette: () => null,
  useCommandShortcut: () => undefined,
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listTopics: vi.fn() };
});

/**
 * Unread notifications:
 * - First seen topics baseline at their current watermark; notify only after it increases.
 * - Opening a topic clears it; the current topic does not notify itself.
 * - Off the topics page, fetch one page of watermarks and show a dot on the sidebar Topics item.
 * - Read watermarks are stored in this browser, so refreshes do not re-notify.
 */

const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "t" };
const SCOPE = "ws-1|u1";
const listTopicsMock = vi.mocked(listTopics);

function topic(id: string, watermark: number): Topic {
  return {
    id,
    workspace_id: "ws-1",
    title: `话题 ${id}`,
    visibility: "public",
    mode: "directed",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }],
    subtopics: [],
    watermark,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-10T06:00:00Z",
    updated_at: "2026-11-10T06:00:00Z",
    version: 1,
  } as unknown as Topic;
}

function page(items: Topic[]) {
  return { items, last_id: items.length, has_more: false };
}

function messageEvent(sequence: number): EventEnvelope {
  return {
    event_id: `evt-${sequence}`,
    type: "message.created",
    schema_version: "v1",
    workspace_id: "ws-1",
    sequence,
    occurred_at: "2026-11-10T06:00:00Z",
    source: { kind: "control_plane", id: "cp" },
    subject: { topic_id: "a" },
    causality: { trace_id: "trace-1" },
    versions: {},
    payload: { kind: "agent", author_id: "agent-1" },
  } as unknown as EventEnvelope;
}

const wrap = (node: React.ReactNode) => (
  <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
    <PreferencesProvider>{node}</PreferencesProvider>
  </I18nProvider>
);

/** Probe that reads the context; the button simulates viewing a topic. */
function Probe({ markWatermark }: { markWatermark?: number }) {
  const unread = useUnread();
  return (
    <div>
      <span data-testid="unread-count">{unread.count}</span>
      <span data-testid="unread-ids">{[...unread.unread].sort().join(",")}</span>
      {markWatermark === undefined ? null : (
        <button type="button" onClick={() => unread.markRead("a", markWatermark)}>
          mark-a
        </button>
      )}
    </div>
  );
}

/** Seeds unread tracking with the topic list, replacing the effect in useTopicList. */
function Seed({ topics }: { topics: readonly Topic[] }) {
  const { observe } = useUnread();
  useEffect(() => {
    observe(topics);
  }, [observe, topics]);
  return null;
}

function Provider({
  children,
  currentTopicId = null,
  enabled = false,
  scope = SCOPE,
}: {
  children: React.ReactNode;
  currentTopicId?: string | null;
  enabled?: boolean;
  scope?: string;
}) {
  return (
    <UnreadProvider
      config={CONFIG}
      scope={scope}
      currentTopicId={currentTopicId}
      stallTimeoutMs={null}
      enabled={enabled}
    >
      {wrap(children)}
    </UnreadProvider>
  );
}

beforeEach(() => {
  stream.events = [];
  stream.cursor = 0;
  listTopicsMock.mockReset();
  listTopicsMock.mockResolvedValue(page([topic("a", 5), topic("b", 9)]));
  window.localStorage.clear();
});

describe("新消息提示", () => {
  it("第一次见到的话题不提示，水位涨了才提示", async () => {
    const { rerender } = render(
      <Provider enabled>
        <Probe />
      </Provider>,
    );

    // First load uses current watermarks as baseline; a fresh app should not be full of unread items.
    await waitFor(() => expect(listTopicsMock).toHaveBeenCalled());
    expect(screen.getByTestId("unread-count")).toHaveTextContent("0");

    listTopicsMock.mockResolvedValue(page([topic("a", 6), topic("b", 9)]));
    stream.events = [messageEvent(1)];
    stream.cursor = 1;
    rerender(
      <Provider enabled>
        <Probe />
      </Provider>,
    );

    await waitFor(() => expect(screen.getByTestId("unread-ids")).toHaveTextContent("a"));
    expect(screen.getByTestId("unread-count")).toHaveTextContent("1");
  });

  it("打开话题就清掉提示，已读水位落盘", async () => {
    const { rerender } = render(
      <Provider enabled>
        <Probe markWatermark={6} />
      </Provider>,
    );
    await waitFor(() => expect(listTopicsMock).toHaveBeenCalled());

    listTopicsMock.mockResolvedValue(page([topic("a", 6), topic("b", 9)]));
    stream.events = [messageEvent(1)];
    stream.cursor = 1;
    rerender(
      <Provider enabled>
        <Probe markWatermark={6} />
      </Provider>,
    );
    await waitFor(() => expect(screen.getByTestId("unread-count")).toHaveTextContent("1"));

    fireEvent.click(screen.getByRole("button", { name: "mark-a" }));
    expect(screen.getByTestId("unread-count")).toHaveTextContent("0");
    expect(window.localStorage.getItem(`podgents.topicRead.${SCOPE}`)).toContain('"a":6');
  });

  it("正在看的话题水位上涨也不提示", async () => {
    const { rerender } = render(
      <Provider enabled currentTopicId="a">
        <Probe />
      </Provider>,
    );
    await waitFor(() => expect(listTopicsMock).toHaveBeenCalledTimes(1));

    listTopicsMock.mockResolvedValue(page([topic("a", 12), topic("b", 9)]));
    stream.events = [messageEvent(1)];
    stream.cursor = 1;
    rerender(
      <Provider enabled currentTopicId="a">
        <Probe />
      </Provider>,
    );

    await waitFor(() => expect(listTopicsMock).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId("unread-count")).toHaveTextContent("0");
  });

  it("已读水位记在本浏览器：重新打开不重复提示", async () => {
    const first = render(
      <Provider enabled>
        <Probe markWatermark={6} />
      </Provider>,
    );
    await waitFor(() => expect(listTopicsMock).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("button", { name: "mark-a" }));
    first.unmount();

    listTopicsMock.mockResolvedValue(page([topic("a", 6), topic("b", 9)]));
    render(
      <Provider enabled>
        <Probe />
      </Provider>,
    );
    await waitFor(() => expect(listTopicsMock).toHaveBeenCalled());
    expect(screen.getByTestId("unread-count")).toHaveTextContent("0");
  });

  it("话题列表行上有新消息点，看过之后消失", () => {
    const baseline = [topic("a", 4), topic("b", 9)];
    const live = [topic("a", 8), topic("b", 9)];

    const rail = (markWatermark?: number) => (
      <Provider>
        <Seed topics={baseline} />
        <Seed topics={live} />
        <TopicRailHarness
          topics={live}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={() => undefined}
          onSelect={() => undefined}
          onNew={() => undefined}
          hasMore={false}
          loadingMore={false}
          onLoadMore={() => undefined}
        />
        {markWatermark === undefined ? null : <Probe markWatermark={markWatermark} />}
      </Provider>
    );

    const { rerender } = render(rail());
    const row = screen.getByRole("button", { name: /话题 a/ });
    expect(row.textContent).toContain("有新消息");
    expect(row.querySelector(".bg-brand-500")).not.toBeNull();
    // Topics with unchanged watermarks get no dot.
    expect(screen.getByRole("button", { name: /话题 b/ }).textContent).not.toContain("有新消息");

    rerender(rail(8));
    expect(screen.getByTestId("unread-count")).toHaveTextContent("1");
    fireEvent.click(screen.getByRole("button", { name: "mark-a" }));
    expect(screen.getByRole("button", { name: /话题 a/ }).textContent).not.toContain("有新消息");
  });

  it("在别的页面时侧栏“话题”上有提示点，回到话题页就不重复", () => {
    const baseline = [topic("a", 4)];
    const live = [topic("a", 9)];

    const shell = (active: string) => (
      <Provider>
        <Seed topics={baseline} />
        <Seed topics={live} />
        <AppFrame active={active} crumbs={["空间", "应用"]} routeKey={`${active}:x`}>
          <div />
        </AppFrame>
      </Provider>
    );

    const { rerender } = render(shell("apps"));
    const nav = screen.getAllByRole("link").find((node) => node.textContent?.includes("话题"));
    expect(nav).toBeDefined();
    expect(nav?.querySelector(".bg-brand-500")).not.toBeNull();

    // The topics page has its own list, so the sidebar does not repeat the dot.
    rerender(shell("topics"));
    expect(nav?.querySelector(".bg-brand-500")).toBeNull();
  });
});

