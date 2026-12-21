import { memo, useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { formatPanelValue, MONITORING_COLOR_PALETTES } from "@/lib/monitoringPanels";

export type MetricUnit = "percent" | "bytes" | "millicores" | "number";
const SERIES_COLORS = MONITORING_COLOR_PALETTES.default;
const LABEL_KEYS = ["pod", "container", "node", "agent_hostname", "host", "hostname", "cluster_name", "environment_name", "app_name", "workspace_name", "instance", "device", "interface"] as const;
const fmtTime = (ts: number) => new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

export const formatMetricValue = (value: number, unit: MetricUnit = "number"): string => formatPanelValue(value, unit);
export const seriesDisplayName = (series: QuerySeries): string => {
  const preferred = LABEL_KEYS.map((k) => series.labels[k]).find(Boolean) || series.target_id;
  return preferred ? (preferred.length > 28 ? `${preferred.slice(0, 25)}…` : preferred) : series.metric_name;
};

export function useBoxSize(minW: number, minH: number, initW = minW, initH = minH) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [size, setSize] = useState({ width: initW, height: initH });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setSize({ width: Math.max(minW, el.clientWidth), height: Math.max(minH, el.clientHeight) });
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [minW, minH]);
  return [ref, size] as const;
}

export const SeriesLegend = ({ series, palette = SERIES_COLORS, className, itemClassName }: {
  series: QuerySeries[]; palette?: readonly string[]; className?: string; itemClassName?: string;
}) => (
  <div className={cn("flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-ink-3", className)}>
    {series.map((s, idx) => <span key={s.series_id} className="inline-flex min-w-0 items-center gap-1.5"><i className="size-2 flex-none rounded-full" style={{ background: palette[idx % palette.length] }} /><span className={cn("truncate", itemClassName)}>{seriesDisplayName(s)}</span></span>)}
  </div>
);

export function buildSeriesPaths(points: { ts: number; value: number }[], xOf: (ts: number) => number, yOf: (v: number) => number, baseY: number) {
  const line = `M ${points.map((p) => `${xOf(p.ts).toFixed(1)},${yOf(p.value).toFixed(1)}`).join(" L ")}`;
  return { line, area: `${line} L ${xOf(points[points.length - 1]!.ts).toFixed(1)},${baseY.toFixed(1)} L ${xOf(points[0]!.ts).toFixed(1)},${baseY.toFixed(1)} Z` };
}

export function computeSeriesDomain(series: QuerySeries[], isPercent: boolean, minBound?: number, maxBound?: number, warn?: number, crit?: number) {
  const tsSet = new Set<number>();
  let [min, max] = [Infinity, -Infinity];
  for (const s of series) for (const p of s.points) { tsSet.add(p.ts); min = Math.min(min, p.value); max = Math.max(max, p.value); }
  if (typeof warn === "number") max = Math.max(max, warn);
  if (typeof crit === "number") max = Math.max(max, crit);
  const timestamps = Array.from(tsSet).sort((a, b) => a - b);
  if (!Number.isFinite(min) || !Number.isFinite(max)) return { timestamps, minVal: 0, maxVal: 100 };
  const lower = typeof minBound === "number" ? minBound : isPercent ? 0 : Math.min(0, min);
  let upper = typeof maxBound === "number" ? maxBound : max === lower ? (lower === 0 ? 1 : lower * 1.2) : max * 1.12;
  if (typeof maxBound !== "number" && isPercent) upper = Math.max(upper, Math.min(100, Math.ceil(max / 10) * 10 || 10));
  return { timestamps, minVal: lower, maxVal: upper <= lower ? lower + 1 : upper };
}

/** Interactive SVG line/area/bar plot shared by MetricChart and MonitoringPanelCard. */
export const TimeSeriesCanvas = memo(function TimeSeriesCanvas({
  series, viz = "line", palette = SERIES_COLORS, formatValue, isPercent = false, fixedHeight, minBound, maxBound, warnThreshold, critThreshold, compact = false, showArea,
}: {
  series: QuerySeries[]; viz?: "line" | "area" | "bar"; palette?: readonly string[]; formatValue: (v: number) => string;
  isPercent?: boolean; fixedHeight?: number; minBound?: number; maxBound?: number; warnThreshold?: number; critThreshold?: number; compact?: boolean; showArea?: boolean;
}) {
  const uid = useId();
  const [boxRef, box] = useBoxSize(fixedHeight ? 160 : 140, fixedHeight ?? 88, fixedHeight ? 160 : 280, fixedHeight ?? 148);
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);
  const [width, height] = [box.width, fixedHeight ?? box.height];
  const { timestamps, minVal, maxVal } = useMemo(() => computeSeriesDomain(series, isPercent, minBound, maxBound, warnThreshold, critThreshold), [series, isPercent, minBound, maxBound, warnThreshold, critThreshold]);
  const [pl, pr, pt, pb] = [fixedHeight ? 58 : compact ? 44 : 54, fixedHeight ? 12 : 10, fixedHeight ? 12 : 8, fixedHeight ? 24 : compact ? 18 : 22];
  const [plotW, plotH, minTS] = [Math.max(10, width - pl - pr), Math.max(10, height - pt - pb), timestamps[0] ?? 0];
  const [tsSpan, valSpan] = [Math.max(1, (timestamps[timestamps.length - 1] ?? 1) - minTS), Math.max(1e-9, maxVal - minVal)];
  const xOf = (ts: number) => pl + ((ts - minTS) / tsSpan) * plotW;
  const yOf = (val: number) => pt + plotH - ((Math.min(maxVal, Math.max(minVal, val)) - minVal) / valSpan) * plotH;

  const inspectClientX = useCallback((clientX: number, rect: DOMRect) => {
    const relX = ((clientX - rect.left) / Math.max(1, rect.width)) * width;
    if (relX < pl || relX > width - pr || timestamps.length === 0) return setHoverIndex(null);
    const targetTS = minTS + ((relX - pl) / plotW) * tsSpan;
    let [bestIdx, bestDist] = [0, Infinity];
    timestamps.forEach((ts, i) => { const d = Math.abs(ts - targetTS); if (d < bestDist) { bestDist = d; bestIdx = i; } });
    setHoverIndex(bestIdx);
  }, [width, pl, pr, plotW, minTS, tsSpan, timestamps]);

  const hoverTS = hoverIndex !== null ? (timestamps[hoverIndex] ?? null) : null;
  const hoverX = hoverTS !== null ? xOf(hoverTS) : null;
  const xTicks = timestamps.length <= 1 ? [0] : compact ? [0, timestamps.length - 1] : [0, Math.floor((timestamps.length - 1) / 2), timestamps.length - 1];
  const fillArea = showArea ?? viz === "area";
  const hoverEntries = hoverTS === null ? [] : series.slice(0, 6).flatMap((s, idx) => { const m = s.points.find((p) => p.ts === hoverTS); return m ? [{ s, pt: m, color: palette[idx % palette.length]! }] : []; });
  const groupW = Math.max(4, Math.min(20, plotW / Math.max(1, timestamps.length) - 2));
  const barW = Math.max(2, groupW / Math.max(1, series.length));

  return (
    <div ref={boxRef} className="relative min-h-0 min-w-0 flex-1 select-none overflow-hidden">
      <svg
        width="100%" height={height} viewBox={`0 0 ${width} ${height}`} className="block max-w-full touch-pan-y"
        onPointerLeave={(e) => { if (e.pointerType === "mouse") setHoverIndex(null); }}
        onPointerDown={(e) => inspectClientX(e.clientX, e.currentTarget.getBoundingClientRect())}
        onPointerMove={(e) => { if (fixedHeight || e.pointerType === "mouse" || e.buttons > 0) inspectClientX(e.clientX, e.currentTarget.getBoundingClientRect()); }}
      >
        {fillArea ? <defs>{series.map((s, idx) => <linearGradient key={s.series_id} id={`mc-g-${uid}-${idx}`} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={palette[idx % palette.length]} stopOpacity="0.24" /><stop offset="100%" stopColor={palette[idx % palette.length]} stopOpacity="0.01" /></linearGradient>)}</defs> : null}
        {[0, 0.5, 1].map((r, idx) => { const tick = minVal + (maxVal - minVal) * r; const y = yOf(tick); return <g key={idx}><line x1={pl} x2={width - pr} y1={y} y2={y} stroke="var(--grid)" strokeDasharray={idx === 0 ? undefined : "3 3"} /><text x={pl - 6} y={y + 3.5} textAnchor="end" fill="var(--axis)" fontSize="10" fontFamily="var(--mono)">{formatValue(tick)}</text></g>; })}
        {xTicks.map((idx, i) => timestamps[idx] === undefined ? null : <text key={`${idx}-${i}`} x={timestamps.length === 1 ? pl + plotW / 2 : xOf(timestamps[idx]!)} y={height - (fixedHeight ? 6 : 4)} textAnchor={i === 0 ? "start" : i === xTicks.length - 1 ? "end" : "middle"} fill="var(--axis)" fontSize="10" fontFamily="var(--mono)">{fmtTime(timestamps[idx]!)}</text>)}
        {([[warnThreshold, "var(--warn)", 0.75], [critThreshold, "var(--err)", 0.85]] as const).map(([v, stroke, op], i) => typeof v === "number" && v >= minVal && v <= maxVal ? <line key={i} x1={pl} x2={width - pr} y1={yOf(v)} y2={yOf(v)} stroke={stroke} strokeWidth={1} strokeDasharray="4 3" opacity={op} /> : null)}
        {viz === "bar"
          ? timestamps.map((ts, tIdx) => series.map((s, sIdx) => { const m = s.points.find((p) => p.ts === ts); if (!m) return null; const y = yOf(m.value); return <rect key={`${s.series_id}-${tIdx}`} x={xOf(ts) - groupW / 2 + sIdx * barW} y={y} width={Math.max(1.5, barW - 0.5)} height={Math.max(1.5, pt + plotH - y)} rx={Math.min(3, barW / 2)} fill={palette[sIdx % palette.length]} opacity={0.88} />; }))
          : series.map((s, idx) => { if (!s.points.length) return null; const color = palette[idx % palette.length]!; const { line, area } = buildSeriesPaths(s.points, xOf, yOf, pt + plotH); return <g key={s.series_id}>{fillArea ? <path d={area} fill={`url(#mc-g-${uid}-${idx})`} /> : null}<path d={line} fill="none" stroke={color} strokeWidth={1.8} strokeLinejoin="round" strokeLinecap="round" />{s.points.length === 1 ? <circle cx={xOf(s.points[0]!.ts)} cy={yOf(s.points[0]!.value)} r={3.5} fill={color} /> : null}</g>; })}
        {hoverX !== null && hoverTS !== null ? <g><line x1={hoverX} x2={hoverX} y1={pt} y2={pt + plotH} stroke="var(--line-2)" strokeWidth={1} strokeDasharray="2 2" />{hoverEntries.map(({ s, pt: p, color }) => <circle key={s.series_id} cx={xOf(p.ts)} cy={yOf(p.value)} r={3.5} fill={color} stroke="var(--surface)" strokeWidth={1.5} />)}</g> : null}
      </svg>
      {hoverX !== null && hoverTS !== null ? (
        <div className="pointer-events-none absolute top-2 z-20 min-w-[136px] rounded-lg border border-line bg-popover px-2.5 py-1.5 text-tiny text-popover-foreground shadow-md" style={{ left: hoverX > width * 0.6 ? Math.max(6, hoverX - 160) : Math.min(width - 148, hoverX + 10) }}>
          <div className="mb-1 font-mono text-micro text-ink-4">{fmtTime(hoverTS)}</div>
          <div className="flex flex-col gap-0.5">{hoverEntries.map(({ s, pt: p, color }) => <div key={s.series_id} className="flex items-center justify-between gap-2.5"><span className="inline-flex min-w-0 items-center gap-1.5 truncate text-ink-2"><i className="size-2 flex-none rounded-full" style={{ background: color }} /><span className="max-w-[96px] truncate">{seriesDisplayName(s)}</span></span><span className="font-mono font-medium tabular-nums text-ink">{formatValue(p.value)}</span></div>)}</div>
        </div>
      ) : null}
    </div>
  );
});

export const MetricChart = memo(function MetricChart({ title, series, unit = "number", loading = false, height = 188, className, action }: {
  title: string; series: QuerySeries[]; unit?: MetricUnit; loading?: boolean; height?: number; className?: string; action?: ReactNode;
}) {
  const { t } = useI18n();
  const visibleSeries = useMemo(() => series.filter((s) => s.points.length > 0).slice(0, 6), [series]);
  const formatValue = useCallback((v: number) => formatMetricValue(v, unit), [unit]);
  const latestSummary = useMemo(() => (visibleSeries.length === 0 ? null : formatMetricValue(visibleSeries.reduce((acc, s) => acc + (s.points[s.points.length - 1]?.value ?? s.latest), 0) / visibleSeries.length, unit)), [visibleSeries, unit]);

  return (
    <Card className={cn("flex min-w-0 flex-col transition-shadow duration-150 hover:shadow-sm", className)}>
      <CardHeader className="flex flex-row items-center justify-between gap-2 pb-2">
        <div className="flex min-w-0 items-center gap-2.5"><CardTitle className="truncate text-body font-medium">{title}</CardTitle>{latestSummary ? <span className="font-mono text-body font-semibold text-ink">{latestSummary}</span> : null}</div>
        {action ? <div className="flex flex-none items-center gap-1.5">{action}</div> : null}
      </CardHeader>
      <CardContent className="flex min-w-0 flex-1 flex-col pt-0">
        {visibleSeries.length > 0 ? <SeriesLegend series={visibleSeries} className="mb-2" /> : null}
        {loading && visibleSeries.length === 0 ? <div className="grid place-items-center" style={{ height }}><MosaicSpinner size={18} label={t("common.loading")} /></div>
          : visibleSeries.length === 0 ? <div className="grid place-items-center rounded-lg border border-dashed border-line-soft bg-surface-2/50 text-small text-ink-4" style={{ height }}>{t("monitoring.chart.empty")}</div>
          : <TimeSeriesCanvas series={visibleSeries} formatValue={formatValue} isPercent={unit === "percent"} fixedHeight={height} showArea={visibleSeries.length <= 2} />}
      </CardContent>
    </Card>
  );
});
