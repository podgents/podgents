import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";

import { AgentPresence } from "@/components/gent/AgentPresence";
import { Composer } from "@/components/topics/Composer";
import { ElevationCard } from "@/components/topics/ElevationCard";
import { FreeModePlanDock, selectFreeModePlanRuns } from "@/components/topics/FreeModePlanDock";
import { HistoryRailView } from "@/components/topics/HistoryRail";
import { MessageBody } from "@/components/topics/MessageBody";
import { MessageItem } from "@/components/topics/MessageItem";
import { MessageStream } from "@/components/topics/MessageStream";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { RunDetail } from "@/components/topics/RunDetail";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { pendingReplies, placePendingReplies } from "@/components/topics/pendingReplies";
import { useEventStream } from "@/hooks/useControlPlane";
import { applyPendingOperations, applyRunState, useConversation } from "@/hooks/useConversation";
import type { Agent, Machine } from "@/lib/catalog";
import { clipboardFiles } from "@/lib/clipboard";
import type { Operation, Run, RunLogChunk, Topic, WorkItem } from "@/lib/conversation";
import { formatDuration, formatTokens, shortDigest, usageTotal } from "@/lib/conversationFormat";
import { historyMarks, historyStops, markIndexAtOrAbove, topVisibleStop } from "@/lib/conversationNav";
import { parseRoute } from "@/lib/router";
import { STALL_HEARTBEAT_PERIODS, eventStreamHeartbeatSeconds, eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import {
  EMPTY_TOPIC_ORDER, groupTopicsByDimension, previewText, reorderTopicIds, sortTopicGroup, topicGroupOf,
  type TopicAppOption,
} from "@/lib/topicRail";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { makeAgent, makeEnvelope, makeMachine, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { renderApp } from "./harness";

const mocks = vi.hoisted(() => ({
  getTopic: vi.fn(),
  listMessages: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  listOperations: vi.fn(),
  listRunLogs: vi.fn(),
  streamRunLogs: vi.fn(),
  streamWorkspaceEvents: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getTopic: (...a: unknown[]) => mocks.getTopic(...a),
    listMessages: (...a: unknown[]) => mocks.listMessages(...a),
    listTopicWorkItems: (...a: unknown[]) => mocks.listTopicWorkItems(...a),
    listTopicRuns: (...a: unknown[]) => mocks.listTopicRuns(...a),
    listOperations: (...a: unknown[]) => mocks.listOperations(...a),
    listRunLogs: (...a: unknown[]) => mocks.listRunLogs(...a),
    streamRunLogs: (...a: unknown[]) => mocks.streamRunLogs(...a),
  };
});

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, streamWorkspaceEvents: (...a: unknown[]) => mocks.streamWorkspaceEvents(...a) };
});

const noop = () => undefined;
const hold = () => new Promise<void>(() => undefined);
const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });

function makeRun(id: string, patch: Partial<Run> = {}): Run {
  return {
    id,
    topic_id: "t1",
    agent_id: "a1",
    work_item_id: "w1",
    trigger: "free",
    input_watermark: 1,
    state: "running",
    created_at: "2026-12-08T06:00:00Z",
    updated_at: "2026-12-08T06:00:05Z",
    attempts: [
      {
        attempt_id: "att-1",
        attempt_no: 1,
        state: "running",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: "2026-12-08T06:00:00Z",
        created_at: "2026-12-08T06:00:00Z",
        tool_calls: [{ id: "c1", name: "Bash", status: "ok", summary: "go test ./...", duration_ms: 1200 }],
      },
    ],
    ...patch,
  } as Run;
}

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  mocks.getTopic.mockResolvedValue(makeTopic({ id: "t1", watermark: 3 }));
  mocks.listMessages.mockResolvedValue({ items: [], has_more: false });
  mocks.listTopicWorkItems.mockResolvedValue([]);
  mocks.listTopicRuns.mockResolvedValue([]);
  mocks.listOperations.mockResolvedValue([]);
  mocks.listRunLogs.mockResolvedValue({ items: [], last_id: 0, has_more: false });
  mocks.streamRunLogs.mockImplementation(() => hold());
});

afterEach(() => {
  vi.useRealTimers();
});

describe("TopicRail ordering, grouping, drag reorder, previews, and HistoryRail", () => {
  it("sorts, groups, reorders, and strips markdown in topicRail pure helpers", () => {
    const t = (id: string, created: string, updated = created, extra: Partial<Topic> = {}) =>
      makeTopic({ id, title: id, created_at: created, updated_at: updated, ...extra });

    expect(sortTopicGroup([t("old", "2026-01-01T00:00:00Z"), t("new", "2026-01-03T00:00:00Z"), t("replied", "2026-01-02T00:00:00Z", "2026-01-04T00:00:00Z")], EMPTY_TOPIC_ORDER, "active").map((x) => x.id)).toEqual(["replied", "new", "old"]);
    const order = { ...EMPTY_TOPIC_ORDER, active: ["b", "a", "c"], savedAt: Date.parse("2026-01-05T00:00:00Z") };
    expect(sortTopicGroup([t("a", "2026-01-01T00:00:00Z"), t("b", "2026-01-02T00:00:00Z"), t("c", "2026-01-03T00:00:00Z", "2026-01-06T00:00:00Z"), t("late", "2026-01-02T12:00:00Z")], order, "active").map((x) => x.id)).toEqual(["c", "b", "a", "late"]);

    const now = Date.parse("2026-01-10T00:00:00Z");
    expect(topicGroupOf(t("p", "2025-01-01T00:00:00Z", undefined, { pinned_at: "2026-01-09T00:00:00Z" }), now)).toBe("pinned");
    expect(topicGroupOf(t("fresh", "2026-01-09T12:00:00Z"), now)).toBe("active");
    expect(topicGroupOf(t("stale", "2025-12-01T00:00:00Z"), now)).toBe("earlier");

    expect(reorderTopicIds(["a", "b", "c", "d"], "d", "b", "before")).toEqual(["a", "d", "b", "c"]);
    expect(reorderTopicIds(["a", "b", "c", "d"], "a", "c", "after")).toEqual(["b", "c", "a", "d"]);
    expect(reorderTopicIds(["a", "b"], "a", "a", "before")).toEqual(["a", "b"]);
    expect(previewText("# 结论\n\n- 第一点\n```ts\nconst a = 1;\n```")).toBe("结论 第一点 const a = 1;");
    expect(previewText(undefined)).toBe("");

    const src = { projectName: (id: string) => ({ p1: "Alpha", p2: "Beta" })[id], projectApps: () => [{ id: "x", name: "X" }, { id: "x", name: "X" }, { id: "y", name: "Y" }] };
    const projGroups = groupTopicsByDimension([t("b", "2026-01-02T00:00:00Z", undefined, { project_id: "p1" }), t("a", "2026-01-01T00:00:00Z", undefined, { project_id: "p1", pinned_at: "2026-01-05T00:00:00Z" }), t("none", "2026-01-04T00:00:00Z")], "project", src, "No project", "en");
    expect(projGroups.map((g) => g.label)).toEqual(["Alpha", "No project"]);
    expect(projGroups[0]?.items.map((x) => x.id)).toEqual(["a", "b"]);
    expect(groupTopicsByDimension([t("x", "2026-01-01T00:00:00Z", undefined, { project_id: "p1" })], "app", src, "No app", "en").map((g) => g.key)).toEqual(["app:x", "app:y"]);
  });

  it("supports TopicRail running toggle, catalog grouping, drag/keyboard reorder, reset, and row previews", async () => {
    const recent = (hoursAgo: number) => new Date(Date.now() - hoursAgo * 3600_000).toISOString();
    const topics: Topic[] = [
      makeTopic({
        id: "a", title: "话题 a", project_id: "p1", running_agents: ["a1"], created_at: recent(3), updated_at: recent(3),
        group: { group_id: "g1", name: "平台组", routing_rules: [], roster: [] },
        last_message: { kind: "agent", author_id: "a1", author_name: "Atlas", body_format: "markdown", excerpt: "**进度**：`ok` [link](http://x)", attachments: 0, sequence: 2, created_at: recent(3) },
      }),
      makeTopic({
        id: "b", title: "话题 b", created_at: recent(2), updated_at: recent(2),
        last_message: { kind: "user", author_id: "u1", author_name: "Alice", body_format: "attachment_only", excerpt: " ", attachments: 2, sequence: 1, created_at: recent(2) },
      }),
      makeTopic({
        id: "c", title: "话题 c", created_at: recent(1), updated_at: recent(1),
        last_message: { kind: "system", author_id: "system", author_name: "", body_format: "markdown", excerpt: "子话题已完成", attachments: 0, sequence: 1, created_at: recent(1) },
      }),
    ];
    const apps: TopicAppOption[] = [{ id: "app1", name: "控制台", projectIds: ["p1"] }, { id: "app2", name: "网关", projectIds: ["p1"] }];

    const { container } = renderZh(
      <TopicRailHarness
        topics={topics} selectedId={null} loading={false} currentUserId="u1"
        projectName={(id) => (id === "p1" ? "基础设施" : undefined)} apps={apps}
        onSelect={noop} onNew={noop} hasMore={false} loadingMore={false} onLoadMore={noop} canManage={() => true} orderScope="w1:u1"
      />,
    );

    // Previews + running ring.
    const preview = screen.getByText(/进度：ok/);
    expect(preview.textContent).toContain("Atlas：");
    expect(screen.getByText("2 个附件")).toBeInTheDocument();
    expect(screen.getByText("子话题已完成").textContent).not.toContain("：");
    expect(container.querySelectorAll(".ava-agent.is-running")).toHaveLength(1);

    // Keyboard & drag reorder + reset in filter dialog.
    const titles = () => [...document.querySelectorAll(".tl-item .t .ellipsis")].map((n) => n.textContent);
    const rowOf = (t: string) => screen.getByText(t).closest(".tl-item") as HTMLElement;
    const gripOf = (t: string) => rowOf(t).querySelector<HTMLElement>(".tl-grip")!;
    expect(titles()).toEqual(["话题 c", "话题 b", "话题 a"]);
    fireEvent.keyDown(gripOf("话题 b"), { key: "ArrowUp" });
    expect(titles()).toEqual(["话题 b", "话题 c", "话题 a"]);

    const dt = { setData: vi.fn(), getData: vi.fn(), setDragImage: vi.fn(), effectAllowed: "", dropEffect: "" };
    const mkDrag = (type: string, clientY: number) => Object.assign(new MouseEvent(type, { bubbles: true, cancelable: true, clientY }), { dataTransfer: dt });
    rowOf("话题 a").getBoundingClientRect = () => ({ top: 300, height: 60, bottom: 360, left: 0, right: 280, width: 280, x: 0, y: 300, toJSON: () => ({}) }) as DOMRect;
    rowOf("话题 b").getBoundingClientRect = () => ({ top: 100, height: 60, bottom: 160, left: 0, right: 280, width: 280, x: 0, y: 100, toJSON: () => ({}) }) as DOMRect;
    fireEvent(gripOf("话题 a"), mkDrag("dragstart", 320));
    fireEvent(rowOf("话题 b"), mkDrag("dragover", 110));
    fireEvent(rowOf("话题 b"), mkDrag("drop", 110));
    expect(titles()).toEqual(["话题 a", "话题 b", "话题 c"]);
    expect(JSON.parse(window.localStorage.getItem("podgents.topicOrder:w1:u1") ?? "{}").active).toEqual(["a", "b", "c"]);

    fireEvent.click(screen.getByRole("button", { name: "筛选话题" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "恢复默认" }));
    expect(titles()).toEqual(["话题 c", "话题 b", "话题 a"]);

    // Running toggle & grouping by app (hides grips and duplicates multi-app topic).
    fireEvent.click(screen.getByRole("button", { name: "只看运行中" }));
    expect(screen.queryByText("话题 c")).toBeNull();
    fireEvent.click(within(screen.getByRole("group", { name: "快速筛选" })).getByRole("button", { name: "全部" }));

    fireEvent.click(screen.getByRole("button", { name: "分组话题" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "应用" }));
    expect(screen.getAllByText("话题 a")).toHaveLength(2);
    expect(document.querySelectorAll(".tl-grip")).toHaveLength(0);
  });

  it("samples history stops/marks and drives HistoryRailView keyboard and pointer navigation", () => {
    const msgs = [
      makeMessage({ id: "m1", sequence: 1, author_kind: "user", body: "首条" }),
      makeMessage({ id: "m2", sequence: 2, author_kind: "agent", author_id: "a1", body: "先说结论" }),
      makeMessage({ id: "m3", sequence: 3, author_kind: "system", author_id: "system", body: "交接" }),
      makeMessage({ id: "m4", sequence: 4, author_kind: "user", body: "悬停预览" }),
      makeMessage({ id: "m5", sequence: 5, author_kind: "agent", author_id: "a1", body: "已经加上" }),
    ];
    const stops = historyStops(msgs);
    expect(stops.map((s) => s.id)).toEqual(["m1", "m2", "m4", "m5"]);
    const idxMap = new Map(stops.map((s, i) => [s.id, i]));
    expect(topVisibleStop(idxMap, ["m4", "m2"])).toBe(1);
    expect(topVisibleStop(idxMap, ["m3"])).toBeNull();

    const long = Array.from({ length: 100 }, (_, i) => makeMessage({ id: `x${i}`, sequence: i + 1, author_kind: i % 2 === 0 ? "user" : "agent" }));
    const sampled = historyMarks(historyStops(long), 32);
    expect(sampled).toHaveLength(32);
    expect([sampled[0]?.stopIndex, sampled.at(-1)?.stopIndex]).toEqual([0, 99]);

    const marks = historyMarks(stops, 32);
    expect(markIndexAtOrAbove(marks, 2)).toBe(2);
    const onJump = vi.fn();
    const dir = buildDirectory(makeTopic(), [], [makeAgent()]);
    const { container } = renderZh(<HistoryRailView marks={marks} activeIndex={1} directory={dir} onJump={onJump} />);
    const track = container.querySelector<HTMLElement>('[data-slot="history-rail-track"]')!;
    track.getBoundingClientRect = () => ({ x: 0, y: 0, top: 0, left: 0, right: 14, bottom: 36, width: 14, height: 36, toJSON: () => ({}) }) as DOMRect;
    expect(container.querySelectorAll('[data-slot="history-tick"]')).toHaveLength(4);

    const nav = screen.getByRole("navigation", { name: /历史对话导航/ });
    fireEvent.focus(nav);
    expect(screen.getByText("先说结论")).toBeInTheDocument();
    fireEvent.keyDown(nav, { key: "ArrowDown" });
    fireEvent.keyDown(nav, { key: "Enter" });
    expect(onJump).toHaveBeenCalledWith("m4");
    fireEvent.mouseMove(nav, { clientY: 36 });
    fireEvent.click(track, { clientY: 36 });
    expect(onJump).toHaveBeenCalledWith("m5");
  });
});

describe("Conversation run items, single load, FreeModePlanDock, and free/directed streams", () => {
  it("renders RunActivity/RunDetail with pagination, live SSE push, redaction, search/filter, and diagnostics tab", async () => {
    expect(parseRoute("#/topics/t1/runs/r1?view=split")).toEqual({ name: "run", topicId: "t1", runId: "r1", layout: "split" });
    const dir = buildDirectory(makeTopic(), [], [makeAgent({ id: "a1", name: "开发助手" })]);

    mocks.listRunLogs.mockResolvedValueOnce({
      items: [{ id: 7, stream: "tool", content: "→ Bash: go test ./...", created_at: "2026-11-06T07:00:00Z" }],
      last_id: 7, has_more: false,
    });
    const actView = renderZh(<RunActivity run={makeRun("8f1c0e62-3f4f")} directory={dir} config={TEST_CONFIG} />);
    await waitFor(() => expect(screen.getByText("go test ./...")).toBeInTheDocument());
    expect(screen.queryByText(/8f1c0e62/)).toBeNull();
    actView.unmount();

    // Settled run does not subscribe to logs.
    mocks.listRunLogs.mockClear();
    renderZh(<RunActivity run={makeRun("r-ok", { state: "succeeded" })} directory={dir} config={TEST_CONFIG} />).unmount();
    expect(mocks.listRunLogs).not.toHaveBeenCalled();

    // RunDetail full pagination + live SSE chunk + token redaction + search/stream filter + diagnostics tab.
    let push: ((c: RunLogChunk) => void) | null = null;
    mocks.streamRunLogs.mockImplementation((_c: unknown, _id: unknown, opts: { onChunk: (c: RunLogChunk) => void }) => {
      push = opts.onChunk;
      return hold();
    });
    mocks.listRunLogs.mockImplementation(async (_c: unknown, _id: unknown, opts?: { after?: number }) => {
      if (!opts?.after) {
        return {
          items: [{ id: 1, stream: "assistant", content: "先跑测试", created_at: "2026-11-06T07:00:00Z" }],
          last_id: 1, has_more: true,
        };
      }
      return {
        items: [{ id: 2, stream: "tool", content: "→ Bash: curl -H 'Authorization: Bearer sk-abcdefghijklmnopqrstuvwx'", created_at: "2026-11-06T07:00:01Z" }],
        last_id: 2, has_more: false,
      };
    });
    renderZh(<RunDetail run={makeRun("run-d1")} config={TEST_CONFIG} agentName="开发助手" onBack={noop} onReload={noop} onStop={noop} />);
    await waitFor(() => expect(screen.getByText("先跑测试")).toBeInTheDocument());
    expect(screen.queryByText(/sk-abcdefghijklmnopqrstuvwx/)).toBeNull();
    expect(screen.getByText(/REDACTED/)).toBeInTheDocument();

    await waitFor(() => expect(push).not.toBeNull());
    act(() => push?.({ id: 9, stream: "tool", content: "→ Read: engine.go", created_at: "2026-11-06T07:00:02Z" }));
    await waitFor(() => expect(screen.getByText("engine.go")).toBeInTheDocument());

    fireEvent.change(screen.getByLabelText("搜索日志"), { target: { value: "engine.go" } });
    expect(screen.queryByText("先跑测试")).toBeNull();
    fireEvent.change(screen.getByLabelText("搜索日志"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("radio", { name: "助手" }));
    expect(screen.getByText("先跑测试")).toBeInTheDocument();
    expect(screen.queryByText("engine.go")).toBeNull();

    const tab = screen.getByRole("tab", { name: "运行信息" });
    fireEvent.mouseDown(tab, { button: 0, ctrlKey: false });
    expect(screen.getByText("触发来源")).toBeInTheDocument();
  });

  it("avoids duplicate initial sync on cursor_expired, catches up incrementally, and debounces events per topic", async () => {
    const idle: Parameters<typeof useConversation>[2] = { events: [], cursor: 0, status: "open", attempts: 1, resetReason: null };
    mocks.listMessages.mockResolvedValue({ items: [makeMessage({ id: "m3", sequence: 3 })], after_sequence: 3, has_more: false });

    const { rerender, unmount } = renderHook(({ id, s }) => useConversation(TEST_CONFIG, id, s), {
      initialProps: { id: "t1", s: { ...idle, resetReason: "cursor_expired" as string | null } },
    });
    await waitFor(() => expect(mocks.listTopicRuns).toHaveBeenCalledTimes(1));
    rerender({ id: "t1", s: { ...idle, resetReason: "cursor_expired" } });
    expect(mocks.getTopic).toHaveBeenCalledTimes(1);

    // Reconnect catches up incrementally after watermark 3.
    rerender({ id: "t1", s: { ...idle, attempts: 2, resetReason: null } });
    await waitFor(() => expect(mocks.listMessages).toHaveBeenCalledTimes(2));
    expect((mocks.listMessages.mock.calls[1]?.[2] as { afterSequence?: number })?.afterSequence).toBe(3);
    unmount();

    // Fake timers: unrelated topic events do not delay current topic incremental sync; burst events coalesce.
    vi.useFakeTimers();
    mocks.listMessages.mockReset().mockResolvedValueOnce({ items: [makeMessage({ id: "m3", sequence: 3 })], has_more: false });
    const h = renderHook(({ id, s }) => useConversation(TEST_CONFIG, id, s), { initialProps: { id: "t1", s: idle } });
    await act(() => vi.advanceTimersByTimeAsync(0));
    mocks.listMessages.mockResolvedValueOnce({ items: [makeMessage({ id: "m4", sequence: 4 })], has_more: false });
    const ev = (seq: number, topicId: string) => ({ ...idle, cursor: seq, events: [makeEnvelope({ type: "message.created", sequence: seq, topicId })] });
    h.rerender({ id: "t1", s: ev(1, "t1") });
    await act(() => vi.advanceTimersByTimeAsync(150));
    h.rerender({ id: "t1", s: ev(2, "t2") });
    await act(() => vi.advanceTimersByTimeAsync(150));
    expect(h.result.current.messages.map((m) => m.id)).toEqual(["m3", "m4"]);
    h.unmount();
  });

  it("renders FreeModePlanDock live/settled/compact and hides run cards in free mode while keeping them in directed mode", async () => {
    const replied = makeRun("r1", { state: "succeeded", result_outcome: "replied", result_message_id: "m2", created_at: "2026-12-17T06:01:00Z" });
    const silent = makeRun("r2", { agent_id: "a2", state: "succeeded", result_outcome: "no_reply", created_at: "2026-12-17T06:02:00Z" });
    const active = makeRun("r3", { state: "running", created_at: "2026-12-17T06:03:00Z" });
    expect(selectFreeModePlanRuns([replied, silent, active], true).map((r) => r.id)).toEqual(["r3"]);
    expect(selectFreeModePlanRuns([replied, silent], true).map((r) => r.id)).toEqual(["r1"]);
    expect(selectFreeModePlanRuns([replied, silent], false)).toEqual([]);

    let push: ((c: RunLogChunk) => void) | null = null;
    mocks.streamRunLogs.mockImplementation((_c: unknown, _id: unknown, o: { onChunk: (c: RunLogChunk) => void }) => { push = o.onChunk; return hold(); });
    mocks.listRunLogs.mockResolvedValue({
      items: [{ id: 1, stream: "system", content: '!plan:{"steps":[{"title":"Step 1","status":"completed"},{"title":"Step 2","status":"in_progress"}]}', created_at: "2026-12-17T06:00:01Z" }],
      last_id: 1, has_more: false,
    });
    const dir = buildDirectory(makeTopic({ mode: "free" }), [], [makeAgent()]);
    const onOpenRun = vi.fn();
    const { container } = renderZh(<FreeModePlanDock runs={[active]} directory={dir} config={TEST_CONFIG} onOpenRun={onOpenRun} />);
    await waitFor(() => expect(container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    expect(screen.getByText("1/2")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看运行详情" }));
    expect(onOpenRun).toHaveBeenCalledWith("r3");
    act(() => push?.({ id: 2, stream: "system", content: '!plan:{"steps":[{"title":"Step 1","status":"completed"},{"title":"Step 2","status":"completed"}]}', created_at: "2026-12-17T06:00:02Z" }));
    await waitFor(() => expect(screen.getByText("2/2")).toBeInTheDocument());

    // Compact mode skips settled runs.
    const compact = renderZh(<FreeModePlanDock compact runs={[replied]} directory={dir} config={TEST_CONFIG} />);
    expect(compact.container.querySelector('[data-slot="free-mode-plan-dock"]')).toBeNull();

    // Free mode hides run/pending cards; directed mode keeps them.
    const msgs = [makeMessage({ id: "m1", sequence: 1 }), makeMessage({ id: "m2", sequence: 2, author_kind: "agent", author_id: "a1", body: "完成" })];
    const freeView = renderZh(<MessageStream topic={makeTopic({ mode: "free" })} messages={msgs} workStates={[]} runs={[active, replied, silent]} operations={[]} directory={dir} currentUserId="u1" decidingId={null} decideFailure={null} onDecide={noop} onOpenSubtopic={noop} onDownload={noop} onPreviewAttachment={noop} hasEarlier={false} loadingEarlier={false} onLoadEarlier={noop} />);
    expect(freeView.container.querySelector("[data-run]")).toBeNull();
    freeView.unmount();

    const dirView = renderZh(<MessageStream topic={makeTopic({ mode: "directed" })} messages={msgs} workStates={[]} runs={[active, replied, silent]} operations={[]} directory={dir} currentUserId="u1" decidingId={null} decideFailure={null} onDecide={noop} onOpenSubtopic={noop} onDownload={noop} onPreviewAttachment={noop} hasEarlier={false} loadingEarlier={false} onLoadEarlier={noop} />);
    expect(dirView.container.querySelector('[data-run="r1"]')).not.toBeNull();
    expect(dirView.container.querySelector('[data-pending="run:r2"]')).not.toBeNull();
    const onActivate = vi.fn();
    renderZh(<AgentPresence who="atlas" state="idle" name="Atlas" onActivate={onActivate} activateLabel="Open" />);
    fireEvent.click(screen.getByRole("button", { name: /Atlas.*Open/ }));
    expect(onActivate).toHaveBeenCalledOnce();
  });
});

describe("Message delivery, rendering, pending replies, and SSE stall watchdog", () => {
  it("computes message deliveries/interruptible runs, renders markdown/elevation/pending replies, and checks clipboardFiles", async () => {
    const machines: Machine[] = [makeMachine({ id: "m1", tools: [{ tool: "cursor", installed: true, capabilities: [{ name: "append_input", status: "unsupported" }] }, { tool: "antigravity", installed: true, capabilities: [{ name: "append_input", status: "supported" }] }] as never })];
    const agents: Agent[] = [makeAgent({ id: "ag-cur", name: "CursorBot", machine_id: "m1", tool: "cursor" }), makeAgent({ id: "ag-agy", name: "AgyBot", machine_id: "m1", tool: "antigravity" })];
    const msg = makeMessage({ id: "msg-2", sequence: 2, state: "pending" });
    const work: WorkItem = { id: "w2", workspace_id: "ws-1", topic_id: "t1", round_id: "rd1", agent_id: "ag-cur", source_event_key: "k", triggers: ["mention"], trigger_message_id: "msg-2", input_watermark: 2, origin_user_id: "u1", state: "pending", created_at: "2026-12-08T08:00:00Z" };
    const curRun = makeRun("r-cur", { agent_id: "ag-cur", machine_id: "m1", attempts: [{ attempt_id: "a1", attempt_no: 1, state: "running", machine_id: "m1", tool: "cursor", tool_call_count: 0, created_at: "" } as never], inputs: [{ id: "in1", message_id: "msg-2", watermark: 2, mode: "queued", state: "delivered", created_at: "" }] });
    const agyRun = makeRun("r-agy", { agent_id: "ag-agy", machine_id: "m1", attempts: [{ attempt_id: "a2", attempt_no: 1, state: "running", machine_id: "m1", tool: "antigravity", tool_call_count: 0, created_at: "" } as never] });

    expect(deriveMessageDeliveries([msg], [work], [curRun], agents, machines, "u1").get("msg-2")).toEqual({ status: "queued", canWithdraw: true, blockingRunIds: ["r-cur"] });
    expect(interruptibleActiveRuns(makeTopic({ mode: "directed" }), [curRun, agyRun], agents, machines, ["ag-cur"])).toHaveLength(1);
    expect(interruptibleActiveRuns(makeTopic({ mode: "directed" }), [curRun, agyRun], agents, machines, ["ag-agy"])).toHaveLength(0);

    // MessageBody, usage formatters, presence merge, ElevationCard, PendingReplyItem, Composer interrupt.
    const { container: bodyC } = render(<MessageBody body={"用 `go test` 验证 **结果** @Static Reviewer\n<script>x</script>"} mentionNames={["Static Reviewer"]} />);
    expect(bodyC.querySelector("code")?.textContent).toBe("go test");
    expect(bodyC.querySelector(".mention")).toHaveTextContent("@Static Reviewer");
    expect(bodyC.querySelector("script")).toBeNull();

    expect(usageTotal({ input_tokens: 48200, cache_read_tokens: 41000, output_tokens: 4100 }).total).toBe(52300);
    expect([formatTokens(52300), formatDuration(108000), shortDigest("sha256:5acc7ba285a38e")]).toEqual(["52.3k", "1m 48s", "5acc7ba285"]);
    expect(applyRunState(new Map([["a1", { agentId: "a1", state: "thinking", sequence: 1, eventType: "run.started" }]]), [makeRun("r1", { state: "waiting" })]).get("a1")?.state).toBe("waiting");
    const op: Operation = { id: "op1", run_id: "r1", topic_id: "t1", agent_id: "a1", permission_point: "app.deploy", target_resource: "api", params_digest: "sha256:5acc7ba285a38e", summary_key: "elev.summary.deploy_rollout", state: "requested", requested_at: "2026-11-03T10:00:00Z", expires_at: "2026-11-03T11:00:00Z" };
    expect(applyPendingOperations(new Map(), [op], "t1").get("a1")?.state).toBe("waiting");

    const onDecide = vi.fn();
    const onInterrupt = vi.fn();
    const onWithdraw = vi.fn();
    const onSend = vi.fn().mockResolvedValue(true);
    const dir = buildDirectory(makeTopic(), [], agents);
    renderZh(
      <>
        <ElevationCard operation={op} agentName="Forge" onDecide={onDecide} />
        <MessageItem message={msg} directory={dir} currentUserId="u1" runs={[]} onDownload={noop} delivery={{ status: "queued", canWithdraw: true, blockingRunIds: ["r-cur"] }} onInterruptForMessage={onInterrupt} onWithdraw={onWithdraw} />
        <PendingReplyItem pending={{ key: "w1", agentId: "ag-cur", phase: "waiting", reasonKey: "chat.wait.machine_offline", runs: [] }} directory={dir} />
        <Composer directory={dir} presence={new Map()} sending={false} failure={null} activeRuns={1} onStop={noop} attachments={[]} onUpload={async () => undefined} onRemoveAttachment={noop} onSend={onSend} canInterrupt={() => true} restoreDraftRequest={{ text: "先停下来", seq: 1 }} onOpenSubtopic={noop} />
      </>,
    );
    fireEvent.click(screen.getByRole("button", { name: /同意本次/ }));
    expect(onDecide).toHaveBeenCalledWith("approved");
    fireEvent.click(screen.getByRole("button", { name: "立刻插入" }));
    expect(onInterrupt).toHaveBeenCalledWith(["r-cur"]);
    fireEvent.click(screen.getByRole("button", { name: "撤销" }));
    expect(onWithdraw).toHaveBeenCalledWith(msg);
    expect(screen.getByText("等待中 · 机器离线")).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "打断并发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("先停下来", [], "interrupt"));

    // pendingReplies + placePendingReplies + clipboardFiles.
    const rEarly = makeRun("r-early", { work_item_id: undefined, input_watermark: 0, state: "cancelled", created_at: "2026-12-08T05:00:00Z" });
    const rNow = makeRun("r-now", { work_item_id: undefined, input_watermark: 1, state: "running", created_at: "2026-12-08T06:00:01Z" });
    const placed = placePendingReplies(pendingReplies([rNow, rEarly], []), [makeMessage({ id: "m1", sequence: 1 })], { hasEarlier: false });
    expect([placed.before.map((p) => p.key), placed.tail.map((p) => p.key)]).toEqual([["run:r-early"], ["run:r-now"]]);
    expect(placePendingReplies(pendingReplies([rEarly], []), [makeMessage({ id: "m10", sequence: 10 })], { hasEarlier: true }).before).toEqual([]);
    const shot = new File(["png"], "s.png", { type: "image/png" });
    expect(clipboardFiles({ files: [shot], items: [] } as unknown as DataTransfer)).toEqual([shot]);
    expect(clipboardFiles(null)).toEqual([]);
  });

  it("enforces contract heartbeat timeout and stall watchdog reconnect/heartbeat/resetCount behavior", async () => {
    expect(eventStreamHeartbeatSeconds({ limits: { event_stream_heartbeat_seconds: 20 } })).toBe(20);
    expect(eventStreamStallTimeoutMs({ limits: { event_stream_heartbeat_seconds: 20 } })).toBe(20_000 * STALL_HEARTBEAT_PERIODS);
    expect(eventStreamHeartbeatSeconds({ limits: {} })).toBeNull();
    expect(eventStreamStallTimeoutMs({ limits: { event_stream_heartbeat_seconds: 0 } })).toBeNull();

    vi.useFakeTimers();
    let opts: { onStatus?: (s: string) => void; onFrame?: (f: unknown) => void } | null = null;
    mocks.streamWorkspaceEvents.mockImplementation((_c: unknown, next: typeof opts) => {
      opts = next;
      next?.onStatus?.("open");
      return hold();
    });

    const { result, unmount } = renderHook(() => useEventStream(TEST_CONFIG, true, { stallTimeoutMs: 3000 }));
    expect(result.current.status).toBe("open");

    // Heartbeat resets watchdog timer.
    await act(async () => { vi.advanceTimersByTime(2000); });
    await act(async () => { opts?.onFrame?.({ kind: "heartbeat", latestSequence: 0 }); });
    await act(async () => { vi.advanceTimersByTime(2000); });
    expect(result.current.status).toBe("open");

    // Duplicate reset frames increment resetCount.
    await act(async () => { opts?.onFrame?.({ kind: "reset", latestSequence: 12, reason: "subscriber_overflow" }); });
    await act(async () => { opts?.onFrame?.({ kind: "reset", latestSequence: 24, reason: "subscriber_overflow" }); });
    expect(result.current.resetCount).toBe(2);
    expect(result.current.cursor).toBe(24);

    // Silence beyond 3s triggers stall error and auto-reconnect after 2s.
    await act(async () => { vi.advanceTimersByTime(3500); });
    expect(result.current.status).toBe("error");
    expect(result.current.failure?.code).toBe("unavailable");
    await act(async () => { vi.advanceTimersByTime(2100); });
    expect(mocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    unmount();
  });
});
