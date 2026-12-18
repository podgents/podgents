import {
  ZONE_MIN_COLS,
  ZONE_ROWS,
  allowedSizesFor,
  widgetDimensions,
  type DesktopWidget,
  type DesktopZone,
  type WidgetKind,
  type WidgetSize,
} from "./types";

/** Grid coordinate clamping, collision resolution, and widget sizing helpers. */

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

export function clampWidgetCoords(size: WidgetSize, x: number, y: number): { x: number; y: number } {
  const { h } = widgetDimensions(size);
  return {
    x: Math.max(0, Math.round(x)),
    y: Math.min(ZONE_ROWS - h, Math.max(0, Math.round(y))),
  };
}

/** Finds the first collision-free grid coordinate in a zone, flowing row-by-row then rightward. */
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

  const preferred: Box = { x: clampedStartX, y: clampedStartY, w, h };
  if (!boxes.some((other) => collides(preferred, other))) {
    return { x: clampedStartX, y: clampedStartY };
  }

  for (let row = 0; row <= ZONE_ROWS - h; row += 1) {
    for (let col = 0; col <= currentCols - w; col += 1) {
      const candidate: Box = { x: col, y: row, w, h };
      if (!boxes.some((other) => collides(candidate, other))) {
        return { x: col, y: row };
      }
    }
  }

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

/** Resolves collisions inside a zone while keeping vertical bounds within `ZONE_ROWS`. */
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

/** Column count of a zone: at least `ZONE_MIN_COLS`, expanding as widgets are placed right. */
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
