import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { parseRoute, useRoute } from "@/lib/router";
import { writeTopicLayout } from "@/lib/topicLayout";
import { PreferencesProvider } from "@/providers/preferences";
import { ConversationPage } from "@/pages/ConversationPage";
import type { Agent, Project, WorkGroup } from "@/lib/catalog";
import type { Topic } from "@/lib/conversation";
import type { Member } from "@/lib/identity";
import { typeInto } from "./editor";

const mocks = vi.hoisted(() => ({
  createTopic: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopic: (...args: Parameters<typeof mocks.createTopic>) => mocks.createTopic(...args),
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    user: { id: "u1", display_name: "chenpeman" },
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

const TOPICS: Topic[] = [
  {
    id: "t1",
    workspace_id: "w1",
    title: "现有话题",
    visibility: "public",
    mode: "free",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [{ kind: "user", id: "u1", name: "chenpeman", role: "owner" }],
    subtopics: [],
    watermark: 0,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-24T02:00:00Z",
    updated_at: "2026-11-24T02:00:00Z",
    version: 1,
  } as unknown as Topic,
];

const AGENTS = [
  { id: "agent-1", name: "Gemini Neon", enabled: true, can_use: true },
  { id: "agent-2", name: "停用助手", enabled: false, can_use: true },
] as unknown as Agent[];

const MEMBERS = [
  { user_id: "u1", display_name: "chenpeman", email: "c@example.dev" },
  { user_id: "u2", display_name: "小林", email: "l@example.dev" },
] as unknown as Member[];

const GROUPS = [
  {
    id: "group-1",
    name: "设计小组",
    members: [{ id: "agent-1", name: "Gemini Neon", enabled: true, available: true }],
    routing_rules: [],
  },
] as unknown as WorkGroup[];

const PROJECTS = [
  { id: "p1", name: "PodGents Web" },
] as unknown as Project[];

vi.mock("@/hooks/useConversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useConversation")>();
  return {
    ...actual,
    useTopicList: () => ({
      topics: TOPICS,
      loading: false,
      failure: null,
      hasMore: false,
      loadingMore: false,
      reload: async () => undefined,
      loadMore: async () => undefined,
      remove: () => undefined,
    }),
    useConversation: (_config: unknown, topicId: string | null) => ({
      topic: TOPICS.find((item) => item.id === topicId) ?? null,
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
  useAgents: () => ({ data: AGENTS, loading: false, failure: null, reload: () => undefined }),
  useMachines: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useWorkGroups: () => ({ data: GROUPS, loading: false, failure: null, reload: () => undefined }),
  useProjects: () => ({ data: PROJECTS, loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: MEMBERS, loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useTopicRunHistory", () => ({
  useTopicRunHistory: () => ({ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }),
}));

function Harness() {
  const route = useRoute();
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <SidebarProvider>
            <ConversationPage
              topicId={route.name === "topics" ? route.id : null}
              creating={route.name === "topics" && Boolean(route.creating)}
            />
          </SidebarProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  mocks.createTopic.mockReset();
  mocks.createTopic.mockResolvedValue({ id: "t-new" });
  window.localStorage.clear();
  writeTopicLayout("w1:u1", "split");
  window.history.replaceState(null, "", "#/topics/t1");
});

describe("Single-page centered new topic stage", () => {
  it("parses #/topics/new as creating mode", () => {
    expect(parseRoute("#/topics/new")).toEqual({ name: "topics", id: null, creating: true });
  });

  it("opens the centered new-topic stage from the rail and creates a topic inline", async () => {
    render(<Harness />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "现有话题" })).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "新话题" }));

    await waitFor(() => expect(window.location.hash).toBe("#/topics/new"));
    expect(screen.getByRole("heading", { name: "chenpeman，想聊点什么？" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();

    // Pick a participant and switch speaking mode + visibility directly inside the stage.
    fireEvent.click(screen.getByRole("button", { name: "添加参与者" }));
    fireEvent.click(await screen.findByText("Gemini Neon"));
    fireEvent.click(screen.getByRole("button", { name: "可见性 公开" }));
    fireEvent.click(screen.getByRole("radio", { name: "指定发言" }));

    const editor = screen.getByRole("textbox", { name: "首条内容" });
    typeInto(editor, "重构话题页体验");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));

    await waitFor(() => expect(mocks.createTopic).toHaveBeenCalledTimes(1));
    expect(mocks.createTopic.mock.calls[0]![1]).toMatchObject({
      visibility: "private",
      mode: "directed",
      participants: [{ kind: "agent", id: "agent-1" }],
      first_message: { body_format: "markdown", body: "重构话题页体验" },
    });
    await waitFor(() => expect(window.location.hash).toBe("#/topics/t-new"));
  });
});
