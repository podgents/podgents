import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { TopicDrawer } from "@/components/shell/TopicDrawer";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { ToastProvider } from "@/components/ui/toast";
import type { Message, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { parseRoute, sectionListPath } from "@/lib/router";
import {
  DEFAULT_PLAZA_FILTERS,
  canManagePlazaTopic,
  filterPlazaTopics,
  groupPlazaTopics,
} from "@/lib/topicPlaza";
import { TopicPlazaPage } from "@/pages/TopicPlazaPage";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider } from "@/providers/topicDrawer";
import { UnreadProvider } from "@/providers/unread";
import { typeInto } from "./editor";

const mockListTopics = vi.fn();
const mockGetTopic = vi.fn();
const mockListMessages = vi.fn();
const mockUpdateTopic = vi.fn();
const mockPostMessage = vi.fn();
const mockNavigate = vi.fn();

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listTopics: (...args: unknown[]) => mockListTopics(...args),
    getTopic: (...args: unknown[]) => mockGetTopic(...args),
    listMessages: (...args: unknown[]) => mockListMessages(...args),
    updateTopic: (...args: unknown[]) => mockUpdateTopic(...args),
    postMessage: (...args: unknown[]) => mockPostMessage(...args),
    listTopicWorkItems: vi.fn(async () => []),
    listTopicRuns: vi.fn(async () => []),
    listTopicResources: vi.fn(async () => []),
    listOperations: vi.fn(async () => []),
  };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return {
    ...actual,
    navigate: (...args: unknown[]) => mockNavigate(...args),
  };
});

vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({ meta: null, loading: false, failure: null }),
  useEventStream: () => ({
    events: [],
    cursor: 0,
    status: "open",
    attempts: 1,
    resetReason: null,
    retry: vi.fn(),
  }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({
    data: [
      { id: "a1", name: "Gemini Neon", created_by: "u1" },
      { id: "a2", name: "Static Reviewer", created_by: "u2" },
    ],
    loading: false,
    failure: null,
    reload: vi.fn(),
  }),
  useMachines: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useProjects: () => ({
    data: [{ id: "p1", name: "核心工作台" }],
    loading: false,
    failure: null,
    reload: vi.fn(),
  }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({
    members: [
      { user_id: "u1", display_name: "陈鹏", email: "u1@example.com", role: "admin" },
      { user_id: "u2", display_name: "林汐", email: "u2@example.com", role: "member" },
    ],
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

function makeTopic(overrides: Partial<Topic> & { id: string; title: string }): Topic {
  return {
    workspace_id: "w1",
    visibility: "public",
    status: "todo",
    mode: "free",
    owner: { kind: "user", id: "u1", name: "陈鹏" },
    participants: [
      { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
      { kind: "agent", id: "a1", name: "Gemini Neon", role: "member" },
    ],
    subtopics: [],
    watermark: 1,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-27T04:00:00Z",
    updated_at: "2026-11-27T06:00:00Z",
    version: 1,
    ...overrides,
  };
}

const SAMPLE_TOPICS: Topic[] = [
  makeTopic({
    id: "t-todo",
    title: "重构部署流水线日志",
    status: "todo",
    project_id: "p1",
    last_message: {
      kind: "user",
      author_id: "u1",
      author_name: "陈鹏",
      body_format: "markdown",
      excerpt: "准备把构建日志切到增量流式拉取",
      attachments: 0,
      sequence: 1,
      created_at: "2026-11-27T05:00:00Z",
    },
  }),
  makeTopic({
    id: "t-other-public",
    title: "多集群告警降噪策略",
    status: "in_progress",
    visibility: "public",
    created_by: "u2",
    owner: { kind: "user", id: "u2", name: "林汐" },
    participants: [
      { kind: "user", id: "u2", name: "林汐", role: "owner" },
      { kind: "agent", id: "a2", name: "Static Reviewer", role: "member" },
    ],
    running_agents: ["a2"],
    last_message: {
      kind: "agent",
      author_id: "a2",
      author_name: "Static Reviewer",
      body_format: "markdown",
      excerpt: "已完成静默窗口评估，正在整理建议",
      attachments: 0,
      sequence: 3,
      created_at: "2026-11-27T06:10:00Z",
    },
  }),
  makeTopic({
    id: "t-feedback",
    title: "新成员入职引导文案评审",
    status: "awaiting_feedback",
    visibility: "public",
    pending_work: 1,
  }),
  makeTopic({
    id: "t-done",
    title: "修复暗色模式滚动条对比度",
    status: "done",
    visibility: "public",
  }),
  makeTopic({
    id: "t-cancelled",
    title: "旧版 Webhook 迁移方案",
    status: "cancelled",
    visibility: "public",
  }),
  makeTopic({
    id: "t-private",
    title: "我的私密草稿",
    status: "todo",
    visibility: "private",
  }),
];

function renderPlaza() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <UnreadProvider config={{ baseUrl: "", workspaceId: "w1", token: "tok" }} scope="w1|u1" currentTopicId={null} stallTimeoutMs={null} enabled={false}>
            <TopicDrawerProvider scope="w1|u1">
              <TopicPlazaPage />
              <TopicDrawer />
            </TopicDrawerProvider>
          </UnreadProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Topic Plaza route and helpers", () => {
  it("parses #/topics/plaza and #/topic/plaza as the topic-plaza route", () => {
    expect(parseRoute("http://localhost/#/topics/plaza")).toEqual({ name: "topic-plaza" });
    expect(parseRoute("http://localhost/#/topic/plaza")).toEqual({ name: "topic-plaza" });
    expect(sectionListPath({ name: "topic-plaza" })).toBeNull();
  });

  it("filters by scope, search, project, and running agents and groups by status", () => {
    const publicOnly = filterPlazaTopics(SAMPLE_TOPICS, DEFAULT_PLAZA_FILTERS, "u1", (id) =>
      id === "p1" ? "核心工作台" : undefined,
    );
    expect(publicOnly.map((item) => item.id)).not.toContain("t-private");
    expect(publicOnly.map((item) => item.id)).toContain("t-other-public");

    const mine = filterPlazaTopics(
      SAMPLE_TOPICS,
      { ...DEFAULT_PLAZA_FILTERS, scope: "mine" },
      "u1",
      () => undefined,
    );
    expect(mine.map((item) => item.id)).toContain("t-private");
    expect(mine.map((item) => item.id)).not.toContain("t-other-public");

    const grouped = groupPlazaTopics(publicOnly);
    expect(grouped.todo).toHaveLength(1);
    expect(grouped.in_progress).toHaveLength(1);
    expect(grouped.awaiting_feedback).toHaveLength(1);
    expect(grouped.done).toHaveLength(1);
    expect(grouped.cancelled).toHaveLength(1);
  });

  it("checks management permission based on topic participation or owned agent", () => {
    expect(canManagePlazaTopic(SAMPLE_TOPICS[0]!, "u1", [])).toBe(true);
    expect(canManagePlazaTopic(SAMPLE_TOPICS[1]!, "u1", [])).toBe(false);
    const agentOwned = makeTopic({
      id: "t-agent",
      title: "Agent owned",
      owner: { kind: "agent", id: "a1", name: "Gemini Neon" },
      participants: [{ kind: "agent", id: "a1", name: "Gemini Neon", role: "owner" }],
    });
    expect(canManagePlazaTopic(agentOwned, "u1", [{ id: "a1", created_by: "u1" }])).toBe(true);
  });
});

describe("TopicRail entry to Topic Plaza", () => {
  it("renders the Topic Plaza entry in the topic rail and calls onOpenPlaza", () => {
    const onOpenPlaza = vi.fn();
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <TopicRailHarness
            topics={SAMPLE_TOPICS}
            selectedId={null}
            loading={false}
            currentUserId="u1"
            projectName={() => undefined}
            onSelect={vi.fn()}
            onNew={vi.fn()}
            onOpenPlaza={onOpenPlaza}
            hasMore={false}
            loadingMore={false}
            onLoadMore={vi.fn()}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );

    const button = screen.getByRole("button", { name: "话题广场" });
    fireEvent.click(button);
    expect(onOpenPlaza).toHaveBeenCalledTimes(1);
  });
});

describe("TopicPlazaPage Kanban board", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    const topicStore = new Map(SAMPLE_TOPICS.map((item) => [item.id, { ...item }]));
    const messageStore = new Map<string, Message[]>([
      [
        "t-other-public",
        [
          {
            id: "m1",
            topic_id: "t-other-public",
            state: "processed",
            sequence: 1,
            author_kind: "user",
            author_id: "u2",
            body_format: "markdown",
            body: "我们需要把高频抖动告警自动收敛",
            created_at: "2026-11-27T05:30:00Z",
          } satisfies Message,
        ],
      ],
    ]);
    mockListTopics.mockImplementation((_config: unknown, query: { visibility?: string; participant_id?: string }) => {
      let items = [...topicStore.values()];
      if (query?.visibility === "public") {
        items = items.filter((item) => item.visibility === "public");
      }
      if (query?.participant_id) {
        items = items.filter((item) =>
          item.participants.some((p) => p.id === query.participant_id),
        );
      }
      return Promise.resolve({ items, has_more: false });
    });
    mockGetTopic.mockImplementation((_config: unknown, id: string) => {
      const found = topicStore.get(id) ?? SAMPLE_TOPICS[0];
      return Promise.resolve(found);
    });
    mockListMessages.mockImplementation((_config: unknown, id: string) =>
      Promise.resolve({
        items: messageStore.get(id) ?? [],
        after_sequence: 0,
        has_more: false,
      }),
    );
    mockUpdateTopic.mockImplementation(
      (_config: unknown, id: string, patch: { status?: Topic["status"] }, ifMatch?: number) => {
        const base = topicStore.get(id) ?? SAMPLE_TOPICS[0]!;
        const nextVersion = (ifMatch ?? base.version) + 1;
        const updated = { ...base, ...patch, version: nextVersion };
        topicStore.set(id, updated);
        return Promise.resolve(updated);
      },
    );
    mockPostMessage.mockImplementation((_config: unknown, id: string, body: { body?: string }) => {
      const existing = messageStore.get(id) ?? [];
      const created: Message = {
        id: `m-${existing.length + 1}`,
        topic_id: id,
        state: "delivered",
        sequence: existing.length + 1,
        author_kind: "user",
        author_id: "u1",
        body_format: "markdown",
        body: body.body ?? "",
        created_at: "2026-11-27T06:20:00Z",
      };
      messageStore.set(id, [...existing, created]);
      return Promise.resolve(created);
    });
  });

  it("shows workspace public topics in Kanban lanes and expands the cancelled rail", async () => {
    renderPlaza();

    expect(await screen.findByText("多集群告警降噪策略")).toBeInTheDocument();
    expect(screen.getByText("重构部署流水线日志")).toBeInTheDocument();
    expect(screen.getByText("新成员入职引导文案评审")).toBeInTheDocument();
    expect(screen.getByText("修复暗色模式滚动条对比度")).toBeInTheDocument();
    expect(screen.queryByText("我的私密草稿")).not.toBeInTheDocument();

    // Cancelled lane starts collapsed and expands on click.
    expect(screen.queryByText("旧版 Webhook 迁移方案")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "已取消" }));
    expect(await screen.findByText("旧版 Webhook 迁移方案")).toBeInTheDocument();
  });

  it("supports switching scopes and filtering by running agents", async () => {
    renderPlaza();
    expect(await screen.findByText("多集群告警降噪策略")).toBeInTheDocument();

    // Clicking the live running pill isolates topics with active agents.
    fireEvent.click(screen.getByRole("button", { name: "1 运行中" }));
    expect(screen.getByText("多集群告警降噪策略")).toBeInTheDocument();
    expect(screen.queryByText("重构部署流水线日志")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "1 运行中" }));

    // Switching to Mine passes participant_id to the server, hides others' topics, and aligns the running count.
    fireEvent.click(screen.getByRole("button", { name: "我参与的" }));
    expect(await screen.findByText("我的私密草稿")).toBeInTheDocument();
    expect(screen.queryByText("多集群告警降噪策略")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /运行中/ })).not.toBeInTheDocument();
    expect(mockListTopics).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ participant_id: "u1", archived: false }),
    );
  });

  it("exposes the cancelled lane through the mobile lane tabs", async () => {
    renderPlaza();
    expect(await screen.findByText("多集群告警降噪策略")).toBeInTheDocument();
    expect(screen.queryByText("旧版 Webhook 迁移方案")).not.toBeInTheDocument();

    const cancelledTab = screen.getByRole("tab", { name: /已取消/ });
    fireEvent.click(cancelledTab);
    expect(await screen.findByText("旧版 Webhook 迁移方案")).toBeInTheDocument();
  });

  it("uses the latest topic version across consecutive status updates inside the unified topic drawer", async () => {
    renderPlaza();
    const myCard = (await screen.findByText("重构部署流水线日志")).closest("article") as HTMLElement;
    fireEvent.click(myCard);

    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAttribute("data-topic-drawer", "");
    expect(await within(dialog).findByRole("heading", { name: "重构部署流水线日志", level: 1 })).toBeInTheDocument();

    const header = dialog.querySelector(".chat-head") as HTMLElement;
    // First status change in the drawer uses version 1.
    const firstTrigger = within(header).getByRole("button", { name: "状态 待处理" });
    firstTrigger.focus();
    fireEvent.keyDown(firstTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "进行中" }));
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenNthCalledWith(1, expect.anything(), "t-todo", { status: "in_progress" }, 1);
    });

    // Second consecutive status change uses the incremented version 2 rather than the stale detail snapshot.
    const secondTrigger = await within(header).findByRole("button", { name: "状态 进行中" });
    secondTrigger.focus();
    fireEvent.keyDown(secondTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenNthCalledWith(2, expect.anything(), "t-todo", { status: "done" }, 2);
    });
  });

  it("drags a manageable card across lanes to update its status optimistically", async () => {
    renderPlaza();
    const card = (await screen.findByText("重构部署流水线日志")).closest("article") as HTMLElement;
    const otherCard = screen.getByText("多集群告警降噪策略").closest("article") as HTMLElement;
    expect(card).toHaveAttribute("draggable", "true");
    expect(otherCard).toHaveAttribute("draggable", "false");

    const doneLane = screen.getByRole("region", { name: "已完成" });
    const dataTransfer = {
      effectAllowed: "move",
      dropEffect: "move",
      setData: vi.fn(),
      getData: () => "t-todo",
    };

    fireEvent.dragStart(card, { dataTransfer });
    fireEvent.dragOver(doneLane, { dataTransfer });
    fireEvent.drop(doneLane, { dataTransfer });

    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenCalledWith(
        expect.anything(),
        "t-todo",
        { status: "done" },
        1,
      );
    });
    expect(within(doneLane).getByText("重构部署流水线日志")).toBeInTheDocument();
  });

  it("blocks duplicate status updates across header and detail while delta sync is still pending", async () => {
    let releaseSync: (() => void) | null = null;
    let getCount = 0;
    const baseImpl = mockGetTopic.getMockImplementation()!;
    mockGetTopic.mockImplementation(async (cfg: unknown, id: string) => {
      getCount += 1;
      if (id === "t-todo" && getCount === 2) {
        await new Promise<void>((resolve) => {
          releaseSync = resolve;
        });
      }
      return baseImpl(cfg, id);
    });

    renderPlaza();
    const myCard = (await screen.findByText("重构部署流水线日志")).closest("article") as HTMLElement;
    fireEvent.click(myCard);

    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("heading", { name: "重构部署流水线日志", level: 1 })).toBeInTheDocument();
    const header = dialog.querySelector(".chat-head") as HTMLElement;
    const detail = dialog.querySelector("[data-slot='topic-detail']") as HTMLElement;

    const headerTrigger = within(header).getByRole("button", { name: "状态 待处理" });
    const detailTrigger = within(detail).getByRole("button", { name: "状态 待处理" });
    headerTrigger.focus();
    fireEvent.keyDown(headerTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "进行中" }));

    // While delta sync is still pending, both triggers are disabled so no stale-version second write can fire.
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenCalledTimes(1);
      expect(headerTrigger).toBeDisabled();
      expect(detailTrigger).toBeDisabled();
    });
    fireEvent.click(headerTrigger);
    fireEvent.click(detailTrigger);
    expect(mockUpdateTopic).toHaveBeenCalledTimes(1);

    // Once delta sync completes, both triggers re-enable and the next update sends version 2.
    releaseSync!();
    const updatedHeaderTrigger = await within(header).findByRole("button", { name: "状态 进行中" });
    await waitFor(() => {
      expect(updatedHeaderTrigger).not.toBeDisabled();
      expect(within(detail).getByRole("button", { name: "状态 进行中" })).not.toBeDisabled();
    });

    updatedHeaderTrigger.focus();
    fireEvent.keyDown(updatedHeaderTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));
    await waitFor(() => {
      expect(mockUpdateTopic).toHaveBeenNthCalledWith(2, expect.anything(), "t-todo", { status: "done" }, 2);
    });
  });

  it("opens the unified topic drawer on card click, renders read-only status when unmanaged, supports replying, and expands to the split topic page", async () => {
    renderPlaza();
    const otherCard = (await screen.findByText("多集群告警降噪策略")).closest("article") as HTMLElement;
    fireEvent.click(otherCard);

    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAttribute("data-topic-drawer", "");
    expect(await within(dialog).findByText("我们需要把高频抖动告警自动收敛")).toBeInTheDocument();

    // Non-participants see read-only status in both header and detail rather than clickable status menus.
    expect(within(dialog).queryByRole("button", { name: /^状态/ })).toBeNull();
    const headerStatus = dialog.querySelector(".chat-head .chat-status");
    const detailStatus = dialog.querySelector("[data-slot='topic-detail'] .detail-chip.is-status");
    expect(headerStatus?.tagName).toBe("SPAN");
    expect(headerStatus).toHaveTextContent("进行中");
    expect(detailStatus?.tagName).toBe("SPAN");
    expect(detailStatus).toHaveTextContent("进行中");

    const textbox = within(dialog).getByRole("textbox");
    typeInto(textbox, "我来一起看看规则");
    fireEvent.click(within(dialog).getByRole("button", { name: "发送" }));

    await waitFor(() => {
      expect(mockPostMessage).toHaveBeenCalledWith(
        expect.anything(),
        "t-other-public",
        expect.objectContaining({ body: "我来一起看看规则" }),
      );
    });
    expect(await within(dialog).findByText("我来一起看看规则")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "在完整话题页打开" }));
    expect(mockNavigate).toHaveBeenCalledWith("topics/t-other-public?view=split");
  });
});
