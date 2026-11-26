import type { Locale } from "./messages";

/**
 * Locale formatting.
 *
 * Display formats with the viewer's language and time zone; storage, requests, sorting and filtering use UTC machine values.
 * Everything goes through `Intl` with no hand-built dates, so language never changes ranges, order or precision.
 */

interface FormatContext {
  locale: Locale;
  timeZone: string;
}

/** Common time zones; `Intl.supportedValuesOf("timeZone")` wins when available. */
const COMMON_TIMEZONES: string[] = [
  "UTC",
  "Asia/Shanghai",
  "Asia/Hong_Kong",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Asia/Kolkata",
  "Europe/London",
  "Europe/Berlin",
  "Europe/Paris",
  "America/New_York",
  "America/Chicago",
  "America/Los_Angeles",
  "America/Sao_Paulo",
  "Australia/Sydney",
];

function safeZone(timeZone: string): string | undefined {
  try {
    new Intl.DateTimeFormat("en", { timeZone });
    return timeZone;
  } catch {
    return undefined;
  }
}

export function isValidTimeZone(value: unknown): value is string {
  return typeof value === "string" && value.length > 0 && safeZone(value) !== undefined;
}

export function listTimeZones(current?: string): string[] {
  const intl = Intl as typeof Intl & { supportedValuesOf?: (key: string) => string[] };
  let all: string[] = COMMON_TIMEZONES;
  if (typeof intl.supportedValuesOf === "function") {
    try {
      all = intl.supportedValuesOf("timeZone");
    } catch {
      all = COMMON_TIMEZONES;
    }
  }
  const merged = new Set(all);
  if (current) merged.add(current);
  return [...merged].sort((a, b) => a.localeCompare(b));
}

/** Zone label such as `Asia/Shanghai (UTC+08:00)`, using the zone's current offset. */
export function timeZoneLabel(timeZone: string, locale: Locale, at: Date = new Date()): string {
  const offset = offsetLabel(timeZone, at, locale);
  return offset ? `${timeZone} (UTC${offset})` : timeZone;
}

function offsetLabel(timeZone: string, at: Date, locale: Locale): string {
  const zone = safeZone(timeZone);
  if (!zone) return "";
  try {
    const parts = new Intl.DateTimeFormat(locale, {
      timeZone: zone,
      timeZoneName: "longOffset",
    }).formatToParts(at);
    const name = parts.find((part) => part.type === "timeZoneName")?.value ?? "";
    if (name === "GMT") return "+00:00";
    return name.replace(/^GMT/, "") || "";
  } catch {
    return "";
  }
}

function join(context: FormatContext): string {
  return `${context.locale}|${context.timeZone}`;
}

const cache = new Map<string, Intl.DateTimeFormat>();

function dateTimeFormat(context: FormatContext, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const key = `${join(context)}|${JSON.stringify(options)}`;
  const cached = cache.get(key);
  if (cached) return cached;
  const formatter = new Intl.DateTimeFormat(context.locale, { timeZone: safeZone(context.timeZone), ...options });
  cache.set(key, formatter);
  return formatter;
}

export function formatDateTime(value: string | number | Date, context: FormatContext): string {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return dateTimeFormat(context, {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(date);
}

export function formatDate(value: string | number | Date, context: FormatContext): string {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return dateTimeFormat(context, { year: "numeric", month: "2-digit", day: "2-digit" }).format(date);
}

export function formatTime(value: string | number | Date, context: FormatContext, seconds = false): string {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return dateTimeFormat(
    context,
    seconds ? { hour: "2-digit", minute: "2-digit", second: "2-digit" } : { hour: "2-digit", minute: "2-digit" },
  ).format(date);
}

export function formatNumber(value: number, context: FormatContext, options: Intl.NumberFormatOptions = {}): string {
  return new Intl.NumberFormat(context.locale, options).format(value);
}

/** Percentage from a 0-1 `ratio`; a null denominator shows "—" instead of 0. */
export function formatPercent(ratio: number | null, context: FormatContext, fractionDigits = 1): string {
  if (ratio === null || !Number.isFinite(ratio)) return "—";
  return new Intl.NumberFormat(context.locale, {
    style: "percent",
    minimumFractionDigits: 0,
    maximumFractionDigits: fractionDigits,
  }).format(ratio);
}

/** Relative time formatted per language; the zone is irrelevant for a difference. */
export function formatRelative(
  value: string | number | Date,
  context: FormatContext,
  now: Date = new Date(),
): string {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  const diffSeconds = Math.round((date.getTime() - now.getTime()) / 1000);
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["second", 60],
    ["minute", 60],
    ["hour", 24],
    ["day", 7],
    ["week", 4.35],
    ["month", 12],
    ["year", Number.POSITIVE_INFINITY],
  ];
  let amount = diffSeconds;
  const formatter = new Intl.RelativeTimeFormat(context.locale, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (Math.abs(amount) < size) return formatter.format(Math.round(amount), unit);
    amount /= size;
  }
  return formatter.format(Math.round(amount), "year");
}