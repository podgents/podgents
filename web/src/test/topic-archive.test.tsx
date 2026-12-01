import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { useRoute } from "@/lib/router";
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

let topics: Topic[] = [];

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
    useConversation: (_config: unknown, topicId: string | null) => ({
      topic: topics.find((item) => item.id === topicId) ?? null,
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
    workspace_id: "ws-1",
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

function rail() {
  return screen.getByRole("complementary", { name: "话题" });
}

function row(id: string) {
  return within(rail()).getByText(id).closest(".tl-item") as HTMLElement;
}

/**
 * After archiving the current topic, the right side returns to the unselected
 * state without opening another visible topic; selecting a topic leaves it.
 */
describe("归档当前话题", () => {
  beforeEach(() => {
    writeTopicLayout("w1:u1", "split");
    topics = [topic("t1"), topic("t2")];
    UPDATE_TOPIC.mockClear();
    window.history.replaceState(null, "", "#/topics/t1");
  });

  it("右侧回到未选择状态，再选话题可正常打开", async () => {
    render(<Harness />);

    fireEvent.click(within(row("t1")).getByRole("button", { name: "归档" }));

    await waitFor(() => expect(UPDATE_TOPIC).toHaveBeenCalledWith(expect.anything(), "t1", { archived: true }));
    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    expect(screen.getByRole("heading", { level: 1, name: "话题" })).toBeInTheDocument();
    expect(screen.getByText("选择一个话题开始")).toBeInTheDocument();

    fireEvent.click(within(rail()).getByText("t2"));
    await waitFor(() => expect(window.location.hash).toBe("#/topics/t2"));
    expect(screen.getByRole("heading", { name: "t2" })).toBeInTheDocument();
  });
});

