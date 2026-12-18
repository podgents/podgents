import {
  baseUrl,
  getJson,
  parseResponseFailure,
  triggerBlobDownload,
  workspacePath,
  type ClientConfig,
} from "../api";
import { ApiFailure } from "../errors";
import type {
  StatsAppOption,
  StatsBreakdown,
  StatsDimension,
  StatsOverview,
  StatsQuotasOverview,
  StatsReleaseRow,
  StatsRunRow,
  StatsSeries,
} from "./types";

/** Stats query, drilldown, CSV export, and filter catalog API endpoints. */

interface StatsRunPage {
  items: StatsRunRow[];
  next_cursor?: string;
}

interface StatsReleasePage {
  items: StatsReleaseRow[];
  next_cursor?: string;
}

interface StatsCsvDownload {
  blob: Blob;
  rows: number | null;
  truncated: boolean;
  displayLanguage: string | null;
  displayTimezone: string | null;
  missingTranslations: string | null;
}

function statsPath(workspaceId: string, suffix: string, params: URLSearchParams): string {
  return workspacePath(workspaceId, `/stats/${suffix}?${params.toString()}`);
}

export function getStatsOverview(config: ClientConfig, workspaceId: string, params: URLSearchParams, signal?: AbortSignal) {
  return getJson<StatsOverview>(config, statsPath(workspaceId, "overview", params), signal);
}

export function getStatsSeries(config: ClientConfig, workspaceId: string, params: URLSearchParams, signal?: AbortSignal) {
  return getJson<StatsSeries>(config, statsPath(workspaceId, "timeseries", params), signal);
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
  return getJson<StatsBreakdown>(config, statsPath(workspaceId, "breakdown", query), signal);
}

/** Fetches paginated raw run rows (default limit 50, max 200). */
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
  return getJson<StatsRunPage>(config, statsPath(workspaceId, "runs", query), signal);
}

/** Fetches paginated raw release rows (default limit 50, max 200). */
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
  return getJson<StatsReleasePage>(config, statsPath(workspaceId, "releases", query), signal);
}

function headerNumber(response: Response, name: string): number | null {
  const raw = response.headers.get(name);
  if (!raw) return null;
  const value = Number(raw);
  return Number.isFinite(value) ? value : null;
}

/** Downloads the server-generated UTF-8 CSV export along with truncation and locale metadata headers. */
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
    const failure = await parseResponseFailure(response);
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

/** Triggers a browser download and releases the object URL on the next macrotask. */
export function saveBlob(blob: Blob, filename: string): void {
  triggerBlobDownload(blob, filename, 0);
}

export function getStatsQuotas(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<StatsQuotasOverview>(config, workspacePath(workspaceId, "/stats/quotas"), signal);
}

/** App catalog (members see authorized apps only) for stats filter chips. */
export function listAppOptions(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<StatsAppOption[]>(config, workspacePath(workspaceId, "/apps"), signal);
}
