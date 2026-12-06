import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { Activity, SlidersHorizontal } from "lucide-react";

import { seriesDisplayName } from "@/components/monitoring/MetricChart";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { useMonitoringPanelQuery } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import {
  MONITORING_COLOR_PALETTES,
  computeSeriesSummary,
  formatPanelValue,
  getPanelTargetIds,
  resolvePanelUnit,
  thresholdTone,
  type MonitoringFilterState,
  type MonitoringPanelConfig,
  type MonitoringRangePreset,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

export interface MonitoringPanelCardProps {
  panel: MonitoringPanelConfig;
  variant?: "console" | "dashboard";
  widgetSize?: WidgetSize;
  globalRange?: MonitoringRangePreset;
  globalFilter?: MonitoringFilterState;
  refreshTick?: number;
  targetNameMap?: Map<string, string>;
  /** Optional override series for live preview without network calls. */
  previewSeries?: QuerySeries[];
  headerActions?: ReactNode;
  onConfigure?: () => void;
  className?: string;
}

const TONE_TEXT: Record<"ok" | "warn" | "err" | "neutral", string> = {
  ok: "text-ok",
  warn: "text-warn",
  err: "text-err",
  neutral: "text-ink",
};

const TONE_DOT: Record<"ok" | "warn" | "err" | "neutral", string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  err: "bg-err",
  neutral: "bg-brand-500",
};

/**
 * Unified monitoring visualization card shared by Console widgets and Monitoring dashboards.
 * Adapts density smoothly across 1x1..6x4 console proportions and 12-column dashboard grids,
 * supporting line, area, bar, stat, gauge, and table panel types.
 */
export function MonitoringPanelCard({
  panel,
  variant = "dashboard",
  widgetSize,
  globalRange = "1h",
  globalFilter,
  refreshTick = 0,
  targetNameMap,
  previewSeries,
  headerActions,
  onConfigure,
  className,
}: MonitoringPanelCardProps) {
  const { t } = useI18n();
  const session = useSession();
  const ws = session.config.workspaceId ?? "";
  const canRead = session.can("infra.read");

  const query = useMonitoringPanelQuery(
    session.config,
    ws,
    panel,
    globalRange,
    refreshTick,
    previewSeries === undefined && canRead,
    variant === "console",
    globalFilter ?? null,
  );

  const rawSeries = previewSeries ?? query.result?.series ?? [];
  const visibleSeries = useMemo(
    () => rawSeries.slice(0, Math.max(1, panel.seriesLimit || 6)),
    [rawSeries, panel.seriesLimit],
  );
  const palette = MONITORING_COLOR_PALETTES[panel.colorScheme] ?? MONITORING_COLOR_PALETTES.default;
  const resolvedUnit = resolvePanelUnit(panel.unit, panel.metric);
  const summary = useMemo(() => computeSeriesSummary(visibleSeries, panel.agg), [visibleSeries, panel.agg]);
  const tone = thresholdTone(summary?.value, panel.warnThreshold, panel.critThreshold);
  const formattedSummary = summary
    ? formatPanelValue(summary.value, panel.unit, panel.metric, panel.decimals)
    : "—";

  const targetIds = useMemo(() => getPanelTargetIds(panel), [panel]);
  const targetBadge = useMemo(() => {
    if (targetIds.length === 0 || panel.targetKind === "all") return null;
    const kind = panel.targetKind === "container" ? "app" : panel.targetKind;
    const name = targetNameMap?.get(`${kind}:${targetIds[0]}`);
    if (!name) return null;
    return targetIds.length > 1 ? `${name} +${targetIds.length - 1}` : name;
  }, [targetIds, panel.targetKind, targetNameMap]);

  const isConsole = variant === "console";
  const isMini = isConsole && widgetSize === "1x1";
  const isStrip = isConsole && widgetSize === "2x1";
  const isCompactSquare = isConsole && widgetSize === "2x2";

  const wrapperClass = cn(
    "relative flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden",
    isConsole
      ? "p-3"
      : "rounded-[18px] border border-line bg-surface p-3.5 transition-[border-color,box-shadow] duration-150 hover:border-line-2 hover:shadow-sm",
    className,
  );

  // 1x1 Console Tile: crisp KPI / mini gauge / micro sparkline with zero visual clutter.
  if (isMini) {
    return (
      <div className={wrapperClass}>
        <div className="flex min-w-0 items-center justify-between gap-1 pr-6">
          <span className="truncate text-[11px] font-medium text-ink-3">{panel.title}</span>
          <span className={cn("size-1.5 flex-none rounded-full", TONE_DOT[tone])} aria-hidden="true" />
        </div>
        <div className="mt-auto flex min-h-0 flex-1 flex-col justify-end gap-1.5 pt-1">
          {query.loading && visibleSeries.length === 0 ? (
            <div className="h-5 w-12 animate-pulse-soft rounded-sm bg-surface-3" />
          ) : panel.viz === "gauge" ? (
            <MiniGauge
              value={summary?.value ?? 0}
              hasValue={summary !== null}
              min={panel.min ?? 0}
              max={panel.max ?? (resolvedUnit === "percent" ? 100 : Math.max(100, (summary?.max ?? 100) * 1.2))}
              color={tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : palette[0]!}
              formatted={formattedSummary}
            />
          ) : (
            <>
              <div className={cn("truncate font-mono text-heading-sm font-semibold tabular-nums leading-none", TONE_TEXT[tone])}>
                {formattedSummary}
              </div>
              {visibleSeries.length > 0 ? (
                <SparklineSVG series={visibleSeries} color={palette[0]!} height={22} filled={panel.viz === "area"} />
              ) : null}
            </>
          )}
        </div>
      </div>
    );
  }

  // 2x1 Console Strip: horizontal reading on the left, sparkline or mini bar on the right.
  if (isStrip) {
    return (
      <div className={wrapperClass}>
        <div className="flex min-w-0 items-center justify-between gap-2 pr-12">
          <span className="truncate text-tiny font-medium text-ink-2">{panel.title}</span>
          {targetBadge ? (
            <span className="max-w-[84px] flex-none truncate rounded-pill bg-surface-3 px-1.5 py-0.5 text-[10px] text-ink-3">
              {targetBadge}
            </span>
          ) : null}
        </div>
        <div className="mt-1 flex min-h-0 flex-1 items-center gap-3">
          <div className="min-w-0 flex-none">
            <div className={cn("font-mono text-title-lg font-semibold tabular-nums leading-none", TONE_TEXT[tone])}>
              {query.loading && visibleSeries.length === 0 ? "…" : formattedSummary}
            </div>
          </div>
          <div className="min-w-0 flex-1">
            {panel.viz === "gauge" ? (
              <HorizontalGaugeBar
                value={summary?.value ?? 0}
                hasValue={summary !== null}
                min={panel.min ?? 0}
                max={panel.max ?? (resolvedUnit === "percent" ? 100 : Math.max(100, (summary?.max ?? 100) * 1.2))}
                color={tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : palette[0]!}
              />
            ) : visibleSeries.length > 0 ? (
              <SparklineSVG
                series={visibleSeries}
                color={palette[0]!}
                height={34}
                filled={panel.viz === "area" || panel.viz === "stat"}
              />
            ) : (
              <div className="h-[34px] rounded-lg border border-dashed border-line-soft bg-surface-2/40" />
            )}
          </div>
        </div>
      </div>
    );
  }

  const showLegend =
    panel.legend &&
    visibleSeries.length > 0 &&
    !isCompactSquare &&
    (panel.viz === "line" || panel.viz === "area" || panel.viz === "bar");

  return (
    <div className={wrapperClass}>
      <div className={cn("flex flex-none items-center justify-between gap-2", isConsole && "pr-12")}>
        <div className="flex min-w-0 items-center gap-2">
          <span className={cn("size-1.5 flex-none rounded-full", TONE_DOT[tone])} aria-hidden="true" />
          <h3 className="m-0 min-w-0 truncate text-body font-semibold text-ink">{panel.title}</h3>
          {targetBadge ? (
            <span className="hidden max-w-[110px] flex-none truncate rounded-pill bg-surface-3 px-2 py-0.5 text-[10px] font-medium text-ink-3 desk:inline-block">
              {targetBadge}
            </span>
          ) : null}
        </div>

        <div className="flex flex-none items-center gap-1.5">
          {panel.viz !== "stat" && panel.viz !== "gauge" && panel.viz !== "table" && summary ? (
            <span className={cn("font-mono text-body font-semibold tabular-nums", TONE_TEXT[tone])}>
              {formattedSummary}
            </span>
          ) : null}
          {headerActions}
        </div>
      </div>

      {showLegend ? (
        <div className="mt-1.5 flex flex-none flex-wrap items-center gap-x-3 gap-y-1 text-micro text-ink-3">
          {visibleSeries.slice(0, 5).map((s, idx) => (
            <span key={s.series_id} className="inline-flex min-w-0 items-center gap-1.5">
              <i
                className="size-2 flex-none rounded-full"
                style={{ background: palette[idx % palette.length] }}
              />
              <span className="max-w-[130px] truncate">{seriesDisplayName(s)}</span>
            </span>
          ))}
        </div>
      ) : null}

      <div className="mt-2 flex min-h-0 flex-1 flex-col">
        {!canRead && previewSeries === undefined ? (
          <EmptyPanelState icon={<Activity className="h-4 w-4 text-ink-4" />} label={t("monitoring.chart.empty")} />
        ) : query.loading && visibleSeries.length === 0 ? (
          <div className="grid flex-1 place-items-center">
            <MosaicSpinner size={18} label={t("common.loading")} />
          </div>
        ) : visibleSeries.length === 0 ? (
          <EmptyPanelState
            icon={<Activity className="h-4 w-4 text-ink-4" />}
            label={t("monitoring.chart.empty")}
            action={
              onConfigure ? (
                <Button size="sm" variant="ghost" onClick={onConfigure}>
                  <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("monitoring.panel.configure")}
                </Button>
              ) : undefined
            }
          />
        ) : panel.viz === "stat" ? (
          <StatBody
            panel={panel}
            series={visibleSeries}
            summary={summary}
            formatted={formattedSummary}
            tone={tone}
            color={palette[0]!}
            compact={isCompactSquare}
          />
        ) : panel.viz === "gauge" ? (
          <GaugeBody
            panel={panel}
            summary={summary}
            formatted={formattedSummary}
            tone={tone}
            color={palette[0]!}
            resolvedUnit={resolvedUnit}
          />
        ) : panel.viz === "table" ? (
          <TableBody
            panel={panel}
            series={visibleSeries}
            color={palette[0]!}
          />
        ) : (
          <TimeSeriesPlot
            panel={panel}
            series={visibleSeries}
            palette={palette}
            compact={isCompactSquare}
          />
        )}
      </div>
    </div>
  );
}

function EmptyPanelState({
  icon,
  label,
  action,
}: {
  icon: ReactNode;
  label: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-line-soft bg-surface-2/40 p-3 text-center">
      {icon}
      <span className="text-tiny text-ink-4">{label}</span>
      {action}
    </div>
  );
}

function StatBody({
  panel,
  series,
  summary,
  formatted,
  tone,
  color,
  compact,
}: {
  panel: MonitoringPanelConfig;
  series: QuerySeries[];
  summary: { value: number; min: number; max: number } | null;
  formatted: string;
  tone: "ok" | "warn" | "err" | "neutral";
  color: string;
  compact: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="console-inset-tile flex min-h-0 flex-1 flex-col justify-between rounded-2xl p-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div
          className={cn(
            "truncate font-mono font-semibold tabular-nums leading-none tracking-tight",
            compact ? "text-heading-sm" : "text-heading",
            TONE_TEXT[tone],
          )}
        >
          {formatted}
        </div>
        {summary && !compact ? (
          <div className="flex flex-none items-center gap-2 font-mono text-[10px] text-ink-3">
            <span>
              {t("monitoring.explorer.agg.min")} {formatPanelValue(summary.min, panel.unit, panel.metric, panel.decimals)}
            </span>
            <span>
              {t("monitoring.explorer.agg.max")} {formatPanelValue(summary.max, panel.unit, panel.metric, panel.decimals)}
            </span>
          </div>
        ) : null}
      </div>
      <div className="mt-2 min-h-[28px] flex-1">
        <SparklineSVG series={series} color={tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : color} height={compact ? 40 : 58} filled />
      </div>
    </div>
  );
}

function GaugeBody({
  panel,
  summary,
  formatted,
  tone,
  color,
  resolvedUnit,
}: {
  panel: MonitoringPanelConfig;
  summary: { value: number; min: number; max: number } | null;
  formatted: string;
  tone: "ok" | "warn" | "err" | "neutral";
  color: string;
  resolvedUnit: string;
}) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [size, setSize] = useState({ w: 180, h: 120 });

  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const measure = () => setSize({ w: Math.max(110, el.clientWidth), h: Math.max(84, el.clientHeight) });
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const minVal = panel.min ?? 0;
  const fallbackMax = resolvedUnit === "percent" ? 100 : Math.max(100, (summary?.max ?? 100) * 1.2);
  const maxVal = panel.max !== undefined && panel.max > minVal ? panel.max : fallbackMax;
  const val = summary?.value ?? minVal;
  const ratio = Math.min(1, Math.max(0, (val - minVal) / Math.max(1e-9, maxVal - minVal)));

  const strokeColor = tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : color;
  const radius = Math.max(26, Math.min(size.w * 0.34, size.h * 0.56));
  const strokeW = Math.max(7, Math.min(13, radius * 0.22));
  const cx = size.w / 2;
  const cy = Math.min(size.h * 0.72, size.h - 16);
  const startAngle = -210;
  const totalAngle = 240;
  const endAngle = startAngle + totalAngle * ratio;

  const trackPath = describeArc(cx, cy, radius, startAngle, startAngle + totalAngle);
  const valuePath = ratio > 0.005 ? describeArc(cx, cy, radius, startAngle, endAngle) : "";

  return (
    <div ref={boxRef} className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden">
      <svg viewBox={`0 0 ${size.w} ${size.h}`} width="100%" height={size.h} className="block max-w-full">
        <path
          d={trackPath}
          fill="none"
          stroke="var(--surface-3)"
          strokeWidth={strokeW}
          strokeLinecap="round"
        />
        {valuePath ? (
          <path
            d={valuePath}
            fill="none"
            stroke={strokeColor}
            strokeWidth={strokeW}
            strokeLinecap="round"
            className="transition-all duration-500 ease-ease motion-reduce:transition-none"
          />
        ) : null}
        <text
          x={cx}
          y={cy - 2}
          textAnchor="middle"
          fill="var(--ink)"
          fontSize={radius > 44 ? 18 : 14}
          fontWeight={600}
          fontFamily="var(--mono)"
        >
          {formatted}
        </text>
        <text
          x={cx - radius * 0.72}
          y={cy + radius * 0.56}
          textAnchor="middle"
          fill="var(--ink-4)"
          fontSize="10"
          fontFamily="var(--mono)"
        >
          {formatPanelValue(minVal, panel.unit, panel.metric, 0)}
        </text>
        <text
          x={cx + radius * 0.72}
          y={cy + radius * 0.56}
          textAnchor="middle"
          fill="var(--ink-4)"
          fontSize="10"
          fontFamily="var(--mono)"
        >
          {formatPanelValue(maxVal, panel.unit, panel.metric, 0)}
        </text>
      </svg>
    </div>
  );
}

function MiniGauge({
  value,
  hasValue,
  min,
  max,
  color,
  formatted,
}: {
  value: number;
  hasValue: boolean;
  min: number;
  max: number;
  color: string;
  formatted: string;
}) {
  const ratio = hasValue ? Math.min(1, Math.max(0, (value - min) / Math.max(1e-9, max - min))) : 0;
  const track = describeArc(40, 32, 24, -180, 0);
  const fill = ratio > 0.01 ? describeArc(40, 32, 24, -180, -180 + 180 * ratio) : "";

  return (
    <div className="flex flex-col items-center justify-center">
      <svg width={80} height={38} viewBox="0 0 80 38" className="overflow-visible">
        <path d={track} fill="none" stroke="var(--surface-3)" strokeWidth={6} strokeLinecap="round" />
        {fill ? <path d={fill} fill="none" stroke={color} strokeWidth={6} strokeLinecap="round" /> : null}
      </svg>
      <div className="-mt-1 truncate font-mono text-small font-semibold tabular-nums text-ink">{formatted}</div>
    </div>
  );
}

function HorizontalGaugeBar({
  value,
  hasValue,
  min,
  max,
  color,
}: {
  value: number;
  hasValue: boolean;
  min: number;
  max: number;
  color: string;
}) {
  const pct = hasValue ? Math.min(100, Math.max(0, ((value - min) / Math.max(1e-9, max - min)) * 100)) : 0;
  return (
    <div className="h-2.5 w-full overflow-hidden rounded-full bg-surface-3">
      <div
        className="h-full rounded-full transition-all duration-500 ease-ease motion-reduce:transition-none"
        style={{ width: `${pct}%`, background: color }}
      />
    </div>
  );
}

function TableBody({
  panel,
  series,
  color,
}: {
  panel: MonitoringPanelConfig;
  series: QuerySeries[];
  color: string;
}) {
  const sorted = useMemo(() => {
    return [...series]
      .map((s) => {
        const last = s.points[s.points.length - 1]?.value;
        const val = typeof last === "number" && Number.isFinite(last) ? last : s.latest;
        return { s, val };
      })
      .sort((a, b) => b.val - a.val);
  }, [series]);

  const maxVal = Math.max(
    1e-9,
    panel.max ?? Math.max(...sorted.map((item) => Math.abs(item.val))),
  );

  return (
    <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto pr-0.5">
      {sorted.map(({ s, val }) => {
        const ratio = Math.min(100, Math.max(4, (Math.abs(val) / maxVal) * 100));
        const tone = thresholdTone(val, panel.warnThreshold, panel.critThreshold);
        const barColor = tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : color;
        return (
          <div
            key={s.series_id}
            className="console-inset-tile flex min-w-0 flex-col gap-1 rounded-xl px-2.5 py-1.5"
          >
            <div className="flex min-w-0 items-center justify-between gap-2 text-tiny">
              <span className="min-w-0 truncate font-medium text-ink">{seriesDisplayName(s)}</span>
              <span className={cn("flex-none font-mono font-semibold tabular-nums", TONE_TEXT[tone])}>
                {formatPanelValue(val, panel.unit, panel.metric, panel.decimals)}
              </span>
            </div>
            <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-3">
              <div
                className="h-full rounded-full transition-all duration-300 ease-ease motion-reduce:transition-none"
                style={{ width: `${ratio}%`, background: barColor }}
              />
            </div>
          </div>
        );
      })}
    </div>
  );
}

function SparklineSVG({
  series,
  color,
  height,
  filled = false,
}: {
  series: QuerySeries[];
  color: string;
  height: number;
  filled?: boolean;
}) {
  const gradId = useId();
  const points = series[0]?.points ?? [];
  if (points.length === 0) return null;

  const w = 160;
  const h = height;
  const pad = 2;
  let min = Infinity;
  let max = -Infinity;
  for (const p of points) {
    if (p.value < min) min = p.value;
    if (p.value > max) max = p.value;
  }
  const span = Math.max(1e-9, max - min);
  const minTS = points[0]!.ts;
  const tsSpan = Math.max(1, points[points.length - 1]!.ts - minTS);

  const coords = points.map((p) => {
    const x = points.length === 1 ? w / 2 : pad + ((p.ts - minTS) / tsSpan) * (w - pad * 2);
    const y = h - pad - ((p.value - min) / span) * (h - pad * 2);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  const line = `M ${coords.join(" L ")}`;
  const area = `${line} L ${w - pad},${h - pad} L ${pad},${h - pad} Z`;

  return (
    <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className="block h-full w-full overflow-visible">
      {filled ? (
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.28" />
            <stop offset="100%" stopColor={color} stopOpacity="0.02" />
          </linearGradient>
        </defs>
      ) : null}
      {filled && points.length > 1 ? <path d={area} fill={`url(#${gradId})`} /> : null}
      <path d={line} fill="none" stroke={color} strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function TimeSeriesPlot({
  panel,
  series,
  palette,
  compact,
}: {
  panel: MonitoringPanelConfig;
  series: QuerySeries[];
  palette: readonly string[];
  compact: boolean;
}) {
  const uid = useId();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [box, setBox] = useState({ width: 280, height: 148 });
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => {
      setBox({
        width: Math.max(140, el.clientWidth),
        height: Math.max(88, el.clientHeight),
      });
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const withPoints = useMemo(() => series.filter((s) => s.points.length > 0), [series]);
  const resolvedUnit = resolvePanelUnit(panel.unit, panel.metric);

  const { timestamps, minVal, maxVal } = useMemo(() => {
    const tsSet = new Set<number>();
    let min = Infinity;
    let max = -Infinity;
    for (const s of withPoints) {
      for (const p of s.points) {
        tsSet.add(p.ts);
        if (p.value < min) min = p.value;
        if (p.value > max) max = p.value;
      }
    }
    if (typeof panel.warnThreshold === "number") max = Math.max(max, panel.warnThreshold);
    if (typeof panel.critThreshold === "number") max = Math.max(max, panel.critThreshold);

    const sorted = Array.from(tsSet).sort((a, b) => a - b);
    if (!Number.isFinite(min) || !Number.isFinite(max)) {
      return { timestamps: sorted, minVal: 0, maxVal: 100 };
    }
    let lower = typeof panel.min === "number" ? panel.min : resolvedUnit === "percent" ? 0 : Math.min(0, min);
    let upper =
      typeof panel.max === "number"
        ? panel.max
        : max === lower
          ? lower === 0
            ? 1
            : lower * 1.2
          : max * 1.12;
    if (typeof panel.max !== "number" && resolvedUnit === "percent") {
      upper = Math.max(upper, Math.min(100, Math.ceil(max / 10) * 10 || 10));
    }
    if (upper <= lower) upper = lower + 1;
    return { timestamps: sorted, minVal: lower, maxVal: upper };
  }, [withPoints, panel.min, panel.max, panel.warnThreshold, panel.critThreshold, resolvedUnit]);

  const pl = compact ? 44 : 54;
  const pr = 10;
  const pt = 8;
  const pb = compact ? 18 : 22;
  const plotW = Math.max(10, box.width - pl - pr);
  const plotH = Math.max(10, box.height - pt - pb);
  const minTS = timestamps[0] ?? 0;
  const maxTS = timestamps[timestamps.length - 1] ?? 1;
  const tsSpan = Math.max(1, maxTS - minTS);
  const valSpan = Math.max(1e-9, maxVal - minVal);

  const xOf = (ts: number) => pl + ((ts - minTS) / tsSpan) * plotW;
  const yOf = (val: number) => pt + plotH - ((Math.min(maxVal, Math.max(minVal, val)) - minVal) / valSpan) * plotH;

  const hoverTS = hoverIndex !== null ? timestamps[hoverIndex] ?? null : null;
  const hoverX = hoverTS !== null ? xOf(hoverTS) : null;

  const yTicks = [0, 0.5, 1].map((ratio) => minVal + (maxVal - minVal) * ratio);
  const xTickIndices =
    timestamps.length <= 1
      ? [0]
      : compact
        ? [0, timestamps.length - 1]
        : [0, Math.floor((timestamps.length - 1) / 2), timestamps.length - 1];

  const formatTimeTick = (ts: number) =>
    new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

  if (withPoints.length === 0) {
    return <TableBody panel={panel} series={series} color={palette[0]!} />;
  }

  const inspectClientX = (clientX: number, rect: DOMRect) => {
    const relX = clientX - rect.left;
    if (relX < pl || relX > box.width - pr || timestamps.length === 0) {
      setHoverIndex(null);
      return;
    }
    const targetTS = minTS + ((relX - pl) / plotW) * tsSpan;
    let bestIdx = 0;
    let bestDist = Infinity;
    for (let i = 0; i < timestamps.length; i += 1) {
      const ts = timestamps[i];
      if (ts === undefined) continue;
      const dist = Math.abs(ts - targetTS);
      if (dist < bestDist) {
        bestDist = dist;
        bestIdx = i;
      }
    }
    setHoverIndex(bestIdx);
  };

  return (
    <div ref={containerRef} className="relative min-h-0 flex-1 select-none overflow-hidden">
      <svg
        viewBox={`0 0 ${box.width} ${box.height}`}
        width="100%"
        height={box.height}
        className="block max-w-full touch-pan-y"
        onPointerLeave={(event) => {
          if (event.pointerType === "mouse") setHoverIndex(null);
        }}
        onPointerDown={(event) => {
          inspectClientX(event.clientX, event.currentTarget.getBoundingClientRect());
        }}
        onPointerMove={(event) => {
          if (event.pointerType === "mouse" || event.buttons > 0) {
            inspectClientX(event.clientX, event.currentTarget.getBoundingClientRect());
          }
        }}
      >
        <defs>
          {withPoints.map((s, idx) => (
            <linearGradient key={s.series_id} id={`panel-grad-${uid}-${s.series_id}-${idx}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={palette[idx % palette.length]} stopOpacity="0.24" />
              <stop offset="100%" stopColor={palette[idx % palette.length]} stopOpacity="0.01" />
            </linearGradient>
          ))}
        </defs>

        {yTicks.map((tick, idx) => {
          const y = yOf(tick);
          return (
            <g key={idx}>
              <line
                x1={pl}
                x2={box.width - pr}
                y1={y}
                y2={y}
                stroke="var(--grid)"
                strokeDasharray={idx === 0 ? undefined : "3 3"}
              />
              <text
                x={pl - 6}
                y={y + 3.5}
                textAnchor="end"
                fill="var(--axis)"
                fontSize="10"
                fontFamily="var(--mono)"
              >
                {formatPanelValue(tick, panel.unit, panel.metric, panel.decimals)}
              </text>
            </g>
          );
        })}

        {xTickIndices.map((idx, i) => {
          const ts = timestamps[idx];
          if (ts === undefined) return null;
          const x = timestamps.length === 1 ? pl + plotW / 2 : xOf(ts);
          return (
            <text
              key={`${idx}-${i}`}
              x={x}
              y={box.height - 4}
              textAnchor={i === 0 ? "start" : i === xTickIndices.length - 1 ? "end" : "middle"}
              fill="var(--axis)"
              fontSize="10"
              fontFamily="var(--mono)"
            >
              {formatTimeTick(ts)}
            </text>
          );
        })}

        {/* Threshold reference lines */}
        {typeof panel.warnThreshold === "number" &&
        panel.warnThreshold >= minVal &&
        panel.warnThreshold <= maxVal ? (
          <line
            x1={pl}
            x2={box.width - pr}
            y1={yOf(panel.warnThreshold)}
            y2={yOf(panel.warnThreshold)}
            stroke="var(--warn)"
            strokeWidth={1}
            strokeDasharray="4 3"
            opacity={0.75}
          />
        ) : null}
        {typeof panel.critThreshold === "number" &&
        panel.critThreshold >= minVal &&
        panel.critThreshold <= maxVal ? (
          <line
            x1={pl}
            x2={box.width - pr}
            y1={yOf(panel.critThreshold)}
            y2={yOf(panel.critThreshold)}
            stroke="var(--err)"
            strokeWidth={1}
            strokeDasharray="4 3"
            opacity={0.85}
          />
        ) : null}

        {panel.viz === "bar"
          ? timestamps.map((ts, tIdx) => {
              const stepW = Math.max(4, Math.min(20, plotW / Math.max(1, timestamps.length) - 2));
              const groupW = stepW;
              const barW = Math.max(2, groupW / Math.max(1, withPoints.length));
              return withPoints.map((s, sIdx) => {
                const ptMatch = s.points.find((p) => p.ts === ts);
                if (!ptMatch) return null;
                const x = xOf(ts) - groupW / 2 + sIdx * barW;
                const y = yOf(ptMatch.value);
                const h = Math.max(1.5, pt + plotH - y);
                return (
                  <rect
                    key={`${s.series_id}-${tIdx}`}
                    x={x}
                    y={y}
                    width={Math.max(1.5, barW - 0.5)}
                    height={h}
                    rx={Math.min(3, barW / 2)}
                    fill={palette[sIdx % palette.length]}
                    opacity={0.88}
                  />
                );
              });
            })
          : withPoints.map((s, idx) => {
              const firstPt = s.points[0];
              const lastPt = s.points[s.points.length - 1];
              if (!firstPt || !lastPt) return null;
              const color = palette[idx % palette.length]!;
              const pts = s.points.map((p) => `${xOf(p.ts).toFixed(1)},${yOf(p.value).toFixed(1)}`);
              const linePath = `M ${pts.join(" L ")}`;
              const firstX = xOf(firstPt.ts).toFixed(1);
              const lastX = xOf(lastPt.ts).toFixed(1);
              const baseY = (pt + plotH).toFixed(1);
              const areaPath = `${linePath} L ${lastX},${baseY} L ${firstX},${baseY} Z`;
              return (
                <g key={s.series_id}>
                  {panel.viz === "area" ? (
                    <path d={areaPath} fill={`url(#panel-grad-${uid}-${s.series_id}-${idx})`} />
                  ) : null}
                  <path
                    d={linePath}
                    fill="none"
                    stroke={color}
                    strokeWidth={1.8}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                  />
                  {s.points.length === 1 ? (
                    <circle cx={xOf(firstPt.ts)} cy={yOf(firstPt.value)} r={3.5} fill={color} />
                  ) : null}
                </g>
              );
            })}

        {hoverX !== null && hoverTS !== null ? (
          <g>
            <line
              x1={hoverX}
              x2={hoverX}
              y1={pt}
              y2={pt + plotH}
              stroke="var(--line-2)"
              strokeWidth={1}
              strokeDasharray="2 2"
            />
            {withPoints.map((s, idx) => {
              const ptMatch = s.points.find((p) => p.ts === hoverTS);
              if (!ptMatch) return null;
              return (
                <circle
                  key={s.series_id}
                  cx={xOf(ptMatch.ts)}
                  cy={yOf(ptMatch.value)}
                  r={3.5}
                  fill={palette[idx % palette.length]}
                  stroke="var(--surface)"
                  strokeWidth={1.5}
                />
              );
            })}
          </g>
        ) : null}
      </svg>

      {hoverX !== null && hoverTS !== null ? (
        <div
          className="pointer-events-none absolute top-1 z-20 min-w-[136px] rounded-lg border border-line bg-popover px-2.5 py-1.5 text-tiny text-popover-foreground shadow-md"
          style={{
            left: hoverX > box.width * 0.6 ? Math.max(6, hoverX - 156) : Math.min(box.width - 144, hoverX + 10),
          }}
        >
          <div className="mb-1 font-mono text-micro text-ink-4">{formatTimeTick(hoverTS)}</div>
          <div className="flex flex-col gap-0.5">
            {withPoints.slice(0, 5).map((s, idx) => {
              const ptMatch = s.points.find((p) => p.ts === hoverTS);
              if (!ptMatch) return null;
              return (
                <div key={s.series_id} className="flex items-center justify-between gap-2.5">
                  <span className="inline-flex min-w-0 items-center gap-1.5 truncate text-ink-2">
                    <i
                      className="size-2 flex-none rounded-full"
                      style={{ background: palette[idx % palette.length] }}
                    />
                    <span className="max-w-[90px] truncate">{seriesDisplayName(s)}</span>
                  </span>
                  <span className="font-mono font-medium tabular-nums text-ink">
                    {formatPanelValue(ptMatch.value, panel.unit, panel.metric, panel.decimals)}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      ) : null}
    </div>
  );
}

function polarToCartesian(cx: number, cy: number, radius: number, angleDeg: number) {
  const rad = (angleDeg * Math.PI) / 180;
  return {
    x: cx + radius * Math.cos(rad),
    y: cy + radius * Math.sin(rad),
  };
}

function describeArc(cx: number, cy: number, radius: number, startAngle: number, endAngle: number) {
  const start = polarToCartesian(cx, cy, radius, endAngle);
  const end = polarToCartesian(cx, cy, radius, startAngle);
  const largeArc = endAngle - startAngle <= 180 ? "0" : "1";
  return `M ${start.x.toFixed(2)} ${start.y.toFixed(2)} A ${radius.toFixed(2)} ${radius.toFixed(2)} 0 ${largeArc} 0 ${end.x.toFixed(2)} ${end.y.toFixed(2)}`;
}
