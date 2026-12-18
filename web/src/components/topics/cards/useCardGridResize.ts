import { useCallback, useRef, type MutableRefObject, type PointerEvent as ReactPointerEvent } from "react";

import type { CardResizeEdge } from "@/components/topics/TopicCard";
import { useI18n } from "@/lib/i18n";
import {
  CARD_GRID_GAP,
  CARD_ROW_UNIT,
  cardHeightForRows,
  cardWidthForCols,
  clampResizeDimension,
  resolveGridResizeSnap,
  type GridLayoutResult,
  type GridRect,
  type PinnedCardSlot,
  type TopicCardColSpan,
  type TopicCardRowSpan,
  type TopicCardSize,
  type TopicGridPreferences,
} from "@/lib/topicLayout";
import {
  cardEdgeResizeCapabilities,
  collectTileElements,
  type ActiveDragState,
  type ActiveInteractionSession,
  type ActiveResizeState,
} from "./cardsGridTypes";

export interface UseCardGridResizeParams {
  gridNodeRef: MutableRefObject<HTMLDivElement | null>;
  hudRef: MutableRefObject<HTMLDivElement | null>;
  lastHudTextRef: MutableRefObject<string>;
  gridLayoutRef: MutableRefObject<GridLayoutResult>;
  gridPrefsRef: MutableRefObject<TopicGridPreferences>;
  activeDragRef: MutableRefObject<ActiveDragState | null>;
  activeResizeRef: MutableRefObject<ActiveResizeState | null>;
  cancelInteractionRef: MutableRefObject<(() => void) | null>;
  setActiveInteraction: (session: ActiveInteractionSession | null) => void;
  handleFamilyHover: (familyId: string | null) => void;
  markTileSettling: (tileEl: HTMLElement | null) => void;
  runLiveReflow: (
    activeId: string,
    mode: "drag" | "resize",
    override: { col: number; row: number; colSpan: TopicCardColSpan; rowSpan: TopicCardRowSpan },
    tileMap: Map<string, HTMLElement>,
    liveRects: Record<string, GridRect>,
  ) => GridLayoutResult;
  restoreCommittedSiblings: (activeId: string, tileMap: Map<string, HTMLElement>) => void;
  commitGridPrefs: (updater: (current: TopicGridPreferences) => TopicGridPreferences) => void;
  syncDisplacedPins: (
    basePrefs: TopicGridPreferences,
    activeId: string,
    nextActivePin?: PinnedCardSlot,
    nextActiveSize?: TopicCardSize,
  ) => TopicGridPreferences;
}

/** Direct-DOM 1:1 discrete grid resize handler with rAF coalescing and smooth release settle. */
export function useCardGridResize({
  gridNodeRef,
  hudRef,
  lastHudTextRef,
  gridLayoutRef,
  gridPrefsRef,
  activeDragRef,
  activeResizeRef,
  cancelInteractionRef,
  setActiveInteraction,
  handleFamilyHover,
  markTileSettling,
  runLiveReflow,
  restoreCommittedSiblings,
  commitGridPrefs,
  syncDisplacedPins,
}: UseCardGridResizeParams) {
  const { t } = useI18n();
  const resizeRafRef = useRef<number | null>(null);

  return useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => {
      if (event.button !== 0 || activeDragRef.current || activeResizeRef.current) return;
      const layout = gridLayoutRef.current;
      const rect = layout.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();

      handleFamilyHover(null);

      const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(rect, layout.cols, layout.cols >= 2);
      const resizesWidth = edge !== "bottom";
      const resizesHeight = edge !== "left" && edge !== "right";
      const fromLeft = edge === "left" || edge === "bottom-left";
      const canResizeHorizontal = fromLeft ? canResizeLeft : canResizeRight;
      const rightEdgeCol = rect.col + rect.colSpan;
      const canExpandWide = fromLeft
        ? canResizeHorizontal && rightEdgeCol >= 2
        : canResizeHorizontal && rect.col + 2 <= layout.cols;

      const tileMap = collectTileElements(gridNodeRef.current);
      const tileEl = tileMap.get(topicId) ?? null;

      if (tileEl) tileEl.dataset.resizing = "true";
      document.body.classList.add("tc-resizing");
      document.body.dataset.resizeEdge = edge;
      lastHudTextRef.current = "";

      activeResizeRef.current = {
        id: topicId,
        edge,
        pointerId: event.pointerId,
        dirty: false,
        startX: event.clientX,
        startY: event.clientY,
        pointerX: event.clientX,
        pointerY: event.clientY,
        originCol: rect.col,
        originRow: rect.row,
        originX: rect.x,
        originY: rect.y,
        originWidth: rect.width,
        originHeight: rect.height,
        originColSpan: rect.colSpan,
        originRowSpan: rect.rowSpan,
        resizesWidth,
        resizesHeight,
        fromLeft,
        canResizeHorizontal,
        minWidth: layout.colWidth,
        maxWidth: canExpandWide ? cardWidthForCols(2, layout.colWidth, CARD_GRID_GAP) : layout.colWidth,
        minHeight: cardHeightForRows(1, CARD_ROW_UNIT, CARD_GRID_GAP),
        maxHeight: cardHeightForRows(3, CARD_ROW_UNIT, CARD_GRID_GAP),
        snapCol: rect.col,
        snapColSpan: rect.colSpan,
        snapRowSpan: rect.rowSpan,
        liveX: rect.x,
        liveY: rect.y,
        liveWidth: rect.width,
        liveHeight: rect.height,
        tileEl,
        tileMap,
        liveRects: { ...layout.rects },
        lastTargetRect: rect,
      };
      setActiveInteraction({ mode: "resize", id: topicId });

      const paintResizeFrame = (current: ActiveResizeState) => {
        const currentLayout = gridLayoutRef.current;
        const rawWidth = current.resizesWidth
          ? current.fromLeft
            ? current.originWidth + (current.startX - current.pointerX)
            : current.originWidth + (current.pointerX - current.startX)
          : current.originWidth;
        const rawHeight = current.resizesHeight
          ? current.originHeight + (current.pointerY - current.startY)
          : current.originHeight;

        const snap = resolveGridResizeSnap({
          rawWidth,
          rawHeight,
          originCol: current.originCol,
          originSpan: current.originColSpan,
          currentColSpan: current.snapColSpan,
          currentRowSpan: current.snapRowSpan,
          cols: currentLayout.cols,
          colWidth: currentLayout.colWidth,
          resizesWidth: current.resizesWidth,
          resizesHeight: current.resizesHeight,
          fromLeft: current.fromLeft,
          canResizeHorizontal: current.canResizeHorizontal,
          gap: CARD_GRID_GAP,
          rowUnit: CARD_ROW_UNIT,
        });

        const liveWidth =
          current.resizesWidth && current.canResizeHorizontal
            ? clampResizeDimension(rawWidth, current.minWidth, current.maxWidth, 16)
            : current.originWidth;
        const liveHeight = current.resizesHeight
          ? clampResizeDimension(rawHeight, current.minHeight, current.maxHeight, 18)
          : current.originHeight;
        const liveX = current.fromLeft ? current.originX + current.originWidth - liveWidth : current.originX;
        const liveY = current.originY;

        current.liveX = liveX;
        current.liveY = liveY;
        current.liveWidth = liveWidth;
        current.liveHeight = liveHeight;

        if (current.tileEl) {
          current.tileEl.style.transform = `translate3d(${liveX}px, ${liveY}px, 0)`;
          current.tileEl.style.width = `${liveWidth}px`;
          current.tileEl.style.height = `${liveHeight}px`;
        }

        const hudEl = hudRef.current;
        if (hudEl) {
          const hudX = liveX + liveWidth / 2;
          const hudY = liveY + liveHeight - 12;
          hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
          const nextText = t("topics.cards.sizeGrid", {
            cols: snap.colSpan,
            rows: snap.rowSpan,
          });
          if (nextText !== lastHudTextRef.current) {
            hudEl.textContent = nextText;
            lastHudTextRef.current = nextText;
          }
        }

        if (
          snap.col !== current.snapCol ||
          snap.colSpan !== current.snapColSpan ||
          snap.rowSpan !== current.snapRowSpan
        ) {
          current.snapCol = snap.col;
          current.snapColSpan = snap.colSpan;
          current.snapRowSpan = snap.rowSpan;
          const preview = runLiveReflow(
            current.id,
            "resize",
            {
              col: snap.col,
              row: current.originRow,
              colSpan: snap.colSpan,
              rowSpan: snap.rowSpan,
            },
            current.tileMap,
            current.liveRects,
          );
          if (preview.rects[current.id]) {
            current.lastTargetRect = preview.rects[current.id]!;
          }
        }
      };

      const tickResize = () => {
        resizeRafRef.current = null;
        const current = activeResizeRef.current;
        if (!current || !current.dirty) return;
        current.dirty = false;
        paintResizeFrame(current);
      };

      const cleanup = () => {
        if (resizeRafRef.current !== null) {
          window.cancelAnimationFrame(resizeRafRef.current);
          resizeRafRef.current = null;
        }
        cancelInteractionRef.current = null;
        document.body.classList.remove("tc-resizing");
        delete document.body.dataset.resizeEdge;
        window.removeEventListener("pointermove", handleMove);
        window.removeEventListener("pointerup", handleUp);
        window.removeEventListener("pointercancel", handleCancel);
        window.removeEventListener("keydown", handleKey);
      };

      const glideResizedTileTo = (el: HTMLElement | null, target: GridRect | undefined) => {
        if (!el || !target) return;
        delete el.dataset.resizing;
        markTileSettling(el);
        void el.offsetWidth;
        el.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        el.style.width = `${target.width}px`;
        el.style.height = `${target.height}px`;
      };

      const handleMove = (moveEvent: PointerEvent) => {
        const current = activeResizeRef.current;
        if (!current || moveEvent.pointerId !== current.pointerId) return;
        current.pointerX = moveEvent.clientX;
        current.pointerY = moveEvent.clientY;
        current.dirty = true;
        if (resizeRafRef.current === null) {
          resizeRafRef.current = window.requestAnimationFrame(tickResize);
        }
      };

      const finish = (commit: boolean) => {
        const current = activeResizeRef.current;
        activeResizeRef.current = null;
        cleanup();
        if (!current) return;

        if (commit) {
          if (current.dirty) {
            current.dirty = false;
            paintResizeFrame(current);
          }
          const nextSize: TopicCardSize = { colSpan: current.snapColSpan, rowSpan: current.snapRowSpan };
          const wasPinned = Boolean(gridPrefsRef.current.pinned[current.id]);
          const nextPin =
            wasPinned && current.snapCol !== current.originCol
              ? { col: current.snapCol, row: current.originRow }
              : undefined;
          const changed =
            current.snapColSpan !== current.originColSpan ||
            current.snapRowSpan !== current.originRowSpan ||
            current.snapCol !== current.originCol;
          glideResizedTileTo(current.tileEl, current.lastTargetRect);
          setActiveInteraction(null);
          if (changed) {
            commitGridPrefs((prefs) => syncDisplacedPins(prefs, current.id, nextPin, nextSize));
          }
        } else {
          glideResizedTileTo(current.tileEl, gridLayoutRef.current.rects[current.id]);
          restoreCommittedSiblings(current.id, current.tileMap);
          setActiveInteraction(null);
        }
      };

      const handleUp = (upEvent: PointerEvent) => {
        const current = activeResizeRef.current;
        if (!current || upEvent.pointerId !== current.pointerId) return;
        finish(true);
      };
      const handleCancel = () => finish(false);
      const handleKey = (keyEvent: KeyboardEvent) => {
        if (keyEvent.key === "Escape") finish(false);
      };

      cancelInteractionRef.current = handleCancel;
      window.addEventListener("pointermove", handleMove, { passive: true });
      window.addEventListener("pointerup", handleUp);
      window.addEventListener("pointercancel", handleCancel);
      window.addEventListener("keydown", handleKey);
    },
    [
      activeDragRef,
      activeResizeRef,
      cancelInteractionRef,
      commitGridPrefs,
      gridLayoutRef,
      gridNodeRef,
      gridPrefsRef,
      handleFamilyHover,
      hudRef,
      lastHudTextRef,
      markTileSettling,
      restoreCommittedSiblings,
      runLiveReflow,
      setActiveInteraction,
      syncDisplacedPins,
      t,
    ],
  );
}
