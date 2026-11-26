import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { MonitoringPage } from "@/pages/MonitoringPage";
import { ConsolePage } from "@/pages/ConsolePage";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { MonitoringDashboard, QuerySeries } from "@/lib/monitoring";
import { MONITORING_PRESETS, normalizeMonitoringPanel, presetToPanelConfig } from "@/lib/monitoringPanels";
import { parseRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";

const mockSeries: QuerySeries[] = [
  {
    series_id: 1,
    metric_name: "cpu_usage_active",
    target_kind: "machine",
    target_id: "m1",
    plugin: "cpu",
    labels: { agent_hostname: "node-1" },
    latest: 68.4,
    points: [
      { ts: 1_700_000_000_000, value: 42.1 },
      { ts: 1_700_000_060_000, value: 55.0 },
      { ts: 1_700_000_120_000, value: 68.4 },
    ],
  },
  {
    series_id: 2,
    metric_name: "cpu_usage_active",
    target_kind: "machine",
    target_id: "m2",
    plugin: "cpu",
    labels: { agent_hostname: "node-2" },
    latest: 31.2,
    points: [
      { ts: 1_700_000_000_000, value: 28.0 },
      { ts: 1_700_000_060_000, value: 29.5 },
      { ts: 1_700_000_120_000, value: 31.2 },
    ],
  },
];

const sessionMock = vi.hoisted(() => ({
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "陈鹏" },
  can: () => true,
}));

const dashboardsStore = vi.hoisted(() => ({
  items: [] as MonitoringDashboard[],
}));

const createDashboardMock = vi.hoisted(() =>
  vi.fn(async (_cfg: unknown, _ws: string, body: Record<string, unknown>) => {
    const created: MonitoringDashboard = {
      id: `dash-${dashboardsStore.items.length + 1}`,
      workspace_id: "w1",
      name: String(body.name ?? "Dashboard"),
      description: String(body.description ?? ""),
      time_range: (body.time_range as MonitoringDashboard["time_range"]) ?? "1h",
      refresh_seconds: Number(body.refresh_seconds ?? 0),
      is_default: Boolean(body.is_default),
      filters: body.filters as MonitoringDashboard["filters"],
      panels: (body.panels as MonitoringDashboard["panels"]) ?? [],
      created_at: "2026-11-23T10:00:00Z",
      updated_at: "2026-11-23T10:00:00Z",
    };
    dashboardsStore.items = [created, ...dashboardsStore.items];
    return created;
  }),
);

const updateDashboardMock = vi.hoisted(() =>
  vi.fn(async (_cfg: unknown, _ws: string, id: string, body: Record<string, unknown>) => {
    const updated: MonitoringDashboard = {
      id,
      workspace_id: "w1",
      name: String(body.name ?? "Dashboard"),
      description: String(body.description ?? ""),
      time_range: (body.time_range as MonitoringDashboard["time_range"]) ?? "1h",
      refresh_seconds: Number(body.refresh_seconds ?? 0),
      is_default: Boolean(body.is_default),
      filters: body.filters as MonitoringDashboard["filters"],
      panels: (body.panels as MonitoringDashboard["panels"]) ?? [],
      created_at: "2026-11-23T10:00:00Z",
      updated_at: "2026-11-23T10:05:00Z",
    };
    dashboardsStore.items = dashboardsStore.items.map((d) => (d.id === id ? updated : d));
    return updated;
  }),
);

const deleteDashboardMock = vi.hoisted(() =>
  vi.fn(async (_cfg: unknown, _ws: string, id: string) => {
    dashboardsStore.items = dashboardsStore.items.filter((d) => d.id !== id);
  }),
);

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => sessionMock, useOptionalSession: () => sessionMock };
});

vi.mock("@/lib/monitoring", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/monitoring")>();
  return {
    ...actual,
    getMonitoringOverview: vi.fn(async () => ({
      active_machines: 2,
      active_clusters: 1,
      active_apps: 1,
      total_configs: 1,
      enabled_configs: 1,
      total_series: 2,
      active_series: 2,
      defaults: { retention_days: 15, default_interval_seconds: 15 },
      targets: [],
    })),
    listMonitoringPlugins: vi.fn(async () => ({ engine: "categraf", plugins: [] })),
    listMonitoringConfigs: vi.fn(async () => []),
    listMonitoringMetrics: vi.fn(async () => [
      {
        metric_name: "cpu_usage_active",
        target_kind: "machine",
        plugin: "cpu",
        series_count: 2,
        last_seen_at: "2026-11-23T10:00:00Z",
        last_value: 68.4,
      },
    ]),
    queryMonitoringRange: vi.fn(async (_cfg: unknown, _ws: string, query: { metric: string }) => ({
      metric_name: query.metric,
      from: "2026-11-23T09:00:00Z",
      to: "2026-11-23T10:00:00Z",
      step_seconds: 60,
      aggregation: "avg",
      series: mockSeries,
    })),
    listMonitoringDashboards: vi.fn(async () => dashboardsStore.items),
    createMonitoringDashboard: createDashboardMock,
    updateMonitoringDashboard: updateDashboardMock,
    deleteMonitoringDashboard: deleteDashboardMock,
  };
});

vi.mock("@/hooks/useConsole", () => ({
  useConsoleTopics: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useConsoleWorkflows: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useConsoleThreads: () => ({ threads: {}, refresh: vi.fn() }),
}));

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useApps: () => ({ data: [{ id: "app1", name: "billing" }], loading: false, failure: null, reload: vi.fn() }),
    useAppEnvironmentIndex: () => ({ data: { byApp: new Map() }, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useInfra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/infra")>();
  return {
    ...actual,
    useEnvironments: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
    useClusters: () => ({ data: [{ id: "c1", name: "prod-k8s", state: "ready" }], loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useAgents: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
    useMachines: () => ({
      data: [{ id: "m1", name: "node-1", os: "linux", arch: "amd64", daemon_state: "online" }],
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useProjects: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
    useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useAgentActivity", () => ({
  useWorkspaceAgentRuns: () => ({ data: { rows: [] }, loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useStats", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useStats")>();
  return {
    ...actual,
    useStatsOverview: () => ({
      data: {
        runs: { total: 0, success_rate: 100, tokens: { total: 0 } },
        resources: { machines_online: 1, machines_total: 1 },
        attention: [],
      },
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useStatsSeries: () => ({ data: null, loading: false, failure: null, reload: vi.fn() }),
  };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("统一监控表盘组件与控制台/监控页集成", () => {
  beforeEach(() => {
    window.localStorage.clear();
    dashboardsStore.items = [];
    createDashboardMock.mockClear();
    updateDashboardMock.mockClear();
    deleteDashboardMock.mockClear();
  });

  it("统一 MonitoringPanelCard 支持所有图表类型与多尺寸渲染", () => {
    const vizTypes = ["line", "area", "bar", "stat", "gauge", "table"] as const;
    for (const viz of vizTypes) {
      const panel = normalizeMonitoringPanel({
        id: `p-${viz}`,
        title: `Panel ${viz}`,
        viz,
        metric: "cpu_usage_active",
        unit: "percent",
        warnThreshold: 70,
        critThreshold: 90,
      });
      const { unmount } = wrap(
        <MonitoringPanelCard panel={panel} variant="console" widgetSize="2x2" previewSeries={mockSeries} />,
      );
      expect(screen.getByText(`Panel ${viz}`)).toBeInTheDocument();
      unmount();
    }

    // Verify 1x1 compact tile renders metric reading cleanly.
    const miniPanel = presetToPanelConfig(MONITORING_PRESETS[0]!, "zh-CN");
    wrap(<MonitoringPanelCard panel={miniPanel} variant="console" widgetSize="1x1" previewSeries={mockSeries} />);
    expect(screen.getByText("主机 CPU 使用率")).toBeInTheDocument();
    expect(screen.getByText("49.8%")).toBeInTheDocument();
  });

  it("控制台可添加预设表盘卡片并打开高自由度配置抽屉", async () => {
    wrap(<ConsolePage />);

    const focusZone = await screen.findByRole("region", { name: "焦点" });

    // Open Widget Gallery and filter to Monitoring category.
    fireEvent.click(screen.getByRole("button", { name: "添加组件" }));
    fireEvent.click(await screen.findByRole("button", { name: "监控表盘" }));

    // Add a preset monitoring card in 2x2 size -> lands in a new custom zone since Focus is non-editable.
    fireEvent.click(await screen.findByRole("button", { name: "CPU 实时水位 2x2" }));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });

    const customZone = await screen.findByRole("region", { name: "我的分区" });
    await waitFor(() => expect(within(customZone).getByText("CPU 实时水位")).toBeInTheDocument());
    expect(within(focusZone).queryByText("CPU 实时水位")).toBeNull();
    const card = within(customZone).getByText("CPU 实时水位").closest("article")!;
    expect(card.getAttribute("data-widget-kind")).toBe("monitoring");
    expect(card.getAttribute("data-widget-size")).toBe("2x2");
    expect(window.localStorage.getItem("podgents.console.v4:w1:u1")).toContain("cpu_usage_active");

    // Add a custom monitoring card -> immediately opens MonitoringPanelSheet configurator.
    fireEvent.click(screen.getByRole("button", { name: "添加组件" }));
    fireEvent.click(await screen.findByRole("button", { name: "自定义监控卡片 4x2" }));

    const titleInput = await screen.findByLabelText("面板标题");
    fireEvent.change(titleInput, { target: { value: "生产节点 CPU 监控" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(within(customZone).getByText("生产节点 CPU 监控")).toBeInTheDocument());
  });

  it("监控页表盘模块支持多表盘模板创建、新增面板与配置", async () => {
    expect(parseRoute("http://localhost/#/monitoring/dashboards")).toEqual({
      name: "monitoring",
      tab: "dashboards",
    });

    wrap(<MonitoringPage tab="dashboards" />);

    // Empty state offers Grafana-like dashboard templates.
    const hostTemplateBtn = await screen.findByRole("button", { name: "主机全览" });
    fireEvent.click(hostTemplateBtn);

    await waitFor(() => expect(createDashboardMock).toHaveBeenCalledTimes(1));
    expect(await screen.findByText("主机 CPU 使用率")).toBeInTheDocument();
    expect(screen.getByText("磁盘空间使用率")).toBeInTheDocument();

    // Add a custom panel to the active dashboard.
    fireEvent.click(screen.getByRole("button", { name: "添加面板" }));
    const panelTitleInput = await screen.findByLabelText("面板标题");
    fireEvent.change(panelTitleInput, { target: { value: "自定义延迟趋势" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(updateDashboardMock).toHaveBeenCalledTimes(1));
    expect(await screen.findByText("自定义延迟趋势")).toBeInTheDocument();
  });

  it("表盘筛选在组件卸载前自动刷盘且不会被并发面板保存覆盖", async () => {
    dashboardsStore.items = [
      {
        id: "dash-filter-test",
        workspace_id: "w1",
        name: "Filter Test",
        description: "",
        time_range: "1h",
        refresh_seconds: 0,
        is_default: true,
        panels: [
          {
            id: "p1",
            title: "主机 CPU 使用率",
            viz: "area",
            metric: "cpu_usage_active",
            target_kind: "machine",
            col_span: 6,
            row_span: 2,
          },
        ],
        created_at: "2026-11-23T10:00:00Z",
        updated_at: "2026-11-23T10:00:00Z",
      },
    ];

    const view = wrap(<MonitoringPage tab="dashboards" />);
    expect(await screen.findByText("主机 CPU 使用率")).toBeInTheDocument();

    // Select a machine filter in the dashboard filter bar (triggers 500ms debounced save).
    fireEvent.click(screen.getByRole("button", { name: "机器" }));
    fireEvent.click(await screen.findByRole("option", { name: "node-1" }));

    // Unmount immediately before the 500ms debounce timer fires -> must flush pending filter save.
    view.unmount();

    await waitFor(() => expect(updateDashboardMock).toHaveBeenCalledTimes(1));
    const savedBody = updateDashboardMock.mock.calls[0]![3] as Record<string, unknown>;
    expect(savedBody.filters).toMatchObject({ machine_ids: ["m1"] });
  });

  it("面板修改会保留当前已选筛选条件而不被旧状态覆盖", async () => {
    dashboardsStore.items = [
      {
        id: "dash-race-test",
        workspace_id: "w1",
        name: "Race Test",
        description: "",
        time_range: "1h",
        refresh_seconds: 0,
        is_default: true,
        panels: [
          {
            id: "p1",
            title: "主机 CPU 使用率",
            viz: "area",
            metric: "cpu_usage_active",
            target_kind: "machine",
            col_span: 6,
            row_span: 2,
          },
        ],
        created_at: "2026-11-23T10:00:00Z",
        updated_at: "2026-11-23T10:00:00Z",
      },
    ];

    wrap(<MonitoringPage tab="dashboards" />);
    expect(await screen.findByText("主机 CPU 使用率")).toBeInTheDocument();

    // Change filter (starts 500ms debounce), then immediately add a panel before debounce finishes.
    fireEvent.click(screen.getByRole("button", { name: "机器" }));
    fireEvent.click(await screen.findByRole("option", { name: "node-1" }));

    fireEvent.click(screen.getByRole("button", { name: "添加面板" }));
    const panelTitleInput = await screen.findByLabelText("面板标题");
    fireEvent.change(panelTitleInput, { target: { value: "并发保留筛选" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(updateDashboardMock).toHaveBeenCalledTimes(1));
    const savedBody = updateDashboardMock.mock.calls[0]![3] as Record<string, unknown>;
    expect(savedBody.filters).toMatchObject({ machine_ids: ["m1"] });
    expect((savedBody.panels as { title: string }[]).some((p) => p.title === "并发保留筛选")).toBe(true);
  });
});
