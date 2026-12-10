import { useState } from "react";

import { cn } from "@/lib/cn";
import type { ChartBlock, MetricsBlock, SemanticTone } from "@/lib/richBlocks";

const CHART_PALETTE = [
  "var(--chart-1)",
  "var(--chart-2)",
  "var(--chart-3)",
  "var(--sky)",
  "var(--amber)",
  "var(--plum)",
];

const TONE_DOT: Record<SemanticTone, string> = {
  neutral: "bg-ink-4",
  ok: "bg-ok",
  warn: "bg-warn",
  err: "bg-err",
  run: "bg-run",
};

const TONE_VALUE: Record<SemanticTone, string> = {
  neutral: "text-ink",
  ok: "text-ok",
  warn: "text-warn",
  err: "text-err",
  run: "text-brand-soft",
};

/** Compact KPI grid with tabular values, semantic tone indicators, deltas, and mini sparklines. */
export function MetricsBlockCard({
  block,
  compactLayout = false,
}: {
  block: MetricsBlock;
  compactLayout?: boolean;
}) {
  const count = block.items.length;
  const colsClass = compactLayout
    ? "grid-cols-2"
    : count <= 2
      ? "grid-cols-2"
      : count === 3
        ? "grid-cols-2 sm:grid-cols-3"
        : "grid-cols-2 sm:grid-cols-4";

  return (
    <div data-rich-block="metrics" className="console-widget-card flex flex-col gap-2 rounded-[18px] p-3">
      {block.title ? <div className="px-0.5 text-tiny font-semibold text-ink-2">{block.title}</div> : null}
      <div className={cn("grid gap-2", colsClass)}>
        {block.items.map((item, idx) => {
          const tone = item.tone ?? "neutral";
          return (
            <div key={idx} className="console-inset-tile flex min-w-0 flex-col justify-between gap-1.5 rounded-2xl p-2.5">
              <div className="flex items-center justify-between gap-1.5">
                <span className="inline-flex min-w-0 items-center gap-1.5">
                  <span className={cn("size-1.5 flex-none rounded-full", TONE_DOT[tone])} aria-hidden="true" />
                  <span className="truncate text-[11px] text-ink-3">{item.label}</span>
                </span>
                {item.delta ? (
                  <span
                    className={cn(
                      "flex-none font-mono text-[10.5px] font-medium tabular-nums",
                      item.delta.startsWith("+")
                        ? tone === "err"
                          ? "text-err"
                          : "text-ok"
                        : item.delta.startsWith("-")
                          ? tone === "ok"
                            ? "text-ok"
                            : "text-ink-3"
                          : "text-ink-3",
                    )}
                  >
                    {item.delta}
                  </span>
                ) : null}
              </div>
              <div className="flex items-end justify-between gap-2">
                <span className={cn("truncate font-mono text-title-lg font-semibold leading-none tabular-nums", TONE_VALUE[tone])}>
                  {item.value}
                </span>
                {item.sparkline && item.sparkline.length > 1 ? (
                  <MiniSparkline values={item.sparkline} color={tone === "err" ? "var(--err)" : tone === "warn" ? "var(--warn)" : "var(--chart-1)"} />
                ) : null}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function MiniSparkline({ values, color }: { values: number[]; color: string }) {
  const min = Math.min(...values);
  const max = Math.max(...values);
  const span = max - min || 1;
  const w = 52;
  const h = 18;
  const points = values
    .map((v, i) => {
      const x = (i / Math.max(values.length - 1, 1)) * w;
      const y = h - 2 - ((v - min) / span) * (h - 4);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="h-[18px] w-[52px] flex-none overflow-visible" aria-hidden="true">
      <polyline fill="none" stroke={color} strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" points={points} />
    </svg>
  );
}

/** Self-contained SVG chart block supporting line, area, bar, rank, and donut visualizations. */
export function ChartBlockCard({ block }: { block: ChartBlock }) {
  return (
    <div data-rich-block="chart" data-chart-type={block.chart_type} className="console-widget-card flex flex-col gap-2.5 rounded-[18px] p-3.5">
      <div className="flex items-baseline justify-between gap-2">
        <b className="truncate text-body font-semibold text-ink">{block.title}</b>
        {block.unit ? <span className="font-mono text-micro text-ink-4">{block.unit}</span> : null}
      </div>
      {block.chart_type === "rank" ? (
        <RankChart block={block} />
      ) : block.chart_type === "donut" ? (
        <DonutChart block={block} />
      ) : block.chart_type === "bar" ? (
        <BarChart block={block} />
      ) : (
        <LineAreaChart block={block} filled={block.chart_type === "area"} />
      )}
    </div>
  );
}

function formatNum(value: number, unit?: string): string {
  const formatted = Number.isInteger(value) ? value.toLocaleString() : value.toLocaleString(undefined, { maximumFractionDigits: 2 });
  return unit ? `${formatted}${unit}` : formatted;
}

function normalizedItems(block: ChartBlock): Array<{ label: string; value: number; display?: string; color: string }> {
  if (block.items && block.items.length > 0) {
    return block.items.map((item, idx) => ({
      label: item.label,
      value: item.value,
      display: item.display,
      color: item.color || CHART_PALETTE[idx % CHART_PALETTE.length]!,
    }));
  }
  const first = block.series?.[0];
  if (!first) return [];
  return first.values.map((val, idx) => ({
    label: block.labels?.[idx] ?? `#${idx + 1}`,
    value: val,
    color: first.color || CHART_PALETTE[idx % CHART_PALETTE.length]!,
  }));
}

function RankChart({ block }: { block: ChartBlock }) {
  const rows = normalizedItems(block);
  const max = Math.max(1e-9, ...rows.map((r) => Math.abs(r.value)));
  return (
    <div className="flex flex-col gap-2">
      {rows.map((row, idx) => {
        const pct = Math.max(2, (Math.abs(row.value) / max) * 100);
        return (
          <div key={idx} className="flex flex-col gap-1">
            <div className="flex items-baseline justify-between gap-2 text-tiny">
              <span className="min-w-0 truncate text-ink-2">{row.label}</span>
              <span className="flex-none font-mono text-micro font-medium tabular-nums text-ink">
                {row.display ?? formatNum(row.value, block.unit)}
              </span>
            </div>
            <div className="h-2 w-full overflow-hidden rounded-pill bg-surface-3">
              <div className="h-full rounded-pill transition-all duration-300" style={{ width: `${pct}%`, background: row.color }} />
            </div>
          </div>
        );
      })}
    </div>
  );
}

function DonutChart({ block }: { block: ChartBlock }) {
  const rows = normalizedItems(block);
  const total = rows.reduce((sum, r) => sum + Math.max(0, r.value), 0);
  const [hovered, setHovered] = useState<number | null>(null);
  const radius = 40;
  const circumference = 2 * Math.PI * radius;
  let offset = 0;
  const active = hovered !== null ? rows[hovered] : null;

  return (
    <div className="flex flex-col items-center gap-4 sm:flex-row">
      <div className="relative grid size-[116px] flex-none place-items-center">
        <svg viewBox="0 0 100 100" className="size-full -rotate-90" role="img" aria-label={block.title}>
          <circle cx="50" cy="50" r={radius} fill="none" stroke="var(--surface-3)" strokeWidth="12" />
          {rows.map((row, idx) => {
            const val = Math.max(0, row.value);
            const ratio = total > 0 ? val / total : 0;
            const dash = ratio * circumference;
            const segOffset = offset;
            offset += dash;
            return (
              <circle
                key={idx}
                cx="50"
                cy="50"
                r={radius}
                fill="none"
                stroke={row.color}
                strokeWidth={hovered === idx ? 14 : 12}
                strokeDasharray={`${dash} ${circumference}`}
                strokeDashoffset={-segOffset}
                className="cursor-pointer transition-all duration-150"
                onMouseEnter={() => setHovered(idx)}
                onMouseLeave={() => setHovered(null)}
              />
            );
          })}
        </svg>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center text-center">
          <b className="max-w-[74px] truncate font-mono text-small font-semibold tabular-nums text-ink">
            {active ? (active.display ?? formatNum(active.value, block.unit)) : formatNum(total, block.unit)}
          </b>
          {active ? <span className="max-w-[72px] truncate text-[10px] text-ink-3">{active.label}</span> : null}
        </div>
      </div>

      <div className="flex min-w-0 flex-1 flex-col gap-1.5 self-stretch justify-center">
        {rows.map((row, idx) => {
          const pct = total > 0 ? Math.round((Math.max(0, row.value) / total) * 100) : 0;
          return (
            <div
              key={idx}
              onMouseEnter={() => setHovered(idx)}
              onMouseLeave={() => setHovered(null)}
              className={cn(
                "flex items-center gap-2 rounded-lg px-2 py-1 text-tiny transition-colors",
                hovered === idx ? "bg-surface-3" : "hover:bg-surface-2",
              )}
            >
              <span className="size-2 flex-none rounded-full" style={{ background: row.color }} />
              <span className="min-w-0 flex-1 truncate text-ink-2">{row.label}</span>
              <span className="flex-none font-mono text-micro tabular-nums text-ink">
                {row.display ?? formatNum(row.value, block.unit)}
              </span>
              <span className="w-8 flex-none text-right font-mono text-micro tabular-nums text-ink-4">{pct}%</span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function BarChart({ block }: { block: ChartBlock }) {
  const [hovered, setHovered] = useState<number | null>(null);
  const series =
    block.series && block.series.length > 0
      ? block.series
      : [{ name: block.title, values: (block.items ?? []).map((i) => i.value) }];
  const labels = block.labels ?? (block.items ?? []).map((i) => i.label);
  const count = Math.max(labels.length, ...series.map((s) => s.values.length));
  const max = Math.max(1e-9, ...series.flatMap((s) => s.values.map((v) => Math.max(0, v))));

  return (
    <div className="flex flex-col gap-2">
      <div className="flex h-[132px] items-end gap-1.5 pt-2">
        {Array.from({ length: count }, (_, idx) => {
          const label = labels[idx] ?? `#${idx + 1}`;
          return (
            <div
              key={idx}
              className="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1"
              onMouseEnter={() => setHovered(idx)}
              onMouseLeave={() => setHovered(null)}
            >
              <div className="flex h-full w-full items-end justify-center gap-0.5">
                {series.map((s, sIdx) => {
                  const val = Math.max(0, s.values[idx] ?? 0);
                  const pct = Math.max(3, (val / max) * 100);
                  const color = s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length]!;
                  return (
                    <div
                      key={sIdx}
                      title={`${label}${s.name ? ` · ${s.name}` : ""}: ${formatNum(val, block.unit)}`}
                      className={cn(
                        "w-full max-w-[34px] rounded-t-[5px] transition-opacity duration-150",
                        hovered !== null && hovered !== idx ? "opacity-55" : "opacity-95",
                      )}
                      style={{ height: `${pct}%`, background: color }}
                    />
                  );
                })}
              </div>
              <span className="w-full truncate text-center font-mono text-[10px] text-ink-4">{label}</span>
            </div>
          );
        })}
      </div>
      {hovered !== null ? (
        <div className="flex flex-wrap items-center gap-3 border-t border-line-soft pt-1.5 text-micro text-ink-3">
          <span className="font-medium text-ink">{labels[hovered] ?? `#${hovered + 1}`}</span>
          {series.map((s, sIdx) => (
            <span key={sIdx} className="inline-flex items-center gap-1 font-mono tabular-nums">
              <span className="size-1.5 rounded-full" style={{ background: s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length] }} />
              {s.name ? `${s.name}: ` : ""}
              <b className="text-ink">{formatNum(s.values[hovered] ?? 0, block.unit)}</b>
            </span>
          ))}
        </div>
      ) : series.length > 1 ? (
        <div className="flex flex-wrap items-center gap-3 text-micro text-ink-3">
          {series.map((s, sIdx) => (
            <span key={sIdx} className="inline-flex items-center gap-1">
              <span className="size-2 rounded-full" style={{ background: s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length] }} />
              {s.name}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function LineAreaChart({ block, filled }: { block: ChartBlock; filled: boolean }) {
  const [hovered, setHovered] = useState<number | null>(null);
  const series =
    block.series && block.series.length > 0
      ? block.series
      : [{ name: block.title, values: (block.items ?? []).map((i) => i.value) }];
  const labels = block.labels ?? (block.items ?? []).map((i) => i.label);
  const count = Math.max(2, ...series.map((s) => s.values.length));
  const allValues = series.flatMap((s) => s.values);
  const minVal = Math.min(0, ...allValues);
  const maxVal = Math.max(1e-9, ...allValues);
  const span = maxVal - minVal || 1;

  const w = 480;
  const h = 128;
  const padX = 6;
  const padY = 10;

  const xOf = (idx: number) => padX + (idx / Math.max(count - 1, 1)) * (w - padX * 2);
  const yOf = (val: number) => h - padY - ((val - minVal) / span) * (h - padY * 2);

  return (
    <div className="flex flex-col gap-1.5">
      <div className="relative">
        <svg viewBox={`0 0 ${w} ${h}`} className="h-[132px] w-full overflow-visible" role="img" aria-label={block.title}>
          {[0.25, 0.5, 0.75].map((ratio) => {
            const y = padY + ratio * (h - padY * 2);
            return <line key={ratio} x1={padX} x2={w - padX} y1={y} y2={y} stroke="var(--line-soft)" strokeDasharray="3 3" />;
          })}

          {series.map((s, sIdx) => {
            const color = s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length]!;
            const pts = s.values.map((v, i) => `${xOf(i).toFixed(1)},${yOf(v).toFixed(1)}`);
            const linePath = `M ${pts.join(" L ")}`;
            const areaPath = `${linePath} L ${xOf(s.values.length - 1).toFixed(1)},${(h - padY).toFixed(1)} L ${xOf(0).toFixed(1)},${(h - padY).toFixed(1)} Z`;
            return (
              <g key={sIdx}>
                {filled ? <path d={areaPath} fill={color} fillOpacity="0.14" /> : null}
                <path d={linePath} fill="none" stroke={color} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
                {hovered !== null && s.values[hovered] !== undefined ? (
                  <circle cx={xOf(hovered)} cy={yOf(s.values[hovered]!)} r="3.5" fill={color} stroke="var(--surface)" strokeWidth="1.5" />
                ) : null}
              </g>
            );
          })}

          {Array.from({ length: count }, (_, idx) => {
            const step = (w - padX * 2) / Math.max(count - 1, 1);
            const rx = Math.max(0, xOf(idx) - step / 2);
            return (
              <rect
                key={idx}
                x={rx}
                y={0}
                width={step}
                height={h}
                fill="transparent"
                onMouseEnter={() => setHovered(idx)}
                onMouseLeave={() => setHovered(null)}
              />
            );
          })}
        </svg>
      </div>

      {labels.length > 0 ? (
        <div className="flex items-center justify-between font-mono text-[10px] text-ink-4">
          <span>{labels[0]}</span>
          {labels.length > 2 ? <span>{labels[Math.floor(labels.length / 2)]}</span> : null}
          <span>{labels[labels.length - 1]}</span>
        </div>
      ) : null}

      {hovered !== null ? (
        <div className="flex flex-wrap items-center gap-3 border-t border-line-soft pt-1.5 text-micro text-ink-3">
          <span className="font-medium text-ink">{labels[hovered] ?? `#${hovered + 1}`}</span>
          {series.map((s, sIdx) => (
            <span key={sIdx} className="inline-flex items-center gap-1 font-mono tabular-nums">
              <span className="size-1.5 rounded-full" style={{ background: s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length] }} />
              {s.name ? `${s.name}: ` : ""}
              <b className="text-ink">{formatNum(s.values[hovered] ?? 0, block.unit)}</b>
            </span>
          ))}
        </div>
      ) : series.length > 1 ? (
        <div className="flex flex-wrap items-center gap-3 text-micro text-ink-3">
          {series.map((s, sIdx) => (
            <span key={sIdx} className="inline-flex items-center gap-1">
              <span className="size-2 rounded-full" style={{ background: s.color || CHART_PALETTE[sIdx % CHART_PALETTE.length] }} />
              {s.name}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  );
}
