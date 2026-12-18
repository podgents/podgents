import type { Locale } from "./messages";
import type { StatsBucket } from "./stats";

export const MISSING_VALUE = "—";
const isNum = (v: number | null | undefined): v is number => v !== null && v !== undefined && Number.isFinite(v);
const scaleToken = (v: number, d?: number) => { const unit = v >= 1e6 ? "M" : v >= 1e3 ? "K" : "", scaled = unit ? v / (unit === "M" ? 1e6 : 1e3) : v; return { unit, scaled, digits: d ?? (scaled >= 10 ? 1 : 2) }; };
const fmtBucket = (start: string, locale: Locale, opts: Intl.DateTimeFormatOptions) => { const d = new Date(start); return Number.isNaN(d.getTime()) ? MISSING_VALUE : new Intl.DateTimeFormat(locale, opts).format(d); };

export const formatStatsCount = (v: number | null | undefined, locale: Locale) => isNum(v) ? new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(v) : MISSING_VALUE;
export const formatStatsPercent = (v: number | null | undefined, locale: Locale, fd = 1) => isNum(v) ? new Intl.NumberFormat(locale, { style: "percent", minimumFractionDigits: 0, maximumFractionDigits: fd }).format(v / 100) : MISSING_VALUE;
export function formatTokenAmount(v: number | null | undefined, locale: Locale, decimals?: number): string {
  if (!isNum(v)) return MISSING_VALUE;
  if (v === 0) return "0";
  const { unit, scaled, digits } = scaleToken(v, decimals);
  return unit ? `${new Intl.NumberFormat(locale, { minimumFractionDigits: Math.min(digits, 1), maximumFractionDigits: digits }).format(scaled)}${unit}` : new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(v);
}
export function formatDuration(ms: number | null | undefined): string {
  if (!isNum(ms) || ms < 0) return MISSING_VALUE;
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const s = ms / 1000;
  if (s < 60) return `${s.toFixed(1)}s`;
  const m = Math.floor(s / 60);
  return m < 60 ? `${m}m${String(Math.round(s % 60)).padStart(2, "0")}s` : `${Math.floor(m / 60)}h${String(m % 60).padStart(2, "0")}m`;
}
export interface TokenChartDatum { start: string; label: string; runs: number; cacheRead: number | null; otherInput: number | null; output: number | null; total: number | null; missing: boolean }
export function tokenChartData(buckets: readonly StatsBucket[]): TokenChartDatum[] {
  return buckets.map(({ start, label, runs, tokens: t }) => {
    const cacheRead = t.input_including_cache !== null && t.cache_read !== null ? Math.min(t.cache_read, t.input_including_cache) : null;
    const otherInput = t.input_including_cache !== null && cacheRead !== null ? t.input_including_cache - cacheRead : null;
    const total = t.total ?? (t.input_including_cache !== null && t.output !== null ? t.input_including_cache + t.output : null);
    const missing = t.attempts > 0 && t.usage_samples === 0;
    return { start, label, runs, cacheRead, otherInput, output: t.output, total: missing ? null : total, missing };
  });
}
export function niceAxisMax(values: readonly number[], fallback = 1): { max: number; ticks: number[] } {
  const target = values.reduce((m, v) => (Number.isFinite(v) && v > m ? v : m), 0) || fallback;
  const rough = target / 4, mag = 10 ** Math.floor(Math.log10(rough)), n = rough / mag;
  const step = (n <= 1 ? 1 : n <= 2 ? 2 : n <= 2.5 ? 2.5 : n <= 5 ? 5 : 10) * mag, max = Math.ceil(target / step) * step, ticks: number[] = [];
  for (let v = 0; v <= max + step / 1000; v += step) ticks.push(Number(v.toFixed(6)));
  return { max, ticks };
}
export function tokenParts(v: number | null | undefined, decimals?: number): { value: string; unit: string } {
  if (!isNum(v)) return { value: MISSING_VALUE, unit: "" };
  if (v === 0) return { value: "0", unit: "" };
  const { unit, scaled, digits } = scaleToken(v, decimals);
  return unit ? { value: scaled.toFixed(digits), unit } : { value: String(Math.round(v)), unit: "" };
}
export const formatBucketTitle = (start: string, locale: Locale, timeZone: string) => fmtBucket(start, locale, { timeZone, month: "long", day: "numeric", weekday: "short" });
export const formatBucketAxis = (start: string, locale: Locale, timeZone: string, withTime: boolean) => fmtBucket(start, locale, { timeZone, month: "numeric", day: "numeric", ...(withTime ? { hour: "2-digit", minute: "2-digit", hourCycle: "h23" as const } : {}) });
