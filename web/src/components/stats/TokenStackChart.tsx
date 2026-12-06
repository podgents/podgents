import { useEffect, useMemo, useRef, useState } from "react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Segmented } from "@/components/ui/segmented";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";
import { useStatsT } from "@/lib/statsMessages";
import {
  MISSING_VALUE,
  formatBucketAxis,
  formatBucketTitle,
  niceAxisMax,
  tokenChartData,
  type TokenChartDatum,
} from "@/lib/statsFormat";
import type { StatsSeries } from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

const PL = 40;
const PR = 8;
const PT = 12;
const PB = 26;
const HEIGHT = 230;
const MIN_WIDTH = 200;

const SERIES = [
  { key: "cacheRead", color: "var(--chart-1)", labelKey: "stats.chart.legend.cache" },
  { key: "otherInput", color: "var(--chart-2)", labelKey: "stats.chart.legend.rest" },
  { key: "output", color: "var(--chart-3)", labelKey: "stats.chart.legend.output" },
] as const;

/**
 * Daily (or hourly) stacked token chart.
 *
 * - Three segments: cache read / other input / output; total = input (incl. cache) + output, cache not double-counted.
 * - Hovering or focusing a day shows a tooltip (segments + total).
 * - The table view uses the same data for full keyboard and screen-reader readout; `null` always renders as "—".
 * - Buckets with no reported data render a hatched placeholder instead of 0.
 */
export function TokenStackChart({ series }: { series: StatsSeries }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { timeZone } = useFormat();
  const [view, setView] = useState<"chart" | "table">("chart");
  const data = useMemo(() => tokenChartData(series.buckets), [series.buckets]);
  const withTime = series.bucket === "hour";
  const title = withTime ? t("stats.chart.title.hour") : t("stats.chart.title.day");

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader>
        <CardTitle className="whitespace-nowrap">{title}</CardTitle>
        <span className="hidden text-mini text-ink-3 desk:inline">{t("stats.chart.subtitle")}</span>
        <div className="ml-auto flex items-center gap-2">
          <Segmented
            size="sm"
            value={view}
            label={title}
            options={[
              { value: "chart", label: t("stats.chart.view.chart") },
              { value: "table", label: t("stats.chart.view.table") },
            ]}
            onValueChange={setView}
          />
        </div>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-1 flex-col">
        <div className="mb-2.5 flex flex-wrap items-center gap-4 text-small text-ink-2">
          {SERIES.map((entry) => (
            <span key={entry.key} className="inline-flex items-center gap-1.5">
              <i className="h-2 w-2 flex-none rounded-[2px]" style={{ background: entry.color }} />
              {t(entry.labelKey)}
            </span>
          ))}
          <span className="ml-auto hidden text-small text-ink-3 desk:inline">{t("stats.chart.note")}</span>
        </div>

        {series.buckets.length === 0 ? (
          <div className="grid h-[230px] place-items-center text-body text-ink-3">{t("stats.chart.empty")}</div>
        ) : view === "chart" ? (
          <StackPlot data={data} withTime={withTime} locale={locale} timeZone={timeZone} />
        ) : (
          <TokenTable data={data} withTime={withTime} locale={locale} timeZone={timeZone} />
        )}
      </CardContent>
    </Card>
  );
}

function useContainerWidth(): [React.RefObject<HTMLDivElement | null>, number] {
  const ref = useRef<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(MIN_WIDTH);

  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const measure = () => setWidth(Math.max(MIN_WIDTH, element.clientWidth));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  return [ref, width];
}

function StackPlot({
  data,
  withTime,
  locale,
  timeZone,
}: {
  data: TokenChartDatum[];
  withTime: boolean;
  locale: "zh-CN" | "en";
  timeZone: string;
}) {
  const t = useStatsT();
  const [containerRef, width] = useContainerWidth();
  const [active, setActive] = useState<number | null>(null);

  const totals = data.map((datum) => {
    if (datum.missing) return 0;
    const parts = [datum.cacheRead, datum.otherInput, datum.output].filter((value): value is number => value !== null);
    return parts.reduce((sum, value) => sum + value, 0) / 1_000_000;
  });
  const { max, ticks } = niceAxisMax(totals);
  const plotWidth = width - PL - PR;
  const plotHeight = HEIGHT - PT - PB;
  const band = plotWidth / Math.max(1, data.length);
  const barWidth = Math.min(24, band * 0.5);
  const labelStep = Math.max(1, Math.ceil(data.length / Math.max(1, Math.floor(plotWidth / 64))));

  const xCenter = (index: number) => PL + band * index + band / 2;
  const yValue = (value: number) => PT + plotHeight - (value / max) * plotHeight;
  const activeDatum = active === null ? null : data[active];
  const activeCenter = active === null ? 0 : (xCenter(active) / width) * 100;

  return (
    <div ref={containerRef} className="relative min-w-0 overflow-hidden" data-testid="token-chart">
      <svg
        viewBox={`0 0 ${width} ${HEIGHT}`}
        style={{ height: HEIGHT, width: "100%" }}
        role="group"
        aria-label={withTime ? t("stats.chart.title.hour") : t("stats.chart.title.day")}
      >
        <defs>
          <pattern id="stats-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <rect width="6" height="6" fill="var(--surface-2)" />
            <line x1="0" y1="0" x2="0" y2="6" stroke="var(--line-2)" strokeWidth="1.5" />
          </pattern>
        </defs>

        {ticks.map((tick) => (
          <g key={tick}>
            <line x1={PL} x2={width - PR} y1={yValue(tick)} y2={yValue(tick)} stroke="var(--grid)" strokeWidth={1} />
            <text className="text-micro" fill="var(--ink-3)" x={PL - 6} y={yValue(tick) + 4} textAnchor="end">
              {formatAxisTick(tick)}
            </text>
          </g>
        ))}
        <line x1={PL} x2={width - PR} y1={PT + plotHeight} y2={PT + plotHeight} stroke="var(--axis)" />

        {data.map((datum, index) => {
          const cx = xCenter(index);
          if (datum.missing) {
            return (
              <rect
                key={`missing-${datum.start}`}
                x={cx - barWidth / 2}
                y={PT}
                width={barWidth}
                height={plotHeight}
                fill="url(#stats-hatch)"
                opacity={0.55}
              />
            );
          }
          let accumulated = 0;
          return (
            <g key={`bar-${datum.start}`}>
              {SERIES.map((entry, seriesIndex) => {
                const raw = datum[entry.key];
                if (raw === null) return null;
                const value = raw / 1_000_000;
                const rawHeight = (value / max) * plotHeight;
                const height = Math.max(0, rawHeight - (seriesIndex > 0 ? 2 : 0));
                const top = PT + plotHeight - (accumulated / max) * plotHeight - rawHeight;
                accumulated += value;
                if (height <= 0) return null;
                if (seriesIndex === SERIES.length - 1) {
                  return <path key={entry.key} d={topBarPath(cx - barWidth / 2, top, barWidth, height)} fill={entry.color} />;
                }
                return (
                  <rect
                    key={entry.key}
                    x={cx - barWidth / 2}
                    y={top + (seriesIndex > 0 ? 2 : 0)}
                    width={barWidth}
                    height={height}
                    fill={entry.color}
                  />
                );
              })}
            </g>
          );
        })}

        {data.map((datum, index) =>
          index % labelStep === 0 ? (
            <text
              key={`label-${datum.start}`}
              className="text-micro"
              fill="var(--ink-3)"
              x={xCenter(index)}
              y={HEIGHT - 8}
              textAnchor="middle"
            >
              {formatBucketAxis(datum.start, locale, timeZone, withTime)}
            </text>
          ) : null,
        )}

        {data.map((datum, index) => (
          <rect
            key={`hit-${datum.start}`}
            data-bucket={index}
            x={PL + band * index}
            y={PT}
            width={band}
            height={plotHeight}
            fill={active === index ? "rgba(127,127,127,.06)" : "transparent"}
            tabIndex={0}
            role="img"
            aria-label={chartAriaLabel(datum, locale, timeZone, (params) => t("stats.chart.aria", params))}
            onMouseEnter={() => setActive(index)}
            onMouseLeave={() => setActive((current) => (current === index ? null : current))}
            onClick={() => setActive((current) => (current === index ? null : index))}
            onFocus={() => setActive(index)}
            onBlur={() => setActive((current) => (current === index ? null : current))}
          />
        ))}
      </svg>

      {activeDatum ? (
        <div
          className="pointer-events-none absolute top-0 z-[4] w-[172px] rounded-[10px] border border-line bg-surface p-2.5 text-small shadow-[var(--sh)]"
          style={{ left: `clamp(0px, calc(${activeCenter}% + 10px), calc(100% - 182px))` }}
        >
          <div className="mb-1 font-semibold text-ink">{formatBucketTitle(activeDatum.start, locale, timeZone)}</div>
          {[...SERIES].reverse().map((entry) => (
            <div key={entry.key} className="flex items-center gap-1.5 text-ink-2">
              <i className="h-2 w-2 flex-none rounded-[2px]" style={{ background: entry.color }} />
              {t(entry.labelKey)}
              <b className="ml-auto font-mono font-semibold text-ink">{millions(activeDatum[entry.key])}</b>
            </div>
          ))}
          <div className="mt-1 flex items-center justify-between border-t border-line-soft pt-1 text-ink-2">
            {t("stats.chart.total")}
            <b className="font-mono font-semibold text-ink">{millions(activeDatum.total)}</b>
          </div>
          {activeDatum.missing ? <div className="mt-1 text-tiny text-ink-3">{t("stats.chart.notReported")}</div> : null}
        </div>
      ) : null}
    </div>
  );
}

/** Top segment uses a 4px rounded path; the rest is a square-cornered rectangle. */
function topBarPath(x: number, top: number, width: number, height: number): string {
  const radius = Math.min(4, height, width / 2);
  const bottom = top + height;
  const right = x + width;
  return `M${x} ${bottom} V${top + radius} Q${x} ${top} ${x + radius} ${top} H${right - radius} Q${right} ${top} ${right} ${top + radius} V${bottom} Z`;
}

function formatAxisTick(value: number): string {
  if (value === 0) return "0M";
  const digits = value >= 10 ? 0 : value >= 1 ? 1 : 2;
  return `${Number(value.toFixed(digits))}M`;
}

function millions(value: number | null): string {
  if (value === null) return MISSING_VALUE;
  return `${(value / 1_000_000).toFixed(2)}M`;
}

function chartAriaLabel(
  datum: TokenChartDatum,
  locale: "zh-CN" | "en",
  timeZone: string,
  translate: (params: Record<string, string | number>) => string,
): string {
  const when = formatBucketTitle(datum.start, locale, timeZone);
  const total = datum.total === null ? MISSING_VALUE : `${(datum.total / 1_000_000).toFixed(2)}M`;
  return translate({ label: when, total, runs: datum.runs });
}

function TokenTable({
  data,
  withTime,
  locale,
  timeZone,
}: {
  data: TokenChartDatum[];
  withTime: boolean;
  locale: "zh-CN" | "en";
  timeZone: string;
}) {
  const t = useStatsT();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("stats.chart.column.bucket")}</TableHead>
          <TableHead className="text-right">{t("stats.chart.legend.cache")}</TableHead>
          <TableHead className="text-right">{t("stats.chart.legend.rest")}</TableHead>
          <TableHead className="text-right">{t("stats.chart.legend.output")}</TableHead>
          <TableHead className="text-right">{t("stats.chart.total")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {data.map((datum) => (
          <TableRow key={datum.start}>
            <TableCell className="whitespace-nowrap text-ink-2">{formatBucketAxis(datum.start, locale, timeZone, withTime)}</TableCell>
            <TableCell className={cn("text-right font-mono", datum.cacheRead === null && "text-ink-4")}>{millions(datum.cacheRead)}</TableCell>
            <TableCell className={cn("text-right font-mono", datum.otherInput === null && "text-ink-4")}>{millions(datum.otherInput)}</TableCell>
            <TableCell className={cn("text-right font-mono", datum.output === null && "text-ink-4")}>{millions(datum.output)}</TableCell>
            <TableCell className={cn("text-right font-mono font-semibold", datum.total === null && "text-ink-4")}>{millions(datum.total)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
