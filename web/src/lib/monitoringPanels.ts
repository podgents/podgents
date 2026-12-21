import type { Locale } from "@/lib/messages";
import type { MonitoringDashboardPanelPayload, MonitoringFilter, QuerySeries } from "@/lib/monitoring";

/** Monitoring panel config types, presets, templates, value formatting, and filter resolution. */

export type MonitoringVizType = "line" | "area" | "bar" | "stat" | "gauge" | "table";
export type MonitoringRangePreset = "15m" | "1h" | "6h" | "24h" | "7d";
export type MonitoringAggMode = "avg" | "max" | "min" | "sum" | "last";
export type MonitoringUnit = "auto" | "percent" | "bytes" | "millicores" | "seconds" | "ms" | "rps" | "number";
export type MonitoringColorScheme = "default" | "emerald" | "sky" | "amber" | "terra" | "plum";
export type MonitoringTargetKind = "all" | "machine" | "cluster" | "environment" | "app" | "container" | "system";

export interface MonitoringFilterState { clusterIds?: string[]; environmentIds?: string[]; machineIds?: string[]; appIds?: string[]; labels?: Record<string, string[]>; }
export interface MonitoringPanelFilterPatch { targetIds?: string[]; labels?: Record<string, string[]>; }
export interface MonitoringPanelConfig {
  id: string; presetId?: string; title: string; viz: MonitoringVizType; metric: string; targetKind: MonitoringTargetKind;
  targetId?: string; targetIds?: string[]; labels?: Record<string, string[]>; plugin?: string; agg: MonitoringAggMode;
  range: MonitoringRangePreset | "inherit"; unit: MonitoringUnit; decimals?: number; min?: number; max?: number;
  warnThreshold?: number; critThreshold?: number; legend: boolean; seriesLimit: number; refreshSeconds: number;
  colorScheme: MonitoringColorScheme; colSpan: number; rowSpan: number;
}
type PresetSize = "1x1" | "2x1" | "2x2" | "3x2" | "4x2" | "4x4" | "6x4";
export interface MonitoringPanelPreset { id: string; category: "host" | "cluster" | "app" | "probe"; title: Record<Locale, string>; recommendedSizes: readonly PresetSize[]; panel: Omit<MonitoringPanelConfig, "id">; }
export interface MonitoringDashboardTemplate { id: string; title: Record<Locale, string>; timeRange: MonitoringRangePreset; refreshSeconds: number; panels: Omit<MonitoringPanelConfig, "id">[]; }
export interface ResolvedPanelQueryFilter { targetKind?: string; targetIds?: string[]; clusterIds?: string[]; labels?: Record<string, string[]>; impossible: boolean; }

export const MONITORING_RANGE_MS: Record<MonitoringRangePreset, number> = { "15m": 900_000, "1h": 3_600_000, "6h": 21_600_000, "24h": 86_400_000, "7d": 604_800_000 };
export const MONITORING_COLOR_PALETTES: Record<MonitoringColorScheme, readonly string[]> = {
  default: ["var(--chart-1)", "var(--chart-2)", "var(--chart-3)", "var(--sky)", "var(--amber)", "var(--plum)"],
  emerald: ["var(--chart-1)", "var(--jade)", "var(--brand-500)", "var(--brand-400)", "var(--sage)", "var(--ok)"],
  sky: ["var(--sky)", "var(--info)", "var(--chart-2)", "var(--chart-1)", "var(--plum)", "var(--jade)"],
  amber: ["var(--amber)", "var(--warn)", "var(--terra)", "var(--chart-3)", "var(--brand-500)", "var(--sky)"],
  terra: ["var(--terra)", "var(--chart-3)", "var(--amber)", "var(--plum)", "var(--chart-1)", "var(--sky)"],
  plum: ["var(--plum)", "var(--sky)", "var(--chart-2)", "var(--terra)", "var(--jade)", "var(--amber)"],
};
export const COMMON_METRIC_SUGGESTIONS: readonly string[] = [
  "cpu_usage_active", "mem_used_percent", "mem_used", "system_load1", "system_load5", "system_load_norm_5",
  "disk_used_percent", "diskio_read_bytes", "diskio_write_bytes", "net_bytes_recv", "net_bytes_sent", "processes_total",
  "cluster_cpu_millicores", "cluster_cpu_utilization_percent", "cluster_memory_bytes", "cluster_memory_utilization_percent",
  "cluster_nodes_ready", "cluster_node_cpu_millicores", "cluster_node_memory_bytes", "app_cpu_millicores", "app_memory_bytes",
  "app_pods_ready", "app_pods_total", "app_container_restarts", "app_container_restarts_15m",
  "http_response_response_time", "http_response_response_code", "http_response_result_code", "ping_average_response_ms", "ping_percent_packet_loss",
];

let panelIdCounter = 0;
export const createPanelId = (prefix = "panel"): string => `${prefix}_${Date.now().toString(36)}_${(++panelIdCounter).toString(36)}`;

// Built-in panel presets & dashboard templates
const SZ_CHART: readonly PresetSize[] = ["2x2", "3x2", "4x2", "4x4"];
const SZ_COMPACT: readonly PresetSize[] = ["2x2", "3x2", "4x2"];
const SZ_GAUGE: readonly PresetSize[] = ["1x1", "2x2", "3x2"];
const SZ_STAT: readonly PresetSize[] = ["1x1", "2x1", "2x2"];
type PanelOv = Partial<Omit<MonitoringPanelConfig, "id" | "presetId" | "title">> & Pick<MonitoringPanelConfig, "viz" | "metric" | "targetKind" | "unit" | "colorScheme">;
const preset = (id: string, category: MonitoringPanelPreset["category"], zh: string, en: string, recommendedSizes: readonly PresetSize[], ov: PanelOv): MonitoringPanelPreset => ({
  id, category, title: { "zh-CN": zh, en }, recommendedSizes,
  panel: { presetId: id, title: en, agg: "avg", range: "1h", legend: true, seriesLimit: 6, refreshSeconds: 30, colSpan: 6, rowSpan: 2, ...ov },
});
const PCT = { unit: "percent" as const, min: 0, max: 100 };

export const MONITORING_PRESETS: readonly MonitoringPanelPreset[] = [
  preset("host-cpu-area", "host", "主机 CPU 使用率", "Host CPU %", SZ_CHART, { viz: "area", metric: "cpu_usage_active", targetKind: "machine", ...PCT, warnThreshold: 75, critThreshold: 90, colorScheme: "emerald" }),
  preset("host-cpu-gauge", "host", "CPU 实时水位", "CPU Gauge", SZ_GAUGE, { viz: "gauge", metric: "cpu_usage_active", targetKind: "machine", agg: "last", ...PCT, warnThreshold: 75, critThreshold: 90, legend: false, refreshSeconds: 15, colorScheme: "emerald", colSpan: 3 }),
  preset("host-mem-area", "host", "主机内存使用率", "Host Memory %", SZ_CHART, { viz: "area", metric: "mem_used_percent", targetKind: "machine", ...PCT, warnThreshold: 80, critThreshold: 92, colorScheme: "sky" }),
  preset("host-mem-gauge", "host", "内存实时水位", "Memory Gauge", SZ_GAUGE, { viz: "gauge", metric: "mem_used_percent", targetKind: "machine", agg: "last", ...PCT, warnThreshold: 80, critThreshold: 92, legend: false, refreshSeconds: 15, colorScheme: "sky", colSpan: 3 }),
  preset("host-load-stat", "host", "系统负载 (1m)", "System Load (1m)", ["1x1", "2x1", "2x2", "3x2"], { viz: "stat", metric: "system_load1", targetKind: "machine", unit: "number", decimals: 2, warnThreshold: 4, critThreshold: 8, legend: false, colorScheme: "default", colSpan: 3, rowSpan: 1 }),
  preset("host-disk-bar", "host", "磁盘空间使用率", "Disk Usage %", SZ_CHART, { viz: "bar", metric: "disk_used_percent", targetKind: "machine", agg: "max", range: "6h", ...PCT, warnThreshold: 80, critThreshold: 90, seriesLimit: 8, refreshSeconds: 60, colorScheme: "amber" }),
  preset("host-net-recv", "host", "网络接收字节", "Network Rx", SZ_COMPACT, { viz: "area", metric: "net_bytes_recv", targetKind: "machine", unit: "bytes", colorScheme: "sky" }),
  preset("host-net-sent", "host", "网络发送字节", "Network Tx", SZ_COMPACT, { viz: "line", metric: "net_bytes_sent", targetKind: "machine", unit: "bytes", colorScheme: "plum" }),
  preset("host-processes-stat", "host", "系统进程总数", "Processes", SZ_STAT, { viz: "stat", metric: "processes_total", targetKind: "machine", agg: "last", unit: "number", decimals: 0, legend: false, colorScheme: "default", colSpan: 3, rowSpan: 1 }),
  preset("cluster-cpu-area", "cluster", "集群 CPU 用量", "Cluster CPU", SZ_CHART, { viz: "area", metric: "cluster_cpu_millicores", targetKind: "cluster", unit: "millicores", colorScheme: "emerald" }),
  preset("cluster-cpu-util-gauge", "cluster", "集群 CPU 利用率", "Cluster CPU %", SZ_GAUGE, { viz: "gauge", metric: "cluster_cpu_utilization_percent", targetKind: "cluster", agg: "last", ...PCT, warnThreshold: 75, critThreshold: 90, legend: false, colorScheme: "emerald", colSpan: 3 }),
  preset("cluster-mem-area", "cluster", "集群内存用量", "Cluster Memory", SZ_CHART, { viz: "area", metric: "cluster_memory_bytes", targetKind: "cluster", unit: "bytes", colorScheme: "sky" }),
  preset("cluster-mem-util-gauge", "cluster", "集群内存利用率", "Cluster Memory %", SZ_GAUGE, { viz: "gauge", metric: "cluster_memory_utilization_percent", targetKind: "cluster", agg: "last", ...PCT, warnThreshold: 80, critThreshold: 92, legend: false, colorScheme: "sky", colSpan: 3 }),
  preset("cluster-nodes-ready-stat", "cluster", "集群就绪节点", "Ready Nodes", SZ_STAT, { viz: "stat", metric: "cluster_nodes_ready", targetKind: "cluster", agg: "sum", unit: "number", decimals: 0, legend: false, seriesLimit: 10, colorScheme: "emerald", colSpan: 3, rowSpan: 1 }),
  preset("cluster-node-cpu-table", "cluster", "节点 CPU 排行", "Node CPU Top", ["2x2", "3x2", "4x2", "4x4", "6x4"], { viz: "table", metric: "cluster_node_cpu_millicores", targetKind: "cluster", agg: "last", unit: "millicores", legend: false, seriesLimit: 12, colorScheme: "default" }),
  preset("app-cpu-line", "app", "应用 CPU 用量", "App CPU", SZ_CHART, { viz: "line", metric: "app_cpu_millicores", targetKind: "app", unit: "millicores", seriesLimit: 8, colorScheme: "terra" }),
  preset("app-mem-area", "app", "应用内存用量", "App Memory", SZ_CHART, { viz: "area", metric: "app_memory_bytes", targetKind: "app", unit: "bytes", seriesLimit: 8, colorScheme: "plum" }),
  preset("app-pods-ready-stat", "app", "应用就绪副本", "Ready Pods", SZ_STAT, { viz: "stat", metric: "app_pods_ready", targetKind: "app", agg: "sum", unit: "number", decimals: 0, legend: false, seriesLimit: 12, colorScheme: "emerald", colSpan: 3, rowSpan: 1 }),
  preset("app-restarts-bar", "app", "容器重启次数", "Container Restarts", SZ_CHART, { viz: "bar", metric: "app_container_restarts", targetKind: "app", agg: "max", range: "6h", unit: "number", decimals: 0, warnThreshold: 1, critThreshold: 5, seriesLimit: 8, refreshSeconds: 60, colorScheme: "amber" }),
  preset("probe-http-latency", "probe", "HTTP 拨测响应时间", "HTTP Latency", SZ_COMPACT, { viz: "line", metric: "http_response_response_time", targetKind: "all", unit: "seconds", warnThreshold: 1, critThreshold: 3, colorScheme: "sky" }),
  preset("probe-ping-latency", "probe", "ICMP Ping 延迟", "Ping RTT", SZ_COMPACT, { viz: "line", metric: "ping_average_response_ms", targetKind: "all", unit: "ms", warnThreshold: 80, critThreshold: 200, colorScheme: "amber" }),
];

const presetMap = new Map(MONITORING_PRESETS.map((p) => [p.id, p.panel]));
const tpl = (id: string, zh: string, en: string, refreshSeconds: number, specs: [string, number][]): MonitoringDashboardTemplate => ({
  id, title: { "zh-CN": zh, en }, timeRange: "1h", refreshSeconds,
  panels: specs.map(([pid, colSpan]) => ({ ...(presetMap.get(pid) ?? MONITORING_PRESETS[0]!.panel), colSpan, rowSpan: 2, range: "inherit" })),
});
export const MONITORING_DASHBOARD_TEMPLATES: readonly MonitoringDashboardTemplate[] = [
  tpl("host-overview", "主机全览", "Host Overview", 30, [["host-cpu-gauge", 3], ["host-mem-gauge", 3], ["host-load-stat", 3], ["host-processes-stat", 3], ["host-cpu-area", 6], ["host-mem-area", 6], ["host-disk-bar", 6], ["host-net-recv", 6]]),
  tpl("cluster-panorama", "集群全景", "Cluster Panorama", 30, [["cluster-nodes-ready-stat", 4], ["cluster-cpu-util-gauge", 4], ["cluster-mem-util-gauge", 4], ["cluster-cpu-area", 6], ["cluster-mem-area", 6], ["cluster-node-cpu-table", 12]]),
  tpl("app-containers", "应用与容器", "Apps & Containers", 30, [["app-pods-ready-stat", 4], ["app-restarts-bar", 8], ["app-cpu-line", 6], ["app-mem-area", 6]]),
  tpl("blank", "空白表盘", "Blank Dashboard", 0, []),
];
export const presetToPanelConfig = (p: MonitoringPanelPreset, locale: Locale, overrides?: Partial<MonitoringPanelConfig>): MonitoringPanelConfig =>
  ({ ...p.panel, id: createPanelId("panel"), title: p.title[locale] ?? p.title.en, ...overrides });
export const createDefaultCustomPanel = (locale: Locale): MonitoringPanelConfig => ({
  id: createPanelId("panel"), title: locale === "zh-CN" ? "自定义监控指标" : "Custom Metric",
  viz: "area", metric: "cpu_usage_active", targetKind: "all", agg: "avg", range: "1h",
  unit: "auto", legend: true, seriesLimit: 6, refreshSeconds: 30, colorScheme: "default", colSpan: 6, rowSpan: 2,
});

// Filter normalization and panel/dashboard intersection
export function normalizeFilterIdList(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>(), out: string[] = [];
  for (const item of raw) {
    const t = typeof item === "string" ? item.trim() : "";
    if (t && !seen.has(t)) { seen.add(t); out.push(t); }
  }
  return out;
}
export function normalizeFilterLabels(raw: unknown): Record<string, string[]> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, string[]> = {};
  for (const [k, vals] of Object.entries(raw as Record<string, unknown>)) {
    const key = k.trim(), cleaned = key ? normalizeFilterIdList(vals) : [];
    if (cleaned.length) out[key] = cleaned;
  }
  return Object.keys(out).length ? out : undefined;
}
const nonEmpty = (l: string[]) => (l.length ? l : undefined);
export function normalizeMonitoringFilterState(raw: unknown): MonitoringFilterState {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const o = raw as Record<string, unknown>;
  return {
    clusterIds: nonEmpty(normalizeFilterIdList(o.clusterIds ?? o.cluster_ids)),
    environmentIds: nonEmpty(normalizeFilterIdList(o.environmentIds ?? o.environment_ids)),
    machineIds: nonEmpty(normalizeFilterIdList(o.machineIds ?? o.machine_ids)),
    appIds: nonEmpty(normalizeFilterIdList(o.appIds ?? o.app_ids)),
    labels: normalizeFilterLabels(o.labels),
  };
}
export const fromApiMonitoringFilter = (raw?: MonitoringFilter | null): MonitoringFilterState => normalizeMonitoringFilterState(raw);
export function toApiMonitoringFilter(state?: MonitoringFilterState | null): MonitoringFilter {
  const n = normalizeMonitoringFilterState(state);
  return { cluster_ids: n.clusterIds, environment_ids: n.environmentIds, machine_ids: n.machineIds, app_ids: n.appIds, labels: n.labels };
}
export function countMonitoringFilters(state?: MonitoringFilterState | null): number {
  if (!state) return 0;
  let n = (state.clusterIds?.length ?? 0) + (state.environmentIds?.length ?? 0) + (state.machineIds?.length ?? 0) + (state.appIds?.length ?? 0);
  if (state.labels) for (const v of Object.values(state.labels)) n += v.length;
  return n;
}
export const isMonitoringFilterEmpty = (state?: MonitoringFilterState | null): boolean => countMonitoringFilters(state) === 0;
export function monitoringFiltersEqual(a?: MonitoringFilterState | null, b?: MonitoringFilterState | null): boolean {
  const nA = normalizeMonitoringFilterState(a), nB = normalizeMonitoringFilterState(b);
  const sig = (l?: string[]) => (l?.length ? [...l].sort().join("\0") : "");
  if (sig(nA.clusterIds) !== sig(nB.clusterIds) || sig(nA.environmentIds) !== sig(nB.environmentIds) ||
      sig(nA.machineIds) !== sig(nB.machineIds) || sig(nA.appIds) !== sig(nB.appIds)) return false;
  const kA = Object.keys(nA.labels ?? {}).sort(), kB = Object.keys(nB.labels ?? {}).sort();
  return kA.join("\0") === kB.join("\0") && kA.every((k) => sig(nA.labels?.[k]) === sig(nB.labels?.[k]));
}
export const getPanelTargetIds = (p: Pick<MonitoringPanelConfig, "targetId" | "targetIds">): string[] =>
  normalizeFilterIdList([...(p.targetId ? [p.targetId] : []), ...(p.targetIds ?? [])]);
export function countPanelFilters(p: Pick<MonitoringPanelConfig, "targetId" | "targetIds" | "labels">): number {
  let n = getPanelTargetIds(p).length;
  if (p.labels) for (const v of Object.values(p.labels)) n += v.length;
  return n;
}
const intersect = (left: string[], right: string[]) => { const s = new Set(right); return left.filter((x) => s.has(x)); };

export function resolvePanelQueryFilter(
  panel: Pick<MonitoringPanelConfig, "targetKind" | "targetId" | "targetIds" | "labels">, globalFilter?: MonitoringFilterState | null,
): ResolvedPanelQueryFilter {
  const pTargets = getPanelTargetIds(panel), gClusters = normalizeFilterIdList(globalFilter?.clusterIds), gEnvs = normalizeFilterIdList(globalFilter?.environmentIds), kind = panel.targetKind;
  const gTargets = !globalFilter ? [] : kind === "machine" ? normalizeFilterIdList(globalFilter.machineIds) : kind === "cluster" ? gClusters :
    kind === "environment" ? gEnvs : kind === "app" || kind === "container" ? normalizeFilterIdList(globalFilter.appIds) :
    kind === "system" ? [] : normalizeFilterIdList([...(globalFilter.machineIds ?? []), ...(globalFilter.appIds ?? [])]);

  let targetIds: string[] | undefined;
  if (pTargets.length && gTargets.length) {
    targetIds = intersect(pTargets, gTargets);
    if (!targetIds.length) return { impossible: true };
  } else targetIds = pTargets.length ? pTargets : gTargets.length ? gTargets : undefined;

  const labels: Record<string, string[]> = {};
  const addLabel = (k: string, vals: string[]) => {
    const cleaned = normalizeFilterIdList(vals);
    if (!cleaned.length) return true;
    const prev = labels[k];
    if (prev?.length) { const ov = intersect(prev, cleaned); if (!ov.length) return false; labels[k] = ov; } else labels[k] = cleaned;
    return true;
  };
  for (const src of [panel.labels, globalFilter?.labels]) if (src) for (const [k, v] of Object.entries(src)) if (!addLabel(k, v)) return { impossible: true };
  if (kind === "app" || kind === "container") {
    if (gClusters.length && !addLabel("cluster_id", gClusters)) return { impossible: true };
    if (gEnvs.length && !addLabel("environment_id", gEnvs)) return { impossible: true };
  }
  return {
    targetKind: kind === "all" ? undefined : kind, targetIds,
    clusterIds: gClusters.length && kind !== "cluster" && kind !== "system" ? gClusters : undefined,
    labels: Object.keys(labels).length ? labels : undefined, impossible: false,
  };
}

// Panel normalization, unit formatting, series aggregation, and payload conversion
const ENUMS = {
  viz: new Set<MonitoringVizType>(["line", "area", "bar", "stat", "gauge", "table"]),
  kind: new Set<MonitoringTargetKind>(["all", "machine", "cluster", "environment", "app", "container", "system"]),
  agg: new Set<MonitoringAggMode>(["avg", "max", "min", "sum", "last"]),
  range: new Set<MonitoringRangePreset | "inherit">(["inherit", "15m", "1h", "6h", "24h", "7d"]),
  unit: new Set<MonitoringUnit>(["auto", "percent", "bytes", "millicores", "seconds", "ms", "rps", "number"]),
  scheme: new Set<MonitoringColorScheme>(["default", "emerald", "sky", "amber", "terra", "plum"]),
};
const pickEnum = <T extends string>(v: unknown, set: Set<T>, fb: T): T => (typeof v === "string" && set.has(v as T) ? (v as T) : fb);
const finiteNum = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const inRange = (v: unknown, lo: number, hi: number, fb: number) => (typeof v === "number" && v >= lo && v <= hi ? v : fb);
const trimStr = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : undefined);

export function normalizeMonitoringPanel(raw: unknown, fallbackTitle = "CPU Usage"): MonitoringPanelConfig {
  const o = typeof raw === "object" && raw !== null && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
  const metric = trimStr(o.metric) ?? "cpu_usage_active", legacyId = trimStr(o.targetId);
  const rawIds = Array.isArray(o.targetIds) ? o.targetIds.filter((x): x is string => typeof x === "string") : [];
  const targetIds = normalizeFilterIdList([...(legacyId ? [legacyId] : []), ...rawIds]);
  return {
    id: trimStr(o.id) ?? createPanelId("panel"), presetId: typeof o.presetId === "string" ? o.presetId : undefined,
    title: trimStr(o.title) ?? (fallbackTitle || metric), viz: pickEnum(o.viz, ENUMS.viz, "area"), metric,
    targetKind: pickEnum(o.targetKind, ENUMS.kind, "all"), targetId: targetIds.length === 1 ? targetIds[0] : undefined,
    targetIds: targetIds.length ? targetIds : undefined, labels: normalizeFilterLabels(o.labels), plugin: trimStr(o.plugin),
    agg: pickEnum(o.agg, ENUMS.agg, "avg"), range: pickEnum(o.range, ENUMS.range, "1h"), unit: pickEnum(o.unit, ENUMS.unit, "auto"),
    decimals: finiteNum(o.decimals), min: finiteNum(o.min), max: finiteNum(o.max), warnThreshold: finiteNum(o.warnThreshold),
    critThreshold: finiteNum(o.critThreshold), legend: typeof o.legend === "boolean" ? o.legend : true,
    seriesLimit: inRange(o.seriesLimit, 1, 50, 6), refreshSeconds: inRange(o.refreshSeconds, 0, 3600, 30),
    colorScheme: pickEnum(o.colorScheme, ENUMS.scheme, "default"), colSpan: inRange(o.colSpan, 2, 12, 6), rowSpan: inRange(o.rowSpan, 1, 4, 2),
  };
}

export function resolvePanelUnit(unit: MonitoringUnit, metricName: string): Exclude<MonitoringUnit, "auto"> {
  if (unit !== "auto") return unit;
  const s = metricName.toLowerCase();
  if (s.includes("percent") || s.includes("usage_active") || s.includes("usage_idle")) return "percent";
  if (s.includes("millicores")) return "millicores";
  if (s.includes("bytes") || s.includes("mem_used") || s.includes("mem_total") || (s.includes("disk_") && !s.includes("inode"))) return "bytes";
  if (s.endsWith("_ms") || s.includes("_ms_")) return "ms";
  if (s.includes("response_time") || s.includes("duration_seconds")) return "seconds";
  return s.includes("_rps") || s.includes("requests_per_second") ? "rps" : "number";
}

export function formatPanelValue(value: number, unit: MonitoringUnit, metricName = "", decimals?: number): string {
  if (!Number.isFinite(value)) return "—";
  const u = resolvePanelUnit(unit, metricName);
  const f = (fb: number) => (typeof decimals === "number" ? Math.max(0, Math.min(4, decimals)) : fb);
  if (u === "percent") return `${value.toFixed(f(1))}%`;
  if (u === "millicores") return value >= 1000 ? `${(value / 1000).toFixed(f(2))} core` : `${value.toFixed(f(0))} m`;
  if (u === "bytes") {
    const abs = Math.abs(value);
    if (abs >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(f(2))} GiB`;
    if (abs >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(f(1))} MiB`;
    return abs >= 1024 ? `${(value / 1024).toFixed(f(1))} KiB` : `${value.toFixed(f(0))} B`;
  }
  if (u === "ms") return value >= 1000 ? `${(value / 1000).toFixed(f(2))} s` : `${value.toFixed(f(1))} ms`;
  if (u === "seconds") return value < 1 ? `${(value * 1000).toFixed(f(0))} ms` : `${value.toFixed(f(2))} s`;
  if (u === "rps") return `${value.toFixed(f(1))}/s`;
  if (Math.abs(value) >= 1_000_000) return `${(value / 1_000_000).toFixed(f(2))}M`;
  if (Math.abs(value) >= 1_000) return `${(value / 1_000).toFixed(f(1))}k`;
  return typeof decimals === "number" ? value.toFixed(f(0)) : Number.isInteger(value) ? String(value) : value.toFixed(2);
}

export function computeSeriesSummary(series: QuerySeries[], agg: MonitoringAggMode): { value: number; min: number; max: number } | null {
  if (!series.length) return null;
  let sum = 0, lMin = Infinity, lMax = -Infinity, count = 0, min = Infinity, max = -Infinity;
  for (const s of series) {
    const last = s.points[s.points.length - 1]?.value;
    const val = typeof last === "number" && Number.isFinite(last) ? last : s.latest;
    if (Number.isFinite(val)) { sum += val; lMin = Math.min(lMin, val); lMax = Math.max(lMax, val); count += 1; }
    for (const p of s.points) { if (p.value < min) min = p.value; if (p.value > max) max = p.value; }
    if (!s.points.length && Number.isFinite(s.latest)) { min = Math.min(min, s.latest); max = Math.max(max, s.latest); }
  }
  if (!count) return null;
  const value = agg === "sum" ? sum : agg === "max" ? lMax : agg === "min" ? lMin : sum / count;
  return { value, min: Number.isFinite(min) ? min : value, max: Number.isFinite(max) ? max : value };
}

export const thresholdTone = (v: number | null | undefined, warn?: number, crit?: number): "ok" | "warn" | "err" | "neutral" =>
  v == null || !Number.isFinite(v) ? "neutral" : typeof crit === "number" && v >= crit ? "err" : typeof warn === "number" && v >= warn ? "warn" : typeof warn === "number" || typeof crit === "number" ? "ok" : "neutral";

export function panelToPayload(p: MonitoringPanelConfig): MonitoringDashboardPanelPayload {
  const targetIds = getPanelTargetIds(p);
  return {
    id: p.id, preset_id: p.presetId, title: p.title, viz: p.viz, metric: p.metric, target_kind: p.targetKind,
    target_id: targetIds.length === 1 ? targetIds[0] : undefined, target_ids: targetIds.length ? targetIds : undefined,
    labels: normalizeFilterLabels(p.labels), plugin: p.plugin, agg: p.agg, range: p.range, unit: p.unit, decimals: p.decimals,
    min: p.min, max: p.max, warn_threshold: p.warnThreshold, crit_threshold: p.critThreshold, legend: p.legend,
    series_limit: p.seriesLimit, refresh_seconds: p.refreshSeconds, color_scheme: p.colorScheme, col_span: p.colSpan, row_span: p.rowSpan,
  };
}
export const payloadToPanel = (r: MonitoringDashboardPanelPayload): MonitoringPanelConfig => normalizeMonitoringPanel({
  id: r.id, presetId: r.preset_id, title: r.title, viz: r.viz, metric: r.metric, targetKind: r.target_kind, targetId: r.target_id,
  targetIds: r.target_ids, labels: r.labels, plugin: r.plugin, agg: r.agg, range: r.range, unit: r.unit, decimals: r.decimals,
  min: r.min, max: r.max, warnThreshold: r.warn_threshold, critThreshold: r.crit_threshold, legend: r.legend,
  seriesLimit: r.series_limit, refreshSeconds: r.refresh_seconds, colorScheme: r.color_scheme, colSpan: r.col_span, rowSpan: r.row_span,
});
