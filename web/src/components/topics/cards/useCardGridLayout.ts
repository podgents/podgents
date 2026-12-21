import { useCallback, useEffect, useMemo, useRef, type MutableRefObject } from "react";

import {
  CARD_GRID_GAP,
  CARD_MIN_COL_WIDTH,
  CARD_ROW_UNIT,
  clampCardSize,
  defaultCardSize,
  packTopicGrid,
  writeGridPreferences,
  type GridItemInput,
  type GridLayoutResult,
  type GridRect,
  type PinnedCardSlot,
  type TopicCardColSpan,
  type TopicCardRowSpan,
  type TopicCardSize,
  type TopicGridPreferences,
} from "@/lib/topicLayout";
import {
  escapeAttrValue,
  type ActiveDragState,
  type ActiveResizeState,
  type CardDeckEntry,
} from "./cardsGridTypes";

export interface UseCardGridLayoutParams {
  sizeScope: string;
  canvasWidth: number;
  visibleDeckItems: CardDeckEntry[];
  gridPrefs: TopicGridPreferences;
  setGridPrefs: React.Dispatch<React.SetStateAction<TopicGridPreferences>>;
  gridNodeRef: MutableRefObject<HTMLDivElement | null>;
  ghostRef: MutableRefObject<HTMLDivElement | null>;
  activeDragRef: MutableRefObject<ActiveDragState | null>;
  activeResizeRef: MutableRefObject<ActiveResizeState | null>;
}

/** Manages discrete bento grid packing, stabilized rect identities, live DOM reflow, and card layout preferences. */
export function useCardGridLayout({
  sizeScope,
  canvasWidth,
  visibleDeckItems,
  gridPrefs,
  setGridPrefs,
  gridNodeRef,
  ghostRef,
  activeDragRef,
  activeResizeRef,
}: UseCardGridLayoutParams) {
  const prevRectsRef = useRef<Record<string, GridRect>>({});
  const hoveredFamilyRef = useRef<string | null>(null);
  const settlingTimersRef = useRef<Map<HTMLElement, number>>(new Map());

  useEffect(() => {
    return () => {
      for (const timerId of settlingTimersRef.current.values()) {
        window.clearTimeout(timerId);
      }
      settlingTimersRef.current.clear();
    };
  }, []);

  const commitGridPrefs = useCallback(
    (updater: (current: TopicGridPreferences) => TopicGridPreferences) => {
      setGridPrefs((current) => {
        const next = updater(current);
        writeGridPreferences(sizeScope, next);
        return next;
      });
    },
    [sizeScope, setGridPrefs],
  );

  // Enables smooth size and position settling transitions briefly on a single tile without React re-renders.
  const markTileSettling = useCallback((tileEl: HTMLElement | null) => {
    if (!tileEl) return;
    const timers = settlingTimersRef.current;
    const existing = timers.get(tileEl);
    if (existing !== undefined) window.clearTimeout(existing);
    tileEl.dataset.settling = "true";
    const timerId = window.setTimeout(() => {
      timers.delete(tileEl);
      delete tileEl.dataset.settling;
    }, 280);
    timers.set(tileEl, timerId);
  }, []);

  // Highlights an expanded parent-subtopic cluster via DOM attributes to avoid hover re-renders.
  const handleFamilyHover = useCallback(
    (familyId: string | null) => {
      if (activeDragRef.current?.activated || activeResizeRef.current) return;
      const prev = hoveredFamilyRef.current;
      if (prev === familyId) return;
      const gridEl = gridNodeRef.current;
      if (gridEl && prev) {
        gridEl.querySelectorAll<HTMLElement>(`[data-family-root="${escapeAttrValue(prev)}"]`).forEach((el) => {
          delete el.dataset.familyActive;
        });
      }
      hoveredFamilyRef.current = familyId;
      if (gridEl && familyId) {
        gridEl.querySelectorAll<HTMLElement>(`[data-family-root="${escapeAttrValue(familyId)}"]`).forEach((el) => {
          el.dataset.familyActive = "true";
        });
      }
    },
    [activeDragRef, activeResizeRef, gridNodeRef],
  );

  const gridItems = useMemo<GridItemInput[]>(
    () =>
      visibleDeckItems.map(({ topic, clusterParentId }) => {
        const size = gridPrefs.sizes[topic.id] ?? defaultCardSize(topic);
        const pinned = gridPrefs.pinned[topic.id];
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      }),
    [visibleDeckItems, gridPrefs.sizes, gridPrefs.pinned],
  );

  // Preserve rect object identity for unchanged cards so React.memo skips stationary tiles.
  const gridLayout = useMemo(() => {
    const next = packTopicGrid(gridItems, canvasWidth, {
      gap: CARD_GRID_GAP,
      minColWidth: CARD_MIN_COL_WIDTH,
      rowUnit: CARD_ROW_UNIT,
    });
    const prevRects = prevRectsRef.current;
    const stabilized: Record<string, GridRect> = {};
    for (const [id, rect] of Object.entries(next.rects)) {
      const prev = prevRects[id];
      if (
        prev &&
        prev.col === rect.col &&
        prev.row === rect.row &&
        prev.colSpan === rect.colSpan &&
        prev.rowSpan === rect.rowSpan &&
        prev.x === rect.x &&
        prev.y === rect.y &&
        prev.width === rect.width &&
        prev.height === rect.height &&
        prev.pinned === rect.pinned
      ) {
        stabilized[id] = prev;
      } else {
        stabilized[id] = rect;
      }
    }
    prevRectsRef.current = stabilized;
    return { ...next, rects: stabilized };
  }, [gridItems, canvasWidth]);

  const gridLayoutRef = useRef(gridLayout);
  gridLayoutRef.current = gridLayout;
  const gridPrefsRef = useRef(gridPrefs);
  gridPrefsRef.current = gridPrefs;
  const visibleDeckRef = useRef(visibleDeckItems);
  visibleDeckRef.current = visibleDeckItems;
  const canvasWidthRef = useRef(canvasWidth);
  canvasWidthRef.current = canvasWidth;

  // Persists displaced pinned card positions after a drop or resize while protecting narrow-screen columns.
  const syncDisplacedPins = useCallback(
    (
      basePrefs: TopicGridPreferences,
      activeId: string,
      nextActivePin?: PinnedCardSlot,
      nextActiveSize?: TopicCardSize,
    ): TopicGridPreferences => {
      const nextSizes = nextActiveSize ? { ...basePrefs.sizes, [activeId]: nextActiveSize } : { ...basePrefs.sizes };
      const nextPinned = { ...basePrefs.pinned };
      if (nextActivePin) nextPinned[activeId] = nextActivePin;

      const items: GridItemInput[] = visibleDeckRef.current.map(({ topic, clusterParentId }) => {
        const size = nextSizes[topic.id] ?? defaultCardSize(topic);
        const pinned = nextPinned[topic.id];
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      });

      const resolved = packTopicGrid(items, canvasWidthRef.current, {
        gap: CARD_GRID_GAP,
        minColWidth: CARD_MIN_COL_WIDTH,
        rowUnit: CARD_ROW_UNIT,
        priorityId: activeId,
      });

      for (const [id, saved] of Object.entries(nextPinned)) {
        const rect = resolved.rects[id];
        if (!rect) continue;
        if (saved.col <= resolved.cols - rect.colSpan) {
          nextPinned[id] = { col: rect.col, row: rect.row };
        }
      }

      return { sizes: nextSizes, pinned: nextPinned };
    },
    [],
  );

  const updateCardSize = useCallback(
    (topicId: string, next: TopicCardSize) => {
      const clamped = clampCardSize(next);
      const tileEl = gridNodeRef.current?.querySelector<HTMLElement>(
        `[data-topic-tile="${escapeAttrValue(topicId)}"]`,
      );
      markTileSettling(tileEl ?? null);
      commitGridPrefs((current) => syncDisplacedPins(current, topicId, undefined, clamped));
    },
    [gridNodeRef, markTileSettling, commitGridPrefs, syncDisplacedPins],
  );

  const resetCardSize = useCallback(
    (topicId: string) => {
      const tileEl = gridNodeRef.current?.querySelector<HTMLElement>(
        `[data-topic-tile="${escapeAttrValue(topicId)}"]`,
      );
      markTileSettling(tileEl ?? null);
      commitGridPrefs((current) => {
        if (!(topicId in current.sizes)) return current;
        const { [topicId]: _removed, ...restSizes } = current.sizes;
        return { ...current, sizes: restSizes };
      });
    },
    [gridNodeRef, markTileSettling, commitGridPrefs],
  );

  const unpinCardPosition = useCallback(
    (topicId: string) => {
      commitGridPrefs((current) => {
        if (!(topicId in current.pinned)) return current;
        const { [topicId]: _removed, ...restPinned } = current.pinned;
        return { ...current, pinned: restPinned };
      });
    },
    [commitGridPrefs],
  );

  const resetLayout = useCallback(() => {
    commitGridPrefs(() => ({ sizes: {}, pinned: {} }));
  }, [commitGridPrefs]);

  // Computes live preview reflow in-memory and moves displaced sibling tiles directly on the DOM.
  const runLiveReflow = useCallback(
    (
      activeId: string,
      mode: "drag" | "resize",
      override: {
        col: number;
        row: number;
        colSpan: TopicCardColSpan;
        rowSpan: TopicCardRowSpan;
      },
      tileMap: Map<string, HTMLElement>,
      liveRects: Record<string, GridRect>,
    ): GridLayoutResult => {
      const prefs = gridPrefsRef.current;
      const items: GridItemInput[] = visibleDeckRef.current.map(({ topic, clusterParentId }) => {
        const baseSize = prefs.sizes[topic.id] ?? defaultCardSize(topic);
        const size =
          topic.id === activeId ? { colSpan: override.colSpan, rowSpan: override.rowSpan } : baseSize;
        let pinned: PinnedCardSlot | undefined = prefs.pinned[topic.id];
        if (topic.id === activeId) {
          if (mode === "drag" || pinned) {
            pinned = { col: override.col, row: override.row };
          }
        }
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      });

      const priorityId = mode === "drag" ? activeId : prefs.pinned[activeId] ? activeId : null;
      const preview = packTopicGrid(items, canvasWidthRef.current, {
        gap: CARD_GRID_GAP,
        minColWidth: CARD_MIN_COL_WIDTH,
        rowUnit: CARD_ROW_UNIT,
        priorityId,
      });

      for (const [id, rect] of Object.entries(preview.rects)) {
        if (id === activeId) continue;
        const prev = liveRects[id];
        if (!prev || prev.x !== rect.x || prev.y !== rect.y) {
          const el = tileMap.get(id);
          if (el) {
            el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
          }
        }
        liveRects[id] = rect;
      }
      if (preview.rects[activeId]) {
        liveRects[activeId] = preview.rects[activeId]!;
      }

      const targetRect = preview.rects[activeId];
      const ghostEl = ghostRef.current;
      if (ghostEl && targetRect) {
        ghostEl.style.transform = `translate3d(${targetRect.x}px, ${targetRect.y}px, 0)`;
        ghostEl.style.width = `${targetRect.width}px`;
        ghostEl.style.height = `${targetRect.height}px`;
      }

      const gridEl = gridNodeRef.current;
      if (gridEl) {
        const minRows = Math.max(preview.rows + 2, 4);
        const nextH = Math.max(
          preview.totalHeight,
          minRows * CARD_ROW_UNIT + (minRows - 1) * CARD_GRID_GAP,
        );
        gridEl.style.height = `${nextH}px`;
      }

      return preview;
    },
    [ghostRef, gridNodeRef],
  );

  // Restores all displaced sibling tiles and grid height to the committed layout after cancellation.
  const restoreCommittedSiblings = useCallback(
    (activeId: string, tileMap: Map<string, HTMLElement>) => {
      const committed = gridLayoutRef.current;
      for (const [id, el] of tileMap.entries()) {
        if (id === activeId) continue;
        const rect = committed.rects[id];
        if (rect) {
          el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
        }
      }
      if (gridNodeRef.current) {
        gridNodeRef.current.style.height = `${committed.totalHeight}px`;
      }
    },
    [gridNodeRef],
  );

  const hasCustomLayout =
    Object.keys(gridPrefs.sizes).length > 0 || Object.keys(gridPrefs.pinned).length > 0;

  return {
    gridLayout,
    gridLayoutRef,
    gridPrefsRef,
    canSpanWide: gridLayout.cols >= 2,
    hasCustomLayout,
    commitGridPrefs,
    syncDisplacedPins,
    markTileSettling,
    handleFamilyHover,
    updateCardSize,
    resetCardSize,
    unpinCardPosition,
    resetLayout,
    runLiveReflow,
    restoreCommittedSiblings,
  };
}
