import { request, type ClientConfig } from "./api";

function monitoringPath(workspaceId: string, suffix: string) {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/monitoring${suffix}`;
}

export type MonitoringScopeKind = "workspace" | "machine" | "cluster" | "app";
export type MonitoringConfigMode = "form" | "raw";

export interface PluginFieldSchema {
  key: string;
  type: "string" | "number" | "boolean" | "string_list" | "select" | "key_value" | "duration" | "secret";
  required?: boolean;
  default?: unknown;
  options?: string[];
  placeholder?: string;
  label: Record<string, string>;
  advanced?: boolean;
}

export interface PluginSchema {
  id: string;
  category: "host" | "probe" | "app" | "database" | "middleware" | "container" | "custom";
  name: Record<string, string>;
  default_enabled: boolean;
  scopes: MonitoringScopeKind[];
  instance_wrapper: boolean;
  fields: PluginFieldSchema[];
  sample_toml: string;
  supports_native_toml: boolean;
}

export interface MonitoringSettings {
  retention_days: number;
  default_interval_seconds: number;
  updated_at?: string;
}

export interface MonitoringConfig {
  id: string;
  workspace_id: string;
  name: string;
  scope_kind: MonitoringScopeKind;
  scope_id?: string;
  plugin: string;
  mode: MonitoringConfigMode;
  enabled: boolean;
  interval_seconds: number;
  labels: Record<string, string>;
  form_values: Record<string, unknown>;
  raw_toml: string;
  has_secrets?: boolean;
  revision: number;
  created_at: string;
  updated_at: string;
}

export interface MonitoringConfigInput {
  name: string;
  scope_kind: MonitoringScopeKind;
  scope_id?: string;
  plugin: string;
  mode: MonitoringConfigMode;
  enabled?: boolean;
  interval_seconds: number;
  labels?: Record<string, string>;
  form_values?: Record<string, unknown>;
  raw_toml?: string;
}

export interface TargetSnapshot {
  target_kind: "machine" | "cluster" | "app" | "container";
  target_id: string;
  name: string;
  status: string;
  series_count: number;
  last_seen_at?: string;
  cpu_percent?: number | null;
  mem_percent?: number | null;
  cpu_millicores?: number | null;
  memory_bytes?: number | null;
  config_count: number;
}

export interface MonitoringOverview {
  active_machines: number;
  active_clusters: number;
  active_apps: number;
  total_configs: number;
  enabled_configs: number;
  total_series: number;
  active_series: number;
  defaults: MonitoringSettings;
  targets: TargetSnapshot[];
}

export interface MetricDescriptor {
  metric_name: string;
  target_kind: string;
  plugin: string;
  series_count: number;
  last_seen_at: string;
  last_value: number;
}

export interface MetricLabelFacet {
  key: string;
  values: string[];
}

export interface MonitoringFilter {
  cluster_ids?: string[];
  environment_ids?: string[];
  machine_ids?: string[];
  app_ids?: string[];
  labels?: Record<string, string[]>;
}

export interface QueryPoint {
  ts: number;
  value: number;
}

export interface QuerySeries {
  series_id: number;
  metric_name: string;
  target_kind: string;
  target_id: string;
  plugin: string;
  labels: Record<string, string>;
  latest: number;
  points: QueryPoint[];
}

export interface QueryResult {
  metric_name: string;
  from: string;
  to: string;
  step_seconds: number;
  aggregation: string;
  series: QuerySeries[];
}

export interface ValidateConfigResult {
  valid: boolean;
  rendered_toml?: string;
  error?: string;
}

export interface MonitoringDashboardPanelPayload {
  id: string;
  preset_id?: string;
  title: string;
  viz: "line" | "area" | "bar" | "stat" | "gauge" | "table";
  metric: string;
  target_kind?: "all" | "machine" | "cluster" | "environment" | "app" | "container" | "system";
  target_id?: string;
  target_ids?: string[];
  labels?: Record<string, string[]>;
  plugin?: string;
  agg?: "avg" | "max" | "min" | "sum" | "last";
  range?: "inherit" | "15m" | "1h" | "6h" | "24h" | "7d";
  unit?: "auto" | "percent" | "bytes" | "millicores" | "seconds" | "ms" | "rps" | "number";
  decimals?: number;
  min?: number;
  max?: number;
  warn_threshold?: number;
  crit_threshold?: number;
  legend?: boolean;
  series_limit?: number;
  refresh_seconds?: number;
  color_scheme?: "default" | "emerald" | "sky" | "amber" | "terra" | "plum";
  col_span?: number;
  row_span?: number;
}

export interface MonitoringDashboard {
  id: string;
  workspace_id: string;
  name: string;
  description: string;
  time_range: "15m" | "1h" | "6h" | "24h" | "7d";
  refresh_seconds: number;
  is_default: boolean;
  filters?: MonitoringFilter;
  panels: MonitoringDashboardPanelPayload[];
  created_at: string;
  updated_at: string;
}

export interface MonitoringDashboardInput {
  name: string;
  description?: string;
  time_range?: "15m" | "1h" | "6h" | "24h" | "7d";
  refresh_seconds?: number;
  is_default?: boolean;
  filters?: MonitoringFilter;
  panels: MonitoringDashboardPanelPayload[];
}

export function getMonitoringOverview(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<MonitoringOverview>(config, monitoringPath(workspaceId, "/overview"), { signal });
}

export function listMonitoringPlugins(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<{ engine: string; plugins: PluginSchema[] }>(config, monitoringPath(workspaceId, "/plugins"), { signal });
}

export function listMonitoringConfigs(
  config: ClientConfig,
  workspaceId: string,
  filter?: { scope_kind?: MonitoringScopeKind; scope_id?: string; plugin?: string },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.scope_kind) params.set("scope_kind", filter.scope_kind);
  if (filter?.scope_id) params.set("scope_id", filter.scope_id);
  if (filter?.plugin) params.set("plugin", filter.plugin);
  const qs = params.toString();
  return request<MonitoringConfig[]>(config, monitoringPath(workspaceId, `/configs${qs ? `?${qs}` : ""}`), { signal });
}

export function createMonitoringConfig(config: ClientConfig, workspaceId: string, body: MonitoringConfigInput) {
  return request<MonitoringConfig>(config, monitoringPath(workspaceId, "/configs"), { method: "POST", body });
}

export function updateMonitoringConfig(
  config: ClientConfig,
  workspaceId: string,
  configId: string,
  body: MonitoringConfigInput,
) {
  return request<MonitoringConfig>(
    config,
    monitoringPath(workspaceId, `/configs/${encodeURIComponent(configId)}`),
    { method: "PUT", body },
  );
}

export function deleteMonitoringConfig(config: ClientConfig, workspaceId: string, configId: string) {
  return request<void>(config, monitoringPath(workspaceId, `/configs/${encodeURIComponent(configId)}`), {
    method: "DELETE",
  });
}

export function validateMonitoringConfig(config: ClientConfig, workspaceId: string, body: MonitoringConfigInput) {
  return request<ValidateConfigResult>(config, monitoringPath(workspaceId, "/configs/validate"), {
    method: "POST",
    body,
  });
}

export function listMonitoringMetrics(
  config: ClientConfig,
  workspaceId: string,
  filter?: { target_kind?: string; target_id?: string; q?: string },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.target_kind) params.set("target_kind", filter.target_kind);
  if (filter?.target_id) params.set("target_id", filter.target_id);
  if (filter?.q) params.set("q", filter.q);
  const qs = params.toString();
  return request<MetricDescriptor[]>(config, monitoringPath(workspaceId, `/metrics${qs ? `?${qs}` : ""}`), { signal });
}

export function listMonitoringLabels(
  config: ClientConfig,
  workspaceId: string,
  filter?: { metric?: string; target_kind?: string; target_id?: string },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.metric) params.set("metric", filter.metric);
  if (filter?.target_kind) params.set("target_kind", filter.target_kind);
  if (filter?.target_id) params.set("target_id", filter.target_id);
  const qs = params.toString();
  return request<MetricLabelFacet[]>(config, monitoringPath(workspaceId, `/labels${qs ? `?${qs}` : ""}`), { signal });
}

export function queryMonitoringRange(
  config: ClientConfig,
  workspaceId: string,
  query: {
    metric: string;
    target_kind?: string;
    target_id?: string;
    target_ids?: string[];
    cluster_ids?: string[];
    plugin?: string;
    labels?: Record<string, string[]>;
    from?: string;
    to?: string;
    step?: number;
    agg?: "avg" | "max" | "min" | "sum" | "last";
  },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  params.set("metric", query.metric);
  if (query.target_kind) params.set("target_kind", query.target_kind);
  if (query.target_ids && query.target_ids.length > 0) {
    params.set("target_ids", query.target_ids.join(","));
  } else if (query.target_id) {
    params.set("target_id", query.target_id);
  }
  if (query.cluster_ids && query.cluster_ids.length > 0) {
    params.set("cluster_ids", query.cluster_ids.join(","));
  }
  if (query.plugin) params.set("plugin", query.plugin);
  if (query.labels) {
    for (const [k, vals] of Object.entries(query.labels)) {
      for (const v of vals) {
        if (k.trim() && v.trim()) {
          params.append("label", `${k.trim()}=${v.trim()}`);
        }
      }
    }
  }
  if (query.from) params.set("from", query.from);
  if (query.to) params.set("to", query.to);
  if (query.step) params.set("step", String(query.step));
  if (query.agg) params.set("agg", query.agg);
  return request<QueryResult>(config, monitoringPath(workspaceId, `/query?${params.toString()}`), { signal });
}

export function listMonitoringDashboards(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<MonitoringDashboard[]>(config, monitoringPath(workspaceId, "/dashboards"), { signal });
}

export function getMonitoringDashboard(
  config: ClientConfig,
  workspaceId: string,
  dashboardId: string,
  signal?: AbortSignal,
) {
  return request<MonitoringDashboard>(
    config,
    monitoringPath(workspaceId, `/dashboards/${encodeURIComponent(dashboardId)}`),
    { signal },
  );
}

export function createMonitoringDashboard(
  config: ClientConfig,
  workspaceId: string,
  body: MonitoringDashboardInput,
) {
  return request<MonitoringDashboard>(config, monitoringPath(workspaceId, "/dashboards"), { method: "POST", body });
}

export function updateMonitoringDashboard(
  config: ClientConfig,
  workspaceId: string,
  dashboardId: string,
  body: MonitoringDashboardInput,
) {
  return request<MonitoringDashboard>(
    config,
    monitoringPath(workspaceId, `/dashboards/${encodeURIComponent(dashboardId)}`),
    { method: "PUT", body },
  );
}

export function deleteMonitoringDashboard(config: ClientConfig, workspaceId: string, dashboardId: string) {
  return request<void>(config, monitoringPath(workspaceId, `/dashboards/${encodeURIComponent(dashboardId)}`), {
    method: "DELETE",
  });
}
