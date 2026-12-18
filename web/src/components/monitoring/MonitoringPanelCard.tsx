import { memo, useCallback, useId, useMemo, type ReactNode } from "react";
import { Activity, SlidersHorizontal } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { buildSeriesPaths, computeSeriesDomain, SeriesLegend, seriesDisplayName, TimeSeriesCanvas, useBoxSize } from "@/components/monitoring/MetricChart";
import { Button } from "@/components/ui/button";
import { useMonitoringPanelQuery } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import {
  MONITORING_COLOR_PALETTES, computeSeriesSummary, formatPanelValue, getPanelTargetIds,
  resolvePanelUnit, thresholdTone, type MonitoringFilterState, type MonitoringPanelConfig, type MonitoringRangePreset,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

export interface MonitoringPanelCardProps {
  panel: MonitoringPanelConfig; variant?: "console" | "dashboard"; widgetSize?: WidgetSize; globalRange?: MonitoringRangePreset;
  globalFilter?: MonitoringFilterState; refreshTick?: number; targetNameMap?: Map<string, string>; previewSeries?: QuerySeries[];
  headerActions?: ReactNode; onConfigure?: () => void; className?: string;
}

type Tone = "ok" | "warn" | "err" | "neutral";
const TONE_TEXT: Record<Tone, string> = { ok: "text-ok", warn: "text-warn", err: "text-err", neutral: "text-ink" };
const TONE_DOT: Record<Tone, string> = { ok: "bg-ok", warn: "bg-warn", err: "bg-err", neutral: "bg-brand-500" };
const toneColor = (tone: Tone, base: string) => (tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : base);
const clampRatio = (v: number, min: number, max: number) => Math.min(1, Math.max(0, (v - min) / Math.max(1e-9, max - min)));

function describeArc(cx: number, cy: number, r: number, startDeg: number, endDeg: number) {
  const pt = (deg: number) => ({ x: cx + r * Math.cos((deg * Math.PI) / 180), y: cy + r * Math.sin((deg * Math.PI) / 180) });
  const [s, e] = [pt(endDeg), pt(startDeg)];
  return `M ${s.x.toFixed(2)} ${s.y.toFixed(2)} A ${r.toFixed(2)} ${r.toFixed(2)} 0 ${endDeg - startDeg <= 180 ? "0" : "1"} 0 ${e.x.toFixed(2)} ${e.y.toFixed(2)}`;
}

const GaugeArc = ({ cx, cy, r, start, sweep, ratio, width, color, animated }: {
  cx: number; cy: number; r: number; start: number; sweep: number; ratio: number; width: number; color: string; animated?: boolean;
}) => (
  <>
    <path d={describeArc(cx, cy, r, start, start + sweep)} fill="none" stroke="var(--surface-3)" strokeWidth={width} strokeLinecap="round" />
    {ratio > 0.005 ? <path d={describeArc(cx, cy, r, start, start + sweep * ratio)} fill="none" stroke={color} strokeWidth={width} strokeLinecap="round" className={animated ? "transition-all duration-500 ease-ease motion-reduce:transition-none" : undefined} /> : null}
  </>
);

const ProgressBar = ({ pct, color, className }: { pct: number; color: string; className?: string }) => (
  <div className={cn("w-full overflow-hidden rounded-full bg-surface-3", className)}><div className="h-full rounded-full transition-all duration-300 ease-ease motion-reduce:transition-none" style={{ width: `${pct}%`, background: color }} /></div>
);

/** Unified monitoring visualization card shared by Console widgets and Monitoring dashboards. */
export const MonitoringPanelCard = memo(function MonitoringPanelCard({
  panel, variant = "dashboard", widgetSize, globalRange = "1h", globalFilter, refreshTick = 0,
  targetNameMap, previewSeries, headerActions, onConfigure, className,
}: MonitoringPanelCardProps) {
  const { t } = useI18n();
  const session = useSession();
  const ws = session.config.workspaceId ?? "";
  const canRead = session.can("infra.read");
  const query = useMonitoringPanelQuery(session.config, ws, panel, globalRange, refreshTick, previewSeries === undefined && canRead, variant === "console", globalFilter ?? null);

  const rawSeries = previewSeries ?? query.result?.series ?? [];
  const visibleSeries = useMemo(() => rawSeries.slice(0, Math.max(1, panel.seriesLimit || 6)), [rawSeries, panel.seriesLimit]);
  const withPoints = useMemo(() => visibleSeries.filter((s) => s.points.length > 0), [visibleSeries]);
  const palette = MONITORING_COLOR_PALETTES[panel.colorScheme] ?? MONITORING_COLOR_PALETTES.default;
  const resolvedUnit = resolvePanelUnit(panel.unit, panel.metric);
  const summary = useMemo(() => computeSeriesSummary(visibleSeries, panel.agg), [visibleSeries, panel.agg]);
  const tone = thresholdTone(summary?.value, panel.warnThreshold, panel.critThreshold);
  const fmt = useCallback((v: number, dec = panel.decimals) => formatPanelValue(v, panel.unit, panel.metric, dec), [panel.unit, panel.metric, panel.decimals]);
  const [formattedSummary, accentColor] = [summary ? fmt(summary.value) : "—", toneColor(tone, palette[0]!)];
  const gaugeMin = panel.min ?? 0;
  const gaugeMax = panel.max !== undefined && panel.max > gaugeMin ? panel.max : (resolvedUnit === "percent" ? 100 : Math.max(100, (summary?.max ?? 100) * 1.2));
  const gaugeRatio = summary ? clampRatio(summary.value, gaugeMin, gaugeMax) : 0;

  const targetBadge = useMemo(() => {
    const ids = getPanelTargetIds(panel);
    if (ids.length === 0 || panel.targetKind === "all") return null;
    const name = targetNameMap?.get(`${panel.targetKind === "container" ? "app" : panel.targetKind}:${ids[0]}`);
    return name ? (ids.length > 1 ? `${name} +${ids.length - 1}` : name) : null;
  }, [panel, targetNameMap]);

  const isConsole = variant === "console";
  const isCompactSquare = isConsole && widgetSize === "2x2";
  const isSeriesViz = panel.viz === "line" || panel.viz === "area" || panel.viz === "bar";
  const wrapperClass = cn("relative flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden", isConsole ? "p-3" : "rounded-[18px] border border-line bg-surface p-3.5 transition-[border-color,box-shadow] duration-150 hover:border-line-2 hover:shadow-sm", className);

  if (isConsole && (widgetSize === "1x1" || widgetSize === "2x1")) {
    const isOne = widgetSize === "1x1";
    const emptyLoading = query.loading && visibleSeries.length === 0;
    return (
      <div className={wrapperClass}>
        <div className={cn("flex min-w-0 items-center justify-between", isOne ? "gap-1 pr-6" : "gap-2 pr-12")}>
          <span className={cn("truncate font-medium", isOne ? "text-[11px] text-ink-3" : "text-tiny text-ink-2")}>{panel.title}</span>
          {isOne ? <span className={cn("size-1.5 flex-none rounded-full", TONE_DOT[tone])} aria-hidden="true" /> : targetBadge ? <span className="max-w-[84px] flex-none truncate rounded-pill bg-surface-3 px-1.5 py-0.5 text-[10px] text-ink-3">{targetBadge}</span> : null}
        </div>
        {isOne ? (
          <div className="mt-auto flex min-h-0 flex-1 flex-col justify-end gap-1.5 pt-1">
            {emptyLoading ? <div className="h-5 w-12 animate-pulse-soft rounded-sm bg-surface-3" />
              : panel.viz === "gauge" ? <div className="flex flex-col items-center justify-center"><svg width={80} height={38} viewBox="0 0 80 38" className="overflow-visible"><GaugeArc cx={40} cy={32} r={24} start={-180} sweep={180} ratio={gaugeRatio} width={6} color={accentColor} /></svg><div className="-mt-1 truncate font-mono text-small font-semibold tabular-nums text-ink">{formattedSummary}</div></div>
              : <><div className={cn("truncate font-mono text-heading-sm font-semibold tabular-nums leading-none", TONE_TEXT[tone])}>{formattedSummary}</div>{visibleSeries.length > 0 ? <SparklineSVG series={visibleSeries} color={palette[0]!} height={22} filled={panel.viz === "area"} /> : null}</>}
          </div>
        ) : (
          <div className="mt-1 flex min-h-0 flex-1 items-center gap-3">
            <div className={cn("min-w-0 flex-none font-mono text-title-lg font-semibold tabular-nums leading-none", TONE_TEXT[tone])}>{emptyLoading ? "…" : formattedSummary}</div>
            <div className="min-w-0 flex-1">{panel.viz === "gauge" ? <ProgressBar pct={gaugeRatio * 100} color={accentColor} className="h-2.5" /> : visibleSeries.length > 0 ? <SparklineSVG series={visibleSeries} color={palette[0]!} height={34} filled={panel.viz === "area" || panel.viz === "stat"} /> : <div className="h-[34px] rounded-lg border border-dashed border-line-soft bg-surface-2/40" />}</div>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className={wrapperClass}>
      <div className={cn("flex flex-none items-center justify-between gap-2", isConsole && "pr-12")}>
        <div className="flex min-w-0 items-center gap-2"><span className={cn("size-1.5 flex-none rounded-full", TONE_DOT[tone])} aria-hidden="true" /><h3 className="m-0 min-w-0 truncate text-body font-semibold text-ink">{panel.title}</h3>{targetBadge ? <span className="hidden max-w-[110px] flex-none truncate rounded-pill bg-surface-3 px-2 py-0.5 text-[10px] font-medium text-ink-3 desk:inline-block">{targetBadge}</span> : null}</div>
        <div className="flex flex-none items-center gap-1.5">{isSeriesViz && summary ? <span className={cn("font-mono text-body font-semibold tabular-nums", TONE_TEXT[tone])}>{formattedSummary}</span> : null}{headerActions}</div>
      </div>
      {panel.legend && visibleSeries.length > 0 && !isCompactSquare && isSeriesViz ? <SeriesLegend series={visibleSeries.slice(0, 5)} palette={palette} className="mt-1.5 flex-none" itemClassName="max-w-[130px]" /> : null}
      <div className="mt-2 flex min-h-0 flex-1 flex-col">
        {(!canRead && previewSeries === undefined) || (visibleSeries.length === 0 && !query.loading) ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-line-soft bg-surface-2/40 p-3 text-center">
            <Activity className="h-4 w-4 text-ink-4" /><span className="text-tiny text-ink-4">{t("monitoring.chart.empty")}</span>
            {canRead && onConfigure ? <Button size="sm" variant="ghost" onClick={onConfigure}><SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />{t("monitoring.panel.configure")}</Button> : null}
          </div>
        ) : query.loading && visibleSeries.length === 0 ? (
          <div className="grid flex-1 place-items-center"><MosaicSpinner size={18} label={t("common.loading")} /></div>
        ) : panel.viz === "stat" ? (
          <div className="console-inset-tile flex min-h-0 flex-1 flex-col justify-between rounded-2xl p-3">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div className={cn("truncate font-mono font-semibold tabular-nums leading-none tracking-tight", isCompactSquare ? "text-heading-sm" : "text-heading", TONE_TEXT[tone])}>{formattedSummary}</div>
              {summary && !isCompactSquare ? <div className="flex flex-none items-center gap-2 font-mono text-[10px] text-ink-3"><span>{t("monitoring.explorer.agg.min")} {fmt(summary.min)}</span><span>{t("monitoring.explorer.agg.max")} {fmt(summary.max)}</span></div> : null}
            </div>
            <div className="mt-2 min-h-[28px] flex-1"><SparklineSVG series={visibleSeries} color={accentColor} height={isCompactSquare ? 40 : 58} filled /></div>
          </div>
        ) : panel.viz === "gauge" ? (
          <GaugeBody ratio={gaugeRatio} formatted={formattedSummary} minLabel={fmt(gaugeMin, 0)} maxLabel={fmt(gaugeMax, 0)} strokeColor={accentColor} />
        ) : panel.viz === "table" || withPoints.length === 0 ? (
          <TableBody panel={panel} series={visibleSeries} color={palette[0]!} fmt={fmt} />
        ) : (
          <TimeSeriesCanvas series={withPoints} viz={panel.viz} palette={palette} formatValue={fmt} isPercent={resolvedUnit === "percent"} minBound={panel.min} maxBound={panel.max} warnThreshold={panel.warnThreshold} critThreshold={panel.critThreshold} compact={isCompactSquare} />
        )}
      </div>
    </div>
  );
});

function GaugeBody({ ratio, formatted, minLabel, maxLabel, strokeColor }: { ratio: number; formatted: string; minLabel: string; maxLabel: string; strokeColor: string }) {
  const [boxRef, size] = useBoxSize(110, 84, 180, 120);
  const r = Math.max(26, Math.min(size.width * 0.34, size.height * 0.56));
  const [cx, cy] = [size.width / 2, Math.min(size.height * 0.72, size.height - 16)];
  return (
    <div ref={boxRef} className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden">
      <svg viewBox={`0 0 ${size.width} ${size.height}`} width="100%" height={size.height} className="block max-w-full">
        <GaugeArc cx={cx} cy={cy} r={r} start={-210} sweep={240} ratio={ratio} width={Math.max(7, Math.min(13, r * 0.22))} color={strokeColor} animated />
        <text x={cx} y={cy - 2} textAnchor="middle" fill="var(--ink)" fontSize={r > 44 ? 18 : 14} fontWeight={600} fontFamily="var(--mono)">{formatted}</text>
        <text x={cx - r * 0.72} y={cy + r * 0.56} textAnchor="middle" fill="var(--ink-4)" fontSize="10" fontFamily="var(--mono)">{minLabel}</text>
        <text x={cx + r * 0.72} y={cy + r * 0.56} textAnchor="middle" fill="var(--ink-4)" fontSize="10" fontFamily="var(--mono)">{maxLabel}</text>
      </svg>
    </div>
  );
}

function TableBody({ panel, series, color, fmt }: { panel: MonitoringPanelConfig; series: QuerySeries[]; color: string; fmt: (v: number) => string }) {
  const sorted = useMemo(() => series.map((s) => { const last = s.points[s.points.length - 1]?.value; return { s, val: typeof last === "number" && Number.isFinite(last) ? last : s.latest }; }).sort((a, b) => b.val - a.val), [series]);
  const maxVal = Math.max(1e-9, panel.max ?? Math.max(...sorted.map((i) => Math.abs(i.val))));
  return (
    <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto pr-0.5">
      {sorted.map(({ s, val }) => { const tone = thresholdTone(val, panel.warnThreshold, panel.critThreshold); return (
        <div key={s.series_id} className="console-inset-tile flex min-w-0 flex-col gap-1 rounded-xl px-2.5 py-1.5">
          <div className="flex min-w-0 items-center justify-between gap-2 text-tiny"><span className="min-w-0 truncate font-medium text-ink">{seriesDisplayName(s)}</span><span className={cn("flex-none font-mono font-semibold tabular-nums", TONE_TEXT[tone])}>{fmt(val)}</span></div>
          <ProgressBar pct={Math.min(100, Math.max(4, (Math.abs(val) / maxVal) * 100))} color={toneColor(tone, color)} className="h-1.5" />
        </div>
      ); })}
    </div>
  );
}

function SparklineSVG({ series, color, height, filled = false }: { series: QuerySeries[]; color: string; height: number; filled?: boolean }) {
  const gradId = useId();
  const points = series[0]?.points ?? [];
  if (points.length === 0) return null;
  const [w, pad] = [160, 2];
  const { minVal, maxVal } = computeSeriesDomain([series[0]!], false, Math.min(...points.map((p) => p.value)), Math.max(...points.map((p) => p.value)));
  const [minTS, tsSpan, span] = [points[0]!.ts, Math.max(1, points[points.length - 1]!.ts - points[0]!.ts), Math.max(1e-9, maxVal - minVal)];
  const { line, area } = buildSeriesPaths(points, (ts) => (points.length === 1 ? w / 2 : pad + ((ts - minTS) / tsSpan) * (w - pad * 2)), (v) => height - pad - ((v - minVal) / span) * (height - pad * 2), height - pad);
  return (
    <svg viewBox={`0 0 ${w} ${height}`} preserveAspectRatio="none" className="block h-full w-full overflow-visible">
      {filled ? <defs><linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={color} stopOpacity="0.28" /><stop offset="100%" stopColor={color} stopOpacity="0.02" /></linearGradient></defs> : null}
      {filled && points.length > 1 ? <path d={area} fill={`url(#${gradId})`} /> : null}
      <path d={line} fill="none" stroke={color} strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}
