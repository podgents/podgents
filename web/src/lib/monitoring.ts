import { createWorkspaceResourceClient, getJson, postJson, withQuery, workspacePath, type ClientConfig } from "./api";

export type MonitoringScopeKind = "workspace" | "machine" | "cluster" | "app";
export type MonitoringConfigMode = "form" | "raw";
export interface PluginFieldSchema { key: string; type: "string" | "number" | "boolean" | "string_list" | "select" | "key_value" | "duration" | "secret"; required?: boolean; default?: unknown; options?: string[]; placeholder?: string; label: Record<string, string>; advanced?: boolean }
export interface PluginSchema { id: string; category: "host" | "probe" | "app" | "database" | "middleware" | "container" | "custom"; name: Record<string, string>; default_enabled: boolean; scopes: MonitoringScopeKind[]; instance_wrapper: boolean; fields: PluginFieldSchema[]; sample_toml: string; supports_native_toml: boolean }
export interface MonitoringSettings { retention_days: number; default_interval_seconds: number; updated_at?: string }
export interface MonitoringConfig { id: string; workspace_id: string; name: string; scope_kind: MonitoringScopeKind; scope_id?: string; plugin: string; mode: MonitoringConfigMode; enabled: boolean; interval_seconds: number; labels: Record<string, string>; form_values: Record<string, unknown>; raw_toml: string; has_secrets?: boolean; revision: number; created_at: string; updated_at: string }
export interface MonitoringConfigInput { name: string; scope_kind: MonitoringScopeKind; scope_id?: string; plugin: string; mode: MonitoringConfigMode; enabled?: boolean; interval_seconds: number; labels?: Record<string, string>; form_values?: Record<string, unknown>; raw_toml?: string }
export interface TargetSnapshot { target_kind: "machine" | "cluster" | "app" | "container"; target_id: string; name: string; status: string; series_count: number; last_seen_at?: string; cpu_percent?: number | null; mem_percent?: number | null; cpu_millicores?: number | null; memory_bytes?: number | null; config_count: number }
export interface MonitoringOverview { active_machines: number; active_clusters: number; active_apps: number; total_configs: number; enabled_configs: number; total_series: number; active_series: number; defaults: MonitoringSettings; targets: TargetSnapshot[] }
export interface MetricDescriptor { metric_name: string; target_kind: string; plugin: string; series_count: number; last_seen_at: string; last_value: number }
export interface MetricLabelFacet { key: string; values: string[] }
export interface MonitoringFilter { cluster_ids?: string[]; environment_ids?: string[]; machine_ids?: string[]; app_ids?: string[]; labels?: Record<string, string[]> }
export interface QueryPoint { ts: number; value: number }
export interface QuerySeries { series_id: number; metric_name: string; target_kind: string; target_id: string; plugin: string; labels: Record<string, string>; latest: number; points: QueryPoint[] }
export interface QueryResult { metric_name: string; from: string; to: string; step_seconds: number; aggregation: string; series: QuerySeries[] }
export interface ValidateConfigResult { valid: boolean; rendered_toml?: string; error?: string }
export interface MonitoringDashboardPanelPayload { id: string; preset_id?: string; title: string; viz: "line" | "area" | "bar" | "stat" | "gauge" | "table"; metric: string; target_kind?: "all" | "machine" | "cluster" | "environment" | "app" | "container" | "system"; target_id?: string; target_ids?: string[]; labels?: Record<string, string[]>; plugin?: string; agg?: "avg" | "max" | "min" | "sum" | "last"; range?: "inherit" | "15m" | "1h" | "6h" | "24h" | "7d"; unit?: "auto" | "percent" | "bytes" | "millicores" | "seconds" | "ms" | "rps" | "number"; decimals?: number; min?: number; max?: number; warn_threshold?: number; crit_threshold?: number; legend?: boolean; series_limit?: number; refresh_seconds?: number; color_scheme?: "default" | "emerald" | "sky" | "amber" | "terra" | "plum"; col_span?: number; row_span?: number }
export interface MonitoringDashboard { id: string; workspace_id: string; name: string; description: string; time_range: "15m" | "1h" | "6h" | "24h" | "7d"; refresh_seconds: number; is_default: boolean; filters?: MonitoringFilter; panels: MonitoringDashboardPanelPayload[]; created_at: string; updated_at: string }
export interface MonitoringDashboardInput { name: string; description?: string; time_range?: "15m" | "1h" | "6h" | "24h" | "7d"; refresh_seconds?: number; is_default?: boolean; filters?: MonitoringFilter; panels: MonitoringDashboardPanelPayload[] }

const monPath = (ws: string, s: string) => workspacePath(ws, `/monitoring${s}`);
const configs = createWorkspaceResourceClient("/monitoring/configs"), dashboards = createWorkspaceResourceClient("/monitoring/dashboards");

export const getMonitoringOverview = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<MonitoringOverview>(c, monPath(ws, "/overview"), s);
export const listMonitoringPlugins = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<{ engine: string; plugins: PluginSchema[] }>(c, monPath(ws, "/plugins"), s);
export const listMonitoringConfigs = (c: ClientConfig, ws: string, f?: { scope_kind?: MonitoringScopeKind; scope_id?: string; plugin?: string }, s?: AbortSignal) => configs.list<MonitoringConfig[]>(c, ws, f, s);
export const createMonitoringConfig = (c: ClientConfig, ws: string, body: MonitoringConfigInput) => configs.create<MonitoringConfig>(c, ws, body);
export const updateMonitoringConfig = (c: ClientConfig, ws: string, id: string, body: MonitoringConfigInput) => configs.put<MonitoringConfig>(c, ws, id, body);
export const deleteMonitoringConfig = (c: ClientConfig, ws: string, id: string) => configs.remove(c, ws, id);
export const validateMonitoringConfig = (c: ClientConfig, ws: string, body: MonitoringConfigInput) => postJson<ValidateConfigResult>(c, monPath(ws, "/configs/validate"), body);
export const listMonitoringMetrics = (c: ClientConfig, ws: string, f?: { target_kind?: string; target_id?: string; q?: string }, s?: AbortSignal) => getJson<MetricDescriptor[]>(c, withQuery(monPath(ws, "/metrics"), f), s);
export const listMonitoringLabels = (c: ClientConfig, ws: string, f?: { metric?: string; target_kind?: string; target_id?: string }, s?: AbortSignal) => getJson<MetricLabelFacet[]>(c, withQuery(monPath(ws, "/labels"), f), s);
export function queryMonitoringRange(c: ClientConfig, ws: string, q: { metric: string; target_kind?: string; target_id?: string; target_ids?: string[]; cluster_ids?: string[]; plugin?: string; labels?: Record<string, string[]>; from?: string; to?: string; step?: number; agg?: "avg" | "max" | "min" | "sum" | "last" }, signal?: AbortSignal) {
  const p = new URLSearchParams({ metric: q.metric });
  if (q.target_kind) p.set("target_kind", q.target_kind);
  if (q.target_ids?.length) p.set("target_ids", q.target_ids.join(",")); else if (q.target_id) p.set("target_id", q.target_id);
  if (q.cluster_ids?.length) p.set("cluster_ids", q.cluster_ids.join(","));
  if (q.plugin) p.set("plugin", q.plugin);
  for (const [k, vals] of Object.entries(q.labels ?? {})) for (const v of vals) if (k.trim() && v.trim()) p.append("label", `${k.trim()}=${v.trim()}`);
  if (q.from) p.set("from", q.from); if (q.to) p.set("to", q.to); if (q.step) p.set("step", String(q.step)); if (q.agg) p.set("agg", q.agg);
  return getJson<QueryResult>(c, monPath(ws, `/query?${p}`), signal);
}
export const listMonitoringDashboards = (c: ClientConfig, ws: string, s?: AbortSignal) => dashboards.list<MonitoringDashboard[]>(c, ws, undefined, s);
export const getMonitoringDashboard = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => dashboards.get<MonitoringDashboard>(c, ws, id, s);
export const createMonitoringDashboard = (c: ClientConfig, ws: string, body: MonitoringDashboardInput) => dashboards.create<MonitoringDashboard>(c, ws, body);
export const updateMonitoringDashboard = (c: ClientConfig, ws: string, id: string, body: MonitoringDashboardInput) => dashboards.put<MonitoringDashboard>(c, ws, id, body);
export const deleteMonitoringDashboard = (c: ClientConfig, ws: string, id: string) => dashboards.remove(c, ws, id);
