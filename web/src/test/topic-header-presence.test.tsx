import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

import { SidebarProvider } from "@/components/ui/sidebar";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { useRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";
import { writeTopicLayout } from "@/lib/topicLayout";
import { ConversationPage } from "@/pages/ConversationPage";
import type { Agent } from "@/lib/catalog";
import type { PresenceEntry, PresenceState } from "@/lib/presence";
import type { Topic } from "@/lib/conversation";

const AGENTS: Agent[] = [
  "客户端开发工程师",
  "后端开发工程师",
  "Static Reviewer",
  "测试工程师",
  "文档工程师",
  "发布工程师",
].map((name, index) => ({
  id: `agent-${index + 1}`,
  name,
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  machine_id: "machine-1",
  tool: "claude-code",
  model: "claude-sonnet-5",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "",
  work_dir: "",
  my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
  skills: [],
  runtime_skills: [],
  mcp_servers: [],
  variables: [],
  created_by: "u1",
  created_at: "2026-11-04T10:00:00Z",
  avatar: "",
  updated_at: "2026-11-04T10:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
}));

const STATES: PresenceState[] = ["thinking", "working", "done", "idle", "silent", "error"];

function presenceOf(count: number): Map<string, PresenceEntry> {
  const map = new Map<string, PresenceEntry>();
  for (let index = 0; index < count; index += 1) {
    map.set(`agent-${index + 1}`, {
      agentId: `agent-${index + 1}`,
      state: STATES[index % STATES.length]!,
      sequence: index,
      eventType: "run.updated",
    });
  }
  return map;
}

const topic = {
  id: "t1",
  workspace_id: "ws-1",
  title: "设计工作流编排与执行引擎（类快捷指令）",
  visibility: "public",
  mode: "free",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    ...AGENTS.map((agent, index) => ({
      kind: "agent" as const,
      id: agent.id,
      name: agent.name,
      role: index === 0 ? ("owner" as const) : ("member" as const),
    })),
  ],
  subtopics: [],
  project_id: "",
  watermark: 0,
  pending_work: 1,
  created_by: "u1",
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 1,
} as unknown as Topic;

/** How many agents this render sees, and what they are doing. */
let agentCount = 6;
let presence = presenceOf(6);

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
      topics: [topic],
      loading: false,
      failure: null,
      hasMore: false,
      loadingMore: false,
      reload: async () => undefined,
      loadMore: async () => undefined,
      remove: () => undefined,
    }),
    useConversation: () => ({
      topic: { ...topic, participants: topic.participants.slice(0, agentCount + 1) },
      messages: [],
      workItems: [],
      runs: [],
      operations: [],
      presence,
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
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  useProjects: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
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

const header = () => document.querySelector(".chat-title") as HTMLElement;

async function renderHeader() {
  render(<Harness />);
  await waitFor(() => expect(screen.getByRole("heading", { name: topic.title })).toBeInTheDocument());
}

beforeEach(() => {
  writeTopicLayout("w1:u1", "split");
  agentCount = 6;
  presence = presenceOf(6);
  window.history.replaceState(null, "", "#/topics/t1");
});

describe("话题头部的同时执行", () => {
  it("同时只有一位 Agent 展开说明，其余停在头像上", async () => {
    await renderHeader();

    const chips = Array.from(header().querySelectorAll(".pres"));
    expect(chips).toHaveLength(4);

    const captioned = chips.filter((chip) => !chip.classList.contains("is-tight"));
    expect(captioned).toHaveLength(1);
    expect(captioned[0]).toHaveAttribute("data-state", "thinking");
    expect(captioned[0]).toHaveTextContent("客户端开发工程师");
  });

  it("头像数量有上限，多出来的 Agent 用计数收口", async () => {
    await renderHeader();

    expect(header().querySelectorAll(".pres")).toHaveLength(4);
    const folded = header().querySelector(".pres-more");
    expect(folded).toHaveTextContent("+2");
    expect(folded).toHaveAttribute("title", "文档工程师、发布工程师");
  });

  it("停止全部仍然留在头部，不被在场上限裁掉", async () => {
    presence = new Map([["agent-1", { agentId: "agent-1", state: "thinking", sequence: 1, eventType: "run.updated" }]]);
    await renderHeader();

    const stop = screen.getByRole("button", { name: "停止全部" });
    expect(stop.parentElement).toBe(header());
    expect(stop.closest(".presence")).toBeNull();
  });

  it("只有两位 Agent 时无需收口", async () => {
    agentCount = 2;
    presence = presenceOf(2);
    await renderHeader();

    expect(header().querySelectorAll(".pres")).toHaveLength(2);
    expect(header().querySelector(".pres-more")).toBeNull();
  });
});
