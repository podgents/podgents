import { memo, useEffect, useMemo, useRef, useState } from "react";
import { DataTable, StatsCard, type DataCol } from "@/components/stats/statsShared";
import { Segmented } from "@/components/ui/segmented";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { StatsSeries } from "@/lib/stats";
import { MISSING_VALUE, formatBucketAxis, formatBucketTitle, niceAxisMax, tokenChartData, type TokenChartDatum } from "@/lib/statsFormat";
import { useStatsT } from "@/lib/statsMessages";
import { useFormat } from "@/lib/useFormat";

const [PL, PR, PT, PB, HEIGHT, MIN_WIDTH] = [40, 8, 12, 26, 230, 200];
const SERIES = [
  ["cacheRead", "var(--chart-1)", "stats.chart.legend.cache"],
  ["otherInput", "var(--chart-2)", "stats.chart.legend.rest"],
  ["output", "var(--chart-3)", "stats.chart.legend.output"],
] as const;
const SERIES_REV = [...SERIES].reverse();
const fmtTick = (v: number) => (v === 0 ? "0M" : `${Number(v.toFixed(v >= 10 ? 0 : v >= 1 ? 1 : 2))}M`);
const fmtM = (v: number | null) => (v === null ? MISSING_VALUE : `${(v / 1e6).toFixed(2)}M`);
const topPath = (x: number, t: number, w: number, h: number, r = Math.min(4, h, w / 2)) =>
  `M${x} ${t + h} V${t + r} Q${x} ${t} ${x + r} ${t} H${x + w - r} Q${x + w} ${t} ${x + w} ${t + r} V${t + h} Z`;

/** Daily or hourly stacked token usage chart with an accessible table toggle. */
export const TokenStackChart = memo(function TokenStackChart({ series }: { series: StatsSeries }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { timeZone } = useFormat();
  const [view, setView] = useState<"chart" | "table">("chart");
  const [width, setWidth] = useState(MIN_WIDTH);
  const [active, setActive] = useState<number | null>(null);
  const ref = useRef<HTMLDivElement | null>(null);
  const data = useMemo(() => tokenChartData(series.buckets), [series.buckets]);
  const withTime = series.bucket === "hour";
  const title = t(withTime ? "stats.chart.title.hour" : "stats.chart.title.day");
  useEffect(() => {
    const el = ref.current;
    if (!el || view !== "chart") return;
    const measure = () => setWidth(Math.max(MIN_WIDTH, el.clientWidth));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const obs = new ResizeObserver(measure);
    obs.observe(el);
    return () => obs.disconnect();
  }, [view, series.buckets.length]);
  const { max, ticks } = useMemo(() => niceAxisMax(data.map((d) => (d.missing ? 0 : ((d.cacheRead ?? 0) + (d.otherInput ?? 0) + (d.output ?? 0)) / 1e6))), [data]);
  const tableCols = useMemo<DataCol<TokenChartDatum>[]>(() => [
    [t("stats.chart.column.bucket"), (d) => formatBucketAxis(d.start, locale, timeZone, withTime), "whitespace-nowrap text-ink-2"],
    ...SERIES.map(([k, , lk]): DataCol<TokenChartDatum> => [t(lk), (d) => fmtM(d[k]), (d) => cn("text-right font-mono", d[k] === null && "text-ink-4"), "text-right"]),
    [t("stats.chart.total"), (d) => fmtM(d.total), (d) => cn("text-right font-mono font-semibold", d.total === null && "text-ink-4"), "text-right"],
  ], [locale, t, timeZone, withTime]);
  const [plotW, plotH] = [width - PL - PR, HEIGHT - PT - PB];
  const band = plotW / Math.max(1, data.length), barW = Math.min(24, band * 0.5);
  const step = Math.max(1, Math.ceil(data.length / Math.max(1, Math.floor(plotW / 64))));
  const xCenter = (i: number) => PL + band * i + band / 2, yVal = (v: number) => PT + plotH - (v / max) * plotH;
  const activeDatum = active === null ? null : data[active];
  const clearIf = (i: number) => () => setActive((cur) => (cur === i ? null : cur));
  return (
    <StatsCard
      title={title} titleClassName="whitespace-nowrap" subtitle={t("stats.chart.subtitle")} contentClassName="flex min-w-0 flex-1 flex-col"
      headerExtra={<div className="ml-auto flex items-center gap-2"><Segmented size="sm" value={view} label={title} options={[{ value: "chart", label: t("stats.chart.view.chart") }, { value: "table", label: t("stats.chart.view.table") }]} onValueChange={setView} /></div>}
    >
      <div className="mb-2.5 flex flex-wrap items-center gap-4 text-small text-ink-2">
        {SERIES.map(([k, color, lk]) => <span key={k} className="inline-flex items-center gap-1.5"><i className="h-2 w-2 flex-none rounded-[2px]" style={{ background: color }} />{t(lk)}</span>)}
        <span className="ml-auto hidden text-small text-ink-3 desk:inline">{t("stats.chart.note")}</span>
      </div>
      {series.buckets.length === 0 ? <div className="grid h-[230px] place-items-center text-body text-ink-3">{t("stats.chart.empty")}</div>
        : view === "table" ? <DataTable rows={data} rowKey={(d) => d.start} columns={tableCols} /> : (
          <div ref={ref} className="relative min-w-0 overflow-hidden" data-testid="token-chart">
            <svg viewBox={`0 0 ${width} ${HEIGHT}`} style={{ height: HEIGHT, width: "100%" }} role="group" aria-label={title}>
              <defs><pattern id="stats-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="6" height="6" fill="var(--surface-2)" /><line x1="0" y1="0" x2="0" y2="6" stroke="var(--line-2)" strokeWidth="1.5" /></pattern></defs>
              {ticks.map((tk) => <g key={tk}><line x1={PL} x2={width - PR} y1={yVal(tk)} y2={yVal(tk)} stroke="var(--grid)" strokeWidth={1} /><text className="text-micro" fill="var(--ink-3)" x={PL - 6} y={yVal(tk) + 4} textAnchor="end">{fmtTick(tk)}</text></g>)}
              <line x1={PL} x2={width - PR} y1={PT + plotH} y2={PT + plotH} stroke="var(--axis)" />
              {data.map((d, i) => {
                const x = xCenter(i) - barW / 2;
                if (d.missing) return <rect key={`m-${d.start}`} x={x} y={PT} width={barW} height={plotH} fill="url(#stats-hatch)" opacity={0.55} />;
                let acc = 0;
                return <g key={`b-${d.start}`}>{SERIES.map(([key, color], si) => {
                  const raw = d[key];
                  if (raw === null) return null;
                  const val = raw / 1e6, rawH = (val / max) * plotH, gap = si > 0 ? 2 : 0;
                  const h = Math.max(0, rawH - gap), top = PT + plotH - (acc / max) * plotH - rawH;
                  acc += val;
                  return h <= 0 ? null : si === 2 ? <path key={key} d={topPath(x, top, barW, h)} fill={color} /> : <rect key={key} x={x} y={top + gap} width={barW} height={h} fill={color} />;
                })}</g>;
              })}
              {data.map((d, i) => i % step === 0 && <text key={`l-${d.start}`} className="text-micro" fill="var(--ink-3)" x={xCenter(i)} y={HEIGHT - 8} textAnchor="middle">{formatBucketAxis(d.start, locale, timeZone, withTime)}</text>)}
              {data.map((d, i) => <rect key={`h-${d.start}`} data-bucket={i} x={PL + band * i} y={PT} width={band} height={plotH} fill={active === i ? "rgba(127,127,127,.06)" : "transparent"} tabIndex={0} role="img" aria-label={t("stats.chart.aria", { label: formatBucketTitle(d.start, locale, timeZone), total: fmtM(d.total), runs: d.runs })} onMouseEnter={() => setActive(i)} onMouseLeave={clearIf(i)} onClick={() => setActive((c) => (c === i ? null : i))} onFocus={() => setActive(i)} onBlur={clearIf(i)} />)}
            </svg>
            {activeDatum && active !== null && (
              <div className="pointer-events-none absolute top-0 z-[4] w-[172px] rounded-[10px] border border-line bg-surface p-2.5 text-small shadow-[var(--sh)]" style={{ left: `clamp(0px, calc(${(xCenter(active) / width) * 100}% + 10px), calc(100% - 182px))` }}>
                <div className="mb-1 font-semibold text-ink">{formatBucketTitle(activeDatum.start, locale, timeZone)}</div>
                {SERIES_REV.map(([k, color, lk]) => <div key={k} className="flex items-center gap-1.5 text-ink-2"><i className="h-2 w-2 flex-none rounded-[2px]" style={{ background: color }} />{t(lk)}<b className="ml-auto font-mono font-semibold text-ink">{fmtM(activeDatum[k])}</b></div>)}
                <div className="mt-1 flex items-center justify-between border-t border-line-soft pt-1 text-ink-2">{t("stats.chart.total")}<b className="font-mono font-semibold text-ink">{fmtM(activeDatum.total)}</b></div>
                {activeDatum.missing && <div className="mt-1 text-tiny text-ink-3">{t("stats.chart.notReported")}</div>}
              </div>
            )}
          </div>
        )}
    </StatsCard>
  );
});
