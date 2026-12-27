import {
  useCallback,
  useEffect,
  useReducer,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
} from "react";
import { ArrowLeft, ArrowRight, EyeOff, Layers, MoreHorizontal, Pencil, Plus, Sparkles, Trash2 } from "lucide-react";

import { ZONE_ACCENT_COLOR } from "@/components/console/ConsoleDesktopDock";
import { PresetZoneControls } from "@/components/console/PresetZoneControls";
import { WidgetRenderer } from "@/components/console/WidgetRenderer";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { useBelow } from "@/hooks/use-mobile";
import { cn } from "@/lib/cn";
import {
  ZONE_ACCENTS,
  ZONE_ROWS,
  clampWidgetCoords,
  defaultPresetSettings,
  isPresetZone,
  moveWidget,
  patchWidgetOptions,
  removeWidgetFromZone,
  resizeWidgetInZone,
  snapWidgetSize,
  widgetDimensions,
  zoneColumns,
  type ConsoleDesktop as ConsoleDesktopModel,
  type DesktopWidget,
  type DesktopZone,
  type OverviewZoneRange,
  type PresetZoneId,
  type PresetZoneSettings,
  type WidgetOptions,
  type WidgetSize,
  type ZoneAccent,
} from "@/lib/console";
import { useI18n } from "@/lib/i18n";

const CELL_GAP = 12;
const ZONE_PAD = 14;
const ZONE_HEADER_HEIGHT = 40;
const CANVAS_TOP_PAD = 14;
const CANVAS_BOTTOM_PAD = 68;
const SCROLL_EDGE = 96;
const SCROLL_SPEED = 24;

interface GridGeometry {
  colWidth: number;
  rowHeight: number;
  colStep: number;
  rowStep: number;
}

interface ActiveInteraction {
  kind: "move" | "resize";
  widgetId: string;
  sourceZoneId: string;
  pointerId: number;
  startX: number;
  startY: number;
  startScrollLeft: number;
  offsetX: number;
  offsetY: number;
  origin: DesktopWidget;
  targetZoneId: string;
  previewX: number;
  previewY: number;
  previewSize: WidgetSize;
  previewDesktop: ConsoleDesktopModel;
}

function computeGeometry(stageHeight: number): GridGeometry {
  const height = stageHeight > 0 ? stageHeight : 780;
  const usable = Math.max(400, height - CANVAS_TOP_PAD - CANVAS_BOTTOM_PAD - ZONE_HEADER_HEIGHT - ZONE_PAD * 2 - 2);
  const rawRow = Math.floor((usable - (ZONE_ROWS - 1) * CELL_GAP) / ZONE_ROWS);
  const rowHeight = Math.min(118, Math.max(72, rawRow));
  const colWidth = Math.round(rowHeight * 1.12);
  return {
    colWidth,
    rowHeight,
    colStep: colWidth + CELL_GAP,
    rowStep: rowHeight + CELL_GAP,
  };
}

function widgetRectStyle(widget: DesktopWidget, geo: GridGeometry): CSSProperties {
  const { w, h } = widgetDimensions(widget.size);
  return {
    left: widget.x * geo.colStep,
    top: widget.y * geo.rowStep,
    width: w * geo.colWidth + (w - 1) * CELL_GAP,
    height: h * geo.rowHeight + (h - 1) * CELL_GAP,
  };
}

/**
 * Infinitely extending horizontal desktop composed of non-editable Preset Zones
 * and user-managed Custom Zones.
 */
export function ConsoleDesktop({
  desktop,
  visibleZones,
  presetSettings,
  editing,
  activeZoneId,
  scrollerRef,
  onChange,
  onOpenGalleryForZone,
  onAddZone,
  onRenameZone,
  onSetZoneAccent,
  onReorderZone,
  onRemoveZone,
  onHidePresetZone,
  onRestorePresets,
  onUpdatePresetSettings,
  onOverviewRangeChange,
  onConfigureMonitoring,
  onRemoveWidget,
}: {
  desktop: ConsoleDesktopModel;
  visibleZones: DesktopZone[];
  presetSettings: PresetZoneSettings;
  editing: boolean;
  activeZoneId: string;
  scrollerRef: RefObject<HTMLDivElement | null>;
  onChange: (next: ConsoleDesktopModel) => void;
  onOpenGalleryForZone: (zoneId: string) => void;
  onAddZone: () => void;
  onRenameZone: (zoneId: string, name: string) => void;
  onSetZoneAccent: (zoneId: string, accent: ZoneAccent) => void;
  onReorderZone: (zoneId: string, direction: -1 | 1) => void;
  onRemoveZone: (zoneId: string) => void;
  onHidePresetZone: (presetId: PresetZoneId) => void;
  onRestorePresets: () => void;
  onUpdatePresetSettings: (updater: (curr: PresetZoneSettings) => PresetZoneSettings) => void;
  onOverviewRangeChange?: (range: OverviewZoneRange) => void;
  onConfigureMonitoring?: (zoneId: string, widget: DesktopWidget) => void;
  onRemoveWidget?: (zoneId: string, widget: DesktopWidget) => void;
}) {
  const { t } = useI18n();
  const compactScreen = useBelow(760);
  const [stageHeight, setStageHeight] = useState(0);
  const interactionRef = useRef<ActiveInteraction | null>(null);
  const pointerRef = useRef({ x: 0, y: 0 });
  const frameRef = useRef<number | null>(null);
  const desktopRef = useRef(desktop);
  const onChangeRef = useRef(onChange);
  const gridRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const [, bump] = useReducer((count: number) => count + 1, 0);

  desktopRef.current = desktop;
  onChangeRef.current = onChange;

  const geo = computeGeometry(stageHeight);
  const geoRef = useRef(geo);
  geoRef.current = geo;

  useEffect(() => {
    const scroller = scrollerRef.current;
    if (!scroller) return;
    const measure = () => setStageHeight(scroller.clientHeight);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(scroller);
    return () => observer.disconnect();
  }, [scrollerRef]);

  const hitZoneAt = useCallback((clientX: number, fallbackZoneId: string): { zoneId: string; rect: DOMRect | null } => {
    for (const [zoneId, el] of gridRefs.current.entries()) {
      const rect = el.getBoundingClientRect();
      if (clientX >= rect.left - ZONE_PAD && clientX <= rect.right + ZONE_PAD) {
        return { zoneId, rect };
      }
    }
    const fallbackEl = gridRefs.current.get(fallbackZoneId);
    return { zoneId: fallbackZoneId, rect: fallbackEl?.getBoundingClientRect() ?? null };
  }, []);

  const applyPointer = useCallback(
    (clientX: number, clientY: number) => {
      const current = interactionRef.current;
      if (!current) return;
      const g = geoRef.current;
      const scrollLeft = scrollerRef.current?.scrollLeft ?? 0;
      const dx = clientX - current.startX + (scrollLeft - current.startScrollLeft);
      const dy = clientY - current.startY;

      if (current.kind === "move") {
        const hit = hitZoneAt(clientX, current.sourceZoneId);
        let nextX: number;
        let nextY: number;

        if (hit.zoneId === current.sourceZoneId || !hit.rect) {
          nextX = Math.round((current.origin.x * g.colStep + dx) / g.colStep);
          nextY = Math.round((current.origin.y * g.rowStep + dy) / g.rowStep);
        } else {
          const { w, h } = widgetDimensions(current.origin.size);
          nextX = Math.round((clientX - hit.rect.left - (w * g.colWidth) / 2) / g.colStep);
          nextY = Math.round((clientY - hit.rect.top - (h * g.rowHeight) / 2) / g.rowStep);
        }

        const clamped = clampWidgetCoords(current.origin.size, nextX, nextY);
        const previewDesktop = moveWidget(
          desktopRef.current,
          current.widgetId,
          current.sourceZoneId,
          hit.zoneId,
          clamped.x,
          clamped.y,
        );

        interactionRef.current = {
          ...current,
          offsetX: dx,
          offsetY: dy,
          targetZoneId: hit.zoneId,
          previewX: clamped.x,
          previewY: clamped.y,
          previewDesktop,
        };
      } else {
        const dim = widgetDimensions(current.origin.size);
        const targetCols = Math.max(1, dim.w + dx / g.colStep);
        const targetRows = Math.max(1, dim.h + dy / g.rowStep);
        const nextSize = snapWidgetSize(current.origin.kind, targetCols, targetRows);
        const previewDesktop = resizeWidgetInZone(
          desktopRef.current,
          current.sourceZoneId,
          current.widgetId,
          nextSize,
        );
        interactionRef.current = {
          ...current,
          previewSize: nextSize,
          previewDesktop,
        };
      }
      bump();
    },
    [hitZoneAt, scrollerRef],
  );

  const autoScroll = useCallback(() => {
    const current = interactionRef.current;
    const scroller = scrollerRef.current;
    if (!current || !scroller) {
      frameRef.current = null;
      return;
    }
    const rect = scroller.getBoundingClientRect();
    const x = pointerRef.current.x;
    const left = rect.left + SCROLL_EDGE - x;
    const right = x - (rect.right - SCROLL_EDGE);
    const strength = left > 0 ? -Math.min(1, left / SCROLL_EDGE) : right > 0 ? Math.min(1, right / SCROLL_EDGE) : 0;
    if (strength !== 0) {
      const before = scroller.scrollLeft;
      scroller.scrollLeft = Math.max(0, before + Math.round(strength * SCROLL_SPEED));
      if (scroller.scrollLeft !== before) applyPointer(pointerRef.current.x, pointerRef.current.y);
    }
    frameRef.current = window.requestAnimationFrame(autoScroll);
  }, [applyPointer, scrollerRef]);

  const stopAutoScroll = useCallback(() => {
    if (frameRef.current !== null) {
      window.cancelAnimationFrame(frameRef.current);
      frameRef.current = null;
    }
  }, []);

  const begin = (event: PointerEvent, zoneId: string, widget: DesktopWidget, kind: "move" | "resize") => {
    if (compactScreen || event.button !== 0) return;
    pointerRef.current = { x: event.clientX, y: event.clientY };
    interactionRef.current = {
      kind,
      widgetId: widget.id,
      sourceZoneId: zoneId,
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      startScrollLeft: scrollerRef.current?.scrollLeft ?? 0,
      offsetX: 0,
      offsetY: 0,
      origin: widget,
      targetZoneId: zoneId,
      previewX: widget.x,
      previewY: widget.y,
      previewSize: widget.size,
      previewDesktop: desktopRef.current,
    };
    event.preventDefault();
    bump();
    if (frameRef.current === null) frameRef.current = window.requestAnimationFrame(autoScroll);
  };

  useEffect(() => {
    const move = (event: globalThis.PointerEvent) => {
      const current = interactionRef.current;
      if (!current || event.pointerId !== current.pointerId) return;
      pointerRef.current = { x: event.clientX, y: event.clientY };
      applyPointer(event.clientX, event.clientY);
    };

    const end = (event: globalThis.PointerEvent) => {
      const current = interactionRef.current;
      if (!current || event.pointerId !== current.pointerId) return;
      interactionRef.current = null;
      stopAutoScroll();
      bump();
      onChangeRef.current(current.previewDesktop);
    };

    const cancel = () => {
      if (!interactionRef.current) return;
      interactionRef.current = null;
      stopAutoScroll();
      bump();
    };

    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape" && interactionRef.current) {
        event.preventDefault();
        cancel();
      }
    };

    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", end);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", end);
      window.removeEventListener("pointercancel", cancel);
      window.removeEventListener("keydown", onKey);
      stopAutoScroll();
    };
  }, [applyPointer, stopAutoScroll]);

  const activeInteraction = interactionRef.current;

  useEffect(() => {
    if (!activeInteraction) return;
    const prev = document.body.style.userSelect;
    document.body.style.userSelect = "none";
    return () => {
      document.body.style.userSelect = prev;
    };
  }, [Boolean(activeInteraction)]);

  const patchOverviewWidget = useCallback(
    (widget: DesktopWidget, patch: Partial<WidgetOptions>) => {
      if (patch.range) {
        onOverviewRangeChange?.(patch.range);
      }
      onUpdatePresetSettings((curr) => ({
        ...curr,
        overview: {
          ...curr.overview,
          range: patch.range ?? curr.overview.range,
          topicsFilter:
            widget.kind === "list_topics" && typeof patch.filter === "string"
              ? patch.filter
              : curr.overview.topicsFilter,
          automationsFilter:
            widget.kind === "list_automations" && typeof patch.filter === "string"
              ? patch.filter
              : curr.overview.automationsFilter,
        },
      }));
    },
    [onOverviewRangeChange, onUpdatePresetSettings],
  );

  const handleWidgetKey = (event: KeyboardEvent<HTMLDivElement>, zoneId: string, widget: DesktopWidget) => {
    const target = event.target as HTMLElement | null;
    if (!target?.closest("[data-widget-drag]")) return;
    let dx = 0;
    let dy = 0;
    if (event.key === "ArrowLeft") dx = -1;
    else if (event.key === "ArrowRight") dx = 1;
    else if (event.key === "ArrowUp") dy = -1;
    else if (event.key === "ArrowDown") dy = 1;
    else return;
    event.preventDefault();
    onChange(moveWidget(desktop, widget.id, zoneId, zoneId, widget.x + dx, widget.y + dy));
  };

  if (visibleZones.length === 0) {
    return (
      <div className="grid h-full place-items-center px-6 pb-20">
        <div className="console-zone-surface flex flex-col items-center gap-3 rounded-[26px] px-8 py-8 text-center">
          <Layers className="h-6 w-6 text-ink-3" aria-hidden="true" />
          <p className="m-0 text-body font-medium text-ink-2">{t("console.zone.allHidden")}</p>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Button size="sm" variant="primary" onClick={onRestorePresets}>
              {t("console.zone.restorePresets")}
            </Button>
            <Button size="sm" variant="outline" onClick={onAddZone}>
              {t("console.zone.new")}
            </Button>
          </div>
        </div>
      </div>
    );
  }

  // Mobile: crisp 2-column grid for the active zone, keeping preset controls and custom zone management accessible.
  if (compactScreen) {
    const currentIndex = Math.max(0, visibleZones.findIndex((z) => z.id === activeZoneId));
    const currentZone = visibleZones[currentIndex] ?? visibleZones[0];
    const isPreset = currentZone ? isPresetZone(currentZone) : false;
    return (
      <div className="flex flex-col gap-3 px-3 pb-[calc(5.5rem+var(--safe-bottom))] pt-2.5">
        {currentZone ? (
          <>
            <ZoneHeader
              zone={currentZone}
              active
              index={currentIndex}
              total={visibleZones.length}
              editing={editing}
              presetSettings={presetSettings}
              onAddWidget={() => onOpenGalleryForZone(currentZone.id)}
              onRename={(name) => onRenameZone(currentZone.id, name)}
              onSetAccent={(accent) => onSetZoneAccent(currentZone.id, accent)}
              onReorder={(dir) => onReorderZone(currentZone.id, dir)}
              onRemove={() => onRemoveZone(currentZone.id)}
              onHidePreset={() => {
                if (currentZone.presetId) onHidePresetZone(currentZone.presetId);
              }}
              onUpdatePresetSettings={onUpdatePresetSettings}
              onOverviewRangeChange={onOverviewRangeChange}
            />

            <div className="grid grid-cols-2 gap-2.5">
              {[...currentZone.widgets]
                .sort((left, right) => left.y - right.y || left.x - right.x)
                .map((widget) => {
                const dim = widgetDimensions(widget.size);
                const full = dim.w >= 2;
                const minH = dim.h === 1 ? 104 : dim.h === 2 ? 220 : 360;
                return (
                  <div
                    key={widget.id}
                    className={cn("min-w-0", full ? "col-span-2" : "col-span-1")}
                    style={{ minHeight: minH }}
                  >
                    <WidgetRenderer
                      widget={widget}
                      zoneId={currentZone.id}
                      zones={visibleZones}
                      editing={editing}
                      locked={isPreset}
                      monitoringRange={
                        currentZone.presetId === "monitoring" ? presetSettings.monitoring.range : undefined
                      }
                      monitoringFilter={
                        currentZone.presetId === "monitoring" ? presetSettings.monitoring.filters : undefined
                      }
                      onResize={(nextSize) => onChange(resizeWidgetInZone(desktop, currentZone.id, widget.id, nextSize))}
                      onMoveToZone={(targetId) => onChange(moveWidget(desktop, widget.id, currentZone.id, targetId, 0, 0))}
                      onRemove={() =>
                        onRemoveWidget
                          ? onRemoveWidget(currentZone.id, widget)
                          : onChange(removeWidgetFromZone(desktop, currentZone.id, widget.id))
                      }
                      onPatchOptions={(patch: Partial<WidgetOptions>) =>
                        currentZone.presetId === "overview"
                          ? patchOverviewWidget(widget, patch)
                          : onChange(patchWidgetOptions(desktop, currentZone.id, widget.id, patch))
                      }
                      onConfigureMonitoring={
                        !isPreset && widget.kind === "monitoring" && onConfigureMonitoring
                          ? () => onConfigureMonitoring(currentZone.id, widget)
                          : undefined
                      }
                    />
                  </div>
                );
              })}

              {currentZone.widgets.length === 0 ? (
                isPreset ? (
                  <div className="col-span-2">
                    <PresetZoneEmpty
                      presetId={currentZone.presetId!}
                      presetSettings={presetSettings}
                      onUpdatePresetSettings={onUpdatePresetSettings}
                    />
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => onOpenGalleryForZone(currentZone.id)}
                    className="col-span-2 flex h-36 items-center justify-center gap-2 rounded-2xl border border-dashed border-line-2 text-small text-ink-3"
                  >
                    <Plus className="h-4 w-4" aria-hidden="true" />
                    {t("console.widget.add")}
                  </button>
                )
              ) : null}
            </div>
          </>
        ) : null}
      </div>
    );
  }

  const displayZones = activeInteraction
    ? visibleZones.map((zone) => {
        if (isPresetZone(zone)) return zone;
        return activeInteraction.previewDesktop.zones.find((candidate) => candidate.id === zone.id) ?? zone;
      })
    : visibleZones;

  const gridHeight = ZONE_ROWS * geo.rowHeight + (ZONE_ROWS - 1) * CELL_GAP;

  return (
    <div
      data-console-desktop=""
      data-interacting={activeInteraction ? "true" : undefined}
      className="flex h-full min-w-max items-stretch gap-5 px-5"
      style={{ paddingTop: CANVAS_TOP_PAD, paddingBottom: CANVAS_BOTTOM_PAD }}
    >
      {displayZones.map((zone, zoneIndex) => {
        const isPreset = isPresetZone(zone);
        const isDropTarget =
          !isPreset && activeInteraction?.kind === "move" && activeInteraction.targetZoneId === zone.id;
        const extraCols = isDropTarget ? 1 : 0;
        const cols = zoneColumns(zone, extraCols);
        const gridWidth = cols * geo.colWidth + (cols - 1) * CELL_GAP;

        const movingOrigin =
          !isPreset && activeInteraction?.kind === "move" && activeInteraction.sourceZoneId === zone.id
            ? activeInteraction.origin
            : null;
        const placeholderWidget =
          isDropTarget && activeInteraction
            ? zone.widgets.find((item) => item.id === activeInteraction.widgetId)
            : null;

        const widgetsToRender = zone.widgets.filter(
          (item) => !(activeInteraction?.kind === "move" && item.id === activeInteraction.widgetId),
        );

        const isActive = zone.id === activeZoneId;

        return (
          <section
            key={zone.id}
            data-zone-id={zone.id}
            data-zone-preset={zone.presetId ?? undefined}
            data-active={isActive ? "true" : undefined}
            aria-label={zone.name}
            className={cn(
              "console-zone-surface flex flex-none flex-col rounded-[26px]",
              isDropTarget && "ring-2 ring-brand-400",
            )}
            style={
              {
                width: gridWidth + ZONE_PAD * 2,
                "--zone-accent": ZONE_ACCENT_COLOR[zone.accent],
              } as CSSProperties
            }
          >
            <ZoneHeader
              zone={zone}
              active={isActive}
              index={zoneIndex}
              total={displayZones.length}
              editing={editing}
              presetSettings={presetSettings}
              onAddWidget={() => onOpenGalleryForZone(zone.id)}
              onRename={(name) => onRenameZone(zone.id, name)}
              onSetAccent={(accent) => onSetZoneAccent(zone.id, accent)}
              onReorder={(dir) => onReorderZone(zone.id, dir)}
              onRemove={() => onRemoveZone(zone.id)}
              onHidePreset={() => {
                if (zone.presetId) onHidePresetZone(zone.presetId);
              }}
              onUpdatePresetSettings={onUpdatePresetSettings}
              onOverviewRangeChange={onOverviewRangeChange}
            />

            <div
              ref={(node) => {
                if (!isPreset && node) gridRefs.current.set(zone.id, node);
                else gridRefs.current.delete(zone.id);
              }}
              className="relative flex-none"
              style={{
                marginLeft: ZONE_PAD,
                marginRight: ZONE_PAD,
                marginBottom: ZONE_PAD,
                width: gridWidth,
                height: gridHeight,
              }}
            >
              {/* Subtle cell slots visible in arrange mode or during drag on editable custom zones */}
              {!isPreset && (editing || activeInteraction) ? (
                <div
                  aria-hidden="true"
                  className="pointer-events-none absolute inset-0 grid opacity-50"
                  style={{
                    gridTemplateColumns: `repeat(${cols}, ${geo.colWidth}px)`,
                    gridTemplateRows: `repeat(${ZONE_ROWS}, ${geo.rowHeight}px)`,
                    gap: CELL_GAP,
                  }}
                >
                  {Array.from({ length: cols * ZONE_ROWS }, (_, idx) => (
                    <span key={idx} className="rounded-[14px] border border-dashed border-line-soft/90" />
                  ))}
                </div>
              ) : null}

              {/* Snap placeholder during drag */}
              {placeholderWidget ? (
                <div
                  aria-hidden="true"
                  className="pointer-events-none absolute rounded-[20px] border-2 border-dashed border-brand-400 bg-sage-100 opacity-50 transition-[left,top,width,height] duration-150 ease-ease"
                  style={widgetRectStyle(placeholderWidget, geo)}
                />
              ) : null}

              {zone.widgets.length === 0 && !placeholderWidget ? (
                isPreset && zone.presetId ? (
                  <PresetZoneEmpty
                    presetId={zone.presetId}
                    presetSettings={presetSettings}
                    onUpdatePresetSettings={onUpdatePresetSettings}
                    fill
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => onOpenGalleryForZone(zone.id)}
                    className="group absolute inset-4 flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-line-2/80 text-small text-ink-3 transition-colors duration-150 hover:border-sage-300 hover:bg-surface/60 hover:text-ink"
                  >
                    <span className="grid size-9 place-items-center rounded-full border border-line bg-surface text-ink-3 transition-transform duration-300 ease-spring group-hover:scale-105 group-hover:text-brand-500">
                      <Plus className="h-4 w-4" aria-hidden="true" />
                    </span>
                    <span>{t("console.zone.empty")}</span>
                  </button>
                )
              ) : null}

              {widgetsToRender.map((widget) => {
                const resizing = !isPreset && activeInteraction?.kind === "resize" && activeInteraction.widgetId === widget.id;
                return (
                  <div
                    key={widget.id}
                    data-desktop-tile={widget.id}
                    onPointerDown={
                      isPreset
                        ? undefined
                        : (event) => {
                            const handle = (event.target as HTMLElement | null)?.closest("[data-widget-drag]");
                            if (handle) begin(event, zone.id, widget, "move");
                          }
                    }
                    onKeyDown={isPreset ? undefined : (event) => handleWidgetKey(event, zone.id, widget)}
                    style={widgetRectStyle(widget, geo)}
                    className={cn(
                      "group/tile absolute min-w-0",
                      resizing
                        ? "z-30"
                        : "transition-[left,top,width,height] duration-200 ease-ease motion-reduce:transition-none",
                    )}
                  >
                    <WidgetRenderer
                      widget={widget}
                      zoneId={zone.id}
                      zones={visibleZones}
                      editing={editing}
                      locked={isPreset}
                      monitoringRange={zone.presetId === "monitoring" ? presetSettings.monitoring.range : undefined}
                      monitoringFilter={zone.presetId === "monitoring" ? presetSettings.monitoring.filters : undefined}
                      onResize={(nextSize) => onChange(resizeWidgetInZone(desktop, zone.id, widget.id, nextSize))}
                      onMoveToZone={(targetId) => onChange(moveWidget(desktop, widget.id, zone.id, targetId, 0, 0))}
                      onRemove={() =>
                        onRemoveWidget
                          ? onRemoveWidget(zone.id, widget)
                          : onChange(removeWidgetFromZone(desktop, zone.id, widget.id))
                      }
                      onPatchOptions={(patch) =>
                        zone.presetId === "overview"
                          ? patchOverviewWidget(widget, patch)
                          : onChange(patchWidgetOptions(desktop, zone.id, widget.id, patch))
                      }
                      onConfigureMonitoring={
                        !isPreset && widget.kind === "monitoring" && onConfigureMonitoring
                          ? () => onConfigureMonitoring(zone.id, widget)
                          : undefined
                      }
                    />

                    {/* Bottom-right snap-resize corner handle (custom zones only) */}
                    {!isPreset ? (
                      <span
                        aria-hidden="true"
                        data-widget-resize=""
                        className={cn(
                          "pointer-events-none absolute bottom-0.5 right-0.5 z-30 size-3.5 cursor-nwse-resize touch-none rounded-br-[14px] border-b-2 border-r-2 border-transparent opacity-0 transition-opacity duration-150 hover:border-brand-500 group-hover/tile:pointer-events-auto group-hover/tile:border-ink-4/60 group-hover/tile:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:size-5 [@media(hover:none)]:border-ink-4/60 [@media(hover:none)]:opacity-90 motion-reduce:transition-none",
                          editing && "pointer-events-auto border-brand-500/70 opacity-100",
                        )}
                        onPointerDown={(event) => {
                          event.stopPropagation();
                          begin(event, zone.id, widget, "resize");
                        }}
                      />
                    ) : null}
                  </div>
                );
              })}

              {/* Actively dragged widget floating smoothly above zones */}
              {movingOrigin && activeInteraction ? (
                <div
                  key={movingOrigin.id}
                  data-desktop-tile={movingOrigin.id}
                  style={{
                    ...widgetRectStyle(movingOrigin, geo),
                    transform: `translate3d(${activeInteraction.offsetX}px, ${activeInteraction.offsetY}px, 0) scale(1.02)`,
                  }}
                  className="pointer-events-none absolute z-40 min-w-0 drop-shadow-2xl"
                >
                  <WidgetRenderer
                    widget={movingOrigin}
                    zoneId={zone.id}
                    zones={visibleZones}
                    editing={editing}
                    onResize={() => {}}
                    onMoveToZone={() => {}}
                    onRemove={() => {}}
                    onPatchOptions={() => {}}
                  />
                </div>
              ) : null}
            </div>
          </section>
        );
      })}

      {/* Infinite desktop right-edge "Add new zone" affordance */}
      <button
        type="button"
        onClick={onAddZone}
        aria-label={t("console.zone.new")}
        className="console-zone-surface group flex w-[124px] flex-none flex-col items-center justify-center gap-2 rounded-[26px] text-small font-medium text-ink-3 transition-all duration-200 hover:w-[144px] hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
      >
        <span className="console-inset-tile grid size-9 place-items-center rounded-full text-ink-3 transition-transform duration-300 ease-spring group-hover:rotate-90 group-hover:bg-brand-solid group-hover:text-on-brand">
          <Plus className="h-4 w-4" aria-hidden="true" />
        </span>
        <span>{t("console.zone.new")}</span>
      </button>
    </div>
  );
}

function PresetZoneEmpty({
  presetId,
  presetSettings,
  onUpdatePresetSettings,
  fill = false,
}: {
  presetId: PresetZoneId;
  presetSettings: PresetZoneSettings;
  onUpdatePresetSettings: (updater: (curr: PresetZoneSettings) => PresetZoneSettings) => void;
  fill?: boolean;
}) {
  const { t } = useI18n();
  const focusAllDisabled =
    presetId === "focus" &&
    Object.values(presetSettings.focus.policy).every((rule) => !rule.enabled);
  const focusFiltered = presetId === "focus" && presetSettings.focus.filter !== "all";
  const infraFiltered = presetId === "infra" && presetSettings.infra.filter !== "all";

  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center gap-2.5 rounded-2xl border border-dashed border-line-soft/80 px-4 py-8 text-center text-small text-ink-3",
        fill && "absolute inset-4",
      )}
    >
      <Sparkles className="h-4 w-4 text-ink-4" aria-hidden="true" />
      <span>{presetId === "infra" ? t("console.infra.emptyState") : t("console.focus.empty")}</span>
      {focusAllDisabled ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            const defaults = defaultPresetSettings().focus;
            onUpdatePresetSettings((curr) => ({
              ...curr,
              focus: { ...curr.focus, policy: defaults.policy },
            }));
          }}
        >
          {t("console.focus.policyReset")}
        </Button>
      ) : focusFiltered ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() =>
            onUpdatePresetSettings((curr) => ({
              ...curr,
              focus: { ...curr.focus, filter: "all" },
            }))
          }
        >
          {t("console.clearFilter")}
        </Button>
      ) : infraFiltered ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() =>
            onUpdatePresetSettings((curr) => ({
              ...curr,
              infra: { ...curr.infra, filter: "all" },
            }))
          }
        >
          {t("console.clearFilter")}
        </Button>
      ) : null}
    </div>
  );
}

function ZoneHeader({
  zone,
  active,
  index,
  total,
  editing,
  presetSettings,
  onAddWidget,
  onRename,
  onSetAccent,
  onReorder,
  onRemove,
  onHidePreset,
  onUpdatePresetSettings,
  onOverviewRangeChange,
}: {
  zone: DesktopZone;
  active: boolean;
  index: number;
  total: number;
  editing: boolean;
  presetSettings: PresetZoneSettings;
  onAddWidget: () => void;
  onRename: (name: string) => void;
  onSetAccent: (accent: ZoneAccent) => void;
  onReorder: (direction: -1 | 1) => void;
  onRemove: () => void;
  onHidePreset: () => void;
  onUpdatePresetSettings: (updater: (curr: PresetZoneSettings) => PresetZoneSettings) => void;
  onOverviewRangeChange?: (range: OverviewZoneRange) => void;
}) {
  const { t } = useI18n();
  const isPreset = isPresetZone(zone);
  const [renaming, setRenaming] = useState(false);
  const [draft, setDraft] = useState(zone.name);

  const commitRename = () => {
    setRenaming(false);
    if (draft.trim() && draft.trim() !== zone.name) onRename(draft.trim());
    else setDraft(zone.name);
  };

  return (
    <header
      className="flex min-h-[38px] flex-none flex-wrap items-center gap-x-2 gap-y-1.5 px-1 desk:h-[38px] desk:flex-nowrap desk:px-4"
    >
      <span
        aria-hidden="true"
        className="size-2 flex-none rounded-full"
        style={{ background: ZONE_ACCENT_COLOR[zone.accent] }}
      />

      {!isPreset && renaming ? (
        <Input
          autoFocus
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={commitRename}
          onKeyDown={(event) => {
            if (event.key === "Enter") commitRename();
            if (event.key === "Escape") {
              setDraft(zone.name);
              setRenaming(false);
            }
          }}
          aria-label={t("console.zone.rename")}
          className="h-6 max-w-[180px] px-1.5 text-small font-semibold"
        />
      ) : (
        <h2
          onDoubleClick={
            isPreset
              ? undefined
              : () => {
                  setDraft(zone.name);
                  setRenaming(true);
                }
          }
          className={cn(
            "m-0 min-w-0 truncate text-small font-semibold tracking-tight transition-colors duration-150",
            active ? "text-ink" : "text-ink-2",
          )}
        >
          {zone.name}
        </h2>
      )}

      <span className="font-mono text-[11px] tabular-nums text-ink-4">{zone.widgets.length}</span>

      <div
        className={cn(
          "ml-auto flex flex-none items-center gap-1 transition-opacity duration-150",
          isPreset ? "opacity-100" : editing ? "opacity-100" : "opacity-60 hover:opacity-100",
        )}
      >
        {isPreset && zone.presetId ? (
          <PresetZoneControls
            presetId={zone.presetId}
            settings={presetSettings}
            onUpdateSettings={onUpdatePresetSettings}
            onOverviewRangeChange={onOverviewRangeChange}
          />
        ) : (
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("console.zone.addWidget", { name: zone.name })}
            title={t("console.zone.addWidget", { name: zone.name })}
            onClick={onAddWidget}
            className="rounded-full text-ink-3 hover:bg-surface hover:text-brand-500"
          >
            <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        )}

        <Menu
          align="end"
          trigger={() => (
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("console.zone.menu", { name: zone.name })}
              title={t("console.zone.menu", { name: zone.name })}
              className="rounded-full text-ink-3 hover:bg-surface hover:text-ink"
            >
              <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          )}
        >
          {({ close }) => (
            <>
              {!isPreset ? (
                <MenuItem
                  icon={<Pencil className="h-3.5 w-3.5" />}
                  onSelect={() => {
                    close();
                    setDraft(zone.name);
                    setRenaming(true);
                  }}
                >
                  {t("console.zone.rename")}
                </MenuItem>
              ) : null}

              {index > 0 ? (
                <MenuItem
                  icon={<ArrowLeft className="h-3.5 w-3.5" />}
                  onSelect={() => {
                    close();
                    onReorder(-1);
                  }}
                >
                  {t("console.zone.moveLeft")}
                </MenuItem>
              ) : null}

              {index < total - 1 ? (
                <MenuItem
                  icon={<ArrowRight className="h-3.5 w-3.5" />}
                  onSelect={() => {
                    close();
                    onReorder(1);
                  }}
                >
                  {t("console.zone.moveRight")}
                </MenuItem>
              ) : null}

              {!isPreset || index > 0 || index < total - 1 ? <MenuSeparator /> : null}
              <MenuLabel>{t("console.zone.accent")}</MenuLabel>
              <div className="flex items-center gap-1.5 px-2.5 pb-1.5 pt-0.5">
                {ZONE_ACCENTS.map((accent) => (
                  <button
                    key={accent}
                    type="button"
                    aria-label={accent}
                    onClick={() => {
                      onSetAccent(accent);
                      close();
                    }}
                    className={cn(
                      "size-4 rounded-full transition-transform duration-150 hover:scale-125",
                      zone.accent === accent && "ring-2 ring-ink/40 ring-offset-1 ring-offset-surface",
                    )}
                    style={{ background: ZONE_ACCENT_COLOR[accent] }}
                  />
                ))}
              </div>

              {isPreset ? (
                <>
                  <MenuSeparator />
                  <MenuItem
                    icon={<EyeOff className="h-3.5 w-3.5" />}
                    onSelect={() => {
                      close();
                      onHidePreset();
                    }}
                  >
                    {t("console.zone.hide")}
                  </MenuItem>
                </>
              ) : total > 1 ? (
                <>
                  <MenuSeparator />
                  <MenuItem
                    icon={<Trash2 className="h-3.5 w-3.5 text-err" />}
                    onSelect={() => {
                      close();
                      onRemove();
                    }}
                  >
                    <span className="text-err">{t("console.zone.delete")}</span>
                  </MenuItem>
                </>
              ) : null}
            </>
          )}
        </Menu>
      </div>
    </header>
  );
}
