import { Eye, ExternalLink } from "lucide-react";
import { useCallback, useMemo, useState } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { PageScaffold, PageToolbar } from "@/components/shell/AppShell";
import { AttentionCard, type AttentionNames } from "@/components/stats/AttentionCard";
import { AgentRuns } from "@/components/stats/AgentRuns";
import { ResourceCard } from "@/components/stats/ResourceCard";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { StatCards } from "@/components/stats/StatCards";
import { StatsFilterBar, StatsRangeSwitch, type FilterCatalog } from "@/components/stats/StatsToolbar";
import { StatsDrilldownDialog, type DrilldownKind } from "@/components/stats/StatsDrilldownDialog";
import { TokenStackChart } from "@/components/stats/TokenStackChart";
import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { LoadingPanel } from "@/components/ui/state-panel";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { useToast } from "@/components/ui/toast";
import {
  useStatsAgents,
  useStatsEnvironments,
  useStatsFilterOptions,
  useStatsOverview,
  useStatsQuotas,
  useStatsSeries,
} from "@/hooks/useStats";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { useStatsT } from "@/lib/statsMessages";
import {
  fetchStatsCsv,
  resolveStatsRange,
  saveBlob,
  statsCsvFilename,
  statsSearchParams,
  type StatsCustomRange,
  type StatsFilters,
  type StatsRangePreset,
} from "@/lib/stats";
import { cn } from "@/lib/cn";

/**
 * Stats page: overview, time series, groups and export are rendered as returned.
 *
 * Missing data shows "—" with its reason, never patched, re-aggregated or widened to private data.
 * Language only changes text and format; range, filter or zone changes refetch.
 */
export function StatsPage() {
  const session = useSession();
  const t = useStatsT();
  const { t: commonT, locale } = useI18n();
  const { toast } = useToast();
  const { timeZone, zoneLabel, dateTime } = useFormat();

  const [preset, setPreset] = useState<StatsRangePreset>("7d");
  const [custom, setCustom] = useState<StatsCustomRange | null>(null);
  const [filters, setFilters] = useState<StatsFilters>({});
  const [exporting, setExporting] = useState(false);
  const [drilldown, setDrilldown] = useState<DrilldownKind | null>(null);

  // The window is recomputed only when range or zone changes; `to` is the render-time now.
  const range = useMemo(
    () => resolveStatsRange(preset, timeZone, new Date(), custom),
    [preset, timeZone, custom?.from, custom?.to],
  );
  const input = useMemo(() => ({ range, filters, timeZone }), [range, filters, timeZone]);

  const overviewState = useStatsOverview(session.config, input);
  const seriesState = useStatsSeries(session.config, input, range.bucket);
  const agentsState = useStatsAgents(session.config, input);
  const environmentsState = useStatsEnvironments(session.config, input);
  const quotasState = useStatsQuotas(session.config);
  const options = useStatsFilterOptions(session.config);

  const overview = overviewState.data;
  const loading = overviewState.loading || seriesState.loading || agentsState.loading;
  const failure = overviewState.failure ?? seriesState.failure ?? agentsState.failure ?? environmentsState.failure;
  // With a failure and no data, skip the skeleton, which would otherwise look like loading.
  const placeholder = !failure;

  const catalog = useMemo<FilterCatalog>(
    () => ({
      projects: (options.projects.data ?? []).map((project) => ({ id: project.id, name: project.name })),
      agents: (options.agents.data ?? []).map((agent) => ({ id: agent.id, name: agent.name })),
      apps: (options.apps.data ?? []).map((app) => ({ id: app.id, name: app.name })),
      environments: (options.environments.data ?? []).map((environment) => ({ id: environment.id, name: environment.name })),
    }),
    [options.projects.data, options.agents.data, options.apps.data, options.environments.data],
  );

  const names = useMemo<AttentionNames>(
    () => ({
      agent: new Map(catalog.agents.map((entry) => [entry.id, entry.name])),
      app: new Map(catalog.apps.map((entry) => [entry.id, entry.name])),
      environment: new Map(catalog.environments.map((entry) => [entry.id, entry.name])),
    }),
    [catalog],
  );

  const rangeLabel = `${dateTime(range.from)} – ${dateTime(range.to)}`;

  const onExport = useCallback(async () => {
    if (exporting) return;
    setExporting(true);
    try {
      const params = statsSearchParams(input);
      params.set("dataset", "runs");
      params.set("lang", locale);
      const result = await fetchStatsCsv(session.config, session.config.workspaceId ?? "", params);
      saveBlob(result.blob, statsCsvFilename("runs", range));
      if (result.truncated) {
        toast({ message: t("stats.export.truncated", { rows: result.rows ?? 5000 }), tone: "error" });
      } else {
        toast({ message: result.rows === null ? t("stats.export.doneUnknown") : t("stats.export.done", { rows: result.rows }) });
      }
    } catch {
      toast({ message: t("stats.export.failed"), tone: "error" });
    } finally {
      setExporting(false);
    }
  }, [exporting, input, locale, range, session.config, t, toast]);

  return (
    <PageScaffold
      wide
      header={
        <PageToolbar
          filters={
            <div className="flex w-full min-w-0 flex-col gap-2 desk:flex-row desk:flex-wrap desk:items-center">
              <div className="strip-scroll flex min-w-0 items-center gap-2 overflow-x-auto overscroll-x-contain desk:overflow-visible">
                {/* Timezone and the resolved absolute range are shown on hover instead of as a separate caption. */}
                <span className="shrink-0" title={`${t("stats.timezone")} ${zoneLabel} · ${rangeLabel}`}>
                  <StatsRangeSwitch
                    preset={preset}
                    custom={custom}
                    onPresetChange={setPreset}
                    onCustomChange={setCustom}
                  />
                </span>
                {/* Scope is read-only: show it as an icon with the full text on hover instead of a pill. */}
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button size="icon" variant="ghost" aria-label={t("stats.scope")}>
                      <Eye className="ic" aria-hidden="true" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="bottom">
                    <span className="block">{t("stats.scope")}</span>
                    {overview ? (
                      <span className="mt-0.5 block opacity-75">{t(scopeKey(overview.scope.delivery))}</span>
                    ) : null}
                  </TooltipContent>
                </Tooltip>
              </div>
              <div className="strip-scroll flex min-w-0 items-center gap-2 overflow-x-auto overscroll-x-contain desk:flex-wrap desk:overflow-visible">
                <StatsFilterBar filters={filters} onFiltersChange={setFilters} catalog={catalog} />
              </div>
            </div>
          }
          actions={
            <Button onClick={() => void onExport()} disabled={exporting} aria-busy={exporting}>
              <ExternalLink className="ic" aria-hidden="true" />
              {t("stats.export")}
            </Button>
          }
        />
      }
    >

      {failure ? <ErrorNotice failure={failure} onRetry={overviewState.reload} className="mb-4" /> : null}

      {!overview && placeholder ? (
        <LoadingPanel label={commonT("common.loading")} className="min-h-[360px]" />
      ) : (
        <div className={cn("flex flex-col gap-4 transition-opacity duration-200", loading && overview ? "opacity-60" : "opacity-100")} aria-busy={loading}>
          {overview ? <StatCards overview={overview} /> : null}

          <div className="grid grid-cols-1 gap-4 desk:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            {seriesState.data ? (
              <div className="self-start">
                <TokenStackChart series={seriesState.data} />
              </div>
            ) : placeholder ? (
              <PanelLoading />
            ) : null}
            {agentsState.data ? <AgentRuns breakdown={agentsState.data} /> : placeholder ? <PanelLoading /> : null}
          </div>

          <div className="grid grid-cols-1 gap-4 desk:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            {overview ? (
              <AttentionCard items={overview.attention} names={names} onDrilldown={setDrilldown} />
            ) : placeholder ? (
              <PanelLoading />
            ) : null}
            {overview ? (
              <div className="self-start">
                <ResourceCard overview={overview} environments={environmentsState.data} />
              </div>
            ) : placeholder ? (
              <PanelLoading />
            ) : null}
          </div>

          {quotasState.data ? (
            <QuotaOverviewCard quotas={quotasState.data} />
          ) : quotasState.loading && placeholder ? (
            <PanelLoading />
          ) : null}
        </div>
      )}

      <StatsDrilldownDialog
        open={drilldown !== null}
        kind={drilldown ?? "runs"}
        onKindChange={setDrilldown}
        onClose={() => setDrilldown(null)}
        config={session.config}
        range={range}
        filters={filters}
        timeZone={timeZone}
        noAppAccess={overview?.scope.delivery === "no_app_access"}
      />
    </PageScaffold>
  );
}

function PanelLoading() {
  const { t } = useI18n();
  return (
    <div className="grid min-h-[240px] place-items-center rounded-lg border border-line bg-surface">
      <MosaicSpinner size={18} label={t("common.loading")} />
    </div>
  );
}

function scopeKey(delivery: "all_apps" | "authorized_apps" | "no_app_access") {
  if (delivery === "all_apps") return "stats.scope.allApps" as const;
  if (delivery === "authorized_apps") return "stats.scope.authorizedApps" as const;
  return "stats.scope.noAccess" as const;
}
