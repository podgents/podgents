import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { writeTopicLayout } from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";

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

const conversationState = vi.hoisted(() => ({
  topic: null as Record<string, unknown> | null,
  failure: null as { code: string; messageKey: string; retryable: boolean } | null,
  loading: false,
}));

vi.mock("@/hooks/useConversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useConversation")>();
  return {
    ...actual,
    useTopicList: () => ({
      topics: [],
      loading: false,
      failure: null,
      hasMore: false,
      loadingMore: false,
      reload: async () => undefined,
      loadMore: async () => undefined,
      remove: () => undefined,
    }),
    useConversation: () => ({
      topic: conversationState.topic,
      messages: [],
      workItems: [],
      runs: [],
      operations: [],
      presence: new Map(),
      loading: conversationState.loading,
      failure: conversationState.failure,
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

vi.mock("@/hooks/useDelivery", () => ({
  useApps: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

// The resource read stays pending, so only the failure handling decides whether the column appears.
vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listTopicResources: vi.fn(() => new Promise(() => undefined)) };
});

function renderPage() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <SidebarProvider>
            <ConversationPage topicId="topic-1" />
          </SidebarProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("话题加载失败时的详情栏", () => {
  beforeEach(() => {
    writeTopicLayout("w1:u1", "split");
    Object.defineProperty(window, "innerWidth", { value: 1440, configurable: true });
    conversationState.topic = null;
    conversationState.failure = null;
    conversationState.loading = false;
  });

  it("面板收起时不挂加载骨架，读屏不会在没有侧栏时听到加载中", () => {
    conversationState.loading = true;
    renderPage();

    expect(document.querySelector('[data-slot="topic-detail-skeleton"]')).toBeNull();
    expect(document.querySelector('[data-slot="topic-detail"]')).toBeNull();
  });

  it("话题加载失败后不再停在骨架，右侧让位给会话区的错误与刷新", () => {
    conversationState.failure = { code: "not_found", messageKey: "error.not_found", retryable: false };
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "详情" }));
    expect(document.querySelector('[data-slot="topic-detail-skeleton"]')).toBeNull();
    expect(document.querySelector('[data-slot="topic-detail"]')).toBeNull();
  });

  it("打开面板且话题仍在加载时显示统一骨架", () => {
    conversationState.loading = true;
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "详情" }));
    expect(document.querySelector('[data-slot="topic-detail-skeleton"]')).not.toBeNull();
  });
});
