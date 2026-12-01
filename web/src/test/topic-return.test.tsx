import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { ApiFailure } from "@/lib/errors";
import { navigate, useRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";
import { writeTopicLayout } from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";
import type { Topic } from "@/lib/conversation";

const UPDATE_TOPIC = vi.fn(async (..._args: unknown[]) => undefined);

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    updateTopic: (...args: Parameters<typeof UPDATE_TOPIC>) => UPDATE_TOPIC(...args),
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    user: { id: "u1" },
  }),
}));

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

const NOT_FOUND = new ApiFailure({
  code: "not_found",
  message_key: "error.not_found",
  retryable: false,
  schema_version: "v1",
});

/** First-page rows. */
let topics: Topic[] = [];
/** Topics the detail endpoint can resolve, including rows beyond the loaded page. */
let details: Topic[] = [];
/** Topic ids whose detail request fails as missing. */
let failed = new Set<string>();
let hasMore = false;

vi.mock("@/hooks/useConversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useConversation")>();
  return {
    ...actual,
    useTopicList: () => ({
      topics,
      loading: false,
      failure: null,
      hasMore,
      loadingMore: false,
      reload: async () => undefined,
      loadMore: async () => undefined,
      remove: () => undefined,
    }),
    useConversation: (_config: unknown, topicId: string | null) => ({
      topic: details.find((item) => item.id === topicId) ?? null,
      messages: [],
      workItems: [],
      runs: [],
      operations: [],
      presence: new Map(),
      loading: false,
      failure: topicId && failed.has(topicId) ? NOT_FOUND : null,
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
  useProjects: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useTopicRunHistory", () => ({
  useTopicRunHistory: () => ({ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }),
}));

function topic(id: string): Topic {
  return {
    id,
    workspace_id: "w1",
    title: id,
    visibility: "public",
    mode: "free",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }],
    subtopics: [],
    watermark: 0,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-05T06:00:00Z",
    updated_at: "2026-11-05T06:00:00Z",
    version: 1,
  } as unknown as Topic;
}

/** The shell keeps the route hook mounted while another section is shown, like the app frame. */
function Shell() {
  const route = useRoute();
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <SidebarProvider>
            {route.name === "topics" ? (
              <ConversationPage topicId={route.id} />
            ) : (
              <div data-testid="elsewhere" />
            )}
          </SidebarProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

/**
 * Leaving the topics section and entering it again through the plain list entry
 * lands on the conversation that was open, not on the newest topic.
 */
describe("回到话题页", () => {
  beforeEach(() => {
    writeTopicLayout("w1:u1", "split");
    topics = [topic("t1"), topic("t2")];
    details = topics;
    failed = new Set();
    hasMore = false;
    UPDATE_TOPIC.mockClear();
  });

  it("打开离开前的话题", async () => {
    window.history.replaceState(null, "", "#/topics/t2");
    render(<Shell />);
    expect(await screen.findByRole("heading", { level: 1, name: "t2" })).toBeInTheDocument();

    // Another section is open, then the plain topics entry is used again.
    act(() => navigate("agents"));
    expect(await screen.findByTestId("elsewhere")).toBeInTheDocument();
    act(() => navigate("topics"));

    expect(await screen.findByRole("heading", { level: 1, name: "t2" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/topics/t2");
  });

  it("列表分页时直接打开记住的旧话题", async () => {
    details = [topic("t1"), topic("t2"), topic("t3")];
    hasMore = true;
    window.localStorage.setItem("podgents.lastTopic:w1:u1", "t3");
    window.history.replaceState(null, "", "#/agents");

    render(<Shell />);
    act(() => navigate("topics"));

    expect(await screen.findByRole("heading", { level: 1, name: "t3" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/topics/t3");
  });

  it("记住的话题加载失败时回退到第一个", async () => {
    hasMore = true;
    failed.add("gone");
    window.localStorage.setItem("podgents.lastTopic:w1:u1", "gone");
    window.history.replaceState(null, "", "#/agents");

    render(<Shell />);
    act(() => navigate("topics"));

    expect(await screen.findByRole("heading", { level: 1, name: "t1" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/topics/t1");
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBe("t1");
  });

  it("深链加载失败不会被记住", async () => {
    failed.add("gone");
    window.history.replaceState(null, "", "#/topics/gone");

    render(<Shell />);

    expect(await screen.findByText("没有找到这个资源")).toBeInTheDocument();
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBeNull();
  });

  it("记住的话题已不存在时打开第一个", async () => {
    window.localStorage.setItem("podgents.lastTopic:w1:u1", "gone");
    window.history.replaceState(null, "", "#/agents");

    render(<Shell />);
    act(() => navigate("topics"));

    expect(await screen.findByRole("heading", { level: 1, name: "t1" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/topics/t1");
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBe("t1");
  });

  it("归档当前话题后不再恢复它", async () => {
    window.history.replaceState(null, "", "#/topics/t1");
    const view = render(<Shell />);
    const rail = screen.getByRole("complementary", { name: "话题" });

    fireEvent.click(within(within(rail).getByText("t1").closest(".tl-item") as HTMLElement).getByRole("button", { name: "归档" }));

    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    expect(window.localStorage.getItem("podgents.lastTopic:w1:u1")).toBeNull();
    view.unmount();
  });
});
