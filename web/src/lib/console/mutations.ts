import { arrangeZoneWidgets, clampWidgetCoords, findFirstFreeSlot } from "./layout";
import {
  PRESET_ZONE_DEFAULTS,
  WIDGET_SPECS,
  ZONE_ACCENTS,
  allowedSizesFor,
  createConsoleId,
  defaultPresetSettings,
  isPresetZone,
  type ConsoleDesktop,
  type DesktopWidget,
  type DesktopZone,
  type PresetZoneId,
  type PresetZoneSettings,
  type SeedLabels,
  type WidgetKind,
  type WidgetOptions,
  type WidgetSize,
  type ZoneAccent,
} from "./types";

/** Immutable desktop seeding, zone management, and widget arrangement mutations. */

export function buildPresetZones(labels: SeedLabels): DesktopZone[] {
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

export function resolveSeedLabels(focusOrLabels: string | SeedLabels): SeedLabels {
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

/** Seeds the curated preset-zone desktop. */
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
  const targetZone =
    desktop.zones.find((zone) => zone.id === zoneId && !isPresetZone(zone)) ??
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
      zone.id === zoneId ? { ...zone, widgets: zone.widgets.filter((widget) => widget.id !== widgetId) } : zone,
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

/** Moves a widget within its current zone or into another custom zone, settling overlaps. */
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
