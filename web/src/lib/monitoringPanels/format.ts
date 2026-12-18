import type { MonitoringDashboardPanelPayload, QuerySeries } from "@/lib/monitoring";
import { normalizeFilterIdList, normalizeFilterLabels } from "./filters";
import {
  createPanelId,
  type MonitoringAggMode,
  type MonitoringColorScheme,
  type MonitoringPanelConfig,
  type MonitoringRangePreset,
  type MonitoringTargetKind,
  type MonitoringUnit,
  type MonitoringVizType,
} from "./types";

/** Panel normalization, unit formatting, series aggregation, and API payload conversion. */

const VALID_VIZ = new Set<MonitoringVizType>(["line", "area", "bar", "stat", "gauge", "table"]);
const VALID_TARGET_KINDS = new Set<MonitoringTargetKind>([
  "all",
  "machine",
  "cluster",
  "environment",
  "app",
  "container",
  "system",
]);
const VALID_AGG = new Set<MonitoringAggMode>(["avg", "max", "min", "sum", "last"]);
const VALID_RANGES = new Set<MonitoringRangePreset | "inherit">(["inherit", "15m", "1h", "6h", "24h", "7d"]);
const VALID_UNITS = new Set<MonitoringUnit>(["auto", "percent", "bytes", "millicores", "seconds", "ms", "rps", "number"]);
const VALID_SCHEMES = new Set<MonitoringColorScheme>(["default", "emerald", "sky", "amber", "terra", "plum"]);

function pickEnum<T extends string>(value: unknown, allowed: Set<T>, fallback: T): T {
  return typeof value === "string" && allowed.has(value as T) ? (value as T) : fallback;
}

function finiteNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

export function normalizeMonitoringPanel(raw: unknown, fallbackTitle = "CPU Usage"): MonitoringPanelConfig {
  const obj = typeof raw === "object" && raw !== null && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
  const metric = typeof obj.metric === "string" && obj.metric.trim() ? obj.metric.trim() : "cpu_usage_active";
  const title = typeof obj.title === "string" && obj.title.trim() ? obj.title.trim() : fallbackTitle || metric;
  const legacyTargetId = typeof obj.targetId === "string" && obj.targetId.trim() ? obj.targetId.trim() : undefined;
  const rawTargetIds = Array.isArray(obj.targetIds)
    ? obj.targetIds.filter((item): item is string => typeof item === "string")
    : [];
  const mergedTargetIds = normalizeFilterIdList([...(legacyTargetId ? [legacyTargetId] : []), ...rawTargetIds]);

  return {
    id: typeof obj.id === "string" && obj.id.trim() ? obj.id.trim() : createPanelId("panel"),
    presetId: typeof obj.presetId === "string" ? obj.presetId : undefined,
    title,
    viz: pickEnum(obj.viz, VALID_VIZ, "area"),
    metric,
    targetKind: pickEnum(obj.targetKind, VALID_TARGET_KINDS, "all"),
    targetId: mergedTargetIds.length === 1 ? mergedTargetIds[0] : undefined,
    targetIds: mergedTargetIds.length > 0 ? mergedTargetIds : undefined,
    labels: normalizeFilterLabels(obj.labels),
    plugin: typeof obj.plugin === "string" && obj.plugin.trim() ? obj.plugin.trim() : undefined,
    agg: pickEnum(obj.agg, VALID_AGG, "avg"),
    range: pickEnum(obj.range, VALID_RANGES, "1h"),
    unit: pickEnum(obj.unit, VALID_UNITS, "auto"),
    decimals: finiteNumber(obj.decimals),
    min: finiteNumber(obj.min),
    max: finiteNumber(obj.max),
    warnThreshold: finiteNumber(obj.warnThreshold),
    critThreshold: finiteNumber(obj.critThreshold),
    legend: typeof obj.legend === "boolean" ? obj.legend : true,
    seriesLimit:
      typeof obj.seriesLimit === "number" && obj.seriesLimit >= 1 && obj.seriesLimit <= 50 ? obj.seriesLimit : 6,
    refreshSeconds:
      typeof obj.refreshSeconds === "number" && obj.refreshSeconds >= 0 && obj.refreshSeconds <= 3600
        ? obj.refreshSeconds
        : 30,
    colorScheme: pickEnum(obj.colorScheme, VALID_SCHEMES, "default"),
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
  if (resolved === "rps") return `${value.toFixed(fixed(1))}/s`;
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
