import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { toast as sonnerToast } from "sonner";

import { AlertChannelDialog } from "@/components/alerting/AlertChannelDialog";
import { AlertRuleSheet } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { RunPanel } from "@/components/automations/RunPanel";
import { encodeQrMatrix, QrCodeSvg } from "@/components/integrations/QrCodeSvg";
import { DynamicPluginForm } from "@/components/monitoring/DynamicPluginForm";
import { formatMetricValue } from "@/components/monitoring/MetricChart";
import { AlertAgentStrip } from "@/components/ops/AlertAgentStrip";
import { OpsIncidentDrawer } from "@/components/ops/OpsIncidentDrawer";
import { FeishuPushCard } from "@/components/settings/FeishuPushCard";
import { NotificationBell, NotificationDrawer } from "@/components/shell/NotificationCenter";
import { visibleNav } from "@/components/shell/nav";
import { ResourceCard } from "@/components/stats/ResourceCard";
import { StatCards } from "@/components/stats/StatCards";
import { TokenStackChart } from "@/components/stats/TokenStackChart";
import { TriageFeed } from "@/components/triage/TriageFeed";
import {
  addWidgetToZone,
  addZone,
  defaultEmptyDesktop,
  isPresetZone,
  moveWidget,
  normalizeConsoleDesktop,
  removeZone,
  renameZone,
  resizeWidgetInZone,
  restoreAllPresetZones,
  seedConsoleDesktop,
  setPresetZoneHidden,
  snapWidgetSize,
  widgetDimensions,
  ZONE_ROWS,
} from "@/lib/console";
import { resolvePresetZoneWidgets } from "@/lib/consolePresets";
import { fromApiMonitoringFilter, monitoringFiltersEqual, resolvePanelQueryFilter, resolvePanelUnit, toApiMonitoringFilter } from "@/lib/monitoringPanels";
import { parseRoute } from "@/lib/router";
import { localDayKey, rangeDays, resolveStatsRange, statsCsvFilename, statsSearchParams, zonedDayStart, type StatsOverview, type StatsSeries } from "@/lib/stats";
import { formatStatsPercent, formatTokenAmount, MISSING_VALUE, niceAxisMax, tokenChartData } from "@/lib/statsFormat";
import type { TriageItem, TriageResponse } from "@/lib/triage";
import { appendStep, blankStep, canRelocateStep, cloneStep, countSteps, cronPresetKey, relocateStep, type Workflow, type WorkflowRun, type WorkflowStep } from "@/lib/workflows";
import { ConsolePage } from "@/pages/ConsolePage";
import { IntegrationBindPage } from "@/pages/IntegrationBindPage";
import { makeAgent, makeMachine, makeTopic, makeTriageItem, TEST_CONFIG, TEST_NOW } from "@/test/fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, renderApp } from "@/test/harness";

const mocks = vi.hoisted(() => ({
  sessionOverride: null as null | { config: typeof TEST_CONFIG; user: { id: string; display_name: string }; role: string; can: (p?: string) => boolean },
  noop: vi.fn(),
  empty: [] as unknown[],
  topics: [] as ReturnType<typeof makeTopic>[],
  agents: [] as ReturnType<typeof makeAgent>[],
  machines: [] as ReturnType<typeof makeMachine>[],
  workflows: [] as Workflow[],
  runs: [] as WorkflowRun[],
  runDetail: null as WorkflowRun | null,
  postMessage: vi.fn<(...a: unknown[]) => Promise<unknown>>(async () => ({})),
  updateTopic: vi.fn<(...a: unknown[]) => Promise<unknown>>(async () => ({})),
  runWorkflow: vi.fn<(...a: unknown[]) => Promise<unknown>>(async () => ({ id: "run-new" })),
  shadowWorkflowRun: vi.fn(),
  listWorkflowRuns: vi.fn(),
  getWorkflowRun: vi.fn(),
}));

const ok = <T,>(data: T) => ({ data, loading: false, failure: null, reload: mocks.noop });

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useOptionalSession: () => {
      const real = actual.useOptionalSession();
      return (mocks.sessionOverride as ReturnType<typeof actual.useOptionalSession>) ?? real;
    },
    useSession: () => {
      const real = actual.useOptionalSession();
      return (mocks.sessionOverride as ReturnType<typeof actual.useSession>) ?? real ?? actual.useSession();
    },
  };
});

vi.mock("@/lib/router", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/lib/router")>()), navigate: vi.fn(), replaceHash: vi.fn() }));
vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  postMessage: (...a: unknown[]) => mocks.postMessage(...a),
  updateTopic: (...a: unknown[]) => mocks.updateTopic(...a),
}));
vi.mock("@/lib/workflows", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/workflows")>()),
  runWorkflow: (...a: unknown[]) => mocks.runWorkflow(...a),
  listWorkflowRuns: (...a: unknown[]) => mocks.listWorkflowRuns(...a),
  getWorkflowRun: (...a: unknown[]) => mocks.getWorkflowRun(...a),
  shadowWorkflowRun: (...a: unknown[]) => mocks.shadowWorkflowRun(...a),
}));
vi.mock("@/hooks/useConsole", () => {
  const emptyThreads = {};
  return {
    useConsoleTopics: () => ok(mocks.topics),
    useConsoleWorkflows: () => ok(mocks.workflows),
    useConsoleThreads: () => ({ threads: emptyThreads, refresh: mocks.noop }),
  };
});
vi.mock("@/hooks/useCatalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useCatalog")>()),
  useAgents: () => ok(mocks.agents),
  useMachines: () => ok(mocks.machines),
  useWorkGroups: () => ok(mocks.empty),
  useProjects: () => ok(mocks.empty),
}));
vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const envIndex = { byApp: new Map() };
  return { ...(await importOriginal<typeof import("@/hooks/useDelivery")>()), useApps: () => ok(mocks.empty), useAppEnvironmentIndex: () => ok(envIndex) };
});
vi.mock("@/hooks/useInfra", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/hooks/useInfra")>()), useEnvironments: () => ok(mocks.empty), useClusters: () => ok(mocks.empty) }));
vi.mock("@/hooks/useAgentActivity", () => {
  const runs = { rows: [] as unknown[] };
  return { useWorkspaceAgentRuns: () => ok(runs) };
});
vi.mock("@/hooks/useMembers", () => ({ useMembers: () => ({ members: mocks.empty, loading: false, failure: null, reload: mocks.noop }) }));
vi.mock("@/hooks/useStats", () => ({ useStatsOverview: () => ok(null), useStatsSeries: () => ok(null) }));

const sessionPayload = {
  user: { id: "u1", email: "alice@example.com", display_name: "Alice", locale: "zh-CN", timezone: "UTC" },
  workspaces: [{ id: "ws-1", name: "Main", role: "superadmin", permissions: ["*", "infra.read", "infra.alert.manage", "infra.alert.respond", "workspace.agent.manage_any"] }],
};

function seedAuthStorage() {
  localStorage.setItem("podgents.sessionToken", "tok-1");
  localStorage.setItem("podgents.workspaceId", "ws-1");
}

beforeEach(() => {
  mocks.sessionOverride = null;
  mocks.topics = [makeTopic({ id: "t1", title: "沙箱对账差异定位", status: "in_progress" })];
  mocks.agents = [makeAgent({ id: "a1", name: "阿岩" })];
  mocks.machines = [makeMachine({ id: "m1", name: "dev-box" })];
  mocks.workflows = [];
  window.location.hash = "";
});

afterEach(() => {
  sonnerToast.dismiss();
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("Unified Triage Inbox", () => {
  it("preserves later pages & note drafts across refresh, dismisses failures in place, and handles 409 conflict", async () => {
    let refreshed = false;
    const takeovers: TriageItem[] = Array.from({ length: 110 }, (_, idx) => {
      const n = idx + 1;
      return makeTriageItem({
        id: `takeover:tk-${n}`, kind: "takeover", title: `Takeover task #${n}`,
        takeover: { id: `tk-${n}`, workspace_id: "ws-1", agent_id: "a1", topic_id: "t1", reason: `Takeover task #${n}`, target_url: "https://ex.dev", session_name: "bot-a1", status: "pending", created_by_kind: "agent", version: 1, expires_at: "2026-12-15T00:00:00Z", created_at: TEST_NOW, updated_at: TEST_NOW, agent_name: "Ops Bot", topic_title: "Daily", can_act: true, can_manage: true },
      });
    });

    installFetchMock([
      [/\/(events|notifications)\/stream/, () => jsonResponse(null, 204)],
      [/\/notifications(\?|$)/, () => jsonResponse({ items: [], unread: 0, cursor: 0, has_more: false })],
      [/\/triage(\?|$)/, (call) => {
        const u = new URL(call.url);
        const limit = Number(u.searchParams.get("limit") || "50");
        const offset = Number(u.searchParams.get("offset") || "0");
        const list = takeovers.map((item) => (refreshed ? { ...item, title: `${item.title} (updated)`, takeover: { ...item.takeover!, reason: `${item.title} (updated)` } } : item));
        const slice = list.slice(offset, offset + limit);
        const res: TriageResponse = { total: list.length, counts: { elevation: 0, takeover: list.length, interaction: 0, alert: 0, failure: 0 }, items: slice, has_more: offset + slice.length < list.length };
        return jsonResponse(res);
      }],
    ]);

    const { unmount } = renderApp(<><NotificationBell /><NotificationDrawer /></>, { locale: "en", withInbox: true, withCommands: true });
    fireEvent.click(await screen.findByRole("button", { name: /110 needing you/i }));
    fireEvent.click(await screen.findByRole("tab", { name: /Takeovers/i }));
    expect(await screen.findByText("Takeover task #1")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Load more/i }));
    expect(await screen.findByText("Takeover task #51")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Load more/i }));
    expect(await screen.findByText("Takeover task #105")).toBeInTheDocument();

    const card105 = document.querySelector('[data-triage-item="takeover:tk-105"]') as HTMLElement;
    fireEvent.click(card105.querySelector("button[aria-pressed]") as HTMLButtonElement);
    fireEvent.change(card105.querySelector("input") as HTMLInputElement, { target: { value: "entering MFA code" } });
    refreshed = true;
    fireEvent.click(screen.getByRole("button", { name: /Refresh/i }));
    expect(await screen.findByText("Takeover task #105 (updated)")).toBeInTheDocument();
    expect((document.querySelector('[data-triage-item="takeover:tk-105"] input') as HTMLInputElement)?.value).toBe("entering MFA code");
    unmount();

    // Partial failure warning & 409 stale failure_version refresh on dismiss.
    let failItem = makeTriageItem({
      id: "failure:run:run-9", kind: "failure", title: "QA Runner", subtitle: "exit code 1",
      failure: { source: "run", run_id: "run-9", state: "failed", failure_detail: "exit code 1", failure_version: "1:100", attempt_count: 1 },
    });
    const autoFail = makeTriageItem({
      id: "failure:automation:wf-run-1", kind: "failure", title: "Daily Sync", subtitle: "restarted",
      failure: { source: "automation", run_id: "wf-run-1", workflow_id: "wf-1", workflow_name: "Daily Sync", state: "failed", failure_detail: "restarted", trigger: "schedule" },
    });
    let items: TriageItem[] = [autoFail, failItem];
    const dismissBodies: unknown[] = [];
    installFetchMock([
      [/\/(events|notifications)\/stream/, () => jsonResponse(null, 204)],
      [/\/notifications(\?|$)/, () => jsonResponse({ items: [], unread: 0, cursor: 0, has_more: false })],
      [/^POST .*\/triage\/failures\/dismiss/, (call) => {
        dismissBodies.push(call.body);
        const body = call.body as { source?: string; run_id?: string };
        if (body.source === "automation") {
          items = items.filter((x) => x.failure?.run_id !== body.run_id);
          return jsonResponse({ dismissed: true });
        }
        failItem = { ...failItem, subtitle: "exit code 2 (retry failed)", failure: { ...failItem.failure!, failure_detail: "exit code 2 (retry failed)", failure_version: "2:200" } };
        items = [failItem];
        return apiErrorResponse("conflict", "error.conflict", 409, { reason: "stale_failure_version", run_id: "run-9" });
      }],
      [/\/triage(\?|$)/, () => jsonResponse({ total: items.length, counts: { elevation: 0, takeover: 0, interaction: 0, alert: 0, failure: items.length }, items, has_more: false })],
    ]);

    const { unmount: u2 } = renderApp(<><NotificationBell /><NotificationDrawer /></>, { locale: "en", withInbox: true, withCommands: true });
    fireEvent.click(await screen.findByRole("button", { name: /2 needing you/i }));
    const autoCard = (await screen.findByText("Daily Sync")).closest("article")!;
    fireEvent.click(Array.from(autoCard.querySelectorAll("button")).find((b) => /Dismiss/i.test(b.textContent ?? ""))!);
    await waitFor(() => expect(screen.queryByText("Daily Sync")).not.toBeInTheDocument());
    expect(dismissBodies[0]).toEqual({ source: "automation", run_id: "wf-run-1", workflow_id: "wf-1" });

    const runCard = (await screen.findByText("exit code 1")).closest("article")!;
    fireEvent.click(Array.from(runCard.querySelectorAll("button")).find((b) => /Dismiss/i.test(b.textContent ?? ""))!);
    expect(await screen.findByText("exit code 2 (retry failed)")).toBeInTheDocument();
    u2();

    renderApp(<TriageFeed items={[]} filter="alert" failure={null} unavailableKinds={["alert"]} loading={false} hasMore={false} loadingMore={false} onLoadMore={vi.fn()} onResolved={vi.fn()} onRefresh={vi.fn()} />, { locale: "en", withSession: false });
    expect(screen.getByRole("alert")).toHaveTextContent(/Could not load: Alerts/i);
    expect(screen.queryByText(/All clear/i)).not.toBeInTheDocument();
  });
});

describe("Console desktop engine and ConsolePage", () => {
  it("enforces preset zone immutability, custom zone CRUD/resize, and renders ConsolePage regions", () => {
    expect(parseRoute("#/console")).toEqual({ name: "console" });
    const labels = { focus: "焦点", monitoring: "监控", infra: "服务与设施", overview: "运行概览" };
    const seeded = seedConsoleDesktop(labels);
    expect(defaultEmptyDesktop(labels).zones.length).toBeGreaterThan(0);
    expect(seeded.zones.every((z) => isPresetZone(z))).toBe(true);
    const focusId = seeded.zones[0]!.id;
    expect(renameZone(seeded, focusId, "X")).toEqual(seeded);
    expect(removeZone(seeded, focusId)).toEqual(seeded);
    const hidden = setPresetZoneHidden(seeded, "focus", true);
    expect(hidden.zones.find((z) => z.presetId === "focus")?.hidden).toBe(true);
    expect(restoreAllPresetZones(hidden).zones.every((z) => !z.hidden)).toBe(true);

    const widgets = resolvePresetZoneWidgets(
      "focus",
      { topics: mocks.topics, apps: [], agents: mocks.agents, machines: mocks.machines, workflows: [], clusters: [], environments: [], envIndex: { byApp: new Map() }, agentRunsById: new Map(), runningTopicsByAgentId: new Map(), isUnread: () => false, currentUserId: "u1", locale: "zh-CN", canReadMonitoring: true } as never,
      seeded.presets!,
    );
    expect(widgets.every((w) => w.y + widgetDimensions(w.size).h <= ZONE_ROWS)).toBe(true);

    const added = addZone(seeded, "我的分区", "plum");
    const withW = addWidgetToZone(added.desktop, added.zoneId, { kind: "topic", targetId: "t1", size: "2x2" });
    const widget = withW.desktop.zones.find((z) => z.id === added.zoneId)!.widgets[0]!;
    expect(snapWidgetSize("topic", 3.8, 1.9)).toBe("4x2");
    expect(resizeWidgetInZone(withW.desktop, added.zoneId, widget.id, "3x2").zones.at(-1)!.widgets[0]!.size).toBe("3x2");
    expect(moveWidget(withW.desktop, widget.id, added.zoneId, focusId, 0, 0)).toEqual(withW.desktop);
    expect(normalizeConsoleDesktop({ version: 1, zones: [] }, labels).version).toBe(4);

    mocks.sessionOverride = { config: TEST_CONFIG, user: { id: "u1", display_name: "陈鹏" }, role: "admin", can: () => true };
    renderApp(<ConsolePage />, { locale: "zh-CN", withSession: false, withDrawer: true, withCommands: true });
    expect(screen.getByRole("region", { name: "焦点" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "运行概览" })).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "新建分区" })[0]!);
    expect(screen.getByRole("region", { name: "分区 1" })).toBeInTheDocument();
    expect(localStorage.getItem("podgents.console.v4:ws-1:u1")).toContain('"version":4');
  });
});

describe("Monitoring, Alerting, Ops, Stats, and Integrations", () => {
  it("covers monitoring filters/units, alerting sheets, ops drawer/dispatch, stats formatting, and Feishu bind/push", async () => {
    expect(visibleNav((p) => p === "infra.read").some((item) => item.key === "monitoring")).toBe(true);
    expect(visibleNav(() => false).some((item) => item.key === "monitoring")).toBe(false);
    expect([formatMetricValue(42.6, "percent"), formatMetricValue(536870912, "bytes")]).toEqual(["42.6%", "512.0 MiB"]);
    expect([resolvePanelUnit("auto", "disk_inodes_free"), resolvePanelUnit("auto", "disk_used"), resolvePanelUnit("auto", "disk_used_percent")]).toEqual(["number", "bytes", "percent"]);
    expect(resolvePanelQueryFilter({ targetKind: "machine", targetIds: ["m1"] }, { machineIds: ["m3"] }).impossible).toBe(true);
    expect(monitoringFiltersEqual(fromApiMonitoringFilter(toApiMonitoringFilter({ labels: { env: ["prod"] } })), { labels: { env: ["prod"] } })).toBe(true);

    // Stats time window, DST, and chart/card states.
    const r7 = resolveStatsRange("7d", "UTC", new Date("2026-03-08T12:00:00Z"));
    expect(rangeDays({ from: r7.from.toISOString(), to: r7.to.toISOString() })).toBe(7);
    expect(resolveStatsRange("today", "UTC", new Date("2026-03-08T12:00:00Z")).bucket).toBe("hour");
    const dstStart = zonedDayStart("2026-03-08", "America/New_York");
    const dstEnd = zonedDayStart("2026-03-09", "America/New_York");
    expect((dstEnd.getTime() - dstStart.getTime()) / 3600_000).toBe(23);
    expect([localDayKey(new Date("2026-03-08T12:00:00Z"), "UTC"), statsCsvFilename("runs", r7)]).toEqual(["2026-03-08", expect.stringContaining("podgents-stats-runs-")]);
    expect(statsSearchParams({ range: r7, timeZone: "UTC", filters: {}, bucket: "day" }).toString()).toContain("from=");
    expect([formatStatsPercent(89.1, "en"), formatTokenAmount(2_500_000, "en"), niceAxisMax([180]).max]).toEqual(["89.1%", "2.5M", 200]);
    const buckets = [
      { start: "2026-03-01T00:00:00Z", end: "2026-03-02T00:00:00Z", label: "2026-03-01", runs: 3, succeeded: 3, failed: 0, in_flight: 0, tokens: { input_including_cache: 2_310_000, cache_read: 2_000_000, output: 190_000, total: 2_500_000, attempts: 3, usage_samples: 3, completeness: "complete" as const }, completeness: "complete" as const },
      { start: "2026-03-02T00:00:00Z", end: "2026-03-03T00:00:00Z", label: "2026-03-02", runs: 2, succeeded: 1, failed: 1, in_flight: 0, tokens: { input_including_cache: null, cache_read: null, output: null, total: null, attempts: 2, usage_samples: 0, completeness: "missing" as const }, completeness: "missing" as const },
    ] as unknown as StatsSeries["buckets"];
    expect(tokenChartData(buckets)[0]).toMatchObject({ cacheRead: 2_000_000, otherInput: 310_000, total: 2_500_000 });
    expect(tokenChartData(buckets)[1]).toMatchObject({ missing: true, total: null });
    const series = { range: { from: "2026-03-01T00:00:00Z", to: "2026-03-03T00:00:00Z" }, filters: {}, bucket: "day", scope: { runs: "member_visible_topics", delivery: "all_apps" }, buckets } as unknown as StatsSeries;
    expect(encodeQrMatrix("https://feishu.cn/bind").length).toBeGreaterThanOrEqual(21);
    expect(parseRoute("#/integrations/feishu/bind")).toEqual({ name: "integration-bind", provider: "feishu", token: null });

    const { unmount: uCards } = renderApp(
      <>
        <DynamicPluginForm schema={{ name: "http", display_name: "HTTP", fields: [{ key: "urls", label: { "zh-CN": "指标地址", en: "URLs" }, type: "string_list", required: true }, { key: "timeout", label: { "zh-CN": "超时", en: "Timeout" }, type: "number", advanced: true }] } as never} values={{}} onChange={vi.fn()} />
        <StatCards overview={{ range: { from: "2026-03-01T00:00:00Z", to: "2026-03-08T00:00:00Z" }, scope: { runs: "member_visible_topics", delivery: "no_app_access" }, runs: { total: 1, succeeded: 0, failed: 0, unknown: 0, in_flight: 1, waiting: 0, terminal: 0, success_rate: null, wait_ms: { ms: null, sample: 0 }, run_ms: { ms: null, sample: 0 }, no_reply: 0, tokens: { total: 18_600_000, input_including_cache: 18_000_000, output: 600_000, cache_read: 13_900_000, attempts: 1, usage_samples: 1, completeness: "complete" }, completeness: "complete" }, delivery: { builds: { total: 0, succeeded: 0, failed: 0, in_flight: 0, terminal: 0, success_rate: null }, releases: { total: 0, succeeded: 0, failed: 0, in_flight: 0, terminal: 0, rollbacks: 0, rollback_rate: null } } } as unknown as StatsOverview} />
        <ResourceCard overview={{ scope: { runs: "member_visible_topics", delivery: "no_app_access" }, resources: { machines_online: 4, machines_total: 5, instances: { total: null, healthy: null, stale: false, completeness: "missing", reason: "no_app_access" }, cpu_cores_used: null, memory_gib_used: null, sample_reason: "no_app_access", completeness: "missing" } } as unknown as StatsOverview} environments={null} />
        <TokenStackChart series={series} />
        <QrCodeSvg value="https://feishu.cn/bind" />
      </>,
      { locale: "zh-CN", withSession: false },
    );
    expect(screen.getByText("指标地址")).toBeInTheDocument();
    expect(screen.getByText("高级参数")).toBeInTheDocument();
    expect(screen.getByText("尚无终态运行，分母为空")).toBeInTheDocument();
    expect(screen.getByText("4 / 5")).toBeInTheDocument();
    expect(screen.getAllByText("无授权").length).toBeGreaterThanOrEqual(2);
    expect(document.querySelector("svg path")?.getAttribute("d")).toBeTruthy();
    fireEvent.click(screen.getByText("表格"));
    expect(screen.getAllByText(MISSING_VALUE).length).toBeGreaterThan(0);
    uCards();

    // Alerting dialogs, Ops drawer/dispatch, and Integrations bind/push over real SessionProvider + fetch.
    seedAuthStorage();
    let silenceBody: unknown = null;
    let channelBody: unknown = null;
    let pushPutBody: unknown = null;
    let dispatched = false;
    installFetchMock([
      [/\/auth\/session/, () => jsonResponse(sessionPayload)],
      [/^POST .*\/alerting\/silences/, (call) => { silenceBody = call.body; return jsonResponse({ id: "sil-1" }, 201); }],
      [/^POST .*\/alerting\/channels/, (call) => { channelBody = call.body; return jsonResponse({ id: "ch-1" }, 201); }],
      [/^GET .*\/ops\/incidents\/inc-1/, () => jsonResponse({ id: "inc-1", workspace_id: "ws-1", status: "resolved", title: "podgents-netprobe", object_kind: "app", object_id: "app-1", object_name: "podgents-netprobe", resolution: "**Fixed** `pod-1`", actions: [{ id: "a1", permission_point: "app.instance.restart", auth_mode: "elevated", outcome: "succeeded", created_at: TEST_NOW }], created_at: TEST_NOW, updated_at: TEST_NOW })],
      [/^GET .*\/ops\/incidents/, () => jsonResponse([{ id: "inc-old", workspace_id: "ws-1", alert_event_id: "ev-fail", object_kind: "app", object_id: "app-1", object_name: "orders", agent_id: "ag-1", agent_name: "Sentinel SRE", trigger_kind: "alert", state: "failed", title: "Failed run", actions_count: 0, started_at: TEST_NOW, created_at: TEST_NOW, updated_at: TEST_NOW }])],
      [/^GET .*\/ops\/objects\/app\/app-1/, () => jsonResponse({ resolved: { inherited: false, assignment: { id: "asgn-1", object_kind: "app", object_id: "app-1", agent_id: "ag-1", agent_name: "Sentinel SRE", agent_enabled: true, autonomy_mode: "auto", alert_severities: ["critical"], cooldown_seconds: 600, notify_on_action: true } }, relevant_permissions: [], recent_incidents: [], recent_actions: [] })],
      [/^POST .*\/ops\/alerts\/ev-fail\/dispatch/, () => { dispatched = true; return jsonResponse({ id: "inc-new" }, 201); }],
      [/^GET .*\/notification-channels\/feishu/, () => jsonResponse({ id: "ch-f", enabled: true, mode: "webhook", config: { min_severity: "info", categories: [] }, secret_configured: true, secret_fields: ["webhook_url"], bound_identity: { display_name: "Alice" }, available_integrations: [] })],
      [/^PUT .*\/notification-channels\/feishu/, (call) => { pushPutBody = call.body; return jsonResponse({ id: "ch-f", enabled: true }); }],
      [/^GET .*\/integrations\/bind\/preview/, () => jsonResponse({ provider: "feishu", workspace_name: "Production Lab", display_name: "Alice Chen" })],
      [/^POST .*\/integrations\/bind\/complete/, () => jsonResponse({ bound: true })],
    ]);

    const { unmount: uAlert } = renderApp(<AlertSilenceDialog open onClose={vi.fn()} onSaved={vi.fn()} />, { locale: "zh-CN", withSession: true });
    fireEvent.click(await screen.findByRole("radio", { name: "时间窗口" }));
    fireEvent.submit(document.querySelector("#alert-silence-form") as HTMLFormElement);
    await waitFor(() => expect(silenceBody).toBeTruthy());
    expect(silenceBody).not.toHaveProperty("duration_minutes");
    uAlert();

    const { unmount: uChan } = renderApp(
      <AlertChannelDialog open editing={null} channelDescriptor={{ type: "webhook", name: { "zh-CN": "Webhook", en: "Webhook" }, available: true, built_in: false, fields: [{ key: "url", type: "string", required: true, placeholder: "https://hooks.example.com/alerts", label: { "zh-CN": "回调地址", en: "Endpoint URL" } }] } as never} onClose={vi.fn()} onSaved={vi.fn()} />,
      { locale: "zh-CN", withSession: true },
    );
    expect(await screen.findByPlaceholderText("https://hooks.example.com/alerts")).toBeInTheDocument();
    uChan();

    const { unmount: uRule } = renderApp(
      <AlertRuleSheet open observedMetrics={[]} targets={{ machines: [], clusters: [], environments: [], apps: [] }} presets={[{ id: "p1", is_builtin: false, scope_kind: "machine", name: "Net RX", metric_name: "net_bytes_recv", operator: ">=", threshold: 104857600, window_seconds: 300, aggregation: "rate", severity: "warning", label_matchers: [{ key: "interface", op: "!~", value: "lo|docker.*" }] } as never]} onClose={vi.fn()} onSaved={vi.fn()} />,
      { locale: "zh-CN", withSession: true },
    );
    expect(await screen.findByRole("radio", { name: "PromQL" })).toBeInTheDocument();
    uRule();

    const { unmount: uOps1 } = renderApp(<OpsIncidentDrawer incidentId="inc-1" onClose={vi.fn()} />, { locale: "zh-CN", withSession: true });
    expect(await screen.findByText("重启实例")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="incident-hero"]')).toHaveClass("flex-none");
    uOps1();

    const { unmount: uOps2 } = renderApp(
      <AlertAgentStrip event={{ id: "ev-fail", workspace_id: "ws-1", fingerprint: "fp", rule_name: "CPU High", scope_kind: "app", scope_id: "app-1", target_name: "orders", severity: "critical", state: "firing", metric_name: "cpu", trigger_expr: "", trigger_value: 100, threshold: 80, operator: ">=", labels: {}, annotations: {}, started_at: TEST_NOW, last_eval_at: TEST_NOW, notify_count: 1, silenced: false, created_at: TEST_NOW, updated_at: TEST_NOW } as never} />,
      { locale: "zh-CN", withSession: true },
    );
    fireEvent.click(await screen.findByRole("button", { name: "重新派发" }));
    await waitFor(() => expect(dispatched).toBe(true));
    uOps2();

    const { unmount: uPush } = renderApp(<FeishuPushCard />, { locale: "zh-CN", withSession: true });
    fireEvent.click(await screen.findByRole("button", { name: "配置" }));
    fireEvent.click(screen.getByRole("button", { name: "系统" }));
    fireEvent.click(screen.getByRole("radio", { name: "仅严重" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(pushPutBody).toMatchObject({ config: { min_severity: "critical", categories: ["collaboration", "runs", "alert", "security"] } }));
    uPush();

    renderApp(<IntegrationBindPage provider="feishu" token="tok_bind_1" />, { locale: "zh-CN", withSession: true });
    expect(await screen.findByText("Production Lab")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "确认绑定" }));
    expect(await screen.findByText("飞书账号已绑定")).toBeInTheDocument();
    void channelBody;
  });
});

describe("Automation flow engine and RunPanel", () => {
  it("manipulates workflow trees safely and handles RunPanel errors, shadow runs, and stale switches", async () => {
    const loop: WorkflowStep = { id: "lp", kind: "loop", condition: "more", max_iterations: 3, body: [{ id: "brk", kind: "break" }] };
    const steps: WorkflowStep[] = [blankStep("agent", false), loop];
    expect(countSteps(steps)).toBe(3);
    expect(appendStep(steps, "lp", "body", blankStep("human_gate", false)).find((s) => s.id === "lp")?.body).toHaveLength(2);
    expect(canRelocateStep(steps, "brk", null, "root", 0)).toBe(false);
    expect(canRelocateStep(steps, "lp", null, "root", 0)).toBe(true);
    expect(relocateStep(steps, "lp", null, "root", 0)[0]?.id).toBe("lp");
    expect(cloneStep(loop).id).not.toBe("lp");
    expect(cronPresetKey("0 9 * * 1-5")).toBeTruthy();

    const failedRun = { id: "run-fail", workflow_id: "wf1", status: "failed", trigger: "manual", topic_id: "topic-failed", error: "workflow: run timed out", started_at: "2026-12-10T10:00:00Z", finished_at: "2026-12-10T10:45:00Z", step_runs: [] } as unknown as WorkflowRun;
    const okRun = { id: "run-ok", workflow_id: "wf1", status: "succeeded", trigger: "manual", output: "A 完成", duration_ms: 5000, started_at: TEST_NOW, finished_at: TEST_NOW, step_runs: [] } as unknown as WorkflowRun;
    const wf2Run = { id: "run-wf2", workflow_id: "wf2", status: "succeeded", trigger: "manual", output: "B 自动化最新结果。", duration_ms: 3000, started_at: TEST_NOW, finished_at: TEST_NOW, step_runs: [] } as unknown as WorkflowRun;
    mocks.listWorkflowRuns.mockImplementation(async (_c: unknown, _w: string, wfId: string) => (wfId === "wf2" ? [wf2Run] : [failedRun, okRun]));
    mocks.getWorkflowRun.mockImplementation(async (_c: unknown, _w: string, _wf: string, id: string) => (id === "run-wf2" ? wf2Run : id === "run-ok" ? okRun : failedRun));
    mocks.shadowWorkflowRun.mockResolvedValue({
      before: [{ step_id: "gate", kind: "condition", source: "recorded", input: "包含「失败」", decision: false }],
      after: [{ step_id: "gate", kind: "condition", source: "local", input: "包含「上线」", decision: true, excerpt: "发布已上线", match: "上线" }, { step_id: "new", kind: "agent", source: "unknown", input: "通知值班" }],
      first_divergence: 1, stopped: "missing_sample", definition_version: 1, current_version: 2,
    });

    const onClose = vi.fn();
    const { rerender } = renderApp(<RunPanel open canManage onClose={onClose} config={TEST_CONFIG} workflowId="wf1" workflowName="自动发版" />, { locale: "zh-CN", withSession: false, withDrawer: true });
    expect(await screen.findByText(/运行超过时间上限/)).toBeInTheDocument();
    expect(screen.getAllByText("45m 00s").length).toBeGreaterThan(0);

    const topicLink = screen.getByRole("link", { name: /查看运行话题/ });
    expect(topicLink).toHaveAttribute("href", "#/topics/topic-failed");
    fireEvent.click(topicLink);
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(await screen.findByRole("button", { name: /已完成/ }));
    fireEvent.click(await screen.findByRole("button", { name: "影子试跑" }));
    await waitFor(() => expect(mocks.shadowWorkflowRun).toHaveBeenCalledWith(expect.anything(), "ws-1", "wf1", "run-ok", undefined, expect.anything()));

    rerender(<RunPanel open canManage onClose={onClose} config={TEST_CONFIG} workflowId="wf2" workflowName="自动化 B" />);
    expect(await screen.findByText("B 自动化最新结果。")).toBeInTheDocument();
  });
});
