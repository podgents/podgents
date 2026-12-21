import { authHeaders, baseUrl, getJson, parseResponseFailure, triggerBlobDownload, workspacePath, wsGet, type ClientConfig } from "./api";
import type { AgentTool, ModelUsage, ToolQuota } from "./catalog";
import { ApiFailure } from "./errors";

/** Stats overview, timeseries, breakdown, drilldown, quota overview, range math, and API client. */

export type StatsCompleteness = "complete" | "partial" | "missing";
export type StatsReason = "not_sampled" | "no_app_access" | "usage_not_reported" | "no_samples" | "zero_denominator" | "stale" | "metrics_unavailable" | "partial_sample";
export type StatsDimension = "agent" | "tool" | "project" | "app" | "environment";
export type StatsRangePreset = "today" | "7d" | "30d" | "custom";

export interface StatsRange { from: string; to: string; }
export type StatsCustomRange = StatsRange;
export interface StatsFilterView { project_id?: string; topic_id?: string; agent_id?: string; tool?: AgentTool; app_id?: string; environment_id?: string; }
export interface StatsScope { runs: "member_visible_topics"; delivery: "all_apps" | "authorized_apps" | "no_app_access"; }
export interface StatsTokens {
  input_including_cache: number | null; output: number | null; total: number | null; cache_read: number | null;
  cache_creation: number | null; attempts: number; usage_samples: number; completeness: StatsCompleteness; missing_fields?: string[];
}
interface StatsPercentile { ms: number | null; sample: number; }
export interface StatsRunsSection {
  total: number; succeeded: number; failed: number; unknown: number; in_flight: number; waiting: number; terminal: number;
  success_rate: number | null; wait_ms: StatsPercentile; run_ms: StatsPercentile; no_reply: number; tokens: StatsTokens; completeness: StatsCompleteness;
}
export interface StatsReleasesSection {
  total: number; succeeded: number; partial: number; failed: number; in_flight: number; terminal: number; rollbacks: number;
  retries: number; success_rate: number | null; duration_ms: StatsPercentile; completeness: StatsCompleteness;
}
export interface StatsResources {
  machines_total: number; machines_online: number;
  instances: { total: number | null; healthy: number | null; observed_at?: string; stale: boolean; completeness: StatsCompleteness; reason?: StatsReason };
  cpu_cores_used: number | null; memory_bytes_used: number | null; cpu_unit: "cores"; memory_unit: "bytes";
  sample_sampled_at?: string; sample_observed_at?: string; sample_stale: boolean; sample_reason?: StatsReason;
  sample_targets_total: number; sample_targets_sampled: number; completeness: StatsCompleteness;
}
export interface StatsAttentionItem {
  kind: "run_failed" | "run_retried" | "release_not_succeeded"; code: string; severity: "info" | "warn" | "error";
  resource_type: "run" | "release"; resource_id: string; occurred_at: string;
  topic_id?: string; agent_id?: string; app_id?: string; environment_id?: string; attempt_count?: number;
}
export interface StatsComparison {
  range: StatsRange; runs_total: number; runs_total_percent: number | null; runs_success_rate: number | null;
  releases_total: number | null; releases_total_percent: number | null;
}
export interface StatsOverview {
  generated_at: string; range: StatsRange; filters: StatsFilterView; scope: StatsScope; runs: StatsRunsSection;
  releases: StatsReleasesSection; resources: StatsResources; attention: StatsAttentionItem[]; previous?: StatsComparison; completeness: StatsCompleteness;
}
export interface StatsBucket { start: string; end: string; label: string; runs: number; succeeded: number; failed: number; in_flight: number; tokens: StatsTokens; completeness: StatsCompleteness; }
export interface StatsSeries { range: StatsRange; filters: StatsFilterView; timezone: string; bucket: "day" | "hour"; buckets: StatsBucket[]; completeness: StatsCompleteness; }
export interface StatsBreakdownRow {
  key: string; name?: string; runs: number; succeeded: number; failed: number; unknown: number; in_flight: number;
  terminal: number; success_rate: number | null; tokens: StatsTokens; releases: number; rollbacks: number;
}
export interface StatsBreakdown { range: StatsRange; filters: StatsFilterView; dimension: StatsDimension; scope: StatsScope; total: StatsRunsSection; rows: StatsBreakdownRow[]; completeness: StatsCompleteness; }
export interface ResolvedStatsRange { from: Date; to: Date; preset: StatsRangePreset; bucket: "day" | "hour"; }
export interface StatsFilters { projectId?: string; agentId?: string; tool?: string; appId?: string; environmentId?: string; }
export interface StatsRunRow {
  id: string; topic_id: string; topic_title: string; project_id?: string; agent_id: string; agent_name: string; tool: string; state: string;
  result_outcome?: string; attempt_count: number; created_at: string; updated_at: string; wait_ms: number | null; duration_ms: number | null;
  usage?: { input_including_cache?: number | null; output?: number | null; completeness?: StatsCompleteness } | null;
}
export interface StatsReleaseRow {
  id: string; app_id: string; app_name: string; environment_id: string; environment_name: string; intent: string; state: string;
  rollback_of_release_id?: string; retry_of_release_id?: string; actor_kind: string; created_at: string; finished_at?: string;
}
export interface StatsAppOption { id: string; name: string; }
export interface MachineToolQuotaItem { machine_id: string; machine_name: string; machine_kind: string; daemon_state: "online" | "offline" | "unknown"; quota: ToolQuota; }
export interface StatsQuotasOverview {
  summary: { total: number; healthy: number; warning: number; exhausted: number; unavailable: number; unconfigured: number };
  machine_quotas: MachineToolQuotaItem[]; model_service?: ModelUsage;
}

/** Calendar date key `YYYY-MM-DD` in the viewer time zone. */
export function localDayKey(date: Date, timeZone: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(date);
  const p = (t: Intl.DateTimeFormatPartTypes) => parts.find((x) => x.type === t)?.value ?? "";
  return `${p("year")}-${p("month")}-${p("day")}`;
}
const shiftDayKey = (key: string, days: number): string => {
  const [y, m, d] = key.split("-").map(Number);
  return new Date(Date.UTC(y ?? 1970, (m ?? 1) - 1, (d ?? 1) + days)).toISOString().slice(0, 10);
};
function zoneOffsetMs(timeZone: string, instant: Date): number {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone, hour12: false, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit",
  }).formatToParts(instant);
  const n = (t: Intl.DateTimeFormatPartTypes) => Number(parts.find((x) => x.type === t)?.value ?? 0);
  return Date.UTC(n("year"), n("month") - 1, n("day"), n("hour") % 24, n("minute"), n("second")) - instant.getTime();
}
export function zonedDayStart(dayKey: string, timeZone: string): Date {
  const [y, m, d] = dayKey.split("-").map(Number);
  const guess = Date.UTC(y ?? 1970, (m ?? 1) - 1, d ?? 1);
  return new Date(guess - zoneOffsetMs(timeZone, new Date(guess - zoneOffsetMs(timeZone, new Date(guess)))));
}
export function resolveStatsRange(preset: StatsRangePreset, timeZone: string, now: Date = new Date(), custom?: StatsCustomRange | null): ResolvedStatsRange {
  const today = localDayKey(now, timeZone);
  if (preset === "custom" && custom?.from && custom?.to) {
    const [fromKey, toKey] = custom.from <= custom.to ? [custom.from, custom.to] : [custom.to, custom.from];
    return { preset, from: zonedDayStart(fromKey, timeZone), to: zonedDayStart(shiftDayKey(toKey, 1), timeZone), bucket: fromKey === toKey ? "hour" : "day" };
  }
  if (preset === "today") return { preset, from: zonedDayStart(today, timeZone), to: now, bucket: "hour" };
  return { preset, from: zonedDayStart(shiftDayKey(today, -(preset === "30d" ? 29 : 6)), timeZone), to: now, bucket: "day" };
}
export function rangeDays(range: StatsRange): number {
  const from = Date.parse(range.from), to = Date.parse(range.to);
  return Number.isFinite(from) && Number.isFinite(to) && to > from ? Math.max(1, Math.ceil((to - from) / 86_400_000)) : 0;
}
export function statsSearchParams(o: { range: ResolvedStatsRange; timeZone: string; filters?: StatsFilters; bucket?: "day" | "hour"; dimension?: StatsDimension }): URLSearchParams {
  const params = new URLSearchParams({ from: o.range.from.toISOString(), to: o.range.to.toISOString(), tz: o.timeZone });
  const f = o.filters;
  for (const [k, v] of [["project_id", f?.projectId], ["agent_id", f?.agentId], ["tool", f?.tool], ["app_id", f?.appId], ["environment_id", f?.environmentId], ["dimension", o.dimension], ["bucket", o.bucket]] as const) {
    if (v) params.set(k, v);
  }
  return params;
}
export const statsCsvFilename = (dataset: string, range: ResolvedStatsRange): string =>
  `podgents-stats-${dataset}-${range.from.toISOString().slice(0, 10)}_${range.to.toISOString().slice(0, 10)}.csv`;

const statsPath = (ws: string, suffix: string, params: URLSearchParams) => workspacePath(ws, `/stats/${suffix}?${params.toString()}`);
const withPage = (params: URLSearchParams, o: { limit?: number; cursor?: string } = {}) => {
  const q = new URLSearchParams(params);
  q.set("limit", String(o.limit ?? 50));
  if (o.cursor) q.set("cursor", o.cursor);
  return q;
};

export const getStatsOverview = (c: ClientConfig, ws: string, p: URLSearchParams, s?: AbortSignal) => getJson<StatsOverview>(c, statsPath(ws, "overview", p), s);
export const getStatsSeries = (c: ClientConfig, ws: string, p: URLSearchParams, s?: AbortSignal) => getJson<StatsSeries>(c, statsPath(ws, "timeseries", p), s);
export const getStatsBreakdown = (c: ClientConfig, ws: string, p: URLSearchParams, dim: StatsDimension, s?: AbortSignal) => {
  const q = new URLSearchParams(p); q.set("dimension", dim);
  return getJson<StatsBreakdown>(c, statsPath(ws, "breakdown", q), s);
};
export const getStatsRuns = (c: ClientConfig, ws: string, p: URLSearchParams, o?: { limit?: number; cursor?: string }, s?: AbortSignal) =>
  getJson<{ items: StatsRunRow[]; next_cursor?: string }>(c, statsPath(ws, "runs", withPage(p, o)), s);
export const getStatsReleases = (c: ClientConfig, ws: string, p: URLSearchParams, o?: { limit?: number; cursor?: string }, s?: AbortSignal) =>
  getJson<{ items: StatsReleaseRow[]; next_cursor?: string }>(c, statsPath(ws, "releases", withPage(p, o)), s);

export async function fetchStatsCsv(config: ClientConfig, ws: string, params: URLSearchParams, signal?: AbortSignal) {
  const q = new URLSearchParams(params); q.set("format", "csv");
  const res = await fetch(`${baseUrl(config)}${statsPath(ws, "export", q)}`, { headers: authHeaders(config.token, { Accept: "text/csv" }), signal: signal ?? null });
  if (!res.ok) {
    throw (await parseResponseFailure(res)) ?? new ApiFailure({ code: "internal_error", message_key: "error.internal_error", retryable: true, schema_version: "v1", details: { status: res.status } });
  }
  const rawRows = res.headers.get("X-PodGents-Export-Rows");
  return {
    blob: await res.blob(),
    rows: rawRows && Number.isFinite(Number(rawRows)) ? Number(rawRows) : null,
    truncated: res.headers.get("X-PodGents-Export-Truncated") === "true",
    displayLanguage: res.headers.get("X-PodGents-Display-Language"),
    displayTimezone: res.headers.get("X-PodGents-Display-Timezone"),
    missingTranslations: res.headers.get("X-PodGents-I18n-Missing"),
  };
}
export const saveBlob = (blob: Blob, filename: string): void => triggerBlobDownload(blob, filename, 0);
export const getStatsQuotas = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<StatsQuotasOverview>(c, ws, "/stats/quotas", undefined, s);
export const listAppOptions = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<StatsAppOption[]>(c, ws, "/apps", undefined, s);
