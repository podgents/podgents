import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { Activity, Bell, Bot, Layers, LayoutDashboard, Package, Plus, RefreshCw, Search, Server, SlidersHorizontal } from "lucide-react";

import { AlertsView } from "@/components/alerting/AlertsView";
import { ErrorNotice } from "@/components/ErrorNotice";
import { formatMetricValue, MetricChart, seriesDisplayName, type MetricUnit } from "@/components/monitoring/MetricChart";
import { MonitoringConfigSheet } from "@/components/monitoring/MonitoringConfigSheet";
import { MonitoringDashboardsView } from "@/components/monitoring/MonitoringDashboardsView";
import { buildTargetNameMap, CollectorConfigRow, DeleteConfirmModal, getPluginLabel, i18nOptions, RANGE_PRESETS, SearchInput, SpinnerBox, useAbortableData, useCollectorActions } from "@/components/monitoring/monitoringShared";
import { AutoOpsView } from "@/components/ops/AutoOpsView";
import { PageScaffold } from "@/components/shell/AppShell";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { LoadingPanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useMachines } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { getAlertSummary, type AlertSummary } from "@/lib/alerting";
import { cn } from "@/lib/cn";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { getMonitoringOverview, listMonitoringConfigs, listMonitoringMetrics, listMonitoringPlugins, queryMonitoringRange, type MetricDescriptor, type MonitoringConfig, type MonitoringOverview, type MonitoringScopeKind, type PluginSchema, type QueryResult, type QuerySeries } from "@/lib/monitoring";
import { MONITORING_RANGE_MS, resolvePanelUnit, type MonitoringAggMode, type MonitoringRangePreset } from "@/lib/monitoringPanels";
import { navigate, replaceHash, type MonitoringTab } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

type ExplorerKind = "all" | "machine" | "cluster" | "environment" | "app" | "system";
const EXPLORER_KINDS: readonly ExplorerKind[] = ["all", "machine", "cluster", "environment", "app", "system"];
const SCOPE_FILTERS: readonly ("all" | MonitoringScopeKind)[] = ["all", "workspace", "machine", "cluster", "app"];
const TARGET_FILTERS = ["all", "machine", "cluster", "app"] as const;
const CORE_QUERIES = [
  ["cpu_usage_active", "machine", "monitoring.chart.hostCpu", "percent"], ["mem_used_percent", "machine", "monitoring.chart.hostMem", "percent"],
  ["cluster_cpu_millicores", "cluster", "monitoring.chart.clusterCpu", "millicores"], ["app_cpu_millicores", "app", "monitoring.chart.containerCpu", "millicores"],
] as const;
const EMPTY_PAGE = { overview: null as MonitoringOverview | null, alertSummary: null as AlertSummary | null, plugins: [] as PluginSchema[], configs: [] as MonitoringConfig[], metrics: [] as MetricDescriptor[], coreSeries: [[], [], [], []] as QuerySeries[][] };

const toOpts = <T extends { id: string; name: string }>(items?: T[] | null) => (items ?? []).map(({ id, name }) => ({ id, name }));
const guessUnit = (name: string): MetricUnit => { const u = resolvePanelUnit("auto", name); return u === "percent" || u === "bytes" || u === "millicores" ? u : "number"; };
const SimpleTable = ({ headers, children }: { headers: string[]; children: ReactNode }) => (
  <Table><TableHeader><TableRow>{headers.map((h, i) => <TableHead key={h} className={i === headers.length - 1 ? "text-right" : undefined}>{h}</TableHead>)}</TableRow></TableHeader><TableBody>{children}</TableBody></Table>
);

export function MonitoringPage({ tab, initialEventId, initialIncidentId, initialMetric, initialTargetKind, initialTargetId, initialFrom, initialTo }: {
  tab: MonitoringTab; initialEventId?: string; initialIncidentId?: string; initialMetric?: string; initialTargetKind?: string; initialTargetId?: string; initialFrom?: string; initialTo?: string;
}) {
  const { t, locale } = useI18n();
  const format = useFormat();
  const session = useSession();
  const ws = session.config.workspaceId ?? "";
  const [canEdit, canEditAlerts] = [session.can("infra.machine.collector.configure"), session.can("infra.alert.manage")];
  const [machines, clusters, environments, apps] = [useMachines(session.config).data, useClusters(session.config).data, useEnvironments(session.config).data, useApps(session.config).data];

  const [range, setRange] = useState<MonitoringRangePreset>("1h");
  const [pinned, setPinned] = useState<{ from?: string; to?: string } | null>(() => (initialFrom || initialTo ? { from: initialFrom, to: initialTo } : null));
  const [ticks, setTicks] = useState({ dash: 0, alerts: 0 });
  const [filters, setFilters] = useState<{ target: (typeof TARGET_FILTERS)[number]; scope: "all" | MonitoringScopeKind; search: string }>({ target: "all", scope: "all", search: "" });
  const [exp, setExp] = useState<{ search: string; kind: ExplorerKind; targetId: string; metric: string; agg: MonitoringAggMode }>({ search: "", kind: "all", targetId: initialTargetId ?? "", metric: initialMetric ?? "", agg: "avg" });

  useEffect(() => { setPinned(initialFrom || initialTo ? { from: initialFrom, to: initialTo } : null); }, [initialFrom, initialTo]);
  useEffect(() => { setExp((p) => ({ ...p, metric: initialMetric || p.metric, kind: EXPLORER_KINDS.includes(initialTargetKind as ExplorerKind) && initialTargetKind !== "all" ? (initialTargetKind as ExplorerKind) : p.kind, targetId: initialTargetId !== undefined ? initialTargetId : p.targetId })); }, [initialMetric, initialTargetKind, initialTargetId]);

  const { data, setData, loading, refreshing, failure, setFailure, reload, retry } = useAbortableData(EMPTY_PAGE, async (signal) => {
    const now = new Date();
    const [from, to] = [new Date(now.getTime() - MONITORING_RANGE_MS[range]).toISOString(), now.toISOString()];
    const [overview, alertSummary, pl, cfgs, mets, ...seriesRes] = await Promise.all([
      getMonitoringOverview(session.config, ws, signal), getAlertSummary(session.config, ws, signal).catch(() => null),
      listMonitoringPlugins(session.config, ws, signal), listMonitoringConfigs(session.config, ws, undefined, signal), listMonitoringMetrics(session.config, ws, undefined, signal),
      ...CORE_QUERIES.map(([metric, target_kind]) => queryMonitoringRange(session.config, ws, { metric, target_kind, from, to }, signal)),
    ]);
    setExp((p) => (p.metric ? p : { ...p, metric: mets?.[0]?.metric_name ?? "" }));
    return { overview, alertSummary, plugins: pl.plugins ?? [], configs: cfgs ?? [], metrics: mets ?? [], coreSeries: seriesRes.map((r) => r.series ?? []) };
  }, Boolean(ws), `${ws}:${range}`);

  const expEnabled = tab === "explorer" && Boolean(ws && exp.metric);
  const expQuery = useAbortableData<QueryResult | null>(null, async (signal) => {
    const now = new Date();
    return queryMonitoringRange(session.config, ws, { metric: exp.metric, target_kind: exp.kind === "all" ? undefined : exp.kind, target_id: exp.targetId || undefined, from: pinned?.from || new Date(now.getTime() - MONITORING_RANGE_MS[range]).toISOString(), to: pinned?.to || now.toISOString(), agg: exp.agg }, signal);
  }, expEnabled, `${ws}:${exp.metric}:${exp.kind}:${exp.targetId}:${exp.agg}:${range}:${pinned?.from ?? ""}:${pinned?.to ?? ""}`, { swallowError: true });

  const collector = useCollectorActions(session.config, ws, (fn) => setData((p) => ({ ...p, configs: fn(p.configs) })), setFailure);
  const targetCatalog = useMemo(() => ({ machines: toOpts(machines), clusters: toOpts(clusters), environments: toOpts(environments), apps: toOpts(apps) }), [machines, clusters, environments, apps]);
  const targetNameMap = useMemo(() => buildTargetNameMap(targetCatalog), [targetCatalog]);
  const pluginLabel = useCallback((id: string) => getPluginLabel(data.plugins, id, locale), [data.plugins, locale]);

  const filteredTargets = useMemo(() => (data.overview?.targets ?? []).filter((i) => filters.target === "all" || i.target_kind === filters.target), [data.overview, filters.target]);
  const filteredConfigs = useMemo(() => { const kw = filters.search.trim().toLowerCase(); return data.configs.filter((i) => (filters.scope === "all" || i.scope_kind === filters.scope) && (!kw || i.name.toLowerCase().includes(kw) || i.plugin.toLowerCase().includes(kw) || pluginLabel(i.plugin).toLowerCase().includes(kw))); }, [data.configs, filters.scope, filters.search, pluginLabel]);
  const filteredMetrics = useMemo(() => { const kw = exp.search.trim().toLowerCase(); return data.metrics.filter((m) => (exp.kind === "all" || m.target_kind === exp.kind) && (!kw || m.metric_name.toLowerCase().includes(kw) || m.plugin.toLowerCase().includes(kw))); }, [data.metrics, exp.kind, exp.search]);

  const activeAlertCount = (data.alertSummary?.firing_total ?? 0) + (data.alertSummary?.acknowledged ?? 0);
  const tabDefs: [MonitoringTab, typeof Activity, ReactNode?][] = [
    ["overview", Activity], ["alerts", Bell, activeAlertCount > 0 ? <span className="ml-1 rounded-pill bg-err px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">{activeAlertCount}</span> : null],
    ["ops", Bot], ["dashboards", LayoutDashboard], ["configs", SlidersHorizontal, data.configs.length > 0 ? <span className="ml-1 font-mono text-micro text-ink-3">{data.configs.length}</span> : null], ["explorer", Search],
  ];

  const handleRangeChange = (next: string) => {
    setRange(next as MonitoringRangePreset);
    if (!pinned) return;
    setPinned(null);
    if (tab !== "explorer") return;
    const p = new URLSearchParams();
    if (exp.metric) p.set("metric", exp.metric);
    if (exp.kind !== "all") p.set("target_kind", exp.kind);
    if (exp.targetId) p.set("target_id", exp.targetId);
    replaceHash(p.toString() ? `monitoring/explorer?${p.toString()}` : "monitoring/explorer");
  };

  const header = (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <Tabs value={tab} onValueChange={(next) => replaceHash(`monitoring/${next}`)} className="min-w-0 max-w-full flex-1">
        <TabsList data-guide="monitoring-tabs">{tabDefs.map(([value, Icon, badge]) => <TabsTrigger key={value} value={value}><Icon className="h-3.5 w-3.5" aria-hidden="true" />{t(`monitoring.tab.${value}`)}{badge}</TabsTrigger>)}</TabsList>
      </Tabs>
      <div className="flex flex-wrap items-center gap-2">
        {tab !== "configs" && tab !== "alerts" && tab !== "ops" ? <Segmented size="sm" label={t("monitoring.title")} value={pinned && tab === "explorer" ? ("" as MonitoringRangePreset) : range} options={i18nOptions(t, "monitoring.range", RANGE_PRESETS)} onValueChange={handleRangeChange} /> : null}
        <Button size="icon" variant="ghost" aria-label={t("common.refresh")} onClick={() => { setTicks((p) => ({ dash: p.dash + (tab === "dashboards" ? 1 : 0), alerts: p.alerts + (tab === "alerts" || tab === "ops" ? 1 : 0) })); reload(true); }}><RefreshCw className={cn("ic", refreshing && "animate-spin")} aria-hidden="true" /></Button>
        {canEdit && tab !== "alerts" && tab !== "ops" ? <Button size="sm" variant="primary" onClick={() => collector.openEditor(null)}><Plus className="ic" aria-hidden="true" />{t("monitoring.configs.add")}</Button> : null}
      </div>
    </div>
  );

  const kpis = [
    [Server, "monitoring.kpi.machines", data.overview?.active_machines ?? 0, false], [Layers, "monitoring.kpi.clusters", data.overview?.active_clusters ?? 0, false],
    [Package, "monitoring.kpi.apps", data.overview?.active_apps ?? 0, false], [Activity, "monitoring.kpi.series", data.overview?.active_series ?? 0, false], [Bell, "monitoring.kpi.alerts", activeAlertCount, true],
  ] as const;

  return (
    <PageScaffold wide fill={tab === "explorer"} resetKey={`monitoring:${tab}`} header={header}>
      {failure ? <ErrorNotice failure={failure} onRetry={retry} className="mb-4" /> : null}
      {loading && !data.overview && tab !== "dashboards" && tab !== "alerts" && tab !== "ops" ? <LoadingPanel label={t("common.loading")} className="min-h-[360px]" />
        : tab === "ops" ? <AutoOpsView initialIncidentId={initialIncidentId} refreshTick={ticks.alerts} />
        : tab === "alerts" ? <AlertsView initialEventId={initialEventId} initialScopeKind={initialTargetKind} initialScopeId={initialTargetId} refreshTick={ticks.alerts} canEdit={canEditAlerts} targets={targetCatalog} observedMetrics={data.metrics} onSummaryChange={(alertSummary) => setData((p) => ({ ...p, alertSummary }))} />
        : tab === "dashboards" ? <MonitoringDashboardsView range={range} refreshTick={ticks.dash} canEdit={canEdit} targets={targetCatalog} targetNameMap={targetNameMap} onSyncRange={setRange} />
        : tab === "overview" ? (
          <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
            <div className="grid grid-cols-2 gap-3 desk:grid-cols-5">
              {kpis.map(([Icon, key, val, isAlert]) => {
                const alert = isAlert && val > 0;
                const card = (
                  <Card className={cn("transition-colors hover:border-line-2", alert && "border-err-line bg-err-bg/30")}>
                    <CardContent className="flex items-center justify-between gap-3 px-4 py-3.5">
                      <div className="min-w-0"><div className="truncate text-micro text-ink-4">{t(key)}</div><div className={cn("mt-0.5 font-mono text-heading-sm font-semibold tabular-nums", alert ? "text-err" : "text-ink")}>{val}</div></div>
                      <span className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2"><Icon className={cn("size-4", alert ? "text-err" : "text-ink-3")} /></span>
                    </CardContent>
                  </Card>
                );
                return isAlert ? <button key={key} type="button" className="col-span-2 text-left desk:col-span-1" onClick={() => replaceHash("monitoring/alerts")}>{card}</button> : <div key={key}>{card}</div>;
              })}
            </div>
            <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">{CORE_QUERIES.map(([metric, , labelKey, unit], idx) => <MetricChart key={metric} title={t(labelKey)} series={data.coreSeries[idx] ?? []} unit={unit} loading={refreshing} />)}</div>
            <SectionCard title={t("monitoring.targets.title")} count={filteredTargets.length} bodyClassName="p-0" action={<Segmented size="sm" value={filters.target} label={t("monitoring.targets.title")} options={i18nOptions(t, "monitoring.target", TARGET_FILTERS)} onValueChange={(v) => setFilters((f) => ({ ...f, target: v as typeof filters.target }))} />}>
              {filteredTargets.length === 0 ? <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("monitoring.targets.empty")}</p> : (
                <div className="overflow-x-auto">
                  <SimpleTable headers={[t("monitoring.config.target"), "CPU", t("monitoring.targets.memory"), t("monitoring.kpi.series"), t("monitoring.configs.title"), t("monitoring.explorer.latest")]}>
                    {filteredTargets.map((target) => (
                      <TableRow key={`${target.target_kind}:${target.target_id}`} className="cursor-pointer transition-colors hover:bg-surface-2/60" onClick={() => { const r: Record<string, string> = { machine: `infra/machines/${target.target_id}`, cluster: `infra/clusters/${target.target_id}`, app: `apps/${target.target_id}/monitoring` }; if (r[target.target_kind]) navigate(r[target.target_kind]!); }}>
                        <TableCell><div className="flex items-center gap-2"><StatusDot tone={target.status === "online" || target.status === "ready" || target.status === "active" ? "ok" : "off"} /><span className="font-medium text-ink">{target.name}</span><Tag>{t(`monitoring.target.${target.target_kind}`)}</Tag></div></TableCell>
                        <TableCell className="font-mono text-small">{target.cpu_percent != null ? formatMetricValue(target.cpu_percent, "percent") : target.cpu_millicores != null ? formatMetricValue(target.cpu_millicores, "millicores") : "—"}</TableCell>
                        <TableCell className="font-mono text-small">{target.mem_percent != null ? formatMetricValue(target.mem_percent, "percent") : target.memory_bytes != null ? formatMetricValue(target.memory_bytes, "bytes") : "—"}</TableCell>
                        <TableCell className="font-mono text-small text-ink-2">{target.series_count}</TableCell>
                        <TableCell className="font-mono text-small text-ink-2">{target.config_count}</TableCell>
                        <TableCell className="text-right text-tiny text-ink-4">{target.last_seen_at ? format.relative(target.last_seen_at) : "—"}</TableCell>
                      </TableRow>
                    ))}
                  </SimpleTable>
                </div>
              )}
            </SectionCard>
          </div>
        ) : tab === "configs" ? (
          <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Segmented size="sm" value={filters.scope} label={t("monitoring.config.scope")} options={i18nOptions(t, "monitoring.target", SCOPE_FILTERS)} onValueChange={(v) => setFilters((f) => ({ ...f, scope: v as typeof filters.scope }))} />
              <SearchInput value={filters.search} placeholder={t("monitoring.configs.search")} className="w-full sm:w-64" inputClassName="pl-8" onChange={(search) => setFilters((f) => ({ ...f, search }))} />
            </div>
            <SectionCard title={t("monitoring.configs.title")} count={filteredConfigs.length} bodyClassName="p-0">
              {filteredConfigs.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-3 px-6 py-12 text-center"><SlidersHorizontal className="size-5 text-ink-4" aria-hidden="true" /><div className="text-body text-ink-3">{t("monitoring.configs.empty")}</div>{canEdit ? <Button size="sm" variant="primary" onClick={() => collector.openEditor(null)}><Plus className="ic" aria-hidden="true" />{t("monitoring.configs.add")}</Button> : null}</div>
              ) : (
                <div className="flex flex-col">
                  {filteredConfigs.map((item) => {
                    const scopeName = item.scope_id ? (targetNameMap.get(`${item.scope_kind}:${item.scope_id}`) ?? item.scope_id.slice(0, 8)) : null;
                    return <CollectorConfigRow key={item.id} item={item} pluginName={pluginLabel(item.plugin)} canEdit={canEdit} className="py-3.5" extraTags={item.scope_kind !== "workspace" && item.scope_id && scopeName ? <EntityLink kind={item.scope_kind as EntityKind} id={item.scope_id} name={`${t(`monitoring.target.${item.scope_kind}`)} · ${scopeName}`} variant="chip" /> : <Tag>{t(`monitoring.target.${item.scope_kind}`)}{scopeName ? ` · ${scopeName}` : ""}</Tag>} trailingMeta={<span className="hidden text-micro text-ink-4 sm:inline">{format.relative(item.updated_at)}</span>} onToggle={(c) => void collector.toggleEnabled(item, c)} onEdit={() => collector.openEditor(item)} onDelete={() => collector.setDeleting(item)} />;
                  })}
                </div>
              )}
            </SectionCard>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 desk:min-h-0 desk:flex-1 desk:grid-rows-1 desk:grid-cols-[320px_minmax(0,1fr)] animate-rise motion-reduce:animate-none">
            <SectionCard title={t("monitoring.tab.explorer")} count={filteredMetrics.length} className="desk:min-h-0" bodyClassName="flex min-h-0 flex-col gap-2.5 p-3">
              <SearchInput value={exp.search} placeholder={t("monitoring.explorer.search")} inputClassName="pl-8" onChange={(search) => setExp((p) => ({ ...p, search }))} />
              <Segmented size="sm" className="w-full flex-wrap" value={exp.kind} label={t("monitoring.config.scope")} options={i18nOptions(t, "monitoring.target", EXPLORER_KINDS)} onValueChange={(v) => { const kind = v as ExplorerKind; const match = kind === "all" ? [] : data.metrics.filter((m) => m.target_kind === kind); setExp((p) => ({ ...p, kind, targetId: "", metric: match.length > 0 && !match.some((m) => m.metric_name === p.metric) ? match[0]!.metric_name : p.metric })); }} />
              <div className="flex max-h-[440px] min-h-0 flex-col gap-1 overflow-y-auto pr-0.5 desk:max-h-none desk:flex-1">
                {filteredMetrics.length === 0 ? <div className="py-8 text-center text-small text-ink-4">{t("monitoring.explorer.empty")}</div> : filteredMetrics.map((m) => (
                  <button key={`${m.metric_name}:${m.target_kind}`} type="button" onClick={() => setExp((p) => ({ ...p, metric: m.metric_name }))} className={cn("flex flex-col gap-0.5 rounded-lg border px-2.5 py-2 text-left transition-all duration-150", m.metric_name === exp.metric ? "border-brand bg-brand/5 text-ink" : "border-transparent bg-transparent text-ink-2 hover:bg-surface-2")}>
                    <span className="truncate font-mono text-small font-medium">{m.metric_name}</span>
                    <div className="flex items-center justify-between gap-2 text-micro text-ink-4"><span>{m.plugin && m.plugin !== "kubernetes" ? pluginLabel(m.plugin) : t(`monitoring.target.${m.target_kind}`)}</span><span className="font-mono text-ink-3">{formatMetricValue(m.last_value, guessUnit(m.metric_name))}</span></div>
                  </button>
                ))}
              </div>
            </SectionCard>
            <div className="flex min-w-0 flex-col gap-4 desk:min-h-0 desk:overflow-y-auto desk:pr-1">
              <MetricChart className="flex-none" title={exp.metric || t("monitoring.explorer.selectMetric")} series={expQuery.data?.series ?? []} unit={guessUnit(exp.metric)} loading={expEnabled && expQuery.loading} height={240} action={<Segmented size="sm" value={exp.agg} label={t("monitoring.tab.explorer")} options={i18nOptions(t, "monitoring.explorer.agg", ["avg", "max", "min", "sum"])} onValueChange={(v) => setExp((p) => ({ ...p, agg: v as MonitoringAggMode }))} />} />
              <SectionCard title={t("monitoring.explorer.series")} count={expQuery.data?.series.length ?? 0} className={cn("desk:min-h-[200px]", (expQuery.data?.series.length ?? 0) > 0 && "desk:flex-1")} bodyClassName="flex min-h-0 flex-col p-0">
                {expEnabled && expQuery.loading ? <SpinnerBox size={18} className="py-6" />
                  : !expQuery.data || expQuery.data.series.length === 0 ? <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("monitoring.chart.empty")}</p>
                  : (
                    <div className="overflow-x-auto desk:min-h-0 desk:flex-1 desk:overflow-y-auto">
                      <SimpleTable headers={[t("monitoring.explorer.series"), t("monitoring.config.labels"), t("monitoring.explorer.latest")]}>
                        {expQuery.data.series.map((s) => (
                          <TableRow key={s.series_id}>
                            <TableCell className="font-mono text-small font-medium text-ink">{seriesDisplayName(s)}</TableCell>
                            <TableCell><div className="flex flex-wrap gap-1">{Object.entries(s.labels).slice(0, 5).map(([k, v]) => <Tag key={k} className="font-mono">{k}={v}</Tag>)}</div></TableCell>
                            <TableCell className="text-right font-mono text-small font-medium text-ink">{formatMetricValue(s.latest, guessUnit(s.metric_name))}</TableCell>
                          </TableRow>
                        ))}
                      </SimpleTable>
                    </div>
                  )}
              </SectionCard>
            </div>
          </div>
        )}

      <MonitoringConfigSheet open={collector.sheetOpen} plugins={data.plugins} editing={collector.editing} targets={targetCatalog} onClose={collector.closeEditor} onSaved={() => reload(true)} />
      <DeleteConfirmModal open={collector.deleting !== null} parent={t("monitoring.title")} title={t("monitoring.configs.deleteConfirm", { name: collector.deleting?.name ?? "" })} detail={collector.deleting ? pluginLabel(collector.deleting.plugin) : ""} onClose={() => collector.setDeleting(null)} onConfirm={() => void collector.confirmDelete()} />
    </PageScaffold>
  );
}
