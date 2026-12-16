import { baseUrl, request, type ClientConfig } from "./api";
import type { ModelUsage, ToolQuota } from "./catalog";
import { ApiFailure, parseApiFailure } from "./errors";

/**
 * Read layer for stats.
 *
 * Contract: the `stats` group in `contracts/api/v1/openapi.yaml`, semantics in `docs/ARCHITECTURE.md`.
 * Three hard rules live here rather than scattered across components:
 * 1. Windows are half-open UTC `[from, to)` built from the viewer calendar; language only changes display.
 * 2. `null` means uncollected, not permitted or zero denominator; `0` is a real zero, values pass through untouched.
 * 3. Pages never re-aggregate: cards, charts and groups render server values only.
 */

export type StatsCompleteness = "complete" | "partial" | "missing";
export type StatsReason =
  | "not_sampled"
  | "no_app_access"
  | "usage_not_reported"
  | "no_samples"
  | "zero_denominator"
  | "stale"
  /** Cluster metrics API unreadable: unreachable, no credentials, or not ready. */
  | "metrics_unavailable"
  /** Some targets have samples, so values are a lower bound, not a total. */
  | "partial_sample";
type StatsTool =
  | "claude-code"
  | "codex"
  | "pi"
  | "gemini"
  | "qoder"
  | "qoderclicn"
  | "cursor"
  | "codebuddy"
  | "qwen"
  | "kimi"
  | "copilot"
  | "opencode"
  | "deveco"
  | "codearts"
  | "openclaw"
  | "hermes"
  | "reasonix"
  | "kiro"
  | "traecli"
  | "grok"
  | "antigravity"
  | "qwenpaw"
  | "mcode"
  | "dsh"
  | "dim"
  | "zeroclaw"
  | "cline"
  | "kilo"
  | "goose"
  | "command-code"
  | "mistral-vibe"
  | "openhands";
export type StatsDimension = "agent" | "tool" | "project" | "app" | "environment";
type StatsDeliveryScope = "all_apps" | "authorized_apps" | "no_app_access";

export interface StatsRange {
  from: string;
  to: string;
}

export interface StatsFilterView {
  project_id?: string;
  topic_id?: string;
  agent_id?: string;
  tool?: StatsTool;
  app_id?: string;
  environment_id?: string;
}

export interface StatsScope {
  runs: "member_visible_topics";
  delivery: StatsDeliveryScope;
}

export interface StatsTokens {
  input_including_cache: number | null;
  output: number | null;
  total: number | null;
  cache_read: number | null;
  cache_creation: number | null;
  attempts: number;
  usage_samples: number;
  completeness: StatsCompleteness;
  missing_fields?: string[];
}

interface StatsPercentile {
  ms: number | null;
  sample: number;
}

export interface StatsRunsSection {
  total: number;
  succeeded: number;
  failed: number;
  unknown: number;
  in_flight: number;
  waiting: number;
  terminal: number;
  success_rate: number | null;
  wait_ms: StatsPercentile;
  run_ms: StatsPercentile;
  no_reply: number;
  tokens: StatsTokens;
  completeness: StatsCompleteness;
}

export interface StatsReleasesSection {
  total: number;
  succeeded: number;
  partial: number;
  failed: number;
  in_flight: number;
  terminal: number;
  rollbacks: number;
  retries: number;
  success_rate: number | null;
  duration_ms: StatsPercentile;
  completeness: StatsCompleteness;
}

interface StatsInstances {
  total: number | null;
  healthy: number | null;
  observed_at?: string;
  stale: boolean;
  completeness: StatsCompleteness;
  reason?: StatsReason;
}

export interface StatsResources {
  machines_total: number;
  machines_online: number;
  instances: StatsInstances;
  /** Unit in `cpu_unit`; `null` means no sample, cause in `sample_reason`. */
  cpu_cores_used: number | null;
  /** Unit in `memory_unit`; `null` means no sample. */
  memory_bytes_used: number | null;
  cpu_unit: "cores";
  memory_unit: "bytes";
  /** Newest sample time among aggregated samples, absolute UTC. */
  sample_sampled_at?: string;
  /** Control-plane collection time; with `sample_sampled_at` it shows how fresh the value is. */
  sample_observed_at?: string;
  /** Only stale samples: the value is the last real sample and must not be read as current. */
  sample_stale: boolean;
  /** Reason code for missing or partial data; absent when complete. */
  sample_reason?: StatsReason;
  sample_targets_total: number;
  sample_targets_sampled: number;
  completeness: StatsCompleteness;
}

export interface StatsAttentionItem {
  kind: "run_failed" | "run_retried" | "release_not_succeeded";
  code: string;
  severity: "info" | "warn" | "error";
  resource_type: "run" | "release";
  resource_id: string;
  occurred_at: string;
  topic_id?: string;
  agent_id?: string;
  app_id?: string;
  environment_id?: string;
  attempt_count?: number;
}

export interface StatsComparison {
  range: StatsRange;
  runs_total: number;
  runs_total_percent: number | null;
  runs_success_rate: number | null;
  releases_total: number | null;
  releases_total_percent: number | null;
}

export interface StatsOverview {
  generated_at: string;
  range: StatsRange;
  filters: StatsFilterView;
  scope: StatsScope;
  runs: StatsRunsSection;
  releases: StatsReleasesSection;
  resources: StatsResources;
  attention: StatsAttentionItem[];
  previous?: StatsComparison;
  completeness: StatsCompleteness;
}

export interface StatsBucket {
  start: string;
  end: string;
  label: string;
  runs: number;
  succeeded: number;
  failed: number;
  in_flight: number;
  tokens: StatsTokens;
  completeness: StatsCompleteness;
}

export interface StatsSeries {
  range: StatsRange;
  filters: StatsFilterView;
  timezone: string;
  bucket: "day" | "hour";
  buckets: StatsBucket[];
  completeness: StatsCompleteness;
}

export interface StatsBreakdownRow {
  key: string;
  name?: string;
  runs: number;
  succeeded: number;
  failed: number;
  /** Runs with unknown outcome; always 0 for releases. */
  unknown: number;
  /** In flight (created/deploying for releases), excluded from terminal denominators. */
  in_flight: number;
  /** Terminal count: runs are succeeded+failed+unknown, releases succeeded+failed (failed includes partial). */
  terminal: number;
  success_rate: number | null;
  tokens: StatsTokens;
  /** Total releases, including in-flight ones. */
  releases: number;
  rollbacks: number;
}

export interface StatsBreakdown {
  range: StatsRange;
  filters: StatsFilterView;
  dimension: StatsDimension;
  scope: StatsScope;
  total: StatsRunsSection;
  rows: StatsBreakdownRow[];
  completeness: StatsCompleteness;
}

// Time windows

export type StatsRangePreset = "today" | "7d" | "30d" | "custom";

/** Custom ranges use viewer-calendar dates (`YYYY-MM-DD`), inclusive on both ends. */
export interface StatsCustomRange {
  from: string;
  to: string;
}

export interface ResolvedStatsRange {
  from: Date;
  to: Date;
  preset: StatsRangePreset;
  /** Today buckets by hour, other ranges by day: one bucket per day hides intraday change. */
  bucket: "day" | "hour";
}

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
  // Some environments report midnight as hour 24; normalize it to 0.
  const hour = get("hour") % 24;
  const asUtc = Date.UTC(get("year"), get("month") - 1, get("day"), hour, get("minute"), get("second"));
  return asUtc - instant.getTime();
}

/**
 * Absolute instant of local midnight for a date in the viewer time zone.
 *
 * Corrected twice: the first guess uses the offset at the guessed instant, the second re-reads it there,
 * so a DST switch day still yields real local midnight.
 */
export function zonedDayStart(dayKey: string, timeZone: string): Date {
  const [year, month, day] = dayKey.split("-").map(Number);
  const guess = Date.UTC(year ?? 1970, (month ?? 1) - 1, day ?? 1, 0, 0, 0);
  let instant = new Date(guess - zoneOffsetMs(timeZone, new Date(guess)));
  instant = new Date(guess - zoneOffsetMs(timeZone, instant));
  return instant;
}

/**
 * Converts a preset into an absolute window.
 *
 * - Today: local midnight to now.
 * - Last 7 / 30 days: that many calendar days including today, midnight to now.
 * - Custom: start midnight to midnight after the end day (half-open, end day included).
 */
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

/**
 * Day count of the previous equal window, used by the "vs previous N days" label.
 *
 * The window ends at now, so it spans slightly less than whole days (6.45); round up to the chosen 7,
 * never round down to "vs previous 6 days".
 */
export function rangeDays(range: StatsRange): number {
  const from = new Date(range.from).getTime();
  const to = new Date(range.to).getTime();
  if (!Number.isFinite(from) || !Number.isFinite(to) || to <= from) return 0;
  return Math.max(1, Math.ceil((to - from) / 86_400_000));
}

// Queries

export interface StatsFilters {
  projectId?: string;
  agentId?: string;
  tool?: string;
  appId?: string;
  environmentId?: string;
}

interface StatsQueryOptions {
  range: ResolvedStatsRange;
  timeZone: string;
  filters?: StatsFilters;
  bucket?: "day" | "hour";
  dimension?: StatsDimension;
}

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

function statsPath(workspaceId: string, suffix: string, params: URLSearchParams): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/stats/${suffix}?${params.toString()}`;
}

export function getStatsOverview(config: ClientConfig, workspaceId: string, params: URLSearchParams, signal?: AbortSignal) {
  return request<StatsOverview>(config, statsPath(workspaceId, "overview", params), { signal });
}

export function getStatsSeries(config: ClientConfig, workspaceId: string, params: URLSearchParams, signal?: AbortSignal) {
  return request<StatsSeries>(config, statsPath(workspaceId, "timeseries", params), { signal });
}

export function getStatsBreakdown(
  config: ClientConfig,
  workspaceId: string,
  params: URLSearchParams,
  dimension: StatsDimension,
  signal?: AbortSignal,
) {
  const query = new URLSearchParams(params);
  query.set("dimension", dimension);
  return request<StatsBreakdown>(config, statsPath(workspaceId, "breakdown", query), { signal });
}

// Raw record drilldown

/** One raw run row; null `duration_ms`/`wait_ms` means no verifiable sample. */
export interface StatsRunRow {
  id: string;
  topic_id: string;
  topic_title: string;
  project_id?: string;
  agent_id: string;
  agent_name: string;
  tool: string;
  state: string;
  result_outcome?: string;
  attempt_count: number;
  created_at: string;
  updated_at: string;
  wait_ms: number | null;
  duration_ms: number | null;
  /** Usage reported by the run's last attempt; raw values, never summed across rows. */
  usage?: {
    input_including_cache?: number | null;
    output?: number | null;
    completeness?: StatsCompleteness;
  } | null;
}

export interface StatsReleaseRow {
  id: string;
  app_id: string;
  app_name: string;
  environment_id: string;
  environment_name: string;
  intent: string;
  state: string;
  rollback_of_release_id?: string;
  retry_of_release_id?: string;
  actor_kind: string;
  created_at: string;
  finished_at?: string;
}

interface StatsRunPage {
  items: StatsRunRow[];
  next_cursor?: string;
}

interface StatsReleasePage {
  items: StatsReleaseRow[];
  next_cursor?: string;
}

/** Raw rows default to 50 (matching the server), max 200; `cursor` comes from the server. */
export function getStatsRuns(
  config: ClientConfig,
  workspaceId: string,
  params: URLSearchParams,
  options: { limit?: number; cursor?: string } = {},
  signal?: AbortSignal,
) {
  const query = new URLSearchParams(params);
  query.set("limit", String(options.limit ?? 50));
  if (options.cursor) query.set("cursor", options.cursor);
  return request<StatsRunPage>(config, statsPath(workspaceId, "runs", query), { signal });
}

export function getStatsReleases(
  config: ClientConfig,
  workspaceId: string,
  params: URLSearchParams,
  options: { limit?: number; cursor?: string } = {},
  signal?: AbortSignal,
) {
  const query = new URLSearchParams(params);
  query.set("limit", String(options.limit ?? 50));
  if (options.cursor) query.set("cursor", options.cursor);
  return request<StatsReleasePage>(config, statsPath(workspaceId, "releases", query), { signal });
}

// Export

interface StatsCsvDownload {
  blob: Blob;
  /** Row count declared by the server (`X-PodGents-Export-Rows`). */
  rows: number | null;
  /** True at the 5000-row cap: the UI must say so and never present a truncated export as complete. */
  truncated: boolean;
  /** Locale and time zone used for this export, matching the rows. */
  displayLanguage: string | null;
  displayTimezone: string | null;
  missingTranslations: string | null;
}

function headerNumber(response: Response, name: string): number | null {
  const raw = response.headers.get(name);
  if (!raw) return null;
  const value = Number(raw);
  return Number.isFinite(value) ? value : null;
}

/**
 * CSV export: machine keys as headers, UTF-8 without BOM, LF endings, all guaranteed by the server;
 * this layer only carries the token, locale and time zone, and returns truncation and fallback flags.
 */
export async function fetchStatsCsv(
  config: ClientConfig,
  workspaceId: string,
  params: URLSearchParams,
  signal?: AbortSignal,
): Promise<StatsCsvDownload> {
  const query = new URLSearchParams(params);
  query.set("format", "csv");
  const headers: Record<string, string> = { Accept: "text/csv" };
  if (config.token) headers.Authorization = `Bearer ${config.token}`;

  const response = await fetch(`${baseUrl(config)}${statsPath(workspaceId, "export", query)}`, {
    headers,
    signal: signal ?? null,
  });

  if (!response.ok) {
    let body: unknown = null;
    try {
      body = await response.json();
    } catch {
      body = null;
    }
    const failure = parseApiFailure(body);
    if (failure) throw failure;
    throw new ApiFailure({
      code: "internal_error",
      message_key: "error.internal_error",
      retryable: true,
      schema_version: "v1",
      details: { status: response.status },
    });
  }

  return {
    blob: await response.blob(),
    rows: headerNumber(response, "X-PodGents-Export-Rows"),
    truncated: response.headers.get("X-PodGents-Export-Truncated") === "true",
    displayLanguage: response.headers.get("X-PodGents-Display-Language"),
    displayTimezone: response.headers.get("X-PodGents-Display-Timezone"),
    missingTranslations: response.headers.get("X-PodGents-I18n-Missing"),
  };
}

/** Triggers the download; `URL.revokeObjectURL` is released on the next macrotask so Safari keeps it. */
export function saveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.rel = "noopener";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}

/** Export filenames carry only the date and dataset, not the whole range. */
export function statsCsvFilename(dataset: string, range: ResolvedStatsRange): string {
  const start = range.from.toISOString().slice(0, 10);
  const end = range.to.toISOString().slice(0, 10);
  return `podgents-stats-${dataset}-${start}_${end}.csv`;
}

// Filter catalogs

export interface StatsAppOption {
  id: string;
  name: string;
}

export interface MachineToolQuotaItem {
  machine_id: string;
  machine_name: string;
  machine_kind: string;
  daemon_state: "online" | "offline" | "unknown";
  quota: ToolQuota;
}

export interface StatsQuotasOverview {
  summary: {
    total: number;
    healthy: number;
    warning: number;
    exhausted: number;
    unavailable: number;
    unconfigured: number;
  };
  machine_quotas: MachineToolQuotaItem[];
  model_service?: ModelUsage;
}

export function getStatsQuotas(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<StatsQuotasOverview>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/stats/quotas`,
    { signal },
  );
}

/** App catalog (members see authorized apps only); the stats page uses id/name for filter chips. */
export function listAppOptions(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<StatsAppOption[]>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/apps`,
    { signal },
  );
}
