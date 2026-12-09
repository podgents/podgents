import type { StageBoundsState } from "./lib/store";

export interface StageRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** Floating window outer sizes include ambient shadow clearance for frameless translucent glass. */
export const STAGE_MINI_SIZE = { width: 388, height: 252 } as const;
export const STAGE_COLLAPSED_SIZE = { width: 228, height: 54 } as const;
export const STAGE_EXPANDED_SIZE = { width: 1060, height: 690 } as const;
export const STAGE_EXPANDED_MIN = { width: 680, height: 440 } as const;

const STAGE_MARGIN = 18;
const EDGE_SNAP_THRESHOLD = 28;

/** Clamps a rectangle inside a display work area so floating windows never drift off-screen. */
export function clampBoundsToWorkArea(bounds: StageRect, workArea: StageRect): StageRect {
  const width = Math.min(bounds.width, Math.max(160, workArea.width - STAGE_MARGIN));
  const height = Math.min(bounds.height, Math.max(36, workArea.height - STAGE_MARGIN));
  const minX = workArea.x;
  const maxX = Math.max(minX, workArea.x + workArea.width - width);
  const minY = workArea.y;
  const maxY = Math.max(minY, workArea.y + workArea.height - height);
  return {
    x: Math.round(Math.min(maxX, Math.max(minX, bounds.x))),
    y: Math.round(Math.min(maxY, Math.max(minY, bounds.y))),
    width: Math.round(width),
    height: Math.round(height),
  };
}

/** Gently snaps a dragged floating mini window to the nearest screen edge margin when close. */
export function snapMiniBoundsToEdges(bounds: StageRect, workArea: StageRect): StageRect {
  const clamped = clampBoundsToWorkArea(bounds, workArea);
  const leftEdge = workArea.x + STAGE_MARGIN;
  const rightEdge = Math.max(workArea.x, workArea.x + workArea.width - clamped.width - STAGE_MARGIN);
  const topEdge = workArea.y + STAGE_MARGIN;
  const bottomEdge = Math.max(workArea.y, workArea.y + workArea.height - clamped.height - STAGE_MARGIN);

  let x = clamped.x;
  let y = clamped.y;
  if (Math.abs(x - leftEdge) <= EDGE_SNAP_THRESHOLD || x < leftEdge) {
    x = leftEdge;
  } else if (Math.abs(x - rightEdge) <= EDGE_SNAP_THRESHOLD || x > rightEdge) {
    x = rightEdge;
  }
  if (Math.abs(y - topEdge) <= EDGE_SNAP_THRESHOLD || y < topEdge) {
    y = topEdge;
  } else if (Math.abs(y - bottomEdge) <= EDGE_SNAP_THRESHOLD || y > bottomEdge) {
    y = bottomEdge;
  }
  return clampBoundsToWorkArea({ x, y, width: clamped.width, height: clamped.height }, workArea);
}

/** Clamps embedded WebContentsView bounds inside the main window content area. */
export function clampEmbeddedBounds(bounds: StageRect, contentSize: { width: number; height: number }): StageRect {
  const maxW = Math.max(0, Math.floor(contentSize.width));
  const maxH = Math.max(0, Math.floor(contentSize.height));
  if (maxW === 0 || maxH === 0) return { x: 0, y: 0, width: 0, height: 0 };
  const x = Math.max(0, Math.min(maxW, Math.round(bounds.x)));
  const y = Math.max(0, Math.min(maxH, Math.round(bounds.y)));
  const width = Math.max(0, Math.min(maxW - x, Math.round(bounds.width)));
  const height = Math.max(0, Math.min(maxH - y, Math.round(bounds.height)));
  return { x, y, width, height };
}

/** Places the mini floating stage in the bottom-right corner unless the user moved it earlier. */
export function computeMiniBounds(workArea: StageRect, saved?: StageBoundsState): StageRect {
  const defaultX = workArea.x + workArea.width - STAGE_MINI_SIZE.width - STAGE_MARGIN;
  const defaultY = workArea.y + workArea.height - STAGE_MINI_SIZE.height - STAGE_MARGIN;
  return clampBoundsToWorkArea(
    {
      x: saved?.miniX ?? defaultX,
      y: saved?.miniY ?? defaultY,
      width: STAGE_MINI_SIZE.width,
      height: STAGE_MINI_SIZE.height,
    },
    workArea,
  );
}

/** Places the collapsed status pill anchored to the bottom-right edge of the mini window or screen. */
export function computeCollapsedBounds(workArea: StageRect, anchor?: StageRect | null): StageRect {
  const x = anchor
    ? anchor.x + anchor.width - STAGE_COLLAPSED_SIZE.width
    : workArea.x + workArea.width - STAGE_COLLAPSED_SIZE.width - STAGE_MARGIN;
  const y = anchor
    ? anchor.y + anchor.height - STAGE_COLLAPSED_SIZE.height
    : workArea.y + workArea.height - STAGE_COLLAPSED_SIZE.height - STAGE_MARGIN;
  return clampBoundsToWorkArea(
    {
      x,
      y,
      width: STAGE_COLLAPSED_SIZE.width,
      height: STAGE_COLLAPSED_SIZE.height,
    },
    workArea,
  );
}

/** Centers the expanded virtual stage inside the active display work area. */
export function computeExpandedBounds(workArea: StageRect, saved?: StageBoundsState): StageRect {
  const maxWidth = Math.max(STAGE_EXPANDED_MIN.width, Math.round(workArea.width * 0.92));
  const maxHeight = Math.max(STAGE_EXPANDED_MIN.height, Math.round(workArea.height * 0.9));
  const width = Math.min(maxWidth, Math.max(STAGE_EXPANDED_MIN.width, saved?.expandedWidth ?? STAGE_EXPANDED_SIZE.width));
  const height = Math.min(
    maxHeight,
    Math.max(STAGE_EXPANDED_MIN.height, saved?.expandedHeight ?? STAGE_EXPANDED_SIZE.height),
  );
  const x = workArea.x + Math.round((workArea.width - width) / 2);
  const y = workArea.y + Math.round((workArea.height - height) / 2);
  return clampBoundsToWorkArea({ x, y, width, height }, workArea);
}
