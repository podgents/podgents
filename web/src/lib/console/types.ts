import type { MessageKey } from "../messages";
import type { MonitoringFilterState, MonitoringPanelConfig, MonitoringRangePreset } from "../monitoringPanels";

/** Console desktop widget specifications, zone models, and preset defaults. */

export const ZONE_ROWS = 6;
export const ZONE_MIN_COLS = 4;

export type WidgetSize = "1x1" | "2x1" | "2x2" | "3x2" | "3x4" | "4x2" | "4x4" | "6x4";

export const WIDGET_SIZE_DIM: Record<WidgetSize, { w: number; h: number }> = {
  "1x1": { w: 1, h: 1 },
  "2x1": { w: 2, h: 1 },
  "2x2": { w: 2, h: 2 },
  "3x2": { w: 3, h: 2 },
  "3x4": { w: 3, h: 4 },
  "4x2": { w: 4, h: 2 },
  "4x4": { w: 4, h: 4 },
  "6x4": { w: 6, h: 4 },
};

export type WidgetKind =
  | "topic"
  | "app"
  | "automation"
  | "agent"
  | "machine"
  | "cluster"
  | "environment"
  | "project"
  | "group"
  | "stats"
  | "monitoring"
  | "list_topics"
  | "list_apps"
  | "list_automations"
  | "list_infra"
  | "list_agents";

export type WidgetCategory =
  | "topics"
  | "apps"
  | "automations"
  | "agents"
  | "org"
  | "infra"
  | "monitoring"
  | "collections";

export interface WidgetSpec {
  kind: WidgetKind;
  category: WidgetCategory;
  singleObject: boolean;
  allowedSizes: readonly WidgetSize[];
  defaultSize: WidgetSize;
  labelKey: MessageKey;
}

const SINGLE_OBJECT_SIZES: readonly WidgetSize[] = ["1x1", "2x1", "2x2", "3x2", "4x2"];
const COLLECTION_SIZES: readonly WidgetSize[] = ["4x2", "4x4", "6x4"];

function spec(
  kind: WidgetKind,
  category: WidgetCategory,
  singleObject: boolean,
  allowedSizes: readonly WidgetSize[],
  defaultSize: WidgetSize,
  labelKey: MessageKey,
): WidgetSpec {
  return { kind, category, singleObject, allowedSizes, defaultSize, labelKey };
}

export const WIDGET_SPECS: Record<WidgetKind, WidgetSpec> = {
  topic: spec("topic", "topics", true, ["1x1", "2x1", "2x2", "3x2", "3x4", "4x2", "4x4"], "3x4", "console.kind.topic"),
  app: spec("app", "apps", true, SINGLE_OBJECT_SIZES, "3x2", "console.kind.app"),
  automation: spec("automation", "automations", true, SINGLE_OBJECT_SIZES, "2x1", "console.kind.automation"),
  agent: spec("agent", "agents", true, SINGLE_OBJECT_SIZES, "2x1", "console.kind.agent"),
  machine: spec("machine", "infra", true, SINGLE_OBJECT_SIZES, "2x1", "console.kind.machine"),
  cluster: spec("cluster", "infra", true, SINGLE_OBJECT_SIZES, "3x2", "console.kind.cluster"),
  environment: spec("environment", "infra", true, SINGLE_OBJECT_SIZES, "2x1", "console.kind.environment"),
  project: spec("project", "org", true, SINGLE_OBJECT_SIZES, "3x2", "console.kind.project"),
  group: spec("group", "org", true, SINGLE_OBJECT_SIZES, "2x1", "console.kind.group"),
  stats: spec("stats", "collections", false, ["2x1", "2x2", "3x2", "4x2", "4x4"], "4x2", "console.kind.stats"),
  monitoring: spec(
    "monitoring",
    "monitoring",
    false,
    ["1x1", "2x1", "2x2", "3x2", "4x2", "4x4", "6x4"],
    "4x2",
    "console.kind.monitoring",
  ),
  list_topics: spec("list_topics", "collections", false, COLLECTION_SIZES, "6x4", "console.kind.list_topics"),
  list_apps: spec("list_apps", "collections", false, COLLECTION_SIZES, "4x4", "console.kind.list_apps"),
  list_automations: spec("list_automations", "collections", false, COLLECTION_SIZES, "4x2", "console.kind.list_automations"),
  list_infra: spec("list_infra", "collections", false, COLLECTION_SIZES, "4x4", "console.kind.list_infra"),
  list_agents: spec("list_agents", "collections", false, ["4x2", "4x4"], "4x2", "console.kind.list_agents"),
};

export const ZONE_ACCENTS = ["brand", "terra", "sky", "amber", "plum", "jade"] as const;
export type ZoneAccent = (typeof ZONE_ACCENTS)[number];

export const PRESET_ZONE_IDS = ["focus", "monitoring", "infra", "overview"] as const;
export type PresetZoneId = (typeof PRESET_ZONE_IDS)[number];

export const FOCUS_CATEGORY_KEYS = ["topics", "agents", "apps", "automations", "infra"] as const;
export type FocusCategoryKey = (typeof FOCUS_CATEGORY_KEYS)[number];

export type FocusFilter = "all" | "mine" | "active";
export type FocusSort = "smart" | "recent" | "status";
export type MonitoringZoneCategory = "all" | "host" | "cluster" | "app" | "probe";
export type InfraZoneFilter = "all" | "attention" | "apps" | "clusters" | "machines";
export type InfraZoneSort = "health" | "name";
export type OverviewZoneRange = "today" | "7d" | "30d";

export interface FocusCategoryPolicy {
  enabled: boolean;
  limit: number;
}

export interface FocusZoneSettings {
  filter: FocusFilter;
  sort: FocusSort;
  policy: Record<FocusCategoryKey, FocusCategoryPolicy>;
}

export interface MonitoringZoneSettings {
  category: MonitoringZoneCategory;
  range: MonitoringRangePreset;
  filters?: MonitoringFilterState;
}

export interface InfraZoneSettings {
  filter: InfraZoneFilter;
  sort: InfraZoneSort;
}

export interface OverviewZoneSettings {
  range: OverviewZoneRange;
  topicsFilter?: string;
  automationsFilter?: string;
}

export interface PresetZoneSettings {
  focus: FocusZoneSettings;
  monitoring: MonitoringZoneSettings;
  infra: InfraZoneSettings;
  overview: OverviewZoneSettings;
}

export interface WidgetOptions {
  range?: "today" | "7d" | "30d";
  filter?: string;
  sort?: string;
  view?: string;
  monitoring?: MonitoringPanelConfig;
}

export interface DesktopWidget {
  id: string;
  kind: WidgetKind;
  targetId?: string;
  size: WidgetSize;
  x: number;
  y: number;
  options?: WidgetOptions;
}

export interface DesktopZone {
  id: string;
  name: string;
  accent: ZoneAccent;
  /** Preset zones are non-editable, dynamically populated, and hideable. */
  presetId?: PresetZoneId;
  hidden?: boolean;
  widgets: DesktopWidget[];
}

export interface ConsoleDesktop {
  version: 4;
  /** True once user customized or auto-seeded with workspace data. */
  seeded: boolean;
  zones: DesktopZone[];
  presets?: PresetZoneSettings;
}

export interface SeedLabels {
  focus: string;
  monitoring?: string;
  infra: string;
  overview?: string;
  migrated?: string;
}

export const PRESET_ZONE_DEFAULTS: Record<PresetZoneId, { id: string; accent: ZoneAccent; defaultName: string }> = {
  focus: { id: "zone_focus", accent: "brand", defaultName: "焦点" },
  monitoring: { id: "zone_monitoring", accent: "sky", defaultName: "监控" },
  infra: { id: "zone_infra", accent: "jade", defaultName: "服务与设施" },
  overview: { id: "zone_overview", accent: "terra", defaultName: "运行概览" },
};

export function defaultPresetSettings(): PresetZoneSettings {
  return {
    focus: {
      filter: "all",
      sort: "smart",
      policy: {
        topics: { enabled: true, limit: 3 },
        agents: { enabled: true, limit: 2 },
        apps: { enabled: true, limit: 1 },
        automations: { enabled: true, limit: 1 },
        infra: { enabled: true, limit: 1 },
      },
    },
    monitoring: {
      category: "all",
      range: "1h",
    },
    infra: {
      filter: "all",
      sort: "health",
    },
    overview: {
      range: "7d",
    },
  };
}

export function isPresetZone(zone: Pick<DesktopZone, "presetId">): boolean {
  return Boolean(zone.presetId);
}

let idCounter = 0;

export function createConsoleId(prefix: string): string {
  idCounter += 1;
  return `${prefix}_${Date.now().toString(36)}_${idCounter.toString(36)}`;
}

export function widgetDimensions(size: WidgetSize): { w: number; h: number } {
  return WIDGET_SIZE_DIM[size];
}

export function allowedSizesFor(kind: WidgetKind): readonly WidgetSize[] {
  return WIDGET_SPECS[kind].allowedSizes;
}
