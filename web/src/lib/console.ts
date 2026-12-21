import type { MessageKey } from "./messages";
import { normalizeMonitoringFilterState, normalizeMonitoringPanel, type MonitoringFilterState, type MonitoringPanelConfig, type MonitoringRangePreset } from "./monitoringPanels";

/** Console desktop widget specs, grid collision layout, immutable mutations, and localStorage persistence. */

export const ZONE_ROWS = 6;
export const ZONE_MIN_COLS = 4;

export type WidgetSize = "1x1" | "2x1" | "2x2" | "3x2" | "3x4" | "4x2" | "4x4" | "6x4";
export const WIDGET_SIZE_DIM: Record<WidgetSize, { w: number; h: number }> = {
  "1x1": { w: 1, h: 1 }, "2x1": { w: 2, h: 1 }, "2x2": { w: 2, h: 2 }, "3x2": { w: 3, h: 2 },
  "3x4": { w: 3, h: 4 }, "4x2": { w: 4, h: 2 }, "4x4": { w: 4, h: 4 }, "6x4": { w: 6, h: 4 },
};
export type WidgetKind = "topic" | "app" | "automation" | "agent" | "machine" | "cluster" | "environment" | "project" | "group" | "stats" | "monitoring" | "list_topics" | "list_apps" | "list_automations" | "list_infra" | "list_agents";
export type WidgetCategory = "topics" | "apps" | "automations" | "agents" | "org" | "infra" | "monitoring" | "collections";
export interface WidgetSpec { kind: WidgetKind; category: WidgetCategory; singleObject: boolean; allowedSizes: readonly WidgetSize[]; defaultSize: WidgetSize; labelKey: MessageKey; }

const SINGLE_SIZES: readonly WidgetSize[] = ["1x1", "2x1", "2x2", "3x2", "4x2"];
const COLL_SIZES: readonly WidgetSize[] = ["4x2", "4x4", "6x4"];
const spec = (kind: WidgetKind, category: WidgetCategory, singleObject: boolean, allowedSizes: readonly WidgetSize[], defaultSize: WidgetSize): WidgetSpec =>
  ({ kind, category, singleObject, allowedSizes, defaultSize, labelKey: `console.kind.${kind}` as MessageKey });

export const WIDGET_SPECS: Record<WidgetKind, WidgetSpec> = {
  topic: spec("topic", "topics", true, ["1x1", "2x1", "2x2", "3x2", "3x4", "4x2", "4x4"], "3x4"),
  app: spec("app", "apps", true, SINGLE_SIZES, "3x2"), automation: spec("automation", "automations", true, SINGLE_SIZES, "2x1"),
  agent: spec("agent", "agents", true, SINGLE_SIZES, "2x1"), machine: spec("machine", "infra", true, SINGLE_SIZES, "2x1"),
  cluster: spec("cluster", "infra", true, SINGLE_SIZES, "3x2"), environment: spec("environment", "infra", true, SINGLE_SIZES, "2x1"),
  project: spec("project", "org", true, SINGLE_SIZES, "3x2"), group: spec("group", "org", true, SINGLE_SIZES, "2x1"),
  stats: spec("stats", "collections", false, ["2x1", "2x2", "3x2", "4x2", "4x4"], "4x2"),
  monitoring: spec("monitoring", "monitoring", false, ["1x1", "2x1", "2x2", "3x2", "4x2", "4x4", "6x4"], "4x2"),
  list_topics: spec("list_topics", "collections", false, COLL_SIZES, "6x4"), list_apps: spec("list_apps", "collections", false, COLL_SIZES, "4x4"),
  list_automations: spec("list_automations", "collections", false, COLL_SIZES, "4x2"), list_infra: spec("list_infra", "collections", false, COLL_SIZES, "4x4"),
  list_agents: spec("list_agents", "collections", false, ["4x2", "4x4"], "4x2"),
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

export interface FocusCategoryPolicy { enabled: boolean; limit: number; }
export interface FocusZoneSettings { filter: FocusFilter; sort: FocusSort; policy: Record<FocusCategoryKey, FocusCategoryPolicy>; }
export interface MonitoringZoneSettings { category: MonitoringZoneCategory; range: MonitoringRangePreset; filters?: MonitoringFilterState; }
export interface InfraZoneSettings { filter: InfraZoneFilter; sort: InfraZoneSort; }
export interface OverviewZoneSettings { range: OverviewZoneRange; topicsFilter?: string; automationsFilter?: string; }
export interface PresetZoneSettings { focus: FocusZoneSettings; monitoring: MonitoringZoneSettings; infra: InfraZoneSettings; overview: OverviewZoneSettings; }
export interface WidgetOptions { range?: OverviewZoneRange; filter?: string; sort?: string; view?: string; monitoring?: MonitoringPanelConfig; }
export interface DesktopWidget { id: string; kind: WidgetKind; targetId?: string; size: WidgetSize; x: number; y: number; options?: WidgetOptions; }
export interface DesktopZone { id: string; name: string; accent: ZoneAccent; presetId?: PresetZoneId; hidden?: boolean; widgets: DesktopWidget[]; }
export interface ConsoleDesktop { version: 4; seeded: boolean; zones: DesktopZone[]; presets?: PresetZoneSettings; }
export interface SeedLabels { focus: string; monitoring?: string; infra: string; overview?: string; migrated?: string; }

export const PRESET_ZONE_DEFAULTS: Record<PresetZoneId, { id: string; accent: ZoneAccent; defaultName: string }> = {
  focus: { id: "zone_focus", accent: "brand", defaultName: "焦点" }, monitoring: { id: "zone_monitoring", accent: "sky", defaultName: "监控" },
  infra: { id: "zone_infra", accent: "jade", defaultName: "服务与设施" }, overview: { id: "zone_overview", accent: "terra", defaultName: "运行概览" },
};
export const defaultPresetSettings = (): PresetZoneSettings => ({
  focus: { filter: "all", sort: "smart", policy: { topics: { enabled: true, limit: 3 }, agents: { enabled: true, limit: 2 }, apps: { enabled: true, limit: 1 }, automations: { enabled: true, limit: 1 }, infra: { enabled: true, limit: 1 } } },
  monitoring: { category: "all", range: "1h" }, infra: { filter: "all", sort: "health" }, overview: { range: "7d" },
});

let idCounter = 0;
export const isPresetZone = (z: Pick<DesktopZone, "presetId">): boolean => Boolean(z.presetId);
export const createConsoleId = (prefix: string): string => `${prefix}_${Date.now().toString(36)}_${(++idCounter).toString(36)}`;
export const widgetDimensions = (size: WidgetSize): { w: number; h: number } => WIDGET_SIZE_DIM[size];
export const allowedSizesFor = (kind: WidgetKind): readonly WidgetSize[] => WIDGET_SPECS[kind].allowedSizes;

// Grid layout & collision resolution
interface Box { x: number; y: number; w: number; h: number; }
const overlapsAny = (boxes: readonly Box[], x: number, y: number, w: number, h: number) =>
  boxes.some((b) => x < b.x + b.w && b.x < x + w && y < b.y + b.h && b.y < y + h);

export const clampWidgetCoords = (size: WidgetSize, x: number, y: number): { x: number; y: number } =>
  ({ x: Math.max(0, Math.round(x)), y: Math.min(ZONE_ROWS - WIDGET_SIZE_DIM[size].h, Math.max(0, Math.round(y))) });

export function findFirstFreeSlot(widgets: DesktopWidget[], size: WidgetSize, startX = 0, startY = 0, preferredCols = ZONE_MIN_COLS): { x: number; y: number } {
  const { w, h } = WIDGET_SIZE_DIM[size];
  const boxes = widgets.map((item) => ({ x: item.x, y: item.y, ...WIDGET_SIZE_DIM[item.size] }));
  const cols = boxes.reduce((acc, b) => Math.max(acc, b.x + b.w), Math.max(ZONE_MIN_COLS, preferredCols));
  const clamped = clampWidgetCoords(size, startX, startY);
  if (!overlapsAny(boxes, clamped.x, clamped.y, w, h)) return clamped;
  for (let y = 0; y <= ZONE_ROWS - h; y += 1) for (let x = 0; x <= cols - w; x += 1) if (!overlapsAny(boxes, x, y, w, h)) return { x, y };
  for (let x = cols; x <= cols + w + 2; x += 1) for (let y = 0; y <= ZONE_ROWS - h; y += 1) if (!overlapsAny(boxes, x, y, w, h)) return { x, y };
  return { x: cols, y: 0 };
}

export function arrangeZoneWidgets(widgets: DesktopWidget[], pinnedId?: string): DesktopWidget[] {
  const ordered = widgets.map((w) => ({ ...w, ...clampWidgetCoords(w.size, w.x, w.y) }))
    .sort((a, b) => (a.id === pinnedId ? -1 : b.id === pinnedId ? 1 : a.x - b.x || a.y - b.y));
  const placed: DesktopWidget[] = [], boxes: Box[] = [];
  let maxCol = ZONE_MIN_COLS;
  for (const widget of ordered) {
    const { w, h } = WIDGET_SIZE_DIM[widget.size];
    let pos = { x: widget.x, y: widget.y };
    if (overlapsAny(boxes, pos.x, pos.y, w, h)) {
      let found: { x: number; y: number } | null = null;
      for (let x = widget.x; x <= maxCol + w + 2 && !found; x += 1) {
        for (let y = 0; y <= ZONE_ROWS - h; y += 1) if (!overlapsAny(boxes, x, y, w, h)) { found = { x, y }; break; }
      }
      pos = found ?? findFirstFreeSlot(placed, widget.size, widget.x, widget.y);
    }
    placed.push({ ...widget, x: pos.x, y: pos.y });
    boxes.push({ x: pos.x, y: pos.y, w, h });
    if (pos.x + w > maxCol) maxCol = pos.x + w;
  }
  return placed.sort((a, b) => a.x - b.x || a.y - b.y);
}

export function zoneColumns(zone: DesktopZone, extraColumns = 0): number {
  let right = ZONE_MIN_COLS;
  for (const w of zone.widgets) right = Math.max(right, w.x + WIDGET_SIZE_DIM[w.size].w);
  return Math.max(ZONE_MIN_COLS, right + extraColumns);
}

export function snapWidgetSize(kind: WidgetKind, targetCols: number, targetRows: number): WidgetSize {
  const allowed = WIDGET_SPECS[kind].allowedSizes;
  let best = allowed[0]!, bestDist = Infinity;
  for (const size of allowed) {
    const d = WIDGET_SIZE_DIM[size], dist = Math.abs(d.w - targetCols) * 1.15 + Math.abs(d.h - targetRows);
    if (dist < bestDist) { bestDist = dist; best = size; }
  }
  return best;
}

// Desktop seeding & immutable mutations
const buildPresetZones = (labels: SeedLabels): DesktopZone[] =>
  PRESET_ZONE_IDS.map((pid) => ({ id: PRESET_ZONE_DEFAULTS[pid].id, name: labels[pid] || PRESET_ZONE_DEFAULTS[pid].defaultName, accent: PRESET_ZONE_DEFAULTS[pid].accent, presetId: pid, hidden: false, widgets: [] }));
const resolveSeedLabels = (input: string | SeedLabels): SeedLabels =>
  typeof input === "string" ? { focus: input, monitoring: PRESET_ZONE_DEFAULTS.monitoring.defaultName, infra: PRESET_ZONE_DEFAULTS.infra.defaultName, overview: PRESET_ZONE_DEFAULTS.overview.defaultName } : input;

export const defaultEmptyDesktop = (input: string | SeedLabels): ConsoleDesktop =>
  ({ version: 4, seeded: false, zones: buildPresetZones(resolveSeedLabels(input)), presets: defaultPresetSettings() });
export const seedConsoleDesktop = (labels: SeedLabels): ConsoleDesktop =>
  ({ version: 4, seeded: true, zones: buildPresetZones(labels), presets: defaultPresetSettings() });

function mapCustomZone(desktop: ConsoleDesktop, zoneId: string, fn: (z: DesktopZone) => DesktopZone): ConsoleDesktop {
  const target = desktop.zones.find((z) => z.id === zoneId);
  return !target || isPresetZone(target) ? desktop : { ...desktop, seeded: true, zones: desktop.zones.map((z) => (z.id === zoneId ? fn(z) : z)) };
}
export function addZone(desktop: ConsoleDesktop, name: string, accent?: ZoneAccent, id?: string): { desktop: ConsoleDesktop; zoneId: string } {
  const zoneId = id ?? createConsoleId("zone");
  const nextAccent = accent ?? ZONE_ACCENTS[desktop.zones.length % ZONE_ACCENTS.length]!;
  return { zoneId, desktop: { ...desktop, seeded: true, zones: [...desktop.zones, { id: zoneId, name: name.trim() || "Zone", accent: nextAccent, widgets: [] }] } };
}
export const renameZone = (d: ConsoleDesktop, zoneId: string, name: string): ConsoleDesktop =>
  name.trim() ? mapCustomZone(d, zoneId, (z) => ({ ...z, name: name.trim() })) : d;
export const setZoneAccent = (d: ConsoleDesktop, zoneId: string, accent: ZoneAccent): ConsoleDesktop =>
  ({ ...d, seeded: true, zones: d.zones.map((z) => (z.id === zoneId ? { ...z, accent } : z)) });
export const setPresetZoneHidden = (d: ConsoleDesktop, presetId: PresetZoneId, hidden: boolean): ConsoleDesktop =>
  ({ ...d, seeded: true, zones: d.zones.map((z) => (z.presetId === presetId ? { ...z, hidden } : z)) });
export const restoreAllPresetZones = (d: ConsoleDesktop): ConsoleDesktop =>
  ({ ...d, seeded: true, zones: d.zones.map((z) => (z.presetId ? { ...z, hidden: false } : z)) });
export const updatePresetSettings = (d: ConsoleDesktop, updater: (c: PresetZoneSettings) => PresetZoneSettings): ConsoleDesktop =>
  ({ ...d, seeded: true, presets: updater(d.presets ?? defaultPresetSettings()) });

export function reorderZone(desktop: ConsoleDesktop, zoneId: string, direction: -1 | 1): ConsoleDesktop {
  const idx = desktop.zones.findIndex((z) => z.id === zoneId);
  if (idx === -1) return desktop;
  let target = idx + direction;
  while (target >= 0 && target < desktop.zones.length && desktop.zones[target]?.hidden) target += direction;
  if (target < 0 || target >= desktop.zones.length) return desktop;
  const zones = [...desktop.zones], [moved] = zones.splice(idx, 1);
  zones.splice(target, 0, moved!);
  return { ...desktop, seeded: true, zones };
}
export function removeZone(desktop: ConsoleDesktop, zoneId: string): ConsoleDesktop {
  const target = desktop.zones.find((z) => z.id === zoneId);
  return !target || isPresetZone(target) || desktop.zones.filter((z) => !z.hidden).length <= 1
    ? desktop : { ...desktop, seeded: true, zones: desktop.zones.filter((z) => z.id !== zoneId) };
}
export function addWidgetToZone(desktop: ConsoleDesktop, zoneId: string, input: { kind: WidgetKind; targetId?: string; size?: WidgetSize; options?: WidgetOptions; x?: number; y?: number }): { desktop: ConsoleDesktop; widgetId: string } {
  const s = WIDGET_SPECS[input.kind], size = input.size && s.allowedSizes.includes(input.size) ? input.size : s.defaultSize, widgetId = createConsoleId("w");
  const target = desktop.zones.find((z) => z.id === zoneId && !isPresetZone(z)) ?? desktop.zones.find((z) => !isPresetZone(z) && !z.hidden);
  if (!target) return { desktop, widgetId };
  const slot = typeof input.x === "number" && typeof input.y === "number" ? clampWidgetCoords(size, input.x, input.y) : findFirstFreeSlot(target.widgets, size);
  const widget: DesktopWidget = { id: widgetId, kind: input.kind, targetId: input.targetId, size, x: slot.x, y: slot.y, options: input.options };
  return { widgetId, desktop: mapCustomZone(desktop, target.id, (z) => ({ ...z, widgets: arrangeZoneWidgets([...z.widgets, widget], widgetId) })) };
}
export const removeWidgetFromZone = (d: ConsoleDesktop, zoneId: string, widgetId: string): ConsoleDesktop =>
  mapCustomZone(d, zoneId, (z) => ({ ...z, widgets: z.widgets.filter((w) => w.id !== widgetId) }));
export const resizeWidgetInZone = (d: ConsoleDesktop, zoneId: string, widgetId: string, nextSize: WidgetSize): ConsoleDesktop =>
  mapCustomZone(d, zoneId, (z) => ({ ...z, widgets: arrangeZoneWidgets(z.widgets.map((w) =>
    w.id === widgetId && WIDGET_SPECS[w.kind].allowedSizes.includes(nextSize) ? { ...w, size: nextSize, ...clampWidgetCoords(nextSize, w.x, w.y) } : w), widgetId) }));
export const patchWidgetOptions = (d: ConsoleDesktop, zoneId: string, widgetId: string, patch: Partial<WidgetOptions>): ConsoleDesktop =>
  mapCustomZone(d, zoneId, (z) => ({ ...z, widgets: z.widgets.map((w) => (w.id === widgetId ? { ...w, options: { ...w.options, ...patch } } : w)) }));
export function moveWidget(d: ConsoleDesktop, widgetId: string, srcId: string, dstId: string, x: number, y: number): ConsoleDesktop {
  const src = d.zones.find((z) => z.id === srcId), dst = d.zones.find((z) => z.id === dstId), widget = src?.widgets.find((w) => w.id === widgetId);
  if (!src || !dst || isPresetZone(src) || isPresetZone(dst) || !widget) return d;
  const moved: DesktopWidget = { ...widget, ...clampWidgetCoords(widget.size, x, y) };
  return { ...d, seeded: true, zones: d.zones.map((z) =>
    srcId === dstId && z.id === srcId ? { ...z, widgets: arrangeZoneWidgets(z.widgets.map((w) => (w.id === widgetId ? moved : w)), widgetId) }
    : z.id === srcId ? { ...z, widgets: z.widgets.filter((w) => w.id !== widgetId) }
    : z.id === dstId ? { ...z, widgets: arrangeZoneWidgets([...z.widgets, moved], widgetId) } : z,
  ) };
}

// Normalization & localStorage persistence
const STORAGE_PREFIX = "podgents.console.v4";
const isRec = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const hasOwn = (o: object, k: unknown): k is string => typeof k === "string" && Object.prototype.hasOwnProperty.call(o, k);
const pickOpt = <T extends string>(v: unknown, allowed: readonly T[]): T | undefined =>
  typeof v === "string" && (allowed as readonly string[]).includes(v) ? (v as T) : undefined;
const pick = <T extends string>(v: unknown, allowed: readonly T[], fb: T): T => pickOpt(v, allowed) ?? fb;
const LEGACY_PRESET_ID: Record<string, PresetZoneId> = { zone_focus: "focus", zone_monitoring: "monitoring", zone_infra: "infra", zone_overview: "overview", zone_boards: "overview" };

function normalizePresetSettings(raw: unknown): PresetZoneSettings {
  const d = defaultPresetSettings();
  if (!isRec(raw)) return d;
  const rf = isRec(raw.focus) ? raw.focus : {}, rp = isRec(rf.policy) ? rf.policy : {}, policy = { ...d.focus.policy };
  for (const key of FOCUS_CATEGORY_KEYS) {
    const e = rp[key];
    if (isRec(e)) {
      const lim = typeof e.limit === "number" && Number.isFinite(e.limit) ? Math.round(e.limit) : d.focus.policy[key].limit;
      policy[key] = { enabled: typeof e.enabled === "boolean" ? e.enabled : d.focus.policy[key].enabled, limit: Math.min(6, Math.max(1, lim)) };
    }
  }
  const rm = isRec(raw.monitoring) ? raw.monitoring : {}, monF = normalizeMonitoringFilterState(rm.filters);
  const hasMonF = Boolean(monF.clusterIds?.length || monF.machineIds?.length || monF.appIds?.length || monF.labels);
  const ri = isRec(raw.infra) ? raw.infra : {}, ro = isRec(raw.overview) ? raw.overview : {};
  return {
    focus: { filter: pick(rf.filter, ["all", "mine", "active"], d.focus.filter), sort: pick(rf.sort, ["smart", "recent", "status"], d.focus.sort), policy },
    monitoring: { category: pick(rm.category, ["all", "host", "cluster", "app", "probe"], d.monitoring.category), range: pick(rm.range, ["15m", "1h", "6h", "24h", "7d"], d.monitoring.range), filters: hasMonF ? monF : undefined },
    infra: { filter: pick(ri.filter, ["all", "attention", "apps", "clusters", "machines"], d.infra.filter), sort: pick(ri.sort, ["health", "name"], d.infra.sort) },
    overview: { range: pick(ro.range, ["today", "7d", "30d"], d.overview.range), topicsFilter: typeof ro.topicsFilter === "string" ? ro.topicsFilter : undefined, automationsFilter: typeof ro.automationsFilter === "string" ? ro.automationsFilter : undefined },
  };
}

function parseRawWidgets(rawWidgets: unknown[], seen: Set<string>): DesktopWidget[] {
  const out: DesktopWidget[] = [];
  for (const w of rawWidgets) {
    if (!isRec(w) || !hasOwn(WIDGET_SPECS, w.kind)) continue;
    const kind = w.kind as WidgetKind, s = WIDGET_SPECS[kind];
    if (s.singleObject && (typeof w.targetId !== "string" || !w.targetId.trim())) continue;
    const size = hasOwn(WIDGET_SIZE_DIM, w.size) && s.allowedSizes.includes(w.size as WidgetSize) ? (w.size as WidgetSize) : s.defaultSize;
    const rawId = typeof w.id === "string" && w.id.trim() ? w.id.trim() : createConsoleId("w");
    const id = seen.has(rawId) ? createConsoleId("w") : rawId;
    seen.add(id);
    const coords = clampWidgetCoords(size, typeof w.x === "number" && Number.isFinite(w.x) ? w.x : 0, typeof w.y === "number" && Number.isFinite(w.y) ? w.y : 0);
    const options: WidgetOptions | undefined = isRec(w.options) ? {
      range: pickOpt<OverviewZoneRange>(w.options.range, ["today", "7d", "30d"]),
      filter: typeof w.options.filter === "string" ? w.options.filter : undefined,
      sort: typeof w.options.sort === "string" ? w.options.sort : undefined,
      view: typeof w.options.view === "string" ? w.options.view : undefined,
      monitoring: kind === "monitoring" && isRec(w.options.monitoring) ? normalizeMonitoringPanel(w.options.monitoring) : undefined,
    } : undefined;
    out.push({ id, kind, targetId: s.singleObject ? String(w.targetId) : undefined, size, x: coords.x, y: coords.y, options });
  }
  return out;
}

export function normalizeConsoleDesktop(raw: unknown, fallbackFocusOrLabels: string | SeedLabels): ConsoleDesktop {
  const labels = resolveSeedLabels(fallbackFocusOrLabels);
  if (!isRec(raw) || raw.version !== 4 || !Array.isArray(raw.zones)) return defaultEmptyDesktop(labels);
  const zones: DesktopZone[] = [], seenZ = new Set<string>(), seenP = new Set<PresetZoneId>(), seenW = new Set<string>(), migrated: DesktopWidget[] = [];
  for (const item of raw.zones) {
    if (!isRec(item)) continue;
    const rawId = typeof item.id === "string" && item.id.trim() ? item.id.trim() : createConsoleId("zone");
    const rawWidgets = Array.isArray(item.widgets) ? item.widgets : [];
    const hadTag = Boolean(pickOpt(item.presetId, PRESET_ZONE_IDS));
    const presetId = pickOpt(item.presetId, PRESET_ZONE_IDS) ?? LEGACY_PRESET_ID[rawId];
    if (presetId) {
      if (!hadTag && rawWidgets.length) migrated.push(...parseRawWidgets(rawWidgets, seenW));
      if (seenP.has(presetId)) continue;
      seenP.add(presetId);
      const def = PRESET_ZONE_DEFAULTS[presetId], id = seenZ.has(def.id) ? createConsoleId("zone") : def.id;
      seenZ.add(id);
      zones.push({ id, name: labels[presetId] ?? def.defaultName, accent: pick(item.accent, ZONE_ACCENTS, def.accent), presetId, hidden: typeof item.hidden === "boolean" ? item.hidden : false, widgets: [] });
      continue;
    }
    const id = seenZ.has(rawId) ? createConsoleId("zone") : rawId;
    seenZ.add(id);
    zones.push({ id, name: typeof item.name === "string" && item.name.trim() ? item.name.trim() : labels.focus, accent: pick(item.accent, ZONE_ACCENTS, ZONE_ACCENTS[zones.length % ZONE_ACCENTS.length]!), widgets: arrangeZoneWidgets(parseRawWidgets(rawWidgets, seenW)) });
  }
  for (const p of buildPresetZones(labels)) if (p.presetId && !seenP.has(p.presetId)) zones.push(p);
  if (migrated.length) {
    const custom = zones.find((z) => !isPresetZone(z));
    if (custom) custom.widgets = arrangeZoneWidgets([...custom.widgets, ...migrated]);
    else zones.push({ id: seenZ.has("zone_migrated") ? createConsoleId("zone") : "zone_migrated", name: labels.migrated ?? "我的分区", accent: "plum", widgets: arrangeZoneWidgets(migrated) });
  }
  return zones.length ? { version: 4, seeded: typeof raw.seeded === "boolean" ? raw.seeded : true, zones, presets: normalizePresetSettings(raw.presets) } : defaultEmptyDesktop(labels);
}

const storageKey = (ws: string, userId: string) => `${STORAGE_PREFIX}:${ws}:${userId}`;
export function loadConsoleDesktop(ws: string, userId: string, fallback: string | SeedLabels): ConsoleDesktop {
  try { const raw = window.localStorage.getItem(storageKey(ws, userId)); return raw ? normalizeConsoleDesktop(JSON.parse(raw), fallback) : defaultEmptyDesktop(fallback); }
  catch { return defaultEmptyDesktop(fallback); }
}
export function saveConsoleDesktop(ws: string, userId: string, desktop: ConsoleDesktop): void {
  if (!desktop.seeded) return;
  try { window.localStorage.setItem(storageKey(ws, userId), JSON.stringify(desktop)); } catch { /* Ignore */ }
}
export function clearConsoleDesktop(ws: string, userId: string): void {
  try { window.localStorage.removeItem(storageKey(ws, userId)); } catch { /* Ignore */ }
}
