import { AlertTriangle, Bot, CalendarClock, ChevronRight, Clock, Download, ExternalLink, Eye, Folder, Layers, Package, RefreshCw, Terminal, X } from "lucide-react";
import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { PageScaffold, PageToolbar } from "@/components/shell/AppShell";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { ResourceCard } from "@/components/stats/ResourceCard";
import { StatCards } from "@/components/stats/StatCards";
import { DataTable, StatsCard, type DataCol } from "@/components/stats/statsShared";
import { TokenStackChart } from "@/components/stats/TokenStackChart";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { Segmented } from "@/components/ui/segmented";
import { LoadingPanel, StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useStatsAgents, useStatsEnvironments, useStatsFilterOptions, useStatsOverview, useStatsQuotas, useStatsSeries } from "@/hooks/useStats";
import { agentWho } from "@/lib/agentIdentity";
import type { ClientConfig } from "@/lib/api";
import { TOOL_META } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { fetchStatsCsv, getStatsReleases, getStatsRuns, resolveStatsRange, saveBlob, statsCsvFilename, statsSearchParams, type ResolvedStatsRange, type StatsAttentionItem, type StatsBreakdown, type StatsCustomRange, type StatsFilters, type StatsRangePreset, type StatsReleaseRow, type StatsRunRow } from "@/lib/stats";
import { formatDuration, formatStatsCount } from "@/lib/statsFormat";
import { useStatsT, type StatsMessageKey } from "@/lib/statsMessages";
import { useFormat } from "@/lib/useFormat";

type DrilldownKind = "runs" | "releases";
type Opt = { id: string; name: string };
type DrillState = { rows: (StatsRunRow | StatsReleaseRow)[]; cursor: string | null; loading: boolean; more: boolean; failure: ApiFailure | null };
const EMPTY_DRILL: DrillState = { rows: [], cursor: null, loading: false, more: false, failure: null };
const GRID = "grid grid-cols-1 gap-4 desk:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]";
const SCOPE_KEYS = { all_apps: "stats.scope.allApps", authorized_apps: "stats.scope.authorizedApps", no_app_access: "stats.scope.noAccess" } as const;
const TOOLS: Opt[] = Object.entries(TOOL_META).map(([id, { name }]) => ({ id, name }));
const PRESETS = [["today", "stats.range.today"], ["7d", "stats.range.7d"], ["30d", "stats.range.30d"], ["custom", "stats.range.custom"]] as const;
const SEVERITY = { error: ["bg-err-bg text-err", X], warn: ["bg-warn-bg text-warn", AlertTriangle], info: ["bg-info-bg text-info", RefreshCw] } as const;
const ATTN_KEY: Record<string, StatsMessageKey> = { run_retried: "stats.attention.run_retried", run_failed: "stats.attention.run_failed", release_partial: "stats.attention.release_partial", release_failed: "stats.attention.release_failed" };
const STATE_KEYS = { queued: true, leased: true, running: true, waiting: true, succeeded: true, failed: true, unknown: true } as const;
const toNameMap = (list?: Opt[] | null) => new Map((list ?? []).map((e) => [e.id, e.name]));

/** Stats page displaying overview KPIs, token series, agent runs, attention items, resources, and quotas. */
export function StatsPage() {
  const { config } = useSession();
  const t = useStatsT();
  const { t: commonT, locale } = useI18n();
  const { toast } = useToast();
  const { timeZone, zoneLabel, dateTime } = useFormat();
  const [preset, setPreset] = useState<StatsRangePreset>("7d");
  const [custom, setCustom] = useState<StatsCustomRange | null>(null);
  const [filters, setFilters] = useState<StatsFilters>({});
  const [drilldown, setDrilldown] = useState<DrilldownKind | null>(null);
  const [exporting, setExporting] = useState(false);
  const range = useMemo(() => resolveStatsRange(preset, timeZone, new Date(), custom), [preset, timeZone, custom?.from, custom?.to]);
  const input = useMemo(() => ({ range, filters, timeZone }), [range, filters, timeZone]);
  const [ov, sr, ag, env, qt, opt] = [useStatsOverview(config, input), useStatsSeries(config, input, range.bucket), useStatsAgents(config, input), useStatsEnvironments(config, input), useStatsQuotas(config), useStatsFilterOptions(config)];
  const overview = ov.data, loading = ov.loading || sr.loading || ag.loading, failure = ov.failure ?? sr.failure ?? ag.failure ?? env.failure, placeholder = !failure;
  const chips = useMemo<[keyof StatsFilters, typeof Folder, StatsMessageKey, Opt[]][]>(() => [
    ["projectId", Folder, "stats.filter.project", opt.projects.data ?? []], ["agentId", Bot, "stats.filter.agent", opt.agents.data ?? []],
    ["tool", Terminal, "stats.filter.tool", TOOLS], ["appId", Package, "stats.filter.app", opt.apps.data ?? []], ["environmentId", Layers, "stats.filter.environment", opt.environments.data ?? []],
  ], [opt.projects.data, opt.agents.data, opt.apps.data, opt.environments.data]);
  const names = useMemo(() => ({ agent: toNameMap(opt.agents.data), app: toNameMap(opt.apps.data), environment: toNameMap(opt.environments.data) }), [opt.agents.data, opt.apps.data, opt.environments.data]);
  const exportCsv = useCallback(async (dataset: DrilldownKind) => {
    const workspaceId = config.workspaceId ?? "";
    if (!workspaceId || exporting) return;
    setExporting(true);
    try {
      const q = statsSearchParams(input);
      q.set("dataset", dataset);
      q.set("lang", locale);
      const res = await fetchStatsCsv(config, workspaceId, q);
      saveBlob(res.blob, statsCsvFilename(dataset, range));
      toast(res.truncated ? { message: t("stats.export.truncated", { rows: res.rows ?? 5000 }), tone: "error" } : { message: res.rows === null ? t("stats.export.doneUnknown") : t("stats.export.done", { rows: res.rows }) });
    } catch { toast({ message: t("stats.export.failed"), tone: "error" }); }
    finally { setExporting(false); }
  }, [config, exporting, input, locale, range, t, toast]);
  const slot = (ready: unknown, node: ReactNode, show = placeholder) =>
    ready ? node : show ? <div className="grid min-h-[240px] place-items-center rounded-lg border border-line bg-surface"><MosaicSpinner size={18} label={commonT("common.loading")} /></div> : null;

  return (
    <PageScaffold wide header={
      <PageToolbar
        filters={<>
          <span className="shrink-0" title={`${t("stats.timezone")} ${zoneLabel} · ${dateTime(range.from)} – ${dateTime(range.to)}`}>
            <StatsRangeSwitch preset={preset} custom={custom} onPresetChange={setPreset} onCustomChange={setCustom} />
          </span>
          <Tooltip>
            <TooltipTrigger asChild><Button size="icon" variant="ghost" className="shrink-0" aria-label={t("stats.scope")}><Eye className="ic" aria-hidden="true" /></Button></TooltipTrigger>
            <TooltipContent side="bottom"><span className="block">{t("stats.scope")}</span>{overview && <span className="mt-0.5 block opacity-75">{t(SCOPE_KEYS[overview.scope.delivery])}</span>}</TooltipContent>
          </Tooltip>
          {chips.map(([key, Icon, labelKey, opts]) => {
            const label = t(labelKey), val = filters[key], current = val ? opts.find((o) => o.id === val)?.name ?? val : t("stats.filter.all");
            return (
              <Menu key={key} trigger={({ open }) => (
                <button type="button" className={cn("inline-flex h-[30px] flex-none items-center gap-1.5 whitespace-nowrap rounded-pill border bg-surface px-3 text-mini text-ink-2 transition-colors duration-150", val ? "border-brand-400 text-ink" : "border-line", open ? "border-line-2 text-ink" : "hover:border-line-2 hover:text-ink")}>
                  <span className="text-ink-3 [&_svg]:h-3.5 [&_svg]:w-3.5"><Icon className="ic" /></span>{t("stats.filter.chip", { label, value: current })}
                </button>
              )}>
                {({ close }) => <>
                  <MenuLabel>{label}</MenuLabel>
                  <MenuItem active={!val} onSelect={() => { setFilters((f) => ({ ...f, [key]: undefined })); close(); }}>{t("stats.filter.all")}</MenuItem>
                  {opts.length > 0 && <MenuSeparator />}
                  <div className="max-h-[260px] overflow-y-auto">{opts.map((o) => <MenuItem key={o.id} active={val === o.id} onSelect={() => { setFilters((f) => ({ ...f, [key]: o.id })); close(); }}>{o.name}</MenuItem>)}</div>
                </>}
              </Menu>
            );
          })}
        </>}
        actions={<Button onClick={() => void exportCsv("runs")} disabled={exporting} aria-busy={exporting}><ExternalLink className="ic" aria-hidden="true" />{t("stats.export")}</Button>}
      />
    }>
      {failure && <ErrorNotice failure={failure} onRetry={ov.reload} className="mb-4" />}
      {!overview && placeholder ? <LoadingPanel label={commonT("common.loading")} className="min-h-[360px]" /> : (
        <div className={cn("flex flex-col gap-4 transition-opacity duration-200", loading && overview ? "opacity-60" : "opacity-100")} aria-busy={loading}>
          {overview && <StatCards overview={overview} />}
          <div className={GRID}>{slot(sr.data, <div className="self-start"><TokenStackChart series={sr.data!} /></div>)}{slot(ag.data, <AgentRuns breakdown={ag.data!} />)}</div>
          <div className={GRID}>{slot(overview, <AttentionCard items={overview!.attention} names={names} onDrilldown={setDrilldown} />)}{slot(overview, <div className="self-start"><ResourceCard overview={overview!} environments={env.data} /></div>)}</div>
          {slot(qt.data, <QuotaOverviewCard quotas={qt.data!} />, qt.loading && placeholder)}
        </div>
      )}
      <StatsDrilldownDialog open={drilldown !== null} kind={drilldown ?? "runs"} onKindChange={setDrilldown} onClose={() => setDrilldown(null)} config={config} input={input} noAppAccess={overview?.scope.delivery === "no_app_access"} exporting={exporting} onExport={exportCsv} />
    </PageScaffold>
  );
}

const AgentRuns = memo(function AgentRuns({ breakdown }: { breakdown: StatsBreakdown }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { rows, total: { no_reply: noReply, waiting } } = breakdown;
  const peak = rows.reduce((m, r) => Math.max(m, r.runs), 0);
  return (
    <StatsCard title={t("stats.agents.title")} titleClassName="whitespace-nowrap" subtitle={t("stats.agents.subtitle")} contentClassName="flex min-w-0 flex-1 flex-col">
      {rows.length === 0 ? <div className="grid min-h-[180px] flex-1 place-items-center text-body text-ink-3">{t("stats.agents.empty")}</div> : (
        <div className="flex flex-col">
          {rows.map((row) => {
            const name = row.name || (row.key === "unassigned" ? t("stats.agents.unassigned") : row.key);
            return (
              <div key={row.key} className="flex items-center gap-2 py-1.5 text-mini sm:gap-2.5">
                <EntityLink kind="agent" id={row.key} name={name} className="w-20 flex-none gap-1.5 font-medium text-ink sm:w-24 sm:gap-2"><AgentAvatar who={agentWho(row.key)} size={22} showRing={false} name={name} /><span className="truncate">{name}</span></EntityLink>
                <span className="relative h-3.5 flex-1"><i className="absolute inset-y-0 left-0 max-w-full rounded-r-[4px] bg-chart-1 motion-safe:animate-grow-w" style={{ width: `${peak > 0 ? Math.max(2, (row.runs / peak) * 100) : 0}%` }} /></span>
                <span className="w-12 flex-none text-right font-mono text-small text-ink-2 sm:w-16">{formatStatsCount(row.runs, locale)}</span>
              </div>
            );
          })}
        </div>
      )}
      <div className="my-3 h-px bg-line-soft" />
      <div className="flex flex-col gap-1.5 text-tiny text-ink-3">
        {noReply > 0 && <span>{t("stats.agents.noReply", { count: formatStatsCount(noReply, locale) })}</span>}
        {waiting > 0 && <span>{t("stats.agents.waiting", { count: formatStatsCount(waiting, locale) })}</span>}
      </div>
    </StatsCard>
  );
});

const AttentionCard = memo(function AttentionCard({ items, names, onDrilldown }: {
  items: StatsAttentionItem[]; names: { agent: Map<string, string>; app: Map<string, string>; environment: Map<string, string> }; onDrilldown: (kind: DrilldownKind) => void;
}) {
  const t = useStatsT();
  const { dateTime } = useFormat();
  const openItem = (it: StatsAttentionItem) => (it.resource_type === "run" ? it.topic_id && navigate(`topics/${it.topic_id}`) : it.app_id && navigate(`apps/${it.app_id}`));
  return (
    <StatsCard
      rawBody className="overflow-hidden" title={t("stats.attention.title")} titleClassName="whitespace-nowrap" subtitle={t("stats.attention.subtitle")}
      empty={items.length === 0 && t("stats.attention.empty")} emptyClassName="grid min-h-[160px] place-items-center text-body text-ink-3"
      headerExtra={<div className="ml-auto flex items-center gap-1"><Button size="sm" variant="ghost" onClick={() => onDrilldown("runs")}>{t("stats.drilldown.runs")}</Button><Button size="sm" variant="ghost" onClick={() => onDrilldown("releases")}>{t("stats.drilldown.releases")}</Button></div>}
    >
      <Table><TableBody>
        {items.map((item) => {
          const title = t(ATTN_KEY[item.kind] ?? ATTN_KEY[item.code] ?? "stats.attention.release_not_succeeded", { count: item.attempt_count ?? 0 });
          const detail = [item.agent_id && names.agent.get(item.agent_id), item.app_id && names.app.get(item.app_id), item.environment_id && names.environment.get(item.environment_id), dateTime(item.occurred_at)].filter(Boolean).join(" · ");
          const [badgeCls, Icon] = SEVERITY[item.severity === "error" ? "error" : item.severity === "warn" ? "warn" : "info"];
          return (
            <TableRow key={`${item.resource_type}:${item.resource_id}:${item.code}`} className="cursor-pointer" tabIndex={0} role="link" aria-label={`${title} ${detail}`} onClick={() => openItem(item)} onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openItem(item); } }}>
              <TableCell className="w-10 py-2.5 pr-0"><span className={cn("grid h-7 w-7 place-items-center rounded-pill", badgeCls)}><Icon className="ic h-4 w-4" aria-hidden="true" /></span></TableCell>
              <TableCell className="py-2.5"><div className="font-semibold text-ink">{title}</div><div className="text-small text-ink-3">{detail}</div></TableCell>
              <TableCell className="w-8 text-right text-ink-4"><ChevronRight className="ic ml-auto h-4 w-4" aria-hidden="true" /></TableCell>
            </TableRow>
          );
        })}
      </TableBody></Table>
    </StatsCard>
  );
});

function StatsRangeSwitch({ preset, custom, onPresetChange, onCustomChange }: {
  preset: StatsRangePreset; custom: StatsCustomRange | null; onPresetChange: (p: StatsRangePreset) => void; onCustomChange: (r: StatsCustomRange | null) => void;
}) {
  const t = useStatsT();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<StatsCustomRange | null>(custom);
  const fallback = useRef<StatsRangePreset>("7d");
  const invalid = Boolean(draft?.from && draft?.to && draft.to < draft.from);
  return (
    <Popover open={open} onOpenChange={(next) => { setOpen(next); if (!next) setDraft(custom); }}>
      <PopoverAnchor asChild>
        <div><Segmented value={preset} label={t("stats.title")} options={PRESETS.map(([value, key]) => ({ value, label: value === "custom" ? <span className="inline-flex items-center gap-1.5"><Clock className="ic h-3.5 w-3.5" aria-hidden="true" />{t(key)}</span> : t(key) }))} onValueChange={(next) => { if (next === "custom") { if (preset !== "custom") fallback.current = preset; setDraft(custom ?? draft); setOpen(true); } onPresetChange(next); }} /></div>
      </PopoverAnchor>
      <PopoverContent align="end" className="w-[min(304px,calc(100vw-16px))] p-3">
        <div className="mb-2.5 flex items-center gap-2 text-mini font-semibold text-ink"><CalendarClock className="ic h-3.5 w-3.5 text-ink-3" aria-hidden="true" />{t("stats.range.customTitle")}</div>
        <div className="flex flex-col gap-2.5">
          {(["from", "to"] as const).map((f) => (
            <label key={f} className="flex flex-col gap-1 text-tiny text-ink-3">
              {t(f === "from" ? "stats.range.from" : "stats.range.to")}
              <Input type="date" value={draft?.[f] ?? ""} onChange={(e) => setDraft((c) => ({ from: f === "from" ? e.target.value : c?.from ?? e.target.value, to: f === "to" ? e.target.value : c?.to ?? e.target.value }))} />
            </label>
          ))}
          {invalid && <div className="text-tiny text-err">{t("stats.range.invalid")}</div>}
        </div>
        <div className="mt-3 flex justify-end gap-2">
          <Button size="sm" onClick={() => { onPresetChange(fallback.current); setOpen(false); }}>{t("stats.range.cancel")}</Button>
          <Button size="sm" variant="primary" disabled={!draft?.from || !draft?.to || invalid} onClick={() => { if (!draft) return; onCustomChange(draft); onPresetChange("custom"); setOpen(false); }}>{t("stats.range.apply")}</Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function StatsDrilldownDialog({ open, kind, onKindChange, onClose, config, input, noAppAccess, exporting, onExport }: {
  open: boolean; kind: DrilldownKind; onKindChange: (k: DrilldownKind) => void; onClose: () => void;
  config: ClientConfig; input: { range: ResolvedStatsRange; filters: StatsFilters; timeZone: string };
  noAppAccess: boolean; exporting: boolean; onExport: (d: DrilldownKind) => Promise<void>;
}) {
  const { t } = useI18n();
  const { dateTime } = useFormat();
  const [st, setSt] = useState<DrillState>(EMPTY_DRILL);
  const moreLock = useRef(false);
  const [loadingVisible, moreVisible] = [useMinimumVisible(st.loading), useMinimumVisible(st.more, MIN_ACTION_MS)];
  const workspaceId = config.workspaceId ?? "", unavailable = kind === "releases" && noAppAccess;
  const params = useMemo(() => statsSearchParams(input), [input]);
  const fetchPage = useCallback(async (next?: string, signal?: AbortSignal) => {
    if (!workspaceId || (next && moreLock.current)) return;
    if (next) moreLock.current = true;
    setSt((s) => (next ? { ...s, more: true } : { ...s, loading: true, failure: null }));
    try {
      const page = await (kind === "runs" ? getStatsRuns : getStatsReleases)(config, workspaceId, params, { limit: 50, cursor: next }, signal);
      setSt((s) => ({ rows: next ? [...s.rows, ...page.items.filter((r) => !s.rows.some((c) => c.id === r.id))] : page.items, cursor: page.next_cursor ?? null, loading: false, more: false, failure: null }));
    } catch (e) { if (!signal?.aborted) setSt((s) => ({ ...s, loading: false, more: false, failure: e instanceof ApiFailure ? e : null })); }
    finally { if (next) moreLock.current = false; }
  }, [config, kind, params, workspaceId]);
  useEffect(() => {
    if (!open || unavailable) { setSt(EMPTY_DRILL); return; }
    const ctrl = new AbortController();
    void fetchPage(undefined, ctrl.signal);
    return () => ctrl.abort();
  }, [open, unavailable, fetchPage]);
  const createdCol = [t("stats.drilldown.created"), (r: StatsRunRow | StatsReleaseRow) => dateTime(r.created_at), "text-small text-ink-3"] as DataCol<StatsRunRow> & DataCol<StatsReleaseRow>;
  const runCols: DataCol<StatsRunRow>[] = [
    [t("stats.drilldown.topic"), (r) => <span className="block truncate text-body text-ink">{r.topic_title}</span>, "max-w-[280px]"],
    [t("stats.drilldown.agent"), (r) => <EntityLink kind="agent" id={r.agent_id} name={r.agent_name} />, "text-small text-ink-2"],
    [t("stats.drilldown.state"), (r) => <>{t(`run.state.${r.state in STATE_KEYS ? r.state : "unknown"}`)}{r.result_outcome === "no_reply" && <span className="ml-1 text-ink-4">· {t("run.step.noReply")}</span>}</>, (r) => cn("text-small", r.state === "failed" ? "text-err" : "text-ink-2")],
    [t("stats.drilldown.duration"), (r) => formatDuration(r.duration_ms), "text-right font-mono text-small text-ink-2", "text-right"], createdCol,
  ];
  const releaseCols: DataCol<StatsReleaseRow>[] = [
    [t("stats.drilldown.app"), (r) => r.app_name, "text-body text-ink"],
    [t("stats.drilldown.environment"), (r) => <EntityLink kind="environment" id={r.environment_id} name={r.environment_name} />, "text-small text-ink-2"],
    [t("stats.drilldown.intent"), (r) => t(`apps.release.intent.${r.intent}`), "text-small text-ink-2"],
    [t("stats.drilldown.state"), (r) => t(`apps.release.state.${r.state}`), (r) => cn("text-small", r.state === "failed" ? "text-err" : r.state === "partial" ? "text-warn" : "text-ink-2")], createdCol,
  ];
  const panel = unavailable ? (["permission", "stats.drilldown.noAccess"] as const) : loadingVisible && st.rows.length === 0 ? (["loading", "common.loading"] as const) : st.rows.length === 0 ? (["empty", "stats.drilldown.empty"] as const) : null;

  return (
    <Modal open={open} onClose={onClose} parent={t("nav.stats")} size="wide" title={t(kind === "runs" ? "stats.drilldown.runs" : "stats.drilldown.releases")} description={t("stats.drilldown.hint")}
      footer={<><Button size="sm" variant="ghost" onClick={() => void onExport(kind)} disabled={exporting || unavailable}><Download className="ic" aria-hidden="true" />{t("stats.drilldown.export")}</Button><Button size="sm" onClick={onClose}>{t("common.close")}</Button></>}>
      <div className="flex flex-col gap-3">
        <Tabs value={kind} onValueChange={(v) => onKindChange(v as DrilldownKind)}><TabsList aria-label={t("stats.drilldown.hint")}><TabsTrigger value="runs">{t("stats.drilldown.runs")}</TabsTrigger><TabsTrigger value="releases">{t("stats.drilldown.releases")}</TabsTrigger></TabsList></Tabs>
        {st.failure && <ErrorNotice failure={st.failure} onRetry={() => void fetchPage()} />}
        {panel ? <StatePanel kind={panel[0]} title={t(panel[1])} /> : kind === "runs"
          ? <DataTable bordered rows={st.rows as StatsRunRow[]} rowKey={(r) => r.id} columns={runCols} onRowClick={(r) => { onClose(); navigate(`topics/${r.topic_id}`); }} />
          : <DataTable bordered rows={st.rows as StatsReleaseRow[]} rowKey={(r) => r.id} columns={releaseCols} onRowClick={(r) => { onClose(); navigate(`apps/${r.app_id}/deploy`); }} />}
        {st.cursor && !unavailable && <AutoLoadMore hasMore loading={moreVisible} onLoadMore={() => void fetchPage(st.cursor!)} />}
      </div>
    </Modal>
  );
}
