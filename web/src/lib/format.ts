import type { Locale } from "./messages";

interface FormatContext { locale: Locale; timeZone: string }
const COMMON_ZONES = ["UTC", "Asia/Shanghai", "Asia/Hong_Kong", "Asia/Tokyo", "Asia/Singapore", "Asia/Kolkata", "Europe/London", "Europe/Berlin", "Europe/Paris", "America/New_York", "America/Chicago", "America/Los_Angeles", "America/Sao_Paulo", "Australia/Sydney"];
const REL_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [["second", 60], ["minute", 60], ["hour", 24], ["day", 7], ["week", 4.35], ["month", 12], ["year", Infinity]];
const validZones = new Map<string, boolean>(), dtfCache = new Map<string, Intl.DateTimeFormat>(), nfCache = new Map<string, Intl.NumberFormat>(), rtfCache = new Map<string, Intl.RelativeTimeFormat>();

function safeZone(tz: string): string | undefined {
  if (!tz) return undefined;
  let ok = validZones.get(tz);
  if (ok === undefined) { try { new Intl.DateTimeFormat("en", { timeZone: tz }); ok = true; } catch { ok = false; } validZones.set(tz, ok); }
  return ok ? tz : undefined;
}
export const isValidTimeZone = (v: unknown): v is string => typeof v === "string" && v.length > 0 && safeZone(v) !== undefined;
export function listTimeZones(current?: string): string[] {
  const intl = Intl as typeof Intl & { supportedValuesOf?: (k: string) => string[] };
  let all = COMMON_ZONES;
  if (typeof intl.supportedValuesOf === "function") try { all = intl.supportedValuesOf("timeZone"); } catch { all = COMMON_ZONES; }
  return [...new Set(current ? [...all, current] : all)].sort((a, b) => a.localeCompare(b));
}
const dtf = (ctx: FormatContext, opts: Intl.DateTimeFormatOptions) => {
  const k = `${ctx.locale}|${ctx.timeZone}|${JSON.stringify(opts)}`;
  return dtfCache.get(k) ?? dtfCache.set(k, new Intl.DateTimeFormat(ctx.locale, { timeZone: safeZone(ctx.timeZone), ...opts })).get(k)!;
};
const fmtDate = (v: string | number | Date, ctx: FormatContext, opts: Intl.DateTimeFormatOptions) => { const d = v instanceof Date ? v : new Date(v); return Number.isNaN(d.getTime()) ? "—" : dtf(ctx, opts).format(d); };
export function timeZoneLabel(timeZone: string, locale: Locale, at: Date = new Date()): string {
  const zone = safeZone(timeZone);
  if (!zone) return timeZone;
  try {
    const name = dtf({ locale, timeZone: zone }, { timeZoneName: "longOffset" }).formatToParts(at).find((p) => p.type === "timeZoneName")?.value ?? "";
    const offset = name === "GMT" ? "+00:00" : name.replace(/^GMT/, "");
    return offset ? `${timeZone} (UTC${offset})` : timeZone;
  } catch { return timeZone; }
}
export const formatDateTime = (v: string | number | Date, ctx: FormatContext) => fmtDate(v, ctx, { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
export const formatDate = (v: string | number | Date, ctx: FormatContext) => fmtDate(v, ctx, { year: "numeric", month: "2-digit", day: "2-digit" });
export const formatTime = (v: string | number | Date, ctx: FormatContext, seconds = false) => fmtDate(v, ctx, seconds ? { hour: "2-digit", minute: "2-digit", second: "2-digit" } : { hour: "2-digit", minute: "2-digit" });
export function formatNumber(v: number, ctx: FormatContext, opts: Intl.NumberFormatOptions = {}): string {
  const k = `${ctx.locale}|${JSON.stringify(opts)}`;
  return (nfCache.get(k) ?? nfCache.set(k, new Intl.NumberFormat(ctx.locale, opts)).get(k)!).format(v);
}
export const formatPercent = (ratio: number | null, ctx: FormatContext, fd = 1) =>
  ratio === null || !Number.isFinite(ratio) ? "—" : formatNumber(ratio, ctx, { style: "percent", minimumFractionDigits: 0, maximumFractionDigits: fd });
export function formatRelative(v: string | number | Date, ctx: FormatContext, now: Date = new Date()): string {
  const d = v instanceof Date ? v : new Date(v);
  if (Number.isNaN(d.getTime())) return "—";
  const fmt = rtfCache.get(ctx.locale) ?? rtfCache.set(ctx.locale, new Intl.RelativeTimeFormat(ctx.locale, { numeric: "auto" })).get(ctx.locale)!;
  let amount = Math.round((d.getTime() - now.getTime()) / 1000);
  for (const [unit, size] of REL_UNITS) { if (Math.abs(amount) < size) return fmt.format(Math.round(amount), unit); amount /= size; }
  return fmt.format(Math.round(amount), "year");
}
