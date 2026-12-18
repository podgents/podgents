import type { Topic, TopicStatus } from "@/lib/conversation";
import type { TopicFilters } from "@/components/topics/TopicFilterMenu";
import { readJson, readStorage, removeStorage, writeJson, writeStorage } from "./storage";

export type TopicLayoutMode = "split" | "cards";
export type TopicCardColSpan = 1 | 2;
export type TopicCardRowSpan = 1 | 2 | 3;
export interface TopicCardSize { colSpan: TopicCardColSpan; rowSpan: TopicCardRowSpan }
export interface PinnedCardSlot { col: number; row: number }
export interface TopicGridPreferences { sizes: Record<string, TopicCardSize>; pinned: Record<string, PinnedCardSlot> }
export interface GridItemInput { id: string; colSpan: TopicCardColSpan; rowSpan: TopicCardRowSpan; pinned?: PinnedCardSlot; clusterParentId?: string }
export interface GridRect { col: number; row: number; colSpan: TopicCardColSpan; rowSpan: TopicCardRowSpan; x: number; y: number; width: number; height: number; pinned: boolean }
export interface GridLayoutResult { cols: number; rows: number; colWidth: number; rowUnit: number; gap: number; totalHeight: number; rects: Record<string, GridRect> }
export interface GridPackOptions { gap?: number; minColWidth?: number; rowUnit?: number; maxCols?: number; priorityId?: string | null }
export interface GridResizeSnapResult { colSpan: TopicCardColSpan; rowSpan: TopicCardRowSpan; col: number; width: number; height: number; snappedWidth: boolean; snappedHeight: boolean }

export const CARD_GRID_GAP = 16, CARD_MIN_COL_WIDTH = 340, CARD_MAX_COLS = 4, CARD_ROW_UNIT = 220;
export const CARD_ROW_SPANS: readonly TopicCardRowSpan[] = [1, 2, 3];
export const CARD_COL_SPANS: readonly TopicCardColSpan[] = [1, 2];
const LAYOUT_PREFIX = "podgents.topicLayout.", PREFS_PREFIX = "podgents.topicCardGrid.v2.";
const ACCENTS = ["var(--jade)", "var(--sky)", "var(--plum)", "var(--brand-400)", "var(--amber)"] as const;

export const isTerminalTopicStatus = (s: TopicStatus) => s === "done" || s === "cancelled";
export const cardHeightForRows = (rs: TopicCardRowSpan, rowUnit = CARD_ROW_UNIT, gap = CARD_GRID_GAP) => rs * rowUnit + (rs - 1) * gap;
export const cardWidthForCols = (cs: TopicCardColSpan, colWidth: number, gap = CARD_GRID_GAP) => cs * colWidth + (cs - 1) * gap;
export const defaultCardSize = (t: Pick<Topic, "status">): TopicCardSize => ({ colSpan: 1, rowSpan: isTerminalTopicStatus(t.status) ? 1 : 2 });
export function clampCardSize(s: Partial<TopicCardSize>): TopicCardSize {
  const r = typeof s.rowSpan === "number" && Number.isFinite(s.rowSpan) ? Math.round(s.rowSpan) : 2;
  return { colSpan: s.colSpan === 2 ? 2 : 1, rowSpan: r <= 1 ? 1 : r >= 3 ? 3 : 2 };
}
export const readTopicLayout = (scope: string): TopicLayoutMode => (readStorage(LAYOUT_PREFIX + scope) === "split" ? "split" : "cards");
export const writeTopicLayout = (scope: string, mode: TopicLayoutMode) => writeStorage(LAYOUT_PREFIX + scope, mode);

export function readGridPreferences(scope: string): TopicGridPreferences {
  const raw = readJson<Partial<TopicGridPreferences>>(PREFS_PREFIX + scope);
  const sizes: Record<string, TopicCardSize> = {}, pinned: Record<string, PinnedCardSlot> = {};
  if (!raw || typeof raw !== "object") return { sizes, pinned };
  for (const [id, v] of Object.entries(raw.sizes ?? {})) if (v && typeof v === "object") sizes[id] = clampCardSize(v);
  for (const [id, s] of Object.entries(raw.pinned ?? {})) {
    if (s && typeof s === "object" && Number.isFinite(s.col) && Number.isFinite(s.row)) {
      pinned[id] = { col: Math.max(0, Math.round(s.col)), row: Math.max(0, Math.round(s.row)) };
    }
  }
  return { sizes, pinned };
}
export function writeGridPreferences(scope: string, prefs: TopicGridPreferences): void {
  const key = PREFS_PREFIX + scope;
  if (!Object.keys(prefs.sizes).length && !Object.keys(prefs.pinned).length) removeStorage(key); else writeJson(key, prefs);
}

export function computeGridMetrics(containerWidth: number, gap = CARD_GRID_GAP, minColWidth = CARD_MIN_COL_WIDTH, maxCols = CARD_MAX_COLS) {
  const w = containerWidth > 0 ? containerWidth : minColWidth;
  const cols = Math.min(maxCols, Math.max(1, Math.floor((w + gap) / (minColWidth + gap))));
  return { cols, colWidth: (w - gap * (cols - 1)) / cols };
}

export function packTopicGrid(items: readonly GridItemInput[], containerWidth: number, opts: GridPackOptions = {}): GridLayoutResult {
  const { gap = CARD_GRID_GAP, minColWidth = CARD_MIN_COL_WIDTH, rowUnit = CARD_ROW_UNIT, maxCols = CARD_MAX_COLS, priorityId = null } = opts;
  const { cols, colWidth } = computeGridMetrics(containerWidth, gap, minColWidth, maxCols);
  const grid: boolean[][] = [], rects: Record<string, GridRect> = {};
  let maxRowEnd = 0;

  const canPlace = (col: number, row: number, cs: number, rs: number) => {
    if (col < 0 || row < 0 || col + cs > cols) return false;
    for (let r = row; r < row + rs; r++) for (let c = col; c < col + cs; c++) if (grid[r]?.[c]) return false;
    return true;
  };
  const findFit = (cs: number, rs: number, startRow = 0, startCol = 0): PinnedCardSlot => {
    const minR = Math.max(0, startRow), maxC = Math.max(0, cols - cs);
    for (let row = minR; ; row++) {
      for (let col = row === minR ? Math.min(Math.max(0, startCol), maxC + 1) : 0; col <= maxC; col++) {
        if (canPlace(col, row, cs, rs)) return { col, row };
      }
    }
  };
  const spanOf = (it: GridItemInput): TopicCardColSpan => (cols >= 2 && it.colSpan === 2 ? 2 : 1);
  const commit = (it: GridItemInput, col: number, row: number, colSpan: TopicCardColSpan) => {
    while (grid.length < row + it.rowSpan) grid.push(new Array<boolean>(cols).fill(false));
    for (let r = row; r < row + it.rowSpan; r++) for (let c = col; c < col + colSpan; c++) grid[r]![c] = true;
    maxRowEnd = Math.max(maxRowEnd, row + it.rowSpan);
    rects[it.id] = {
      col, row, colSpan, rowSpan: it.rowSpan, pinned: Boolean(it.pinned),
      x: col * (colWidth + gap), y: row * (rowUnit + gap),
      width: cardWidthForCols(colSpan, colWidth, gap), height: cardHeightForRows(it.rowSpan, rowUnit, gap),
    };
  };

  const idx = new Map(items.map((it, i) => [it.id, i]));
  const pinned = items.filter((it) => it.pinned).sort((a, b) =>
    (priorityId && a.id === priorityId ? -1 : priorityId && b.id === priorityId ? 1 : 0) ||
    (a.pinned!.row - b.pinned!.row) || (a.pinned!.col - b.pinned!.col) || ((idx.get(a.id) ?? 0) - (idx.get(b.id) ?? 0)),
  );
  const pinnedIds = new Set(pinned.map((it) => it.id));

  for (const it of pinned) {
    const span = spanOf(it), col = Math.min(Math.max(0, it.pinned!.col), Math.max(0, cols - span));
    let row = Math.max(0, it.pinned!.row);
    while (!canPlace(col, row, span, it.rowSpan)) row++;
    commit(it, col, row, span);
  }
  for (const it of items) {
    const p = !rects[it.id] && it.clusterParentId && pinnedIds.has(it.clusterParentId) ? rects[it.clusterParentId] : undefined;
    if (p) { const span = spanOf(it), s = findFit(span, it.rowSpan, p.row, p.col + p.colSpan); commit(it, s.col, s.row, span); }
  }
  const cursors = new Map<string, PinnedCardSlot>();
  for (const it of items) {
    if (rects[it.id]) continue;
    const span = spanOf(it), p = it.clusterParentId ? rects[it.clusterParentId] : undefined;
    const start = p ? (cursors.get(it.clusterParentId!) ?? { row: p.row, col: p.col + p.colSpan }) : { row: 0, col: 0 };
    const s = findFit(span, it.rowSpan, start.row, start.col);
    commit(it, s.col, s.row, span);
    if (p && it.clusterParentId) cursors.set(it.clusterParentId, { row: s.row, col: s.col + span });
  }
  return { cols, rows: maxRowEnd, colWidth, rowUnit, gap, totalHeight: maxRowEnd ? maxRowEnd * rowUnit + (maxRowEnd - 1) * gap : 0, rects };
}

export function resolveGridResizeSnap(p: {
  rawWidth: number; rawHeight: number; originCol: number; originSpan: TopicCardColSpan;
  currentColSpan: TopicCardColSpan; currentRowSpan: TopicCardRowSpan; cols: number; colWidth: number;
  resizesWidth: boolean; resizesHeight: boolean; fromLeft: boolean; canResizeHorizontal: boolean; gap?: number; rowUnit?: number;
}): GridResizeSnapResult {
  const { gap = CARD_GRID_GAP, rowUnit = CARD_ROW_UNIT } = p, db = 18;
  let colSpan: TopicCardColSpan = p.originSpan, col = p.originCol, snappedWidth = false;
  if (p.resizesWidth && p.cols >= 2 && p.canResizeHorizontal) {
    const midW = (cardWidthForCols(1, p.colWidth, gap) + cardWidthForCols(2, p.colWidth, gap)) / 2;
    const next: TopicCardColSpan = p.currentColSpan === 1 ? (p.rawWidth > midW + db ? 2 : 1) : (p.rawWidth < midW - db ? 1 : 2);
    if (p.fromLeft) {
      const right = p.originCol + p.originSpan;
      if (right - next >= 0) { colSpan = next; col = right - next; snappedWidth = true; } else { colSpan = 1; col = right - 1; }
    } else { colSpan = next === 2 && p.originCol + 2 <= p.cols ? 2 : 1; snappedWidth = true; }
  }
  let rowSpan: TopicCardRowSpan = p.currentRowSpan;
  if (p.resizesHeight) {
    const m12 = (cardHeightForRows(1, rowUnit, gap) + cardHeightForRows(2, rowUnit, gap)) / 2;
    const m23 = (cardHeightForRows(2, rowUnit, gap) + cardHeightForRows(3, rowUnit, gap)) / 2;
    rowSpan = p.currentRowSpan === 1 ? (p.rawHeight > m23 + db ? 3 : p.rawHeight > m12 + db ? 2 : 1)
      : p.currentRowSpan === 2 ? (p.rawHeight < m12 - db ? 1 : p.rawHeight > m23 + db ? 3 : 2)
      : (p.rawHeight < m12 - db ? 1 : p.rawHeight < m23 - db ? 2 : 3);
  }
  return { colSpan, rowSpan, col, width: cardWidthForCols(colSpan, p.colWidth, gap), height: cardHeightForRows(rowSpan, rowUnit, gap), snappedWidth, snappedHeight: p.resizesHeight };
}

export const clampResizeDimension = (raw: number, min: number, max: number, overscroll = 18) => {
  const pull = (d: number) => (d * overscroll) / (d + overscroll * 2.5);
  return raw < min ? min - pull(min - raw) : raw > max ? max + pull(raw - max) : raw;
};
const snapIdx = (raw: number, cur: number | undefined, max: number, db: number) => {
  const clamp = (v: number) => Math.min(Math.max(0, max), Math.max(0, v));
  if (cur === undefined) return clamp(Math.round(raw));
  const c = clamp(cur);
  return Math.abs(raw - c) > 0.5 + db ? clamp(Math.round(raw)) : c;
};
export function resolveGridDropSlot(p: {
  x: number; y: number; colSpan: TopicCardColSpan; cols: number; colWidth: number; maxRow: number;
  currentSlot?: PinnedCardSlot; deadband?: number; gap?: number; rowUnit?: number;
}): PinnedCardSlot {
  const { gap = CARD_GRID_GAP, rowUnit = CARD_ROW_UNIT, deadband = 0.08 } = p, [cs, rs] = [p.colWidth + gap, rowUnit + gap];
  return { col: cs > 0 ? snapIdx(p.x / cs, p.currentSlot?.col, p.cols - p.colSpan, deadband) : 0, row: rs > 0 ? snapIdx(p.y / rs, p.currentSlot?.row, p.maxRow, deadband) : 0 };
}
export function topicFamilyAccent(parentId: string): string {
  let h = 0;
  for (let i = 0; i < parentId.length; i++) h = (h * 31 + parentId.charCodeAt(i)) | 0;
  return ACCENTS[Math.abs(h) % ACCENTS.length]!;
}
export function filterAndSortCardTopics(topics: readonly Topic[], f: TopicFilters, query: string, uid: string | null, projectName: (id: string) => string | undefined): Topic[] {
  const term = query.trim().toLowerCase(), has = (v?: string) => Boolean(v?.toLowerCase().includes(term));
  return topics.filter((t) =>
    f.archivedOnly === Boolean(t.archived_at) && (!f.mine || t.created_by === uid || t.participants.some((p) => p.kind === "user" && p.id === uid)) &&
    (!f.statuses.length || f.statuses.includes(t.status)) && (f.visibility === "any" || t.visibility === f.visibility) &&
    (!f.runningOnly || Boolean(t.running_agents?.length || t.subtopics.some((s) => s.running_agents?.length))) && (!f.pendingOnly || t.pending_work > 0) &&
    (!f.projectIds.length || Boolean(t.project_id && f.projectIds.includes(t.project_id))) &&
    (!term || has(t.title) || has(t.last_message?.excerpt) || t.participants.some((p) => has(p.name)) || t.subtopics.some((s) => has(s.title)) || Boolean(t.project_id && has(projectName(t.project_id)))),
  ).sort((a, b) => (Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at))) || (a.pinned_at && b.pinned_at ? Date.parse(b.pinned_at) - Date.parse(a.pinned_at) : 0) || (Date.parse(b.updated_at) - Date.parse(a.updated_at)));
}
