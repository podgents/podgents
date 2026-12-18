import type {
  ResolvedStatsRange,
  StatsCustomRange,
  StatsDimension,
  StatsFilters,
  StatsRange,
  StatsRangePreset,
} from "./types";

/** Viewer-calendar time window resolution and query serialization for stats endpoints. */

/** Calendar date key `YYYY-MM-DD` in the viewer time zone, independent of server or browser zone. */
export function localDayKey(date: Date, timeZone: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(date);
  const get = (type: Intl.DateTimeFormatPartTypes) => parts.find((part) => part.type === type)?.value ?? "";
  return `${get("year")}-${get("month")}-${get("day")}`;
}

function shiftDayKey(key: string, days: number): string {
  const [year, month, day] = key.split("-").map(Number);
  const shifted = new Date(Date.UTC(year ?? 1970, (month ?? 1) - 1, (day ?? 1) + days));
  return `${shifted.getUTCFullYear()}-${String(shifted.getUTCMonth() + 1).padStart(2, "0")}-${String(
    shifted.getUTCDate(),
  ).padStart(2, "0")}`;
}

function zoneOffsetMs(timeZone: string, instant: Date): number {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone,
    hour12: false,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).formatToParts(instant);
  const get = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((part) => part.type === type)?.value ?? 0);
  const hour = get("hour") % 24;
  const asUtc = Date.UTC(get("year"), get("month") - 1, get("day"), hour, get("minute"), get("second"));
  return asUtc - instant.getTime();
}

/** Absolute instant of local midnight for a calendar date in the viewer time zone (DST-safe). */
export function zonedDayStart(dayKey: string, timeZone: string): Date {
  const [year, month, day] = dayKey.split("-").map(Number);
  const guess = Date.UTC(year ?? 1970, (month ?? 1) - 1, day ?? 1, 0, 0, 0);
  let instant = new Date(guess - zoneOffsetMs(timeZone, new Date(guess)));
  instant = new Date(guess - zoneOffsetMs(timeZone, instant));
  return instant;
}

/** Converts a preset or inclusive custom calendar range into a half-open UTC window `[from, to)`. */
export function resolveStatsRange(
  preset: StatsRangePreset,
  timeZone: string,
  now: Date = new Date(),
  custom?: StatsCustomRange | null,
): ResolvedStatsRange {
  const todayKey = localDayKey(now, timeZone);
  if (preset === "custom" && custom?.from && custom?.to) {
    const fromKey = custom.from <= custom.to ? custom.from : custom.to;
    const toKey = custom.from <= custom.to ? custom.to : custom.from;
    return {
      preset,
      from: zonedDayStart(fromKey, timeZone),
      to: zonedDayStart(shiftDayKey(toKey, 1), timeZone),
      bucket: fromKey === toKey ? "hour" : "day",
    };
  }
  if (preset === "today") {
    return { preset, from: zonedDayStart(todayKey, timeZone), to: now, bucket: "hour" };
  }
  const span = preset === "30d" ? 30 : 7;
  return { preset, from: zonedDayStart(shiftDayKey(todayKey, -(span - 1)), timeZone), to: now, bucket: "day" };
}

/** Day count of the previous equal window, rounded up to whole days. */
export function rangeDays(range: StatsRange): number {
  const from = new Date(range.from).getTime();
  const to = new Date(range.to).getTime();
  if (!Number.isFinite(from) || !Number.isFinite(to) || to <= from) return 0;
  return Math.max(1, Math.ceil((to - from) / 86_400_000));
}

interface StatsQueryOptions {
  range: ResolvedStatsRange;
  timeZone: string;
  filters?: StatsFilters;
  bucket?: "day" | "hour";
  dimension?: StatsDimension;
}

/** Builds URLSearchParams for stats API queries from a resolved range and filters. */
export function statsSearchParams(options: StatsQueryOptions): URLSearchParams {
  const params = new URLSearchParams({
    from: options.range.from.toISOString(),
    to: options.range.to.toISOString(),
  });
  const filters = options.filters ?? {};
  if (filters.projectId) params.set("project_id", filters.projectId);
  if (filters.agentId) params.set("agent_id", filters.agentId);
  if (filters.tool) params.set("tool", filters.tool);
  if (filters.appId) params.set("app_id", filters.appId);
  if (filters.environmentId) params.set("environment_id", filters.environmentId);
  if (options.dimension) params.set("dimension", options.dimension);
  if (options.bucket) params.set("bucket", options.bucket);
  params.set("tz", options.timeZone);
  return params;
}

/** Builds a CSV export filename carrying the dataset name and start/end dates. */
export function statsCsvFilename(dataset: string, range: ResolvedStatsRange): string {
  const start = range.from.toISOString().slice(0, 10);
  const end = range.to.toISOString().slice(0, 10);
  return `podgents-stats-${dataset}-${start}_${end}.csv`;
}
