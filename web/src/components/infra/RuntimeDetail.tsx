import { useMemo, type ReactNode } from "react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { QuotaWindowGrid } from "@/components/quota/QuotaSummary";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Modal } from "@/components/ui/modal";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { StatusDot } from "@/components/ui/pill";
import { useStatsAgents, useStatsOverview, useStatsSeries } from "@/hooks/useStats";
import { TOOL_META, type Machine, type MachineTool } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { resolveStatsRange } from "@/lib/stats";
import { MISSING_VALUE, formatBucketAxis, formatBucketTitle, formatDuration, formatStatsPercent, formatTokenAmount, tokenChartData } from "@/lib/statsFormat";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

export const runtimeTone = (tool: MachineTool): "ok" | "warn" | "err" =>
  !tool.installed ? "err" : tool.version_supported === false || tool.authenticated === false ? "warn" : "ok";

export const runtimeStatusKey = (tool: MachineTool): string =>
  !tool.installed ? "infra.machine.tool.notInstalled"
    : tool.version_supported === false ? "infra.machine.tool.versionUnsupported"
      : tool.authenticated === false ? "infra.machine.tool.notAuthenticated" : "infra.machine.tool.available";

const SectionHead = ({ title, meta, mono }: { title: string; meta?: string; mono?: boolean }) => (
  <div className="flex items-baseline justify-between gap-2">
    <h3 className="text-tiny font-semibold text-ink">{title}</h3>
    {meta ? <span className={cn("text-micro text-ink-4", mono && "font-mono")}>{meta}</span> : null}
  </div>
);

function BarChartCard({ title, meta, loading, items, emptyLabel, legend }: {
  title: string; meta?: string; loading: boolean; emptyLabel: string; legend?: ReactNode;
  items: { key: string; title: string; axis: string; bar: ReactNode }[];
}) {
  const { t } = useI18n();
  return (
    <div className="rounded-[10px] border border-line bg-surface px-3 py-2.5">
      <div className="flex items-baseline justify-between"><span className="text-micro font-semibold text-ink-2">{title}</span>{meta ? <span className="text-[10px] text-ink-4">{meta}</span> : null}</div>
      <div className="mt-2">
        {loading ? <div className="grid h-[68px] place-items-center"><MosaicSpinner size={18} label={t("common.loading")} /></div>
          : items.length === 0 ? <div className="grid h-[68px] place-items-center text-micro text-ink-4">{emptyLabel}</div>
            : <><div className="flex gap-1.5" role="img" aria-label={title}>{items.map((it) => (
                <div key={it.key} className="flex min-w-0 flex-1 flex-col items-center gap-1" title={it.title}>
                  <div className="flex h-[52px] w-full items-end justify-center">{it.bar}</div>
                  <span className="text-[10px] leading-none text-ink-4">{it.axis}</span>
                </div>
              ))}</div>{legend}</>}
      </div>
    </div>
  );
}

/** Detail dialog for an execution runtime showing health, quota, 7-day workspace stats, and capabilities. */
export function RuntimeDetailDialog({ machine, tool, onClose }: { machine: Machine; tool: MachineTool; onClose: () => void }) {
  const { t, locale } = useI18n(), session = useSession(), format = useFormat();
  const meta = TOOL_META[tool.tool], tone = runtimeTone(tool);

  const range = useMemo(() => resolveStatsRange("7d", format.timeZone, new Date()), [format.timeZone]);
  const statsInput = useMemo(() => ({ range, filters: { tool: tool.tool }, timeZone: format.timeZone }), [range, format.timeZone, tool.tool]);
  const overviewState = useStatsOverview(session.config, statsInput);
  const seriesState = useStatsSeries(session.config, statsInput, "day");
  const agentsState = useStatsAgents(session.config, statsInput);

  const runs = overviewState.data?.runs, prevPct = overviewState.data?.previous?.runs_total_percent ?? null;
  const buckets = seriesState.data?.buckets ?? [];
  const tokens = useMemo(() => tokenChartData(buckets), [buckets]);
  const runPeak = Math.max(1, ...buckets.map((b) => b.runs));
  const tokPeak = Math.max(1, ...tokens.map((b) => (b.cacheRead ?? 0) + (b.otherInput ?? 0) + (b.output ?? 0)));
  const capabilities = tool.capabilities ?? [], supported = capabilities.filter((c) => c.status === "supported").length;
  const agentRows = agentsState.data?.rows ?? [];
  const prevDetail = prevPct !== null ? t("infra.machine.tool.statsPrevious", { value: `${prevPct > 0 ? "+" : ""}${formatStatsPercent(prevPct, locale)}` }) : undefined;

  const tiles = [
    [t("infra.machine.tool.statsRuns"), runs ? format.number(runs.total) : MISSING_VALUE, runs ? t("infra.machine.tool.statsRunsDetail", { succeeded: format.number(runs.succeeded), failed: format.number(runs.failed), inFlight: format.number(runs.in_flight) }) : undefined],
    [t("infra.machine.tool.statsSuccess"), formatStatsPercent(runs?.success_rate ?? null, locale), runs && runs.terminal > 0 ? t("infra.machine.tool.statsTerminal", { count: format.number(runs.terminal) }) : undefined],
    [t("infra.machine.tool.statsLatency"), formatDuration(runs?.run_ms.ms ?? null), runs && runs.wait_ms.ms !== null ? t("infra.machine.tool.statsWait", { value: formatDuration(runs.wait_ms.ms) }) : undefined],
    [t("infra.machine.tool.statsTokens"), formatTokenAmount(runs?.tokens.total ?? null, locale), runs ? t("infra.machine.tool.statsCacheDetail", { value: formatTokenAmount(runs.tokens.cache_read, locale) }) : undefined],
  ] as const;
  const tokenBreakdown = [
    ["statsInputTotal", runs?.tokens.input_including_cache ?? null], ["statsOutput", runs?.tokens.output ?? null],
    ["statsCacheRead", runs?.tokens.cache_read ?? null], ["statsCacheCreate", runs?.tokens.cache_creation ?? null],
  ] as const;

  return (
    <Modal open onClose={onClose} parent={t("infra.title")} title={meta.name} description={machine.name} size="wide"
      lead={<span className={cn("runtime-tile runtime-tile-lg", tone !== "ok" && tone)}><RuntimeLogo tool={tool.tool} className="h-[22px] w-[22px]" /></span>}
      footer={<Button onClick={onClose}>{t("common.close")}</Button>}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="flex items-center gap-1.5 text-mini font-semibold text-ink"><StatusDot tone={tone} />{t(runtimeStatusKey(tool))}</span>
        {tool.version ? <span className="font-mono text-micro text-ink-3">{tool.version}</span> : null}
        {tool.authenticated === true ? <span className="text-micro text-ink-4">{t("infra.machine.tool.authenticated")}</span> : null}
        {tool.reason && locale === "zh-CN" ? <p className="w-full text-micro text-ink-3">{tool.reason}</p> : null}
      </div>

      {tool.quota ? <section className="flex flex-col gap-2"><SectionHead title={t("quota.sectionTitle")} meta={tool.quota.plan} mono /><QuotaWindowGrid quota={tool.quota} /></section> : null}

      <section>
        <SectionHead title={t("infra.machine.tool.stats")} meta={t("infra.machine.tool.statsScope")} />
        <div className="mt-2.5 grid grid-cols-2 gap-2.5 desk:grid-cols-4">
          {tiles.map(([label, value, detail]) => (
            <div key={label} className="rounded-[10px] border border-line bg-surface px-3 py-2.5">
              <div className="text-micro text-ink-3">{label}</div>
              <div className="mt-1 text-lead font-semibold tabular-nums text-ink">{overviewState.loading ? <MosaicSpinner size={14} /> : value}</div>
              {detail ? <div className="mt-0.5 truncate text-micro text-ink-4">{detail}</div> : null}
            </div>
          ))}
        </div>
        <div className="mt-3 grid gap-3 desk:grid-cols-2">
          <BarChartCard title={t("infra.machine.tool.statsActivity")} meta={prevDetail} loading={seriesState.loading} emptyLabel={t("infra.machine.tool.statsNoRuns")}
            items={buckets.map((b) => ({
              key: b.start, title: `${formatBucketTitle(b.start, locale, format.timeZone)} · ${t("infra.machine.tool.statsRunsUnit", { count: b.runs })}`,
              axis: formatBucketAxis(b.start, locale, format.timeZone, seriesState.data?.bucket === "hour"),
              bar: <span className="w-full max-w-[26px] rounded-t-[3px] bg-brand" style={{ height: `${Math.max(b.runs > 0 ? 6 : 0, (b.runs / runPeak) * 100)}%` }} />,
            }))} />
          <BarChartCard title={t("infra.machine.tool.statsUsage")} meta={runs && runs.tokens.completeness !== "complete" ? t("infra.machine.tool.statsPartial") : undefined}
            loading={seriesState.loading} emptyLabel={t("infra.machine.tool.statsNoUsage")}
            legend={<div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-ink-3">{([["var(--chart-1)", "statsCacheRead"], ["var(--chart-2)", "statsInput"], ["var(--chart-3)", "statsOutput"]] as const).map(([c, k]) => <span key={k} className="inline-flex items-center gap-1"><i className="h-2 w-2 rounded-[2px]" style={{ background: c }} />{t(`infra.machine.tool.${k}`)}</span>)}</div>}
            items={tokens.map((b) => {
              const total = (b.cacheRead ?? 0) + (b.otherInput ?? 0) + (b.output ?? 0);
              return {
                key: b.start, title: `${formatBucketTitle(b.start, locale, format.timeZone)} · ${b.missing ? MISSING_VALUE : formatTokenAmount(b.total, locale)}`,
                axis: formatBucketAxis(b.start, locale, format.timeZone, false),
                bar: b.missing || total === 0 ? <span className="h-[2px] w-full max-w-[26px] rounded-full bg-line-2" /> : (
                  <span className="flex w-full max-w-[26px] flex-col-reverse overflow-hidden rounded-t-[3px]" style={{ height: `${Math.max(6, (total / tokPeak) * 100)}%` }}>
                    {([[b.cacheRead ?? 0, "var(--chart-1)"], [b.otherInput ?? 0, "var(--chart-2)"], [b.output ?? 0, "var(--chart-3)"]] as const).map(([v, bg]) => <i key={bg} className="w-full" style={{ height: `${(v / total) * 100}%`, background: bg }} />)}
                  </span>
                ),
              };
            })} />
        </div>
        <div className="mt-2.5 grid grid-cols-2 gap-x-4 gap-y-1 rounded-[10px] border border-line-soft bg-surface-2 px-3 py-2 desk:grid-cols-4">
          {tokenBreakdown.map(([k, val]) => (
            <div key={k} className="flex items-baseline justify-between gap-2 text-micro"><span className="text-ink-3">{t(`infra.machine.tool.${k}`)}</span><span className="font-mono tabular-nums text-ink-2">{formatTokenAmount(val, locale)}</span></div>
          ))}
        </div>
        <div className="mt-3">
          <div className="flex items-baseline justify-between"><span className="text-micro font-semibold text-ink-2">{t("infra.machine.tool.statsByAgent")}</span>{agentsState.data ? <span className="text-[10px] text-ink-4">{t("infra.machine.tool.statsAgentCount", { count: format.number(agentRows.length) })}</span> : null}</div>
          {agentsState.loading ? <div className="mt-1.5 flex items-center gap-2 text-micro text-ink-4"><MosaicSpinner size={12} />{t("common.loading")}</div>
            : agentRows.length === 0 ? <p className="mt-1 text-micro text-ink-4">{t("infra.machine.tool.statsNoRuns")}</p> : (
              <div className="mt-1 flex flex-col gap-1.5 sm:gap-0.5">
                <div className="hidden items-center gap-3 pb-0.5 text-[10px] text-ink-4 sm:flex"><span className="min-w-0 flex-1" /><span className="w-16 text-right">{t("infra.machine.tool.statsRuns")}</span><span className="w-14 text-right">{t("infra.machine.tool.statsSuccess")}</span><span className="w-16 text-right">{t("infra.machine.tool.statsTokens")}</span></div>
                {agentRows.slice(0, 4).map((r) => (
                  <div key={r.key} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-micro sm:flex-nowrap">
                    <EntityLink kind="agent" id={r.key} name={r.name || t("infra.machine.tool.statsUnknownAgent")} className="min-w-0 flex-1 basis-full truncate font-medium text-ink-2 sm:basis-auto sm:font-normal" />
                    <span className="tabular-nums text-ink-3 sm:w-16 sm:text-right">{t("infra.machine.tool.statsRunsUnit", { count: format.number(r.runs) })}</span>
                    <span className="tabular-nums text-ink-3 sm:w-14 sm:text-right">{formatStatsPercent(r.success_rate, locale)}</span>
                    <span className="ml-auto font-mono tabular-nums text-ink-4 sm:ml-0 sm:w-16 sm:text-right">{formatTokenAmount(r.tokens.total, locale)}</span>
                  </div>
                ))}
              </div>
            )}
        </div>
        {overviewState.failure || seriesState.failure ? <p className="mt-2 text-micro text-ink-4">{t("infra.machine.tool.statsUnavailable")}</p> : null}
      </section>

      <section>
        <SectionHead title={t("infra.machine.tool.capability")} meta={capabilities.length > 0 ? t("infra.machine.tool.capabilitySummary", { supported, total: capabilities.length }) : undefined} />
        <div className="mt-2 flex flex-wrap gap-1.5">
          {capabilities.length === 0 ? <span className="text-micro text-ink-4">{t("infra.machine.tool.capabilityEmpty")}</span> : capabilities.map((c) => (
            <span key={c.name} className="inline-flex items-center gap-1.5 rounded-md bg-surface-2 px-2 py-[3px] text-micro text-ink-2">
              <StatusDot tone={c.status === "supported" ? "ok" : "err"} /><span className="font-mono">{c.name}</span>
              {c.status !== "supported" ? <span className="text-ink-4">{t("agent.capability.unsupported")}</span> : null}
            </span>
          ))}
        </div>
      </section>
    </Modal>
  );
}
