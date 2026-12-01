import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { useRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";
import { writeTopicLayout } from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";
import { updateTopic, type Topic } from "@/lib/conversation";

const topics: Topic[] = [
  {
    id: "t1",
    workspace_id: "ws-1",
    title: "结算对账",
    visibility: "public",
    mode: "directed",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }],
    subtopics: [],
    project_id: "p1",
    watermark: 0,
    pending_work: 2,
    created_by: "u1",
    created_at: "2026-11-05T06:00:00Z",
    updated_at: "2026-11-05T06:00:00Z",
    version: 1,
  } as unknown as Topic,
];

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

vi.mock("@/hooks/useConversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useConversation")>();
  return {
    ...actual,
    useTopicList: () => ({
      topics,
      loading: false,
      failure: null,
      hasMore: false,
      loadingMore: false,
      reload: async () => undefined,
      loadMore: async () => undefined,
      remove: () => undefined,
    }),
    useConversation: () => ({
      topic: topics[0],
      messages: [],
      workItems: [],
      runs: [],
      operations: [],
      presence: new Map(),
      loading: false,
      failure: null,
      hasEarlier: false,
      loadingEarlier: false,
      actions: {
        send: vi.fn(),
        sync: vi.fn(async () => undefined),
        decide: vi.fn(),
        refreshOperations: vi.fn(async () => undefined),
        loadEarlier: vi.fn(async () => undefined),
      },
    }),
  };
});

vi.mock("@/hooks/useDelivery", () => ({
  useApps: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useMachines: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useProjects: () => ({
    data: [
      {
        id: "p1",
        name: "结算中心",
        description: "",
        links: [],
        apps: [],
        avatar: "",
        created_by: "u1",
        created_at: "2026-11-05T06:00:00Z",
        updated_at: "2026-11-05T06:00:00Z",
        version: 1,
      },
    ],
    loading: false,
    failure: null,
    reload: () => undefined,
  }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useTopicRunHistory", () => ({
  useTopicRunHistory: () => ({ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }),
}));

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    user: { id: "u1" },
  }),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
    updateTopic: vi.fn(async () => ({})),
  };
});

function Harness() {
  const route = useRoute();
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <SidebarProvider>
            <ConversationPage topicId={route.name === "topics" ? route.id : null} />
          </SidebarProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  writeTopicLayout("w1:u1", "split");
  window.history.replaceState(null, "", "#/topics/t1");
});

describe("话题页的信息分层", () => {
  it("顶部不重复可见性与项目，状态仍在；详情栏不展示待处理工作", async () => {
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());

    const head = document.querySelector(".chat-head") as HTMLElement;
    expect(within(head).queryByText("公开")).toBeNull();
    expect(within(head).queryByText("结算中心")).toBeNull();
    expect(within(head).getAllByText("进行中").length).toBeGreaterThan(0);

    const detail = screen.getByRole("complementary", { name: "详情" });
    expect(within(detail).queryByText("待处理工作")).toBeNull();
    // Project stays visible and editable in the detail panel.
    expect(within(detail).getByText("项目")).toBeTruthy();
    expect(within(detail).getByText("结算中心")).toBeTruthy();
  });

  it("详情栏默认收起把舞台让给对话，点击右上角按钮平滑展开与收起", async () => {
    Object.defineProperty(window, "innerWidth", { value: 1440, configurable: true, writable: true });
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());

    const layout = document.querySelector(".chat-layout") as HTMLElement;
    const detail = screen.getByRole("complementary", { name: "详情" });
    const toggle = screen.getByRole("button", { name: "详情" });

    expect(layout.className).toContain("no-detail");
    expect(detail.className).toContain("is-collapsed");
    expect(toggle).toHaveAttribute("aria-pressed", "false");

    fireEvent.click(toggle);
    expect(layout.className).not.toContain("no-detail");
    expect(detail.className).not.toContain("is-collapsed");
    expect(toggle).toHaveAttribute("aria-pressed", "true");
  });

  it("窄屏的话题按钮打开完整话题栏，而不是只有标题的简易菜单", async () => {
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "话题" }));

    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByPlaceholderText("搜索名称、参与者…")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "新话题" })).toBeInTheDocument();
    expect(within(sheet).getByText("结算对账")).toBeInTheDocument();
  });

  it("顶部状态标签直接点击即可切换状态", async () => {
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());

    const head = document.querySelector(".chat-head") as HTMLElement;
    const trigger = within(head).getByRole("button", { name: "状态 进行中" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });

    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));

    await waitFor(() =>
      expect(vi.mocked(updateTopic)).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "w1" }),
        "t1",
        { status: "done" },
        1,
      ),
    );
  });

  it("详情栏的状态菜单与顶部共用同一套选项", async () => {
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());

    const detail = screen.getByRole("complementary", { name: "详情" });
    const trigger = within(detail).getByRole("button", { name: "状态 进行中" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });

    expect(await screen.findByRole("menuitem", { name: "待反馈" })).toBeTruthy();
    expect(screen.getByRole("menuitem", { name: "已取消" })).toBeTruthy();
  });
});

describe("子话题的返回位置", () => {
  it("返回在标题左侧，详情栏只留回传结论", async () => {
    const base = topics[0]!;
    Object.assign(base, { parent_topic_id: "p0" });
    try {
      render(<Harness />);
      await waitFor(() => expect(screen.getByRole("heading", { name: "结算对账" })).toBeInTheDocument());

      const head = document.querySelector(".chat-head") as HTMLElement;
      const title = within(head).getByRole("heading", { name: "结算对账" });
      const back = within(head).getByRole("button", { name: "返回" });
      expect(back.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

      const detail = screen.getByRole("complementary", { name: "详情" });
      expect(within(detail).queryByRole("button", { name: "返回" })).toBeNull();
      expect(within(detail).getByRole("button", { name: "回传结论" })).toBeInTheDocument();

      fireEvent.click(back);
      expect(window.location.hash).toBe("#/topics/p0");
    } finally {
      Object.assign(base, { parent_topic_id: undefined });
    }
  });
});
