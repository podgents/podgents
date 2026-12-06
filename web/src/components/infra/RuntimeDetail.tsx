import { useMemo } from "react";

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
import type { Locale } from "@/lib/messages";
import { useSession } from "@/lib/session";
import { resolveStatsRange, type StatsSeries, type StatsTokens } from "@/lib/stats";
import {
  MISSING_VALUE,
  formatBucketAxis,
  formatBucketTitle,
  formatDuration,
  formatStatsPercent,
  formatTokenAmount,
  tokenChartData,
} from "@/lib/statsFormat";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

/**
 * Execution tool in the machine list: one branded icon per tool, click for details.
 *
 * The icon only says which runtime the machine has; status is shown by background and
 * border color (available / unconfirmed / unavailable), so versions and long capability
 * lists no longer fill table rows. The detail dialog shows this tool's run facts plus the
 * space's last 7 days of stats: runs, success rate, duration, tokens, daily activity and
 * per-agent breakdown, all from `stats/*` with the `tool` filter, aggregated server-side.
 */

/** Icon background tone: neutral when usable, amber/red for below-min, unauthenticated, or uninstalled. */
export function runtimeTone(tool: MachineTool): "ok" | "warn" | "err" {
  if (!tool.installed) return "err";
  if (tool.version_supported === false) return "warn";
  if (tool.authenticated === false) return "warn";
  return "ok";
}

export function runtimeStatusKey(tool: MachineTool): string {
  if (!tool.installed) return "infra.machine.tool.notInstalled";
  if (tool.version_supported === false) return "infra.machine.tool.versionUnsupported";
  if (tool.authenticated === false) return "infra.machine.tool.notAuthenticated";
  return "infra.machine.tool.available";
}

function StatTile({
  label,
  value,
  detail,
  loading,
}: {
  label: string;
  value: string;
  detail?: string;
  loading: boolean;
}) {
  return (
    <div className="rounded-[10px] border border-line bg-surface px-3 py-2.5">
      <div className="text-micro text-ink-3">{label}</div>
      <div className="mt-1 text-lead font-semibold tabular-nums text-ink">
        {loading ? <MosaicSpinner size={14} /> : value}
      </div>
      {detail ? <div className="mt-0.5 truncate text-micro text-ink-4">{detail}</div> : null}
    </div>
  );
}

/** Runs over the last 7 days: thin bars, hover shows the date and count. */
function RunBars({ series, loading }: { series: StatsSeries | null; loading: boolean }) {
  const { t, locale } = useI18n();
  const { timeZone } = useFormat();
  const buckets = series?.buckets ?? [];
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.runs));

  if (loading)
    return (
      <div className="grid h-[68px] place-items-center">
        <MosaicSpinner size={18} label={t("common.loading")} />
      </div>
    );
  if (buckets.length === 0) return <div className="grid h-[68px] place-items-center text-micro text-ink-4">{t("infra.machine.tool.statsNoRuns")}</div>;

  return (
    <div className="flex gap-1.5" role="img" aria-label={t("infra.machine.tool.statsActivity")}>
      {buckets.map((bucket) => (
        <div
          key={bucket.start}
          className="flex min-w-0 flex-1 flex-col items-center gap-1"
          title={`${formatBucketTitle(bucket.start, locale, timeZone)} · ${t("infra.machine.tool.statsRunsUnit", { count: bucket.runs })}`}
        >
          <div className="flex h-[52px] w-full items-end justify-center">
            <span
              className="w-full max-w-[26px] rounded-t-[3px] bg-brand"
              style={{ height: `${Math.max(bucket.runs > 0 ? 6 : 0, (bucket.runs / peak) * 100)}%` }}
            />
          </div>
          <span className="text-[10px] leading-none text-ink-4">
            {formatBucketAxis(bucket.start, locale, timeZone, series?.bucket === "hour")}
          </span>
        </div>
      ))}
    </div>
  );
}

/** Tokens over the last 7 days: cache read / other input / output stacked; missing buckets are not drawn as 0. */
function TokenBars({ series, loading }: { series: StatsSeries | null; loading: boolean }) {
  const { t, locale } = useI18n();
  const { timeZone } = useFormat();
  const data = useMemo(() => tokenChartData(series?.buckets ?? []), [series?.buckets]);
  const peak = Math.max(1, ...data.map((bucket) => (bucket.cacheRead ?? 0) + (bucket.otherInput ?? 0) + (bucket.output ?? 0)));

  if (loading)
    return (
      <div className="grid h-[68px] place-items-center">
        <MosaicSpinner size={18} label={t("common.loading")} />
      </div>
    );
  if (data.length === 0) return <div className="grid h-[68px] place-items-center text-micro text-ink-4">{t("infra.machine.tool.statsNoUsage")}</div>;

  return (
    <div>
      <div className="flex gap-1.5" role="img" aria-label={t("infra.machine.tool.statsUsage")}>
        {data.map((bucket) => {
          const total = (bucket.cacheRead ?? 0) + (bucket.otherInput ?? 0) + (bucket.output ?? 0);
          return (
            <div
              key={bucket.start}
              className="flex min-w-0 flex-1 flex-col items-center gap-1"
              title={`${formatBucketTitle(bucket.start, locale, timeZone)} · ${bucket.missing ? MISSING_VALUE : formatTokenAmount(bucket.total, locale)}`}
            >
              <div className="flex h-[52px] w-full items-end justify-center">
                {bucket.missing || total === 0 ? (
                  <span className="h-[2px] w-full max-w-[26px] rounded-full bg-line-2" />
                ) : (
                  <span
                    className="flex w-full max-w-[26px] flex-col-reverse overflow-hidden rounded-t-[3px]"
                    style={{ height: `${Math.max(6, (total / peak) * 100)}%` }}
                  >
                    <i className="w-full" style={{ height: `${((bucket.cacheRead ?? 0) / total) * 100}%`, background: "var(--chart-1)" }} />
                    <i className="w-full" style={{ height: `${((bucket.otherInput ?? 0) / total) * 100}%`, background: "var(--chart-2)" }} />
                    <i className="w-full" style={{ height: `${((bucket.output ?? 0) / total) * 100}%`, background: "var(--chart-3)" }} />
                  </span>
                )}
              </div>
              <span className="text-[10px] leading-none text-ink-4">
                {formatBucketAxis(bucket.start, locale, timeZone, false)}
              </span>
            </div>
          );
        })}
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-ink-3">
        {[
          { color: "var(--chart-1)", label: t("infra.machine.tool.statsCacheRead") },
          { color: "var(--chart-2)", label: t("infra.machine.tool.statsInput") },
          { color: "var(--chart-3)", label: t("infra.machine.tool.statsOutput") },
        ].map((entry) => (
          <span key={entry.label} className="inline-flex items-center gap-1">
            <i className="h-2 w-2 rounded-[2px]" style={{ background: entry.color }} />
            {entry.label}
          </span>
        ))}
      </div>
    </div>
  );
}

function tokenDetail(tokens: StatsTokens | undefined, locale: Locale): Array<{ labelKey: string; value: string }> {
  return [
    { labelKey: "infra.machine.tool.statsInputTotal", value: formatTokenAmount(tokens?.input_including_cache ?? null, locale) },
    { labelKey: "infra.machine.tool.statsOutput", value: formatTokenAmount(tokens?.output ?? null, locale) },
    { labelKey: "infra.machine.tool.statsCacheRead", value: formatTokenAmount(tokens?.cache_read ?? null, locale) },
    { labelKey: "infra.machine.tool.statsCacheCreate", value: formatTokenAmount(tokens?.cache_creation ?? null, locale) },
  ];
}

/** Detail dialog for one execution tool: status and capabilities plus the space's last-7-day runs, tokens, activity and per-agent breakdown. */
export function RuntimeDetailDialog({
  machine,
  tool,
  onClose,
}: {
  machine: Machine;
  tool: MachineTool;
  onClose: () => void;
}) {
  const { t, locale } = useI18n();
  const session = useSession();
  const format = useFormat();
  const meta = TOOL_META[tool.tool];
  const tone = runtimeTone(tool);

  // Range is computed from "now" on render; the key holds only absolute instants, so no refetch within the same minute.
  const range = useMemo(() => resolveStatsRange("7d", format.timeZone, new Date()), [format.timeZone]);
  const statsInput = useMemo(() => ({ range, filters: { tool: tool.tool }, timeZone: format.timeZone }), [range, format.timeZone, tool.tool]);
  const overviewState = useStatsOverview(session.config, statsInput);
  const seriesState = useStatsSeries(session.config, statsInput, "day");
  const agentsState = useStatsAgents(session.config, statsInput);

  const overview = overviewState.data;
  const runs = overview?.runs;
  const loading = overviewState.loading;
  const capabilities = tool.capabilities ?? [];
  const supported = capabilities.filter((capability) => capability.status === "supported").length;
  const tokenMissing = runs ? runs.tokens.completeness !== "complete" : false;
  const previous = overview?.previous;
  const agentRows = agentsState.data?.rows ?? [];

  const previousDetail =
    previous && previous.runs_total_percent !== null
      ? t("infra.machine.tool.statsPrevious", { value: `${previous.runs_total_percent > 0 ? "+" : ""}${formatStatsPercent(previous.runs_total_percent, locale)}` })
      : undefined;

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("infra.title")}
      title={meta.name}
      description={machine.name}
      size="wide"
      lead={
        <span className={cn("runtime-tile runtime-tile-lg", tone !== "ok" && tone)}>
          <RuntimeLogo tool={tool.tool} className="h-[22px] w-[22px]" />
        </span>
      }
      footer={<Button onClick={onClose}>{t("common.close")}</Button>}
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="flex items-center gap-1.5 text-mini font-semibold text-ink">
          <StatusDot tone={tone === "ok" ? "ok" : tone === "warn" ? "warn" : "err"} />
          {t(runtimeStatusKey(tool))}
        </span>
        {tool.version ? <span className="font-mono text-micro text-ink-3">{tool.version}</span> : null}
        {tool.authenticated === true ? <span className="text-micro text-ink-4">{t("infra.machine.tool.authenticated")}</span> : null}
        {tool.reason && locale === "zh-CN" ? <p className="w-full text-micro text-ink-3">{tool.reason}</p> : null}
      </div>

      {tool.quota ? (
        <section>
          <div className="mb-2 flex items-baseline justify-between gap-2">
            <h3 className="text-tiny font-semibold text-ink">{t("quota.sectionTitle")}</h3>
            {tool.quota.plan ? (
              <span className="font-mono text-micro text-ink-4">{tool.quota.plan}</span>
            ) : null}
          </div>
          <QuotaWindowGrid quota={tool.quota} />
        </section>
      ) : null}

      <section>
        <div className="flex items-baseline justify-between gap-2">
          <h3 className="text-tiny font-semibold text-ink">{t("infra.machine.tool.stats")}</h3>
          <span className="text-micro text-ink-4">{t("infra.machine.tool.statsScope")}</span>
        </div>

        <div className="mt-2.5 grid grid-cols-2 gap-2.5 desk:grid-cols-4">
          <StatTile
            label={t("infra.machine.tool.statsRuns")}
            value={runs ? format.number(runs.total) : MISSING_VALUE}
            detail={
              runs
                ? t("infra.machine.tool.statsRunsDetail", { succeeded: format.number(runs.succeeded), failed: format.number(runs.failed), inFlight: format.number(runs.in_flight) })
                : undefined
            }
            loading={loading}
          />
          <StatTile
            label={t("infra.machine.tool.statsSuccess")}
            value={formatStatsPercent(runs?.success_rate ?? null, locale)}
            detail={runs && runs.terminal > 0 ? t("infra.machine.tool.statsTerminal", { count: format.number(runs.terminal) }) : undefined}
            loading={loading}
          />
          <StatTile
            label={t("infra.machine.tool.statsLatency")}
            value={formatDuration(runs?.run_ms.ms ?? null)}
            detail={runs && runs.wait_ms.ms !== null ? t("infra.machine.tool.statsWait", { value: formatDuration(runs.wait_ms.ms) }) : undefined}
            loading={loading}
          />
          <StatTile
            label={t("infra.machine.tool.statsTokens")}
            value={formatTokenAmount(runs?.tokens.total ?? null, locale)}
            detail={runs ? t("infra.machine.tool.statsCacheDetail", { value: formatTokenAmount(runs.tokens.cache_read, locale) }) : undefined}
            loading={loading}
          />
        </div>

        <div className="mt-3 grid gap-3 desk:grid-cols-2">
          <div className="rounded-[10px] border border-line bg-surface px-3 py-2.5">
            <div className="flex items-baseline justify-between">
              <span className="text-micro font-semibold text-ink-2">{t("infra.machine.tool.statsActivity")}</span>
              {previousDetail ? <span className="text-[10px] text-ink-4">{previousDetail}</span> : null}
            </div>
            <div className="mt-2">
              <RunBars series={seriesState.data} loading={seriesState.loading} />
            </div>
          </div>
          <div className="rounded-[10px] border border-line bg-surface px-3 py-2.5">
            <div className="flex items-baseline justify-between">
              <span className="text-micro font-semibold text-ink-2">{t("infra.machine.tool.statsUsage")}</span>
              {tokenMissing ? <span className="text-[10px] text-ink-4">{t("infra.machine.tool.statsPartial")}</span> : null}
            </div>
            <div className="mt-2">
              <TokenBars series={seriesState.data} loading={seriesState.loading} />
            </div>
          </div>
        </div>

        <div className="mt-2.5 grid grid-cols-2 gap-x-4 gap-y-1 rounded-[10px] border border-line-soft bg-surface-2 px-3 py-2 desk:grid-cols-4">
          {tokenDetail(runs?.tokens, locale).map((entry) => (
            <div key={entry.labelKey} className="flex items-baseline justify-between gap-2 text-micro">
              <span className="text-ink-3">{t(entry.labelKey)}</span>
              <span className="font-mono tabular-nums text-ink-2">{entry.value}</span>
            </div>
          ))}
        </div>

        <div className="mt-3">
          <div className="flex items-baseline justify-between">
            <span className="text-micro font-semibold text-ink-2">{t("infra.machine.tool.statsByAgent")}</span>
            {agentsState.data ? <span className="text-[10px] text-ink-4">{t("infra.machine.tool.statsAgentCount", { count: format.number(agentRows.length) })}</span> : null}
          </div>
          {agentsState.loading ? (
            <div className="mt-1.5 flex items-center gap-2 text-micro text-ink-4">
              <MosaicSpinner size={12} />
              {t("common.loading")}
            </div>
          ) : agentRows.length === 0 ? (
            <p className="mt-1 text-micro text-ink-4">{t("infra.machine.tool.statsNoRuns")}</p>
          ) : (
            <div className="mt-1 flex flex-col gap-1.5 sm:gap-0.5">
              <div className="hidden items-center gap-3 pb-0.5 text-[10px] text-ink-4 sm:flex">
                <span className="min-w-0 flex-1" />
                <span className="w-16 text-right">{t("infra.machine.tool.statsRuns")}</span>
                <span className="w-14 text-right">{t("infra.machine.tool.statsSuccess")}</span>
                <span className="w-16 text-right">{t("infra.machine.tool.statsTokens")}</span>
              </div>
              {agentRows.slice(0, 4).map((row) => (
                <div key={row.key} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-micro sm:flex-nowrap">
                  <EntityLink
                    kind="agent"
                    id={row.key}
                    name={row.name || t("infra.machine.tool.statsUnknownAgent")}
                    className="min-w-0 flex-1 basis-full truncate font-medium text-ink-2 sm:basis-auto sm:font-normal"
                  />
                  <span className="tabular-nums text-ink-3 sm:w-16 sm:text-right">
                    {t("infra.machine.tool.statsRunsUnit", { count: format.number(row.runs) })}
                  </span>
                  <span className="tabular-nums text-ink-3 sm:w-14 sm:text-right">{formatStatsPercent(row.success_rate, locale)}</span>
                  <span className="ml-auto font-mono tabular-nums text-ink-4 sm:ml-0 sm:w-16 sm:text-right">{formatTokenAmount(row.tokens.total, locale)}</span>
                </div>
              ))}
            </div>
          )}
        </div>

        {overviewState.failure || seriesState.failure ? (
          <p className="mt-2 text-micro text-ink-4">{t("infra.machine.tool.statsUnavailable")}</p>
        ) : null}
      </section>

      <section>
        <div className="flex items-baseline justify-between gap-2">
          <h3 className="text-tiny font-semibold text-ink">{t("infra.machine.tool.capability")}</h3>
          {capabilities.length > 0 ? (
            <span className="text-micro text-ink-4">
              {t("infra.machine.tool.capabilitySummary", { supported, total: capabilities.length })}
            </span>
          ) : null}
        </div>
        <div className="mt-2 flex flex-wrap gap-1.5">
          {capabilities.length === 0 ? (
            <span className="text-micro text-ink-4">{t("infra.machine.tool.capabilityEmpty")}</span>
          ) : (
            capabilities.map((capability) => (
              <span
                key={capability.name}
                className="inline-flex items-center gap-1.5 rounded-md bg-surface-2 px-2 py-[3px] text-micro text-ink-2"
              >
                <StatusDot tone={capability.status === "supported" ? "ok" : "err"} />
                <span className="font-mono">{capability.name}</span>
                {capability.status !== "supported" ? (
                  <span className="text-ink-4">{t("agent.capability.unsupported")}</span>
                ) : null}
              </span>
            ))
          )}
        </div>
      </section>
    </Modal>
  );
}
