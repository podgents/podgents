import type { Topic } from "@/lib/conversation";
import type { TopicFilters } from "@/components/topics/TopicFilterMenu";

export type TopicLayoutMode = "split" | "cards";
export type TopicCardSpan = 1 | 2;

export interface TopicCardSize {
  colSpan: TopicCardSpan;
  height: number;
}

export type TopicCardPreset = "compact" | "standard" | "tall" | "wide" | "focus";

export const CARD_MIN_HEIGHT = 280;
export const CARD_MAX_HEIGHT = 760;
export const CARD_GRID_GAP = 16;
export const CARD_MIN_COL_WIDTH = 340;

export const CARD_PRESETS: Record<TopicCardPreset, TopicCardSize> = {
  compact: { colSpan: 1, height: 300 },
  standard: { colSpan: 1, height: 420 },
  tall: { colSpan: 1, height: 560 },
  wide: { colSpan: 2, height: 440 },
  focus: { colSpan: 2, height: 600 },
};

export interface MasonryItemInput {
  id: string;
  colSpan: TopicCardSpan;
  height: number;
}

export interface MasonryRect {
  x: number;
  y: number;
  width: number;
  height: number;
  colSpan: TopicCardSpan;
}

export interface MasonryLayoutResult {
  cols: number;
  colWidth: number;
  totalHeight: number;
  rects: Record<string, MasonryRect>;
}

const LAYOUT_KEY_PREFIX = "podgents.topicLayout.";
const CARD_SIZES_KEY_PREFIX = "podgents.topicCardSizes.";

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

/** Clamps custom card dimensions to valid column spans and pixel bounds. */
export function clampCardSize(size: Partial<TopicCardSize>): TopicCardSize {
  const rawHeight = typeof size.height === "number" && Number.isFinite(size.height) ? size.height : 420;
  const height = Math.min(CARD_MAX_HEIGHT, Math.max(CARD_MIN_HEIGHT, Math.round(rawHeight)));
  const colSpan: TopicCardSpan = size.colSpan === 2 ? 2 : 1;
  return { colSpan, height };
}

/** Restores custom card size overrides from local storage. */
export function readCardSizes(scope: string): Record<string, TopicCardSize> {
  try {
    const raw = window.localStorage.getItem(`${CARD_SIZES_KEY_PREFIX}${scope}`);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, Partial<TopicCardSize>>;
    if (!parsed || typeof parsed !== "object") return {};
    const normalized: Record<string, TopicCardSize> = {};
    for (const [id, entry] of Object.entries(parsed)) {
      if (entry && typeof entry === "object") {
        normalized[id] = clampCardSize(entry);
      }
    }
    return normalized;
  } catch {
    return {};
  }
}

/** Saves custom card size overrides to local storage. */
export function writeCardSizes(scope: string, sizes: Record<string, TopicCardSize>): void {
  try {
    if (Object.keys(sizes).length === 0) {
      window.localStorage.removeItem(`${CARD_SIZES_KEY_PREFIX}${scope}`);
      return;
    }
    window.localStorage.setItem(`${CARD_SIZES_KEY_PREFIX}${scope}`, JSON.stringify(sizes));
  } catch {
    // Ignore storage failures in private browsing.
  }
}

/** Picks an organic default card height based on topic activity so the waterfall varies naturally. */
export function defaultCardSize(topic: Topic): TopicCardSize {
  const isRunning = (topic.running_agents?.length ?? 0) > 0;
  if (isRunning || topic.pending_work > 0) {
    return { colSpan: 1, height: 470 };
  }
  if ((topic.subtopic_progress?.total ?? 0) > 0 && topic.last_message) {
    return { colSpan: 1, height: 430 };
  }
  if (topic.last_message) {
    return { colSpan: 1, height: 375 };
  }
  return { colSpan: 1, height: 310 };
}

/** Matches a preset name if the given dimensions sit close to one of the standard presets. */
export function matchingCardPreset(size: TopicCardSize): TopicCardPreset | null {
  for (const [preset, dim] of Object.entries(CARD_PRESETS) as Array<[TopicCardPreset, TopicCardSize]>) {
    if (dim.colSpan === size.colSpan && Math.abs(dim.height - size.height) <= 10) {
      return preset;
    }
  }
  return null;
}

/**
 * Packs variable-height, multi-column cards into an adaptive waterfall grid.
 * Each card lands in the earliest column window whose skyline height is lowest.
 */
export function packTopicMasonry(
  items: readonly MasonryItemInput[],
  containerWidth: number,
  gap = CARD_GRID_GAP,
  minColWidth = CARD_MIN_COL_WIDTH,
): MasonryLayoutResult {
  const effectiveWidth = containerWidth > 0 ? containerWidth : minColWidth;
  const cols = Math.max(1, Math.floor((effectiveWidth + gap) / (minColWidth + gap)));
  const colWidth = (effectiveWidth - gap * (cols - 1)) / cols;
  const colHeights = new Array<number>(cols).fill(0);
  const rects: Record<string, MasonryRect> = {};

  for (const item of items) {
    const span: TopicCardSpan = cols >= 2 && item.colSpan === 2 ? 2 : 1;
    let bestCol = 0;
    let bestY = Number.POSITIVE_INFINITY;

    for (let c = 0; c <= cols - span; c += 1) {
      let peak = 0;
      for (let offset = 0; offset < span; offset += 1) {
        if (colHeights[c + offset]! > peak) {
          peak = colHeights[c + offset]!;
        }
      }
      if (peak < bestY) {
        bestY = peak;
        bestCol = c;
      }
    }

    const x = bestCol * (colWidth + gap);
    const width = span * colWidth + (span - 1) * gap;
    const height = Math.min(CARD_MAX_HEIGHT, Math.max(CARD_MIN_HEIGHT, item.height));
    rects[item.id] = { x, y: bestY, width, height, colSpan: span };

    const nextBottom = bestY + height + gap;
    for (let offset = 0; offset < span; offset += 1) {
      colHeights[bestCol + offset] = nextBottom;
    }
  }

  const maxPeak = colHeights.length > 0 ? Math.max(...colHeights) : 0;
  const totalHeight = Math.max(0, maxPeak - (items.length > 0 ? gap : 0));
  return { cols, colWidth, totalHeight, rects };
}

/** Filters and orders topics for the card wall: pinned first, then most recently updated. */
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
    if (filters.runningOnly && (topic.running_agents?.length ?? 0) === 0) return false;
    if (filters.pendingOnly && !(topic.pending_work > 0)) return false;
    if (filters.projectIds.length > 0 && !(topic.project_id && filters.projectIds.includes(topic.project_id))) return false;
    if (!term) return true;
    if (topic.title.toLowerCase().includes(term)) return true;
    if (topic.last_message?.excerpt?.toLowerCase().includes(term)) return true;
    if (topic.participants.some((item) => item.name?.toLowerCase().includes(term))) return true;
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
