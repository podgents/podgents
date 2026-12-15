import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ReactNode } from "react";

import { useBot } from "@/hooks/useBot";
import { ToastProvider } from "@/components/ui/toast";
import type { Agent, Machine } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const AGENTS: Agent[] = [
  {
    id: "a1",
    name: "值班 Bot",
    description: "自动巡检",
    visibility: "public",
    public: true,
    enabled: true,
    can_use: true,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m1",
    tool: "claude-code",
    model: "claude-sonnet-4",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "u1",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-07T00:00:00Z",
    runtime: { machine_state: "online", capabilities: [], blockers: [] },
    bot: {
      enabled: true,
      autonomy_paused: false,
      state: "sleeping",
      home_topic_id: "t-home",
      next_wake_at: "2026-12-08T01:00:00Z",
    },
  },
  {
    id: "a2",
    name: "普通助手",
    description: "日常协作",
    visibility: "public",
    public: true,
    enabled: true,
    can_use: true,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m1",
    tool: "pi",
    model: "gpt-4o",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "u1",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-06T00:00:00Z",
    runtime: { machine_state: "online", capabilities: [], blockers: [] },
  },
  {
    id: "a3",
    name: "林深的个人助理",
    description: "私有日常助理",
    visibility: "private",
    public: false,
    enabled: true,
    can_use: false,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m1",
    tool: "claude-code",
    model: "claude-sonnet-4",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "u2",
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-07T00:00:00Z",
    runtime: { machine_state: "online", capabilities: [], blockers: [] },
    bot: {
      enabled: true,
      autonomy_paused: false,
      state: "sleeping",
      home_topic_id: "t-private-home",
    },
  },
];

let agentFailureById: Record<string, ApiFailure> = {};
let conversationFailureOverride: ApiFailure | null = null;
const conversationTopicIds: Array<string | null> = [];

const MACHINES: Machine[] = [
  {
    id: "m1",
    name: "studio-01",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    tools: [],
    runtime_skills: [],
    registrations: [],
    created_at: "2026-12-01T00:00:00Z",
    version: 1,
  },
];

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useAgent: (_config: unknown, id: string) => ({
      data: agentFailureById[id] ? null : (AGENTS.find((item) => item.id === id) ?? null),
      loading: false,
      failure: agentFailureById[id] ?? null,
      reload: vi.fn(),
    }),
    useAgents: () => ({ data: AGENTS.slice(0, 2), loading: false, failure: null, reload: vi.fn() }),
    useAgentsPaged: () => ({
      items: AGENTS.slice(0, 2),
      loading: false,
      loadingMore: false,
      failure: null,
      hasMore: false,
      counts: { all: 2, bot: 1, mine: 2, public: 2, private: 0 },
      reload: vi.fn(),
      loadMore: vi.fn(),
    }),
    useMachines: () => ({ data: MACHINES, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useAgentActivity", () => ({
  useWorkspaceAgentRuns: () => ({ data: { rows: [] }, loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({
    members: [
      { user_id: "u1", display_name: "陈鹏", username: "chenpeman", role: "superadmin", app_ids: [] },
      { user_id: "u2", display_name: "林深", username: "linshen", role: "member", app_ids: [] },
    ],
    loading: false,
    failure: null,
    reload: vi.fn(),
  }),
}));

const sendMock = vi.fn(async () => undefined);
const syncMock = vi.fn(async () => undefined);

vi.mock("@/hooks/useControlPlane", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useControlPlane")>();
  return {
    ...actual,
    useMeta: () => ({ meta: null, loading: false, failure: null, reload: vi.fn() }),
    useEventStream: () => ({
      status: "open",
      events: [],
      cursor: 0,
      heartbeatAt: null,
      resetReason: null,
      resetCount: 0,
      failure: null,
      attempts: 1,
      retry: vi.fn(),
    }),
  };
});

vi.mock("@/hooks/useConversation", () => ({
  useConversation: (_config: unknown, topicId: string | null) => {
    conversationTopicIds.push(topicId);
    return {
      topic:
        topicId && !conversationFailureOverride
          ? {
              id: topicId,
              workspace_id: "ws-1",
              title: "值班 Bot",
              visibility: "public",
              status: "in_progress",
              mode: "directed",
              owner: { kind: "agent", id: "a1", name: "值班 Bot" },
              participants: [
                { kind: "user", id: "u1", name: "陈鹏", role: "member" },
                { kind: "agent", id: "a1", name: "值班 Bot", role: "owner" },
              ],
              watermark: 0,
              pending_work: 0,
              version: 1,
              created_at: "2026-12-01T00:00:00Z",
              updated_at: "2026-12-07T00:00:00Z",
            }
          : null,
      messages: [],
      workItems: [],
      runs: [],
      operations: [],
      presence: new Map(),
      loading: false,
      failure: topicId ? conversationFailureOverride : null,
      hasEarlier: false,
      loadingEarlier: false,
      actions: {
        send: sendMock,
        sync: syncMock,
        loadEarlier: vi.fn(),
        decide: vi.fn(),
        refreshOperations: vi.fn(),
      },
    };
  },
}));

vi.mock("@/providers/unread", () => ({
  useUnread: () => ({ count: 0, observe: vi.fn(), markRead: vi.fn() }),
}));

vi.mock("@/components/ui/sidebar", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/components/ui/sidebar")>();
  return {
    ...actual,
    SidebarTrigger: ({ children, ...props }: { children?: ReactNode }) => (
      <button type="button" {...props}>
        {children}
      </button>
    ),
  };
});

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" },
      user: { id: "u1", display_name: "陈鹏" },
      can: () => true,
    }),
  };
});

const { AgentsPage } = await import("@/pages/AgentsPage");
const { BotWorkbenchPage } = await import("@/pages/BotWorkbenchPage");

function wrap(node: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

function makeEvent(sequence: number, type: string, agentId: string): EventEnvelope {
  return {
    event_id: `ev-${sequence}`,
    type,
    schema_version: "v1",
    workspace_id: "ws-1",
    sequence,
    occurred_at: "2026-12-07T00:00:00Z",
    source: { kind: "system", id: "bot" },
    subject: { agent_id: agentId },
    causality: { trace_id: `tr-${sequence}` },
    versions: {},
    payload: {},
  };
}

afterEach(() => {
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
  agentFailureById = {};
  conversationFailureOverride = null;
  conversationTopicIds.length = 0;
  sendMock.mockClear();
  syncMock.mockClear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("AgentsPage Bot filter", () => {
  it("filters between All and Bot agents and routes Bots to the workbench", async () => {
    wrap(<AgentsPage />);
    expect(await screen.findByRole("heading", { level: 3, name: "值班 Bot" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 3, name: "普通助手" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "Bot 1" }));
    expect(screen.getByRole("heading", { level: 3, name: "值班 Bot" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 3, name: "普通助手" })).toBeNull();
    expect(screen.getByRole("link", { name: "值班 Bot" })).toHaveAttribute("href", "#/agents/a1/bot");
  });
});

describe("BotWorkbenchPage interactions", () => {
  it("sends starter chip directly, wakes, toggles pause, and triggers desktop Live Stage", async () => {
    const botPayload = {
      agent_id: "a1",
      workspace_id: "ws-1",
      configured: true,
      enabled: true,
      autonomy_paused: false,
      delegated_by: "u1",
      home_topic_id: "t-home",
      wake_slot_id: "",
      quiet_hours: { enabled: false, start: "22:00", end: "08:00", timezone: "UTC" },
      daily_wake_limit: 48,
      daily_token_budget: 0,
      min_wake_interval_seconds: 60,
      heartbeat_enabled: false,
      heartbeat_interval_minutes: 60,
      heartbeat_prompt: "",
      version: 2,
      status: {
        state: "sleeping",
        today_wake_count: 1,
        today_token_usage: 0,
        open_todo_count: 0,
        pending_followup_count: 0,
        routine_count: 0,
        pending_approval_count: 0,
        memory_bytes: 0,
        memory_max_bytes: 32768,
        browser_session: "bot-a1",
      },
    };

    const fetchSpy = vi.fn(async (url: RequestInfo | URL) => {
      const target = String(url);
      if (target.endsWith("/bot/pause")) {
        return new Response(
          JSON.stringify({ ...botPayload, autonomy_paused: true, version: 3, status: { ...botPayload.status, state: "paused" } }),
          { status: 200 },
        );
      }
      if (target.endsWith("/bot/wake")) {
        return new Response(JSON.stringify({ id: "wk-new", status: "queued" }), { status: 202 });
      }
      if (target.endsWith("/bot/memory")) {
        return new Response(
          JSON.stringify({ workspace_id: "ws-1", agent_id: "a1", content: "", size_bytes: 0, max_bytes: 32768, remaining_bytes: 32768, version: 0 }),
          { status: 200 },
        );
      }
      if (target.endsWith("/bot")) {
        return new Response(JSON.stringify(botPayload), { status: 200 });
      }
      return new Response(JSON.stringify([]), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);

    const openStage = vi.fn(async () => ({
      enabled: true,
      visible: true,
      mode: "mini" as const,
      sessionCount: 1,
      desktopCursorOverlay: false,
      supportsDesktopCursorOverlay: true,
    }));
    (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = {
      version: "0.1.0",
      platform: "darwin",
      checkForUpdates: vi.fn(async () => undefined),
      liveStage: {
        status: vi.fn(async () => ({
          enabled: true,
          visible: false,
          mode: "hidden",
          sessionCount: 0,
          desktopCursorOverlay: false,
          supportsDesktopCursorOverlay: true,
        })),
        setEnabled: vi.fn(),
        setDesktopCursorOverlay: vi.fn(),
        open: openStage,
        hide: vi.fn(),
        onStatus: vi.fn(() => () => undefined),
      },
    };

    wrap(<BotWorkbenchPage agentId="a1" />);

    const chip = await screen.findByRole("button", { name: "定时简报" });
    fireEvent.click(chip);
    await waitFor(() =>
      expect(sendMock).toHaveBeenCalledWith(
        "帮我建一个工作日 09:00 的例行简报，汇总待办与重点进展。",
        expect.objectContaining({ mentions: [] }),
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "立即唤醒" }));
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/a1/bot/wake",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "暂停自主" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "恢复自主" })).toBeInTheDocument());

    fireEvent.click(screen.getByRole("button", { name: "实时桌面" }));
    // In embedded mode, clicking the desktop button opens the right sidebar desktop tab with unified stage surfaces instead of popping a mini-window.
    expect(openStage).not.toHaveBeenCalled();
    expect(await screen.findByRole("tab", { name: "浏览器" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "本机桌面" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "打开视窗" })).toBeNull();

    // Collapsing the sidebar keeps it collapsed in embedded mode without opening any global dock or floating window.
    const collapseBtn =
      screen.queryByRole("button", { name: "侧栏" }) ??
      screen.getByRole("button", { name: /关闭|Close/ });
    fireEvent.click(collapseBtn);
    await waitFor(() => expect(screen.queryByRole("tab", { name: "本机桌面" })).toBeNull());
    expect(openStage).not.toHaveBeenCalled();
  });

  it("renders a calm private-Bot state without fetching bot or home topic when can_use is false", () => {
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify({}), { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);

    wrap(<BotWorkbenchPage agentId="a3" />);

    expect(screen.getByRole("heading", { level: 1, name: "林深的个人助理" })).toBeInTheDocument();
    expect(screen.getByText("私有 Bot · 仅 林深 可进入")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "配置" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "返回智能体列表" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(conversationTopicIds.every((id) => id === null)).toBe(true);
  });

  it("renders calm unavailable and permission states when agent access is denied or hidden", () => {
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify({}), { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);

    agentFailureById = {
      "hidden-bot": new ApiFailure({
        code: "not_found",
        message_key: "error.not_found",
        retryable: false,
        schema_version: "v1",
        details: {},
      }),
      "forbidden-bot": new ApiFailure({
        code: "forbidden",
        message_key: "error.forbidden",
        retryable: false,
        schema_version: "v1",
        details: {},
      }),
    };

    const { unmount } = wrap(<BotWorkbenchPage agentId="hidden-bot" />);
    expect(screen.getByText("无法进入此 Bot")).toBeInTheDocument();
    expect(screen.getByText("它可能是他人的私有 Bot，或已被删除。")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
    unmount();

    wrap(<BotWorkbenchPage agentId="forbidden-bot" />);
    expect(screen.getByText("暂不可进入此 Bot")).toBeInTheDocument();
    expect(screen.getByText("该 Bot 仅对创建者或有权限的成员开放。")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("renders a permission panel instead of a raw error when the home topic becomes inaccessible", async () => {
    const botPayload = {
      agent_id: "a1",
      workspace_id: "ws-1",
      configured: true,
      enabled: true,
      autonomy_paused: false,
      delegated_by: "u1",
      home_topic_id: "t-home",
      wake_slot_id: "",
      quiet_hours: { enabled: false, start: "22:00", end: "08:00", timezone: "UTC" },
      daily_wake_limit: 48,
      daily_token_budget: 0,
      min_wake_interval_seconds: 60,
      heartbeat_enabled: false,
      heartbeat_interval_minutes: 60,
      heartbeat_prompt: "",
      version: 2,
      status: {
        state: "sleeping",
        today_wake_count: 0,
        today_token_usage: 0,
        open_todo_count: 0,
        pending_followup_count: 0,
        routine_count: 0,
        pending_approval_count: 0,
        memory_bytes: 0,
        memory_max_bytes: 32768,
        browser_session: "bot-a1",
      },
    };
    const fetchSpy = vi.fn(async (url: RequestInfo | URL) => {
      if (String(url).endsWith("/bot")) return new Response(JSON.stringify(botPayload), { status: 200 });
      return new Response(JSON.stringify([]), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);
    conversationFailureOverride = new ApiFailure({
      code: "not_found",
      message_key: "error.not_found",
      retryable: false,
      schema_version: "v1",
      details: {},
    });

    wrap(<BotWorkbenchPage agentId="a1" />);

    expect(await screen.findByText("暂不可进入此 Bot")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("useBot SSE updates", () => {
  it("refreshes only when matching bot events arrive for the target agent", async () => {
    const fetchSpy = vi.fn(async () =>
      new Response(JSON.stringify({ agent_id: "a1", enabled: true, version: 1, status: { state: "sleeping" } }), {
        status: 200,
      }),
    );
    vi.stubGlobal("fetch", fetchSpy);

    const config = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };
    const { rerender } = renderHook(
      ({ events }: { events: EventEnvelope[] }) => useBot(config, "a1", { stream: { events } }),
      { initialProps: { events: [] as EventEnvelope[] } },
    );

    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

    // Unrelated agent event should not trigger reload.
    rerender({ events: [makeEvent(1, "bot.updated", "other-agent")] });
    await new Promise((resolve) => setTimeout(resolve, 25));
    expect(fetchSpy).toHaveBeenCalledTimes(1);

    // Matching agent event triggers reload.
    rerender({
      events: [makeEvent(1, "bot.updated", "other-agent"), makeEvent(2, "bot.wakeup.updated", "a1")],
    });
    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(2));
  });

  it("reloads on repeated stream resets with the same reason and ignores heartbeat cursor ticks", async () => {
    const fetchSpy = vi.fn(async () =>
      new Response(JSON.stringify({ agent_id: "a1", enabled: true, version: 1, status: { state: "sleeping" } }), {
        status: 200,
      }),
    );
    vi.stubGlobal("fetch", fetchSpy);

    const config = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };
    const { rerender } = renderHook(
      ({ cursor, resetReason, resetCount }: { cursor: number; resetReason: string | null; resetCount: number }) =>
        useBot(config, "a1", { stream: { events: [], cursor, resetReason, resetCount } }),
      { initialProps: { cursor: 10, resetReason: null as string | null, resetCount: 0 } },
    );

    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

    // First reset triggers reload.
    rerender({ cursor: 20, resetReason: "subscriber_overflow", resetCount: 1 });
    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(2));

    // Heartbeat cursor advance without a new reset should not reload.
    rerender({ cursor: 25, resetReason: "subscriber_overflow", resetCount: 1 });
    await new Promise((resolve) => setTimeout(resolve, 25));
    expect(fetchSpy).toHaveBeenCalledTimes(2);

    // Second reset with the exact same reason still triggers reload.
    rerender({ cursor: 40, resetReason: "subscriber_overflow", resetCount: 2 });
    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(3));
  });
});
