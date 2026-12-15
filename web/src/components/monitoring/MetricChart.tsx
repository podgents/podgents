import { useEffect, useMemo, useRef, useState } from "react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { cn } from "@/lib/cn";

export type MetricUnit = "percent" | "bytes" | "millicores" | "number";

const SERIES_COLORS = [
  "var(--chart-1)",
  "var(--chart-2)",
  "var(--chart-3)",
  "var(--sky)",
  "var(--amber)",
  "var(--plum)",
];

const PL = 58;
const PR = 12;
const PT = 12;
const PB = 24;
const HEIGHT = 188;
const MIN_WIDTH = 160;

export function formatMetricValue(value: number, unit: MetricUnit = "number"): string {
  if (!Number.isFinite(value)) return "—";
  if (unit === "percent") return `${value.toFixed(1)}%`;
  if (unit === "millicores") {
    return value >= 1000 ? `${(value / 1000).toFixed(2)} core` : `${Math.round(value)} m`;
  }
  if (unit === "bytes") {
    const abs = Math.abs(value);
    if (abs >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(2)} GiB`;
    if (abs >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MiB`;
    if (abs >= 1024) return `${(value / 1024).toFixed(1)} KiB`;
    return `${Math.round(value)} B`;
  }
  if (Math.abs(value) >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`;
  if (Math.abs(value) >= 1_000) return `${(value / 1_000).toFixed(1)}k`;
  return Number.isInteger(value) ? String(value) : value.toFixed(2);
}

export function seriesDisplayName(series: QuerySeries): string {
  const preferred =
    series.labels.pod ||
    series.labels.container ||
    series.labels.node ||
    series.labels.agent_hostname ||
    series.labels.host ||
    series.labels.hostname ||
    series.labels.cluster_name ||
    series.labels.environment_name ||
    series.labels.app_name ||
    series.labels.workspace_name ||
    series.labels.instance ||
    series.labels.device ||
    series.labels.interface ||
    series.target_id;
  if (preferred) return preferred.length > 28 ? `${preferred.slice(0, 25)}…` : preferred;
  return series.metric_name;
}

export function MetricChart({
  title,
  series,
  unit = "number",
  loading = false,
  height = HEIGHT,
  className,
  action,
}: {
  title: string;
  series: QuerySeries[];
  unit?: MetricUnit;
  loading?: boolean;
  height?: number;
  className?: string;
  action?: React.ReactNode;
}) {
  const { t } = useI18n();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(MIN_WIDTH);
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => setWidth(Math.max(MIN_WIDTH, el.clientWidth));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const visibleSeries = useMemo(() => series.filter((s) => s.points.length > 0).slice(0, 6), [series]);

  const { timestamps, minVal, maxVal } = useMemo(() => {
    const tsSet = new Set<number>();
    let min = Infinity;
    let max = -Infinity;
    for (const s of visibleSeries) {
      for (const p of s.points) {
        tsSet.add(p.ts);
        if (p.value < min) min = p.value;
        if (p.value > max) max = p.value;
      }
    }
    const sorted = Array.from(tsSet).sort((a, b) => a - b);
    if (!Number.isFinite(min) || !Number.isFinite(max)) {
      return { timestamps: sorted, minVal: 0, maxVal: 100 };
    }
    const lower = unit === "percent" ? 0 : Math.min(0, min);
    let upper = max === lower ? (lower === 0 ? 1 : lower * 1.2) : max * 1.12;
    if (unit === "percent") upper = Math.max(upper, Math.min(100, Math.ceil(max / 10) * 10 || 10));
    return { timestamps: sorted, minVal: lower, maxVal: upper };
  }, [visibleSeries, unit]);

  const plotW = Math.max(10, width - PL - PR);
  const plotH = Math.max(10, height - PT - PB);
  const minTS = timestamps[0] ?? 0;
  const maxTS = timestamps[timestamps.length - 1] ?? 1;
  const tsSpan = Math.max(1, maxTS - minTS);
  const valSpan = Math.max(1e-9, maxVal - minVal);

  const xOf = (ts: number) => PL + ((ts - minTS) / tsSpan) * plotW;
  const yOf = (val: number) => PT + plotH - ((val - minVal) / valSpan) * plotH;

  const latestSummary = useMemo(() => {
    if (visibleSeries.length === 0) return null;
    const values = visibleSeries.map((s) => s.points[s.points.length - 1]?.value ?? s.latest);
    const avg = values.reduce((a, b) => a + b, 0) / values.length;
    return formatMetricValue(avg, unit);
  }, [visibleSeries, unit]);

  const hoverTS = hoverIndex !== null ? timestamps[hoverIndex] ?? null : null;
  const hoverX = hoverTS !== null ? xOf(hoverTS) : null;

  const yTicks = [0, 0.5, 1].map((ratio) => minVal + (maxVal - minVal) * ratio);
  const xTickIndices =
    timestamps.length <= 1
      ? [0]
      : [0, Math.floor((timestamps.length - 1) / 2), timestamps.length - 1];

  const formatTimeTick = (ts: number) => {
    const d = new Date(ts);
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  };

  return (
    <Card className={cn("flex min-w-0 flex-col transition-shadow duration-150 hover:shadow-sm", className)}>
      <CardHeader className="flex flex-row items-center justify-between gap-2 pb-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <CardTitle className="truncate text-body font-medium">{title}</CardTitle>
          {latestSummary ? (
            <span className="font-mono text-body font-semibold text-ink">{latestSummary}</span>
          ) : null}
        </div>
        {action ? <div className="flex flex-none items-center gap-1.5">{action}</div> : null}
      </CardHeader>

      <CardContent className="flex min-w-0 flex-1 flex-col pt-0">
        {visibleSeries.length > 0 ? (
          <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-ink-3">
            {visibleSeries.map((s, idx) => (
              <span key={s.series_id} className="inline-flex min-w-0 items-center gap-1.5">
                <i
                  className="size-2 flex-none rounded-full"
                  style={{ background: SERIES_COLORS[idx % SERIES_COLORS.length] }}
                />
                <span className="truncate">{seriesDisplayName(s)}</span>
              </span>
            ))}
          </div>
        ) : null}

        <div ref={containerRef} className="relative min-w-0 flex-1 select-none overflow-hidden">
          {loading && visibleSeries.length === 0 ? (
            <div className="grid place-items-center" style={{ height }}>
              <MosaicSpinner size={18} label={t("common.loading")} />
            </div>
          ) : visibleSeries.length === 0 ? (
            <div
              className="grid place-items-center rounded-lg border border-dashed border-line-soft bg-surface-2/50 text-small text-ink-4"
              style={{ height }}
            >
              {t("monitoring.chart.empty")}
            </div>
          ) : (
            <>
              <svg
                width="100%"
                height={height}
                viewBox={`0 0 ${width} ${height}`}
                className="block max-w-full"
                onPointerLeave={(event) => {
                  if (event.pointerType === "mouse") setHoverIndex(null);
                }}
                onPointerDown={(event) => {
                  const rect = event.currentTarget.getBoundingClientRect();
                  const relX = ((event.clientX - rect.left) / Math.max(1, rect.width)) * width;
                  if (relX < PL || relX > width - PR || timestamps.length === 0) {
                    setHoverIndex(null);
                    return;
                  }
                  const ratio = (relX - PL) / plotW;
                  const targetTS = minTS + ratio * tsSpan;
                  let bestIdx = 0;
                  let bestDist = Infinity;
                  for (let i = 0; i < timestamps.length; i++) {
                    const ts = timestamps[i];
                    if (ts === undefined) continue;
                    const dist = Math.abs(ts - targetTS);
                    if (dist < bestDist) {
                      bestDist = dist;
                      bestIdx = i;
                    }
                  }
                  setHoverIndex(bestIdx);
                }}
                onPointerMove={(event) => {
                  const rect = event.currentTarget.getBoundingClientRect();
                  const relX = ((event.clientX - rect.left) / Math.max(1, rect.width)) * width;
                  if (relX < PL || relX > width - PR || timestamps.length === 0) {
                    setHoverIndex(null);
                    return;
                  }
                  const ratio = (relX - PL) / plotW;
                  const targetTS = minTS + ratio * tsSpan;
                  let bestIdx = 0;
                  let bestDist = Infinity;
                  for (let i = 0; i < timestamps.length; i++) {
                    const ts = timestamps[i];
                    if (ts === undefined) continue;
                    const dist = Math.abs(ts - targetTS);
                    if (dist < bestDist) {
                      bestDist = dist;
                      bestIdx = i;
                    }
                  }
                  setHoverIndex(bestIdx);
                }}
              >
                <defs>
                  {visibleSeries.map((s, idx) => (
                    <linearGradient key={s.series_id} id={`mc-grad-${s.series_id}-${idx}`} x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={SERIES_COLORS[idx % SERIES_COLORS.length]} stopOpacity="0.22" />
                      <stop offset="100%" stopColor={SERIES_COLORS[idx % SERIES_COLORS.length]} stopOpacity="0.01" />
                    </linearGradient>
                  ))}
                </defs>

                {yTicks.map((tick, idx) => {
                  const y = yOf(tick);
                  return (
                    <g key={idx}>
                      <line
                        x1={PL}
                        x2={width - PR}
                        y1={y}
                        y2={y}
                        stroke="var(--grid)"
                        strokeDasharray={idx === 0 ? undefined : "3 3"}
                      />
                      <text
                        x={PL - 6}
                        y={y + 3.5}
                        textAnchor="end"
                        fill="var(--axis)"
                        fontSize="10"
                        fontFamily="var(--mono)"
                      >
                        {formatMetricValue(tick, unit)}
                      </text>
                    </g>
                  );
                })}

                {xTickIndices.map((idx, i) => {
                  const ts = timestamps[idx];
                  if (ts === undefined) return null;
                  const x = timestamps.length === 1 ? PL + plotW / 2 : xOf(ts);
                  return (
                    <text
                      key={`${idx}-${i}`}
                      x={x}
                      y={height - 6}
                      textAnchor={i === 0 ? "start" : i === xTickIndices.length - 1 ? "end" : "middle"}
                      fill="var(--axis)"
                      fontSize="10"
                      fontFamily="var(--mono)"
                    >
                      {formatTimeTick(ts)}
                    </text>
                  );
                })}

                {visibleSeries.map((s, idx) => {
                  const firstPt = s.points[0];
                  const lastPt = s.points[s.points.length - 1];
                  if (!firstPt || !lastPt) return null;
                  const color = SERIES_COLORS[idx % SERIES_COLORS.length];
                  const pts = s.points.map((p) => `${xOf(p.ts).toFixed(1)},${yOf(p.value).toFixed(1)}`);
                  const linePath = `M ${pts.join(" L ")}`;
                  const firstX = xOf(firstPt.ts).toFixed(1);
                  const lastX = xOf(lastPt.ts).toFixed(1);
                  const baseY = (PT + plotH).toFixed(1);
                  const areaPath = `${linePath} L ${lastX},${baseY} L ${firstX},${baseY} Z`;
                  return (
                    <g key={s.series_id}>
                      {visibleSeries.length <= 2 ? (
                        <path d={areaPath} fill={`url(#mc-grad-${s.series_id}-${idx})`} />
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
                        <circle
                          cx={xOf(firstPt.ts)}
                          cy={yOf(firstPt.value)}
                          r={3.5}
                          fill={color}
                        />
                      ) : null}
                    </g>
                  );
                })}

                {hoverX !== null && hoverTS !== null ? (
                  <g>
                    <line
                      x1={hoverX}
                      x2={hoverX}
                      y1={PT}
                      y2={PT + plotH}
                      stroke="var(--line-2)"
                      strokeWidth={1}
                      strokeDasharray="2 2"
                    />
                    {visibleSeries.map((s, idx) => {
                      const pt = s.points.find((p) => p.ts === hoverTS);
                      if (!pt) return null;
                      return (
                        <circle
                          key={s.series_id}
                          cx={xOf(pt.ts)}
                          cy={yOf(pt.value)}
                          r={3.5}
                          fill={SERIES_COLORS[idx % SERIES_COLORS.length]}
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
                  className="pointer-events-none absolute top-2 z-10 min-w-[140px] rounded-lg border border-line bg-popover px-2.5 py-2 text-tiny text-popover-foreground shadow-md transition-opacity duration-150"
                  style={{
                    left: hoverX > width * 0.62 ? Math.max(8, hoverX - 168) : Math.min(width - 156, hoverX + 12),
                  }}
                >
                  <div className="mb-1 font-mono text-micro text-ink-4">{formatTimeTick(hoverTS)}</div>
                  <div className="flex flex-col gap-1">
                    {visibleSeries.map((s, idx) => {
                      const pt = s.points.find((p) => p.ts === hoverTS);
                      if (!pt) return null;
                      return (
                        <div key={s.series_id} className="flex items-center justify-between gap-3">
                          <span className="inline-flex min-w-0 items-center gap-1.5 truncate text-ink-2">
                            <i
                              className="size-2 flex-none rounded-full"
                              style={{ background: SERIES_COLORS[idx % SERIES_COLORS.length] }}
                            />
                            <span className="truncate">{seriesDisplayName(s)}</span>
                          </span>
                          <span className="font-mono font-medium text-ink">
                            {formatMetricValue(pt.value, unit)}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                </div>
              ) : null}
            </>
          )}
        </div>
      </CardContent>
    </Card>
  );
}
