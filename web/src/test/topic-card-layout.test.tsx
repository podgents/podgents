import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { TopicDrawer } from "@/components/shell/TopicDrawer";
import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import type { Message, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { useRoute } from "@/lib/router";
import {
  CARD_GRID_GAP,
  CARD_ROW_UNIT,
  cardHeightForRows,
  clampCardSize,
  clampResizeDimension,
  defaultCardSize,
  packTopicGrid,
  readGridPreferences,
  readTopicLayout,
  resolveGridDropSlot,
  resolveGridResizeSnap,
  writeGridPreferences,
  writeTopicLayout,
} from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider } from "@/providers/topicDrawer";
import { UnreadProvider } from "@/providers/unread";
import { typeInto } from "./editor";

const mockListTopics = vi.fn();
const mockGetTopic = vi.fn();
const mockListMessages = vi.fn();
const mockListTopicWorkItems = vi.fn();
const mockListTopicRuns = vi.fn();
const mockUpdateTopic = vi.fn();
const mockPostMessage = vi.fn();
const mockStartSubtopic = vi.fn();
const mockFetchFileBlob = vi.fn();

function makeTopic(overrides: Partial<Topic> & { id: string; title: string }): Topic {
  return {
    workspace_id: "w1",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "u1", name: "陈鹏" },
    participants: [
      { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
      { kind: "agent", id: "a1", name: "Atlas", role: "member" },
    ],
    subtopics: [],
    watermark: 1,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-28T04:00:00Z",
    updated_at: "2026-11-28T06:00:00Z",
    version: 1,
    ...overrides,
  };
}

const SAMPLE_TOPICS: Topic[] = [
  makeTopic({
    id: "t1",
    title: "集群网关限流改造",
    status: "in_progress",
    project_id: "p1",
    running_agents: ["a1"],
    updated_at: "2026-11-28T09:00:00Z",
    last_message: {
      kind: "agent",
      author_id: "a1",
      author_name: "Atlas",
      body_format: "markdown",
      excerpt: "已完成限流阈值评估",
      attachments: 0,
      sequence: 2,
      created_at: "2026-11-28T09:00:00Z",
    },
  }),
  makeTopic({
    id: "t2",
    title: "日志采样成本优化",
    status: "todo",
    updated_at: "2026-11-28T08:00:00Z",
    last_message: {
      kind: "user",
      author_id: "u1",
      author_name: "陈鹏",
      body_format: "markdown",
      excerpt: "先按服务维度统计日增量",
      attachments: 0,
      sequence: 1,
      created_at: "2026-11-28T08:00:00Z",
    },
  }),
];

const SAMPLE_MESSAGES: Record<string, Message[]> = {
  t1: [
    {
      id: "m1",
      topic_id: "t1",
      sequence: 1,
      author_kind: "user",
      author_id: "u1",
      body_format: "markdown",
      body: "评估一下网关 QPS 峰值和限流策略",
      mentions: [],
      attachments: [],
      state: "processed",
      created_at: "2026-11-28T08:50:00Z",
    },
    {
      id: "m2",
      topic_id: "t1",
      sequence: 2,
      author_kind: "agent",
      author_id: "a1",
      body_format: "markdown",
      body: "已完成限流阈值评估，建议开启自适应令牌桶。",
      mentions: [],
      attachments: [],
      state: "processed",
      created_at: "2026-11-28T09:00:00Z",
    },
  ],
  t2: [
    {
      id: "m3",
      topic_id: "t2",
      sequence: 1,
      author_kind: "user",
      author_id: "u1",
      body_format: "markdown",
      body: "先按服务维度统计日增量",
      mentions: [],
      attachments: [],
      state: "processed",
      created_at: "2026-11-28T08:00:00Z",
    },
  ],
};

vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({ meta: null, loading: false, failure: null }),
  useEventStream: () => ({
    status: "open",
    events: [],
    cursor: 0,
    heartbeatAt: null,
    resetReason: null,
    failure: null,
    attempts: 0,
    retry: () => undefined,
  }),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listTopics: (...args: unknown[]) => mockListTopics(...args),
    getTopic: (...args: unknown[]) => mockGetTopic(...args),
    listMessages: (...args: unknown[]) => mockListMessages(...args),
    listTopicWorkItems: (...args: unknown[]) => mockListTopicWorkItems(...args),
    listTopicRuns: (...args: unknown[]) => mockListTopicRuns(...args),
    updateTopic: (...args: unknown[]) => mockUpdateTopic(...args),
    postMessage: (...args: unknown[]) => mockPostMessage(...args),
    startSubtopic: (...args: unknown[]) => mockStartSubtopic(...args),
    fetchFileBlob: (...args: unknown[]) => mockFetchFileBlob(...args),
    listTopicResources: vi.fn(async () => []),
    listOperations: vi.fn(async () => []),
  };
});

vi.mock("@/hooks/useDelivery", () => ({
  useApps: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({
    data: [{ id: "a1", name: "Atlas", created_by: "u1", enabled: true }],
    loading: false,
    failure: null,
    reload: () => undefined,
  }),
  useMachines: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useProjects: () => ({
    data: [{ id: "p1", name: "边缘网关" }],
    loading: false,
    failure: null,
    reload: () => undefined,
  }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({
    members: [{ user_id: "u1", display_name: "陈鹏", email: "u1@example.com", role: "admin" }],
    loading: false,
    failure: null,
  }),
}));

vi.mock("@/lib/session", () => {
  const session = {
    status: "authenticated",
    user: { id: "u1", display_name: "陈鹏", email: "u1@example.com" },
    workspace: { id: "w1", name: "PodGents", role: "admin" },
    config: { baseUrl: "", workspaceId: "w1", token: "tok" },
    can: () => true,
  };
  return {
    useSession: () => session,
    useOptionalSession: () => session,
  };
});

function Harness() {
  const route = useRoute();
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <UnreadProvider
            config={{ baseUrl: "", workspaceId: "w1", token: "tok" }}
            scope="w1|u1"
            currentTopicId={null}
            stallTimeoutMs={null}
            enabled={false}
          >
            <TopicDrawerProvider scope="w1|u1">
              <SidebarProvider>
                <ConversationPage
                  topicId={route.name === "topics" ? route.id : null}
                  creating={route.name === "topics" ? Boolean(route.creating) : false}
                  forcedLayout={route.name === "topics" ? route.layout : undefined}
                />
                <TopicDrawer />
              </SidebarProvider>
            </TopicDrawerProvider>
          </UnreadProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  window.localStorage.clear();
  window.history.replaceState(null, "", "#/topics/t1");
  mockListTopics.mockReset();
  mockGetTopic.mockReset();
  mockListMessages.mockReset();
  mockListTopicWorkItems.mockReset();
  mockListTopicRuns.mockReset();
  mockUpdateTopic.mockReset();
  mockPostMessage.mockReset();
  mockStartSubtopic.mockReset();
  mockFetchFileBlob.mockReset();
  mockFetchFileBlob.mockResolvedValue(new Blob(["x"], { type: "image/png" }));
  Object.assign(URL, {
    createObjectURL: vi.fn(() => "blob:topic-preview"),
    revokeObjectURL: vi.fn(),
  });

  mockListTopics.mockResolvedValue({ items: SAMPLE_TOPICS, has_more: false });
  mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
    return SAMPLE_TOPICS.find((item) => item.id === id) ?? SAMPLE_TOPICS[0];
  });
  mockListMessages.mockImplementation(async (_cfg: unknown, id: string) => ({
    items: SAMPLE_MESSAGES[id] ?? [],
    has_more: false,
  }));
  mockListTopicWorkItems.mockResolvedValue([]);
  mockListTopicRuns.mockResolvedValue([]);
  mockUpdateTopic.mockImplementation(async (_cfg: unknown, id: string, body: Record<string, unknown>) => {
    const base = SAMPLE_TOPICS.find((item) => item.id === id) ?? SAMPLE_TOPICS[0]!;
    return { ...base, ...body, version: base.version + 1 };
  });
  mockPostMessage.mockImplementation(async (_cfg: unknown, topicId: string, body: { body: string }) => ({
    id: `m-${Date.now()}`,
    topic_id: topicId,
    sequence: 99,
    author_kind: "user",
    author_id: "u1",
    body_format: "markdown",
    body: body.body,
    mentions: [],
    attachments: [],
    state: "processed",
    created_at: "2026-11-28T09:05:00Z",
  }));
  mockStartSubtopic.mockImplementation(async (_cfg: unknown, id: string) =>
    makeTopic({ id, title: "子话题", parent_topic_id: "t1", started_at: "2026-11-28T09:30:00Z" }),
  );
});

describe("离散网格布局引擎、状态尺寸与本地固定持久化", () => {
  it("按话题状态决定默认行高（非终态 2 行、终态 1 行），不受 agent 运行态影响", () => {
    expect(defaultCardSize({ status: "todo" })).toEqual({ colSpan: 1, rowSpan: 2 });
    expect(defaultCardSize({ status: "in_progress" })).toEqual({ colSpan: 1, rowSpan: 2 });
    expect(defaultCardSize({ status: "awaiting_feedback" })).toEqual({ colSpan: 1, rowSpan: 2 });
    expect(defaultCardSize({ status: "done" })).toEqual({ colSpan: 1, rowSpan: 1 });
    expect(defaultCardSize({ status: "cancelled" })).toEqual({ colSpan: 1, rowSpan: 1 });

    // Two stacked 1x1 terminal cards match one 1x2 active card height exactly.
    expect(cardHeightForRows(1) * 2 + CARD_GRID_GAP).toBe(cardHeightForRows(2));
  });

  it("支持离散二维紧密排布、固定坐标锁定碰撞让位、子话题贴靠父卡与窄屏降级", () => {
    const narrow = packTopicGrid(
      [
        { id: "a", colSpan: 2, rowSpan: 2 },
        { id: "b", colSpan: 1, rowSpan: 1 },
      ],
      360,
    );
    expect(narrow.cols).toBe(1);
    expect(narrow.rects.a?.colSpan).toBe(1);
    expect(narrow.rects.b?.row).toBe(2);

    // Dense packing stacks two 1x1 terminal cards seamlessly alongside a 1x2 active card.
    const dense = packTopicGrid(
      [
        { id: "active", colSpan: 1, rowSpan: 2 },
        { id: "done1", colSpan: 1, rowSpan: 1 },
        { id: "active2", colSpan: 1, rowSpan: 2 },
        { id: "done2", colSpan: 1, rowSpan: 1 },
      ],
      1100,
    );
    expect(dense.cols).toBe(3);
    expect(dense.rects.active).toMatchObject({ col: 0, row: 0, rowSpan: 2 });
    expect(dense.rects.done1).toMatchObject({ col: 1, row: 0, rowSpan: 1 });
    expect(dense.rects.active2).toMatchObject({ col: 2, row: 0, rowSpan: 2 });
    expect(dense.rects.done2).toMatchObject({ col: 1, row: 1, rowSpan: 1 });
    expect(dense.rects.done2!.y + dense.rects.done2!.height).toBe(dense.rects.active!.height);

    // Priority pinned card claims (0, 0) and displaces an existing pinned card downward.
    const displaced = packTopicGrid(
      [
        { id: "a", colSpan: 1, rowSpan: 2, pinned: { col: 0, row: 0 } },
        { id: "b", colSpan: 1, rowSpan: 2, pinned: { col: 0, row: 0 } },
      ],
      1100,
      { priorityId: "a" },
    );
    expect(displaced.rects.a).toMatchObject({ col: 0, row: 0, pinned: true });
    expect(displaced.rects.b).toMatchObject({ col: 0, row: 2, pinned: true });

    // Expanded subtopics cluster directly next to their pinned parent card.
    const clustered = packTopicGrid(
      [
        { id: "other", colSpan: 1, rowSpan: 2 },
        { id: "parent", colSpan: 1, rowSpan: 2, pinned: { col: 1, row: 0 } },
        { id: "sub1", colSpan: 1, rowSpan: 1, clusterParentId: "parent" },
      ],
      1100,
    );
    expect(clustered.rects.parent).toMatchObject({ col: 1, row: 0 });
    expect(clustered.rects.sub1).toMatchObject({ col: 2, row: 0 });
  });

  it("持久化布局模式、离散尺寸与固定坐标并限制合法边界", () => {
    expect(readTopicLayout("w1:u1")).toBe("cards");
    writeTopicLayout("w1:u1", "split");
    expect(readTopicLayout("w1:u1")).toBe("split");
    writeTopicLayout("w1:u1", "cards");
    expect(readTopicLayout("w1:u1")).toBe("cards");

    expect(clampCardSize({ colSpan: 2, rowSpan: 0 as never })).toEqual({ colSpan: 2, rowSpan: 1 });
    expect(clampCardSize({ colSpan: 1, rowSpan: 9 as never })).toEqual({ colSpan: 1, rowSpan: 3 });

    writeGridPreferences("w1:u1", {
      sizes: { t1: { colSpan: 2, rowSpan: 3 } },
      pinned: { t1: { col: 1, row: 0 } },
    });
    expect(readGridPreferences("w1:u1")).toEqual({
      sizes: { t1: { colSpan: 2, rowSpan: 3 } },
      pinned: { t1: { col: 1, row: 0 } },
    });
  });

  it("离散网格缩放支持行列滞回吸附，拖拽落点限制在合法网格内", () => {
    const colW = 360;
    const h1 = cardHeightForRows(1);
    const h2 = cardHeightForRows(2);
    const mid12 = (h1 + h2) / 2;

    // Crossing midpoint + deadband snaps up to 2 rows.
    const grow = resolveGridResizeSnap({
      rawWidth: colW,
      rawHeight: mid12 + 24,
      originCol: 0,
      originSpan: 1,
      currentColSpan: 1,
      currentRowSpan: 1,
      cols: 3,
      colWidth: colW,
      resizesWidth: false,
      resizesHeight: true,
      fromLeft: false,
      canResizeHorizontal: true,
    });
    expect(grow.rowSpan).toBe(2);
    expect(grow.height).toBe(h2);

    // Inside hysteresis deadband stays at current row span (no boundary flicker).
    const hold = resolveGridResizeSnap({
      rawWidth: colW,
      rawHeight: mid12 - 10,
      originCol: 0,
      originSpan: 1,
      currentColSpan: 1,
      currentRowSpan: 2,
      cols: 3,
      colWidth: colW,
      resizesWidth: false,
      resizesHeight: true,
      fromLeft: false,
      canResizeHorizontal: true,
    });
    expect(hold.rowSpan).toBe(2);

    // Expanding leftward from rightmost column shifts target column left cleanly.
    const leftExpand = resolveGridResizeSnap({
      rawWidth: colW * 1.6,
      rawHeight: h2,
      originCol: 2,
      originSpan: 1,
      currentColSpan: 1,
      currentRowSpan: 2,
      cols: 3,
      colWidth: colW,
      resizesWidth: true,
      resizesHeight: false,
      fromLeft: true,
      canResizeHorizontal: true,
    });
    expect(leftExpand.colSpan).toBe(2);
    expect(leftExpand.col).toBe(1);

    // Drop coordinate resolution clamps to valid columns and vertical bounds.
    expect(
      resolveGridDropSlot({
        x: (colW + CARD_GRID_GAP) * 5,
        y: (CARD_ROW_UNIT + CARD_GRID_GAP) * 10,
        colSpan: 2,
        cols: 3,
        colWidth: colW,
        maxRow: 4,
      }),
    ).toEqual({ col: 1, row: 4 });

    // Hysteresis deadband prevents sibling flicker when hovering right on a cell seam.
    const colStep = colW + CARD_GRID_GAP;
    expect(
      resolveGridDropSlot({
        x: colStep * 0.54,
        y: 0,
        colSpan: 1,
        cols: 3,
        colWidth: colW,
        maxRow: 4,
        currentSlot: { col: 0, row: 0 },
      }),
    ).toEqual({ col: 0, row: 0 });
    expect(
      resolveGridDropSlot({
        x: colStep * 0.62,
        y: 0,
        colSpan: 1,
        cols: 3,
        colWidth: colW,
        maxRow: 4,
        currentSlot: { col: 0, row: 0 },
      }),
    ).toEqual({ col: 1, row: 0 });

    // Resize dimension tracks pointer 1:1 inside valid span bounds and resists softly past limits.
    expect(clampResizeDimension(400, 220, 692)).toBe(400);
    expect(clampResizeDimension(100, 220, 692, 18)).toBeGreaterThan(202);
    expect(clampResizeDimension(100, 220, 692, 18)).toBeLessThan(220);
    expect(clampResizeDimension(900, 220, 692, 18)).toBeGreaterThan(692);
    expect(clampResizeDimension(900, 220, 692, 18)).toBeLessThan(710);
  });
});

describe("话题页离散网格视图与交互", () => {
  it("默认以平铺网格展示，按终态/非终态区分高度，运行中仅以动效层表达且不改尺寸", async () => {
    const terminalTopic = makeTopic({
      id: "t-done",
      title: "历史故障复盘归档",
      status: "done",
      updated_at: "2026-11-28T07:00:00Z",
    });
    const allTopics = [...SAMPLE_TOPICS, terminalTopic];
    mockListTopics.mockResolvedValue({ items: allTopics, has_more: false });
    mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
      return allTopics.find((item) => item.id === id) ?? allTopics[0];
    });

    const view = render(<Harness />);
    const grid = await screen.findByRole("region", { name: "话题平铺视图" });
    const card1 = within(grid).getByRole("article", { name: "集群网关限流改造" });
    const card2 = within(grid).getByRole("article", { name: "日志采样成本优化" });
    const cardDone = within(grid).getByRole("article", { name: "历史故障复盘归档" });

    // Running & todo topics both span 2 rows; done topic spans 1 row (half the cell height).
    expect(card1.closest("[data-topic-tile='t1']")).toHaveAttribute("data-row-span", "2");
    expect(card2.closest("[data-topic-tile='t2']")).toHaveAttribute("data-row-span", "2");
    expect(cardDone.closest("[data-topic-tile='t-done']")).toHaveAttribute("data-row-span", "1");
    expect(card1.querySelector(".tc-running-border .tc-running-spinner")).toBeInTheDocument();
    expect(card2.querySelector(".tc-running-border")).toBeNull();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    await waitFor(() => {
      expect(within(grid).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "分栏" }));
    expect(readTopicLayout("w1:u1")).toBe("split");
    await waitFor(() => expect(screen.getByRole("heading", { name: "集群网关限流改造" })).toBeInTheDocument());

    view.unmount();

    render(<Harness />);
    await waitFor(() => expect(screen.getByRole("heading", { name: "集群网关限流改造" })).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "平铺" }));
    expect(readTopicLayout("w1:u1")).toBe("cards");
    expect(await screen.findByRole("region", { name: "话题平铺视图" })).toBeInTheDocument();
  });

  it("活跃度变化只移动卡片视觉位置，不重排 DOM，避免消息流滚动回到顶部", async () => {
    writeTopicLayout("w1:u1", "cards");
    render(<Harness />);

    const grid = await screen.findByRole("region", { name: "话题平铺视图" });
    const card1 = await screen.findByRole("article", { name: "集群网关限流改造" });
    await waitFor(() => {
      expect(within(card1).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument();
    });
    const domOrder = () =>
      Array.from(grid.querySelectorAll<HTMLElement>("[data-topic-tile]")).map((node) => node.dataset.topicTile);
    expect(domOrder()).toEqual(["t1", "t2"]);

    const bumpedT2: Topic = { ...SAMPLE_TOPICS[1]!, updated_at: "2026-11-28T09:30:00Z" };
    mockListTopics.mockResolvedValue({ items: [bumpedT2, SAMPLE_TOPICS[0]!], has_more: false });
    fireEvent.click(within(card1).getByRole("button", { name: "置顶" }));
    await waitFor(() => expect(mockListTopics).toHaveBeenCalledTimes(2));

    expect(domOrder()).toEqual(["t1", "t2"]);
    const tile = (id: string) => grid.querySelector<HTMLElement>(`[data-topic-tile="${id}"]`);
    expect(tile("t2")?.style.transform).toBe("translate3d(0px, 0px, 0)");
    expect(tile("t1")?.style.transform).not.toBe("translate3d(0px, 0px, 0)");
  });

  it("直接在卡片内完成回复、状态修改、置顶及可视化网格矩阵调整尺寸", async () => {
    writeTopicLayout("w1:u1", "cards");
    render(<Harness />);

    const card1 = await screen.findByRole("article", { name: "集群网关限流改造" });
    await waitFor(() => {
      expect(within(card1).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument();
    });

    // Direct quick reply inside card
    const input = within(card1).getByPlaceholderText("回复或输入 @ 提及…");
    fireEvent.change(input, { target: { value: "收到，按这个方案推进" } });
    fireEvent.keyDown(input, { key: "Enter" });

    await waitFor(() => {
      expect(mockPostMessage).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "w1" }),
        "t1",
        expect.objectContaining({ body: "收到，按这个方案推进" }),
      );
    });
    expect(await within(card1).findByText("收到，按这个方案推进")).toBeInTheDocument();

    // Direct status switch inside card
    const statusTrigger = within(card1).getByRole("button", { name: "状态 进行中" });
    statusTrigger.focus();
    fireEvent.keyDown(statusTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "w1" }),
        "t1",
        { status: "done" },
        1,
      );
    });

    // Direct pin action inside card
    fireEvent.click(within(card1).getByRole("button", { name: "置顶" }));
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "w1" }),
        "t1",
        { pinned: true },
      );
    });

    // Resize card via visual 2x3 size grid matrix and keyboard handle
    const sizeMenuBtn = within(card1).getByRole("button", { name: "卡片尺寸" });
    sizeMenuBtn.focus();
    fireEvent.keyDown(sizeMenuBtn, { key: "Enter" });
    fireEvent.click(await screen.findByRole("button", { name: "2 × 2" }));

    const tile = card1.closest("[data-topic-tile='t1']") as HTMLElement;
    expect(tile).toHaveAttribute("data-col-span", "2");
    expect(tile).toHaveAttribute("data-row-span", "2");
    expect(readGridPreferences("w1:u1").sizes.t1).toEqual({ colSpan: 2, rowSpan: 2 });

    const resizeHandle = within(card1).getByRole("button", { name: "拖动调整网格大小，双击恢复默认" });
    fireEvent.keyDown(resizeHandle, { key: "ArrowDown" });
    expect(readGridPreferences("w1:u1").sizes.t1).toEqual({ colSpan: 2, rowSpan: 3 });

    // Reset layout from toolbar
    fireEvent.click(screen.getByRole("button", { name: "重置布局" }));
    expect(readGridPreferences("w1:u1")).toEqual({ sizes: {}, pinned: {} });
  });

  it("支持拖拽卡片移动并自动固定位置，点击锚点即可取消固定", async () => {
    render(<Harness />);
    const grid = await screen.findByRole("region", { name: "话题平铺视图" });
    const card2 = await screen.findByRole("article", { name: "日志采样成本优化" });
    const header = card2.querySelector(".tc-head") as HTMLElement;
    expect(header).toBeTruthy();

    // Drag card2 from column 1 to column 0, row 0.
    fireEvent(
      header,
      new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 460, clientY: 80 }),
    );
    window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 60, clientY: 80 }));

    await waitFor(() => {
      expect(card2.closest("[data-topic-tile='t2']")).toHaveAttribute("data-dragging", "true");
    });
    // Live pointer transform must survive React dragPreview re-renders when crossing cell boundaries.
    expect(card2.closest<HTMLElement>("[data-topic-tile='t2']")?.style.transform).toContain("scale(1.018)");
    expect(grid.querySelector(".tc-grid-backdrop")).toBeInTheDocument();
    expect(grid.querySelector(".tc-snap-ghost")).toBeInTheDocument();

    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, clientX: 60, clientY: 80 }));

    await waitFor(() => {
      expect(readGridPreferences("w1:u1").pinned.t2).toEqual({ col: 0, row: 0 });
    });
    expect(card2.closest<HTMLElement>("[data-topic-tile='t2']")?.style.transform).toBe("translate3d(0px, 0px, 0)");
    expect(card2.closest("[data-topic-tile='t2']")).toHaveAttribute("data-position-pinned", "true");

    // Clicking the header anchor button unlocks the locally fixed position.
    const unlockBtn = within(card2).getByRole("button", { name: "位置已固定，点击取消固定" });
    fireEvent.click(unlockBtn);
    await waitFor(() => {
      expect(readGridPreferences("w1:u1").pinned.t2).toBeUndefined();
    });
  });

  it("支持父话题叠卡展开子话题为关联网格卡、内联启动休眠子话题及独立固定子卡", async () => {
    const parentWithSubs = makeTopic({
      id: "t-parent",
      title: "发布链路升级",
      status: "in_progress",
      updated_at: "2026-11-28T09:10:00Z",
      subtopic_progress: { total: 2, todo: 1, in_progress: 1, awaiting_feedback: 0, done: 0, cancelled: 0 },
      subtopics: [
        {
          id: "sub-1",
          title: "灰度切流方案",
          visibility: "public",
          status: "in_progress",
          mode: "free",
          owner: { kind: "user", id: "u1", name: "陈鹏" },
          running_agents: ["a1"],
          started_at: "2026-11-28T09:05:00Z",
          created_at: "2026-11-28T09:01:00Z",
        },
        {
          id: "sub-2",
          title: "回滚预案演练",
          visibility: "public",
          status: "todo",
          mode: "free",
          owner: { kind: "user", id: "u1", name: "陈鹏" },
          created_at: "2026-11-28T09:02:00Z",
        },
      ],
    });
    const fullSub1 = makeTopic({
      id: "sub-1",
      parent_topic_id: "t-parent",
      title: "灰度切流方案",
      status: "in_progress",
      running_agents: ["a1"],
      started_at: "2026-11-28T09:05:00Z",
      created_at: "2026-11-28T09:01:00Z",
      updated_at: "2026-11-28T09:06:00Z",
    });
    const fullSub2 = makeTopic({
      id: "sub-2",
      parent_topic_id: "t-parent",
      title: "回滚预案演练",
      status: "todo",
      started_at: undefined,
      created_at: "2026-11-28T09:02:00Z",
      updated_at: "2026-11-28T09:02:00Z",
    });

    mockListTopics.mockImplementation(async (_cfg: unknown, query?: { parent_topic_id?: string }) => {
      if (query?.parent_topic_id === "t-parent") {
        return { items: [fullSub1, fullSub2], has_more: false };
      }
      return { items: [parentWithSubs, SAMPLE_TOPICS[1]!], has_more: false };
    });
    mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
      if (id === "t-parent") return parentWithSubs;
      if (id === "sub-1") return fullSub1;
      if (id === "sub-2") return fullSub2;
      return SAMPLE_TOPICS[1]!;
    });

    render(<Harness />);
    const parentCard = await screen.findByRole("article", { name: "发布链路升级" });
    const parentTile = parentCard.closest("[data-topic-tile='t-parent']") as HTMLElement;

    // Collapsed parent displays stacked deck edge with running indicator.
    expect(parentTile.querySelector(".tc-deck-stack")).toHaveAttribute("data-sub-running", "true");
    expect(screen.queryByRole("article", { name: "灰度切流方案" })).not.toBeInTheDocument();

    // Expand subtopics onto the grid.
    fireEvent.click(within(parentCard).getByRole("button", { name: "展开子话题" }));
    const subCard1 = await screen.findByRole("article", { name: "灰度切流方案" });
    const subCard2 = await screen.findByRole("article", { name: "回滚预案演练" });
    expect(subCard1).toHaveAttribute("data-subtopic", "true");
    expect(subCard2).toHaveAttribute("data-subtopic", "true");
    expect(parentTile.querySelector(".tc-deck-stack")).toBeNull();

    // Hovering a parent or subtopic highlights the whole family directly via DOM attributes.
    fireEvent.mouseEnter(parentCard);
    expect(parentCard).toHaveAttribute("data-family-active", "true");
    expect(subCard1).toHaveAttribute("data-family-active", "true");
    fireEvent.mouseLeave(parentCard);
    expect(parentCard).not.toHaveAttribute("data-family-active");
    expect(subCard1).not.toHaveAttribute("data-family-active");

    // Dormant subtopic exposes inline start action directly on its card.
    const startBtn = within(subCard2).getByRole("button", { name: "开始讨论" });
    fireEvent.click(startBtn);
    await waitFor(() => {
      expect(mockStartSubtopic).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w1" }), "sub-2");
    });

    // Pin sub-1 independently by dragging its header, then collapse parent: sub-1 stays pinned while sub-2 folds away.
    const sub1Header = subCard1.querySelector(".tc-head") as HTMLElement;
    fireEvent(
      sub1Header,
      new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 460, clientY: 80 }),
    );
    window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 820, clientY: 80 }));
    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, clientX: 820, clientY: 80 }));
    await waitFor(() => {
      expect(readGridPreferences("w1:u1").pinned["sub-1"]).toBeTruthy();
    });

    fireEvent.click(within(parentCard).getByRole("button", { name: "收起子话题" }));
    await waitFor(() => {
      expect(screen.queryByRole("article", { name: "回滚预案演练" })).not.toBeInTheDocument();
    });
    expect(screen.getByRole("article", { name: "灰度切流方案" })).toBeInTheDocument();
  });

  it("右侧卡片支持向左拖拽离散缩放，展开的输入框失焦或发送后自动折回", async () => {
    const prevWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { value: 1200, writable: true, configurable: true });
    try {
      const thirdTopic = makeTopic({
        id: "t3",
        title: "边缘节点健康巡检",
        status: "todo",
        updated_at: "2026-11-28T07:00:00Z",
      });
      const allTopics = [...SAMPLE_TOPICS, thirdTopic];
      mockListTopics.mockResolvedValue({ items: allTopics, has_more: false });
      mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
        return allTopics.find((item) => item.id === id) ?? allTopics[0];
      });

      render(<Harness />);
      const card3 = await screen.findByRole("article", { name: "边缘节点健康巡检" });
      const tile3 = card3.closest("[data-topic-tile='t3']") as HTMLElement;
      const leftHandle = within(card3).getByRole("button", { name: "向左侧拖动调整网格大小，双击恢复默认" });

      // Drag leftward and downward from the bottom-left corner of the rightmost card.
      const initialHeight = Number.parseFloat(tile3.style.height);
      fireEvent(
        leftHandle,
        new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 900, clientY: 350 }),
      );
      await waitFor(() => {
        expect(tile3).toHaveAttribute("data-resizing", "true");
      });
      // Moving 90px down tracks the pointer 1:1 on the live DOM height before snapping on release.
      window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 900, clientY: 440 }));
      await waitFor(() => {
        expect(Number.parseFloat(tile3.style.height)).toBeCloseTo(initialHeight + 90, 0);
      });

      // Drag further into 2x3 range and release -> commits snapped discrete spans.
      window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 520, clientY: 580 }));
      window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true }));

      await waitFor(() => {
        expect(readGridPreferences("w1:u1").sizes.t3).toEqual({ colSpan: 2, rowSpan: 3 });
      });

      // Pressing Escape mid-drag restores both dragged tile and displaced siblings cleanly.
      const card1 = await screen.findByRole("article", { name: "集群网关限流改造" });
      const tile1 = card1.closest("[data-topic-tile='t1']") as HTMLElement;
      const card2 = await screen.findByRole("article", { name: "日志采样成本优化" });
      const tile2 = card2.closest("[data-topic-tile='t2']") as HTMLElement;
      const origT1 = tile1.style.transform;
      const origT2 = tile2.style.transform;
      const header2 = card2.querySelector(".tc-head") as HTMLElement;
      fireEvent(
        header2,
        new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 460, clientY: 80 }),
      );
      window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 40, clientY: 80 }));
      await waitFor(() => {
        expect(tile2).toHaveAttribute("data-dragging", "true");
        expect(tile1.style.transform).not.toBe(origT1);
      });
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      await waitFor(() => {
        expect(tile2).not.toHaveAttribute("data-dragging");
        expect(tile1.style.transform).toBe(origT1);
        expect(tile2.style.transform).toBe(origT2);
      });
      expect(readGridPreferences("w1:u1").pinned.t2).toBeUndefined();

      // Quick reply expands on focus and auto-collapses when clicking outside while empty.
      const quickInput = within(card3).getByPlaceholderText("回复或输入 @ 提及…");
      fireEvent.focus(quickInput);
      expect(within(card3).queryByPlaceholderText("回复或输入 @ 提及…")).not.toBeInTheDocument();

      fireEvent.pointerDown(document.body);
      await waitFor(() => {
        expect(within(card3).getByPlaceholderText("回复或输入 @ 提及…")).toBeInTheDocument();
      });

      // Re-expand, type, send -> collapses automatically after send.
      fireEvent.focus(within(card3).getByPlaceholderText("回复或输入 @ 提及…"));
      const textbox = await within(card3).findByRole("textbox");
      typeInto(textbox, "巡检脚本已就绪");
      fireEvent.click(within(card3).getByRole("button", { name: "发送" }));

      await waitFor(() => {
        expect(mockPostMessage).toHaveBeenCalledWith(
          expect.objectContaining({ workspaceId: "w1" }),
          "t3",
          expect.objectContaining({ body: "巡检脚本已就绪" }),
        );
      });
      await waitFor(() => {
        expect(within(card3).getByPlaceholderText("回复或输入 @ 提及…")).toBeInTheDocument();
      });
    } finally {
      Object.defineProperty(window, "innerWidth", { value: prevWidth, writable: true, configurable: true });
    }
  });

  it("点击话题详情弹出共用侧栏且不切回分栏，滚动下方收到新动态弹出顶部悬浮提醒", async () => {
    const view = render(<Harness />);
    const card1 = await screen.findByRole("article", { name: "集群网关限流改造" });
    await waitFor(() => {
      expect(within(card1).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument();
    });

    fireEvent.click(within(card1).getByRole("button", { name: "详情" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAttribute("data-topic-drawer", "");
    expect(dialog).toHaveAttribute("data-expanded", "true");
    expect(await within(dialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(dialog.querySelector(".chat-layout.no-rail")).toBeInTheDocument();
    expect(dialog.querySelector("[data-slot='topic-detail']")).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    fireEvent.click(within(card1).getByRole("button", { name: "专注模式" }));
    const focusDialog = await screen.findByRole("dialog");
    expect(await within(focusDialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(focusDialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    const scroller = document.querySelector(".cards-canvas") as HTMLDivElement;
    expect(scroller).toBeTruthy();
    const scrollToSpy = vi.fn();
    scroller.scrollTo = scrollToSpy;
    Object.defineProperty(scroller, "scrollTop", { value: 650, writable: true, configurable: true });
    fireEvent.scroll(scroller);

    const updatedT1: Topic = {
      ...SAMPLE_TOPICS[0]!,
      watermark: 3,
      updated_at: "2026-11-28T09:10:00Z",
      last_message: {
        kind: "agent",
        author_id: "a1",
        author_name: "Atlas",
        body_format: "markdown",
        excerpt: "已补充熔断降级方案",
        attachments: 0,
        sequence: 3,
        created_at: "2026-11-28T09:10:00Z",
      },
    };
    mockListTopics.mockResolvedValue({ items: [updatedT1, SAMPLE_TOPICS[1]!], has_more: false });

    const card2 = screen.getByRole("article", { name: "日志采样成本优化" });
    fireEvent.click(within(card2).getByRole("button", { name: "置顶" }));

    const notice = await screen.findByRole("status");
    expect(within(notice).getByText("「集群网关限流改造」有新消息")).toBeInTheDocument();

    fireEvent.click(within(notice).getByRole("button", { name: "话题详情" }));
    const detailSheet = await screen.findByRole("dialog");
    expect(await within(detailSheet).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(detailSheet.querySelector("[data-slot='topic-detail']")).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(detailSheet, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    const updatedT1Again: Topic = {
      ...updatedT1,
      watermark: 4,
      updated_at: "2026-11-28T09:15:00Z",
      last_message: { ...updatedT1.last_message!, sequence: 4 },
    };
    mockListTopics.mockResolvedValue({ items: [updatedT1Again, SAMPLE_TOPICS[1]!], has_more: false });
    fireEvent.click(within(card2).getByRole("button", { name: "置顶" }));

    const notice2 = await screen.findByRole("status");
    fireEvent.click(within(notice2).getByRole("button", { name: "跳转查看" }));
    expect(scrollToSpy).toHaveBeenCalledWith({ top: 0, behavior: "smooth" });
    expect(screen.queryByText("「集群网关限流改造」有新消息")).not.toBeInTheDocument();

    const paginatedTopic: Topic = {
      ...SAMPLE_TOPICS[1]!,
      id: "t3",
      title: "历史归档排查记录",
      watermark: 5,
      updated_at: "2026-11-27T10:00:00Z",
    };
    mockListTopics.mockResolvedValue({ items: [updatedT1Again, SAMPLE_TOPICS[1]!, paginatedTopic], has_more: false });
    fireEvent.click(within(card2).getByRole("button", { name: "置顶" }));
    await waitFor(() => {
      expect(screen.getByRole("article", { name: "历史归档排查记录" })).toBeInTheDocument();
    });
    expect(screen.queryByRole("status")).not.toBeInTheDocument();

    const bumpedT1: Topic = {
      ...updatedT1Again,
      watermark: 6,
      last_message: { ...updatedT1Again.last_message!, sequence: 6 },
    };
    const bumpedT2: Topic = {
      ...SAMPLE_TOPICS[1]!,
      watermark: 2,
      last_message: {
        kind: "agent",
        author_id: "a1",
        author_name: "Atlas",
        body_format: "markdown",
        excerpt: "第二条更新",
        attachments: 0,
        sequence: 2,
        created_at: "2026-11-28T09:20:00Z",
      },
    };
    mockListTopics.mockResolvedValue({ items: [bumpedT1, bumpedT2, paginatedTopic], has_more: false });
    fireEvent.click(within(card2).getByRole("button", { name: "置顶" }));

    const multiNotice = await screen.findByRole("status");
    expect(within(multiNotice).getByText("2 个话题有新消息")).toBeInTheDocument();
    fireEvent.click(within(multiNotice).getByRole("button", { name: "跳转查看" }));
    expect(await within(screen.getByRole("status")).findByText("「日志采样成本优化」有新消息")).toBeInTheDocument();
    view.unmount();

    const prevWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { value: 720, writable: true, configurable: true });
    try {
      const narrowView = render(<Harness />);
      const narrowCard1 = await screen.findByRole("article", { name: "集群网关限流改造" });
      fireEvent.click(within(narrowCard1).getByRole("button", { name: "详情" }));
      await waitFor(() => {
        expect(document.body.querySelector("[data-slot='topic-detail']")).toBeInTheDocument();
      });
      narrowView.unmount();
    } finally {
      Object.defineProperty(window, "innerWidth", { value: prevWidth, writable: true, configurable: true });
    }
  });

  it("支持 / 快捷键聚焦搜索、Escape 清空，并提供话题广场直达入口", async () => {
    render(<Harness />);
    await screen.findByRole("region", { name: "话题平铺视图" });

    const searchInput = screen.getByLabelText("搜索名称、参与者…");
    expect(document.activeElement).not.toBe(searchInput);

    fireEvent.keyDown(window, { key: "/" });
    expect(document.activeElement).toBe(searchInput);

    fireEvent.change(searchInput, { target: { value: "限流" } });
    expect(screen.getByRole("article", { name: "集群网关限流改造" })).toBeInTheDocument();
    expect(screen.queryByRole("article", { name: "日志采样成本优化" })).not.toBeInTheDocument();

    fireEvent.keyDown(searchInput, { key: "Escape" });
    expect(searchInput).toHaveValue("");
    expect(screen.getByRole("article", { name: "日志采样成本优化" })).toBeInTheDocument();

    const plazaBtn = screen.getByRole("button", { name: "话题广场" });
    fireEvent.click(plazaBtn);
    expect(window.location.hash).toBe("#/topics/plaza");
  });

  it("支持点击卡片标题打开侧滑对话、点击空闲智能体直达 @提及回复、拖拽附件显示落区且底部无重复状态条", async () => {
    const runningTopic = makeTopic({
      id: "t-run",
      title: "实时发布巡检",
      mode: "free",
      running_agents: ["a1"],
      pending_work: 1,
      updated_at: "2026-11-28T09:10:00Z",
    });
    mockListTopics.mockResolvedValue({ items: [runningTopic, ...SAMPLE_TOPICS], has_more: false });
    mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
      if (id === "t-run") return runningTopic;
      return SAMPLE_TOPICS.find((item) => item.id === id) ?? SAMPLE_TOPICS[0];
    });

    render(<Harness />);
    const runCard = await screen.findByRole("article", { name: "实时发布巡检" });
    expect(runCard.querySelector(".tc-head-meta")).toBeInTheDocument();
    expect(runCard.querySelector(".tc-live-whisper")).toBeNull();

    const card2 = await screen.findByRole("article", { name: "日志采样成本优化" });

    const mentionBtn = within(card2).getByRole("button", { name: "回复 @Atlas" });
    fireEvent.click(mentionBtn);
    const textbox = await within(card2).findByRole("textbox");
    await waitFor(() => {
      expect(textbox.textContent).toContain("@Atlas");
    });
    typeInto(textbox, "");
    fireEvent.click(mentionBtn);
    await waitFor(() => {
      expect(textbox.textContent).toContain("@Atlas");
    });

    fireEvent.click(within(card2).getByRole("button", { name: "日志采样成本优化" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("heading", { name: "日志采样成本优化", level: 1 })).toBeInTheDocument();
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    fireEvent.dragEnter(card2, { dataTransfer: { types: ["Files"] } });
    expect(within(card2).getByText("松开添加附件")).toBeInTheDocument();
    window.dispatchEvent(new Event("dragend"));
    await waitFor(() => {
      expect(within(card2).queryByText("松开添加附件")).not.toBeInTheDocument();
    });
  });

  it("在支持 View Transition 时切换视图抑制重复 CSS 入场动画，降级环境保留淡入", async () => {
    const originalDescriptor = Object.getOwnPropertyDescriptor(document, "startViewTransition");
    const startViewTransition = vi.fn((cb: () => void) => {
      cb();
      return { finished: Promise.resolve() };
    });

    try {
      Object.defineProperty(document, "startViewTransition", {
        value: startViewTransition,
        writable: true,
        configurable: true,
      });
      const { container } = render(<Harness />);
      await screen.findByRole("region", { name: "话题平铺视图" });

      expect(container.querySelector(".cards-page")).not.toHaveAttribute("data-layout-vt");

      fireEvent.click(screen.getByRole("button", { name: "分栏" }));
      expect(startViewTransition).toHaveBeenCalledTimes(1);
      expect(container.querySelector(".chat-layout")).toHaveAttribute("data-layout-vt", "true");

      fireEvent.click(screen.getByRole("button", { name: "平铺" }));
      expect(startViewTransition).toHaveBeenCalledTimes(2);
      expect(container.querySelector(".cards-page")).toHaveAttribute("data-layout-vt", "true");

      Object.defineProperty(document, "startViewTransition", {
        value: undefined,
        writable: true,
        configurable: true,
      });
      fireEvent.click(screen.getByRole("button", { name: "分栏" }));
      expect(container.querySelector(".chat-layout")).not.toHaveAttribute("data-layout-vt");
    } finally {
      if (originalDescriptor) {
        Object.defineProperty(document, "startViewTransition", originalDescriptor);
      } else {
        Reflect.deleteProperty(document, "startViewTransition");
      }
    }
  });

  it("平铺视图打开话题侧栏进入子话题并预览图片后，关闭图片或按 Escape 不会连带关闭话题侧栏", async () => {
    const subtopic = makeTopic({
      id: "t1-sub",
      parent_topic_id: "t1",
      title: "子话题：排查截图",
      status: "in_progress",
      started_at: "2026-11-28T09:05:00Z",
    });
    const parentWithSub = makeTopic({
      ...SAMPLE_TOPICS[0]!,
      subtopic_progress: { total: 1, done: 0, in_progress: 1, awaiting_feedback: 0, todo: 0, cancelled: 0 },
      subtopics: [
        {
          id: subtopic.id,
          title: subtopic.title,
          visibility: subtopic.visibility,
          status: subtopic.status,
          mode: subtopic.mode,
          owner: subtopic.owner,
          started_at: subtopic.started_at,
          created_at: subtopic.created_at,
        },
      ],
    });
    const subtopicMessages: Message[] = [
      {
        id: "m-sub-img",
        topic_id: subtopic.id,
        sequence: 1,
        author_kind: "agent",
        author_id: "a1",
        body_format: "markdown",
        body: "这是问题现场截图",
        mentions: [],
        attachments: [
          {
            file_id: "file-sub-shot",
            name: "subtopic-shot.png",
            content_type: "image/png",
            size_bytes: 12_345,
            status: "attached",
          },
        ],
        state: "processed",
        created_at: "2026-11-28T09:06:00Z",
      },
    ];

    mockListTopics.mockImplementation(async (_cfg: unknown, query?: { parent_topic_id?: string }) => {
      if (query?.parent_topic_id === parentWithSub.id) return { items: [subtopic], has_more: false };
      return { items: [parentWithSub, SAMPLE_TOPICS[1]!], has_more: false };
    });
    mockGetTopic.mockImplementation(async (_cfg: unknown, id: string) => {
      if (id === subtopic.id) return subtopic;
      if (id === parentWithSub.id) return parentWithSub;
      return SAMPLE_TOPICS.find((item) => item.id === id) ?? parentWithSub;
    });
    mockListMessages.mockImplementation(async (_cfg: unknown, id: string) => ({
      items: id === subtopic.id ? subtopicMessages : (SAMPLE_MESSAGES[id] ?? []),
      has_more: false,
    }));

    render(<Harness />);
    const card = await screen.findByRole("article", { name: "集群网关限流改造" });

    // Open the topic sheet with detail panel visible and navigate into its subtopic.
    fireEvent.click(within(card).getByRole("button", { name: "详情" }));
    const sheet = await screen.findByRole("dialog", { name: "集群网关限流改造" });
    const subtopicBtn = await within(sheet).findByRole("button", { name: /子话题：排查截图/ });
    fireEvent.click(subtopicBtn);
    expect(await within(sheet).findByRole("heading", { name: "子话题：排查截图", level: 1 })).toBeInTheDocument();

    // Open the image attachment lightbox from the subtopic stream.
    const thumb = await within(sheet).findByRole("button", { name: /预览 subtopic-shot\.png/ });
    fireEvent.click(thumb);
    await screen.findByAltText("subtopic-shot.png");
    const lightbox = screen.getByRole("dialog", { name: "图片预览" });

    // Closing the image via pointerDown + click must keep the underlying topic sheet open on the subtopic.
    const closeBtn = within(lightbox).getByRole("button", { name: "关闭" });
    fireEvent.pointerDown(closeBtn, { button: 0 });
    fireEvent.click(closeBtn);
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "图片预览" })).not.toBeInTheDocument();
    });
    expect(document.body.querySelector("[data-slot='sheet-content']")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "子话题：排查截图", level: 1 })).toBeInTheDocument();

    // Reopen the image and press Escape: only the image preview should close.
    fireEvent.click(screen.getByRole("button", { name: /预览 subtopic-shot\.png/ }));
    await screen.findByAltText("subtopic-shot.png");
    const reopenedLightbox = screen.getByRole("dialog", { name: "图片预览" });
    fireEvent.keyDown(reopenedLightbox, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "图片预览" })).not.toBeInTheDocument();
    });
    expect(document.body.querySelector("[data-slot='sheet-content']")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "子话题：排查截图", level: 1 })).toBeInTheDocument();

    // Pressing Escape again once the lightbox is gone closes the topic sheet normally.
    fireEvent.keyDown(document.body.querySelector("[data-slot='sheet-content']")!, { key: "Escape" });
    await waitFor(() => {
      expect(document.body.querySelector("[data-slot='sheet-content']")).not.toBeInTheDocument();
    });
  });

  it("在平铺布局下从话题弹窗点击“在完整话题页打开”会切入本次分栏会话且不覆盖平铺偏好", async () => {
    render(<Harness />);
    const card = await screen.findByRole("article", { name: "集群网关限流改造" });
    fireEvent.click(within(card).getByRole("button", { name: "专注模式" }));

    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "在完整话题页打开" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(window.location.hash).toBe("#/topics/t1?view=split");
    expect(document.querySelector(".chat-layout:not(.no-rail)")).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");
  });
});
