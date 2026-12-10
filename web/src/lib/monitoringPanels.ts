import type { Locale } from "@/lib/messages";
import type { MonitoringDashboardPanelPayload, MonitoringFilter, QuerySeries } from "@/lib/monitoring";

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

export const MONITORING_PRESETS: readonly MonitoringPanelPreset[] = [
  {
    id: "host-cpu-area",
    category: "host",
    title: { "zh-CN": "主机 CPU 使用率", en: "Host CPU %" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "host-cpu-area",
      title: "Host CPU %",
      viz: "area",
      metric: "cpu_usage_active",
      targetKind: "machine",
      agg: "avg",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 75,
      critThreshold: 90,
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "emerald",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "host-cpu-gauge",
    category: "host",
    title: { "zh-CN": "CPU 实时水位", en: "CPU Gauge" },
    recommendedSizes: ["1x1", "2x2", "3x2"],
    panel: {
      presetId: "host-cpu-gauge",
      title: "CPU Gauge",
      viz: "gauge",
      metric: "cpu_usage_active",
      targetKind: "machine",
      agg: "last",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 75,
      critThreshold: 90,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 15,
      colorScheme: "emerald",
      colSpan: 3,
      rowSpan: 2,
    },
  },
  {
    id: "host-mem-area",
    category: "host",
    title: { "zh-CN": "主机内存使用率", en: "Host Memory %" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "host-mem-area",
      title: "Host Memory %",
      viz: "area",
      metric: "mem_used_percent",
      targetKind: "machine",
      agg: "avg",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 80,
      critThreshold: 92,
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "sky",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "host-mem-gauge",
    category: "host",
    title: { "zh-CN": "内存实时水位", en: "Memory Gauge" },
    recommendedSizes: ["1x1", "2x2", "3x2"],
    panel: {
      presetId: "host-mem-gauge",
      title: "Memory Gauge",
      viz: "gauge",
      metric: "mem_used_percent",
      targetKind: "machine",
      agg: "last",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 80,
      critThreshold: 92,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 15,
      colorScheme: "sky",
      colSpan: 3,
      rowSpan: 2,
    },
  },
  {
    id: "host-load-stat",
    category: "host",
    title: { "zh-CN": "系统负载 (1m)", en: "System Load (1m)" },
    recommendedSizes: ["1x1", "2x1", "2x2", "3x2"],
    panel: {
      presetId: "host-load-stat",
      title: "System Load (1m)",
      viz: "stat",
      metric: "system_load1",
      targetKind: "machine",
      agg: "avg",
      range: "1h",
      unit: "number",
      decimals: 2,
      warnThreshold: 4,
      critThreshold: 8,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "default",
      colSpan: 3,
      rowSpan: 1,
    },
  },
  {
    id: "host-disk-bar",
    category: "host",
    title: { "zh-CN": "磁盘空间使用率", en: "Disk Usage %" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "host-disk-bar",
      title: "Disk Usage %",
      viz: "bar",
      metric: "disk_used_percent",
      targetKind: "machine",
      agg: "max",
      range: "6h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 80,
      critThreshold: 90,
      legend: true,
      seriesLimit: 8,
      refreshSeconds: 60,
      colorScheme: "amber",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "host-net-recv",
    category: "host",
    title: { "zh-CN": "网络接收字节", en: "Network Rx" },
    recommendedSizes: ["2x2", "3x2", "4x2"],
    panel: {
      presetId: "host-net-recv",
      title: "Network Rx",
      viz: "area",
      metric: "net_bytes_recv",
      targetKind: "machine",
      agg: "avg",
      range: "1h",
      unit: "bytes",
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "sky",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "host-net-sent",
    category: "host",
    title: { "zh-CN": "网络发送字节", en: "Network Tx" },
    recommendedSizes: ["2x2", "3x2", "4x2"],
    panel: {
      presetId: "host-net-sent",
      title: "Network Tx",
      viz: "line",
      metric: "net_bytes_sent",
      targetKind: "machine",
      agg: "avg",
      range: "1h",
      unit: "bytes",
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "plum",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "host-processes-stat",
    category: "host",
    title: { "zh-CN": "系统进程总数", en: "Processes" },
    recommendedSizes: ["1x1", "2x1", "2x2"],
    panel: {
      presetId: "host-processes-stat",
      title: "Processes",
      viz: "stat",
      metric: "processes_total",
      targetKind: "machine",
      agg: "last",
      range: "1h",
      unit: "number",
      decimals: 0,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "default",
      colSpan: 3,
      rowSpan: 1,
    },
  },
  {
    id: "cluster-cpu-area",
    category: "cluster",
    title: { "zh-CN": "集群 CPU 用量", en: "Cluster CPU" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "cluster-cpu-area",
      title: "Cluster CPU",
      viz: "area",
      metric: "cluster_cpu_millicores",
      targetKind: "cluster",
      agg: "avg",
      range: "1h",
      unit: "millicores",
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "emerald",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "cluster-cpu-util-gauge",
    category: "cluster",
    title: { "zh-CN": "集群 CPU 利用率", en: "Cluster CPU %" },
    recommendedSizes: ["1x1", "2x2", "3x2"],
    panel: {
      presetId: "cluster-cpu-util-gauge",
      title: "Cluster CPU %",
      viz: "gauge",
      metric: "cluster_cpu_utilization_percent",
      targetKind: "cluster",
      agg: "last",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 75,
      critThreshold: 90,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "emerald",
      colSpan: 3,
      rowSpan: 2,
    },
  },
  {
    id: "cluster-mem-area",
    category: "cluster",
    title: { "zh-CN": "集群内存用量", en: "Cluster Memory" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "cluster-mem-area",
      title: "Cluster Memory",
      viz: "area",
      metric: "cluster_memory_bytes",
      targetKind: "cluster",
      agg: "avg",
      range: "1h",
      unit: "bytes",
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "sky",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "cluster-mem-util-gauge",
    category: "cluster",
    title: { "zh-CN": "集群内存利用率", en: "Cluster Memory %" },
    recommendedSizes: ["1x1", "2x2", "3x2"],
    panel: {
      presetId: "cluster-mem-util-gauge",
      title: "Cluster Memory %",
      viz: "gauge",
      metric: "cluster_memory_utilization_percent",
      targetKind: "cluster",
      agg: "last",
      range: "1h",
      unit: "percent",
      min: 0,
      max: 100,
      warnThreshold: 80,
      critThreshold: 92,
      legend: false,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "sky",
      colSpan: 3,
      rowSpan: 2,
    },
  },
  {
    id: "cluster-nodes-ready-stat",
    category: "cluster",
    title: { "zh-CN": "集群就绪节点", en: "Ready Nodes" },
    recommendedSizes: ["1x1", "2x1", "2x2"],
    panel: {
      presetId: "cluster-nodes-ready-stat",
      title: "Ready Nodes",
      viz: "stat",
      metric: "cluster_nodes_ready",
      targetKind: "cluster",
      agg: "sum",
      range: "1h",
      unit: "number",
      decimals: 0,
      legend: false,
      seriesLimit: 10,
      refreshSeconds: 30,
      colorScheme: "emerald",
      colSpan: 3,
      rowSpan: 1,
    },
  },
  {
    id: "cluster-node-cpu-table",
    category: "cluster",
    title: { "zh-CN": "节点 CPU 排行", en: "Node CPU Top" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4", "6x4"],
    panel: {
      presetId: "cluster-node-cpu-table",
      title: "Node CPU Top",
      viz: "table",
      metric: "cluster_node_cpu_millicores",
      targetKind: "cluster",
      agg: "last",
      range: "1h",
      unit: "millicores",
      legend: false,
      seriesLimit: 12,
      refreshSeconds: 30,
      colorScheme: "default",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "app-cpu-line",
    category: "app",
    title: { "zh-CN": "应用 CPU 用量", en: "App CPU" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "app-cpu-line",
      title: "App CPU",
      viz: "line",
      metric: "app_cpu_millicores",
      targetKind: "app",
      agg: "avg",
      range: "1h",
      unit: "millicores",
      legend: true,
      seriesLimit: 8,
      refreshSeconds: 30,
      colorScheme: "terra",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "app-mem-area",
    category: "app",
    title: { "zh-CN": "应用内存用量", en: "App Memory" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "app-mem-area",
      title: "App Memory",
      viz: "area",
      metric: "app_memory_bytes",
      targetKind: "app",
      agg: "avg",
      range: "1h",
      unit: "bytes",
      legend: true,
      seriesLimit: 8,
      refreshSeconds: 30,
      colorScheme: "plum",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "app-pods-ready-stat",
    category: "app",
    title: { "zh-CN": "应用就绪副本", en: "Ready Pods" },
    recommendedSizes: ["1x1", "2x1", "2x2"],
    panel: {
      presetId: "app-pods-ready-stat",
      title: "Ready Pods",
      viz: "stat",
      metric: "app_pods_ready",
      targetKind: "app",
      agg: "sum",
      range: "1h",
      unit: "number",
      decimals: 0,
      legend: false,
      seriesLimit: 12,
      refreshSeconds: 30,
      colorScheme: "emerald",
      colSpan: 3,
      rowSpan: 1,
    },
  },
  {
    id: "app-restarts-bar",
    category: "app",
    title: { "zh-CN": "容器重启次数", en: "Container Restarts" },
    recommendedSizes: ["2x2", "3x2", "4x2", "4x4"],
    panel: {
      presetId: "app-restarts-bar",
      title: "Container Restarts",
      viz: "bar",
      metric: "app_container_restarts",
      targetKind: "app",
      agg: "max",
      range: "6h",
      unit: "number",
      decimals: 0,
      warnThreshold: 1,
      critThreshold: 5,
      legend: true,
      seriesLimit: 8,
      refreshSeconds: 60,
      colorScheme: "amber",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "probe-http-latency",
    category: "probe",
    title: { "zh-CN": "HTTP 拨测响应时间", en: "HTTP Latency" },
    recommendedSizes: ["2x2", "3x2", "4x2"],
    panel: {
      presetId: "probe-http-latency",
      title: "HTTP Latency",
      viz: "line",
      metric: "http_response_response_time",
      targetKind: "all",
      agg: "avg",
      range: "1h",
      unit: "seconds",
      warnThreshold: 1,
      critThreshold: 3,
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "sky",
      colSpan: 6,
      rowSpan: 2,
    },
  },
  {
    id: "probe-ping-latency",
    category: "probe",
    title: { "zh-CN": "ICMP Ping 延迟", en: "Ping RTT" },
    recommendedSizes: ["2x2", "3x2", "4x2"],
    panel: {
      presetId: "probe-ping-latency",
      title: "Ping RTT",
      viz: "line",
      metric: "ping_average_response_ms",
      targetKind: "all",
      agg: "avg",
      range: "1h",
      unit: "ms",
      warnThreshold: 80,
      critThreshold: 200,
      legend: true,
      seriesLimit: 6,
      refreshSeconds: 30,
      colorScheme: "amber",
      colSpan: 6,
      rowSpan: 2,
    },
  },
];

function presetById(id: string): Omit<MonitoringPanelConfig, "id"> {
  const found = MONITORING_PRESETS.find((item) => item.id === id);
  return found ? found.panel : MONITORING_PRESETS[0]!.panel;
}

export const MONITORING_DASHBOARD_TEMPLATES: readonly MonitoringDashboardTemplate[] = [
  {
    id: "host-overview",
    title: { "zh-CN": "主机全览", en: "Host Overview" },
    timeRange: "1h",
    refreshSeconds: 30,
    panels: [
      { ...presetById("host-cpu-gauge"), colSpan: 3, rowSpan: 2, range: "inherit" },
      { ...presetById("host-mem-gauge"), colSpan: 3, rowSpan: 2, range: "inherit" },
      { ...presetById("host-load-stat"), colSpan: 3, rowSpan: 2, range: "inherit" },
      { ...presetById("host-processes-stat"), colSpan: 3, rowSpan: 2, range: "inherit" },
      { ...presetById("host-cpu-area"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("host-mem-area"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("host-disk-bar"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("host-net-recv"), colSpan: 6, rowSpan: 2, range: "inherit" },
    ],
  },
  {
    id: "cluster-panorama",
    title: { "zh-CN": "集群全景", en: "Cluster Panorama" },
    timeRange: "1h",
    refreshSeconds: 30,
    panels: [
      { ...presetById("cluster-nodes-ready-stat"), colSpan: 4, rowSpan: 2, range: "inherit" },
      { ...presetById("cluster-cpu-util-gauge"), colSpan: 4, rowSpan: 2, range: "inherit" },
      { ...presetById("cluster-mem-util-gauge"), colSpan: 4, rowSpan: 2, range: "inherit" },
      { ...presetById("cluster-cpu-area"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("cluster-mem-area"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("cluster-node-cpu-table"), colSpan: 12, rowSpan: 2, range: "inherit" },
    ],
  },
  {
    id: "app-containers",
    title: { "zh-CN": "应用与容器", en: "Apps & Containers" },
    timeRange: "1h",
    refreshSeconds: 30,
    panels: [
      { ...presetById("app-pods-ready-stat"), colSpan: 4, rowSpan: 2, range: "inherit" },
      { ...presetById("app-restarts-bar"), colSpan: 8, rowSpan: 2, range: "inherit" },
      { ...presetById("app-cpu-line"), colSpan: 6, rowSpan: 2, range: "inherit" },
      { ...presetById("app-mem-area"), colSpan: 6, rowSpan: 2, range: "inherit" },
    ],
  },
  {
    id: "blank",
    title: { "zh-CN": "空白表盘", en: "Blank Dashboard" },
    timeRange: "1h",
    refreshSeconds: 0,
    panels: [],
  },
];

export function presetToPanelConfig(
  preset: MonitoringPanelPreset,
  locale: Locale,
  overrides?: Partial<MonitoringPanelConfig>,
): MonitoringPanelConfig {
  return {
    ...preset.panel,
    id: createPanelId("panel"),
    title: preset.title[locale] ?? preset.title.en,
    ...overrides,
  };
}

export function createDefaultCustomPanel(locale: Locale): MonitoringPanelConfig {
  return {
    id: createPanelId("panel"),
    title: locale === "zh-CN" ? "自定义监控指标" : "Custom Metric",
    viz: "area",
    metric: "cpu_usage_active",
    targetKind: "all",
    agg: "avg",
    range: "1h",
    unit: "auto",
    legend: true,
    seriesLimit: 6,
    refreshSeconds: 30,
    colorScheme: "default",
    colSpan: 6,
    rowSpan: 2,
  };
}

export function normalizeMonitoringPanel(raw: unknown, fallbackTitle = "CPU Usage"): MonitoringPanelConfig {
  const obj = typeof raw === "object" && raw !== null && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
  const viz =
    obj.viz === "line" ||
    obj.viz === "area" ||
    obj.viz === "bar" ||
    obj.viz === "stat" ||
    obj.viz === "gauge" ||
    obj.viz === "table"
      ? obj.viz
      : "area";
  const targetKind =
    obj.targetKind === "machine" ||
    obj.targetKind === "cluster" ||
    obj.targetKind === "environment" ||
    obj.targetKind === "app" ||
    obj.targetKind === "container" ||
    obj.targetKind === "system" ||
    obj.targetKind === "all"
      ? obj.targetKind
      : "all";
  const agg =
    obj.agg === "avg" || obj.agg === "max" || obj.agg === "min" || obj.agg === "sum" || obj.agg === "last"
      ? obj.agg
      : "avg";
  const range =
    obj.range === "inherit" ||
    obj.range === "15m" ||
    obj.range === "1h" ||
    obj.range === "6h" ||
    obj.range === "24h" ||
    obj.range === "7d"
      ? obj.range
      : "1h";
  const unit =
    obj.unit === "auto" ||
    obj.unit === "percent" ||
    obj.unit === "bytes" ||
    obj.unit === "millicores" ||
    obj.unit === "seconds" ||
    obj.unit === "ms" ||
    obj.unit === "rps" ||
    obj.unit === "number"
      ? obj.unit
      : "auto";
  const colorScheme =
    obj.colorScheme === "default" ||
    obj.colorScheme === "emerald" ||
    obj.colorScheme === "sky" ||
    obj.colorScheme === "amber" ||
    obj.colorScheme === "terra" ||
    obj.colorScheme === "plum"
      ? obj.colorScheme
      : "default";

  const metric = typeof obj.metric === "string" && obj.metric.trim() ? obj.metric.trim() : "cpu_usage_active";
  const title = typeof obj.title === "string" && obj.title.trim() ? obj.title.trim() : fallbackTitle || metric;
  const legacyTargetId = typeof obj.targetId === "string" && obj.targetId.trim() ? obj.targetId.trim() : undefined;
  const rawTargetIds = Array.isArray(obj.targetIds)
    ? obj.targetIds.filter((item): item is string => typeof item === "string")
    : [];
  const mergedTargetIds = normalizeFilterIdList([
    ...(legacyTargetId ? [legacyTargetId] : []),
    ...rawTargetIds,
  ]);
  const labels = normalizeFilterLabels(obj.labels);

  return {
    id: typeof obj.id === "string" && obj.id.trim() ? obj.id.trim() : createPanelId("panel"),
    presetId: typeof obj.presetId === "string" ? obj.presetId : undefined,
    title,
    viz,
    metric,
    targetKind,
    targetId: mergedTargetIds.length === 1 ? mergedTargetIds[0] : undefined,
    targetIds: mergedTargetIds.length > 0 ? mergedTargetIds : undefined,
    labels,
    plugin: typeof obj.plugin === "string" && obj.plugin.trim() ? obj.plugin.trim() : undefined,
    agg,
    range,
    unit,
    decimals: typeof obj.decimals === "number" && Number.isFinite(obj.decimals) ? obj.decimals : undefined,
    min: typeof obj.min === "number" && Number.isFinite(obj.min) ? obj.min : undefined,
    max: typeof obj.max === "number" && Number.isFinite(obj.max) ? obj.max : undefined,
    warnThreshold:
      typeof obj.warnThreshold === "number" && Number.isFinite(obj.warnThreshold) ? obj.warnThreshold : undefined,
    critThreshold:
      typeof obj.critThreshold === "number" && Number.isFinite(obj.critThreshold) ? obj.critThreshold : undefined,
    legend: typeof obj.legend === "boolean" ? obj.legend : true,
    seriesLimit:
      typeof obj.seriesLimit === "number" && obj.seriesLimit >= 1 && obj.seriesLimit <= 50 ? obj.seriesLimit : 6,
    refreshSeconds:
      typeof obj.refreshSeconds === "number" && obj.refreshSeconds >= 0 && obj.refreshSeconds <= 3600
        ? obj.refreshSeconds
        : 30,
    colorScheme,
    colSpan: typeof obj.colSpan === "number" && obj.colSpan >= 2 && obj.colSpan <= 12 ? obj.colSpan : 6,
    rowSpan: typeof obj.rowSpan === "number" && obj.rowSpan >= 1 && obj.rowSpan <= 4 ? obj.rowSpan : 2,
  };
}

export function resolvePanelUnit(unit: MonitoringUnit, metricName: string): Exclude<MonitoringUnit, "auto"> {
  if (unit !== "auto") return unit;
  const lower = metricName.toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active") || lower.includes("usage_idle")) return "percent";
  if (lower.includes("millicores")) return "millicores";
  if (
    lower.includes("bytes") ||
    lower.includes("mem_used") ||
    lower.includes("mem_total") ||
    (lower.includes("disk_") && !lower.includes("inode"))
  ) {
    return "bytes";
  }
  if (lower.endsWith("_ms") || lower.includes("_ms_")) return "ms";
  if (lower.includes("response_time") || lower.includes("duration_seconds")) return "seconds";
  if (lower.includes("_rps") || lower.includes("requests_per_second")) return "rps";
  return "number";
}

export function formatPanelValue(
  value: number,
  unit: MonitoringUnit,
  metricName = "",
  decimals?: number,
): string {
  if (!Number.isFinite(value)) return "—";
  const resolved = resolvePanelUnit(unit, metricName);
  const fixed = (fallback: number) => (typeof decimals === "number" ? Math.max(0, Math.min(4, decimals)) : fallback);

  if (resolved === "percent") return `${value.toFixed(fixed(1))}%`;
  if (resolved === "millicores") {
    return value >= 1000 ? `${(value / 1000).toFixed(fixed(2))} core` : `${value.toFixed(fixed(0))} m`;
  }
  if (resolved === "bytes") {
    const abs = Math.abs(value);
    if (abs >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(fixed(2))} GiB`;
    if (abs >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(fixed(1))} MiB`;
    if (abs >= 1024) return `${(value / 1024).toFixed(fixed(1))} KiB`;
    return `${value.toFixed(fixed(0))} B`;
  }
  if (resolved === "ms") {
    return value >= 1000 ? `${(value / 1000).toFixed(fixed(2))} s` : `${value.toFixed(fixed(1))} ms`;
  }
  if (resolved === "seconds") {
    return value < 1 ? `${(value * 1000).toFixed(fixed(0))} ms` : `${value.toFixed(fixed(2))} s`;
  }
  if (resolved === "rps") {
    return `${value.toFixed(fixed(1))}/s`;
  }
  if (Math.abs(value) >= 1_000_000) return `${(value / 1_000_000).toFixed(fixed(2))}M`;
  if (Math.abs(value) >= 1_000) return `${(value / 1_000).toFixed(fixed(1))}k`;
  if (typeof decimals === "number") return value.toFixed(fixed(0));
  return Number.isInteger(value) ? String(value) : value.toFixed(2);
}

export function computeSeriesSummary(
  series: QuerySeries[],
  agg: MonitoringAggMode,
): { value: number; min: number; max: number } | null {
  if (series.length === 0) return null;
  const latestVals: number[] = [];
  let min = Infinity;
  let max = -Infinity;

  for (const s of series) {
    const lastPt = s.points[s.points.length - 1]?.value;
    const val = typeof lastPt === "number" && Number.isFinite(lastPt) ? lastPt : s.latest;
    if (Number.isFinite(val)) latestVals.push(val);
    for (const p of s.points) {
      if (p.value < min) min = p.value;
      if (p.value > max) max = p.value;
    }
    if (s.points.length === 0 && Number.isFinite(s.latest)) {
      if (s.latest < min) min = s.latest;
      if (s.latest > max) max = s.latest;
    }
  }
  if (latestVals.length === 0) return null;

  let value = latestVals[0]!;
  if (agg === "sum") value = latestVals.reduce((a, b) => a + b, 0);
  else if (agg === "max") value = Math.max(...latestVals);
  else if (agg === "min") value = Math.min(...latestVals);
  else if (agg === "avg") value = latestVals.reduce((a, b) => a + b, 0) / latestVals.length;
  else value = latestVals.reduce((a, b) => a + b, 0) / latestVals.length;

  return {
    value,
    min: Number.isFinite(min) ? min : value,
    max: Number.isFinite(max) ? max : value,
  };
}

export function thresholdTone(
  value: number | null | undefined,
  warn?: number,
  crit?: number,
): "ok" | "warn" | "err" | "neutral" {
  if (value == null || !Number.isFinite(value)) return "neutral";
  if (typeof crit === "number" && value >= crit) return "err";
  if (typeof warn === "number" && value >= warn) return "warn";
  if (typeof warn === "number" || typeof crit === "number") return "ok";
  return "neutral";
}

export function panelToPayload(panel: MonitoringPanelConfig): MonitoringDashboardPanelPayload {
  const targetIds = normalizeFilterIdList([
    ...(panel.targetId ? [panel.targetId] : []),
    ...(panel.targetIds ?? []),
  ]);
  return {
    id: panel.id,
    preset_id: panel.presetId,
    title: panel.title,
    viz: panel.viz,
    metric: panel.metric,
    target_kind: panel.targetKind,
    target_id: targetIds.length === 1 ? targetIds[0] : undefined,
    target_ids: targetIds.length > 0 ? targetIds : undefined,
    labels: normalizeFilterLabels(panel.labels),
    plugin: panel.plugin,
    agg: panel.agg,
    range: panel.range,
    unit: panel.unit,
    decimals: panel.decimals,
    min: panel.min,
    max: panel.max,
    warn_threshold: panel.warnThreshold,
    crit_threshold: panel.critThreshold,
    legend: panel.legend,
    series_limit: panel.seriesLimit,
    refresh_seconds: panel.refreshSeconds,
    color_scheme: panel.colorScheme,
    col_span: panel.colSpan,
    row_span: panel.rowSpan,
  };
}

export function payloadToPanel(raw: MonitoringDashboardPanelPayload): MonitoringPanelConfig {
  return normalizeMonitoringPanel({
    id: raw.id,
    presetId: raw.preset_id,
    title: raw.title,
    viz: raw.viz,
    metric: raw.metric,
    targetKind: raw.target_kind,
    targetId: raw.target_id,
    targetIds: raw.target_ids,
    labels: raw.labels,
    plugin: raw.plugin,
    agg: raw.agg,
    range: raw.range,
    unit: raw.unit,
    decimals: raw.decimals,
    min: raw.min,
    max: raw.max,
    warnThreshold: raw.warn_threshold,
    critThreshold: raw.crit_threshold,
    legend: raw.legend,
    seriesLimit: raw.series_limit,
    refreshSeconds: raw.refresh_seconds,
    colorScheme: raw.color_scheme,
    colSpan: raw.col_span,
    rowSpan: raw.row_span,
  });
}

export function normalizeFilterIdList(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

export function normalizeFilterLabels(raw: unknown): Record<string, string[]> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, string[]> = {};
  for (const [rawKey, rawVals] of Object.entries(raw as Record<string, unknown>)) {
    const key = rawKey.trim();
    if (!key) continue;
    const vals = normalizeFilterIdList(rawVals);
    if (vals.length > 0) {
      out[key] = vals;
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function normalizeMonitoringFilterState(raw: unknown): MonitoringFilterState {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const obj = raw as Record<string, unknown>;
  const clusterIds = normalizeFilterIdList(obj.clusterIds ?? obj.cluster_ids);
  const environmentIds = normalizeFilterIdList(obj.environmentIds ?? obj.environment_ids);
  const machineIds = normalizeFilterIdList(obj.machineIds ?? obj.machine_ids);
  const appIds = normalizeFilterIdList(obj.appIds ?? obj.app_ids);
  const labels = normalizeFilterLabels(obj.labels);
  return {
    clusterIds: clusterIds.length > 0 ? clusterIds : undefined,
    environmentIds: environmentIds.length > 0 ? environmentIds : undefined,
    machineIds: machineIds.length > 0 ? machineIds : undefined,
    appIds: appIds.length > 0 ? appIds : undefined,
    labels,
  };
}

export function fromApiMonitoringFilter(raw?: MonitoringFilter | null): MonitoringFilterState {
  return normalizeMonitoringFilterState(raw);
}

export function toApiMonitoringFilter(state?: MonitoringFilterState | null): MonitoringFilter {
  const norm = normalizeMonitoringFilterState(state);
  return {
    cluster_ids: norm.clusterIds,
    environment_ids: norm.environmentIds,
    machine_ids: norm.machineIds,
    app_ids: norm.appIds,
    labels: norm.labels,
  };
}

export function countMonitoringFilters(state?: MonitoringFilterState | null): number {
  if (!state) return 0;
  let count = 0;
  count += state.clusterIds?.length ?? 0;
  count += state.environmentIds?.length ?? 0;
  count += state.machineIds?.length ?? 0;
  count += state.appIds?.length ?? 0;
  if (state.labels) {
    for (const vals of Object.values(state.labels)) {
      count += vals.length;
    }
  }
  return count;
}

export function isMonitoringFilterEmpty(state?: MonitoringFilterState | null): boolean {
  return countMonitoringFilters(state) === 0;
}

export function monitoringFiltersEqual(a?: MonitoringFilterState | null, b?: MonitoringFilterState | null): boolean {
  const normA = normalizeMonitoringFilterState(a);
  const normB = normalizeMonitoringFilterState(b);
  const sortList = (items?: string[]) => [...(items ?? [])].sort().join("\0");
  if (sortList(normA.clusterIds) !== sortList(normB.clusterIds)) return false;
  if (sortList(normA.environmentIds) !== sortList(normB.environmentIds)) return false;
  if (sortList(normA.machineIds) !== sortList(normB.machineIds)) return false;
  if (sortList(normA.appIds) !== sortList(normB.appIds)) return false;
  const keysA = Object.keys(normA.labels ?? {}).sort();
  const keysB = Object.keys(normB.labels ?? {}).sort();
  if (keysA.join("\0") !== keysB.join("\0")) return false;
  for (const key of keysA) {
    if (sortList(normA.labels?.[key]) !== sortList(normB.labels?.[key])) return false;
  }
  return true;
}

function intersectLists(left: string[], right: string[]): string[] {
  const rightSet = new Set(right);
  return left.filter((item) => rightSet.has(item));
}

export interface ResolvedPanelQueryFilter {
  targetKind?: string;
  targetIds?: string[];
  clusterIds?: string[];
  labels?: Record<string, string[]>;
  impossible: boolean;
}

/**
 * Merges a panel's own target/label filters with an optional dashboard/zone filter.
 * Overlapping target or label dimensions intersect; empty intersections short-circuit as impossible.
 */
export function resolvePanelQueryFilter(
  panel: Pick<MonitoringPanelConfig, "targetKind" | "targetId" | "targetIds" | "labels">,
  globalFilter?: MonitoringFilterState | null,
): ResolvedPanelQueryFilter {
  const panelTargets = normalizeFilterIdList([
    ...(panel.targetId ? [panel.targetId] : []),
    ...(panel.targetIds ?? []),
  ]);
  const globalClusterIds = normalizeFilterIdList(globalFilter?.clusterIds);
  const globalEnvironmentIds = normalizeFilterIdList(globalFilter?.environmentIds);

  let globalTargets: string[] = [];
  if (globalFilter) {
    if (panel.targetKind === "machine") {
      globalTargets = normalizeFilterIdList(globalFilter.machineIds);
    } else if (panel.targetKind === "cluster") {
      globalTargets = globalClusterIds;
    } else if (panel.targetKind === "environment") {
      globalTargets = globalEnvironmentIds;
    } else if (panel.targetKind === "app" || panel.targetKind === "container") {
      globalTargets = normalizeFilterIdList(globalFilter.appIds);
    } else if (panel.targetKind === "system") {
      globalTargets = [];
    } else {
      globalTargets = normalizeFilterIdList([
        ...(globalFilter.machineIds ?? []),
        ...(globalFilter.environmentIds ?? []),
        ...(globalFilter.appIds ?? []),
      ]);
    }
  }

  let effectiveTargets: string[] | undefined;
  if (panelTargets.length > 0 && globalTargets.length > 0) {
    const overlap = intersectLists(panelTargets, globalTargets);
    if (overlap.length === 0) {
      return { impossible: true };
    }
    effectiveTargets = overlap;
  } else if (panelTargets.length > 0) {
    effectiveTargets = panelTargets;
  } else if (globalTargets.length > 0) {
    effectiveTargets = globalTargets;
  }

  const mergedLabels: Record<string, string[]> = {};
  const addLabelConstraint = (key: string, values: string[]): boolean => {
    const cleaned = normalizeFilterIdList(values);
    if (cleaned.length === 0) return true;
    const existing = mergedLabels[key];
    if (existing && existing.length > 0) {
      const overlap = intersectLists(existing, cleaned);
      if (overlap.length === 0) return false;
      mergedLabels[key] = overlap;
    } else {
      mergedLabels[key] = cleaned;
    }
    return true;
  };

  if (panel.labels) {
    for (const [k, vals] of Object.entries(panel.labels)) {
      if (!addLabelConstraint(k, vals)) return { impossible: true };
    }
  }
  if (globalFilter?.labels) {
    for (const [k, vals] of Object.entries(globalFilter.labels)) {
      if (!addLabelConstraint(k, vals)) return { impossible: true };
    }
  }
  // App and container telemetry carries cluster_id and environment_id labels, so cluster and environment filters narrow them too.
  if (
    (panel.targetKind === "app" || panel.targetKind === "container") &&
    globalClusterIds.length > 0
  ) {
    if (!addLabelConstraint("cluster_id", globalClusterIds)) return { impossible: true };
  }
  if (
    (panel.targetKind === "app" || panel.targetKind === "container") &&
    globalEnvironmentIds.length > 0
  ) {
    if (!addLabelConstraint("environment_id", globalEnvironmentIds)) return { impossible: true };
  }

  // Forward cluster_ids to backend so machine and mixed ("all") panels narrow via cluster_nodes membership.
  const clusterIds =
    globalClusterIds.length > 0 && panel.targetKind !== "cluster" && panel.targetKind !== "system"
      ? globalClusterIds
      : undefined;

  return {
    targetKind: panel.targetKind === "all" ? undefined : panel.targetKind,
    targetIds: effectiveTargets,
    clusterIds,
    labels: Object.keys(mergedLabels).length > 0 ? mergedLabels : undefined,
    impossible: false,
  };
}

export function getPanelTargetIds(panel: Pick<MonitoringPanelConfig, "targetId" | "targetIds">): string[] {
  return normalizeFilterIdList([
    ...(panel.targetId ? [panel.targetId] : []),
    ...(panel.targetIds ?? []),
  ]);
}

export function countPanelFilters(panel: Pick<MonitoringPanelConfig, "targetId" | "targetIds" | "labels">): number {
  let count = getPanelTargetIds(panel).length;
  if (panel.labels) {
    for (const vals of Object.values(panel.labels)) {
      count += vals.length;
    }
  }
  return count;
}
