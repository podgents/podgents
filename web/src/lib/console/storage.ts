import { normalizeMonitoringFilterState, normalizeMonitoringPanel } from "../monitoringPanels";
import { arrangeZoneWidgets, clampWidgetCoords } from "./layout";
import { buildPresetZones, defaultEmptyDesktop, resolveSeedLabels } from "./mutations";
import {
  FOCUS_CATEGORY_KEYS,
  PRESET_ZONE_DEFAULTS,
  PRESET_ZONE_IDS,
  WIDGET_SIZE_DIM,
  WIDGET_SPECS,
  ZONE_ACCENTS,
  createConsoleId,
  defaultPresetSettings,
  isPresetZone,
  type ConsoleDesktop,
  type DesktopWidget,
  type DesktopZone,
  type FocusZoneSettings,
  type InfraZoneSettings,
  type MonitoringZoneSettings,
  type OverviewZoneSettings,
  type PresetZoneId,
  type PresetZoneSettings,
  type SeedLabels,
  type WidgetKind,
  type WidgetOptions,
  type WidgetSize,
  type ZoneAccent,
} from "./types";

/** Console desktop normalization, legacy migration, and localStorage persistence. */

const STORAGE_PREFIX = "podgents.console.v4";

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

function isPresetZoneId(value: unknown): value is PresetZoneId {
  return typeof value === "string" && (PRESET_ZONE_IDS as readonly string[]).includes(value);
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
      const rawLimit =
        typeof entry.limit === "number" && Number.isFinite(entry.limit)
          ? Math.round(entry.limit)
          : defaults.focus.policy[key].limit;
      policy[key] = { enabled, limit: Math.min(6, Math.max(1, rawLimit)) };
    }
  }

  const focus: FocusZoneSettings = {
    filter:
      rawFocus.filter === "mine" || rawFocus.filter === "active" || rawFocus.filter === "all"
        ? rawFocus.filter
        : defaults.focus.filter,
    sort:
      rawFocus.sort === "recent" || rawFocus.sort === "status" || rawFocus.sort === "smart"
        ? rawFocus.sort
        : defaults.focus.sort,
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

  for (const preset of buildPresetZones(labels)) {
    if (preset.presetId && !seenPresetIds.has(preset.presetId)) {
      zones.push(preset);
    }
  }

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
