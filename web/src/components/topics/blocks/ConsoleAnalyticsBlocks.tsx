import { useMemo, useState } from "react";
import { Activity, Check, Pin } from "lucide-react";

import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { useToast } from "@/components/ui/toast";
import { useStatsOverview, useStatsSeries } from "@/hooks/useStats";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import {
  MONITORING_PRESETS,
  createDefaultCustomPanel,
  normalizeMonitoringPanel,
  type MonitoringPanelConfig,
} from "@/lib/monitoringPanels";
import { pinWidgetToConsole, type MonitoringBlock, type StatsBlock } from "@/lib/richBlocks";
import { useSession } from "@/lib/session";
import { resolveStatsRange } from "@/lib/stats";
import {
  formatBucketAxis,
  formatBucketTitle,
  formatStatsCount,
  formatStatsPercent,
  formatTokenAmount,
  tokenChartData,
} from "@/lib/statsFormat";
import { useFormat } from "@/lib/useFormat";

function parseTimestampMs(raw: unknown, fallbackMs: number): number {
  if (typeof raw === "number" && Number.isFinite(raw)) {
    return raw < 1e11 ? raw * 1000 : raw;
  }
  if (typeof raw === "string") {
    const parsed = Date.parse(raw);
    if (Number.isFinite(parsed)) return parsed;
  }
  return fallbackMs;
}

function normalizeSnapshotSeries(raw: unknown[] | undefined, fallbackMetric: string): QuerySeries[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const now = Date.now();
  return raw
    .map((entry, idx): QuerySeries | null => {
      if (!entry || typeof entry !== "object") return null;
      const obj = entry as Record<string, unknown>;
      const rawPoints = Array.isArray(obj.points) ? obj.points : [];
      const points = rawPoints
        .map((pt, pIdx) => {
          if (!pt || typeof pt !== "object") return null;
          const p = pt as Record<string, unknown>;
          const val = Number(p.value);
          if (!Number.isFinite(val)) return null;
          return {
            ts: parseTimestampMs(p.ts, now - (rawPoints.length - pIdx) * 60_000),
            value: val,
          };
        })
        .filter((pt): pt is { ts: number; value: number } => pt !== null);
      const lastPoint = points[points.length - 1];
      const latestVal = typeof obj.latest === "number" && Number.isFinite(obj.latest) ? obj.latest : (lastPoint?.value ?? 0);
      const labels =
        obj.labels && typeof obj.labels === "object" && !Array.isArray(obj.labels)
          ? (obj.labels as Record<string, string>)
          : {};
      return {
        series_id: typeof obj.series_id === "number" ? obj.series_id : idx + 1,
        metric_name:
          typeof obj.metric_name === "string" && obj.metric_name
            ? obj.metric_name
            : typeof obj.metric === "string" && obj.metric
              ? obj.metric
              : fallbackMetric,
        target_kind: typeof obj.target_kind === "string" ? obj.target_kind : "machine",
        target_id: typeof obj.target_id === "string" ? obj.target_id : "",
        plugin: typeof obj.plugin === "string" ? obj.plugin : "",
        labels,
        latest: latestVal,
        points,
      };
    })
    .filter((s): s is QuerySeries => s !== null);
}

/** Console Monitoring panel embedded inside a topic message with live or frozen snapshot series. */
export function MonitoringBlockCard({
  block,
  compactLayout = false,
}: {
  block: MonitoringBlock;
  compactLayout?: boolean;
}) {
  const { t, locale } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [pinned, setPinned] = useState(false);

  const panel = useMemo<MonitoringPanelConfig>(() => {
    const preset = block.preset_id
      ? MONITORING_PRESETS.find((item) => item.id === block.preset_id)
      : undefined;
    const base = preset
      ? { ...preset.panel, title: preset.title[locale] || preset.panel.title }
      : createDefaultCustomPanel(locale);
    return normalizeMonitoringPanel({ ...base, ...(block.panel ?? {}) });
  }, [block.preset_id, block.panel, locale]);

  const isCompact = compactLayout || block.size === "compact";
  const isSnapshot = block.mode === "snapshot" && Array.isArray(block.snapshot_series);
  const normalizedSnapshot = useMemo(
    () => (isSnapshot ? normalizeSnapshotSeries(block.snapshot_series, panel.metric) : undefined),
    [isSnapshot, block.snapshot_series, panel.metric],
  );

  const handlePin = () => {
    const ws = session.config.workspaceId ?? "";
    const uid = session.user?.id ?? "";
    if (!ws || !uid) return;
    const ok = pinWidgetToConsole(
      ws,
      uid,
      {
        kind: "monitoring",
        size: isCompact ? "2x1" : "4x2",
        options: { monitoring: panel },
      },
      t("console.zone.customDefault"),
    );
    if (ok) {
      setPinned(true);
      toast({ message: t("chat.blocks.pinned") });
    }
  };

  return (
    <div
      data-rich-block="monitoring"
      className={cn(
        "console-widget-card group/rcard relative overflow-hidden rounded-[18px]",
        isCompact ? "h-[92px] max-w-[380px]" : "h-[232px] w-full",
      )}
    >
      <MonitoringPanelCard
        panel={panel}
        variant="console"
        widgetSize={isCompact ? "2x1" : "4x2"}
        previewSeries={normalizedSnapshot}
        headerActions={
          isSnapshot ? (
            <span className="rounded-pill bg-surface-3 px-1.5 py-0.5 font-mono text-[10px] text-ink-3">
              {t("chat.blocks.snapshot")}
            </span>
          ) : undefined
        }
      />
      {session.config.workspaceId && session.user?.id ? (
        <div className="pointer-events-none absolute right-2.5 top-2.5 z-30 flex items-center gap-1">
          <button
            type="button"
            onClick={handlePin}
            aria-label={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
            title={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
            className={cn(
              "console-dock-glass pointer-events-auto grid size-6 place-items-center rounded-full backdrop-blur-md transition-opacity duration-150 focus-visible:outline-none focus-visible:shadow-ring",
              pinned
                ? "opacity-100 text-brand-500"
                : "opacity-0 text-ink-4 hover:text-brand-500 focus-visible:opacity-100 group-hover/rcard:opacity-100 [@media(hover:none)]:opacity-90",
            )}
          >
            {pinned ? <Check className="h-3 w-3" aria-hidden="true" /> : <Pin className="h-3 w-3" aria-hidden="true" />}
          </button>
        </div>
      ) : null}
    </div>
  );
}

type QuickStatsRange = "today" | "7d" | "30d";

const RANGE_OPTIONS: { value: QuickStatsRange; labelKey: "console.filter.today" | "console.filter.7d" | "console.filter.30d" }[] = [
  { value: "today", labelKey: "console.filter.today" },
  { value: "7d", labelKey: "console.filter.7d" },
  { value: "30d", labelKey: "console.filter.30d" },
];

/** Workspace run & token statistics card matching the Console StatsWidget. */
export function StatsBlockCard({
  block,
  config,
  compactLayout = false,
}: {
  block: StatsBlock;
  config?: ClientConfig;
  compactLayout?: boolean;
}) {
  const { t, locale } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const [range, setRange] = useState<QuickStatsRange>(block.range ?? "7d");
  const [anchor] = useState(() => Date.now());
  const [activeBar, setActiveBar] = useState<number | null>(null);
  const [pinned, setPinned] = useState(false);

  const effectiveConfig = config ?? session.config;
  const resolved = useMemo(
    () => resolveStatsRange(range, format.timeZone, new Date(anchor)),
    [range, format.timeZone, anchor],
  );
  const statsInput = useMemo(
    () => ({ range: resolved, filters: {}, timeZone: format.timeZone }),
    [resolved, format.timeZone],
  );
  const overviewState = useStatsOverview(effectiveConfig, statsInput);
  const seriesState = useStatsSeries(effectiveConfig, statsInput, resolved.bucket);

  const isCompact = compactLayout || block.size === "compact";
  const overview = overviewState.data;

  const handlePin = () => {
    const ws = effectiveConfig.workspaceId ?? "";
    const uid = session.user?.id ?? "";
    if (!ws || !uid) return;
    if (pinWidgetToConsole(ws, uid, { kind: "stats", size: isCompact ? "2x1" : "4x2", options: { range } }, t("console.zone.customDefault"))) {
      setPinned(true);
      toast({ message: t("chat.blocks.pinned") });
    }
  };

  if (!overview) {
    return (
      <div className="console-widget-card rounded-[18px] p-3.5" aria-busy="true">
        <div className="grid grid-cols-3 gap-2">
          <div className="h-12 animate-pulse-soft rounded-xl bg-surface-3" />
          <div className="h-12 animate-pulse-soft rounded-xl bg-surface-3" />
          <div className="h-12 animate-pulse-soft rounded-xl bg-surface-3" />
        </div>
      </div>
    );
  }

  const { runs, resources } = overview;
  const data = seriesState.data ? tokenChartData(seriesState.data.buckets) : [];
  const maxVal = Math.max(1, ...data.map((b) => b.total ?? 0));
  const hovered = activeBar !== null ? data[activeBar] : null;
  const withTime = seriesState.data?.bucket === "hour";

  if (isCompact) {
    return (
      <div data-rich-block="stats" className="console-widget-card group/rcard relative rounded-[18px] p-2">
        <a href="#/stats" className="grid grid-cols-3 gap-1.5">
          <div className="console-inset-tile flex flex-col justify-center rounded-xl px-2.5 py-2">
            <div className="truncate text-title font-semibold tabular-nums leading-none text-ink">
              {formatStatsCount(runs.total, locale)}
            </div>
            <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.runs")}</div>
          </div>
          <div className="console-inset-tile flex flex-col justify-center rounded-xl px-2.5 py-2">
            <div className="truncate text-title font-semibold tabular-nums leading-none text-ok">
              {formatStatsPercent(runs.success_rate, locale)}
            </div>
            <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.successRate")}</div>
          </div>
          <div className="console-inset-tile flex flex-col justify-center rounded-xl px-2.5 py-2">
            <div className="truncate text-title font-semibold tabular-nums leading-none text-ink">
              {formatTokenAmount(runs.tokens.total, locale)}
            </div>
            <div className="mt-1 truncate text-[10.5px] text-ink-4">{t("console.stats.tokens")}</div>
          </div>
        </a>
      </div>
    );
  }

  return (
    <div data-rich-block="stats" className="console-widget-card group/rcard relative flex flex-col gap-2.5 rounded-[18px] p-3.5">
      <div className="flex flex-wrap items-center gap-2">
        <a
          href="#/stats"
          className="inline-flex items-center gap-1.5 text-body font-semibold text-ink hover:text-brand-500"
        >
          <Activity className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
          {t("console.stats.chartTitle")}
        </a>
        <div className="console-inset-tile ml-auto flex items-center gap-0.5 rounded-pill p-0.5">
          {RANGE_OPTIONS.map((opt) => (
            <button
              key={opt.value}
              type="button"
              onClick={() => setRange(opt.value)}
              className={cn(
                "h-6 rounded-pill px-2 text-[11px] font-medium transition-colors",
                range === opt.value ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {t(opt.labelKey)}
            </button>
          ))}
        </div>
        {effectiveConfig.workspaceId && session.user?.id ? (
          <button
            type="button"
            onClick={handlePin}
            aria-label={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
            title={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
            className="grid size-6 place-items-center rounded-full text-ink-4 transition-colors hover:bg-surface-3 hover:text-brand-500"
          >
            {pinned ? <Check className="h-3 w-3 text-brand-500" aria-hidden="true" /> : <Pin className="h-3 w-3" aria-hidden="true" />}
          </button>
        ) : null}
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <span className="console-inset-tile inline-flex items-baseline gap-1.5 rounded-pill px-2.5 py-1">
          <b className="text-small font-semibold tabular-nums text-ink">{formatStatsCount(runs.total, locale)}</b>
          <span className="text-[11px] text-ink-4">{t("console.stats.runs")}</span>
        </span>
        <span className="console-inset-tile inline-flex items-baseline gap-1.5 rounded-pill px-2.5 py-1">
          <b className="text-small font-semibold tabular-nums text-ok">{formatStatsPercent(runs.success_rate, locale)}</b>
          <span className="text-[11px] text-ink-4">{t("console.stats.successRate")}</span>
        </span>
        <span className="console-inset-tile inline-flex items-baseline gap-1.5 rounded-pill px-2.5 py-1">
          <b className="text-small font-semibold tabular-nums text-ink">{formatTokenAmount(runs.tokens.total, locale)}</b>
          <span className="text-[11px] text-ink-4">{t("console.stats.tokens")}</span>
        </span>
        <span className="console-inset-tile inline-flex items-baseline gap-1.5 rounded-pill px-2.5 py-1">
          <b className="text-small font-semibold tabular-nums text-ink">
            {resources.machines_online}/{resources.machines_total}
          </b>
          <span className="text-[11px] text-ink-4">{t("console.stats.machines")}</span>
        </span>
      </div>

      <div className="console-inset-tile rounded-xl px-3 py-2">
        <div className="flex items-center justify-between text-micro text-ink-3">
          <span>{hovered ? formatBucketTitle(hovered.start, locale, format.timeZone) : t("console.stats.tokens")}</span>
          <b className="font-mono font-semibold text-ink">
            {hovered ? formatTokenAmount(hovered.total, locale, 2) : formatTokenAmount(runs.tokens.total, locale)}
          </b>
        </div>
        <div className="mt-1.5 flex h-[64px] items-end gap-1">
          {data.length === 0 ? (
            <div className="grid h-full w-full place-items-center text-micro text-ink-4">
              {seriesState.loading ? t("common.loading") : t("console.stats.chartEmpty")}
            </div>
          ) : (
            data.map((bucket, idx) => {
              const h = bucket.total === null ? 4 : Math.max(4, (bucket.total / maxVal) * 100);
              return (
                <div
                  key={bucket.start}
                  className="flex h-full min-w-0 flex-1 flex-col justify-end"
                  onMouseEnter={() => setActiveBar(idx)}
                  onMouseLeave={() => setActiveBar(null)}
                >
                  <div className="flex w-full flex-col justify-end gap-px overflow-hidden rounded-[3px]" style={{ height: `${h}%` }}>
                    {bucket.total === null ? (
                      <span className="h-full w-full bg-surface-3" />
                    ) : (
                      <>
                        <span className="w-full bg-chart-3" style={{ height: `${((bucket.output ?? 0) / Math.max(bucket.total, 1)) * 100}%` }} />
                        <span className="w-full bg-chart-2" style={{ height: `${((bucket.otherInput ?? 0) / Math.max(bucket.total, 1)) * 100}%` }} />
                        <span className="w-full bg-chart-1" style={{ height: `${((bucket.cacheRead ?? 0) / Math.max(bucket.total, 1)) * 100}%` }} />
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
            <span>{formatBucketAxis(data[0]!.start, locale, format.timeZone, withTime)}</span>
            <span>{formatBucketAxis(data[data.length - 1]!.start, locale, format.timeZone, withTime)}</span>
          </div>
        ) : null}
      </div>
    </div>
  );
}
