import { useCallback, useRef, type MutableRefObject, type PointerEvent as ReactPointerEvent, type RefObject } from "react";

import {
  CARD_GRID_GAP,
  CARD_ROW_UNIT,
  resolveGridDropSlot,
  type GridLayoutResult,
  type GridRect,
  type PinnedCardSlot,
  type TopicCardColSpan,
  type TopicCardRowSpan,
  type TopicGridPreferences,
} from "@/lib/topicLayout";
import {
  AUTO_SCROLL_EDGE_PX,
  AUTO_SCROLL_SPEED_PX,
  DRAG_ACTIVATION_PX,
  collectTileElements,
  type ActiveDragState,
  type ActiveInteractionSession,
  type ActiveResizeState,
} from "./cardsGridTypes";

export interface UseCardGridDragParams {
  gridNodeRef: MutableRefObject<HTMLDivElement | null>;
  scrollerRef: RefObject<HTMLDivElement | null>;
  gridLayoutRef: MutableRefObject<GridLayoutResult>;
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
  ) => TopicGridPreferences;
}

/** Direct-DOM rAF drag-to-reposition and auto-pin interaction handler for tiled topic cards. */
export function useCardGridDrag({
  gridNodeRef,
  scrollerRef,
  gridLayoutRef,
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
}: UseCardGridDragParams) {
  const dragRafRef = useRef<number | null>(null);

  return useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string) => {
      if (event.button !== 0 || event.pointerType === "touch") return;
      if (activeResizeRef.current || activeDragRef.current) return;
      const layout = gridLayoutRef.current;
      const rect = layout.rects[topicId];
      if (!rect) return;

      let maxOtherRowEnd = 0;
      for (const [id, itemRect] of Object.entries(layout.rects)) {
        if (id === topicId) continue;
        const end = itemRect.row + itemRect.rowSpan;
        if (end > maxOtherRowEnd) maxOtherRowEnd = end;
      }

      activeDragRef.current = {
        id: topicId,
        pointerId: event.pointerId,
        activated: false,
        dirty: false,
        startX: event.clientX,
        startY: event.clientY,
        startScrollTop: scrollerRef.current?.scrollTop ?? 0,
        pointerX: event.clientX,
        pointerY: event.clientY,
        originCol: rect.col,
        originRow: rect.row,
        originX: rect.x,
        originY: rect.y,
        width: rect.width,
        height: rect.height,
        colSpan: rect.colSpan,
        rowSpan: rect.rowSpan,
        targetCol: rect.col,
        targetRow: rect.row,
        maxRow: Math.max(0, maxOtherRowEnd),
        tileEl: null,
        tileMap: new Map(),
        liveRects: {},
        lastTargetRect: rect,
        scrollerBox: null,
      };

      const stopDragRaf = () => {
        if (dragRafRef.current !== null) {
          window.cancelAnimationFrame(dragRafRef.current);
          dragRafRef.current = null;
        }
      };

      const computeAutoScrollStrength = (drag: ActiveDragState): number => {
        const box = drag.scrollerBox;
        if (!box) return 0;
        const topDist = box.top + AUTO_SCROLL_EDGE_PX - drag.pointerY;
        const bottomDist = drag.pointerY - (box.bottom - AUTO_SCROLL_EDGE_PX);
        if (topDist > 0) return -Math.min(1, topDist / AUTO_SCROLL_EDGE_PX);
        if (bottomDist > 0) return Math.min(1, bottomDist / AUTO_SCROLL_EDGE_PX);
        return 0;
      };

      const paintDraggedFrame = (drag: ActiveDragState) => {
        const scrollDelta = (scrollerRef.current?.scrollTop ?? 0) - drag.startScrollTop;
        const liveX = drag.originX + (drag.pointerX - drag.startX);
        const liveY = Math.max(-16, drag.originY + (drag.pointerY - drag.startY) + scrollDelta);

        if (drag.tileEl) {
          drag.tileEl.style.transform = `translate3d(${liveX}px, ${liveY}px, 0) scale(1.018)`;
        }

        const currentLayout = gridLayoutRef.current;
        const nextSlot = resolveGridDropSlot({
          x: liveX,
          y: liveY,
          colSpan: drag.colSpan,
          cols: currentLayout.cols,
          colWidth: currentLayout.colWidth,
          maxRow: drag.maxRow,
          currentSlot: { col: drag.targetCol, row: drag.targetRow },
          gap: CARD_GRID_GAP,
          rowUnit: CARD_ROW_UNIT,
        });

        if (nextSlot.col !== drag.targetCol || nextSlot.row !== drag.targetRow) {
          drag.targetCol = nextSlot.col;
          drag.targetRow = nextSlot.row;
          const preview = runLiveReflow(
            drag.id,
            "drag",
            { col: nextSlot.col, row: nextSlot.row, colSpan: drag.colSpan, rowSpan: drag.rowSpan },
            drag.tileMap,
            drag.liveRects,
          );
          if (preview.rects[drag.id]) {
            drag.lastTargetRect = preview.rects[drag.id]!;
          }
        }
      };

      const tickDrag = () => {
        dragRafRef.current = null;
        const drag = activeDragRef.current;
        if (!drag || !drag.activated) return;

        const scroller = scrollerRef.current;
        const strength = computeAutoScrollStrength(drag);
        if (scroller && strength !== 0) {
          const before = scroller.scrollTop;
          scroller.scrollTop = Math.max(0, before + Math.round(strength * AUTO_SCROLL_SPEED_PX));
          if (scroller.scrollTop !== before) drag.dirty = true;
        }

        if (drag.dirty) {
          drag.dirty = false;
          paintDraggedFrame(drag);
        }

        if (strength !== 0) {
          dragRafRef.current = window.requestAnimationFrame(tickDrag);
        }
      };

      const cleanup = () => {
        stopDragRaf();
        cancelInteractionRef.current = null;
        document.body.classList.remove("tc-dragging");
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onCancel);
        window.removeEventListener("keydown", onKeyDown);
      };

      const glideTileTo = (tileEl: HTMLElement | null, target: GridRect | undefined) => {
        if (!tileEl || !target) return;
        delete tileEl.dataset.dragging;
        markTileSettling(tileEl);
        void tileEl.offsetWidth;
        tileEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
      };

      const onMove = (moveEvent: PointerEvent) => {
        const drag = activeDragRef.current;
        if (!drag || moveEvent.pointerId !== drag.pointerId) return;
        drag.pointerX = moveEvent.clientX;
        drag.pointerY = moveEvent.clientY;
        if (!drag.activated) {
          const dist = Math.hypot(moveEvent.clientX - drag.startX, moveEvent.clientY - drag.startY);
          if (dist < DRAG_ACTIVATION_PX) return;
          handleFamilyHover(null);
          drag.tileMap = collectTileElements(gridNodeRef.current);
          drag.tileEl = drag.tileMap.get(drag.id) ?? null;
          drag.liveRects = { ...gridLayoutRef.current.rects };
          drag.scrollerBox = scrollerRef.current?.getBoundingClientRect() ?? null;
          drag.activated = true;
          if (drag.tileEl) drag.tileEl.dataset.dragging = "true";
          document.body.classList.add("tc-dragging");
          setActiveInteraction({ mode: "drag", id: drag.id });
          paintDraggedFrame(drag);
          if (computeAutoScrollStrength(drag) !== 0 && dragRafRef.current === null) {
            dragRafRef.current = window.requestAnimationFrame(tickDrag);
          }
          return;
        }
        drag.dirty = true;
        if (dragRafRef.current === null) {
          dragRafRef.current = window.requestAnimationFrame(tickDrag);
        }
      };

      const onCancel = () => {
        const drag = activeDragRef.current;
        activeDragRef.current = null;
        cleanup();
        if (drag?.activated) {
          glideTileTo(drag.tileEl, gridLayoutRef.current.rects[drag.id]);
          restoreCommittedSiblings(drag.id, drag.tileMap);
          setActiveInteraction(null);
        }
      };

      const onKeyDown = (keyEvent: KeyboardEvent) => {
        if (keyEvent.key === "Escape") onCancel();
      };

      const onUp = (upEvent: PointerEvent) => {
        const drag = activeDragRef.current;
        if (!drag || upEvent.pointerId !== drag.pointerId) return;
        activeDragRef.current = null;
        cleanup();
        if (!drag.activated) return;

        if (drag.dirty) {
          drag.dirty = false;
          paintDraggedFrame(drag);
        }

        const finalSlot: PinnedCardSlot = { col: drag.targetCol, row: drag.targetRow };
        glideTileTo(drag.tileEl, drag.lastTargetRect);
        setActiveInteraction(null);
        commitGridPrefs((current) => syncDisplacedPins(current, drag.id, finalSlot));
      };

      cancelInteractionRef.current = onCancel;
      window.addEventListener("pointermove", onMove, { passive: true });
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onCancel);
      window.addEventListener("keydown", onKeyDown);
    },
    [
      activeDragRef,
      activeResizeRef,
      cancelInteractionRef,
      commitGridPrefs,
      gridLayoutRef,
      gridNodeRef,
      handleFamilyHover,
      markTileSettling,
      restoreCommittedSiblings,
      runLiveReflow,
      scrollerRef,
      setActiveInteraction,
      syncDisplacedPins,
    ],
  );
}
