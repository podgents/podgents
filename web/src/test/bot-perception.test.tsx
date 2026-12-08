import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BotPanel } from "@/components/bot/BotPanel";
import { BotRoutinesTab } from "@/components/bot/BotRoutinesTab";
import { ToastProvider } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  createBotWatcher,
  createBotWebhook,
  deleteBotWatcher,
  deleteBotWebhook,
  formatWatcherInterval,
  isSkippedWakeup,
  listBotWatchers,
  listBotWebhooks,
  rotateBotWebhookSecret,
  runBotWatcher,
  testBotWebhook,
  updateBotWatcher,
  updateBotWebhook,
  type BotView,
  type BotWakeup,
  type BotWatcher,
  type BotWebhook,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { I18nProvider } from "@/lib/i18n";
import type { Workflow } from "@/lib/workflows";
import { PreferencesProvider } from "@/providers/preferences";

const CONFIG: ClientConfig = {
  baseUrl: "https://podgents.test",
  token: "tok-1",
  workspaceId: "ws-1",
};

const AGENT: Agent = {
  id: "ag-1",
  workspace_id: "ws-1",
  name: "OpsBot",
  visibility: "public",
  enabled: true,
  tool: "claude-code",
  model: "claude-sonnet-4-5",
  runtime_kind: "machine",
  machine_id: "m-1",
  role_prompt: "You watch releases.",
  created_by: "u-1",
  can_use: true,
  version: 1,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
  runtime_pool: {
    scheduling_mode: "priority",
    failover: { enabled: false },
    slots: [
      { id: "primary", enabled: true, priority: 0, weight: 1, runtime_kind: "machine", machine_id: "m-1", tool: "claude-code" },
      { id: "cheap", enabled: true, priority: 1, weight: 1, runtime_kind: "machine", machine_id: "m-1", tool: "codex" },
    ],
  },
} as unknown as Agent;

const ROUTINE: Workflow = {
  id: "wf-1",
  workspace_id: "ws-1",
  bot_agent_id: "ag-1",
  name: "Morning brief",
  description: "",
  icon: "bot",
  color: "sage",
  enabled: true,
  hide_topic: true,
  silent_on_no_reply: true,
  slot_id: "",
  trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * 1-5", timezone: "UTC" },
  steps: [{ id: "s1", kind: "agent", agent_id: "ag-1", instruction: "Summarize updates." }],
  version: 1,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
} as Workflow;

const WATCHER: BotWatcher = {
  id: "wt-1",
  workspace_id: "ws-1",
  agent_id: "ag-1",
  name: "Release feed",
  kind: "http",
  target: "https://example.com/releases.json",
  config: { method: "GET", timeout_seconds: 15 },
  filter: { keywords: ["critical"], field_filters: [] },
  prompt: "Check release diff",
  slot_id: "cheap",
  interval_minutes: 15,
  enabled: true,
  last_digest: "abcdef123456",
  last_checked_at: "2026-12-07T09:50:00Z",
  skip_unchanged_count: 11,
  skip_filtered_count: 2,
  trigger_count: 1,
  version: 2,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-07T09:50:00Z",
};

const WEBHOOK: BotWebhook = {
  id: "wh-1",
  workspace_id: "ws-1",
  agent_id: "ag-1",
  name: "GitHub Alerts",
  ingest_path: "/api/v1/webhooks/bot/whk_abc123",
  webhook_url: "https://podgents.test/api/v1/webhooks/bot/whk_abc123",
  secret_version: 2,
  event_types: ["release.published", "push"],
  keywords: ["prod"],
  field_filters: [{ path: "data.status", op: "equals", value: "failed" }],
  prompt: "Inspect alert",
  enabled: true,
  last_received_at: "2026-12-07T09:55:00Z",
  skip_filtered_count: 6,
  trigger_count: 3,
  version: 3,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-07T09:55:00Z",
};

const WAKEUPS: BotWakeup[] = [
  {
    id: "wk-1",
    workspace_id: "ws-1",
    agent_id: "ag-1",
    source: "watcher",
    source_id: "wt-1",
    prompt: "Release feed",
    scheduled_at: "2026-12-07T09:50:00Z",
    status: "skipped_unchanged",
    reason: "unchanged",
    created_at: "2026-12-07T09:50:00Z",
    finished_at: "2026-12-07T09:50:00Z",
  },
  {
    id: "wk-2",
    workspace_id: "ws-1",
    agent_id: "ag-1",
    source: "webhook",
    source_id: "wh-1",
    prompt: "GitHub Alerts · push",
    scheduled_at: "2026-12-07T09:55:00Z",
    status: "skipped_filtered",
    reason: "keyword_filtered",
    created_at: "2026-12-07T09:55:00Z",
    finished_at: "2026-12-07T09:55:00Z",
  },
];

const BOT_VIEW: BotView = {
  agent_id: "ag-1",
  workspace_id: "ws-1",
  configured: true,
  enabled: true,
  autonomy_paused: false,
  home_topic_id: "top-1",
  wake_slot_id: "",
  quiet_hours: { enabled: false, start: "22:00", end: "08:00", timezone: "UTC" },
  daily_wake_limit: 48,
  daily_token_budget: 0,
  min_wake_interval_seconds: 60,
  heartbeat_enabled: false,
  heartbeat_interval_minutes: 60,
  heartbeat_prompt: "",
  version: 1,
  status: {
    state: "sleeping",
    today_wake_count: 1,
    today_token_usage: 0,
    open_todo_count: 0,
    pending_followup_count: 0,
    routine_count: 1,
    watcher_count: 1,
    webhook_count: 1,
    today_zero_token_skips: 19,
    pending_approval_count: 0,
    memory_bytes: 0,
    memory_max_bytes: 32768,
    browser_session: "bot-ag1",
  },
};

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider preferred="en">
      <PreferencesProvider>
        <ToastProvider>{node}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>
  );
}

describe("Bot watcher & webhook API client", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    cleanup();
  });

  it("helpers recognize skipped_unchanged, skipped_filtered, and format intervals", () => {
    expect(isSkippedWakeup("skipped_unchanged")).toBe(true);
    expect(isSkippedWakeup("skipped_filtered")).toBe(true);
    expect(formatWatcherInterval(15)).toBe("15m");
    expect(formatWatcherInterval(60)).toBe("1h");
    expect(formatWatcherInterval(1440)).toBe("24h");
  });

  it("calls watcher and webhook REST endpoints with proper methods and If-Match", async () => {
    const jsonOk = (data: unknown, status = 200) =>
      new Response(status === 204 ? null : JSON.stringify(data), {
        status,
        headers: status === 204 ? {} : { "Content-Type": "application/json" },
      });
    fetchMock.mockImplementation(() => Promise.resolve(jsonOk({})));

    await listBotWatchers(CONFIG, "ws-1", "ag-1");
    await createBotWatcher(CONFIG, "ws-1", "ag-1", { name: "Feed", kind: "http", target: "https://example.com" });
    await updateBotWatcher(CONFIG, "ws-1", "ag-1", "wt-1", { enabled: false }, 2);
    await runBotWatcher(CONFIG, "ws-1", "ag-1", "wt-1");
    fetchMock.mockImplementationOnce(() => Promise.resolve(jsonOk(null, 204)));
    await deleteBotWatcher(CONFIG, "ws-1", "ag-1", "wt-1");

    await listBotWebhooks(CONFIG, "ws-1", "ag-1");
    await createBotWebhook(CONFIG, "ws-1", "ag-1", { name: "Hook" });
    await updateBotWebhook(CONFIG, "ws-1", "ag-1", "wh-1", { enabled: false }, 3);
    await rotateBotWebhookSecret(CONFIG, "ws-1", "ag-1", "wh-1");
    await testBotWebhook(CONFIG, "ws-1", "ag-1", "wh-1", { event_type: "push" });
    fetchMock.mockImplementationOnce(() => Promise.resolve(jsonOk(null, 204)));
    await deleteBotWebhook(CONFIG, "ws-1", "ag-1", "wh-1");

    const calls = fetchMock.mock.calls.map(([url, init]) => ({
      url: String(url),
      method: (init as RequestInit)?.method ?? "GET",
      ifMatch: new Headers((init as RequestInit)?.headers).get("If-Match"),
    }));
    expect(calls[0]).toMatchObject({ url: "https://podgents.test/api/v1/workspaces/ws-1/agents/ag-1/bot/watchers", method: "GET" });
    expect(calls[2]).toMatchObject({ method: "PATCH", ifMatch: "2" });
    expect(calls[3]).toMatchObject({ url: expect.stringMatching(/\/watchers\/wt-1\/run$/), method: "POST" });
    expect(calls[7]).toMatchObject({ method: "PATCH", ifMatch: "3" });
    expect(calls[8]).toMatchObject({ url: expect.stringMatching(/\/webhooks\/wh-1\/rotate-secret$/), method: "POST" });
    expect(calls[9]).toMatchObject({ url: expect.stringMatching(/\/webhooks\/wh-1\/test$/), method: "POST" });
  });
});

describe("BotRoutinesTab unified triggers UI", () => {
  const fetchMock = vi.fn();
  const writeTextMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    writeTextMock.mockReset().mockResolvedValue(undefined);
    vi.stubGlobal("fetch", fetchMock);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: writeTextMock },
      configurable: true,
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    cleanup();
  });

  it("aggregates routines, watchers, and webhooks count on BotPanel tab and shows zero-token skips", () => {
    render(
      wrap(
        <BotPanel
          tab="routines"
          onTabChange={vi.fn()}
          config={CONFIG}
          agent={AGENT}
          bot={BOT_VIEW}
          canManageAutomation
          canManageBot
          routines={[ROUTINE]}
          routinesLoading={false}
          routinesFailure={null}
          onReloadRoutines={vi.fn()}
          watchers={[WATCHER]}
          webhooks={[WEBHOOK]}
          wakeups={WAKEUPS}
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
          memory={null}
          memoryLoading={false}
          memoryFailure={null}
          onReloadMemory={vi.fn()}
          onMemoryUpdated={vi.fn()}
          liveStage={{
            supported: false,
            status: null,
            busy: false,
            open: vi.fn(),
            hide: vi.fn(),
            setEnabled: vi.fn(),
            setCursorOverlay: vi.fn(),
          }}
          onBotMutated={vi.fn()}
        />,
      ),
    );

    expect(screen.getByRole("tab", { name: /Routines.*3/ })).toBeInTheDocument();
    expect(screen.getByText("0 token · 19")).toBeInTheDocument();
    expect(screen.getByText("Morning brief")).toBeInTheDocument();
    expect(screen.getAllByText("Release feed").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("GitHub Alerts")).toBeInTheDocument();
    expect(screen.getByText("Unchanged")).toBeInTheDocument();
    expect(screen.getByText("Filtered")).toBeInTheDocument();
  });

  it("filters triggers, checks watcher, copies webhook URL, sends test, and reveals one-time secret on create", async () => {
    const onReloadWatchers = vi.fn();
    const onReloadWebhooks = vi.fn();
    const onReloadWakeups = vi.fn();

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/watchers/wt-1/run")) {
        return Promise.resolve(
          new Response(JSON.stringify({ status: "skipped_unchanged", changed: false, watcher: WATCHER }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/webhooks/wh-1/test")) {
        return Promise.resolve(
          new Response(JSON.stringify({ status: "skipped_filtered", signature_verified: true }), {
            status: 202,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/bot/webhooks") && init?.method === "POST") {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ...WEBHOOK,
              id: "wh-2",
              name: "Stripe",
              secret_version: 1,
              webhook_url: "https://podgents.test/api/v1/webhooks/bot/whk_new999",
              secret: "whsec_one_time_secret_value",
            }),
            { status: 201, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));
    });

    render(
      wrap(
        <BotRoutinesTab
          config={CONFIG}
          agent={AGENT}
          homeTopicId="top-1"
          canManageAutomation
          canManageBot
          routines={[ROUTINE]}
          routinesLoading={false}
          routinesFailure={null}
          onReloadRoutines={vi.fn()}
          watchers={[WATCHER]}
          onReloadWatchers={onReloadWatchers}
          webhooks={[WEBHOOK]}
          onReloadWebhooks={onReloadWebhooks}
          wakeups={WAKEUPS}
          wakeupsLoading={false}
          wakeupsFailure={null}
          onReloadWakeups={onReloadWakeups}
          onMutated={vi.fn()}
        />,
      ),
    );

    // Run watcher check immediately.
    fireEvent.click(screen.getByRole("button", { name: "Check now" }));
    await waitFor(() => expect(onReloadWatchers).toHaveBeenCalledTimes(1));

    // Copy webhook URL and send test event.
    fireEvent.click(screen.getByRole("button", { name: "Copy URL" }));
    await waitFor(() =>
      expect(writeTextMock).toHaveBeenCalledWith("https://podgents.test/api/v1/webhooks/bot/whk_abc123"),
    );

    fireEvent.click(screen.getByRole("button", { name: "Send test" }));
    await waitFor(() => expect(onReloadWebhooks).toHaveBeenCalledTimes(1));

    // Switch filter to Webhooks and create a new webhook -> one-time secret modal appears with copy button.
    fireEvent.click(screen.getByRole("button", { name: /Webhooks/ }));
    expect(screen.queryByText("Morning brief")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "New" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Stripe" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(screen.getByDisplayValue("whsec_one_time_secret_value")).toBeInTheDocument());
    expect(screen.getByText("Shown once")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy secret" }));
    await waitFor(() => expect(writeTextMock).toHaveBeenCalledWith("whsec_one_time_secret_value"));
  });
});
