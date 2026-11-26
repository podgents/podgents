import type { Locale } from "./messages";
import type { StatsBucket } from "./stats";

/**
 * Stats number formatting.
 *
 * Rules: `null` always renders as an em dash, never as 0; decimals stay plain,
 * grouping and percent signs come from `Intl`, so language never changes precision or ordering.
 * Charts use millions, so cards show tokens as M/K while tooltips and tables keep two decimals.
 */

export const MISSING_VALUE = "—";

export function formatStatsCount(value: number | null | undefined, locale: Locale): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return MISSING_VALUE;
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(value);
}

/** Percentages arrive as contract 0-100 values, not 0-1 ratios. */
export function formatStatsPercent(value: number | null | undefined, locale: Locale, fractionDigits = 1): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return MISSING_VALUE;
  return new Intl.NumberFormat(locale, {
    style: "percent",
    minimumFractionDigits: 0,
    maximumFractionDigits: fractionDigits,
  }).format(value / 100);
}

/**
 * Token counts: M from a million up, K from a thousand up.
 * Cards keep one decimal (18.6M); charts and tooltips take two (3.31M) via `decimals`.
 */
export function formatTokenAmount(value: number | null | undefined, locale: Locale, decimals?: number): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return MISSING_VALUE;
  if (value === 0) return "0";
  const suffix = value >= 1_000_000 ? "M" : value >= 1_000 ? "K" : "";
  if (!suffix) return new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(value);
  const scaled = value / (suffix === "M" ? 1_000_000 : 1_000);
  const digits = decimals ?? (scaled >= 10 ? 1 : 2);
  const formatted = new Intl.NumberFormat(locale, {
    minimumFractionDigits: Math.min(digits, 1),
    maximumFractionDigits: digits,
  }).format(scaled);
  return `${formatted}${suffix}`;
}

/** Median duration as `8.4s` or `2m41s`; with no samples it is an em dash, not 0s. */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return MISSING_VALUE;
  if (ms < 1_000) return `${Math.round(ms)}ms`;
  const seconds = ms / 1_000;
  if (seconds < 60) return `${seconds.toFixed(1)}s`;
  const minutes = Math.floor(seconds / 60);
  const rest = Math.round(seconds % 60);
  if (minutes < 60) return `${minutes}m${String(rest).padStart(2, "0")}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h${String(minutes % 60).padStart(2, "0")}m`;
}
export interface TokenChartDatum {
  /** Bucket start instant (UTC RFC3339) for formatting the axis and tooltip in the viewer zone. */
  start: string;
  label: string;
  runs: number;
  /** Raw token count; `null` means the bucket reported nothing and is not drawn as 0. */
  cacheRead: number | null;
  otherInput: number | null;
  output: number | null;
  total: number | null;
  /** The whole bucket reported nothing: drawn hatched and explained in the tooltip. */
  missing: boolean;
}

/**
 * Splits server usage into the three chart series.
 *
 * `input_including_cache` already includes cache, so "other input" is input minus cache reads;
 * if either side is `null` the series is `null`, never padded with 0.
 */
export function tokenChartData(buckets: readonly StatsBucket[]): TokenChartDatum[] {
  return buckets.map((bucket) => {
    const tokens = bucket.tokens;
    const input = tokens.input_including_cache;
    const cached = tokens.cache_read;
    const output = tokens.output;
    const knownCache = input !== null && cached !== null ? Math.min(cached, input) : null;
    const otherInput = input !== null && knownCache !== null ? input - knownCache : null;
    const total = tokens.total ?? (input !== null && output !== null ? input + output : null);
    const missing = tokens.attempts > 0 && tokens.usage_samples === 0;
    return {
      start: bucket.start,
      label: bucket.label,
      runs: bucket.runs,
      cacheRead: knownCache,
      otherInput,
      output,
      total: missing ? null : total,
      missing,
    };
  });
}

/**
 * Axis top and ticks: pick a readable 1/2/2.5/5 step (about four segments) and round the top up to it,
 * so ticks never read like 1.3M or 3.8M.
 */
export function niceAxisMax(values: readonly number[], fallback = 1): { max: number; ticks: number[] } {
  const peak = values.reduce((max, value) => (Number.isFinite(value) && value > max ? value : max), 0);
  const target = peak > 0 ? peak : fallback;
  const rough = target / 4;
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const normalized = rough / magnitude;
  const stepBase = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 2.5 ? 2.5 : normalized <= 5 ? 5 : 10;
  const step = stepBase * magnitude;
  const max = Math.ceil(target / step) * step;
  const ticks: number[] = [];
  for (let value = 0; value <= max + step / 1000; value += step) ticks.push(Number(value.toFixed(6)));
  return { max, ticks };
}
/** Splits magnitude into value and unit so cards render the unit smaller (`18.6` + `M`). */
export function tokenParts(value: number | null | undefined, decimals?: number): { value: string; unit: string } {
  if (value === null || value === undefined || !Number.isFinite(value)) return { value: MISSING_VALUE, unit: "" };
  if (value === 0) return { value: "0", unit: "" };
  const unit = value >= 1_000_000 ? "M" : value >= 1_000 ? "K" : "";
  if (!unit) return { value: String(Math.round(value)), unit: "" };
  const scaled = value / (unit === "M" ? 1_000_000 : 1_000);
  const digits = decimals ?? (scaled >= 10 ? 1 : 2);
  return { value: scaled.toFixed(digits), unit };
}

/** Tooltip title: absolute instant formatted for the viewer zone and language. */
export function formatBucketTitle(start: string, locale: Locale, timeZone: string): string {
  const date = new Date(start);
  if (Number.isNaN(date.getTime())) return MISSING_VALUE;
  return new Intl.DateTimeFormat(locale, {
    timeZone,
    month: "long",
    day: "numeric",
    weekday: "short",
  }).format(date);
}

/** Axis label: date as `10/28`, plus `14:00` for hourly buckets. */
export function formatBucketAxis(start: string, locale: Locale, timeZone: string, withTime: boolean): string {
  const date = new Date(start);
  if (Number.isNaN(date.getTime())) return MISSING_VALUE;
  return new Intl.DateTimeFormat(locale, {
    timeZone,
    month: "numeric",
    day: "numeric",
    ...(withTime ? { hour: "2-digit", minute: "2-digit", hourCycle: "h23" as const } : {}),
  }).format(date);
}
