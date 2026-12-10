import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Activity,
  Bell,
  Bot,
  Layers,
  LayoutDashboard,
  Package,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Server,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";

import { AlertsView } from "@/components/alerting/AlertsView";
import { AutoOpsView } from "@/components/ops/AutoOpsView";
import { ErrorNotice } from "@/components/ErrorNotice";
import { formatMetricValue, MetricChart, seriesDisplayName } from "@/components/monitoring/MetricChart";
import { MonitoringConfigSheet } from "@/components/monitoring/MonitoringConfigSheet";
import { MonitoringDashboardsView } from "@/components/monitoring/MonitoringDashboardsView";
import { PageScaffold } from "@/components/shell/AppShell";
import { SectionCard } from "@/components/shell/ModulePage";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import type { EntityKind } from "@/lib/entityRoutes";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { LoadingPanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { useMachines } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { getAlertSummary, type AlertSummary } from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteMonitoringConfig,
  getMonitoringOverview,
  listMonitoringConfigs,
  listMonitoringMetrics,
  listMonitoringPlugins,
  queryMonitoringRange,
  updateMonitoringConfig,
  type MetricDescriptor,
  type MonitoringConfig,
  type MonitoringOverview,
  type MonitoringScopeKind,
  type PluginSchema,
  type QueryResult,
  type QuerySeries,
  type TargetSnapshot,
} from "@/lib/monitoring";
import { navigate, replaceHash, type MonitoringTab } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

type RangePreset = "15m" | "1h" | "6h" | "24h" | "7d";
type AggMode = "avg" | "max" | "min" | "sum" | "last";

const RANGE_MS: Record<RangePreset, number> = {
  "15m": 15 * 60 * 1000,
  "1h": 60 * 60 * 1000,
  "6h": 6 * 60 * 60 * 1000,
  "24h": 24 * 60 * 60 * 1000,
  "7d": 7 * 24 * 60 * 60 * 1000,
};

export function MonitoringPage({
  tab,
  initialEventId,
  initialIncidentId,
  initialMetric,
  initialTargetKind,
  initialTargetId,
  initialFrom,
  initialTo,
}: {
  tab: MonitoringTab;
  initialEventId?: string;
  initialIncidentId?: string;
  initialMetric?: string;
  initialTargetKind?: string;
  initialTargetId?: string;
  initialFrom?: string;
  initialTo?: string;
}) {
  const { t, locale } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const ws = session.config.workspaceId ?? "";
  const canEdit = session.can("infra.machine.collector.configure");
  const canEditAlerts = session.can("infra.alert.manage");

  const machinesState = useMachines(session.config);
  const clustersState = useClusters(session.config);
  const environmentsState = useEnvironments(session.config);
  const appsState = useApps(session.config);

  const [range, setRange] = useState<RangePreset>("1h");
  const [pinnedWindow, setPinnedWindow] = useState<{ from?: string; to?: string } | null>(() =>
    initialFrom || initialTo ? { from: initialFrom, to: initialTo } : null,
  );
  const [overview, setOverview] = useState<MonitoringOverview | null>(null);
  const [alertSummary, setAlertSummary] = useState<AlertSummary | null>(null);
  const [plugins, setPlugins] = useState<PluginSchema[]>([]);
  const [configs, setConfigs] = useState<MonitoringConfig[]>([]);
  const [metrics, setMetrics] = useState<MetricDescriptor[]>([]);
  const [hostCpu, setHostCpu] = useState<QuerySeries[]>([]);
  const [hostMem, setHostMem] = useState<QuerySeries[]>([]);
  const [clusterCpu, setClusterCpu] = useState<QuerySeries[]>([]);
  const [containerCpu, setContainerCpu] = useState<QuerySeries[]>([]);

  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [dashboardRefreshTick, setDashboardRefreshTick] = useState(0);
  const [alertsRefreshTick, setAlertsRefreshTick] = useState(0);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const [targetFilter, setTargetFilter] = useState<"all" | "machine" | "cluster" | "app">("all");
  const [scopeFilter, setScopeFilter] = useState<"all" | MonitoringScopeKind>("all");
  const [configSearch, setConfigSearch] = useState("");

  const [explorerSearch, setExplorerSearch] = useState("");
  const [explorerKind, setExplorerKind] = useState<"all" | "machine" | "cluster" | "environment" | "app" | "system">("all");
  const [explorerTargetId, setExplorerTargetId] = useState<string>(initialTargetId ?? "");
  const [selectedMetric, setSelectedMetric] = useState<string>(initialMetric ?? "");
  const [agg, setAgg] = useState<AggMode>("avg");
  const [explorerResult, setExplorerResult] = useState<QueryResult | null>(null);
  const [explorerLoading, setExplorerLoading] = useState(false);

  const [sheetOpen, setSheetOpen] = useState(false);
  const [editing, setEditing] = useState<MonitoringConfig | null>(null);
  const [deleting, setDeleting] = useState<MonitoringConfig | null>(null);

  useEffect(() => {
    if (initialFrom || initialTo) {
      setPinnedWindow({ from: initialFrom, to: initialTo });
    } else {
      setPinnedWindow(null);
    }
  }, [initialFrom, initialTo]);

  useEffect(() => {
    if (initialMetric) setSelectedMetric(initialMetric);
    if (
      initialTargetKind === "machine" ||
      initialTargetKind === "cluster" ||
      initialTargetKind === "environment" ||
      initialTargetKind === "app" ||
      initialTargetKind === "system"
    ) {
      setExplorerKind(initialTargetKind);
    }
    if (initialTargetId !== undefined) setExplorerTargetId(initialTargetId);
  }, [initialMetric, initialTargetKind, initialTargetId]);

  const loadAll = useCallback(
    async (silent = false, signal?: AbortSignal) => {
      if (!ws) return;
      if (silent) setRefreshing(true);
      else setLoading(true);
      setFailure(null);
      try {
        const now = new Date();
        const from = new Date(now.getTime() - RANGE_MS[range]).toISOString();
        const to = now.toISOString();
        const [ov, aSum, pl, cfgs, mets, hCpu, hMem, cCpu, aCpu] = await Promise.all([
          getMonitoringOverview(session.config, ws, signal),
          getAlertSummary(session.config, ws, signal).catch(() => null),
          listMonitoringPlugins(session.config, ws, signal),
          listMonitoringConfigs(session.config, ws, undefined, signal),
          listMonitoringMetrics(session.config, ws, undefined, signal),
          queryMonitoringRange(session.config, ws, { metric: "cpu_usage_active", target_kind: "machine", from, to }, signal),
          queryMonitoringRange(session.config, ws, { metric: "mem_used_percent", target_kind: "machine", from, to }, signal),
          queryMonitoringRange(session.config, ws, { metric: "cluster_cpu_millicores", target_kind: "cluster", from, to }, signal),
          queryMonitoringRange(session.config, ws, { metric: "app_cpu_millicores", target_kind: "app", from, to }, signal),
        ]);
        if (signal?.aborted) return;
        setOverview(ov);
        if (aSum) setAlertSummary(aSum);
        setPlugins(pl.plugins ?? []);
        setConfigs(cfgs ?? []);
        setMetrics(mets ?? []);
        setHostCpu(hCpu.series ?? []);
        setHostMem(hMem.series ?? []);
        setClusterCpu(cCpu.series ?? []);
        setContainerCpu(aCpu.series ?? []);
        setSelectedMetric((prev) => prev || mets?.[0]?.metric_name || "");
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [session.config, ws, range],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadAll(false, controller.signal);
    return () => controller.abort();
  }, [loadAll]);

  useEffect(() => {
    if (tab !== "explorer" || !ws || !selectedMetric) return;
    const controller = new AbortController();
    setExplorerLoading(true);
    const now = new Date();
    const from = pinnedWindow?.from || new Date(now.getTime() - RANGE_MS[range]).toISOString();
    const to = pinnedWindow?.to || now.toISOString();
    void queryMonitoringRange(
      session.config,
      ws,
      {
        metric: selectedMetric,
        target_kind: explorerKind === "all" ? undefined : explorerKind,
        target_id: explorerTargetId || undefined,
        from,
        to,
        agg,
      },
      controller.signal,
    )
      .then((res) => {
        if (!controller.signal.aborted) setExplorerResult(res);
      })
      .catch(() => {
        if (!controller.signal.aborted) setExplorerResult(null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setExplorerLoading(false);
      });
    return () => controller.abort();
  }, [tab, ws, selectedMetric, range, explorerKind, explorerTargetId, pinnedWindow, agg, session.config]);

  const targetCatalog = useMemo(
    () => ({
      machines: (machinesState.data ?? []).map((m) => ({ id: m.id, name: m.name })),
      clusters: (clustersState.data ?? []).map((c) => ({ id: c.id, name: c.name })),
      environments: (environmentsState.data ?? []).map((e) => ({ id: e.id, name: e.name })),
      apps: (appsState.data ?? []).map((a) => ({ id: a.id, name: a.name })),
    }),
    [machinesState.data, clustersState.data, environmentsState.data, appsState.data],
  );

  const targetNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const m of targetCatalog.machines) map.set(`machine:${m.id}`, m.name);
    for (const c of targetCatalog.clusters) map.set(`cluster:${c.id}`, c.name);
    for (const e of targetCatalog.environments) map.set(`environment:${e.id}`, e.name);
    for (const a of targetCatalog.apps) map.set(`app:${a.id}`, a.name);
    return map;
  }, [targetCatalog]);

  const pluginLabel = useCallback(
    (id: string) => {
      const found = plugins.find((p) => p.id === id);
      return found ? found.name[locale] ?? found.name.en ?? id : id;
    },
    [plugins, locale],
  );

  const filteredTargets = useMemo(() => {
    const list = overview?.targets ?? [];
    if (targetFilter === "all") return list;
    return list.filter((item) => item.target_kind === targetFilter);
  }, [overview, targetFilter]);

  const filteredConfigs = useMemo(() => {
    const kw = configSearch.trim().toLowerCase();
    return configs.filter((item) => {
      if (scopeFilter !== "all" && item.scope_kind !== scopeFilter) return false;
      if (!kw) return true;
      return (
        item.name.toLowerCase().includes(kw) ||
        item.plugin.toLowerCase().includes(kw) ||
        pluginLabel(item.plugin).toLowerCase().includes(kw)
      );
    });
  }, [configs, scopeFilter, configSearch, pluginLabel]);

  const filteredMetrics = useMemo(() => {
    const kw = explorerSearch.trim().toLowerCase();
    return metrics.filter((m) => {
      if (explorerKind !== "all" && m.target_kind !== explorerKind) return false;
      if (!kw) return true;
      return m.metric_name.toLowerCase().includes(kw) || m.plugin.toLowerCase().includes(kw);
    });
  }, [metrics, explorerKind, explorerSearch]);

  const toggleConfig = async (item: MonitoringConfig, nextEnabled: boolean) => {
    try {
      const updated = await updateMonitoringConfig(session.config, ws, item.id, {
        name: item.name,
        scope_kind: item.scope_kind,
        scope_id: item.scope_id,
        plugin: item.plugin,
        mode: item.mode,
        enabled: nextEnabled,
        interval_seconds: item.interval_seconds,
        labels: item.labels,
        form_values: item.form_values,
        raw_toml: item.raw_toml,
      });
      setConfigs((prev) => prev.map((c) => (c.id === updated.id ? updated : c)));
      toast({ message: t("monitoring.configs.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const confirmDelete = async () => {
    if (!deleting) return;
    try {
      await deleteMonitoringConfig(session.config, ws, deleting.id);
      setConfigs((prev) => prev.filter((c) => c.id !== deleting.id));
      setDeleting(null);
      toast({ message: t("monitoring.configs.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const openTargetDetail = (target: TargetSnapshot) => {
    if (target.target_kind === "machine") navigate(`infra/machines/${target.target_id}`);
    else if (target.target_kind === "cluster") navigate(`infra/clusters/${target.target_id}`);
    else if (target.target_kind === "app") navigate(`apps/${target.target_id}/monitoring`);
  };

  const activeAlertCount = (alertSummary?.firing_total ?? 0) + (alertSummary?.acknowledged ?? 0);

  const header = (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <Tabs
        value={tab}
        onValueChange={(next) => replaceHash(`monitoring/${next}`)}
        className="min-w-0 max-w-full flex-1"
      >
        <TabsList data-guide="monitoring-tabs">
          <TabsTrigger value="overview">
            <Activity className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.overview")}
          </TabsTrigger>
          <TabsTrigger value="alerts">
            <Bell className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.alerts")}
            {activeAlertCount > 0 ? (
              <span className="ml-1 rounded-pill bg-err px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">
                {activeAlertCount}
              </span>
            ) : null}
          </TabsTrigger>
          <TabsTrigger value="ops">
            <Bot className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.ops")}
          </TabsTrigger>
          <TabsTrigger value="dashboards">
            <LayoutDashboard className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.dashboards")}
          </TabsTrigger>
          <TabsTrigger value="configs">
            <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.configs")}
            {configs.length > 0 ? <span className="ml-1 font-mono text-micro text-ink-3">{configs.length}</span> : null}
          </TabsTrigger>
          <TabsTrigger value="explorer">
            <Search className="h-3.5 w-3.5" aria-hidden="true" />
            {t("monitoring.tab.explorer")}
          </TabsTrigger>
        </TabsList>
      </Tabs>

      <div className="flex flex-wrap items-center gap-2">
        {tab !== "configs" && tab !== "alerts" && tab !== "ops" ? (
          <Segmented
            size="sm"
            value={pinnedWindow && tab === "explorer" ? ("" as RangePreset) : range}
            label={t("monitoring.title")}
            options={[
              { value: "15m", label: t("monitoring.range.15m") },
              { value: "1h", label: t("monitoring.range.1h") },
              { value: "6h", label: t("monitoring.range.6h") },
              { value: "24h", label: t("monitoring.range.24h") },
              { value: "7d", label: t("monitoring.range.7d") },
            ]}
            onValueChange={(next) => {
              setRange(next as RangePreset);
              if (pinnedWindow) {
                setPinnedWindow(null);
                if (tab === "explorer") {
                  const params = new URLSearchParams();
                  if (selectedMetric) params.set("metric", selectedMetric);
                  if (explorerKind !== "all") params.set("target_kind", explorerKind);
                  if (explorerTargetId) params.set("target_id", explorerTargetId);
                  const qs = params.toString();
                  replaceHash(qs ? `monitoring/explorer?${qs}` : "monitoring/explorer");
                }
              }
            }}
          />
        ) : null}
        <Button
          size="icon"
          variant="ghost"
          aria-label={t("common.refresh")}
          onClick={() => {
            if (tab === "dashboards") setDashboardRefreshTick((v) => v + 1);
            if (tab === "alerts" || tab === "ops") setAlertsRefreshTick((v) => v + 1);
            void loadAll(true);
          }}
        >
          <RefreshCw className={cn("ic", refreshing && "animate-spin")} aria-hidden="true" />
        </Button>
        {canEdit && tab !== "alerts" && tab !== "ops" ? (
          <Button
            size="sm"
            variant="primary"
            onClick={() => {
              setEditing(null);
              setSheetOpen(true);
            }}
          >
            <Plus className="ic" aria-hidden="true" />
            {t("monitoring.configs.add")}
          </Button>
        ) : null}
      </div>
    </div>
  );

  return (
    <PageScaffold wide fill={tab === "explorer"} resetKey={`monitoring:${tab}`} header={header}>
      {failure ? <ErrorNotice failure={failure} onRetry={() => void loadAll(false)} className="mb-4" /> : null}

      {loading && !overview && tab !== "dashboards" && tab !== "alerts" && tab !== "ops" ? (
        <LoadingPanel label={t("common.loading")} className="min-h-[360px]" />
      ) : tab === "ops" ? (
        <AutoOpsView initialIncidentId={initialIncidentId} refreshTick={alertsRefreshTick} />
      ) : tab === "alerts" ? (
        <AlertsView
          initialEventId={initialEventId}
          initialScopeKind={initialTargetKind}
          initialScopeId={initialTargetId}
          refreshTick={alertsRefreshTick}
          canEdit={canEditAlerts}
          targets={targetCatalog}
          observedMetrics={metrics}
          onSummaryChange={setAlertSummary}
        />
      ) : tab === "dashboards" ? (
        <MonitoringDashboardsView
          range={range}
          refreshTick={dashboardRefreshTick}
          canEdit={canEdit}
          targets={targetCatalog}
          targetNameMap={targetNameMap}
          onSyncRange={setRange}
        />
      ) : tab === "overview" ? (
        <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
          {/* KPI Strip */}
          <div className="grid grid-cols-2 gap-3 desk:grid-cols-5">
            <KpiTile icon={<Server className="size-4 text-ink-3" />} label={t("monitoring.kpi.machines")} value={overview?.active_machines ?? 0} />
            <KpiTile icon={<Layers className="size-4 text-ink-3" />} label={t("monitoring.kpi.clusters")} value={overview?.active_clusters ?? 0} />
            <KpiTile icon={<Package className="size-4 text-ink-3" />} label={t("monitoring.kpi.apps")} value={overview?.active_apps ?? 0} />
            <KpiTile icon={<Activity className="size-4 text-ink-3" />} label={t("monitoring.kpi.series")} value={overview?.active_series ?? 0} />
            <button
              type="button"
              className="col-span-2 text-left desk:col-span-1"
              onClick={() => replaceHash("monitoring/alerts")}
            >
              <KpiTile
                icon={<Bell className={cn("size-4", activeAlertCount > 0 ? "text-err" : "text-ink-3")} />}
                label={t("monitoring.kpi.alerts")}
                value={activeAlertCount}
                alert={activeAlertCount > 0}
              />
            </button>
          </div>

          {/* Core Charts Grid */}
          <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
            <MetricChart title={t("monitoring.chart.hostCpu")} series={hostCpu} unit="percent" loading={refreshing} />
            <MetricChart title={t("monitoring.chart.hostMem")} series={hostMem} unit="percent" loading={refreshing} />
            <MetricChart title={t("monitoring.chart.clusterCpu")} series={clusterCpu} unit="millicores" loading={refreshing} />
            <MetricChart title={t("monitoring.chart.containerCpu")} series={containerCpu} unit="millicores" loading={refreshing} />
          </div>

          {/* Monitored Targets Table */}
          <SectionCard
            title={t("monitoring.targets.title")}
            count={filteredTargets.length}
            bodyClassName="p-0"
            action={
              <Segmented
                size="sm"
                value={targetFilter}
                label={t("monitoring.targets.title")}
                options={[
                  { value: "all", label: t("monitoring.target.all") },
                  { value: "machine", label: t("monitoring.target.machine") },
                  { value: "cluster", label: t("monitoring.target.cluster") },
                  { value: "app", label: t("monitoring.target.app") },
                ]}
                onValueChange={(val) => setTargetFilter(val as typeof targetFilter)}
              />
            }
          >
            {filteredTargets.length === 0 ? (
              <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("monitoring.targets.empty")}</p>
            ) : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("monitoring.config.target")}</TableHead>
                      <TableHead>CPU</TableHead>
                      <TableHead>{t("monitoring.targets.memory")}</TableHead>
                      <TableHead>{t("monitoring.kpi.series")}</TableHead>
                      <TableHead>{t("monitoring.configs.title")}</TableHead>
                      <TableHead className="text-right">{t("monitoring.explorer.latest")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredTargets.map((target) => {
                      const online =
                        target.status === "online" || target.status === "ready" || target.status === "active";
                      return (
                        <TableRow
                          key={`${target.target_kind}:${target.target_id}`}
                          className="cursor-pointer transition-colors hover:bg-surface-2/60"
                          onClick={() => openTargetDetail(target)}
                        >
                          <TableCell>
                            <div className="flex items-center gap-2">
                              <StatusDot tone={online ? "ok" : "off"} />
                              <span className="font-medium text-ink">{target.name}</span>
                              <Tag>{t(`monitoring.target.${target.target_kind}`)}</Tag>
                            </div>
                          </TableCell>
                          <TableCell className="font-mono text-small">
                            {target.cpu_percent != null
                              ? formatMetricValue(target.cpu_percent, "percent")
                              : target.cpu_millicores != null
                                ? formatMetricValue(target.cpu_millicores, "millicores")
                                : "—"}
                          </TableCell>
                          <TableCell className="font-mono text-small">
                            {target.mem_percent != null
                              ? formatMetricValue(target.mem_percent, "percent")
                              : target.memory_bytes != null
                                ? formatMetricValue(target.memory_bytes, "bytes")
                                : "—"}
                          </TableCell>
                          <TableCell className="font-mono text-small text-ink-2">{target.series_count}</TableCell>
                          <TableCell className="font-mono text-small text-ink-2">{target.config_count}</TableCell>
                          <TableCell className="text-right text-tiny text-ink-4">
                            {target.last_seen_at ? format.relative(target.last_seen_at) : "—"}
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </SectionCard>
        </div>
      ) : tab === "configs" ? (
        <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Segmented
              size="sm"
              value={scopeFilter}
              label={t("monitoring.config.scope")}
              options={[
                { value: "all", label: t("monitoring.target.all") },
                { value: "workspace", label: t("monitoring.target.workspace") },
                { value: "machine", label: t("monitoring.target.machine") },
                { value: "cluster", label: t("monitoring.target.cluster") },
                { value: "app", label: t("monitoring.target.app") },
              ]}
              onValueChange={(v) => setScopeFilter(v as typeof scopeFilter)}
            />
            <div className="relative w-full sm:w-64">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
              <Input
                value={configSearch}
                placeholder={t("monitoring.configs.search")}
                className="pl-8"
                onChange={(e) => setConfigSearch(e.target.value)}
              />
            </div>
          </div>

          <SectionCard title={t("monitoring.configs.title")} count={filteredConfigs.length} bodyClassName="p-0">
            {filteredConfigs.length === 0 ? (
              <div className="flex flex-col items-center justify-center gap-3 px-6 py-12 text-center">
                <SlidersHorizontal className="size-5 text-ink-4" aria-hidden="true" />
                <div className="text-body text-ink-3">{t("monitoring.configs.empty")}</div>
                {canEdit ? (
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => {
                      setEditing(null);
                      setSheetOpen(true);
                    }}
                  >
                    <Plus className="ic" aria-hidden="true" />
                    {t("monitoring.configs.add")}
                  </Button>
                ) : null}
              </div>
            ) : (
              <div className="flex flex-col">
                {filteredConfigs.map((item) => {
                  const scopeTargetName = item.scope_id
                    ? targetNameMap.get(`${item.scope_kind}:${item.scope_id}`) ?? item.scope_id.slice(0, 8)
                    : null;
                  return (
                    <div
                      key={item.id}
                      className="flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3.5 last:border-b-0 transition-colors hover:bg-surface-2/60"
                    >
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <StatusDot tone={item.enabled ? "ok" : "off"} />
                        <span className="truncate text-body font-medium text-ink">{item.name}</span>
                        <Tag>{pluginLabel(item.plugin)}</Tag>
                        {item.scope_kind !== "workspace" && item.scope_id && scopeTargetName ? (
                          <EntityLink
                            kind={item.scope_kind as EntityKind}
                            id={item.scope_id}
                            name={`${t(`monitoring.target.${item.scope_kind}`)} · ${scopeTargetName}`}
                            variant="chip"
                          />
                        ) : (
                          <Tag>
                            {t(`monitoring.target.${item.scope_kind}`)}
                            {scopeTargetName ? ` · ${scopeTargetName}` : ""}
                          </Tag>
                        )}
                        <Tag className="font-mono">{item.interval_seconds}s</Tag>
                      </div>

                      <div className="flex items-center gap-2">
                        <span className="hidden text-micro text-ink-4 sm:inline">{format.relative(item.updated_at)}</span>
                        {canEdit ? (
                          <>
                            <Switch
                              checked={item.enabled}
                              onCheckedChange={(checked) => void toggleConfig(item, checked)}
                              aria-label={item.name}
                            />
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("monitoring.configs.edit")}
                              onClick={() => {
                                setEditing(item);
                                setSheetOpen(true);
                              }}
                            >
                              <Pencil className="ic" aria-hidden="true" />
                            </Button>
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("common.delete")}
                              onClick={() => setDeleting(item)}
                            >
                              <Trash2 className="ic" aria-hidden="true" />
                            </Button>
                          </>
                        ) : null}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </SectionCard>
        </div>
      ) : (
        /* Explorer Tab */
        <div className="grid grid-cols-1 gap-4 desk:min-h-0 desk:flex-1 desk:grid-rows-1 desk:grid-cols-[320px_minmax(0,1fr)] animate-rise motion-reduce:animate-none">
          <SectionCard
            title={t("monitoring.tab.explorer")}
            count={filteredMetrics.length}
            className="desk:min-h-0"
            bodyClassName="flex min-h-0 flex-col gap-2.5 p-3"
          >
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
              <Input
                value={explorerSearch}
                placeholder={t("monitoring.explorer.search")}
                className="pl-8"
                onChange={(e) => setExplorerSearch(e.target.value)}
              />
            </div>
            <Segmented
              size="sm"
              className="w-full flex-wrap"
              value={explorerKind}
              label={t("monitoring.config.scope")}
              options={[
                { value: "all", label: t("monitoring.target.all") },
                { value: "machine", label: t("monitoring.target.machine") },
                { value: "cluster", label: t("monitoring.target.cluster") },
                { value: "environment", label: t("monitoring.target.environment") },
                { value: "app", label: t("monitoring.target.app") },
                { value: "system", label: t("monitoring.target.system") },
              ]}
              onValueChange={(v) => {
                const nextKind = v as typeof explorerKind;
                setExplorerKind(nextKind);
                setExplorerTargetId("");
                if (nextKind !== "all") {
                  const matching = metrics.filter((m) => m.target_kind === nextKind);
                  if (matching.length > 0 && !matching.some((m) => m.metric_name === selectedMetric)) {
                    setSelectedMetric(matching[0]!.metric_name);
                  }
                }
              }}
            />
            <div className="flex max-h-[440px] min-h-0 flex-col gap-1 overflow-y-auto pr-0.5 desk:max-h-none desk:flex-1">
              {filteredMetrics.length === 0 ? (
                <div className="py-8 text-center text-small text-ink-4">{t("monitoring.explorer.empty")}</div>
              ) : (
                filteredMetrics.map((m) => {
                  const active = m.metric_name === selectedMetric;
                  return (
                    <button
                      key={`${m.metric_name}:${m.target_kind}`}
                      type="button"
                      onClick={() => setSelectedMetric(m.metric_name)}
                      className={cn(
                        "flex flex-col gap-0.5 rounded-lg border px-2.5 py-2 text-left transition-all duration-150",
                        active
                          ? "border-brand bg-brand/5 text-ink"
                          : "border-transparent bg-transparent text-ink-2 hover:bg-surface-2",
                      )}
                    >
                      <span className="truncate font-mono text-small font-medium">{m.metric_name}</span>
                      <div className="flex items-center justify-between gap-2 text-micro text-ink-4">
                        <span>
                          {m.plugin && m.plugin !== "kubernetes"
                            ? pluginLabel(m.plugin)
                            : t(`monitoring.target.${m.target_kind}`)}
                        </span>
                        <span className="font-mono text-ink-3">{formatMetricValue(m.last_value, guessUnit(m.metric_name))}</span>
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </SectionCard>

          <div className="flex min-w-0 flex-col gap-4 desk:min-h-0 desk:overflow-y-auto desk:pr-1">
            <MetricChart
              className="flex-none"
              title={selectedMetric || t("monitoring.explorer.selectMetric")}
              series={explorerResult?.series ?? []}
              unit={guessUnit(selectedMetric)}
              loading={explorerLoading}
              height={240}
              action={
                <Segmented
                  size="sm"
                  value={agg}
                  label={t("monitoring.tab.explorer")}
                  options={[
                    { value: "avg", label: t("monitoring.explorer.agg.avg") },
                    { value: "max", label: t("monitoring.explorer.agg.max") },
                    { value: "min", label: t("monitoring.explorer.agg.min") },
                    { value: "sum", label: t("monitoring.explorer.agg.sum") },
                  ]}
                  onValueChange={(v) => setAgg(v as AggMode)}
                />
              }
            />

            <SectionCard
              title={t("monitoring.explorer.series")}
              count={explorerResult?.series.length ?? 0}
              className={cn("desk:min-h-[200px]", (explorerResult?.series.length ?? 0) > 0 && "desk:flex-1")}
              bodyClassName="flex min-h-0 flex-col p-0"
            >
              {explorerLoading ? (
                <div className="flex justify-center py-6">
                  <MosaicSpinner size={18} />
                </div>
              ) : !explorerResult || explorerResult.series.length === 0 ? (
                <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("monitoring.chart.empty")}</p>
              ) : (
                <div className="overflow-x-auto desk:min-h-0 desk:flex-1 desk:overflow-y-auto">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t("monitoring.explorer.series")}</TableHead>
                        <TableHead>{t("monitoring.config.labels")}</TableHead>
                        <TableHead className="text-right">{t("monitoring.explorer.latest")}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {explorerResult.series.map((s) => (
                        <TableRow key={s.series_id}>
                          <TableCell className="font-mono text-small font-medium text-ink">
                            {seriesDisplayName(s)}
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1">
                              {Object.entries(s.labels)
                                .slice(0, 5)
                                .map(([k, v]) => (
                                  <Tag key={k} className="font-mono">
                                    {k}={v}
                                  </Tag>
                                ))}
                            </div>
                          </TableCell>
                          <TableCell className="text-right font-mono text-small font-medium text-ink">
                            {formatMetricValue(s.latest, guessUnit(s.metric_name))}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </SectionCard>
          </div>
        </div>
      )}

      <MonitoringConfigSheet
        open={sheetOpen}
        plugins={plugins}
        editing={editing}
        targets={targetCatalog}
        onClose={() => {
          setSheetOpen(false);
          setEditing(null);
        }}
        onSaved={() => void loadAll(true)}
      />

      <Modal
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        parent={t("monitoring.title")}
        title={t("monitoring.configs.deleteConfirm", { name: deleting?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => setDeleting(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void confirmDelete()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="text-small text-ink-3">{deleting ? pluginLabel(deleting.plugin) : ""}</div>
      </Modal>
    </PageScaffold>
  );
}

function KpiTile({
  icon,
  label,
  value,
  alert,
}: {
  icon: React.ReactNode;
  label: string;
  value: number;
  alert?: boolean;
}) {
  return (
    <Card className={cn("transition-colors hover:border-line-2", alert && "border-err-line bg-err-bg/30")}>
      <CardContent className="flex items-center justify-between gap-3 px-4 py-3.5">
        <div className="min-w-0">
          <div className="truncate text-micro text-ink-4">{label}</div>
          <div
            className={cn(
              "mt-0.5 font-mono text-heading-sm font-semibold tabular-nums",
              alert ? "text-err" : "text-ink",
            )}
          >
            {value}
          </div>
        </div>
        <span className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2">
          {icon}
        </span>
      </CardContent>
    </Card>
  );
}

function guessUnit(metricName: string) {
  const lower = metricName.toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active") || lower.includes("usage_idle")) return "percent" as const;
  if (lower.includes("millicores")) return "millicores" as const;
  if (
    lower.includes("bytes") ||
    lower.includes("mem_used") ||
    lower.includes("mem_total") ||
    (lower.includes("disk_") && !lower.includes("inode"))
  ) {
    return "bytes" as const;
  }
  return "number" as const;
}
