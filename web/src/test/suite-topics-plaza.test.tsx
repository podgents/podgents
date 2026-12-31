import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { GENT_PRESETS, resolveAgentAvatar } from "@/components/gent/geometry";
import { AppFrame } from "@/components/shell/AppShell";
import { TopicDrawer } from "@/components/shell/TopicDrawer";
import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { DecisionLedgerDialog } from "@/components/topics/DecisionLedgerDialog";
import { MessageStream } from "@/components/topics/MessageStream";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import { TopicDecisions } from "@/components/topics/TopicDecisions";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { TopicResources } from "@/components/topics/TopicResources";
import { TopicStagePanel, type TopicStageAgentOption } from "@/components/topics/TopicStagePanel";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import { TopicConversationHeader } from "@/components/topics/conversation/TopicConversationHeader";
import { draftDecisionFromMessage, extractDecisionReferences, parseDecisionReferenceUrl } from "@/components/topics/decisionDisplay";
import { buildDirectory } from "@/components/topics/directory";
import { describeResourceLink } from "@/components/topics/resourceDisplay";
import type { RemoteStageController } from "@/hooks/useBot";
import { useTopicResources, type TopicResourcesState } from "@/hooks/useTopicResources";
import { useTopicRemoteStage, type UseTopicRemoteStageOptions } from "@/hooks/useTopicStage";
import { avatarPresets, emojiAvatar, iconAvatar, presetAvatar, uploadAvatar } from "@/lib/avatar";
import type { WorkGroup } from "@/lib/catalog";
import type { Message, Run, Topic, TopicDecision, TopicResource } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import type { Member } from "@/lib/identity";
import { RUN_NOTIFICATION_TYPES, type NotificationItem } from "@/lib/notifications";
import type { PresenceEntry, PresenceState } from "@/lib/presence";
import { navigate, parseRoute, sectionListPath, useRoute } from "@/lib/router";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import {
  CARD_GRID_GAP, CARD_ROW_UNIT, cardHeightForRows, clampCardSize, clampResizeDimension, defaultCardSize,
  packTopicGrid, readGridPreferences, readTopicLayout, resolveGridDropSlot, resolveGridResizeSnap,
  writeGridPreferences, writeTopicLayout,
} from "@/lib/topicLayout";
import { DEFAULT_PLAZA_FILTERS, canManagePlazaTopic, filterPlazaTopics, groupPlazaTopics } from "@/lib/topicPlaza";
import * as topicStageApi from "@/lib/topicStage";
import { botBrowserSessionName, readTopicStageDisplayMode, topicBrowserSessionName, writeTopicStageDisplayMode } from "@/lib/topicStage";
import { ConversationPage } from "@/pages/ConversationPage";
import { TopicPlazaPage } from "@/pages/TopicPlazaPage";
import { NotificationProvider, useOptionalNotifications } from "@/providers/notifications";
import { UnreadProvider, useUnread } from "@/providers/unread";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import type { EventEnvelope } from "@contracts/event-envelope";
import { typeInto } from "./editor";
import { makeAgent, makeAttachment, makeEnvelope, makeMember, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { installFetchMock, jsonResponse, mockObjectUrl, renderApp } from "./harness";

const apiMocks = vi.hoisted(() => ({
  listTopics: vi.fn(), getTopic: vi.fn(), listMessages: vi.fn(), listMessageLocations: vi.fn(), listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(), listTopicResources: vi.fn(), listOperations: vi.fn(), updateTopic: vi.fn(),
  postMessage: vi.fn(), createTopic: vi.fn(), startSubtopic: vi.fn(), fetchFileBlob: vi.fn(),
  createTopicDecision: vi.fn(), updateTopicDecision: vi.fn(), deleteTopicDecision: vi.fn(),
  listNotifications: vi.fn(), markNotificationsForLink: vi.fn(),
}));
const streamState = vi.hoisted(() => ({ events: [] as EventEnvelope[], cursor: 0 }));

vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  listTopics: (...a: unknown[]) => apiMocks.listTopics(...a), getTopic: (...a: unknown[]) => apiMocks.getTopic(...a),
  listMessageLocations: (...a: unknown[]) => apiMocks.listMessageLocations(...a),
  listMessages: (...a: unknown[]) => apiMocks.listMessages(...a), listTopicWorkItems: (...a: unknown[]) => apiMocks.listTopicWorkItems(...a),
  listTopicRuns: (...a: unknown[]) => apiMocks.listTopicRuns(...a), listTopicResources: (...a: unknown[]) => apiMocks.listTopicResources(...a),
  listOperations: (...a: unknown[]) => apiMocks.listOperations(...a), updateTopic: (...a: unknown[]) => apiMocks.updateTopic(...a),
  postMessage: (...a: unknown[]) => apiMocks.postMessage(...a), createTopic: (...a: unknown[]) => apiMocks.createTopic(...a),
  startSubtopic: (...a: unknown[]) => apiMocks.startSubtopic(...a), fetchFileBlob: (...a: unknown[]) => apiMocks.fetchFileBlob(...a),
  createTopicDecision: (...a: unknown[]) => apiMocks.createTopicDecision(...a), updateTopicDecision: (...a: unknown[]) => apiMocks.updateTopicDecision(...a),
  deleteTopicDecision: (...a: unknown[]) => apiMocks.deleteTopicDecision(...a),
  listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })), streamRunLogs: vi.fn(async () => undefined),
}));

vi.mock("@/lib/notifications", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/notifications")>()),
  listNotifications: (...a: unknown[]) => apiMocks.listNotifications(...a),
  markNotificationsForLink: (...a: unknown[]) => apiMocks.markNotificationsForLink(...a),
  streamNotifications: vi.fn(() => new Promise(() => undefined)),
}));

vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({ meta: null, loading: false, failure: null }),
  useEventStream: () => ({ status: "open", events: streamState.events, cursor: streamState.cursor, heartbeatAt: null, resetReason: null, failure: null, attempts: 0, retry: () => undefined }),
}));
vi.mock("@/hooks/useDelivery", () => ({ useApps: () => ({ data: [], loading: false, failure: null, reload: () => undefined }) }));
vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [makeAgent({ id: "a1", name: "Atlas", created_by: "u1" }), makeAgent({ id: "a2", name: "Static Reviewer", created_by: "u2" })], loading: false, failure: null, reload: () => undefined }),
  useMachines: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useDirectModels: () => ({ data: null, loading: false, failure: null, reload: () => undefined }),
  useModelService: () => ({ data: null, loading: false, failure: null, reload: () => undefined }),
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useProjects: () => ({ data: [{ id: "p1", name: "边缘网关" }], loading: false, failure: null, reload: () => undefined }),
}));
vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [{ user_id: "u1", display_name: "陈鹏", email: "u1@example.com", role: "admin" }, { user_id: "u2", display_name: "林汐", email: "u2@example.com", role: "member" }], loading: false, failure: null }),
}));
vi.mock("@/lib/session", () => {
  const session = { status: "authenticated", user: { id: "u1", display_name: "陈鹏", email: "u1@example.com" }, workspace: { id: "w1", name: "PodGents", role: "admin" }, config: { baseUrl: "", workspaceId: "w1", token: "tok" }, can: () => true };
  return { useSession: () => session, useOptionalSession: () => session };
});
vi.mock("@/components/shell/CommandPalette", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/components/shell/CommandPalette")>();
  return { ...actual, CommandPalette: () => null, useCommandShortcut: () => undefined };
});

const noop = () => undefined;
const CFG = { baseUrl: "", workspaceId: "w1", token: "tok" };

function baseTopics(): Topic[] {
  return [
    makeTopic({
      id: "t1", workspace_id: "w1", title: "集群网关限流改造", status: "in_progress", project_id: "p1", running_agents: ["a1"], updated_at: "2026-11-28T09:00:00Z",
      last_message: { kind: "agent", author_id: "a1", author_name: "Atlas", body_format: "markdown", excerpt: "已完成限流阈值评估", attachments: 0, sequence: 2, created_at: "2026-11-28T09:00:00Z" },
    }),
    makeTopic({ id: "t2", workspace_id: "w1", title: "日志采样成本优化", status: "todo", updated_at: "2026-11-28T08:00:00Z" }),
    makeTopic({ id: "t-done", workspace_id: "w1", title: "历史故障复盘归档", status: "done", updated_at: "2026-11-28T07:00:00Z" }),
  ];
}

function seedConversationStore(topics: Topic[], messagesByTopic: Record<string, Message[]> = {}) {
  const store = new Map(topics.map((t) => [t.id, { ...t }]));
  const msgs = new Map<string, Message[]>(Object.entries(messagesByTopic));
  apiMocks.listTopics.mockImplementation(async (_cfg: unknown, q?: { visibility?: string; participant_id?: string; parent_topic_id?: string }) => {
    let items = [...store.values()].filter((t) => (q?.parent_topic_id ? t.parent_topic_id === q.parent_topic_id : !t.parent_topic_id));
    if (q?.visibility === "public") items = items.filter((t) => t.visibility === "public");
    if (q?.participant_id) items = items.filter((t) => t.participants.some((p) => p.id === q.participant_id));
    return { items, has_more: false };
  });
  apiMocks.getTopic.mockImplementation(async (_cfg: unknown, id: string) => store.get(id) ?? [...store.values()][0]);
  apiMocks.listMessages.mockImplementation(async (_cfg: unknown, id: string) => ({ items: msgs.get(id) ?? [], has_more: false }));
  apiMocks.updateTopic.mockImplementation(async (_cfg: unknown, id: string, patch: Record<string, unknown>, ifMatch?: number) => {
    const cur = store.get(id) ?? [...store.values()][0]!;
    const next = { ...cur, ...patch, version: (ifMatch ?? cur.version) + 1 };
    store.set(id, next);
    return next;
  });
  apiMocks.postMessage.mockImplementation(async (_cfg: unknown, topicId: string, body: { body: string }) => {
    const list = msgs.get(topicId) ?? [];
    const created = makeMessage({ id: `m-${list.length + 1}`, topic_id: topicId, sequence: list.length + 1, body: body.body });
    msgs.set(topicId, [...list, created]);
    return created;
  });
}

function ConvHarness() {
  const route = useRoute();
  return (
    <>
      {route.name === "topics" ? (
        <ConversationPage topicId={route.id} creating={Boolean(route.creating)} forcedLayout={route.layout} />
      ) : (
        <div data-testid="elsewhere">{route.name}</div>
      )}
      <TopicDrawer />
    </>
  );
}

const renderConv = () => renderApp(<ConvHarness />, { locale: "zh-CN", withSession: false, withSidebar: true, withDrawer: true, withUnread: true, config: CFG, scope: "w1|u1" });

beforeEach(() => {
  vi.clearAllMocks();
  streamState.events = [];
  streamState.cursor = 0;
  window.localStorage.clear();
  window.history.replaceState(null, "", "#/topics/t1");
  Object.defineProperty(window, "innerWidth", { value: 1440, writable: true, configurable: true });
  mockObjectUrl("blob:topic-");
  apiMocks.listTopicWorkItems.mockResolvedValue([]);
  apiMocks.listTopicRuns.mockResolvedValue([]);
  apiMocks.listTopicResources.mockResolvedValue([]);
  apiMocks.listOperations.mockResolvedValue([]);
  apiMocks.fetchFileBlob.mockResolvedValue(new Blob(["png"], { type: "image/png" }));
  apiMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-new", title: "新话题" }));
  apiMocks.startSubtopic.mockImplementation(async (_cfg: unknown, id: string) => makeTopic({ id, parent_topic_id: "t1", started_at: "2026-11-28T09:30:00Z" }));
  seedConversationStore(baseTopics(), {
    t1: [makeMessage({ id: "m1", topic_id: "t1", author_kind: "agent", author_id: "a1", body: "已完成限流阈值评估，建议开启自适应令牌桶。" })],
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Topic grid layout engine and preferences", () => {
  it("computes default spans, dense packing, pinned displacement, subtopic clustering, resize snap, and drop hysteresis", () => {
    expect(defaultCardSize({ status: "in_progress" })).toEqual({ colSpan: 1, rowSpan: 2 });
    expect(defaultCardSize({ status: "done" })).toEqual({ colSpan: 1, rowSpan: 1 });
    expect(cardHeightForRows(1) * 2 + CARD_GRID_GAP).toBe(cardHeightForRows(2));

    const narrow = packTopicGrid([{ id: "a", colSpan: 2, rowSpan: 2 }, { id: "b", colSpan: 1, rowSpan: 1 }], 360);
    expect([narrow.cols, narrow.rects.b?.row]).toEqual([1, 2]);
    const dense = packTopicGrid([{ id: "a1", colSpan: 1, rowSpan: 2 }, { id: "d1", colSpan: 1, rowSpan: 1 }, { id: "a2", colSpan: 1, rowSpan: 2 }, { id: "d2", colSpan: 1, rowSpan: 1 }], 1100);
    expect([dense.cols, dense.rects.d2?.col, dense.rects.d2?.row]).toEqual([3, 1, 1]);
    const displaced = packTopicGrid([{ id: "a", colSpan: 1, rowSpan: 2, pinned: { col: 0, row: 0 } }, { id: "b", colSpan: 1, rowSpan: 2, pinned: { col: 0, row: 0 } }], 1100, { priorityId: "a" });
    expect([displaced.rects.a?.row, displaced.rects.b?.row]).toEqual([0, 2]);
    const clustered = packTopicGrid([{ id: "o", colSpan: 1, rowSpan: 2 }, { id: "p", colSpan: 1, rowSpan: 2, pinned: { col: 1, row: 0 } }, { id: "s", colSpan: 1, rowSpan: 1, clusterParentId: "p" }], 1100);
    expect(clustered.rects.s).toMatchObject({ col: 2, row: 0 });

    expect(readTopicLayout("w1:u1")).toBe("cards");
    writeTopicLayout("w1:u1", "split");
    expect(readTopicLayout("w1:u1")).toBe("split");
    expect(clampCardSize({ colSpan: 2, rowSpan: 9 as never })).toEqual({ colSpan: 2, rowSpan: 3 });
    writeGridPreferences("w1:u1", { sizes: { t1: { colSpan: 2, rowSpan: 3 } }, pinned: { t1: { col: 1, row: 0 } } });
    expect(readGridPreferences("w1:u1")).toEqual({ sizes: { t1: { colSpan: 2, rowSpan: 3 } }, pinned: { t1: { col: 1, row: 0 } } });

    const colW = 360;
    const mid12 = (cardHeightForRows(1) + cardHeightForRows(2)) / 2;
    const snapBase = { rawWidth: colW, originCol: 0, originSpan: 1 as const, currentColSpan: 1 as const, cols: 3, colWidth: colW, resizesWidth: false, resizesHeight: true, fromLeft: false, canResizeHorizontal: true };
    expect(resolveGridResizeSnap({ ...snapBase, rawHeight: mid12 + 24, currentRowSpan: 1 }).rowSpan).toBe(2);
    expect(resolveGridResizeSnap({ ...snapBase, rawHeight: mid12 - 10, currentRowSpan: 2 }).rowSpan).toBe(2);
    expect(resolveGridResizeSnap({ ...snapBase, rawWidth: colW * 1.6, rawHeight: cardHeightForRows(2), originCol: 2, currentRowSpan: 2, resizesWidth: true, resizesHeight: false, fromLeft: true })).toMatchObject({ col: 1, colSpan: 2 });

    const colStep = colW + CARD_GRID_GAP;
    expect(resolveGridDropSlot({ x: colStep * 5, y: (CARD_ROW_UNIT + CARD_GRID_GAP) * 10, colSpan: 2, cols: 3, colWidth: colW, maxRow: 4 })).toEqual({ col: 1, row: 4 });
    expect(resolveGridDropSlot({ x: colStep * 0.54, y: 0, colSpan: 1, cols: 3, colWidth: colW, maxRow: 4, currentSlot: { col: 0, row: 0 } })).toEqual({ col: 0, row: 0 });
    expect(resolveGridDropSlot({ x: colStep * 0.62, y: 0, colSpan: 1, cols: 3, colWidth: colW, maxRow: 4, currentSlot: { col: 0, row: 0 } })).toEqual({ col: 1, row: 0 });
    expect(clampResizeDimension(400, 220, 692)).toBe(400);
    expect(clampResizeDimension(100, 220, 692, 18)).toBeLessThan(220);
  });
});

describe("ConversationPage cards, drawer, split header, archive, return, and new-topic stage", () => {
  it("renders cards grid, handles drag-pin/unlock, quick reply, status, size matrix, reset, search shortcut, and drawer expand", async () => {
    renderConv();
    const grid = await screen.findByRole("region", { name: "话题平铺视图" });
    const card1 = within(grid).getByRole("article", { name: "集群网关限流改造" });
    const card2 = within(grid).getByRole("article", { name: "日志采样成本优化" });
    const cardDone = within(grid).getByRole("article", { name: "历史故障复盘归档" });
    expect(card1.closest("[data-topic-tile='t1']")).toHaveAttribute("data-row-span", "2");
    expect(cardDone.closest("[data-topic-tile='t-done']")).toHaveAttribute("data-row-span", "1");
    expect(card1.querySelector(".tc-running-border .tc-running-spinner")).toBeInTheDocument();
    await waitFor(() => expect(within(card1).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument());

    // Drag card2 to pin at (0, 0), then unlock.
    fireEvent(card2.querySelector(".tc-head")!, new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 460, clientY: 80 }));
    window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 60, clientY: 80 }));
    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, clientX: 60, clientY: 80 }));
    await waitFor(() => expect(readGridPreferences("w1:u1").pinned.t2).toEqual({ col: 0, row: 0 }));
    fireEvent.click(within(card2).getByRole("button", { name: "位置已固定，点击取消固定" }));
    await waitFor(() => expect(readGridPreferences("w1:u1").pinned.t2).toBeUndefined());

    // Quick reply + status + size matrix + reset.
    const input = within(card1).getByPlaceholderText("回复或输入 @ 提及…");
    fireEvent.change(input, { target: { value: "按方案推进" } });
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => expect(apiMocks.postMessage).toHaveBeenCalledWith(expect.anything(), "t1", expect.objectContaining({ body: "按方案推进" })));

    const statusBtn = within(card1).getByRole("button", { name: "状态 进行中" });
    statusBtn.focus();
    fireEvent.keyDown(statusBtn, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));
    await waitFor(() => expect(apiMocks.updateTopic).toHaveBeenCalledWith(expect.anything(), "t1", { status: "done" }, 1));

    const sizeBtn = within(card1).getByRole("button", { name: "卡片尺寸" });
    sizeBtn.focus();
    fireEvent.keyDown(sizeBtn, { key: "Enter" });
    fireEvent.click(await screen.findByRole("button", { name: "2 × 2" }));
    expect(readGridPreferences("w1:u1").sizes.t1).toEqual({ colSpan: 2, rowSpan: 2 });
    fireEvent.click(screen.getByRole("button", { name: "重置布局" }));
    expect(readGridPreferences("w1:u1")).toEqual({ sizes: {}, pinned: {} });

    // Search shortcut `/` and Escape clear.
    const search = screen.getByLabelText("搜索名称、参与者…");
    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).toBe(search);
    fireEvent.change(search, { target: { value: "限流" } });
    expect(screen.queryByRole("article", { name: "日志采样成本优化" })).toBeNull();
    fireEvent.keyDown(search, { key: "Escape" });
    expect(search).toHaveValue("");

    // Focus drawer -> expand to split view without overwriting cards preference.
    fireEvent.click(within(card1).getByRole("button", { name: "专注模式" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    fireEvent.click(await within(dialog).findByRole("button", { name: "在完整话题页打开" }));
    await waitFor(() => expect(window.location.hash).toBe("#/topics/t1?view=split"));
    expect(readTopicLayout("w1:u1")).toBe("cards");
  });

  it.each(["submit", "event"])("locks a historical form after an interaction via %s", async (source) => {
    writeTopicLayout("w1:u1", "split");
    vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} });
    const recent = makeMessage({ id: "recent", sequence: 900, body: "最新消息" });
    const neighbor = makeMessage({ id: "neighbor", sequence: 28, body: "带上演示机" });
    const old = makeMessage({ id: "old", sequence: 27, body: "彩排时间", blocks: [{
      id: "signup", type: "form", title: "出席情况", submit_label: "提交报名",
      fields: [{ name: "name", type: "text", label: "姓名", default: "沈言" }],
    }] });
    const interaction = {
      id: "i", message_id: old.id, block_id: "signup", kind: "form" as const, actor_id: "u1",
      created_at: old.created_at, updated_at: old.created_at, payload: { values: { name: "沈言" } },
    };
    const submitted = { ...old, interactions: [interaction] };
    const reply = makeMessage({ id: "reply", sequence: 901, body: "已报名" });
    installFetchMock([
      ["/messages/old/interactions/signup/submit", { message: submitted, interaction, reply_message: reply }],
      ["/messages/old", submitted],
    ]);
    apiMocks.getTopic.mockResolvedValue(makeTopic({ workspace_id: "w1", watermark: 900 }));
    apiMocks.listMessageLocations.mockResolvedValue({ items: [old], has_more: false });
    apiMocks.listMessages.mockImplementation(async (_config, _id, options) => ({
      items: options.toSequence ? [old, neighbor] : [recent], has_more: false,
    }));
    const page = renderConv();
    fireEvent.click(await screen.findByRole("button", { name: "话题内搜索" }));
    fireEvent.change(screen.getByRole("textbox", { name: "话题内搜索" }), { target: { value: "彩排" } });
    const submit = await screen.findByRole("button", { name: "提交报名" });
    if (source === "submit") {
      fireEvent.click(submit);
    } else {
      streamState.events = [makeEnvelope({ type: "message.interacted", sequence: 1, workspaceId: "w1", subject: { message_id: old.id } })];
      streamState.cursor = 1;
      page.rerender(<ConvHarness />);
    }
    await waitFor(() => expect(document.querySelector('[data-rich-block="form"]')).toHaveAttribute("data-state", "submitted"));
    expect(screen.queryByRole("button", { name: "提交报名" })).toBeNull();
    expect(screen.getByText("带上演示机")).toBeInTheDocument();
    expect(screen.queryByText("最新消息")).toBeNull();
    expect(screen.queryByText("已报名")).toBeNull();
    expect(apiMocks.listMessages.mock.calls.filter((call) => call[2].toSequence)).toHaveLength(1);
  });

  it("keeps search windows separate from live catch-up, reading progress and the original scroll position", async () => {
    writeTopicLayout("w1:u1", "split");
    vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} });
    const topic = makeTopic({ workspace_id: "w1", watermark: 900 });
    const recent = makeMessage({ id: "recent", sequence: 900, body: "原阅读位置" });
    const old = makeMessage({ id: "old", sequence: 27, body: "彩排时间" });
    const next = makeMessage({ id: "next", sequence: 700, body: "更新彩排时间" });
    const incoming = makeMessage({ id: "incoming", sequence: 901, body: "实时增量" });
    const context = makeMessage({ id: "context", sequence: 28, body: "带上演示机" });
    apiMocks.getTopic.mockImplementation(async () => ({ ...topic }));
    apiMocks.listMessageLocations.mockResolvedValue({ items: [old, next], has_more: false });
    apiMocks.listMessages.mockImplementation(async (_config, _id, options) => {
      if (options.toSequence) return { items: options.toSequence < 700 ? [old, context] : [next], has_more: false };
      return { items: options.afterSequence === 900 ? [incoming] : [recent], has_more: false };
    });
    const page = renderConv();
    await screen.findByText("原阅读位置");
    const viewport = document.querySelector<HTMLElement>(".chat-stream")!;
    Object.defineProperties(viewport, { scrollHeight: { value: 1200 }, clientHeight: { value: 500 } });
    viewport.scrollTo = vi.fn();
    viewport.scrollTop = 380;
    const rectOf = (top: number, height: number, width = 600): DOMRect =>
      ({ top, bottom: top + height, left: 0, right: width, width, height, x: 0, y: top, toJSON: () => ({}) }) as DOMRect;
    const rectSpy = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this === viewport) return rectOf(0, 500);
      if (this.dataset.messageId === "recent") return rectOf(380 - viewport.scrollTop, 120);
      if (this.dataset.messageId === "incoming") return rectOf(1000 - viewport.scrollTop, 120);
      return rectOf(0, 0, 0);
    });
    try {
      const read = () => JSON.parse(localStorage.getItem("podgents.topicRead.w1|u1")!).seen.t1;
      expect(read()).toBe(900);
      fireEvent.click(screen.getByRole("button", { name: "话题内搜索" }));
      const input = screen.getByRole("textbox", { name: "话题内搜索" });
      fireEvent.change(input, { target: { value: "彩排时间" } });
      await screen.findByText("1/2");
      expect(document.querySelector('[data-search-hit="current"]')).toHaveTextContent("彩排时间");
      expect(screen.getByText("带上演示机")).toBeInTheDocument();
      expect(apiMocks.listMessageLocations).toHaveBeenCalledWith(CFG, "t1", "彩排时间", 0, expect.any(AbortSignal));
      expect(apiMocks.listMessages.mock.calls.map((call) => call[2])).toEqual([
        { afterSequence: 800, limit: 100 },
        { afterSequence: 14, toSequence: 39, limit: 25 },
      ]);
      fireEvent.keyDown(input, { key: "Enter", isComposing: true });
      fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
      fireEvent.keyDown(input, { key: "Escape", keyCode: 229 });
      expect(screen.getByText("1/2")).toBeInTheDocument();
      fireEvent.keyDown(input, { key: "Enter" });
      await screen.findByText("2/2");
      expect(document.querySelector('[data-search-hit="current"]')).toHaveTextContent("更新彩排时间");
      fireEvent.click(screen.getByRole("button", { name: "上一个匹配项" }));
      await screen.findByText("1/2");

      topic.watermark = 901;
      streamState.events = [makeEnvelope({ type: "message.created", sequence: 1, workspaceId: "w1" })];
      streamState.cursor = 1;
      page.rerender(<ConvHarness />);
      await waitFor(() => expect(apiMocks.listMessages.mock.calls.at(-1)?.[2]).toEqual({ afterSequence: 900, limit: 100 }));
      expect(read()).toBe(900);
      expect(screen.queryByText("实时增量")).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "返回原阅读位置" }));
      expect(screen.getByText("实时增量")).toBeInTheDocument();
      expect(viewport.scrollTop).toBe(380);
      expect(read()).toBe(900);
      fireEvent.scroll(viewport, { target: { scrollTop: 700 } });
      await waitFor(() => expect(read()).toBe(901));
    } finally {
      rectSpy.mockRestore();
    }
  });

  it("supports split header layering, detail toggle, archive, return memory, failure state, and new-topic stage", async () => {
    writeTopicLayout("w1:u1", "split");
    const view = renderConv();
    await waitFor(() => expect(screen.getByRole("heading", { name: "集群网关限流改造" })).toBeInTheDocument());
    const head = document.querySelector(".chat-head") as HTMLElement;
    expect(within(head).queryByText("公开")).toBeNull();
    expect(within(head).queryByText("边缘网关")).toBeNull();

    // Detail starts collapsed and toggles open inline at 1440px.
    const detailToggle = screen.getByRole("button", { name: "详情" });
    expect(detailToggle).toHaveAttribute("aria-pressed", "false");
    fireEvent.click(detailToggle);
    expect(detailToggle).toHaveAttribute("aria-pressed", "true");

    // Archive current topic returns to unselected #/topics and clears lastTopic.
    const rail = screen.getByRole("complementary", { name: "话题" });
    fireEvent.click(within(within(rail).getByText("集群网关限流改造").closest(".tl-item") as HTMLElement).getByRole("button", { name: "归档" }));
    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBeNull();

    // Opening t2, waiting for load so lastTopic persists, navigating away and back restores t2.
    fireEvent.click(within(rail).getByText("日志采样成本优化"));
    expect(await screen.findByRole("heading", { level: 1, name: "日志采样成本优化" })).toBeInTheDocument();
    act(() => navigate("agents"));
    expect(await screen.findByTestId("elsewhere")).toBeInTheDocument();
    act(() => navigate("topics"));
    await waitFor(() => expect(window.location.hash).toBe("#/topics/t2"));

    // New topic stage (#/topics/new) creates inline.
    expect(parseRoute("#/topics/new")).toEqual({ name: "topics", id: null, creating: true });
    fireEvent.click(screen.getByRole("button", { name: "新话题" }));
    await waitFor(() => expect(window.location.hash).toBe("#/topics/new"));
    expect(screen.getByRole("heading", { name: "陈鹏，想聊点什么？" })).toBeInTheDocument();
    typeInto(screen.getByRole("textbox", { name: "首条内容" }), "重构话题页体验");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(window.location.hash).toBe("#/topics/t-new"));
    view.unmount();

    // Missing deep link shows error without saving lastTopic and hides detail skeleton.
    apiMocks.getTopic.mockRejectedValueOnce(new ApiFailure({ code: "not_found", message_key: "error.not_found", retryable: false, schema_version: "v1" }));
    window.localStorage.removeItem("podgents.lastTopic:w1:u1");
    window.history.replaceState(null, "", "#/topics/gone");
    renderConv();
    expect(await screen.findByText("没有找到这个资源")).toBeInTheDocument();
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBeNull();
    expect(document.querySelector('[data-slot="topic-detail-skeleton"]')).toBeNull();
  });

  it("caps header presence chips at 4 with +N overflow and keeps Stop All outside .presence", () => {
    const agents = Array.from({ length: 6 }, (_, i) => makeAgent({ id: `ag-${i + 1}`, name: `助手${i + 1}` }));
    const states: PresenceState[] = ["thinking", "working", "done", "idle", "silent", "error"];
    const presence = new Map<string, PresenceEntry>(
      agents.map((a, i) => [a.id, { agentId: a.id, state: states[i]!, sequence: i, eventType: "run.updated" }]),
    );
    const topic = makeTopic({
      id: "t-pres", title: "并发执行",
      participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }, ...agents.map((a) => ({ kind: "agent" as const, id: a.id, name: a.name, role: "member" as const }))],
    });
    renderApp(
      <TopicConversationHeader
        showNewStage={false} embedded={false} compactRail={false} compactDetail={false} railOpen={false} topic={topic}
        parentTopicId={null} currentUserId="u1" canManage statusUpdating={false} renaming={false} titleDraft=""
        userParticipants={[topic.participants[0]!]} agentParticipants={topic.participants.filter((p) => p.kind === "agent")}
        directory={buildDirectory(topic, [], agents)} presence={presence} latestRunByAgent={new Map()}
        runs={[{ id: "r1", topic_id: "t-pres", agent_id: "ag-1", state: "running" } as Run]} cancellingAll={false}
        hasStageAgents={false} stageButtonPressed={false} stageHasLiveDot={false} stageHasPendingTakeover={false}
        decisionsOpen={false} activeDecisionCount={0} searching={false} query="" navigation={{ position: 0, count: 0, loading: false, failed: false, move: noop, retry: noop }}
        detailActive={false} waitingDetail={() => undefined} onSelectTopic={noop} onChangeStatus={noop} onTitleDraftChange={noop}
        onCommitTitle={noop} onCancelRename={noop} onStartRename={noop} onOpenRun={noop} onCancelAll={noop} onToggleStage={noop}
        onOpenDecisions={noop} onToggleSearch={noop} onQueryChange={noop} onCloseSearch={noop} onToggleDetail={noop}
      />,
      { locale: "zh-CN", withSession: false, withSidebar: true },
    );
    const titleEl = document.querySelector(".chat-title") as HTMLElement;
    expect(titleEl.querySelectorAll(".pres")).toHaveLength(4);
    expect(titleEl.querySelector(".pres-more")).toHaveTextContent("+2");
    expect(screen.getByRole("button", { name: "停止全部" }).closest(".presence")).toBeNull();
  });
});

describe("Topic Plaza Kanban, filters, and unified drawer", () => {
  it("parses plaza route, filters/groups topics, enforces permissions, drags across lanes, and opens drawer", async () => {
    expect(parseRoute("http://localhost/#/topics/plaza")).toEqual({ name: "topic-plaza" });
    expect(sectionListPath({ name: "topic-plaza" })).toBeNull();

    const plazaTopics: Topic[] = [
      makeTopic({ id: "p-todo", workspace_id: "w1", title: "重构部署流水线日志", status: "todo", project_id: "p1" }),
      makeTopic({
        id: "p-other", workspace_id: "w1", title: "多集群告警降噪策略", status: "in_progress", created_by: "u2",
        owner: { kind: "user", id: "u2", name: "林汐" },
        participants: [{ kind: "user", id: "u2", name: "林汐", role: "owner" }, { kind: "agent", id: "a2", name: "Static Reviewer", role: "member" }],
        running_agents: ["a2"],
      }),
      makeTopic({ id: "p-cancel", workspace_id: "w1", title: "旧版 Webhook 迁移方案", status: "cancelled" }),
      makeTopic({ id: "p-priv", workspace_id: "w1", title: "我的私密草稿", status: "todo", visibility: "private" }),
    ];

    const pub = filterPlazaTopics(plazaTopics, DEFAULT_PLAZA_FILTERS, "u1", (id) => (id === "p1" ? "边缘网关" : undefined));
    expect(pub.map((t) => t.id)).not.toContain("p-priv");
    expect(groupPlazaTopics(pub).todo).toHaveLength(1);
    expect(canManagePlazaTopic(plazaTopics[0]!, "u1", [])).toBe(true);
    expect(canManagePlazaTopic(plazaTopics[1]!, "u1", [])).toBe(false);

    seedConversationStore(plazaTopics, { "p-other": [makeMessage({ id: "pm1", topic_id: "p-other", author_id: "u2", body: "把高频抖动告警自动收敛" })] });
    renderApp(<><TopicPlazaPage /><TopicDrawer /></>, { locale: "zh-CN", withSession: false, withDrawer: true, withUnread: true, config: CFG, scope: "w1|u1" });

    expect(await screen.findByText("多集群告警降噪策略")).toBeInTheDocument();
    expect(screen.queryByText("我的私密草稿")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "已取消" }));
    expect(await screen.findByText("旧版 Webhook 迁移方案")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "1 运行中" }));
    expect(screen.queryByText("重构部署流水线日志")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "1 运行中" }));

    // Drag manageable card to Done lane.
    const myCard = screen.getByText("重构部署流水线日志").closest("article") as HTMLElement;
    const otherCard = screen.getByText("多集群告警降噪策略").closest("article") as HTMLElement;
    expect(myCard).toHaveAttribute("draggable", "true");
    expect(otherCard).toHaveAttribute("draggable", "false");
    const doneLane = screen.getByRole("region", { name: "已完成" });
    const dt = { effectAllowed: "move", dropEffect: "move", setData: vi.fn(), getData: () => "p-todo" };
    fireEvent.dragStart(myCard, { dataTransfer: dt });
    fireEvent.dragOver(doneLane, { dataTransfer: dt });
    fireEvent.drop(doneLane, { dataTransfer: dt });
    await waitFor(() => expect(apiMocks.updateTopic).toHaveBeenCalledWith(expect.anything(), "p-todo", { status: "done" }, 1));

    // Non-managed card opens read-only status drawer, supports reply, closes on Escape, then switches to Mine scope.
    fireEvent.click(otherCard);
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("把高频抖动告警自动收敛")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: /^状态/ })).toBeNull();
    typeInto(within(dialog).getByRole("textbox"), "一起看规则");
    fireEvent.click(within(dialog).getByRole("button", { name: "发送" }));
    await waitFor(() => expect(apiMocks.postMessage).toHaveBeenCalledWith(expect.anything(), "p-other", expect.objectContaining({ body: "一起看规则" })));
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "我参与的" }));
    expect(await screen.findByText("我的私密草稿")).toBeInTheDocument();
  });
});

describe("TopicRail filters, subtopics, stage, decisions, resources, unread, dialogs, and avatars", () => {
  it("combines TopicRail filters with AND logic and handles pinned/archived rows and quick filters", async () => {
    const now = new Date().toISOString();
    const items = [
      makeTopic({ id: "f1", title: "接入新机器", status: "in_progress", pending_work: 2, project_id: "p1" }),
      makeTopic({ id: "f2", title: "私有讨论", status: "in_progress", visibility: "private" }),
      makeTopic({ id: "f3", title: "置顶项", status: "done", pinned_at: now }),
      makeTopic({ id: "f4", title: "归档项", status: "done", archived_at: now }),
    ];
    renderApp(
      <TopicRailHarness
        topics={items} selectedId={null} loading={false} currentUserId="u1"
        projectName={(id) => (id === "p1" ? "基础设施" : undefined)}
        onSelect={noop} onNew={noop} hasMore={false} loadingMore={false} onLoadMore={noop}
        canManage={() => true} onSetPinned={vi.fn().mockResolvedValue(undefined)} onSetArchived={vi.fn().mockResolvedValue(undefined)}
      />,
      { locale: "zh-CN", withSession: false },
    );
    expect(screen.queryByText("归档项")).toBeNull();
    expect(screen.getByText("置顶项").closest(".tl-item")).toHaveAttribute("data-pinned", "true");

    fireEvent.click(screen.getByRole("button", { name: "筛选话题" }));
    const dlg = await screen.findByRole("dialog");
    fireEvent.click(within(dlg).getByRole("button", { name: "进行中" }));
    fireEvent.click(within(dlg).getByRole("button", { name: "公开" }));
    expect(screen.getByText("接入新机器")).toBeInTheDocument();
    expect(screen.queryByText("私有讨论")).toBeNull();
    fireEvent.click(within(dlg).getByRole("button", { name: "清除筛选" }));
    fireEvent.keyDown(dlg, { key: "Escape" });

    fireEvent.click(within(screen.getByRole("group", { name: "快速筛选" })).getByRole("button", { name: "已归档" }));
    expect(screen.getByText("归档项")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "恢复" })).toBeInTheDocument();
  });

  it("handles dormant subtopics, start banner, parent completion notices, and TopicStage WebSocket takeover", async () => {
    const dormant = makeTopic({ id: "c1", parent_topic_id: "p1", status: "todo", started_at: undefined, creator: { kind: "user", id: "u1", name: "Alice" } as never });
    expect(isDormantSubtopic(dormant)).toBe(true);
    expect(canStartSubtopic(dormant, "u1")).toBe(true);
    expect(canStartSubtopic(dormant, "u2")).toBe(false);
    expect(isDormantSubtopic({ ...dormant, status: "done" })).toBe(false);

    const onStart = vi.fn();
    const onOpen = vi.fn();
    const parent = makeTopic({
      id: "p1",
      subtopics: [{ id: "c1", title: "拆分登录", visibility: "public", status: "done", mode: "free", owner: { kind: "agent", id: "a1", name: "Atlas" }, created_at: "2026-11-11T06:00:00Z" }],
      subtopic_progress: { total: 1, todo: 0, in_progress: 0, awaiting_feedback: 0, done: 1, cancelled: 0 },
    });
    const dir = buildDirectory(parent, [], [makeAgent({ id: "a1", name: "Atlas" })]);
    const notice = makeMessage({ id: "n1", topic_id: "p1", author_kind: "system", author_id: "system", body: "", mentions: ["a1"], meta: { type: "subtopic_event", reason: "done", child_topic_id: "c1", child_status: "done" } as never });
    const subView = renderApp(
      <>
        <SubtopicStartBanner canStart starting={false} onStart={onStart} />
        <MessageStream topic={parent} messages={[notice]} workStates={[]} runs={[]} operations={[]} directory={dir} currentUserId="u1" decidingId={null} decideFailure={null} onDecide={noop} onOpenSubtopic={onOpen} onDownload={noop} onPreviewAttachment={noop} hasEarlier={false} loadingEarlier={false} onLoadEarlier={noop} />
        <TopicDetail topic={parent} directory={dir} runs={[]} runHistory={{ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }} onOpenRun={noop} onStatusChange={noop} onOpenSubtopic={noop} onInvite={noop} onConclusion={noop} />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    fireEvent.click(screen.getByRole("button", { name: "开始讨论" }));
    expect(onStart).toHaveBeenCalledOnce();
    expect(screen.getByText("「拆分登录」已完成")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "打开子话题" }));
    expect(onOpen).toHaveBeenCalledWith("c1");
    expect(screen.getByText("1 / 1 已完成")).toBeInTheDocument();
    subView.unmount();

    // TopicStage display mode + panel/window + WebSocket takeover queuing.
    expect(readTopicStageDisplayMode()).toBe("embedded");
    writeTopicStageDisplayMode("window");
    expect(readTopicStageDisplayMode()).toBe("window");
    expect(topicBrowserSessionName("394662f9-ca22-4691-a1b1-084c61d5634e", "849c4ce4-959c-4dd1-a814-2514e6e82485")).toBe("topic-394662f9-849c4ce4");
    expect(botBrowserSessionName("849c4ce4-959c-4dd1-a814-2514e6e82485")).toBe("bot-849c4ce4959c");

    const stageAgents: TopicStageAgentOption[] = [{ id: "a1", name: "Gemini Neon", active: true, virtualDesktopEnabled: true, machineName: "mac", machineState: "online" }];
    const remote: RemoteStageController = {
      supported: true, unsupportedReason: null, active: true, connectionState: "open", streamState: "live", sessionName: "s1",
      machineName: "mac", viewerCount: 1, controller: null, youAreController: false, frame: null, frameUrl: "", frameTitle: "",
      frameWidth: 0, frameHeight: 0, errorReason: null, controlBusy: false, screenshotBusy: false,
      acquireControl: vi.fn(), releaseControl: vi.fn(), sendInput: vi.fn(), requestScreenshot: vi.fn(), saveScreenshot: vi.fn(async () => "a.jpg"), reconnect: vi.fn(),
    };
    const onMode = vi.fn();
    const onDock = vi.fn();
    renderApp(
      <>
        <TopicStagePanel agents={stageAgents} selectedAgentId="a1" onSelectAgent={noop} displayMode="embedded" onDisplayModeChange={onMode} surface="browser" surfaces={["browser", "virtual", "desktop"]} onSurfaceChange={noop} remoteStage={remote} onExpand={noop} onSaveScreenshot={noop} onClose={noop} />
        <TopicStageWindow presentation="floating" topicTitle="浮窗" agent={stageAgents[0]!} agents={stageAgents} onSelectAgent={noop} surface="browser" surfaces={["browser"]} onSurfaceChange={noop} remoteStage={remote} onDockEmbedded={onDock} onToggleExpanded={noop} onSaveScreenshot={noop} onClose={noop} />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    fireEvent.click(screen.getByRole("tab", { name: "窗口" }));
    expect(onMode).toHaveBeenCalledWith("window");
    fireEvent.click(screen.getByRole("button", { name: "内嵌" }));
    expect(onDock).toHaveBeenCalledOnce();

    class FakeWS {
      static CONNECTING = 0; static OPEN = 1; static CLOSED = 3;
      static instances: FakeWS[] = [];
      readyState = 0; sent: string[] = [];
      listeners = new Map<string, Array<(e: unknown) => void>>();
      constructor() { FakeWS.instances.push(this); }
      addEventListener(t: string, cb: (e: unknown) => void) { this.listeners.set(t, [...(this.listeners.get(t) ?? []), cb]); }
      send(d: string) { this.sent.push(d); }
      close() { this.readyState = 3; }
      open() { this.readyState = 1; this.listeners.get("open")?.forEach((cb) => cb({})); }
    }
    vi.stubGlobal("WebSocket", FakeWS);
    vi.spyOn(topicStageApi, "createTopicStageTicket").mockResolvedValue({
      ticket: "tkt", websocket_path: "/ws/stage", machine_id: "m1", machine_name: "mac", session_name: "__virtual_desktop__",
    });
    const { result, rerender } = renderHook((p: UseTopicRemoteStageOptions) => useTopicRemoteStage(p), {
      initialProps: { config: TEST_CONFIG, topicId: "t1", agentId: "a1", sessionName: "topic-t1-a1", supported: false, active: false, expanded: false },
    });
    act(() => result.current.acquireControl("tk-vd", "__virtual_desktop__", "bot-2"));
    rerender({ config: TEST_CONFIG, topicId: "t1", agentId: "bot-2", sessionName: "__virtual_desktop__", supported: true, active: true, expanded: true });
    await waitFor(() => expect(FakeWS.instances).toHaveLength(1));
    act(() => FakeWS.instances[0]!.open());
    expect(FakeWS.instances[0]!.sent).toEqual([JSON.stringify({ type: "control_acquire", takeover_id: "tk-vd" })]);
  });

  it("handles decisions helpers, sidebar/ledger/editor dialogs, and resource display/hook lifecycle", async () => {
    expect(extractDecisionReferences("看 [PR](https://github.com/podgents/podgents/pull/165)\n```\nhttps://ignored.test\n```\n`https://inline.test`")).toHaveLength(1);
    expect(parseDecisionReferenceUrl("javascript:alert(1)")).toBeNull();
    expect(draftDecisionFromMessage(makeMessage({ id: "m9", sequence: 9, body: "### 结论：7天\nhttps://github.com/podgents/podgents/pull/165" }), "u1").title).toBe("结论：7天");
    expect(describeResourceLink({ url: "https://github.com/podgents/podgents/pull/128" })).toMatchObject({ kind: "pull_request", title: "podgents/podgents#128" });
    expect(describeResourceLink({ url: "https://github.com/podgents/podgents/commit/9f8a7b6c5d4e" })).toMatchObject({ kind: "commit", title: "podgents/podgents@9f8a7b6" });

    const dec: TopicDecision = {
      id: "d1", workspace_id: "ws-1", topic_id: "t1", title: "采用独立表", rationale: "清晰", status: "active",
      decided_by: { kind: "user", id: "u1", name: "Alice" }, decided_at: "2026-12-14T08:00:00Z",
      source_topic_id: "t1", source_message_id: "m14", source_sequence: 14, source_kind: "message", source_excerpt: "原话",
      references: [], created_by: { kind: "user", id: "u1", name: "Alice" }, created_at: "2026-12-14T08:00:00Z", updated_at: "2026-12-14T08:00:00Z",
    };
    apiMocks.updateTopicDecision.mockResolvedValueOnce({ ...dec, rationale: "仅更新理由" });
    const onJump = vi.fn();
    const dir = buildDirectory(null, [makeMember({ user_id: "u1", display_name: "Alice" })], []);
    const decState = { items: [dec], loading: false, failed: false, settled: true, reload: noop, upsert: noop, remove: noop, scope: "s" };
    const resItems: TopicResource[] = [
      { kind: "file", created_at: "2026-11-17T00:00:00Z", file: makeAttachment({ file_id: "f1", name: "a.zip", content_type: "application/zip" }) },
      { kind: "link", created_at: "2026-11-17T00:00:00Z", link: { url: "https://github.com/podgents/podgents/pull/128" } },
    ];
    const resState: TopicResourcesState = { items: resItems, loading: false, failed: false, settled: true, reload: noop };

    const sideView = renderApp(
      <>
        <TopicDecisions state={decState} directory={dir} onCreate={noop} onOpenAll={noop} onJumpToSource={onJump} />
        <TopicResources state={resState} config={TEST_CONFIG} onPreview={noop} onDownload={noop} />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    fireEvent.click(screen.getByRole("button", { name: "定位原话 #14" }));
    expect(onJump).toHaveBeenCalledWith(expect.objectContaining({ id: "d1" }));
    sideView.unmount();

    const ledgerState = { ...decState, items: [dec, { ...dec, id: "d2", title: "旧方案", status: "superseded" as const }] };
    const ledgerView = renderApp(<DecisionLedgerDialog open onClose={noop} state={ledgerState} directory={dir} onCreate={noop} onEdit={noop} onJumpToSource={onJump} />, { locale: "zh-CN", withSession: false });
    expect(screen.getByRole("tab", { name: /全部/ })).toBeInTheDocument();
    ledgerView.unmount();

    const editorView = renderApp(<DecisionEditorDialog open config={TEST_CONFIG} topicId="t1" topicTitle="T" currentUserId="u1" people={[{ kind: "user", id: "u1", name: "Alice" }]} decision={dec} draft={null} onClose={noop} onSaved={noop} onDeleted={noop} />, { locale: "zh-CN", withSession: false });
    fireEvent.change(screen.getByLabelText("原因"), { target: { value: "仅更新理由" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiMocks.updateTopicDecision).toHaveBeenCalledTimes(1));
    expect(apiMocks.updateTopicDecision.mock.calls[0]?.[3]).not.toHaveProperty("source_excerpt");
    editorView.unmount();

    const resDlg = renderApp(<ResourceDialog open onClose={noop} state={resState} config={TEST_CONFIG} onPreview={noop} onDownload={noop} />, { locale: "zh-CN", withSession: false });
    fireEvent.click(screen.getByRole("tab", { name: /链接/ }));
    expect(document.querySelectorAll('[data-slot="attachment"][data-kind="link"]')).toHaveLength(1);
    resDlg.unmount();

    const resolvers: Array<(v: TopicResource[]) => void> = [];
    apiMocks.listTopicResources.mockImplementation((_c: unknown, _id: unknown, signal?: AbortSignal) =>
      new Promise<TopicResource[]>((resolve, reject) => {
        resolvers.push(resolve);
        signal?.addEventListener("abort", () => reject(Object.assign(new Error("aborted"), { name: "AbortError" })));
      }),
    );
    const hook = renderHook(({ id, k }) => useTopicResources(TEST_CONFIG, id, k), { initialProps: { id: "t1", k: "m1" } });
    expect(hook.result.current.settled).toBe(false);
    hook.rerender({ id: "t1", k: "m2" });
    await waitFor(() => expect(resolvers).toHaveLength(2));
    await act(async () => { resolvers[1]!(resItems); });
    expect(hook.result.current.settled).toBe(true);
    hook.rerender({ id: "t2", k: "m1" });
    expect(hook.result.current.settled).toBe(false);
  });

  it("tracks unread watermarks, marks topic run notifications read, enforces dialog defaults/invites, and resolves all 32 Gent avatars", async () => {
    apiMocks.listTopics.mockResolvedValue({ items: [makeTopic({ id: "a", watermark: 5 })], has_more: false });
    function UnreadProbe() {
      const u = useUnread();
      return <div><span data-testid="uc">{u.count}</span><button type="button" onClick={() => u.markRead("a", 6)}>mark</button></div>;
    }
    const uView = renderApp(
      <UnreadProvider config={CFG} scope="w1|u1" stallTimeoutMs={null} enabled>
        <UnreadProbe />
        <AppFrame active="apps" crumbs={["空间"]} routeKey="apps:1"><div /></AppFrame>
      </UnreadProvider>,
      { locale: "zh-CN", withSession: false },
    );
    await waitFor(() => expect(apiMocks.listTopics).toHaveBeenCalledTimes(1));
    apiMocks.listTopics.mockResolvedValue({ items: [makeTopic({ id: "a", watermark: 6 })], has_more: false });
    streamState.events = [makeEnvelope({ type: "message.created", sequence: 1, topicId: "a" })];
    streamState.cursor = 1;
    uView.rerender(
      <UnreadProvider config={CFG} scope="w1|u1" stallTimeoutMs={null} enabled>
        <UnreadProbe />
        <AppFrame active="apps" crumbs={["空间"]} routeKey="apps:1"><div /></AppFrame>
      </UnreadProvider>,
    );
    await waitFor(() => expect(screen.getByTestId("uc")).toHaveTextContent("1"));
    expect(screen.getAllByRole("link").find((n) => n.textContent?.includes("话题"))?.querySelector(".bg-brand-500")).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "mark" }));
    expect(screen.getByTestId("uc")).toHaveTextContent("0");
    uView.unmount();

    apiMocks.listNotifications.mockResolvedValue({
      items: [
        { sequence: 1, id: "n1", category: "run", type: "agent.run_succeeded", severity: "success", title: "done", body: "t", link: "topics/t-1", created_at: "2026-11-18T02:00:00Z" },
        { sequence: 2, id: "n2", category: "agent", type: "agent.operation_requested", severity: "info", title: "op", body: "t", link: "topics/t-1", created_at: "2026-11-18T02:00:00Z" },
      ] satisfies NotificationItem[],
      unread: 2, cursor: 2, has_more: false,
    });
    apiMocks.markNotificationsForLink.mockResolvedValue({ unread: 1 });
    function NotifProbe() {
      const n = useOptionalNotifications();
      return <button type="button" onClick={() => void n?.markLinkRead("topics/t-1", RUN_NOTIFICATION_TYPES)}>read-n:{n?.unread}</button>;
    }
    const nView = renderApp(<NotificationProvider config={CFG} scope="w1|u1"><NotifProbe /></NotificationProvider>, { locale: "zh-CN", withSession: false });
    await waitFor(() => expect(screen.getByRole("button", { name: "read-n:2" })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "read-n:2" }));
    await waitFor(() => expect(apiMocks.markNotificationsForLink).toHaveBeenCalledWith(CFG, "topics/t-1", RUN_NOTIFICATION_TYPES));
    nView.unmount();

    const agents = [makeAgent({ id: "a1", name: "开发助手", enabled: true, can_use: true }), makeAgent({ id: "a2", name: "停用助手", enabled: false, can_use: true })];
    const members: Member[] = [{ user_id: "u1", display_name: "陈鹏", role: "admin", app_ids: [] }, { user_id: "u2", display_name: "苏禾", role: "member", app_ids: [] }];
    const groups: WorkGroup[] = [{ id: "g1", name: "可用组", members: [{ id: "a1", name: "开发助手", enabled: true, available: true }], routing_rules: [] } as unknown as WorkGroup];
    const dView = renderApp(<NewTopicDialog open config={CFG} currentUserId="u1" agents={agents} members={members} groups={groups} projects={[]} onClose={noop} onCreated={noop} />, { locale: "zh-CN", withSession: false });
    expect(screen.queryByRole("textbox", { name: /标题/ })).toBeNull();
    typeInto(screen.getByRole("textbox", { name: /首条内容/ }), "自动标题测试");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(apiMocks.createTopic.mock.calls[0]?.[1]).toMatchObject({ mode: "free", visibility: "public" });
    expect(apiMocks.createTopic.mock.calls[0]?.[1].title).toBeUndefined();
    dView.unmount();

    const pView = renderApp(
      <ParticipantDialog open config={CFG} topic={makeTopic({ id: "t1", visibility: "private", participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }, { kind: "agent", id: "a1", name: "开发助手", role: "member" }] })} agents={agents} members={members} currentUserId="u1" onClose={noop} onUpdated={noop} onFailure={noop} />,
      { locale: "zh-CN", withSession: false },
    );
    expect(screen.queryByRole("button", { name: /陈鹏/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /停用助手/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /苏禾/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(apiMocks.updateTopic).toHaveBeenCalledWith(CFG, "t1", expect.objectContaining({ participants: expect.arrayContaining([{ kind: "user", id: "u1" }, { kind: "user", id: "u2" }]) }), 1));
    pView.unmount();

    const presets = avatarPresets().filter((p) => p.name.startsWith("agent-"));
    expect(presets).toHaveLength(32);
    expect(Object.keys(GENT_PRESETS)).toHaveLength(32);
    for (const p of presets) {
      const r = resolveAgentAvatar(presetAvatar(p.name));
      expect(r.kind).toBe("preset");
      if (r.kind === "preset") {
        const svg = readFileSync(resolve(process.cwd(), "public/avatars/agent", `${p.name}.svg`), "utf8");
        expect(r.appearance.tint).toBe(svg.match(/<rect width="512" height="512" fill="(#[0-9A-F]{6})"/)?.[1]);
      }
    }
    expect(resolveAgentAvatar(emojiAvatar("🚀")).kind).toBe("custom");
    expect(resolveAgentAvatar(uploadAvatar("2f1d7c4e-1111-2222-3333-444455556666")).kind).toBe("custom");
    expect(resolveAgentAvatar("")).toEqual({ kind: "default" });

    const { container: avC } = renderApp(
      <>
        <AgentAvatar who="atlas" avatar={presetAvatar("agent-03-glasses-sky")} name="Reviewer" state="working" size={28} />
        <AgentMark agentId="a1" name="Rocket" avatar={iconAvatar("rocket")} size={24} />
        <AgentAvatarStack size={20} agents={[{ id: "a2", name: "Rocket", avatar: emojiAvatar("🚀"), running: true }]} />
      </>,
      { locale: "en", withSession: false },
    );
    expect(avC.querySelector("[data-avatar-preset='agent-03-glasses-sky'] svg.gent.ts-working")).not.toBeNull();
    expect(avC.querySelector(".ava-agent.is-custom.is-running")?.textContent).toContain("🚀");

    installFetchMock([
      [/\/runs\/r-arch\/logs/, () => jsonResponse({ items: [], has_more: false })],
      [/\/runs\/r-arch/, () => jsonResponse({ id: "r-arch", topic_id: "t1", agent_id: "a-arch", state: "succeeded", trigger: "free", input_watermark: 1, created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z", attempts: [] })],
    ]);
    renderApp(
      <RunDetailDialog topicId="t1" runId="r-arch" config={TEST_CONFIG} participants={[{ kind: "agent", id: "a-arch", name: "Archived Bot", avatar: presetAvatar("agent-11-sprout-rose"), role: "member" }]} onClose={noop} />,
      { locale: "en", withSession: false },
    );
    expect(await screen.findByText("Archived Bot")).toBeInTheDocument();
    expect(document.querySelector("[data-avatar-preset='agent-11-sprout-rose']")).not.toBeNull();
  });
});
