import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState, type ReactNode } from "react";

import { BotConfigPane, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { AgentStage } from "@/components/agents/AgentStage";
import { BotDesktopTab } from "@/components/bot/BotDesktopTab";
import { BotMemoryTab, type BotMemoryDraftSession } from "@/components/bot/BotMemoryTab";
import { BotPanel, type BotPanelTab } from "@/components/bot/BotPanel";
import { BotRoutinesTab } from "@/components/bot/BotRoutinesTab";
import { BotTodosTab } from "@/components/bot/BotTodosTab";
import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { ToastProvider } from "@/components/ui/toast";
import type { LiveStageController } from "@/hooks/useBot";
import type { BotMemory, BotTodo, BotView, BotWakeup } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import type { Workflow } from "@/lib/workflows";
import { PreferencesProvider } from "@/providers/preferences";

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

const CONFIG = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };

const BOT_AGENT: Agent = {
  id: "bot-1",
  name: "值班助手",
  description: "7x24 巡检与待办跟进",
  visibility: "private",
  public: false,
  enabled: true,
  config_version: 2,
  runtime_kind: "machine",
  machine_id: "m1",
  tool: "claude-code",
  model: "claude-sonnet-4",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  runtime_pool: {
    scheduling_mode: "priority",
    failover: { enabled: true, allow_cross_tool: false, max_attempts: 2, cooldown_seconds: 60 },
    slots: [
      {
        id: "slot-1",
        enabled: true,
        priority: 1,
        weight: 1,
        runtime_kind: "machine",
        machine_id: "m1",
        tool: "claude-code",
        model: "claude-sonnet-4",
        thinking_level: "",
        fast_mode: false,
        launch_args: [],
      },
      {
        id: "slot-cheap",
        enabled: true,
        priority: 2,
        weight: 1,
        runtime_kind: "machine",
        machine_id: "m1",
        tool: "pi",
        model: "gpt-4o-mini",
        thinking_level: "",
        fast_mode: false,
        launch_args: [],
      },
    ],
  },
  role_prompt: "",
  work_dir: "",
  my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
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
    home_topic_id: "topic-home-1",
    next_wake_at: new Date(Date.now() + 30 * 60_000).toISOString(),
  },
};

const MACHINE: Machine = {
  id: "m1",
  name: "mac-studio",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-12-01T00:00:00Z",
  version: 1,
};

const MEMBERS: Member[] = [
  { user_id: "u1", email: "alice@example.com", display_name: "陈鹏", role: "superadmin", app_ids: [] } as Member,
  { user_id: "u2", email: "bob@example.com", display_name: "林深", role: "member", app_ids: [] } as Member,
  { user_id: "u3", email: "carol@example.com", display_name: "周岚", role: "member", app_ids: [] } as Member,
];

function sampleBotView(overrides: Partial<BotView> = {}): BotView {
  return {
    agent_id: "bot-1",
    workspace_id: "ws-1",
    configured: true,
    enabled: true,
    autonomy_paused: false,
    delegated_by: "u1",
    delegated_by_name: "陈鹏",
    home_topic_id: "topic-home-1",
    wake_slot_id: "slot-cheap",
    quiet_hours: { enabled: true, start: "22:00", end: "08:00", timezone: "Asia/Shanghai" },
    daily_wake_limit: 48,
    daily_token_budget: 200000,
    min_wake_interval_seconds: 60,
    heartbeat_enabled: false,
    heartbeat_interval_minutes: 60,
    heartbeat_prompt: "Check pending work.",
    version: 3,
    status: {
      state: "sleeping",
      next_wake_at: new Date(Date.now() + 30 * 60_000).toISOString(),
      today_wake_count: 5,
      today_token_usage: 12000,
      open_todo_count: 1,
      pending_followup_count: 1,
      routine_count: 1,
      pending_approval_count: 0,
      memory_bytes: 64,
      memory_max_bytes: 32768,
      browser_session: "bot-bot1",
    },
    ...overrides,
  };
}

const SAMPLE_ROUTINE: Workflow = {
  id: "wf-1",
  workspace_id: "ws-1",
  bot_agent_id: "bot-1",
  target_topic_id: "topic-home-1",
  silent_on_no_reply: true,
  slot_id: "slot-cheap",
  name: "工作日晨报",
  description: "",
  icon: "bot",
  color: "sage",
  enabled: true,
  hide_topic: true,
  trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * 1-5", timezone: "Asia/Shanghai" },
  steps: [{ id: "s1", kind: "agent", agent_id: "bot-1", instruction: "汇总昨日进展" }],
  next_run_at: new Date(Date.now() + 3600_000).toISOString(),
  run_count: 4,
  created_by: "u1",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-07T00:00:00Z",
  version: 2,
};

const SAMPLE_WAKEUPS: BotWakeup[] = [
  {
    id: "wk-1",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    source: "routine",
    prompt: "工作日晨报",
    scheduled_at: new Date(Date.now() - 600_000).toISOString(),
    status: "completed",
    run_id: "run-99",
    created_at: new Date(Date.now() - 600_000).toISOString(),
  },
  {
    id: "wk-2",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    source: "heartbeat",
    prompt: "常规巡检",
    scheduled_at: new Date(Date.now() - 1800_000).toISOString(),
    status: "silent",
    created_at: new Date(Date.now() - 1800_000).toISOString(),
  },
  {
    id: "wk-3",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    source: "followup",
    prompt: "夜间复查",
    scheduled_at: new Date(Date.now() - 3600_000).toISOString(),
    status: "skipped_quiet_hours",
    created_at: new Date(Date.now() - 3600_000).toISOString(),
  },
];

function wrap(node: ReactNode, locale: "zh-CN" | "en" = "zh-CN") {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred={locale}>
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

function makeStage(overrides: Partial<LiveStageController> = {}): LiveStageController {
  return {
    supported: false,
    status: null,
    busy: false,
    open: vi.fn(async () => undefined),
    hide: vi.fn(async () => undefined),
    setEnabled: vi.fn(async () => undefined),
    setCursorOverlay: vi.fn(async () => undefined),
    ...overrides,
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Bot entries on Agent card and detail stage", () => {
  it("routes enabled Bot card straight to #/agents/{id}/bot with live state and next wake", () => {
    wrap(
      <AgentCard
        agent={BOT_AGENT}
        machineName="mac-studio"
        machineState="online"
        onStartTopic={vi.fn()}
      />,
    );

    expect(screen.getByRole("link", { name: "值班助手" })).toHaveAttribute("href", "#/agents/bot-1/bot");
    expect(screen.getByRole("link", { name: "工作台" })).toHaveAttribute("href", "#/agents/bot-1/bot");
    expect(screen.queryByRole("link", { name: "智能体详情" })).toBeNull();
    expect(screen.getByText("休眠中")).toBeInTheDocument();
    expect(screen.getByText(/下次/)).toBeInTheDocument();
  });

  it("routes unusable private Bot card to #/agents/{id} without redundant detail link", () => {
    const privateBot: Agent = {
      ...BOT_AGENT,
      visibility: "private",
      public: false,
      can_use: false,
      created_by: "u2",
    };
    wrap(
      <AgentCard
        agent={privateBot}
        machineName="mac-studio"
        machineState="online"
        onStartTopic={vi.fn()}
      />,
    );

    expect(screen.getByRole("link", { name: "值班助手" })).toHaveAttribute("href", "#/agents/bot-1");
    expect(screen.queryByRole("link", { name: "工作台" })).toBeNull();
    expect(screen.queryByRole("link", { name: "智能体详情" })).toBeNull();
  });

  it("shows direct Bot workbench action on AgentStage even for non-managing members", () => {
    const onOpenBot = vi.fn();
    wrap(
      <AgentStage
        agent={BOT_AGENT}
        machine={MACHINE}
        overview={null}
        buckets={[]}
        canManage={false}
        onConfigure={vi.fn()}
        onOpenBot={onOpenBot}
        onToggleEnabled={vi.fn()}
        onToggleArchived={vi.fn()}
        onDuplicate={vi.fn()}
      />,
    );

    const btn = screen.getByRole("button", { name: "Bot 工作台" });
    fireEvent.click(btn);
    expect(onOpenBot).toHaveBeenCalledTimes(1);
  });
});

describe("BotConfigPane", () => {
  it("enables Bot mode in one click and saves heartbeat updates with If-Match", async () => {
    const disabledView = sampleBotView({
      configured: false,
      enabled: false,
      version: 0,
      status: { ...sampleBotView().status, state: "disabled" },
    });
    const enabledView = sampleBotView({ version: 1 });
    const savedView = sampleBotView({ version: 2, heartbeat_enabled: true, heartbeat_interval_minutes: 30 });

    const fetchSpy = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
      const target = String(url);
      if (target.endsWith("/bot/enable")) {
        return new Response(JSON.stringify(enabledView), { status: 200 });
      }
      if (target.endsWith("/bot") && init?.method === "PATCH") {
        return new Response(JSON.stringify(savedView), { status: 200 });
      }
      return new Response(JSON.stringify(disabledView), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);

    const onChanged = vi.fn();
    wrap(<BotConfigPane agent={BOT_AGENT} members={MEMBERS} canManage botView={disabledView} onChanged={onChanged} />);

    fireEvent.click(screen.getByRole("switch", { name: "启用 7×24 Bot 模式" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalledWith(enabledView));

    fireEvent.click(screen.getByRole("switch", { name: "周期巡检" }));
    fireEvent.click(screen.getByRole("button", { name: "30m" }));
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));

    await waitFor(() => {
      const patchCall = fetchSpy.mock.calls.find(
        ([u, init]) => String(u).endsWith("/bot") && init?.method === "PATCH",
      );
      expect(patchCall).toBeTruthy();
      const init = patchCall![1] as RequestInit;
      expect((init.headers as Record<string, string>)["If-Match"]).toBe("1");
      expect(JSON.parse(String(init.body))).toEqual({
        heartbeat_enabled: true,
        heartbeat_interval_minutes: 30,
      });
    });
  });

  it("blocks save when quiet hours start equals end", () => {
    const view = sampleBotView({
      quiet_hours: { enabled: true, start: "22:00", end: "08:00", timezone: "Asia/Shanghai" },
    });
    wrap(<BotConfigPane agent={BOT_AGENT} members={MEMBERS} canManage botView={view} />);

    fireEvent.change(screen.getByLabelText("结束"), { target: { value: "22:00" } });
    expect(screen.getByText("开始与结束时间不能相同")).toBeInTheDocument();
  });

  it("enforces private-only Bot toggle, locks delegated_by to creator, and maps server reasons", () => {
    expect(errorReasonKey("conflict", "bot_private_only")).toBe(
      "error.reason.conflict.bot_private_only",
    );
    expect(errorReasonKey("unsupported_configuration", "bot_private_only")).toBe(
      "error.reason.unsupported_configuration.bot_private_only",
    );
    expect(errorReasonKey("forbidden", "delegated_by_must_be_self")).toBe(
      "error.reason.forbidden.delegated_by_must_be_self",
    );
    expect(errorReasonKey("forbidden", "bot_memory_manager_only")).toBe(
      "error.reason.forbidden.bot_memory_manager_only",
    );
    expect(errorReasonKey("forbidden", "not_followup_owner")).toBe(
      "error.reason.forbidden.not_followup_owner",
    );
    expect(errorReasonKey("conflict", "wakeup_already_queued")).toBe(
      "error.reason.conflict.wakeup_already_queued",
    );
    expect(errorReasonKey("conflict", "cooldown_active")).toBe(
      "error.reason.conflict.cooldown_active",
    );

    const publicDisabled = sampleBotView({
      configured: false,
      enabled: false,
      version: 0,
      status: { ...sampleBotView().status, state: "disabled" },
    });
    const { unmount } = wrap(
      <BotConfigPane
        agent={{ ...BOT_AGENT, visibility: "public", public: true, bot: undefined }}
        members={MEMBERS}
        canManage
        botView={publicDisabled}
      />,
    );
    expect(screen.getByText("仅私有智能体可开启 Bot")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "启用 7×24 Bot 模式" })).toBeDisabled();
    unmount();

    const selfDelegated = sampleBotView({ delegated_by: "u1", delegated_by_name: "陈鹏" });
    wrap(<BotConfigPane agent={BOT_AGENT} members={MEMBERS} canManage botView={selfDelegated} />);
    expect(screen.getByRole("combobox", { name: "授权委托人" })).toBeDisabled();
  });

  it("preserves unsaved config draft on external version change and overwrites with latest If-Match", async () => {
    const v3 = sampleBotView({ version: 3, daily_wake_limit: 48 });
    const v4 = sampleBotView({ version: 4, daily_wake_limit: 60 });
    const v5 = sampleBotView({ version: 5, daily_wake_limit: 72 });

    const fetchSpy = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) => {
      expect((init?.headers as Record<string, string>)["If-Match"]).toBe("4");
      expect(JSON.parse(String(init?.body))).toEqual({ daily_wake_limit: 72 });
      return new Response(JSON.stringify(v5), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);

    function Harness({ view }: { view: BotView }) {
      const [draft, setDraft] = useState<BotConfigDraftSession | null>(null);
      return (
        <BotConfigPane
          agent={BOT_AGENT}
          members={MEMBERS}
          canManage
          botView={view}
          draftSession={draft}
          onDraftSessionChange={setDraft}
        />
      );
    }

    const { rerender } = wrap(<Harness view={v3} />);
    const wakeLimit = screen.getByLabelText("唤醒上限");
    fireEvent.change(wakeLimit, { target: { value: "72" } });
    expect(wakeLimit).toHaveValue(72);

    rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <Harness view={v4} />
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    expect(await screen.findByText("配置已在别处更新")).toBeInTheDocument();
    expect(screen.getByLabelText("唤醒上限")).toHaveValue(72);

    fireEvent.click(screen.getByRole("button", { name: "覆盖保存" }));
    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));
  });

  it("hides the workbench entry and blocks enabling for another member's private Bot", () => {
    const privateOtherBot: Agent = {
      ...BOT_AGENT,
      visibility: "private",
      public: false,
      can_use: false,
      created_by: "u2",
    };

    const { unmount } = wrap(
      <BotConfigPane agent={privateOtherBot} members={MEMBERS} canManage botView={sampleBotView({ enabled: true })} />,
    );
    expect(screen.queryByRole("button", { name: "工作台" })).toBeNull();
    expect(screen.getByRole("switch", { name: "启用 7×24 Bot 模式" })).not.toBeDisabled();
    unmount();

    wrap(
      <BotConfigPane
        agent={privateOtherBot}
        members={MEMBERS}
        canManage
        botView={sampleBotView({ enabled: false, status: { ...sampleBotView().status, state: "disabled" } })}
      />,
    );
    expect(screen.getByRole("switch", { name: "启用 7×24 Bot 模式" })).toBeDisabled();
  });

  it("lets users pin a remote virtual desktop host, clears it on local switch, and handles lease mismatch release", async () => {
    const poolMachines: Machine[] = [
      {
        ...MACHINE,
        id: "m-pool-a",
        name: "linux-gpu-01",
        daemon_state: "online",
        virtual_desktop_pool: {
          enabled: true,
          revision: 2,
          max_instances: 4,
          active_instances: 1,
          running_instances: 1,
          docker_available: true,
          cpus_per_desktop: 2,
          memory_mib_per_desktop: 2048,
          idle_sleep_minutes: 30,
        },
      },
      {
        ...MACHINE,
        id: "m-pool-b",
        name: "linux-cpu-02",
        daemon_state: "offline",
        virtual_desktop_pool: {
          enabled: true,
          revision: 1,
          max_instances: 2,
          active_instances: 0,
          running_instances: 0,
          docker_available: false,
          cpus_per_desktop: 2,
          memory_mib_per_desktop: 2048,
          idle_sleep_minutes: 30,
        },
      },
      {
        ...MACHINE,
        id: "m-disabled",
        name: "no-pool-host",
        daemon_state: "online",
      },
    ];

    const initialView = sampleBotView({
      version: 2,
      desktop_source: "pool",
      desktop_machine_id: "",
      status: {
        ...sampleBotView().status,
        virtual_desktop: {
          available: true,
          mode: "remote",
          source: "pool",
          pool_ready: true,
          pool_machines: 1,
          pool_capacity: 4,
          pool_in_use: 1,
          instance: {
            id: "desk-1",
            workspace_id: "ws-1",
            machine_id: "m-pool-a",
            machine_name: "linux-gpu-01",
            machine_online: true,
            agent_id: BOT_AGENT.id,
            backend: "docker",
            state: "running",
            cpus: 2,
            memory_mib: 2048,
            shm_size_mib: 512,
            pids_limit: 512,
            resolution: "1280x800",
            image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
            idle_sleep_minutes: 30,
            last_activity_at: "2026-12-09T02:00:00Z",
            created_at: "2026-12-09T01:00:00Z",
            updated_at: "2026-12-09T02:00:00Z",
          },
        },
      },
    });

    const savedPinned = sampleBotView({
      ...initialView,
      version: 3,
      desktop_machine_id: "m-pool-b",
    });

    const fetchSpy = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
      const target = String(url);
      if (target.endsWith("/bot/virtual-desktop/release")) {
        return new Response(
          JSON.stringify({
            available: false,
            mode: "none",
            source: "pool",
            pinned_machine_id: "m-pool-b",
            pinned_machine_name: "linux-cpu-02",
            pinned_machine_ready: false,
            pool_ready: false,
            pool_machines: 0,
            pool_capacity: 0,
            pool_in_use: 0,
            instance: null,
          }),
          { status: 200 },
        );
      }
      if (target.endsWith("/bot") && init?.method === "PATCH") {
        return new Response(JSON.stringify(savedPinned), { status: 200 });
      }
      return new Response(JSON.stringify(savedPinned), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);

    wrap(
      <BotConfigPane
        agent={BOT_AGENT}
        members={MEMBERS}
        canManage
        botView={initialView}
        workspacePoolEnabled
        machines={poolMachines}
      />,
    );

    const hostTrigger = screen.getByRole("combobox", { name: "虚拟桌面宿主机" });
    expect(hostTrigger).toHaveTextContent("自动调度（虚拟桌面池）");

    fireEvent.click(hostTrigger);
    expect(screen.getByRole("option", { name: /linux-gpu-01.*1\/4/ })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: /linux-cpu-02.*离线.*0\/2/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /no-pool-host/ })).toBeNull();

    // Selecting a different host than the currently leased machine surfaces the mismatch warning and release action.
    fireEvent.click(screen.getByRole("option", { name: /linux-cpu-02/ }));
    expect(screen.getByText(/当前实例运行在 linux-gpu-01/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "释放当前实例" }));
    await waitFor(() => {
      expect(
        fetchSpy.mock.calls.some(([u, init]) => String(u).endsWith("/bot/virtual-desktop/release") && init?.method === "POST"),
      ).toBe(true);
    });
    await waitFor(() => {
      expect(screen.queryByText(/当前实例运行在 linux-gpu-01/)).toBeNull();
    });

    // Save persists desktop_machine_id.
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    await waitFor(() => {
      const patchCall = fetchSpy.mock.calls.find(
        ([u, init]) => String(u).endsWith("/bot") && init?.method === "PATCH",
      );
      expect(patchCall).toBeTruthy();
      expect(JSON.parse(String(patchCall![1]?.body))).toEqual({
        desktop_machine_id: "m-pool-b",
      });
    });

    // Switching desktop source to local hides the host selector.
    fireEvent.click(screen.getByRole("combobox", { name: "虚拟桌面来源" }));
    fireEvent.click(screen.getByRole("option", { name: "本机" }));
    expect(screen.queryByRole("combobox", { name: "虚拟桌面宿主机" })).toBeNull();
  });
});

describe("BotPanel tabs and badge visibility", () => {
  it("hides tab counts when counts are zero and displays positive counts", () => {
    const zeroBot = sampleBotView({
      status: { ...sampleBotView().status, open_todo_count: 0, pending_followup_count: 0, routine_count: 0 },
    });
    const { unmount } = wrap(
      <BotPanel
        tab={"routines" as BotPanelTab}
        onTabChange={vi.fn()}
        config={CONFIG}
        agent={BOT_AGENT}
        machine={MACHINE}
        bot={zeroBot}
        canManageAutomation
        routines={[]}
        routinesLoading={false}
        routinesFailure={null}
        onReloadRoutines={vi.fn()}
        wakeups={[]}
        wakeupsLoading={false}
        wakeupsFailure={null}
        onReloadWakeups={vi.fn()}
        todos={[]}
        todosLoading={false}
        todosFailure={null}
        onReloadTodos={vi.fn()}
        followups={[]}
        followupsLoading={false}
        followupsFailure={null}
        onReloadFollowups={vi.fn()}
        memory={{
          workspace_id: "ws-1",
          agent_id: "bot-1",
          content: "",
          size_bytes: 0,
          max_bytes: 32768,
          remaining_bytes: 32768,
          version: 0,
        }}
        memoryLoading={false}
        memoryFailure={null}
        onReloadMemory={vi.fn()}
        onMemoryUpdated={vi.fn()}
        liveStage={makeStage()}
        onBotMutated={vi.fn()}
      />,
    );

    const tablist = screen.getByRole("tablist");
    expect(within(tablist).queryByText("0")).toBeNull();
    unmount();

    wrap(
      <BotPanel
        tab="routines"
        onTabChange={vi.fn()}
        config={CONFIG}
        agent={BOT_AGENT}
        machine={MACHINE}
        bot={sampleBotView()}
        canManageAutomation
        routines={[SAMPLE_ROUTINE]}
        routinesLoading={false}
        routinesFailure={null}
        onReloadRoutines={vi.fn()}
        wakeups={SAMPLE_WAKEUPS}
        wakeupsLoading={false}
        wakeupsFailure={null}
        onReloadWakeups={vi.fn()}
        todos={[
          {
            id: "t1",
            workspace_id: "ws-1",
            agent_id: "bot-1",
            title: "Verify deploy",
            note: "",
            status: "open",
            created_by_kind: "user",
            created_by_id: "u1",
            version: 1,
            created_at: "2026-12-07T00:00:00Z",
            updated_at: "2026-12-07T00:00:00Z",
          },
        ]}
        todosLoading={false}
        todosFailure={null}
        onReloadTodos={vi.fn()}
        followups={[SAMPLE_WAKEUPS[2]!]}
        followupsLoading={false}
        followupsFailure={null}
        onReloadFollowups={vi.fn()}
        memory={null}
        memoryLoading={false}
        memoryFailure={null}
        onReloadMemory={vi.fn()}
        onMemoryUpdated={vi.fn()}
        liveStage={makeStage({
          supported: true,
          status: {
            enabled: true,
            visible: true,
            mode: "mini",
            sessionCount: 3,
            desktopCursorOverlay: false,
            supportsDesktopCursorOverlay: true,
          },
        })}
        onBotMutated={vi.fn()}
      />,
      "en",
    );

    expect(screen.getByRole("tab", { name: /Routines.*1/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /To-do.*2/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /Desktop.*3/ })).toBeInTheDocument();
  });
});

describe("BotRoutinesTab", () => {
  it("runs a routine, filters silent and skipped wakeups, and opens a wakeup run", async () => {
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify({ id: "run-1" }), { status: 201 }));
    vi.stubGlobal("fetch", fetchSpy);
    const onOpenRun = vi.fn();

    wrap(
      <BotRoutinesTab
        config={CONFIG}
        agent={BOT_AGENT}
        homeTopicId="topic-home-1"
        canManageAutomation
        routines={[SAMPLE_ROUTINE]}
        routinesLoading={false}
        routinesFailure={null}
        onReloadRoutines={vi.fn()}
        wakeups={SAMPLE_WAKEUPS}
        wakeupsLoading={false}
        wakeupsFailure={null}
        onReloadWakeups={vi.fn()}
        onMutated={vi.fn()}
        onOpenRun={onOpenRun}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "立即运行" }));
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/automations/wf-1/runs",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    fireEvent.click(screen.getByTitle("查看运行"));
    expect(onOpenRun).toHaveBeenCalledWith("run-99");

    fireEvent.click(screen.getByRole("button", { name: /静默/ }));
    expect(screen.getByText("常规巡检")).toBeInTheDocument();
    expect(screen.queryByText("夜间复查")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /已跳过/ }));
    expect(screen.getByText("夜间复查")).toBeInTheDocument();
    expect(screen.queryByText("常规巡检")).toBeNull();
  });
});

describe("BotTodosTab", () => {
  it("creates, completes, deletes a todo and schedules/cancels a follow-up", async () => {
    const fetchSpy = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) =>
      new Response(init?.method === "DELETE" ? null : JSON.stringify({ id: "ok" }), {
        status: init?.method === "DELETE" ? 204 : 200,
      }),
    );
    vi.stubGlobal("fetch", fetchSpy);

    const todos: BotTodo[] = [
      {
        id: "td-1",
        workspace_id: "ws-1",
        agent_id: "bot-1",
        title: "核对线上日志",
        note: "",
        status: "open",
        created_by_kind: "user",
        created_by_id: "u1",
        version: 2,
        created_at: "2026-12-07T00:00:00Z",
        updated_at: "2026-12-07T00:00:00Z",
      },
    ];
    const followups: BotWakeup[] = [
      {
        id: "fu-1",
        workspace_id: "ws-1",
        agent_id: "bot-1",
        source: "followup",
        todo_id: "td-1",
        prompt: "复查告警是否恢复",
        scheduled_at: new Date(Date.now() + 1800_000).toISOString(),
        status: "scheduled",
        created_at: "2026-12-07T00:00:00Z",
      },
    ];

    wrap(
      <BotTodosTab
        config={CONFIG}
        agentId="bot-1"
        todos={todos}
        todosLoading={false}
        todosFailure={null}
        onReloadTodos={vi.fn()}
        followups={followups}
        followupsLoading={false}
        followupsFailure={null}
        onReloadFollowups={vi.fn()}
        onMutated={vi.fn()}
      />,
    );

    const input = screen.getByPlaceholderText("添加待办…");
    fireEvent.change(input, { target: { value: "整理发布记录" } });
    fireEvent.submit(input.closest("form")!);

    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/todos",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    fireEvent.click(screen.getByRole("checkbox", { name: "标记完成: 核对线上日志" }));
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/todos/td-1",
        expect.objectContaining({ method: "PATCH" }),
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "取消跟进" }));
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/followups/fu-1",
        expect.objectContaining({ method: "DELETE" }),
      ),
    );
  });
});

describe("BotMemoryTab", () => {
  it("keeps draft on optimistic lock conflict and allows overwrite with latest version", async () => {
    const initial: BotMemory = {
      workspace_id: "ws-1",
      agent_id: "bot-1",
      content: "# Notes\n- initial",
      size_bytes: 17,
      max_bytes: 64,
      remaining_bytes: 47,
      version: 2,
    };

    const conflictBody = new ApiFailure({
      code: "precondition_failed",
      message_key: "error.precondition_failed",
      retryable: false,
      schema_version: "v1",
      details: { expected: 2, actual: 3 },
    });

    let attempt = 0;
    const fetchSpy = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) => {
      attempt += 1;
      if (attempt === 1) {
        return new Response(
          JSON.stringify({
            error: {
              code: conflictBody.code,
              message_key: conflictBody.messageKey,
              retryable: false,
              schema_version: "v1",
              details: { expected: 2, actual: 3 },
            },
          }),
          { status: 412 },
        );
      }
      expect((init?.headers as Record<string, string>)["If-Match"]).toBe("3");
      return new Response(
        JSON.stringify({
          ...initial,
          content: "# Notes\n- mine",
          size_bytes: 14,
          remaining_bytes: 50,
          version: 4,
        }),
        { status: 200 },
      );
    });
    vi.stubGlobal("fetch", fetchSpy);

    const onUpdated = vi.fn();
    wrap(
      <BotMemoryTab
        config={CONFIG}
        agentId="bot-1"
        memory={initial}
        loading={false}
        failure={null}
        onReload={vi.fn()}
        onUpdated={onUpdated}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const editor = screen.getByLabelText("MEMORY.md");
    fireEvent.change(editor, { target: { value: "x".repeat(80) } });
    expect(screen.getByText(/超出/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();

    fireEvent.change(editor, { target: { value: "# Notes\n- mine" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    expect(await screen.findByText("记忆已在别处更新")).toBeInTheDocument();
    expect(editor).toHaveValue("# Notes\n- mine");

    fireEvent.click(screen.getByRole("button", { name: "覆盖保存" }));
    await waitFor(() => expect(onUpdated).toHaveBeenCalledWith(expect.objectContaining({ version: 4 })));
  });

  it("preserves unsaved memory draft when switching BotPanel tabs", () => {
    const initial: BotMemory = {
      workspace_id: "ws-1",
      agent_id: "bot-1",
      content: "# Notes\n- initial",
      size_bytes: 17,
      max_bytes: 512,
      remaining_bytes: 495,
      version: 2,
    };

    function PanelHarness() {
      const [tab, setTab] = useState<BotPanelTab>("memory");
      const [open, setOpen] = useState(true);
      const [memoryDraft, setMemoryDraft] = useState<BotMemoryDraftSession | null>(null);
      return (
        <div>
          <button type="button" onClick={() => setOpen((value) => !value)}>
            toggle-panel
          </button>
          {open ? (
            <BotPanel
              tab={tab}
              onTabChange={setTab}
              config={CONFIG}
              agent={BOT_AGENT}
              machine={MACHINE}
              bot={sampleBotView()}
              canManageAutomation
              routines={[]}
              routinesLoading={false}
              routinesFailure={null}
              onReloadRoutines={vi.fn()}
              wakeups={[]}
              wakeupsLoading={false}
              wakeupsFailure={null}
              onReloadWakeups={vi.fn()}
              todos={[]}
              todosLoading={false}
              todosFailure={null}
              onReloadTodos={vi.fn()}
              followups={[]}
              followupsLoading={false}
              followupsFailure={null}
              onReloadFollowups={vi.fn()}
              memory={initial}
              memoryLoading={false}
              memoryFailure={null}
              memoryDraft={memoryDraft}
              onMemoryDraftChange={setMemoryDraft}
              onReloadMemory={vi.fn()}
              onMemoryUpdated={vi.fn()}
              liveStage={makeStage()}
              onBotMutated={vi.fn()}
            />
          ) : null}
        </div>
      );
    }

    wrap(<PanelHarness />);
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    fireEvent.change(screen.getByLabelText("MEMORY.md"), { target: { value: "# Notes\n- unsaved" } });

    fireEvent.mouseDown(screen.getByRole("tab", { name: /例行/ }), { button: 0 });
    expect(screen.queryByLabelText("MEMORY.md")).toBeNull();

    fireEvent.mouseDown(screen.getByRole("tab", { name: /记忆/ }), { button: 0 });
    expect(screen.getByLabelText("MEMORY.md")).toHaveValue("# Notes\n- unsaved");

    // Also survives unmounting and remounting the entire panel (collapse / drawer close).
    fireEvent.click(screen.getByRole("button", { name: "toggle-panel" }));
    expect(screen.queryByLabelText("MEMORY.md")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "toggle-panel" }));
    expect(screen.getByLabelText("MEMORY.md")).toHaveValue("# Notes\n- unsaved");
  });
});

describe("BotDesktopTab", () => {
  it("renders unified embedded stage without popping legacy floating controls inside desktop shell", () => {
    const liveStage = makeStage({
      supported: true,
      status: {
        enabled: true,
        visible: false,
        mode: "hidden",
        presentation: "embedded",
        sessionCount: 1,
        desktopCursorOverlay: false,
        supportsDesktopCursorOverlay: true,
      },
    });
    const remoteStage = {
      supported: true,
      unsupportedReason: null,
      active: true,
      connectionState: "open" as const,
      streamState: "live" as const,
      sessionName: "bot-bot1",
      machineName: "mac-studio",
      viewerCount: 1,
      controller: null,
      youAreController: false,
      frame: null,
      hasFrame: false,
      frameUrl: "",
      frameTitle: "",
      frameWidth: 1280,
      frameHeight: 720,
      errorReason: null,
      controlBusy: false,
      screenshotBusy: false,
      acquireControl: vi.fn(),
      releaseControl: vi.fn(),
      sendInput: vi.fn(),
      requestScreenshot: vi.fn(),
      saveScreenshot: vi.fn(async () => "shot.jpg"),
      reconnect: vi.fn(),
    };
    const onSurfaceChange = vi.fn();

    wrap(
      <BotDesktopTab
        agent={BOT_AGENT}
        machine={MACHINE}
        status={sampleBotView().status}
        liveStage={liveStage}
        remoteStage={remoteStage}
        stageSurface="browser"
        onStageSurfaceChange={onSurfaceChange}
      />,
    );

    expect(screen.queryByRole("button", { name: "打开视窗" })).toBeNull();
    expect(screen.getByRole("tab", { name: "浏览器" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("tab", { name: "本机桌面" }));
    expect(onSurfaceChange).toHaveBeenCalledWith("desktop");
    expect(liveStage.open).not.toHaveBeenCalled();
    expect(screen.getByText("bot-bot1")).toBeInTheDocument();
  });

  it("shows concise runtime summary on web without desktop live stage actions", () => {
    wrap(<BotDesktopTab agent={BOT_AGENT} machine={MACHINE} status={sampleBotView().status} liveStage={makeStage()} />);

    expect(screen.getByText("mac-studio")).toBeInTheDocument();
    expect(screen.getByText("bot-bot1")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "打开视窗" })).toBeNull();
  });
});
