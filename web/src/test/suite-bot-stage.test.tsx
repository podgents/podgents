import { act, cleanup, fireEvent, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { toast as sonnerToast } from "sonner";

import { BotConfigPane } from "@/components/agents/BotConfigPane";
import { BotDesktopTab } from "@/components/bot/BotDesktopTab";
import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { BotMemoryTab } from "@/components/bot/BotMemoryTab";
import { BotPanel } from "@/components/bot/BotPanel";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { BotRoutinesTab } from "@/components/bot/BotRoutinesTab";
import { BotStageDialog } from "@/components/bot/BotStageDialog";
import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import { BotTodosTab } from "@/components/bot/BotTodosTab";
import "@/components/bot/BotWorkbench";
import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { BotDrawer, TopbarBotDock } from "@/components/shell/BotDock";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useRemoteStage, type LiveStageController, type RemoteStageController } from "@/hooks/useBot";
import { catalogKey } from "@/hooks/useCatalog";
import {
  botStateTone,
  compactUrlLabel,
  createBotWatcher,
  createBotWebhook,
  formatBytesCompact,
  formatWatcherInterval,
  isHostDesktopStageSession,
  isSafeHttpUrl,
  isSkippedWakeup,
  setBotMemory,
  supportsHostDesktopSurface,
  utf8ByteLength,
  type BotMemory,
  type BotStatus,
  type BotTakeover,
  type BotView,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { errorReasonKey } from "@/lib/messages";
import { invalidateShared, resetSharedReads } from "@/lib/resourceCache";
import { parseRoute, sectionListPath } from "@/lib/router";
import type { Workflow } from "@/lib/workflows";
import { BotDockProvider } from "@/providers/botDock";
import { makeAgent, makeMachine, TEST_CONFIG, TEST_NOW } from "@/test/fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, mockClipboard, renderApp } from "@/test/harness";

const mocks = vi.hoisted(() => ({
  useDockMock: false,
  agents: [] as Agent[],
  listAgents: vi.fn<() => Promise<Agent[]>>(),
  getBot: vi.fn<(cfg: unknown, ws: string, id: string) => Promise<BotView>>(),
  listBotRoutines: vi.fn(async () => []),
  streamEnabledCalls: [] as boolean[],
  noop: vi.fn(),
  empty: [] as unknown[],
}));

vi.mock("@/lib/session", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/session")>()),
  useSession: () => ({ config: TEST_CONFIG, user: { id: "u1", display_name: "陈鹏" }, can: () => true }),
  useOptionalSession: () => ({ config: TEST_CONFIG, user: { id: "u1", display_name: "陈鹏" }, can: () => true }),
}));

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return {
    ...actual,
    listAgents: (...a: Parameters<typeof actual.listAgents>) => (mocks.useDockMock ? mocks.listAgents() : actual.listAgents(...a)),
    getAgent: async (cfg: Parameters<typeof actual.getAgent>[0], ws: string, id: string) =>
      mocks.useDockMock ? mocks.agents.find((x) => x.id === id) ?? makeAgent({ id }) : actual.getAgent(cfg, ws, id),
    listMachines: async () => (mocks.useDockMock ? [] : actual.listMachines(TEST_CONFIG, TEST_CONFIG.workspaceId ?? "ws-1")),
  };
});

vi.mock("@/lib/bot", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/bot")>();
  return {
    ...actual,
    getBot: (...a: Parameters<typeof actual.getBot>) => (mocks.useDockMock ? mocks.getBot(a[0], a[1], a[2]) : actual.getBot(...a)),
    listBotRoutines: (...a: Parameters<typeof actual.listBotRoutines>) => (mocks.useDockMock ? mocks.listBotRoutines() : actual.listBotRoutines(...a)),
    listBotWatchers: (...a: Parameters<typeof actual.listBotWatchers>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotWatchers(...a)),
    listBotWebhooks: (...a: Parameters<typeof actual.listBotWebhooks>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotWebhooks(...a)),
    listBotWakeups: (...a: Parameters<typeof actual.listBotWakeups>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotWakeups(...a)),
    listBotTodos: (...a: Parameters<typeof actual.listBotTodos>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotTodos(...a)),
    listBotFollowups: (...a: Parameters<typeof actual.listBotFollowups>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotFollowups(...a)),
    getBotMemory: (...a: Parameters<typeof actual.getBotMemory>) =>
      mocks.useDockMock
        ? Promise.resolve({ workspace_id: "ws-1", agent_id: "bot-1", content: "", size_bytes: 0, max_bytes: 32768, remaining_bytes: 32768, version: 1 })
        : actual.getBotMemory(...a),
    listBotTakeovers: (...a: Parameters<typeof actual.listBotTakeovers>) => (mocks.useDockMock ? Promise.resolve([]) : actual.listBotTakeovers(...a)),
  };
});

vi.mock("@/hooks/useMembers", () => ({ useMembers: () => ({ members: mocks.empty, loading: false, failure: null, reload: mocks.noop }) }));
vi.mock("@/hooks/useControlPlane", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useControlPlane")>()),
  useMeta: () => ({ meta: null, loading: false, failure: null, reload: mocks.noop }),
  useEventStream: (_cfg: unknown, enabled = true) => {
    mocks.streamEnabledCalls.push(Boolean(enabled));
    return { status: "open", events: mocks.empty, cursor: 0, heartbeatAt: null, resetReason: null, resetCount: 0, failure: null, attempts: 1, retry: mocks.noop };
  },
}));
vi.mock("@/hooks/useConversation", () => ({
  useConversation: (_cfg: unknown, topicId: string | null) => ({
    topic: topicId ? { id: topicId, workspace_id: "ws-1", title: "Bot Home", visibility: "public", status: "in_progress", mode: "directed", owner: { kind: "agent", id: "bot-1", name: "值班助手" }, participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "member" }], watermark: 1, pending_work: 0, version: 1, created_at: TEST_NOW, updated_at: TEST_NOW } : null,
    messages: mocks.empty, workItems: mocks.empty, runs: mocks.empty, operations: mocks.empty, presence: new Map(),
    loading: false, failure: null, hasEarlier: false, loadingEarlier: false, hasLater: false, loadingLater: false, loadingRange: false,
    actions: { send: vi.fn(async () => undefined), sync: vi.fn(async () => undefined), loadEarlier: vi.fn(), loadLater: vi.fn(), loadRangeAfterSequence: vi.fn(async () => ({ status: "empty" as const })), jumpToLatest: vi.fn(async () => undefined), decide: vi.fn(), refreshOperations: vi.fn() },
  }),
}));
vi.mock("@/providers/unread", () => ({ useUnread: () => ({ unread: new Set<string>(), count: 0, getReadWatermark: () => undefined, isUnread: () => false, markRead: mocks.noop, observe: mocks.noop }) }));

class MockWebSocket {
  static OPEN = 1;
  static CLOSED = 3;
  static instances: MockWebSocket[] = [];
  url: string;
  readyState = 0;
  sent: string[] = [];
  closed = false;
  private listeners = new Map<string, Set<(e: unknown) => void>>();

  constructor(url: string) {
    this.url = url;
    MockWebSocket.instances.push(this);
  }
  addEventListener(type: string, fn: (e: unknown) => void) {
    const set = this.listeners.get(type) ?? new Set();
    set.add(fn);
    this.listeners.set(type, set);
  }
  removeEventListener(type: string, fn: (e: unknown) => void) {
    this.listeners.get(type)?.delete(fn);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
    this.readyState = MockWebSocket.CLOSED;
  }
  emitOpen() {
    this.readyState = MockWebSocket.OPEN;
    for (const fn of this.listeners.get("open") ?? []) fn({});
  }
  emitMessage(payload: unknown) {
    const data = JSON.stringify(payload);
    for (const fn of this.listeners.get("message") ?? []) fn({ data });
  }
}

const BOT_STATUS: BotStatus = {
  state: "needs_you", browser_session: "bot-abc123", pending_takeover_count: 1, open_todo_count: 2,
  pending_followup_count: 0, pending_approval_count: 0, routine_count: 1, watcher_count: 1, webhook_count: 1,
  today_wake_count: 2, today_token_usage: 1200, today_zero_token_skips: 19, memory_bytes: 512, memory_max_bytes: 32768,
};

function makeBotAgent(id = "bot-1", name = "OpsBot", state: NonNullable<Agent["bot"]>["state"] = "sleeping"): Agent {
  return makeAgent({
    id, name, visibility: "private", public: false, machine_id: "m-remote",
    runtime: { machine_state: "online", capabilities: [], blockers: [] },
    bot: { enabled: true, autonomy_paused: state === "paused", state, home_topic_id: `topic-${id}` },
  });
}

function makeBotView(agentId = "bot-1", state: BotStatus["state"] = "sleeping", overrides: Partial<BotView> = {}): BotView {
  return {
    agent_id: agentId, workspace_id: "ws-1", configured: true, enabled: true, autonomy_paused: state === "paused",
    home_topic_id: `topic-${agentId}`, wake_slot_id: "", quiet_hours: { enabled: false, start: "22:00", end: "08:00", timezone: "Asia/Shanghai" },
    daily_wake_limit: 48, daily_token_budget: 0, min_wake_interval_seconds: 60, heartbeat_enabled: true,
    heartbeat_interval_minutes: 60, heartbeat_prompt: "", version: 1, status: { ...BOT_STATUS, state }, ...overrides,
  };
}

function makeTakeover(overrides: Partial<BotTakeover> = {}): BotTakeover {
  return {
    id: "tk-1", workspace_id: "ws-1", agent_id: "bot-1", topic_id: "t-home", reason: "Complete GitHub SSO login",
    target_url: "https://github.com/sessions/two-factor/app", session_name: "bot-abc123", status: "pending",
    created_by_kind: "agent", version: 1, expires_at: "2026-12-08T12:00:00Z", created_at: TEST_NOW, updated_at: TEST_NOW, ...overrides,
  };
}

const makeLiveStage = (supported = false): LiveStageController => ({
  supported, busy: false,
  status: supported ? { enabled: true, visible: false, mode: "hidden", sessionCount: 1, desktopCursorOverlay: false, supportsDesktopCursorOverlay: true } : null,
  setEnabled: vi.fn(async () => undefined), setCursorOverlay: vi.fn(async () => undefined), open: vi.fn(async () => undefined), hide: vi.fn(async () => undefined),
});

const makeRemoteStage = (overrides: Partial<RemoteStageController> = {}): RemoteStageController => ({
  supported: true, unsupportedReason: null, active: true, connectionState: "open", streamState: "live",
  sessionName: "bot-abc123", machineName: "vps-tokyo", viewerCount: 1, controller: null, youAreController: false,
  frame: { seq: 1, content_type: "image/jpeg", width: 1280, height: 720, data: "AAAA", url: "https://example.com/login", captured_at: TEST_NOW },
  frameUrl: "https://example.com/login", frameTitle: "Two-factor auth", frameWidth: 1280, frameHeight: 720,
  errorReason: null, controlBusy: false, screenshotBusy: false,
  acquireControl: vi.fn(), releaseControl: vi.fn(), sendInput: vi.fn(), requestScreenshot: vi.fn(),
  saveScreenshot: vi.fn(async () => "bot-stage.jpg"), reconnect: vi.fn(), ...overrides,
});

const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false, withCommands: true });

beforeEach(() => {
  resetSharedReads();
  window.localStorage.clear();
  window.location.hash = "#/apps";
  mocks.useDockMock = false;
  mocks.agents = [];
  mocks.streamEnabledCalls = [];
  MockWebSocket.instances = [];
});

afterEach(() => {
  sonnerToast.dismiss();
  cleanup();
  resetSharedReads();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Bot client helpers, routing, and perception REST", () => {
  it("parses bot routes, formats helpers, validates URLs/host surfaces, and sends If-Match on memory/perception REST", async () => {
    expect(parseRoute("#/agents/a1/bot")).toEqual({ name: "bot", id: "a1" });
    expect(sectionListPath(parseRoute("#/agent/a1/bot"))).toBe("agents");
    expect([utf8ByteLength("记忆"), formatBytesCompact(32768)]).toEqual([6, "32 KB"]);
    expect([botStateTone("working"), botStateTone("needs_you"), botStateTone("paused"), botStateTone("sleeping"), botStateTone("offline")]).toEqual([
      "run", "warn", "idle", "ok", "off",
    ]);
    expect([isSkippedWakeup("skipped_unchanged"), isSkippedWakeup("skipped_filtered"), formatWatcherInterval(15), formatWatcherInterval(1440)]).toEqual([
      true, true, "15m", "24h",
    ]);
    expect([isSafeHttpUrl("https://example.com/a"), isSafeHttpUrl("javascript:alert(1)"), compactUrlLabel("https://example.com/login")]).toEqual([
      true, false, "example.com/login",
    ]);
    expect([isHostDesktopStageSession(" desktop "), supportsHostDesktopSurface({ kind: "desktop", os: "darwin" }), supportsHostDesktopSurface({ kind: "user", os: "linux" })]).toEqual([
      true, true, false,
    ]);
    expect(errorReasonKey("conflict", "bot_private_only")).toBe("error.reason.conflict.bot_private_only");
    expect(errorReasonKey("forbidden", "bot_memory_manager_only")).toBe("error.reason.forbidden.bot_memory_manager_only");

    const net = installFetchMock([
      [/^PUT .*\/bot\/memory$/, { workspace_id: "ws-1", agent_id: "bot-1", content: "ok", size_bytes: 2, max_bytes: 32768, remaining_bytes: 32766, version: 4 }],
      [/^POST .*\/bot\/watchers$/, { id: "w-1", name: "Price", kind: "http", interval_minutes: 15, version: 1 }],
      [/^POST .*\/bot\/webhooks$/, { webhook: { id: "wh-1", name: "GitHub", version: 1 }, secret: "whsec_abc", webhook_url: "https://api.test/hooks/wh-1" }],
    ]);
    await setBotMemory(TEST_CONFIG, "ws-1", "bot-1", "init", 0);
    await setBotMemory(TEST_CONFIG, "ws-1", "bot-1", "next", 3);
    expect(net.calls[0]?.headers["If-Match"]).toBeUndefined();
    expect(net.calls[1]?.headers["If-Match"]).toBe("3");
    expect(net.calls[1]?.headers["Idempotency-Key"]).toBeTruthy();

    await createBotWatcher(TEST_CONFIG, "ws-1", "bot-1", { name: "Price", kind: "http", target: "https://example.com", interval_minutes: 15 });
    const hook = await createBotWebhook(TEST_CONFIG, "ws-1", "bot-1", { name: "GitHub" });
    expect(hook.secret).toBe("whsec_abc");
  });
});

describe("BotDock, BotPanel, config, memory, routines, and todos", () => {
  it("opens single BotDock drawer without changing route, defers inspector fetches, and handles multi-Bot cluster", async () => {
    mocks.useDockMock = true;
    mocks.agents = [makeBotAgent("bot-1", "值班助手", "working")];
    mocks.listAgents.mockImplementation(async () => mocks.agents);
    mocks.getBot.mockImplementation(async (_c, _w, id) => makeBotView(id, mocks.agents.find((a) => a.id === id)?.bot?.state ?? "sleeping"));
    mocks.listBotRoutines.mockClear();

    const { container, unmount } = renderZh(
      <TooltipProvider delayDuration={0}>
        <BotDockProvider config={TEST_CONFIG} scope="ws-1|u1" enabled>
          <TopbarBotDock />
          <BotDrawer />
        </BotDockProvider>
      </TooltipProvider>,
    );
    const trigger = await waitFor(() => {
      const btn = container.querySelector<HTMLButtonElement>('[data-bot-dock="single"]');
      expect(btn).not.toBeNull();
      return btn!;
    });
    expect(trigger).toHaveAttribute("data-state", "working");
    expect(trigger.querySelector(".bot-dock-orbit")).not.toBeNull();
    fireEvent.click(trigger);

    const drawer = await waitFor(() => document.querySelector<HTMLElement>("[data-bot-drawer]")!);
    expect(window.location.hash).toBe("#/apps");
    expect(drawer).toHaveAttribute("data-expanded", "false");
    expect(await screen.findByText("定时简报", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(mocks.listBotRoutines).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "侧栏" }));
    expect(drawer).toHaveAttribute("data-expanded", "true");
    await waitFor(() => expect(mocks.listBotRoutines).toHaveBeenCalled());
    fireEvent.keyDown(window, { key: ".", metaKey: true });
    await waitFor(() => expect(document.querySelector("[data-bot-drawer]")).toBeNull());
    unmount();

    // Multi-Bot cluster highlights needs_you and updates via shared cache invalidation.
    resetSharedReads();
    mocks.agents = [makeBotAgent("bot-1", "A"), makeBotAgent("bot-2", "B", "needs_you"), makeBotAgent("bot-3", "C"), makeBotAgent("bot-4", "D")];
    const { container: c2 } = renderZh(
      <TooltipProvider delayDuration={0}>
        <BotDockProvider config={TEST_CONFIG} scope="ws-1|u1" enabled>
          <TopbarBotDock />
        </BotDockProvider>
      </TooltipProvider>,
    );
    await waitFor(() => expect(c2.querySelector('[data-bot-dock="cluster"]')).not.toBeNull());
    expect(c2.querySelector('[data-bot-id="bot-2"][data-featured="true"]')).not.toBeNull();
    expect(screen.getByRole("button", { name: "更多 Bot (1)" })).toBeInTheDocument();
    invalidateShared(catalogKey(TEST_CONFIG, "agents"));
  });

  it("handles BotConfigPane validation/conflict, BotMemoryTab recall/412 overwrite, and BotPanel/Routines/Todos tabs", async () => {
    const copySpy = mockClipboard();
    const net = installFetchMock([
      [/^PATCH .*\/bot$/, (call) => jsonResponse(makeBotView("bot-1", "sleeping", { version: Number(call.headers["If-Match"]?.replace(/"/g, "") ?? 1) + 1 }))],
      [/^POST .*\/bot\/memory\/recall$/, { query: "deploy", mode: "hybrid", candidate_count: 1, items: [{ entry: { id: "e1", kind: "experience", summary: "Use blue-green", content: "Zero downtime", tags: ["ops"], pinned: true, status: "active", version: 1, created_at: TEST_NOW, updated_at: TEST_NOW }, score: 0.91, relevance: 0.9, retention: 0.95, salience: 0.8 }] }],
      [/^PUT .*\/bot\/memory$/, (call) => call.headers["If-Match"] === "2" ? apiErrorResponse("precondition_failed", "error.precondition_failed", 412, { expected: 2, actual: 3 }) : jsonResponse({ workspace_id: "ws-1", agent_id: "bot-1", content: "updated", size_bytes: 7, max_bytes: 32768, remaining_bytes: 32761, version: 4 })],
      [/^GET .*\/bot\/memory$/, { workspace_id: "ws-1", agent_id: "bot-1", content: "remote v3", size_bytes: 9, max_bytes: 32768, remaining_bytes: 32759, version: 3 }],
      [/^POST .*\/bot\/watchers\/w-1\/run$/, jsonResponse({ status: "skipped_unchanged", changed: false, watcher: { id: "w-1", name: "Price", kind: "http", target: "https://example.com", interval_minutes: 15, enabled: true, version: 1 } })],
      [/^POST .*\/bot\/webhooks\/wh-1\/test$/, jsonResponse({ status: "skipped_filtered", signature_verified: true }, 202)],
      [/^POST .*\/bot\/todos$/, jsonResponse({ id: "td-2", title: "Check metrics", status: "open", priority: 2, created_at: TEST_NOW, updated_at: TEST_NOW }, 201)],
      [/^DELETE .*\/bot\/followups\/fu-1$/, jsonResponse(null, 204)],
    ]);

    const bot = makeBotView("bot-1", "sleeping", { version: 1 });
    const { unmount: uCfg } = renderZh(
      <BotConfigPane agent={makeBotAgent("bot-1")} botView={bot} members={[]} machines={[makeMachine({ id: "m-remote" })]} canManage onChanged={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "30m" }));
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    await waitFor(() => expect(net.calls.some((c) => c.method === "PATCH" && c.headers["If-Match"] === "1")).toBe(true));
    uCfg();

    // Public agent blocks Bot activation.
    const { unmount: uPub } = renderZh(
      <BotConfigPane agent={makeAgent({ id: "bot-1", visibility: "public", public: true })} botView={makeBotView("bot-1", "disabled", { configured: false, enabled: false, version: 0 })} members={[]} machines={[]} canManage onChanged={vi.fn()} />,
    );
    expect(screen.getByText("仅私有智能体可开启 Bot")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "启用 7×24 Bot 模式" })).toBeDisabled();
    uPub();

    // AgentCard links enabled Bot to workbench.
    const { unmount: uCard } = renderZh(<AgentCard agent={makeBotAgent("bot-1", "OpsBot", "sleeping")} onStartTopic={vi.fn()} />);
    expect(screen.getByRole("link", { name: /工作台/ })).toHaveAttribute("href", "#/agents/bot-1/bot");
    uCard();

    // Memory recall & 412 conflict recovery.
    const mem: BotMemory = { workspace_id: "ws-1", agent_id: "bot-1", content: "v2", size_bytes: 2, max_bytes: 32768, remaining_bytes: 32766, version: 2 };
    const { unmount: uMem } = renderZh(<BotMemoryTab config={TEST_CONFIG} agentId="bot-1" memory={mem} loading={false} failure={null} onReload={vi.fn()} onUpdated={vi.fn()} />);
    fireEvent.change(screen.getByPlaceholderText("回忆或检索记忆…"), { target: { value: "deploy" } });
    expect(await screen.findByText("匹配 91%")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "编辑" })[0]!);
    fireEvent.change(screen.getByLabelText("MEMORY.md"), { target: { value: "my draft" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(await screen.findByText("记忆已在别处更新")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "覆盖保存" }));
    await waitFor(() => expect(net.calls.some((c) => c.method === "PUT" && c.headers["If-Match"] === "3")).toBe(true));
    uMem();

    // Routines / Watchers / Webhooks (en) & Todos.
    const wf = { id: "wf-1", name: "Brief", enabled: true, trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * *" }, steps: [], run_count: 1 } as unknown as Workflow;
    const watcher = { id: "w-1", name: "Price", kind: "http", url: "https://example.com", interval_minutes: 15, enabled: true, version: 1 } as never;
    const webhook = { id: "wh-1", name: "GitHub", webhook_url: "https://api.test/hooks/wh-1", event_types: [], enabled: true, version: 1 } as never;
    const botAgent = makeBotAgent("bot-1");
    const { unmount: uEn } = renderApp(
      <>
        <BotPanel {...({ agent: botAgent, bot, routines: [wf], watchers: [watcher], webhooks: [webhook], wakeups: [], todos: [{ id: "td-1", title: "Verify", status: "open", priority: 2 }, { id: "td-2", title: "Ship", status: "open", priority: 2 }], followups: [], memory: mem, activeTab: "routines", onTabChange: vi.fn(), canManage: true, liveStage: makeLiveStage(false), remoteStage: makeRemoteStage(), onRefresh: vi.fn(), onOpenRun: vi.fn() } as unknown as React.ComponentProps<typeof BotPanel>)} />
        <BotRoutinesTab config={TEST_CONFIG} agent={botAgent} homeTopicId="topic-bot-1" canManageAutomation canManageBot routines={[wf]} routinesLoading={false} routinesFailure={null} onReloadRoutines={vi.fn()} watchers={[watcher]} onReloadWatchers={vi.fn()} webhooks={[webhook]} onReloadWebhooks={vi.fn()} wakeups={[{ id: "wk-1", source: "watcher", status: "skipped_unchanged", created_at: TEST_NOW } as never]} wakeupsLoading={false} wakeupsFailure={null} onReloadWakeups={vi.fn()} onMutated={vi.fn()} onOpenRun={vi.fn()} />
      </>,
      { locale: "en", withSession: false },
    );
    expect(screen.getByRole("tab", { name: /Routines.*3/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /To-do.*2/ })).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "Check now" })[0]!);
    fireEvent.click(screen.getAllByRole("button", { name: "Copy URL" })[0]!);
    fireEvent.click(screen.getAllByRole("button", { name: "Send test" })[0]!);
    await waitFor(() => expect(copySpy).toHaveBeenCalledWith("https://api.test/hooks/wh-1"));
    uEn();

    renderZh(
      <BotTodosTab
        config={TEST_CONFIG} agentId="bot-1" todosLoading={false} todosFailure={null} followupsLoading={false} followupsFailure={null} onReloadTodos={vi.fn()} onReloadFollowups={vi.fn()} onMutated={vi.fn()}
        todos={[{ id: "td-1", title: "核对线上日志", status: "open", priority: 2, created_at: TEST_NOW, updated_at: TEST_NOW } as never]}
        followups={[{ id: "fu-1", topic_id: "t-1", reason: "复查", status: "scheduled", due_at: TEST_NOW, created_at: TEST_NOW } as never]}
      />,
    );
    const todoInput = screen.getByPlaceholderText("添加待办…");
    fireEvent.change(todoInput, { target: { value: "Check metrics" } });
    fireEvent.submit(todoInput.closest("form")!);
    fireEvent.click(screen.getByRole("button", { name: "取消跟进" }));
    await waitFor(() => expect(net.calls.some((c) => c.method === "POST" && c.url.includes("/bot/todos"))).toBe(true));
    await waitFor(() => expect(net.calls.some((c) => c.method === "DELETE" && c.url.includes("/bot/followups/fu-1"))).toBe(true));
  });
});

describe("Bot takeover cards, desktop stage UI, and useRemoteStage WebSocket", () => {
  it("renders BotTakeoverCard, BotDesktopTab, BotFloatingStageWindow, BotStageDialog, and BotRemoteStageViewport", () => {
    const onTake = vi.fn();
    const onComplete = vi.fn();
    const onSkip = vi.fn();
    const { unmount: u1 } = renderZh(
      <BotTakeoverCard takeover={makeTakeover({ target_url: "javascript:alert(1)" })} currentUserId="u1" canManage onTakeScreen={onTake} onComplete={onComplete} onSkip={onSkip} />,
    );
    expect(screen.queryByRole("link")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "接管屏幕" }));
    expect(onTake).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "附说明" }));
    const note = screen.getByPlaceholderText("附说明（可选）");
    fireEvent.change(note, { target: { value: "  done  " } });
    fireEvent.keyDown(note, { key: "Enter" });
    expect(onComplete).toHaveBeenCalledWith(expect.objectContaining({ id: "tk-1" }), "done");
    fireEvent.click(screen.getByRole("button", { name: "跳过" }));
    expect(onSkip).toHaveBeenCalledTimes(1);
    u1();

    const remote = makeRemoteStage();
    const { unmount: u2 } = renderZh(
      <BotDesktopTab agent={makeBotAgent("bot-1")} machine={makeMachine({ id: "m-remote", kind: "user", os: "linux" })} status={BOT_STATUS} liveStage={makeLiveStage(false)} remoteStage={remote} activeTakeover={makeTakeover()} currentUserId="u1" onExpandRemoteStage={vi.fn()} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "接管" }));
    expect(remote.acquireControl).toHaveBeenCalledWith("tk-1");
    u2();

    // Expanded stage omits embedded canvas; official runtime shows unsupported notice.
    const { unmount: u3 } = renderZh(
      <BotDesktopTab agent={makeBotAgent("bot-1")} machine={makeMachine({ id: "m-remote" })} status={BOT_STATUS} liveStage={makeLiveStage(false)} remoteStage={makeRemoteStage()} remoteStageExpanded currentUserId="u1" />,
    );
    expect(document.querySelector("canvas")).toBeNull();
    u3();

    // Floating window collapse/dock & StageDialog Escape guard + surface switch.
    const onDock = vi.fn();
    const { unmount: uFloat } = renderZh(
      <BotFloatingStageWindow open agentName="OpsBot" stage={makeRemoteStage()} activeTakeover={null} onDock={onDock} onExpand={vi.fn()} onClose={vi.fn()} />,
    );
    const floating = document.querySelector("[data-bot-floating-stage]")!;
    fireEvent.click(screen.getByRole("button", { name: "收起为胶囊" }));
    expect(floating).toHaveAttribute("data-collapsed", "true");
    fireEvent.click(screen.getByRole("button", { name: "切回内嵌" }));
    expect(onDock).toHaveBeenCalledTimes(1);
    uFloat();

    const onOpenChange = vi.fn();
    const onSurfaceChange = vi.fn();
    const ctrlStage = makeRemoteStage({ youAreController: true });
    const { unmount: u4 } = renderZh(
      <BotStageDialog open onOpenChange={onOpenChange} agentName="OpsBot" stage={ctrlStage} stageSurfaces={["browser", "virtual", "desktop"]} stageSurface="desktop" onStageSurfaceChange={onSurfaceChange} activeTakeover={makeTakeover()} currentUserId="u1" onCompleteTakeover={onComplete} onSaveScreenshot={vi.fn()} />,
    );
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onOpenChange).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("tab", { name: "虚拟桌面" }));
    expect(onSurfaceChange).toHaveBeenCalledWith("virtual");
    fireEvent.click(screen.getByRole("button", { name: "归还控制" }));
    expect(ctrlStage.releaseControl).toHaveBeenCalledTimes(1);
    u4();

    // Viewport click expands when read-only and forwards keyboard/paste only while controlling.
    const onExpand = vi.fn();
    const roStage = makeRemoteStage({ youAreController: false });
    const { rerender } = renderZh(<BotRemoteStageViewport stage={roStage} compact onExpand={onExpand} />);
    const c1 = document.querySelector("canvas")!;
    fireEvent.click(c1);
    expect(onExpand).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(c1, { key: "Enter" });
    expect(roStage.sendInput).not.toHaveBeenCalled();

    const activeStage = makeRemoteStage({ youAreController: true });
    rerender(<BotRemoteStageViewport stage={activeStage} />);
    const c2 = document.querySelector("canvas")!;
    fireEvent.keyDown(c2, { key: "Enter", code: "Enter" });
    fireEvent.paste(c2, { clipboardData: { getData: () => "654321" } });
    expect(activeStage.sendInput).toHaveBeenCalledWith(expect.objectContaining({ type: "input_keyboard", event_type: "keyDown", key: "Enter" }));
    expect(activeStage.sendInput).toHaveBeenCalledWith(expect.objectContaining({ type: "input_keyboard", event_type: "char", text: "654321" }));
  });

  it("streams useRemoteStage with queued control, zero-rerender frames, session switch, and pooled vdesktop errors", async () => {
    vi.stubGlobal("WebSocket", MockWebSocket);
    let ticketSeq = 0;
    const onReconnect = vi.fn();
    const onStageError = vi.fn();
    installFetchMock([
      ["POST ", (call) => {
        ticketSeq += 1;
        if (ticketSeq === 4) return apiErrorResponse("precondition_failed", "error.precondition_failed", 412, { reason: "vdesktop_not_leased" });
        const body = (call.body ?? {}) as { session_name?: string };
        return jsonResponse({
          ticket: `ticket-${ticketSeq}`, websocket_path: "/api/v1/bot/stage/web", expires_at: "2026-12-07T12:01:00Z",
          session_name: body.session_name ?? "bot-abc123", machine_id: "m-remote", machine_name: "vps-tokyo",
        });
      }],
    ]);

    let renderCount = 0;
    const receivedSeqs: number[] = [];
    const { result, rerender } = renderHook(
      ({ active, expanded, sessionName }: { active: boolean; expanded: boolean; sessionName: string }) => {
        renderCount += 1;
        return useRemoteStage({
          config: { ...TEST_CONFIG, baseUrl: "https://podgents.test" },
          agentId: "bot-1", sessionName, supported: true, active, expanded, onReconnect, onStageError,
        });
      },
      { initialProps: { active: false, expanded: false, sessionName: "bot-abc123" } },
    );
    expect(MockWebSocket.instances).toHaveLength(0);

    // Queue acquire before opening; verify flush on open, zero-rerender steady-state frames, and in-place expand.
    act(() => result.current.acquireControl("tk-1"));
    rerender({ active: true, expanded: false, sessionName: "bot-abc123" });
    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws1 = MockWebSocket.instances[0]!;
    expect(ws1.url).toBe("wss://podgents.test/api/v1/bot/stage/web?ticket=ticket-1");
    const unsub = result.current.subscribeFrame?.((f) => { if (f) receivedSeqs.push(f.seq); });

    act(() => {
      ws1.emitOpen();
      ws1.emitMessage({ type: "frame", seq: 1, content_type: "image/jpeg", width: 1280, height: 720, data: "QUJD", url: "https://example.com/desktop" });
    });
    expect(ws1.sent.map((s) => JSON.parse(s))).toEqual([{ type: "control_acquire", takeover_id: "tk-1" }]);
    expect(result.current.hasFrame).toBe(true);
    const rendersAfterFirstFrame = renderCount;

    act(() => {
      for (let seq = 2; seq <= 25; seq += 1) {
        ws1.emitMessage({ type: "frame", seq, content_type: "image/jpeg", width: 1280, height: 720, data: "QUJD", url: "https://example.com/desktop" });
      }
    });
    expect(receivedSeqs).toHaveLength(25);
    expect(renderCount).toBe(rendersAfterFirstFrame);
    unsub?.();

    rerender({ active: true, expanded: true, sessionName: "bot-abc123" });
    expect(MockWebSocket.instances).toHaveLength(1);
    expect(ws1.sent.map((s) => JSON.parse(s))).toContainEqual({ type: "config", max_fps: 10, max_width: 1280, quality: 82 });

    // Switching sessions queues acquire for the new socket, not the old one.
    const sentBeforeSwitch = ws1.sent.length;
    act(() => result.current.acquireControl("tk-custom", "bot-custom"));
    expect(ws1.sent.length).toBe(sentBeforeSwitch);
    rerender({ active: true, expanded: false, sessionName: "bot-custom" });
    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(2));
    expect(ws1.closed).toBe(true);
    act(() => MockWebSocket.instances[1]!.emitOpen());
    expect(MockWebSocket.instances[1]!.sent.map((s) => JSON.parse(s))).toEqual([{ type: "control_acquire", takeover_id: "tk-custom" }]);

    // Pooled vdesktop matches generic "vdesktop" acquire and propagates 412 vdesktop_not_leased on reconnect.
    rerender({ active: true, expanded: false, sessionName: "vdesktop-22222222222222222222222222222222" });
    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(3));
    const ws3 = MockWebSocket.instances[2]!;
    act(() => {
      ws3.emitOpen();
      result.current.acquireControl("tk-vd-1", "vdesktop");
    });
    expect(ws3.sent.map((s) => JSON.parse(s))).toEqual([{ type: "control_acquire", takeover_id: "tk-vd-1" }]);

    act(() => result.current.reconnect());
    expect(onReconnect).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(onStageError).toHaveBeenCalledWith("vdesktop_not_leased"));
    expect(result.current.errorReason).toBe("vdesktop_not_leased");

    rerender({ active: false, expanded: false, sessionName: "vdesktop-22222222222222222222222222222222" });
    expect(result.current.connectionState).toBe("idle");
  });
});
