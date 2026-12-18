import type { Locale } from "@/lib/messages";
import { MONITORING_PRESETS } from "./presets";
import {
  createPanelId,
  type MonitoringDashboardTemplate,
  type MonitoringPanelConfig,
  type MonitoringPanelPreset,
} from "./types";

/** Monitoring dashboard templates and panel construction factories. */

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
