import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ReactNode } from "react";

import { BotDrawer, TopbarBotDock } from "@/components/shell/BotDock";
import "@/components/bot/BotWorkbench";
import { CommandRegistryProvider } from "@/components/shell/CommandPalette";
import { ToastProvider } from "@/components/ui/toast";
import { TooltipProvider } from "@/components/ui/tooltip";
import { catalogKey } from "@/hooks/useCatalog";
import type { BotView } from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { I18nProvider } from "@/lib/i18n";
import { invalidateShared, resetSharedReads } from "@/lib/resourceCache";
import { BotDockProvider } from "@/providers/botDock";
import { PreferencesProvider } from "@/providers/preferences";

const CONFIG = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };

function makeBotAgent(id: string, name: string, state: NonNullable<Agent["bot"]>["state"] = "sleeping"): Agent {
  return {
    id,
    name,
    description: "",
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
    updated_at: "2026-12-08T00:00:00Z",
    runtime: { machine_state: "online", capabilities: [], blockers: [] },
    bot: {
      enabled: true,
      autonomy_paused: state === "paused",
      state,
      home_topic_id: `topic-${id}`,
    },
  };
}

function makeBotView(agentId: string, state: BotView["status"]["state"] = "sleeping"): BotView {
  return {
    agent_id: agentId,
    workspace_id: "ws-1",
    configured: true,
    enabled: true,
    autonomy_paused: state === "paused",
    home_topic_id: `topic-${agentId}`,
    wake_slot_id: "",
    quiet_hours: { enabled: false, start: "22:00", end: "08:00", timezone: "Asia/Shanghai" },
    daily_wake_limit: 48,
    daily_token_budget: 0,
    min_wake_interval_seconds: 60,
    heartbeat_enabled: true,
    heartbeat_interval_minutes: 60,
    heartbeat_prompt: "",
    version: 1,
    status: {
      state,
      today_wake_count: 1,
      today_token_usage: 0,
      open_todo_count: 2,
      pending_followup_count: 0,
      routine_count: 1,
      pending_approval_count: 0,
      memory_bytes: 120,
      memory_max_bytes: 32768,
      browser_session: "",
    },
  };
}

const mocks = vi.hoisted(() => ({
  agents: [] as Agent[],
  listAgents: vi.fn<() => Promise<Agent[]>>(),
  getBot: vi.fn<(config: unknown, ws: string, agentId: string) => Promise<BotView>>(),
  listBotRoutines: vi.fn(async () => []),
  listBotWatchers: vi.fn(async () => []),
  listBotWebhooks: vi.fn(async () => []),
  listBotWakeups: vi.fn(async () => []),
  listBotTodos: vi.fn(async () => []),
  listBotFollowups: vi.fn(async () => []),
  getBotMemory: vi.fn(async () => ({
    workspace_id: "ws-1",
    agent_id: "bot-1",
    content: "",
    size_bytes: 0,
    max_bytes: 32768,
    remaining_bytes: 32768,
    version: 1,
  })),
  listBotTakeovers: vi.fn(async () => []),
  streamEvents: [] as EventEnvelope[],
  streamCursor: 0,
  streamEnabledCalls: [] as boolean[],
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: CONFIG,
      user: { id: "u1", display_name: "陈鹏" },
      can: () => true,
    }),
    useOptionalSession: () => ({
      config: CONFIG,
      user: { id: "u1", display_name: "陈鹏" },
      can: () => true,
    }),
  };
});

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return {
    ...actual,
    listAgents: () => mocks.listAgents(),
    getAgent: async (_config: unknown, _ws: string, agentId: string) => {
      const match = mocks.agents.find((item) => item.id === agentId);
      if (!match) throw new Error("not found");
      return match;
    },
    listMachines: async () => [],
  };
});

vi.mock("@/lib/bot", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/bot")>();
  return {
    ...actual,
    getBot: (...args: Parameters<typeof mocks.getBot>) => mocks.getBot(...args),
    listBotRoutines: () => mocks.listBotRoutines(),
    listBotWatchers: () => mocks.listBotWatchers(),
    listBotWebhooks: () => mocks.listBotWebhooks(),
    listBotWakeups: () => mocks.listBotWakeups(),
    listBotTodos: () => mocks.listBotTodos(),
    listBotFollowups: () => mocks.listBotFollowups(),
    getBotMemory: () => mocks.getBotMemory(),
    listBotTakeovers: () => mocks.listBotTakeovers(),
  };
});

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useControlPlane", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useControlPlane")>();
  return {
    ...actual,
    useMeta: () => ({ meta: null, loading: false, failure: null, reload: vi.fn() }),
    useEventStream: (_config: unknown, enabled = true) => {
      mocks.streamEnabledCalls.push(Boolean(enabled));
      return {
        status: "open",
        events: mocks.streamEvents,
        cursor: mocks.streamCursor,
        heartbeatAt: null,
        resetReason: null,
        resetCount: 0,
        failure: null,
        attempts: 1,
        retry: vi.fn(),
      };
    },
  };
});

vi.mock("@/hooks/useConversation", () => ({
  useConversation: (_config: unknown, topicId: string | null) => ({
    topic: topicId
      ? {
          id: topicId,
          workspace_id: "ws-1",
          title: "Bot Home",
          visibility: "public",
          status: "in_progress",
          mode: "directed",
          owner: { kind: "agent", id: "bot-1", name: "值班助手" },
          participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "member" }],
          watermark: 1,
          pending_work: 0,
          version: 1,
          created_at: "2026-12-01T00:00:00Z",
          updated_at: "2026-12-08T00:00:00Z",
        }
      : null,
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
      send: vi.fn(async () => undefined),
      sync: vi.fn(async () => undefined),
      loadEarlier: vi.fn(),
      decide: vi.fn(),
      refreshOperations: vi.fn(),
    },
  }),
}));

vi.mock("@/providers/unread", () => ({
  useUnread: () => ({
    unread: new Set<string>(),
    count: 0,
    isUnread: () => false,
    markRead: vi.fn(),
    observe: vi.fn(),
  }),
}));

function renderDock(children?: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <CommandRegistryProvider>
            <TooltipProvider delayDuration={0}>
              <BotDockProvider config={CONFIG} scope="ws-1|u1" enabled>
                <TopbarBotDock />
                <BotDrawer />
                {children}
              </BotDockProvider>
            </TooltipProvider>
          </CommandRegistryProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

beforeEach(() => {
  resetSharedReads();
  window.localStorage.clear();
  window.location.hash = "#/apps";
  mocks.agents = [];
  mocks.streamEvents = [];
  mocks.streamCursor = 0;
  mocks.streamEnabledCalls = [];
  mocks.listAgents.mockReset().mockImplementation(async () => mocks.agents);
  mocks.getBot.mockReset().mockImplementation(async (_cfg, _ws, id) => {
    const match = mocks.agents.find((item) => item.id === id);
    return makeBotView(id, match?.bot?.state ?? "sleeping");
  });
  mocks.listBotRoutines.mockClear();
  mocks.listBotTodos.mockClear();
});

afterEach(() => {
  resetSharedReads();
});

describe("Topbar Bot Dock and Side Drawer", () => {
  it("stays hidden when no enabled Bot exists", async () => {
    mocks.agents = [
      {
        ...makeBotAgent("a-normal", "普通助手"),
        bot: undefined,
      },
    ];
    const { container } = renderDock();
    await waitFor(() => expect(mocks.listAgents).toHaveBeenCalled());
    expect(container.querySelector("[data-bot-dock]")).toBeNull();
  });

  it("opens and toggles a single Bot in a non-disruptive floating drawer without changing route", async () => {
    mocks.agents = [makeBotAgent("bot-1", "值班助手", "working")];
    const { container } = renderDock();

    const trigger = await waitFor(() => {
      const button = container.querySelector<HTMLButtonElement>('[data-bot-dock="single"]');
      expect(button).not.toBeNull();
      return button!;
    });

    expect(trigger).toHaveAttribute("data-state", "working");
    expect(trigger.querySelector(".bot-dock-orbit")).not.toBeNull();
    expect(trigger.querySelector(".bot-dock-wave")).not.toBeNull();

    // Clicking opens the floating side drawer while leaving the current page hash intact.
    fireEvent.click(trigger);

    const drawer = await waitFor(() => {
      const node = document.querySelector<HTMLElement>("[data-bot-drawer]");
      expect(node).not.toBeNull();
      return node!;
    });

    expect(window.location.hash).toBe("#/apps");
    expect(drawer).toHaveAttribute("data-expanded", "false");
    expect(await screen.findByText("定时简报", {}, { timeout: 4000 })).toBeInTheDocument();
    // Inspector data stays idle until the inspector panel is opened.
    expect(mocks.listBotRoutines).not.toHaveBeenCalled();

    // Toggling the inspector expands the drawer width and loads inspector tabs.
    const panelButton = screen.getByRole("button", { name: "侧栏" });
    fireEvent.click(panelButton);
    await waitFor(() => expect(drawer).toHaveAttribute("data-expanded", "true"));
    await waitFor(() => expect(mocks.listBotRoutines).toHaveBeenCalled());

    // Keyboard shortcut Cmd+. toggles the drawer closed.
    fireEvent.keyDown(window, { key: ".", metaKey: true });
    await waitFor(() => expect(document.querySelector("[data-bot-drawer]")).toBeNull());
  });

  it("supports multiple Bots with overflow popover, inline drawer switching, and expand-to-workbench", async () => {
    mocks.agents = [
      makeBotAgent("bot-1", "值班助手", "sleeping"),
      makeBotAgent("bot-2", "巡检官", "needs_you"),
      makeBotAgent("bot-3", "日报管家", "sleeping"),
      makeBotAgent("bot-4", "发布小秘书", "sleeping"),
    ];
    const { container } = renderDock();

    const cluster = await waitFor(() => {
      const node = container.querySelector<HTMLElement>('[data-bot-dock="cluster"]');
      expect(node).not.toBeNull();
      return node!;
    });

    // Highest-priority attention Bot is featured automatically; 4th Bot sits in +1 overflow.
    const attentionChip = cluster.querySelector<HTMLButtonElement>('[data-bot-id="bot-2"]');
    expect(attentionChip).toHaveAttribute("data-featured", "true");
    const moreBtn = screen.getByRole("button", { name: "更多 Bot (1)" });

    // Open the 4th Bot from the overflow popover.
    fireEvent.click(moreBtn);
    const fourthOption = await screen.findByRole("button", { name: "发布小秘书" });
    fireEvent.click(fourthOption);

    await waitFor(() => expect(document.querySelector("[data-bot-drawer]")).not.toBeNull());
    const switchBtn = await screen.findByRole("button", { name: "切换 Bot" }, { timeout: 4000 });
    expect(switchBtn).toHaveTextContent("发布小秘书");

    // Switch inline to another Bot without leaving the drawer.
    switchBtn.focus();
    fireEvent.keyDown(switchBtn, { key: "Enter" });
    const secondItem = await screen.findByRole("menuitem", { name: /巡检官/ });
    fireEvent.click(secondItem);
    await waitFor(() => expect(screen.getByRole("button", { name: "切换 Bot" })).toHaveTextContent("巡检官"));

    // Expanding to the full workbench navigates to the Bot route and dismisses the drawer.
    const expandBtn = screen.getByRole("button", { name: "在完整工作台打开" });
    fireEvent.click(expandBtn);
    expect(window.location.hash).toBe("#/agents/bot-2/bot");
    await waitFor(() => expect(document.querySelector("[data-bot-drawer]")).toBeNull());
  });

  it("refreshes the topbar dock immediately when the shared agents cache is invalidated", async () => {
    mocks.agents = [];
    const { container } = renderDock();

    await waitFor(() => expect(mocks.listAgents).toHaveBeenCalledTimes(1));
    expect(container.querySelector("[data-bot-dock]")).toBeNull();

    mocks.agents = [makeBotAgent("bot-new", "新启用的 Bot", "sleeping")];
    act(() => {
      invalidateShared(catalogKey(CONFIG, "agents"));
    });

    await waitFor(() => {
      expect(container.querySelector('[data-bot-dock="single"]')).not.toBeNull();
    });
    expect(screen.getByText("新启用的 Bot")).toBeInTheDocument();
  });

  it("keeps the scheduled SSE refresh when unrelated events arrive within the debounce window and reuses the dock stream in the drawer", async () => {
    const makeEvent = (sequence: number, type: string, subject: EventEnvelope["subject"]): EventEnvelope => ({
      event_id: `ev-${sequence}`,
      type,
      schema_version: "v1",
      workspace_id: "ws-1",
      sequence,
      occurred_at: "2026-12-08T04:00:00Z",
      source: { kind: "system", id: "bot" },
      subject,
      causality: { trace_id: `tr-${sequence}` },
      versions: {},
      payload: {},
    });

    mocks.agents = [makeBotAgent("bot-1", "值班助手", "sleeping")];
    const { container, rerender } = renderDock();

    const trigger = await waitFor(() => {
      const node = container.querySelector<HTMLButtonElement>('[data-bot-dock="single"]');
      expect(node).not.toBeNull();
      return node!;
    });
    expect(trigger).toHaveAttribute("data-state", "sleeping");
    expect(mocks.listAgents).toHaveBeenCalledTimes(1);

    // Emit a Bot state event followed immediately by an unrelated topic event within the 400ms window.
    mocks.agents = [makeBotAgent("bot-1", "值班助手", "working")];
    mocks.streamEvents = [makeEvent(1, "run.started", { agent_id: "bot-1" })];
    mocks.streamCursor = 1;
    rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <CommandRegistryProvider>
              <TooltipProvider delayDuration={0}>
                <BotDockProvider config={CONFIG} scope="ws-1|u1" enabled>
                  <TopbarBotDock />
                  <BotDrawer />
                </BotDockProvider>
              </TooltipProvider>
            </CommandRegistryProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    mocks.streamEvents = [
      ...mocks.streamEvents,
      makeEvent(2, "message.created", { topic_id: "other-topic" }),
    ];
    mocks.streamCursor = 2;
    rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <CommandRegistryProvider>
              <TooltipProvider delayDuration={0}>
                <BotDockProvider config={CONFIG} scope="ws-1|u1" enabled>
                  <TopbarBotDock />
                  <BotDrawer />
                </BotDockProvider>
              </TooltipProvider>
            </CommandRegistryProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(
      () => {
        expect(container.querySelector('[data-bot-dock="single"]')).toHaveAttribute("data-state", "working");
      },
      { timeout: 2000 },
    );

    // Opening the drawer passes the shared dock stream so BotWorkbench keeps its own useEventStream disabled.
    mocks.streamEnabledCalls = [];
    fireEvent.click(container.querySelector<HTMLButtonElement>('[data-bot-dock="single"]')!);
    expect(await screen.findByText("定时简报", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(mocks.streamEnabledCalls).toContain(false);
  });
});
