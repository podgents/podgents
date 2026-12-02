import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import type { Message, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { useRoute } from "@/lib/router";
import {
  CARD_MIN_HEIGHT,
  CARD_MAX_HEIGHT,
  clampCardSize,
  packTopicMasonry,
  readCardSizes,
  readTopicLayout,
  resolveResizeHeightSnap,
  resolveResizeWidthSnap,
  writeCardSizes,
  writeTopicLayout,
} from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";
import { PreferencesProvider } from "@/providers/preferences";
import { UnreadProvider } from "@/providers/unread";
import { typeInto } from "./editor";

const mockListTopics = vi.fn();
const mockGetTopic = vi.fn();
const mockListMessages = vi.fn();
const mockListTopicWorkItems = vi.fn();
const mockListTopicRuns = vi.fn();
const mockUpdateTopic = vi.fn();
const mockPostMessage = vi.fn();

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

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    status: "authenticated",
    user: { id: "u1", display_name: "陈鹏", email: "u1@example.com" },
    workspace: { id: "w1", name: "PodGents", role: "admin" },
    config: { baseUrl: "", workspaceId: "w1", token: "tok" },
    can: () => true,
  }),
}));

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
            <SidebarProvider>
              <ConversationPage
                topicId={route.name === "topics" ? route.id : null}
                creating={route.name === "topics" ? Boolean(route.creating) : false}
              />
            </SidebarProvider>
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
});

describe("自适应瀑布流布局引擎与持久化", () => {
  it("按最短列瀑布流排布，并支持双栏跨列自适应与窄屏降级", () => {
    const narrow = packTopicMasonry(
      [
        { id: "a", colSpan: 2, height: 400 },
        { id: "b", colSpan: 1, height: 320 },
      ],
      360,
      16,
      340,
    );
    expect(narrow.cols).toBe(1);
    expect(narrow.rects.a?.colSpan).toBe(1);
    expect(narrow.rects.b?.y).toBe(416);

    const wide = packTopicMasonry(
      [
        { id: "a", colSpan: 1, height: 500 },
        { id: "b", colSpan: 1, height: 300 },
        { id: "c", colSpan: 1, height: 320 },
        { id: "d", colSpan: 2, height: 440 },
      ],
      1100,
      16,
      340,
    );
    expect(wide.cols).toBe(3);
    // Card d spans columns 1..2 because column 0 is at 516 and columns 1..2 are at 316 and 336.
    expect(wide.rects.d?.colSpan).toBe(2);
    expect(wide.rects.d?.x).toBeGreaterThan(0);
    expect(wide.rects.d?.y).toBe(336);
  });

  it("持久化布局模式与卡片尺寸并限制合法边界", () => {
    expect(readTopicLayout("w1:u1")).toBe("cards");
    writeTopicLayout("w1:u1", "split");
    expect(readTopicLayout("w1:u1")).toBe("split");
    writeTopicLayout("w1:u1", "cards");
    expect(readTopicLayout("w1:u1")).toBe("cards");

    expect(clampCardSize({ colSpan: 2, height: 100 })).toEqual({ colSpan: 2, height: CARD_MIN_HEIGHT });
    expect(clampCardSize({ colSpan: 1, height: 9999 })).toEqual({ colSpan: 1, height: CARD_MAX_HEIGHT });

    writeCardSizes("w1:u1", { t1: { colSpan: 2, height: 520 } });
    expect(readCardSizes("w1:u1")).toEqual({ t1: { colSpan: 2, height: 520 } });
  });

  it("拖拽缩放时支持邻卡底边磁吸对齐、标准高度吸附与列宽滞回吸附", () => {
    const siblings = [
      { id: "b", x: 396, y: 0, width: 380, height: 460 },
      { id: "c", x: 792, y: 40, width: 380, height: 420 },
    ];
    // Near sibling bottom edge (460): snaps to 460 and spans both aligned siblings b & c
    const aligned = resolveResizeHeightSnap(451, 0, 0, 0, 380, siblings);
    expect(aligned.height).toBe(460);
    expect(aligned.snapped).toBe(true);
    expect(aligned.guideY).toBe(460);
    expect(aligned.guideMinX).toBe(0);
    expect(aligned.guideMaxX).toBe(1172);
    expect(aligned.alignedIds).toEqual(["b", "c"]);

    // Alt bypasses magnetic snapping
    const freehand = resolveResizeHeightSnap(451, 0, 0, 0, 380, siblings, true);
    expect(freehand.height).toBe(451);
    expect(freehand.snapped).toBe(false);
    expect(freehand.guideY).toBeNull();

    // Secondary preset height snap when away from sibling edges
    const presetSnap = resolveResizeHeightSnap(556, 0, 0, 0, 380, siblings);
    expect(presetSnap.height).toBe(560);
    expect(presetSnap.snapped).toBe(true);
    expect(presetSnap.guideY).toBeNull();

    // Column width snap with hysteresis and magnetic lock near 1-col / 2-col boundaries
    const colW = 380;
    const gap = 16;
    const wideW = colW * 2 + gap;
    expect(resolveResizeWidthSnap(wideW - 10, colW, gap, wideW, true, 1)).toEqual({
      width: wideW,
      colSpan: 2,
      snapped: true,
    });
    // Mid-zone hysteresis keeps current span 2 at 1.30x colWidth (above 1.24 shrink threshold)
    expect(resolveResizeWidthSnap(colW * 1.3, colW, gap, wideW, true, 2)).toEqual({
      width: colW * 1.3,
      colSpan: 2,
      snapped: false,
    });
    expect(resolveResizeWidthSnap(colW * 1.2, colW, gap, wideW, true, 2)).toEqual({
      width: colW * 1.2,
      colSpan: 1,
      snapped: false,
    });
  });
});

describe("话题页卡片平铺视图与交互", () => {
  it("默认以平铺卡片展示，并支持在平铺与分栏样式间切换及持久记忆", async () => {
    const view = render(<Harness />);
    const grid = await screen.findByRole("region", { name: "话题平铺视图" });
    expect(within(grid).getByRole("article", { name: "集群网关限流改造" })).toBeInTheDocument();
    expect(within(grid).getByRole("article", { name: "日志采样成本优化" })).toBeInTheDocument();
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

    // t2 receives the latest activity and now packs first, while t1 keeps its DOM node.
    const bumpedT2: Topic = { ...SAMPLE_TOPICS[1]!, updated_at: "2026-11-28T09:30:00Z" };
    mockListTopics.mockResolvedValue({ items: [bumpedT2, SAMPLE_TOPICS[0]!], has_more: false });
    fireEvent.click(within(card1).getByRole("button", { name: "置顶" }));
    await waitFor(() => expect(mockListTopics).toHaveBeenCalledTimes(2));

    expect(domOrder()).toEqual(["t1", "t2"]);
    const tile = (id: string) => grid.querySelector<HTMLElement>(`[data-topic-tile="${id}"]`);
    expect(tile("t2")?.style.transform).toBe("translate3d(0px, 0px, 0)");
    expect(tile("t1")?.style.transform).not.toBe("translate3d(0px, 0px, 0)");
  });

  it("直接在卡片内完成回复、状态修改、置顶及调整卡片尺寸", async () => {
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

    // Resize card via preset menu and keyboard handle
    const sizeMenuBtn = within(card1).getByRole("button", { name: "卡片尺寸" });
    sizeMenuBtn.focus();
    fireEvent.keyDown(sizeMenuBtn, { key: "Enter" });
    fireEvent.click(await screen.findByRole("button", { name: "宽幅" }));

    const tile = card1.closest("[data-topic-tile='t1']") as HTMLElement;
    expect(tile).toHaveAttribute("data-col-span", "2");
    expect(readCardSizes("w1:u1").t1).toEqual({ colSpan: 2, height: 440 });

    const resizeHandle = within(card1).getByRole("button", { name: "拖动调整大小，双击恢复默认" });
    fireEvent.keyDown(resizeHandle, { key: "ArrowDown" });
    expect(readCardSizes("w1:u1").t1?.height).toBe(480);

    // Reset card sizes from toolbar
    fireEvent.click(screen.getByRole("button", { name: "重置尺寸" }));
    expect(readCardSizes("w1:u1")).toEqual({});
  });

  it("右侧卡片支持向左拖拽调整宽度，展开的输入框失焦或发送后自动折回", async () => {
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
    const leftHandle = within(card3).getByRole("button", { name: "向左侧拖动调整大小，双击恢复默认" });

    // Drag leftward from the bottom-left corner of the rightmost card
    fireEvent(
      leftHandle,
      new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 900, clientY: 350 }),
    );
    await waitFor(() => {
      expect(card3.closest("[data-topic-tile='t3']")).toHaveAttribute("data-resizing", "true");
    });
    window.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: 600, clientY: 390 }));
    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true }));

    await waitFor(() => {
      expect(readCardSizes("w1:u1").t3?.colSpan).toBe(2);
    });
    expect(readCardSizes("w1:u1").t3?.height).toBeGreaterThan(310);

    // Quick reply expands on focus and auto-collapses when clicking outside while empty
    const quickInput = within(card3).getByPlaceholderText("回复或输入 @ 提及…");
    fireEvent.focus(quickInput);
    expect(within(card3).queryByPlaceholderText("回复或输入 @ 提及…")).not.toBeInTheDocument();

    fireEvent.pointerDown(document.body);
    await waitFor(() => {
      expect(within(card3).getByPlaceholderText("回复或输入 @ 提及…")).toBeInTheDocument();
    });

    // Re-expand, type, send -> collapses automatically after send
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
  });

  it("点击话题详情弹出共用侧栏且不切回分栏，滚动下方收到新动态弹出顶部悬浮提醒", async () => {
    const view = render(<Harness />);
    const card1 = await screen.findByRole("article", { name: "集群网关限流改造" });
    await waitFor(() => {
      expect(within(card1).getByText("已完成限流阈值评估，建议开启自适应令牌桶。")).toBeInTheDocument();
    });

    // Open topic detail from card header -> opens right Sheet with shared conversation + TopicDetail without leaving tiled view
    fireEvent.click(within(card1).getByRole("button", { name: "详情" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.querySelector(".chat-layout.no-rail")).toBeInTheDocument();
    expect(await within(dialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(dialog.querySelector("[data-slot='topic-detail']")).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    // Clicking focus mode on a card also opens the slide-over conversation sheet without switching back to split view
    fireEvent.click(within(card1).getByRole("button", { name: "专注模式" }));
    const focusDialog = await screen.findByRole("dialog");
    expect(await within(focusDialog).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(focusDialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    // Simulate user scrolling down in cards-canvas
    const scroller = document.querySelector(".cards-canvas") as HTMLDivElement;
    expect(scroller).toBeTruthy();
    const scrollToSpy = vi.fn();
    scroller.scrollTo = scrollToSpy;
    Object.defineProperty(scroller, "scrollTop", { value: 650, writable: true, configurable: true });
    fireEvent.scroll(scroller);

    // Simulate an incoming message updating topic t1 while scrolled down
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

    // Trigger reload via a status toggle on card2 or focus refresh; use pinning on card2 to trigger topicList.reload()
    const card2 = screen.getByRole("article", { name: "日志采样成本优化" });
    fireEvent.click(within(card2).getByRole("button", { name: "置顶" }));

    const notice = await screen.findByRole("status");
    expect(within(notice).getByText("「集群网关限流改造」有新消息")).toBeInTheDocument();

    // Clicking "话题详情" on the floating notice opens the shared conversation + detail sidebar directly
    fireEvent.click(within(notice).getByRole("button", { name: "话题详情" }));
    const detailSheet = await screen.findByRole("dialog");
    expect(await within(detailSheet).findByRole("heading", { name: "集群网关限流改造", level: 1 })).toBeInTheDocument();
    expect(detailSheet.querySelector("[data-slot='topic-detail']")).toBeInTheDocument();
    expect(readTopicLayout("w1:u1")).toBe("cards");

    fireEvent.keyDown(detailSheet, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    // Trigger another update and test "跳转查看"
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

    // Newly loaded historical topics during pagination should not trigger false update reminders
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

    // When two existing topics update while scrolled down, jumping to lead keeps the second reminder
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

    // Narrow viewport (<= 860px): opening card details immediately opens the detail Drawer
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
    // Live status lives only in the header meta row; no duplicate bottom status whisper
    expect(runCard.querySelector(".tc-head-meta")).toBeInTheDocument();
    expect(runCard.querySelector(".tc-live-whisper")).toBeNull();

    const card2 = await screen.findByRole("article", { name: "日志采样成本优化" });

    // Clicking an idle agent avatar expands the composer with @Atlas prefilled, and re-clicking after clearing re-inserts it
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

    // Clicking the card title opens the slide-over conversation sheet directly
    fireEvent.click(within(card2).getByRole("button", { name: "日志采样成本优化" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("heading", { name: "日志采样成本优化", level: 1 })).toBeInTheDocument();
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    // Dragging files over a card displays the drop overlay and clears cleanly on dragend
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

      // Initial mount uses normal CSS entrance (not a view-transition switch)
      expect(container.querySelector(".cards-page")).not.toHaveAttribute("data-layout-vt");

      // Switch to split view via View Transition
      fireEvent.click(screen.getByRole("button", { name: "分栏" }));
      expect(startViewTransition).toHaveBeenCalledTimes(1);
      expect(container.querySelector(".chat-layout")).toHaveAttribute("data-layout-vt", "true");

      // Switch back to cards view via View Transition
      fireEvent.click(screen.getByRole("button", { name: "平铺" }));
      expect(startViewTransition).toHaveBeenCalledTimes(2);
      expect(container.querySelector(".cards-page")).toHaveAttribute("data-layout-vt", "true");

      // Fallback when View Transition API is unavailable keeps CSS entrance enabled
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
});
