import type { Locale } from "@/lib/messages";

/** Monitoring panel configuration types, color palettes, metric suggestions, and ID helper. */

export type MonitoringVizType = "line" | "area" | "bar" | "stat" | "gauge" | "table";
export type MonitoringRangePreset = "15m" | "1h" | "6h" | "24h" | "7d";
export type MonitoringAggMode = "avg" | "max" | "min" | "sum" | "last";
export type MonitoringUnit = "auto" | "percent" | "bytes" | "millicores" | "seconds" | "ms" | "rps" | "number";
export type MonitoringColorScheme = "default" | "emerald" | "sky" | "amber" | "terra" | "plum";
export type MonitoringTargetKind = "all" | "machine" | "cluster" | "environment" | "app" | "container" | "system";

export interface MonitoringFilterState {
  clusterIds?: string[];
  environmentIds?: string[];
  machineIds?: string[];
  appIds?: string[];
  labels?: Record<string, string[]>;
}

export interface MonitoringPanelFilterPatch {
  targetIds?: string[];
  labels?: Record<string, string[]>;
}

export interface MonitoringPanelConfig {
  id: string;
  presetId?: string;
  title: string;
  viz: MonitoringVizType;
  metric: string;
  targetKind: MonitoringTargetKind;
  targetId?: string;
  targetIds?: string[];
  labels?: Record<string, string[]>;
  plugin?: string;
  agg: MonitoringAggMode;
  range: MonitoringRangePreset | "inherit";
  unit: MonitoringUnit;
  decimals?: number;
  min?: number;
  max?: number;
  warnThreshold?: number;
  critThreshold?: number;
  legend: boolean;
  seriesLimit: number;
  refreshSeconds: number;
  colorScheme: MonitoringColorScheme;
  colSpan: number;
  rowSpan: number;
}

export interface MonitoringPanelPreset {
  id: string;
  category: "host" | "cluster" | "app" | "probe";
  title: Record<Locale, string>;
  recommendedSizes: readonly ("1x1" | "2x1" | "2x2" | "3x2" | "4x2" | "4x4" | "6x4")[];
  panel: Omit<MonitoringPanelConfig, "id">;
}

export interface MonitoringDashboardTemplate {
  id: string;
  title: Record<Locale, string>;
  timeRange: MonitoringRangePreset;
  refreshSeconds: number;
  panels: Omit<MonitoringPanelConfig, "id">[];
}

export interface ResolvedPanelQueryFilter {
  targetKind?: string;
  targetIds?: string[];
  clusterIds?: string[];
  labels?: Record<string, string[]>;
  impossible: boolean;
}

export const MONITORING_RANGE_MS: Record<MonitoringRangePreset, number> = {
  "15m": 15 * 60 * 1000,
  "1h": 60 * 60 * 1000,
  "6h": 6 * 60 * 60 * 1000,
  "24h": 24 * 60 * 60 * 1000,
  "7d": 7 * 24 * 60 * 60 * 1000,
};

export const MONITORING_COLOR_PALETTES: Record<MonitoringColorScheme, readonly string[]> = {
  default: ["var(--chart-1)", "var(--chart-2)", "var(--chart-3)", "var(--sky)", "var(--amber)", "var(--plum)"],
  emerald: ["var(--chart-1)", "var(--jade)", "var(--brand-500)", "var(--brand-400)", "var(--sage)", "var(--ok)"],
  sky: ["var(--sky)", "var(--info)", "var(--chart-2)", "var(--chart-1)", "var(--plum)", "var(--jade)"],
  amber: ["var(--amber)", "var(--warn)", "var(--terra)", "var(--chart-3)", "var(--brand-500)", "var(--sky)"],
  terra: ["var(--terra)", "var(--chart-3)", "var(--amber)", "var(--plum)", "var(--chart-1)", "var(--sky)"],
  plum: ["var(--plum)", "var(--sky)", "var(--chart-2)", "var(--terra)", "var(--jade)", "var(--amber)"],
};

export const COMMON_METRIC_SUGGESTIONS: readonly string[] = [
  "cpu_usage_active",
  "mem_used_percent",
  "mem_used",
  "system_load1",
  "system_load5",
  "system_load_norm_5",
  "disk_used_percent",
  "diskio_read_bytes",
  "diskio_write_bytes",
  "net_bytes_recv",
  "net_bytes_sent",
  "processes_total",
  "cluster_cpu_millicores",
  "cluster_cpu_utilization_percent",
  "cluster_memory_bytes",
  "cluster_memory_utilization_percent",
  "cluster_nodes_ready",
  "cluster_node_cpu_millicores",
  "cluster_node_memory_bytes",
  "app_cpu_millicores",
  "app_memory_bytes",
  "app_pods_ready",
  "app_pods_total",
  "app_container_restarts",
  "app_container_restarts_15m",
  "http_response_response_time",
  "http_response_response_code",
  "http_response_result_code",
  "ping_average_response_ms",
  "ping_percent_packet_loss",
];

let panelIdCounter = 0;

export function createPanelId(prefix = "panel"): string {
  panelIdCounter += 1;
  return `${prefix}_${Date.now().toString(36)}_${panelIdCounter.toString(36)}`;
}
