import type { Topic, TopicStatus } from "@/lib/conversation";
import type { TopicFilters } from "@/components/topics/TopicFilterMenu";

export type TopicLayoutMode = "split" | "cards";
export type TopicCardColSpan = 1 | 2;
export type TopicCardRowSpan = 1 | 2 | 3;

export interface TopicCardSize {
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
}

export interface PinnedCardSlot {
  col: number;
  row: number;
}

export interface TopicGridPreferences {
  sizes: Record<string, TopicCardSize>;
  pinned: Record<string, PinnedCardSlot>;
}

export const CARD_GRID_GAP = 16;
export const CARD_MIN_COL_WIDTH = 340;
export const CARD_MAX_COLS = 4;
export const CARD_ROW_UNIT = 220;
export const CARD_ROW_SPANS: readonly TopicCardRowSpan[] = [1, 2, 3];
export const CARD_COL_SPANS: readonly TopicCardColSpan[] = [1, 2];

const LAYOUT_KEY_PREFIX = "podgents.topicLayout.";
const GRID_PREFS_KEY_PREFIX = "podgents.topicCardGrid.v2.";

const EMPTY_PREFS: TopicGridPreferences = { sizes: {}, pinned: {} };

/** Reports whether a topic status represents a terminal state. */
export function isTerminalTopicStatus(status: TopicStatus): boolean {
  return status === "done" || status === "cancelled";
}

/** Computes discrete card pixel height from its row span. */
export function cardHeightForRows(
  rowSpan: TopicCardRowSpan,
  rowUnit = CARD_ROW_UNIT,
  gap = CARD_GRID_GAP,
): number {
  return rowSpan * rowUnit + (rowSpan - 1) * gap;
}

/** Computes discrete card pixel width from its column span. */
export function cardWidthForCols(
  colSpan: TopicCardColSpan,
  colWidth: number,
  gap = CARD_GRID_GAP,
): number {
  return colSpan * colWidth + (colSpan - 1) * gap;
}

/**
 * Picks the default discrete grid size strictly from topic status:
 * non-terminal topics (todo / in_progress / awaiting_feedback) span 2 rows,
 * while terminal topics (done / cancelled) span 1 row.
 * Active agent runs never alter card dimensions.
 */
export function defaultCardSize(topic: Pick<Topic, "status">): TopicCardSize {
  return isTerminalTopicStatus(topic.status)
    ? { colSpan: 1, rowSpan: 1 }
    : { colSpan: 1, rowSpan: 2 };
}

/** Clamps a card size to valid discrete grid spans. */
export function clampCardSize(size: Partial<TopicCardSize>): TopicCardSize {
  const colSpan: TopicCardColSpan = size.colSpan === 2 ? 2 : 1;
  const rawRow = typeof size.rowSpan === "number" && Number.isFinite(size.rowSpan) ? Math.round(size.rowSpan) : 2;
  const rowSpan: TopicCardRowSpan = rawRow <= 1 ? 1 : rawRow >= 3 ? 3 : 2;
  return { colSpan, rowSpan };
}

/** Reads the saved topic page layout mode for a workspace/user scope; defaults to tiled cards. */
export function readTopicLayout(scope: string): TopicLayoutMode {
  try {
    const raw = window.localStorage.getItem(`${LAYOUT_KEY_PREFIX}${scope}`);
    return raw === "cards" || raw === "split" ? raw : "cards";
  } catch {
    return "cards";
  }
}

/** Persists the user's chosen topic page layout mode. */
export function writeTopicLayout(scope: string, mode: TopicLayoutMode): void {
  try {
    window.localStorage.setItem(`${LAYOUT_KEY_PREFIX}${scope}`, mode);
  } catch {
    // Ignore storage failures in private browsing.
  }
}

/** Restores custom grid sizes and locally pinned card coordinates from local storage. */
export function readGridPreferences(scope: string): TopicGridPreferences {
  try {
    const raw = window.localStorage.getItem(`${GRID_PREFS_KEY_PREFIX}${scope}`);
    if (!raw) return { sizes: {}, pinned: {} };
    const parsed = JSON.parse(raw) as Partial<TopicGridPreferences>;
    if (!parsed || typeof parsed !== "object") return { sizes: {}, pinned: {} };

    const sizes: Record<string, TopicCardSize> = {};
    if (parsed.sizes && typeof parsed.sizes === "object") {
      for (const [id, entry] of Object.entries(parsed.sizes)) {
        if (entry && typeof entry === "object") {
          sizes[id] = clampCardSize(entry);
        }
      }
    }

    const pinned: Record<string, PinnedCardSlot> = {};
    if (parsed.pinned && typeof parsed.pinned === "object") {
      for (const [id, slot] of Object.entries(parsed.pinned)) {
        if (
          slot &&
          typeof slot === "object" &&
          typeof slot.col === "number" &&
          Number.isFinite(slot.col) &&
          typeof slot.row === "number" &&
          Number.isFinite(slot.row)
        ) {
          pinned[id] = {
            col: Math.max(0, Math.round(slot.col)),
            row: Math.max(0, Math.round(slot.row)),
          };
        }
      }
    }

    return { sizes, pinned };
  } catch {
    return { ...EMPTY_PREFS, sizes: {}, pinned: {} };
  }
}

/** Saves custom grid sizes and locally pinned card coordinates to local storage. */
export function writeGridPreferences(scope: string, prefs: TopicGridPreferences): void {
  try {
    const hasSizes = Object.keys(prefs.sizes).length > 0;
    const hasPinned = Object.keys(prefs.pinned).length > 0;
    if (!hasSizes && !hasPinned) {
      window.localStorage.removeItem(`${GRID_PREFS_KEY_PREFIX}${scope}`);
      return;
    }
    window.localStorage.setItem(`${GRID_PREFS_KEY_PREFIX}${scope}`, JSON.stringify(prefs));
  } catch {
    // Ignore storage failures in private browsing.
  }
}

export interface GridItemInput {
  id: string;
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
  /** Desired locally fixed grid coordinate, if this card has been pinned by dragging. */
  pinned?: PinnedCardSlot;
  /** Parent topic id when this item is an expanded subtopic card that prefers packing next to its parent. */
  clusterParentId?: string;
}

export interface GridRect {
  col: number;
  row: number;
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
  x: number;
  y: number;
  width: number;
  height: number;
  pinned: boolean;
}

export interface GridLayoutResult {
  cols: number;
  rows: number;
  colWidth: number;
  rowUnit: number;
  gap: number;
  totalHeight: number;
  rects: Record<string, GridRect>;
}

export interface GridPackOptions {
  gap?: number;
  minColWidth?: number;
  rowUnit?: number;
  maxCols?: number;
  /** Card currently being dragged or resized; placed first so surrounding cards yield smoothly. */
  priorityId?: string | null;
}

/** Computes responsive column count and column pixel width for a container width. */
export function computeGridMetrics(
  containerWidth: number,
  gap = CARD_GRID_GAP,
  minColWidth = CARD_MIN_COL_WIDTH,
  maxCols = CARD_MAX_COLS,
): { cols: number; colWidth: number } {
  const effectiveWidth = containerWidth > 0 ? containerWidth : minColWidth;
  const rawCols = Math.max(1, Math.floor((effectiveWidth + gap) / (minColWidth + gap)));
  const cols = Math.min(maxCols, rawCols);
  const colWidth = (effectiveWidth - gap * (cols - 1)) / cols;
  return { cols, colWidth };
}

class GridOccupancy {
  private readonly cols: number;
  private readonly grid: boolean[][] = [];

  constructor(cols: number) {
    this.cols = cols;
  }

  private ensureRows(count: number): void {
    while (this.grid.length < count) {
      this.grid.push(new Array<boolean>(this.cols).fill(false));
    }
  }

  canPlace(col: number, row: number, colSpan: number, rowSpan: number): boolean {
    if (col < 0 || row < 0 || col + colSpan > this.cols) return false;
    for (let r = row; r < row + rowSpan; r += 1) {
      const line = this.grid[r];
      if (!line) continue;
      for (let c = col; c < col + colSpan; c += 1) {
        if (line[c]) return false;
      }
    }
    return true;
  }

  mark(col: number, row: number, colSpan: number, rowSpan: number): void {
    this.ensureRows(row + rowSpan);
    for (let r = row; r < row + rowSpan; r += 1) {
      const line = this.grid[r]!;
      for (let c = col; c < col + colSpan; c += 1) {
        line[c] = true;
      }
    }
  }

  /** Finds the first free cell starting from `(startRow, startCol)` in reading order. */
  findFirstFit(colSpan: number, rowSpan: number, startRow = 0, startCol = 0): { col: number; row: number } {
    const minRow = Math.max(0, startRow);
    const maxCol = Math.max(0, this.cols - colSpan);
    for (let row = minRow; ; row += 1) {
      const firstCol = row === minRow ? Math.min(Math.max(0, startCol), maxCol + 1) : 0;
      for (let col = firstCol; col <= maxCol; col += 1) {
        if (this.canPlace(col, row, colSpan, rowSpan)) {
          return { col, row };
        }
      }
    }
  }

  /** Resolves a pinned card collision by shifting down in the same column until free. */
  findPinnedSlot(col: number, row: number, colSpan: number, rowSpan: number): { col: number; row: number } {
    const clampedCol = Math.min(Math.max(0, col), Math.max(0, this.cols - colSpan));
    let candidateRow = Math.max(0, row);
    while (!this.canPlace(clampedCol, candidateRow, colSpan, rowSpan)) {
      candidateRow += 1;
    }
    return { col: clampedCol, row: candidateRow };
  }
}

/**
 * Packs discrete 2D grid cards with support for locally fixed coordinates, live drag/resize
 * priority, and expanded subtopic clustering right next to their parent card.
 */
export function packTopicGrid(
  items: readonly GridItemInput[],
  containerWidth: number,
  options: GridPackOptions = {},
): GridLayoutResult {
  const gap = options.gap ?? CARD_GRID_GAP;
  const minColWidth = options.minColWidth ?? CARD_MIN_COL_WIDTH;
  const rowUnit = options.rowUnit ?? CARD_ROW_UNIT;
  const maxCols = options.maxCols ?? CARD_MAX_COLS;
  const priorityId = options.priorityId ?? null;

  const { cols, colWidth } = computeGridMetrics(containerWidth, gap, minColWidth, maxCols);
  const occupancy = new GridOccupancy(cols);
  const rects: Record<string, GridRect> = {};

  const spanOf = (item: GridItemInput): TopicCardColSpan => (cols >= 2 && item.colSpan === 2 ? 2 : 1);
  const commit = (item: GridItemInput, col: number, row: number, span: TopicCardColSpan) => {
    occupancy.mark(col, row, span, item.rowSpan);
    const x = col * (colWidth + gap);
    const y = row * (rowUnit + gap);
    const width = cardWidthForCols(span, colWidth, gap);
    const height = cardHeightForRows(item.rowSpan, rowUnit, gap);
    rects[item.id] = {
      col,
      row,
      colSpan: span,
      rowSpan: item.rowSpan,
      x,
      y,
      width,
      height,
      pinned: Boolean(item.pinned),
    };
  };

  // Partition into pinned items, subtopics attached to a pinned parent, and normal auto-flow items.
  const indexById = new Map<string, number>();
  items.forEach((item, index) => indexById.set(item.id, index));

  const pinnedItems: GridItemInput[] = [];
  const pinnedIds = new Set<string>();
  for (const item of items) {
    if (item.pinned) {
      pinnedItems.push(item);
      pinnedIds.add(item.id);
    }
  }

  // Sort pinned items: active drag/resize target first, then top-to-bottom left-to-right.
  pinnedItems.sort((a, b) => {
    if (priorityId && a.id === priorityId) return -1;
    if (priorityId && b.id === priorityId) return 1;
    const rowDiff = (a.pinned?.row ?? 0) - (b.pinned?.row ?? 0);
    if (rowDiff !== 0) return rowDiff;
    const colDiff = (a.pinned?.col ?? 0) - (b.pinned?.col ?? 0);
    if (colDiff !== 0) return colDiff;
    return (indexById.get(a.id) ?? 0) - (indexById.get(b.id) ?? 0);
  });

  // 1. Place all pinned cards at their fixed coordinates (shifting down on conflict).
  for (const item of pinnedItems) {
    const span = spanOf(item);
    const slot = occupancy.findPinnedSlot(item.pinned!.col, item.pinned!.row, span, item.rowSpan);
    commit(item, slot.col, slot.row, span);
  }

  // 2. Place unpinned subtopics belonging to a pinned parent immediately adjacent to their parent.
  const placedIds = new Set<string>(Object.keys(rects));
  for (const item of items) {
    if (placedIds.has(item.id)) continue;
    if (!item.clusterParentId || !pinnedIds.has(item.clusterParentId)) continue;
    const parentRect = rects[item.clusterParentId];
    if (!parentRect) continue;
    const span = spanOf(item);
    const slot = occupancy.findFirstFit(span, item.rowSpan, parentRect.row, parentRect.col + parentRect.colSpan);
    commit(item, slot.col, slot.row, span);
    placedIds.add(item.id);
  }

  // 3. Place remaining auto-flow cards densely in reading order; unpinned subtopics of unpinned parents
  // follow immediately after their parent so they cluster naturally side-by-side.
  const clusterCursorByParent = new Map<string, { row: number; col: number }>();
  for (const item of items) {
    if (placedIds.has(item.id)) continue;
    const span = spanOf(item);
    if (item.clusterParentId && rects[item.clusterParentId]) {
      const parentRect = rects[item.clusterParentId]!;
      const cursor = clusterCursorByParent.get(item.clusterParentId) ?? {
        row: parentRect.row,
        col: parentRect.col + parentRect.colSpan,
      };
      const slot = occupancy.findFirstFit(span, item.rowSpan, cursor.row, cursor.col);
      commit(item, slot.col, slot.row, span);
      clusterCursorByParent.set(item.clusterParentId, { row: slot.row, col: slot.col + span });
      placedIds.add(item.id);
      continue;
    }
    const slot = occupancy.findFirstFit(span, item.rowSpan, 0, 0);
    commit(item, slot.col, slot.row, span);
    placedIds.add(item.id);
  }

  let maxRowEnd = 0;
  for (const rect of Object.values(rects)) {
    const end = rect.row + rect.rowSpan;
    if (end > maxRowEnd) maxRowEnd = end;
  }
  const totalHeight = maxRowEnd > 0 ? maxRowEnd * rowUnit + (maxRowEnd - 1) * gap : 0;

  return {
    cols,
    rows: maxRowEnd,
    colWidth,
    rowUnit,
    gap,
    totalHeight,
    rects,
  };
}

export interface GridResizeSnapResult {
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
  col: number;
  width: number;
  height: number;
  snappedWidth: boolean;
  snappedHeight: boolean;
}

/**
 * Resolves discrete column and row spans during interactive resize with hysteresis deadbands
 * so cards switch cleanly between discrete cells without edge flicker.
 */
export function resolveGridResizeSnap(params: {
  rawWidth: number;
  rawHeight: number;
  originCol: number;
  originSpan: TopicCardColSpan;
  currentColSpan: TopicCardColSpan;
  currentRowSpan: TopicCardRowSpan;
  cols: number;
  colWidth: number;
  resizesWidth: boolean;
  resizesHeight: boolean;
  fromLeft: boolean;
  canResizeHorizontal: boolean;
  gap?: number;
  rowUnit?: number;
}): GridResizeSnapResult {
  const gap = params.gap ?? CARD_GRID_GAP;
  const rowUnit = params.rowUnit ?? CARD_ROW_UNIT;
  const canWide = params.cols >= 2 && params.canResizeHorizontal;

  let colSpan: TopicCardColSpan = params.currentColSpan;
  let col = params.originCol;
  let snappedWidth = false;

  if (params.resizesWidth && canWide) {
    const w1 = cardWidthForCols(1, params.colWidth, gap);
    const w2 = cardWidthForCols(2, params.colWidth, gap);
    const midW = (w1 + w2) / 2;
    const widthDeadband = 18;
    const nextSpan: TopicCardColSpan =
      params.currentColSpan === 1
        ? params.rawWidth > midW + widthDeadband
          ? 2
          : 1
        : params.rawWidth < midW - widthDeadband
          ? 1
          : 2;

    if (params.fromLeft) {
      const rightEdgeCol = params.originCol + params.originSpan;
      const candidateCol = rightEdgeCol - nextSpan;
      if (candidateCol >= 0) {
        colSpan = nextSpan;
        col = candidateCol;
        snappedWidth = true;
      } else {
        colSpan = 1;
        col = rightEdgeCol - 1;
      }
    } else {
      const maxSpanAtCol = params.originCol + 2 <= params.cols ? 2 : 1;
      colSpan = nextSpan === 2 && maxSpanAtCol === 2 ? 2 : 1;
      col = params.originCol;
      snappedWidth = true;
    }
  } else {
    colSpan = params.originSpan;
    col = params.originCol;
  }

  let rowSpan: TopicCardRowSpan = params.currentRowSpan;
  let snappedHeight = false;
  if (params.resizesHeight) {
    const h1 = cardHeightForRows(1, rowUnit, gap);
    const h2 = cardHeightForRows(2, rowUnit, gap);
    const h3 = cardHeightForRows(3, rowUnit, gap);
    const mid12 = (h1 + h2) / 2;
    const mid23 = (h2 + h3) / 2;
    const deadband = 18;

    if (params.currentRowSpan === 1) {
      if (params.rawHeight > mid23 + deadband) rowSpan = 3;
      else if (params.rawHeight > mid12 + deadband) rowSpan = 2;
      else rowSpan = 1;
    } else if (params.currentRowSpan === 2) {
      if (params.rawHeight < mid12 - deadband) rowSpan = 1;
      else if (params.rawHeight > mid23 + deadband) rowSpan = 3;
      else rowSpan = 2;
    } else {
      if (params.rawHeight < mid12 - deadband) rowSpan = 1;
      else if (params.rawHeight < mid23 - deadband) rowSpan = 2;
      else rowSpan = 3;
    }
    snappedHeight = true;
  }

  return {
    colSpan,
    rowSpan,
    col,
    width: cardWidthForCols(colSpan, params.colWidth, gap),
    height: cardHeightForRows(rowSpan, rowUnit, gap),
    snappedWidth,
    snappedHeight,
  };
}

/**
 * Tracks the pointer 1:1 within valid discrete grid bounds and applies soft asymptotic
 * rubber-band resistance only when pulled beyond the minimum or maximum span.
 */
export function clampResizeDimension(raw: number, min: number, max: number, overscroll = 18): number {
  if (raw < min) {
    const under = min - raw;
    return min - (under * overscroll) / (under + overscroll * 2.5);
  }
  if (raw > max) {
    const over = raw - max;
    return max + (over * overscroll) / (over + overscroll * 2.5);
  }
  return raw;
}

function snapIndexWithHysteresis(
  raw: number,
  current: number | undefined,
  max: number,
  deadband = 0.08,
): number {
  const clampedMax = Math.max(0, max);
  if (current === undefined) {
    return Math.min(clampedMax, Math.max(0, Math.round(raw)));
  }
  const clampedCurrent = Math.min(clampedMax, Math.max(0, current));
  if (raw > clampedCurrent + 0.5 + deadband || raw < clampedCurrent - 0.5 - deadband) {
    return Math.min(clampedMax, Math.max(0, Math.round(raw)));
  }
  return clampedCurrent;
}

/**
 * Resolves a pointer drop position into a valid discrete grid cell coordinate, clamping
 * horizontally within the grid and vertically to avoid detached rows. When `currentSlot`
 * is provided, a subtle deadband around cell seams prevents sibling flicker.
 */
export function resolveGridDropSlot(params: {
  x: number;
  y: number;
  colSpan: TopicCardColSpan;
  cols: number;
  colWidth: number;
  maxRow: number;
  currentSlot?: PinnedCardSlot;
  deadband?: number;
  gap?: number;
  rowUnit?: number;
}): PinnedCardSlot {
  const gap = params.gap ?? CARD_GRID_GAP;
  const rowUnit = params.rowUnit ?? CARD_ROW_UNIT;
  const deadband = params.deadband ?? 0.08;
  const colStep = params.colWidth + gap;
  const rowStep = rowUnit + gap;
  const maxCol = Math.max(0, params.cols - params.colSpan);
  const col = colStep > 0 ? snapIndexWithHysteresis(params.x / colStep, params.currentSlot?.col, maxCol, deadband) : 0;
  const row =
    rowStep > 0 ? snapIndexWithHysteresis(params.y / rowStep, params.currentSlot?.row, params.maxRow, deadband) : 0;
  return { col, row };
}

/** Calm palette for parent-subtopic family accents (avoids terra so it never collides with running glow). */
const FAMILY_ACCENT_PALETTE = [
  "var(--jade)",
  "var(--sky)",
  "var(--plum)",
  "var(--brand-400)",
  "var(--amber)",
] as const;

/** Picks a stable, harmonious accent token for a parent topic and its expanded subtopic cluster. */
export function topicFamilyAccent(parentId: string): string {
  let hash = 0;
  for (let i = 0; i < parentId.length; i += 1) {
    hash = (hash * 31 + parentId.charCodeAt(i)) | 0;
  }
  return FAMILY_ACCENT_PALETTE[Math.abs(hash) % FAMILY_ACCENT_PALETTE.length]!;
}

/** Filters and orders root topics for the card grid: server-pinned first, then most recently updated. */
export function filterAndSortCardTopics(
  topics: readonly Topic[],
  filters: TopicFilters,
  query: string,
  currentUserId: string | null,
  projectName: (id: string) => string | undefined,
): Topic[] {
  const term = query.trim().toLowerCase();
  const filtered = topics.filter((topic) => {
    const archived = Boolean(topic.archived_at);
    if (filters.archivedOnly !== archived) return false;
    if (filters.mine) {
      const mine =
        topic.created_by === currentUserId ||
        topic.participants.some((item) => item.kind === "user" && item.id === currentUserId);
      if (!mine) return false;
    }
    if (filters.statuses.length > 0 && !filters.statuses.includes(topic.status)) return false;
    if (filters.visibility !== "any" && topic.visibility !== filters.visibility) return false;
    if (filters.runningOnly) {
      const selfRunning = (topic.running_agents?.length ?? 0) > 0;
      const subRunning = topic.subtopics.some((sub) => (sub.running_agents?.length ?? 0) > 0);
      if (!selfRunning && !subRunning) return false;
    }
    if (filters.pendingOnly && !(topic.pending_work > 0)) return false;
    if (filters.projectIds.length > 0 && !(topic.project_id && filters.projectIds.includes(topic.project_id))) return false;
    if (!term) return true;
    if (topic.title.toLowerCase().includes(term)) return true;
    if (topic.last_message?.excerpt?.toLowerCase().includes(term)) return true;
    if (topic.participants.some((item) => item.name?.toLowerCase().includes(term))) return true;
    if (topic.subtopics.some((sub) => sub.title.toLowerCase().includes(term))) return true;
    if (topic.project_id && projectName(topic.project_id)?.toLowerCase().includes(term)) return true;
    return false;
  });

  return filtered.sort((a, b) => {
    const pinDiff = Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at));
    if (pinDiff !== 0) return pinDiff;
    if (a.pinned_at && b.pinned_at) {
      const pTime = Date.parse(b.pinned_at) - Date.parse(a.pinned_at);
      if (pTime !== 0) return pTime;
    }
    return Date.parse(b.updated_at) - Date.parse(a.updated_at);
  });
}
