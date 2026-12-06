import { useState } from "react";
import { Activity, CheckCircle2 } from "lucide-react";

import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { cn } from "@/lib/cn";
import type { WidgetOptions, WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { StatsAttentionItem, StatsSeries } from "@/lib/stats";
import {
  formatBucketAxis,
  formatBucketTitle,
  formatStatsCount,
  formatStatsPercent,
  formatTokenAmount,
  tokenChartData,
} from "@/lib/statsFormat";
import { useStatsT, type StatsMessageKey } from "@/lib/statsMessages";
import { useFormat } from "@/lib/useFormat";

type QuickRange = "today" | "7d" | "30d";

const RANGE_OPTIONS: { value: QuickRange; labelKey: "console.filter.today" | "console.filter.7d" | "console.filter.30d" }[] = [
  { value: "today", labelKey: "console.filter.today" },
  { value: "7d", labelKey: "console.filter.7d" },
  { value: "30d", labelKey: "console.filter.30d" },
];

/**
 * Workspace statistics widget across 2x1, 2x2, 4x2 and 4x4 proportions.
 * Uses frosted inset metric cells, inline range pills and a rounded stacked token bar chart.
 */
export function StatsWidget({
  size,
  options,
  onPatchOptions,
}: {
  size: WidgetSize;
  options?: WidgetOptions;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
}) {
  const { t, locale } = useI18n();
  const statsT = useStatsT();
  const format = useFormat();
  const {
    statsOverview,
    statsSeries,
    statsRange,
    setStatsRange,
    topicsById,
    appsById,
    environmentsById,
  } = useConsoleData();

  const overview = statsOverview.data;
  const activeRange = options?.range ?? statsRange;

  const selectRange = (next: QuickRange) => {
    setStatsRange(next);
    onPatchOptions({ range: next });
  };

  if (!overview) {
    return (
      <div className="flex h-full flex-col justify-between p-3.5" aria-busy="true">
        <div className="h-4 w-20 animate-pulse-soft rounded-sm bg-surface-3" />
        <div className="grid flex-1 grid-cols-2 gap-2 pt-3">
          <div className="animate-pulse-soft rounded-xl bg-surface-3/60" />
          <div className="animate-pulse-soft rounded-xl bg-surface-3/50" />
          <div className="animate-pulse-soft rounded-xl bg-surface-3/40" />
          <div className="animate-pulse-soft rounded-xl bg-surface-3/30" />
        </div>
      </div>
    );
  }

  const { runs, resources } = overview;

  if (size === "2x1") {
    return (
      <a
        href="#/stats"
        className="grid h-full grid-cols-3 gap-1.5 p-2 focus-visible:outline-none focus-visible:shadow-ring"
      >
        <div className="console-inset-tile flex flex-col justify-center rounded-2xl px-2.5">
          <div className="truncate text-title-lg font-semibold tabular-nums leading-none text-ink">
            {formatStatsCount(runs.total, locale)}
          </div>
          <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.runs")}</div>
        </div>
        <div className="console-inset-tile flex flex-col justify-center rounded-2xl px-2.5">
          <div className="truncate text-title-lg font-semibold tabular-nums leading-none text-ok">
            {formatStatsPercent(runs.success_rate, locale)}
          </div>
          <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.successRate")}</div>
        </div>
        <div className="console-inset-tile flex flex-col justify-center rounded-2xl px-2.5">
          <div className="truncate text-title-lg font-semibold tabular-nums leading-none text-ink">
            {formatTokenAmount(runs.tokens.total, locale)}
          </div>
          <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.tokens")}</div>
        </div>
      </a>
    );
  }

  if (size === "2x2") {
    return (
      <div className="relative flex h-full flex-col p-3.5">
        <a
          href="#/stats"
          aria-label={t("console.viewAllFor", { name: t("console.module.stats") })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-center justify-between gap-2 pr-8">
          <span className="inline-flex items-center gap-1.5 text-tiny font-semibold text-ink-2">
            <Activity className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
            {t("console.module.stats")}
          </span>
          <div className="console-inset-tile pointer-events-auto relative z-20 flex items-center gap-0.5 rounded-pill p-0.5">
            {RANGE_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                onClick={() => selectRange(opt.value)}
                className={cn(
                  "h-5 rounded-pill px-1.5 text-[10px] font-medium transition-colors duration-150",
                  activeRange === opt.value
                    ? "bg-brand-solid text-on-brand"
                    : "text-ink-3 hover:text-ink",
                )}
              >
                {opt.value === "today" ? t("console.filter.today") : opt.value}
              </button>
            ))}
          </div>
        </div>

        <div className="pointer-events-none relative z-10 mt-2.5 grid flex-1 grid-cols-2 grid-rows-2 gap-2">
          <MetricTile value={formatStatsCount(runs.total, locale)} label={t("console.stats.runs")} dot="bg-brand-500" />
          <MetricTile value={formatStatsPercent(runs.success_rate, locale)} label={t("console.stats.successRate")} dot="bg-ok" />
          <MetricTile value={formatTokenAmount(runs.tokens.total, locale)} label={t("console.stats.tokens")} dot="bg-chart-2" />
          <MetricTile
            value={`${resources.machines_online}/${resources.machines_total}`}
            label={t("console.stats.machines")}
            dot="bg-jade"
          />
        </div>
      </div>
    );
  }

  const showAttention = size === "4x4";
  const attention = overview.attention ?? [];

  return (
    <div className="relative flex h-full min-h-0 flex-col p-3.5">
      <div className="flex flex-none flex-wrap items-center gap-x-2 gap-y-1.5 pr-8 desk:pr-12">
        <a
          href="#/stats"
          className="inline-flex items-center gap-1.5 text-body font-semibold text-ink transition-colors duration-150 hover:text-brand-500"
        >
          <Activity className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
          {t("console.stats.chartTitle")}
        </a>
        <div className="console-inset-tile ml-auto flex items-center gap-0.5 rounded-pill p-0.5">
          {RANGE_OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              onClick={() => selectRange(option.value)}
              className={cn(
                "h-6 rounded-pill px-2.5 text-[11px] font-medium transition-colors duration-150",
                activeRange === option.value
                  ? "bg-brand-solid text-on-brand"
                  : "text-ink-3 hover:text-ink",
              )}
            >
              {t(option.labelKey)}
            </button>
          ))}
        </div>
      </div>

      <div className="mt-2.5 flex flex-none flex-wrap items-center gap-2">
        <KpiPill value={formatStatsCount(runs.total, locale)} label={t("console.stats.runs")} />
        <KpiPill value={formatStatsPercent(runs.success_rate, locale)} label={t("console.stats.successRate")} accent="text-ok" />
        <KpiPill value={formatTokenAmount(runs.tokens.total, locale)} label={t("console.stats.tokens")} />
        <KpiPill
          value={`${resources.machines_online}/${resources.machines_total}`}
          label={t("console.stats.machines")}
        />
      </div>

      <div className="console-inset-tile mt-2.5 min-h-0 flex-1 rounded-2xl px-3 py-2">
        <TokenPulseBars
          series={statsSeries.data}
          loading={statsSeries.loading}
          total={runs.tokens.total}
          locale={locale}
          timeZone={format.timeZone}
          heightClass={showAttention ? "h-[104px]" : "h-[60px]"}
        />
      </div>

      {showAttention ? (
        <div className="mt-3 flex min-h-0 flex-1 flex-col">
          <div className="mb-1.5 flex items-center gap-1.5 text-tiny font-medium text-ink-2">
            <span>{t("console.stats.attention")}</span>
            <span className="font-mono text-micro text-ink-4">{attention.length}</span>
          </div>
          {attention.length === 0 ? (
            <div className="console-inset-tile flex items-center gap-1.5 rounded-xl px-3 py-2.5 text-tiny text-ink-3">
              <CheckCircle2 className="h-3.5 w-3.5 text-ok" aria-hidden="true" />
              {t("console.stats.attentionEmpty")}
            </div>
          ) : (
            <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
              {attention.slice(0, 6).map((item) => {
                const title = attentionTitle(item, statsT);
                const parts: string[] = [];
                if (item.topic_id) {
                  const name = topicsById.get(item.topic_id)?.title;
                  if (name) parts.push(name);
                }
                if (item.app_id) {
                  const name = appsById.get(item.app_id)?.name;
                  if (name) parts.push(name);
                }
                if (item.environment_id) {
                  const name = environmentsById.get(item.environment_id)?.name;
                  if (name) parts.push(name);
                }
                parts.push(format.relative(item.occurred_at));

                return (
                  <a
                    key={`${item.resource_type}:${item.resource_id}:${item.code}`}
                    href={attentionHref(item)}
                    className="console-inset-tile console-inset-tile-interactive flex min-w-0 items-center gap-2 rounded-xl px-2.5 py-1.5 text-tiny"
                  >
                    <span
                      className={cn(
                        "size-1.5 flex-none rounded-full",
                        item.severity === "error" ? "bg-err" : item.severity === "warn" ? "bg-amber" : "bg-info",
                      )}
                    />
                    <span className="min-w-0 flex-1 truncate font-medium text-ink">{title}</span>
                    <span className="max-w-[160px] flex-none truncate text-micro text-ink-4">{parts.join(" · ")}</span>
                  </a>
                );
              })}
            </div>
          )}
        </div>
      ) : null}
    </div>
  );
}

function MetricTile({ value, label, dot }: { value: string; label: string; dot: string }) {
  return (
    <div className="console-inset-tile flex min-w-0 flex-col justify-between rounded-2xl p-2.5">
      <div className="flex items-center gap-1.5">
        <span className={cn("size-1.5 rounded-full", dot)} aria-hidden="true" />
        <span className="truncate text-[11px] text-ink-3">{label}</span>
      </div>
      <div className="truncate text-heading-sm font-semibold leading-none tracking-[-0.02em] tabular-nums text-ink">
        {value}
      </div>
    </div>
  );
}

function KpiPill({ value, label, accent }: { value: string; label: string; accent?: string }) {
  return (
    <span className="console-inset-tile inline-flex items-baseline gap-1.5 rounded-pill px-2.5 py-1">
      <b className={cn("text-small font-semibold leading-none tabular-nums text-ink", accent)}>{value}</b>
      <span className="text-[11px] text-ink-4">{label}</span>
    </span>
  );
}

function TokenPulseBars({
  series,
  loading,
  total,
  locale,
  timeZone,
  heightClass,
}: {
  series: StatsSeries | null;
  loading: boolean;
  total: number | null;
  locale: "zh-CN" | "en";
  timeZone: string;
  heightClass: string;
}) {
  const { t } = useI18n();
  const [active, setActive] = useState<number | null>(null);
  const data = series ? tokenChartData(series.buckets) : [];
  const max = Math.max(1, ...data.map((bucket) => bucket.total ?? 0));
  const activeBucket = active !== null ? data[active] : null;
  const withTime = series?.bucket === "hour";

  return (
    <div className="flex h-full min-w-0 flex-col justify-between">
      <div className="flex min-w-0 items-center justify-between text-micro text-ink-3">
        <span className="truncate">
          {activeBucket ? formatBucketTitle(activeBucket.start, locale, timeZone) : t("console.stats.tokens")}
        </span>
        <b className="font-mono font-semibold text-ink">
          {activeBucket ? formatTokenAmount(activeBucket.total, locale, 2) : formatTokenAmount(total, locale)}
        </b>
      </div>

      <div className={cn("mt-1 flex min-w-0 items-end gap-1", heightClass)}>
        {data.length === 0 ? (
          <div className="grid h-full w-full place-items-center text-micro text-ink-4">
            {loading ? t("common.loading") : t("console.stats.chartEmpty")}
          </div>
        ) : (
          data.map((bucket, index) => {
            const height = bucket.total === null ? 0 : (bucket.total / max) * 100;
            return (
              <div
                key={bucket.start}
                className="flex h-full min-w-0 flex-1 flex-col justify-end"
                tabIndex={0}
                role="img"
                aria-label={`${formatBucketTitle(bucket.start, locale, timeZone)}: ${formatTokenAmount(bucket.total, locale, 2)} tokens`}
                onMouseEnter={() => setActive(index)}
                onMouseLeave={() => setActive(null)}
                onFocus={() => setActive(index)}
                onBlur={() => setActive(null)}
              >
                <div
                  className="relative flex w-full flex-col justify-end gap-px overflow-hidden rounded-[4px]"
                  style={{ height: `${Math.max(height, bucket.total === null ? 5 : 4)}%` }}
                >
                  {bucket.total === null ? (
                    <span className="h-full w-full bg-surface-3" />
                  ) : (
                    <>
                      <span
                        className="console-chart-bar w-full bg-chart-3"
                        style={{
                          height: `${((bucket.output ?? 0) / Math.max(bucket.total ?? 1, 1)) * 100}%`,
                          animationDelay: `${Math.min(index, 14) * 16}ms`,
                        }}
                      />
                      <span
                        className="console-chart-bar w-full bg-chart-2"
                        style={{
                          height: `${((bucket.otherInput ?? 0) / Math.max(bucket.total ?? 1, 1)) * 100}%`,
                          animationDelay: `${Math.min(index, 14) * 16}ms`,
                        }}
                      />
                      <span
                        className="console-chart-bar w-full bg-chart-1"
                        style={{
                          height: `${((bucket.cacheRead ?? 0) / Math.max(bucket.total ?? 1, 1)) * 100}%`,
                          animationDelay: `${Math.min(index, 14) * 16}ms`,
                        }}
                      />
                    </>
                  )}
                </div>
              </div>
            );
          })
        )}
      </div>

      {data.length > 0 ? (
        <div className="mt-1 flex items-center justify-between text-[10px] text-ink-4">
          <span>{formatBucketAxis(data[0]!.start, locale, timeZone, withTime)}</span>
          <span>{formatBucketAxis(data[data.length - 1]!.start, locale, timeZone, withTime)}</span>
        </div>
      ) : null}
    </div>
  );
}

function attentionTitle(
  item: StatsAttentionItem,
  t: (key: StatsMessageKey, params?: Record<string, string | number>) => string,
): string {
  if (item.kind === "run_retried") return t("stats.attention.run_retried", { count: item.attempt_count ?? 0 });
  if (item.kind === "run_failed") return t("stats.attention.run_failed");
  if (item.code === "release_partial") return t("stats.attention.release_partial");
  if (item.code === "release_failed") return t("stats.attention.release_failed");
  return t("stats.attention.release_not_succeeded");
}

function attentionHref(item: StatsAttentionItem): string {
  if (item.resource_type === "run" && item.topic_id) return `#/topics/${item.topic_id}`;
  if (item.app_id) return `#/apps/${item.app_id}`;
  return "#/stats";
}
