import type { MessageKey } from "./messages";
import {
  normalizeMonitoringFilterState,
  normalizeMonitoringPanel,
  type MonitoringFilterState,
  type MonitoringPanelConfig,
  type MonitoringRangePreset,
} from "./monitoringPanels";

/**
 * Console desktop data model, grid layout engine, initial seeding and persistence.
 *
 * The console is an infinitely extending horizontal desktop composed of named zones.
 * Each zone holds a free-arrangement tile grid of single-object widgets and optional
 * collection cards in standardized iOS-like proportions.
 */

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

export const WIDGET_SPECS: Record<WidgetKind, WidgetSpec> = {
  topic: {
    kind: "topic",
    category: "topics",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "3x4", "4x2", "4x4"],
    defaultSize: "3x4",
    labelKey: "console.kind.topic",
  },
  app: {
    kind: "app",
    category: "apps",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "3x2",
    labelKey: "console.kind.app",
  },
  automation: {
    kind: "automation",
    category: "automations",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "2x1",
    labelKey: "console.kind.automation",
  },
  agent: {
    kind: "agent",
    category: "agents",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "2x1",
    labelKey: "console.kind.agent",
  },
  machine: {
    kind: "machine",
    category: "infra",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "2x1",
    labelKey: "console.kind.machine",
  },
  cluster: {
    kind: "cluster",
    category: "infra",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "3x2",
    labelKey: "console.kind.cluster",
  },
  environment: {
    kind: "environment",
    category: "infra",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "2x1",
    labelKey: "console.kind.environment",
  },
  project: {
    kind: "project",
    category: "org",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "3x2",
    labelKey: "console.kind.project",
  },
  group: {
    kind: "group",
    category: "org",
    singleObject: true,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2"],
    defaultSize: "2x1",
    labelKey: "console.kind.group",
  },
  stats: {
    kind: "stats",
    category: "collections",
    singleObject: false,
    allowedSizes: ["2x1", "2x2", "3x2", "4x2", "4x4"],
    defaultSize: "4x2",
    labelKey: "console.kind.stats",
  },
  monitoring: {
    kind: "monitoring",
    category: "monitoring",
    singleObject: false,
    allowedSizes: ["1x1", "2x1", "2x2", "3x2", "4x2", "4x4", "6x4"],
    defaultSize: "4x2",
    labelKey: "console.kind.monitoring",
  },
  list_topics: {
    kind: "list_topics",
    category: "collections",
    singleObject: false,
    allowedSizes: ["4x2", "4x4", "6x4"],
    defaultSize: "6x4",
    labelKey: "console.kind.list_topics",
  },
  list_apps: {
    kind: "list_apps",
    category: "collections",
    singleObject: false,
    allowedSizes: ["4x2", "4x4", "6x4"],
    defaultSize: "4x4",
    labelKey: "console.kind.list_apps",
  },
  list_automations: {
    kind: "list_automations",
    category: "collections",
    singleObject: false,
    allowedSizes: ["4x2", "4x4", "6x4"],
    defaultSize: "4x2",
    labelKey: "console.kind.list_automations",
  },
  list_infra: {
    kind: "list_infra",
    category: "collections",
    singleObject: false,
    allowedSizes: ["4x2", "4x4", "6x4"],
    defaultSize: "4x4",
    labelKey: "console.kind.list_infra",
  },
  list_agents: {
    kind: "list_agents",
    category: "collections",
    singleObject: false,
    allowedSizes: ["4x2", "4x4"],
    defaultSize: "4x2",
    labelKey: "console.kind.list_agents",
  },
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

const STORAGE_PREFIX = "podgents.console.v4";

let idCounter = 0;

export function createConsoleId(prefix: string): string {
  idCounter += 1;
  return `${prefix}_${Date.now().toString(36)}_${idCounter.toString(36)}`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isWidgetKind(value: unknown): value is WidgetKind {
  return typeof value === "string" && Object.prototype.hasOwnProperty.call(WIDGET_SPECS, value);
}

function isWidgetSize(value: unknown): value is WidgetSize {
  return typeof value === "string" && Object.prototype.hasOwnProperty.call(WIDGET_SIZE_DIM, value);
}

function isZoneAccent(value: unknown): value is ZoneAccent {
  return typeof value === "string" && (ZONE_ACCENTS as readonly string[]).includes(value);
}

export function widgetDimensions(size: WidgetSize): { w: number; h: number } {
  return WIDGET_SIZE_DIM[size];
}

export function allowedSizesFor(kind: WidgetKind): readonly WidgetSize[] {
  return WIDGET_SPECS[kind].allowedSizes;
}

export function clampWidgetCoords(size: WidgetSize, x: number, y: number): { x: number; y: number } {
  const { h } = widgetDimensions(size);
  return {
    x: Math.max(0, Math.round(x)),
    y: Math.min(ZONE_ROWS - h, Math.max(0, Math.round(y))),
  };
}

interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

function boxOf(widget: DesktopWidget): Box {
  const { w, h } = widgetDimensions(widget.size);
  return { x: widget.x, y: widget.y, w, h };
}

function collides(left: Box, right: Box): boolean {
  return (
    left.x < right.x + right.w &&
    right.x < left.x + left.w &&
    left.y < right.y + right.h &&
    right.y < left.y + left.h
  );
}

/** Finds the first collision-free grid coordinate in a zone, flowing iOS-style row-by-row then rightward. */
export function findFirstFreeSlot(
  widgets: DesktopWidget[],
  size: WidgetSize,
  startX = 0,
  startY = 0,
  preferredCols = ZONE_MIN_COLS,
): { x: number; y: number } {
  const { w, h } = widgetDimensions(size);
  const boxes = widgets.map(boxOf);
  const currentCols = boxes.reduce((acc, box) => Math.max(acc, box.x + box.w), Math.max(ZONE_MIN_COLS, preferredCols));

  const clampedStartX = Math.max(0, Math.round(startX));
  const clampedStartY = Math.min(ZONE_ROWS - h, Math.max(0, Math.round(startY)));

  // Try the exact preferred cell first.
  const preferred: Box = { x: clampedStartX, y: clampedStartY, w, h };
  if (!boxes.some((other) => collides(preferred, other))) {
    return { x: clampedStartX, y: clampedStartY };
  }

  // Fill row-by-row within the current zone width first (natural reading order like iOS Home Screen).
  for (let row = 0; row <= ZONE_ROWS - h; row += 1) {
    for (let col = 0; col <= currentCols - w; col += 1) {
      const candidate: Box = { x: col, y: row, w, h };
      if (!boxes.some((other) => collides(candidate, other))) {
        return { x: col, y: row };
      }
    }
  }

  // Zone is full at current width: extend columns rightward cleanly.
  for (let col = currentCols; col <= currentCols + w + 2; col += 1) {
    for (let row = 0; row <= ZONE_ROWS - h; row += 1) {
      const candidate: Box = { x: col, y: row, w, h };
      if (!boxes.some((other) => collides(candidate, other))) {
        return { x: col, y: row };
      }
    }
  }

  return { x: currentCols, y: 0 };
}

/**
 * Resolves collisions inside a zone while keeping vertical bounds within `ZONE_ROWS`.
 * The pinned widget keeps its exact cell; displaced widgets shift to the nearest open slot.
 */
export function arrangeZoneWidgets(widgets: DesktopWidget[], pinnedId?: string): DesktopWidget[] {
  const normalized = widgets.map((widget) => {
    const coords = clampWidgetCoords(widget.size, widget.x, widget.y);
    return { ...widget, x: coords.x, y: coords.y };
  });

  const ordered = [...normalized].sort((left, right) => {
    if (left.id === pinnedId) return -1;
    if (right.id === pinnedId) return 1;
    return left.x - right.x || left.y - right.y;
  });

  const placed: DesktopWidget[] = [];
  for (const widget of ordered) {
    const dim = widgetDimensions(widget.size);
    let candidate = { x: widget.x, y: widget.y };
    const overlaps = (pos: { x: number; y: number }) =>
      placed.some((other) => collides({ ...pos, w: dim.w, h: dim.h }, boxOf(other)));

    if (overlaps(candidate)) {
      let found: { x: number; y: number } | null = null;
      // Search nearby columns starting from the widget's original column so neighbors feel stable.
      const maxCol = placed.reduce((acc, item) => Math.max(acc, item.x + widgetDimensions(item.size).w), ZONE_MIN_COLS);
      for (let col = widget.x; col <= maxCol + dim.w + 2 && !found; col += 1) {
        for (let row = 0; row <= ZONE_ROWS - dim.h; row += 1) {
          if (!overlaps({ x: col, y: row })) {
            found = { x: col, y: row };
            break;
          }
        }
      }
      candidate = found ?? findFirstFreeSlot(placed, widget.size, widget.x, widget.y);
    }

    placed.push({ ...widget, x: candidate.x, y: candidate.y });
  }

  return placed.sort((left, right) => left.x - right.x || left.y - right.y);
}

/** Column count of a zone: at least `ZONE_MIN_COLS`, expanding automatically as widgets are placed right. */
export function zoneColumns(zone: DesktopZone, extraColumns = 0): number {
  let right = ZONE_MIN_COLS;
  for (const widget of zone.widgets) {
    const { w } = widgetDimensions(widget.size);
    right = Math.max(right, widget.x + w);
  }
  return Math.max(ZONE_MIN_COLS, right + extraColumns);
}

/** Snaps a target width/height in grid units to the closest allowed size for the widget kind. */
export function snapWidgetSize(kind: WidgetKind, targetCols: number, targetRows: number): WidgetSize {
  const allowed = allowedSizesFor(kind);
  let best = allowed[0]!;
  let bestDist = Number.POSITIVE_INFINITY;
  for (const size of allowed) {
    const dim = widgetDimensions(size);
    const dist = Math.abs(dim.w - targetCols) * 1.15 + Math.abs(dim.h - targetRows);
    if (dist < bestDist) {
      bestDist = dist;
      best = size;
    }
  }
  return best;
}

function isPresetZoneId(value: unknown): value is PresetZoneId {
  return typeof value === "string" && (PRESET_ZONE_IDS as readonly string[]).includes(value);
}

function buildPresetZones(labels: SeedLabels): DesktopZone[] {
  return [
    {
      id: PRESET_ZONE_DEFAULTS.focus.id,
      name: labels.focus || PRESET_ZONE_DEFAULTS.focus.defaultName,
      accent: PRESET_ZONE_DEFAULTS.focus.accent,
      presetId: "focus",
      hidden: false,
      widgets: [],
    },
    {
      id: PRESET_ZONE_DEFAULTS.monitoring.id,
      name: labels.monitoring || PRESET_ZONE_DEFAULTS.monitoring.defaultName,
      accent: PRESET_ZONE_DEFAULTS.monitoring.accent,
      presetId: "monitoring",
      hidden: false,
      widgets: [],
    },
    {
      id: PRESET_ZONE_DEFAULTS.infra.id,
      name: labels.infra || PRESET_ZONE_DEFAULTS.infra.defaultName,
      accent: PRESET_ZONE_DEFAULTS.infra.accent,
      presetId: "infra",
      hidden: false,
      widgets: [],
    },
    {
      id: PRESET_ZONE_DEFAULTS.overview.id,
      name: labels.overview || PRESET_ZONE_DEFAULTS.overview.defaultName,
      accent: PRESET_ZONE_DEFAULTS.overview.accent,
      presetId: "overview",
      hidden: false,
      widgets: [],
    },
  ];
}

function resolveSeedLabels(focusOrLabels: string | SeedLabels): SeedLabels {
  if (typeof focusOrLabels === "string") {
    return {
      focus: focusOrLabels,
      monitoring: PRESET_ZONE_DEFAULTS.monitoring.defaultName,
      infra: PRESET_ZONE_DEFAULTS.infra.defaultName,
      overview: PRESET_ZONE_DEFAULTS.overview.defaultName,
    };
  }
  return focusOrLabels;
}

export function defaultEmptyDesktop(focusOrLabels: string | SeedLabels): ConsoleDesktop {
  return {
    version: 4,
    seeded: false,
    zones: buildPresetZones(resolveSeedLabels(focusOrLabels)),
    presets: defaultPresetSettings(),
  };
}

/**
 * Seeds the curated preset-zone desktop. Preset zone contents are computed dynamically
 * from live workspace entities and user policy settings.
 */
export function seedConsoleDesktop(labels: SeedLabels): ConsoleDesktop {
  return {
    version: 4,
    seeded: true,
    zones: buildPresetZones(labels),
    presets: defaultPresetSettings(),
  };
}

export function addZone(
  desktop: ConsoleDesktop,
  name: string,
  accent?: ZoneAccent,
  id?: string,
): { desktop: ConsoleDesktop; zoneId: string } {
  const nextAccent = accent ?? ZONE_ACCENTS[desktop.zones.length % ZONE_ACCENTS.length]!;
  const zoneId = id ?? createConsoleId("zone");
  return {
    zoneId,
    desktop: {
      ...desktop,
      seeded: true,
      zones: [...desktop.zones, { id: zoneId, name: name.trim() || "Zone", accent: nextAccent, widgets: [] }],
    },
  };
}

export function renameZone(desktop: ConsoleDesktop, zoneId: string, name: string): ConsoleDesktop {
  const target = desktop.zones.find((zone) => zone.id === zoneId);
  if (!target || isPresetZone(target)) return desktop;
  const trimmed = name.trim();
  if (!trimmed) return desktop;
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => (zone.id === zoneId ? { ...zone, name: trimmed } : zone)),
  };
}

export function setZoneAccent(desktop: ConsoleDesktop, zoneId: string, accent: ZoneAccent): ConsoleDesktop {
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => (zone.id === zoneId ? { ...zone, accent } : zone)),
  };
}

export function setPresetZoneHidden(desktop: ConsoleDesktop, presetId: PresetZoneId, hidden: boolean): ConsoleDesktop {
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => (zone.presetId === presetId ? { ...zone, hidden } : zone)),
  };
}

export function restoreAllPresetZones(desktop: ConsoleDesktop): ConsoleDesktop {
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => (zone.presetId ? { ...zone, hidden: false } : zone)),
  };
}

export function updatePresetSettings(
  desktop: ConsoleDesktop,
  updater: (current: PresetZoneSettings) => PresetZoneSettings,
): ConsoleDesktop {
  const current = desktop.presets ?? defaultPresetSettings();
  return {
    ...desktop,
    seeded: true,
    presets: updater(current),
  };
}

export function reorderZone(desktop: ConsoleDesktop, zoneId: string, direction: -1 | 1): ConsoleDesktop {
  const index = desktop.zones.findIndex((zone) => zone.id === zoneId);
  if (index === -1) return desktop;

  // Step past hidden preset zones so reordering visibly moves between adjacent visible zones.
  let target = index + direction;
  while (target >= 0 && target < desktop.zones.length && desktop.zones[target]?.hidden) {
    target += direction;
  }
  if (target < 0 || target >= desktop.zones.length) return desktop;

  const next = [...desktop.zones];
  const [moved] = next.splice(index, 1);
  next.splice(target, 0, moved!);
  return { ...desktop, seeded: true, zones: next };
}

export function removeZone(desktop: ConsoleDesktop, zoneId: string): ConsoleDesktop {
  const target = desktop.zones.find((zone) => zone.id === zoneId);
  if (!target || isPresetZone(target)) return desktop;
  if (desktop.zones.filter((zone) => !zone.hidden).length <= 1) return desktop;
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.filter((zone) => zone.id !== zoneId),
  };
}

export function addWidgetToZone(
  desktop: ConsoleDesktop,
  zoneId: string,
  input: { kind: WidgetKind; targetId?: string; size?: WidgetSize; options?: WidgetOptions; x?: number; y?: number },
): { desktop: ConsoleDesktop; widgetId: string } {
  const spec = WIDGET_SPECS[input.kind];
  const size = input.size && spec.allowedSizes.includes(input.size) ? input.size : spec.defaultSize;
  const widgetId = createConsoleId("w");
  const targetZone = desktop.zones.find((zone) => zone.id === zoneId && !isPresetZone(zone)) ??
    desktop.zones.find((zone) => !isPresetZone(zone) && !zone.hidden);
  if (!targetZone) return { desktop, widgetId };

  const slot =
    typeof input.x === "number" && typeof input.y === "number"
      ? clampWidgetCoords(size, input.x, input.y)
      : findFirstFreeSlot(targetZone.widgets, size);

  const widget: DesktopWidget = {
    id: widgetId,
    kind: input.kind,
    targetId: input.targetId,
    size,
    x: slot.x,
    y: slot.y,
    options: input.options,
  };

  return {
    widgetId,
    desktop: {
      ...desktop,
      seeded: true,
      zones: desktop.zones.map((zone) =>
        zone.id === targetZone.id
          ? { ...zone, widgets: arrangeZoneWidgets([...zone.widgets, widget], widgetId) }
          : zone,
      ),
    },
  };
}

export function removeWidgetFromZone(desktop: ConsoleDesktop, zoneId: string, widgetId: string): ConsoleDesktop {
  const target = desktop.zones.find((zone) => zone.id === zoneId);
  if (!target || isPresetZone(target)) return desktop;
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) =>
      zone.id === zoneId
        ? { ...zone, widgets: zone.widgets.filter((widget) => widget.id !== widgetId) }
        : zone,
    ),
  };
}

export function resizeWidgetInZone(
  desktop: ConsoleDesktop,
  zoneId: string,
  widgetId: string,
  nextSize: WidgetSize,
): ConsoleDesktop {
  const target = desktop.zones.find((zone) => zone.id === zoneId);
  if (!target || isPresetZone(target)) return desktop;
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => {
      if (zone.id !== zoneId) return zone;
      const updated = zone.widgets.map((widget) => {
        if (widget.id !== widgetId) return widget;
        if (!allowedSizesFor(widget.kind).includes(nextSize)) return widget;
        const coords = clampWidgetCoords(nextSize, widget.x, widget.y);
        return { ...widget, size: nextSize, x: coords.x, y: coords.y };
      });
      return { ...zone, widgets: arrangeZoneWidgets(updated, widgetId) };
    }),
  };
}

export function patchWidgetOptions(
  desktop: ConsoleDesktop,
  zoneId: string,
  widgetId: string,
  patch: Partial<WidgetOptions>,
): ConsoleDesktop {
  const target = desktop.zones.find((zone) => zone.id === zoneId);
  if (!target || isPresetZone(target)) return desktop;
  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => {
      if (zone.id !== zoneId) return zone;
      return {
        ...zone,
        widgets: zone.widgets.map((widget) =>
          widget.id === widgetId ? { ...widget, options: { ...widget.options, ...patch } } : widget,
        ),
      };
    }),
  };
}

/** Moves a widget within its current zone or into another custom zone, settling overlaps around its new slot. */
export function moveWidget(
  desktop: ConsoleDesktop,
  widgetId: string,
  sourceZoneId: string,
  targetZoneId: string,
  x: number,
  y: number,
): ConsoleDesktop {
  const sourceZone = desktop.zones.find((zone) => zone.id === sourceZoneId);
  const targetZone = desktop.zones.find((zone) => zone.id === targetZoneId);
  const widget = sourceZone?.widgets.find((item) => item.id === widgetId);
  if (!sourceZone || !targetZone || isPresetZone(sourceZone) || isPresetZone(targetZone) || !widget) {
    return desktop;
  }

  const coords = clampWidgetCoords(widget.size, x, y);
  const moved: DesktopWidget = { ...widget, x: coords.x, y: coords.y };

  if (sourceZoneId === targetZoneId) {
    return {
      ...desktop,
      seeded: true,
      zones: desktop.zones.map((zone) => {
        if (zone.id !== sourceZoneId) return zone;
        const next = zone.widgets.map((item) => (item.id === widgetId ? moved : item));
        return { ...zone, widgets: arrangeZoneWidgets(next, widgetId) };
      }),
    };
  }

  return {
    ...desktop,
    seeded: true,
    zones: desktop.zones.map((zone) => {
      if (zone.id === sourceZoneId) {
        return { ...zone, widgets: zone.widgets.filter((item) => item.id !== widgetId) };
      }
      if (zone.id === targetZoneId) {
        return { ...zone, widgets: arrangeZoneWidgets([...zone.widgets, moved], widgetId) };
      }
      return zone;
    }),
  };
}

function normalizePresetSettings(raw: unknown): PresetZoneSettings {
  const defaults = defaultPresetSettings();
  if (!isRecord(raw)) return defaults;

  const rawFocus = isRecord(raw.focus) ? raw.focus : {};
  const rawPolicy = isRecord(rawFocus.policy) ? rawFocus.policy : {};
  const policy = { ...defaults.focus.policy };
  for (const key of FOCUS_CATEGORY_KEYS) {
    const entry = rawPolicy[key];
    if (isRecord(entry)) {
      const enabled = typeof entry.enabled === "boolean" ? entry.enabled : defaults.focus.policy[key].enabled;
      const rawLimit = typeof entry.limit === "number" && Number.isFinite(entry.limit) ? Math.round(entry.limit) : defaults.focus.policy[key].limit;
      policy[key] = { enabled, limit: Math.min(6, Math.max(1, rawLimit)) };
    }
  }

  const focus: FocusZoneSettings = {
    filter: rawFocus.filter === "mine" || rawFocus.filter === "active" || rawFocus.filter === "all" ? rawFocus.filter : defaults.focus.filter,
    sort: rawFocus.sort === "recent" || rawFocus.sort === "status" || rawFocus.sort === "smart" ? rawFocus.sort : defaults.focus.sort,
    policy,
  };

  const rawMon = isRecord(raw.monitoring) ? raw.monitoring : {};
  const normalizedMonFilters = normalizeMonitoringFilterState(rawMon.filters);
  const hasMonFilters = Boolean(
    normalizedMonFilters.clusterIds?.length ||
      normalizedMonFilters.machineIds?.length ||
      normalizedMonFilters.appIds?.length ||
      normalizedMonFilters.labels,
  );
  const monitoring: MonitoringZoneSettings = {
    category:
      rawMon.category === "host" ||
      rawMon.category === "cluster" ||
      rawMon.category === "app" ||
      rawMon.category === "probe" ||
      rawMon.category === "all"
        ? rawMon.category
        : defaults.monitoring.category,
    range:
      rawMon.range === "15m" ||
      rawMon.range === "1h" ||
      rawMon.range === "6h" ||
      rawMon.range === "24h" ||
      rawMon.range === "7d"
        ? rawMon.range
        : defaults.monitoring.range,
    filters: hasMonFilters ? normalizedMonFilters : undefined,
  };

  const rawInfra = isRecord(raw.infra) ? raw.infra : {};
  const infra: InfraZoneSettings = {
    filter:
      rawInfra.filter === "attention" ||
      rawInfra.filter === "apps" ||
      rawInfra.filter === "clusters" ||
      rawInfra.filter === "machines" ||
      rawInfra.filter === "all"
        ? rawInfra.filter
        : defaults.infra.filter,
    sort: rawInfra.sort === "name" || rawInfra.sort === "health" ? rawInfra.sort : defaults.infra.sort,
  };

  const rawOverview = isRecord(raw.overview) ? raw.overview : {};
  const overview: OverviewZoneSettings = {
    range:
      rawOverview.range === "today" || rawOverview.range === "7d" || rawOverview.range === "30d"
        ? rawOverview.range
        : defaults.overview.range,
    topicsFilter: typeof rawOverview.topicsFilter === "string" ? rawOverview.topicsFilter : undefined,
    automationsFilter: typeof rawOverview.automationsFilter === "string" ? rawOverview.automationsFilter : undefined,
  };

  return { focus, monitoring, infra, overview };
}

function parseRawWidgets(rawWidgets: unknown[], seenWidgetIds: Set<string>): DesktopWidget[] {
  const widgets: DesktopWidget[] = [];
  for (const w of rawWidgets) {
    if (!isRecord(w) || !isWidgetKind(w.kind)) continue;
    const spec = WIDGET_SPECS[w.kind];
    if (spec.singleObject && (typeof w.targetId !== "string" || !w.targetId.trim())) continue;
    const size = isWidgetSize(w.size) && spec.allowedSizes.includes(w.size) ? w.size : spec.defaultSize;
    const rawWidgetId = typeof w.id === "string" && w.id.trim() ? w.id.trim() : createConsoleId("w");
    const wid = seenWidgetIds.has(rawWidgetId) ? createConsoleId("w") : rawWidgetId;
    seenWidgetIds.add(wid);

    const x = typeof w.x === "number" && Number.isFinite(w.x) ? w.x : 0;
    const y = typeof w.y === "number" && Number.isFinite(w.y) ? w.y : 0;
    const coords = clampWidgetCoords(size, x, y);

    let options: WidgetOptions | undefined;
    if (isRecord(w.options)) {
      options = {
        range:
          w.options.range === "today" || w.options.range === "7d" || w.options.range === "30d"
            ? w.options.range
            : undefined,
        filter: typeof w.options.filter === "string" ? w.options.filter : undefined,
        sort: typeof w.options.sort === "string" ? w.options.sort : undefined,
        view: typeof w.options.view === "string" ? w.options.view : undefined,
        monitoring:
          w.kind === "monitoring" && isRecord(w.options.monitoring)
            ? normalizeMonitoringPanel(w.options.monitoring)
            : undefined,
      };
    }

    widgets.push({
      id: wid,
      kind: w.kind,
      targetId: spec.singleObject ? String(w.targetId) : undefined,
      size,
      x: coords.x,
      y: coords.y,
      options,
    });
  }
  return widgets;
}

export function normalizeConsoleDesktop(raw: unknown, fallbackFocusOrLabels: string | SeedLabels): ConsoleDesktop {
  const labels = resolveSeedLabels(fallbackFocusOrLabels);
  if (!isRecord(raw) || raw.version !== 4 || !Array.isArray(raw.zones)) {
    return defaultEmptyDesktop(labels);
  }

  const zones: DesktopZone[] = [];
  const seenZoneIds = new Set<string>();
  const seenPresetIds = new Set<PresetZoneId>();
  const seenWidgetIds = new Set<string>();
  const migratedWidgets: DesktopWidget[] = [];

  for (const item of raw.zones) {
    if (!isRecord(item)) continue;
    const rawId = typeof item.id === "string" && item.id.trim() ? item.id.trim() : createConsoleId("zone");
    const rawWidgets = Array.isArray(item.widgets) ? item.widgets : [];

    // Upgrade legacy seeded zone IDs to preset zones while preserving pinned widgets in a custom zone.
    const hadPresetTag = isPresetZoneId(item.presetId);
    let presetId: PresetZoneId | undefined = hadPresetTag ? (item.presetId as PresetZoneId) : undefined;
    if (!presetId) {
      if (rawId === "zone_focus") presetId = "focus";
      else if (rawId === "zone_monitoring") presetId = "monitoring";
      else if (rawId === "zone_infra") presetId = "infra";
      else if (rawId === "zone_overview" || rawId === "zone_boards") presetId = "overview";
    }

    if (presetId) {
      if (!hadPresetTag && rawWidgets.length > 0) {
        migratedWidgets.push(...parseRawWidgets(rawWidgets, seenWidgetIds));
      }
      if (seenPresetIds.has(presetId)) continue;
      seenPresetIds.add(presetId);
      const def = PRESET_ZONE_DEFAULTS[presetId];
      const id = seenZoneIds.has(def.id) ? createConsoleId("zone") : def.id;
      seenZoneIds.add(id);
      const labelMap: Record<PresetZoneId, string> = {
        focus: labels.focus,
        monitoring: labels.monitoring ?? PRESET_ZONE_DEFAULTS.monitoring.defaultName,
        infra: labels.infra,
        overview: labels.overview ?? PRESET_ZONE_DEFAULTS.overview.defaultName,
      };
      zones.push({
        id,
        name: labelMap[presetId],
        accent: isZoneAccent(item.accent) ? item.accent : def.accent,
        presetId,
        hidden: typeof item.hidden === "boolean" ? item.hidden : false,
        widgets: [],
      });
      continue;
    }

    const id = seenZoneIds.has(rawId) ? createConsoleId("zone") : rawId;
    seenZoneIds.add(id);

    const name = typeof item.name === "string" && item.name.trim() ? item.name.trim() : labels.focus;
    const accent = isZoneAccent(item.accent) ? item.accent : ZONE_ACCENTS[zones.length % ZONE_ACCENTS.length]!;
    const widgets = parseRawWidgets(rawWidgets, seenWidgetIds);

    zones.push({ id, name, accent, widgets: arrangeZoneWidgets(widgets) });
  }

  // Ensure every preset zone is present so users can toggle any preset zone on or off.
  for (const preset of buildPresetZones(labels)) {
    if (preset.presetId && !seenPresetIds.has(preset.presetId)) {
      zones.push(preset);
    }
  }

  // Preserve any widgets pinned in legacy pre-preset zones inside a dedicated custom zone.
  if (migratedWidgets.length > 0) {
    const targetCustom = zones.find((zone) => !isPresetZone(zone));
    if (targetCustom) {
      targetCustom.widgets = arrangeZoneWidgets([...targetCustom.widgets, ...migratedWidgets]);
    } else {
      const migratedId = seenZoneIds.has("zone_migrated") ? createConsoleId("zone") : "zone_migrated";
      zones.push({
        id: migratedId,
        name: labels.migrated ?? "我的分区",
        accent: "plum",
        widgets: arrangeZoneWidgets(migratedWidgets),
      });
    }
  }

  if (zones.length === 0) {
    return defaultEmptyDesktop(labels);
  }

  return {
    version: 4,
    seeded: typeof raw.seeded === "boolean" ? raw.seeded : true,
    zones,
    presets: normalizePresetSettings(raw.presets),
  };
}

function storageKey(workspaceId: string, userId: string): string {
  return `${STORAGE_PREFIX}:${workspaceId}:${userId}`;
}

export function loadConsoleDesktop(
  workspaceId: string,
  userId: string,
  fallbackFocusOrLabels: string | SeedLabels,
): ConsoleDesktop {
  try {
    const raw = window.localStorage.getItem(storageKey(workspaceId, userId));
    if (raw) return normalizeConsoleDesktop(JSON.parse(raw), fallbackFocusOrLabels);
    return defaultEmptyDesktop(fallbackFocusOrLabels);
  } catch {
    return defaultEmptyDesktop(fallbackFocusOrLabels);
  }
}

export function saveConsoleDesktop(workspaceId: string, userId: string, desktop: ConsoleDesktop): void {
  if (!desktop.seeded) return;
  try {
    window.localStorage.setItem(storageKey(workspaceId, userId), JSON.stringify(desktop));
  } catch {
    /* Private browsing mode keeps layout in memory only. */
  }
}

export function clearConsoleDesktop(workspaceId: string, userId: string): void {
  try {
    window.localStorage.removeItem(storageKey(workspaceId, userId));
  } catch {
    /* Ignore storage failures. */
  }
}
