import { useEffect, useLayoutEffect, useRef, type MutableRefObject, type RefObject } from "react";

import { useI18n } from "@/lib/i18n";
import type { GridRect } from "@/lib/topicLayout";
import type { ActiveDragState, ActiveInteractionSession, ActiveResizeState } from "./cardsGridTypes";

const INTERACTIVE_OVERLAY_SELECTOR =
  "[role='dialog'], [role='alertdialog'], [role='menu'], [role='listbox'], [data-slot='popover-content'], [data-slot='dropdown-menu-content'], [data-slot='dropdown-menu-sub-content'], [data-slot='select-content']";

export interface UseCardGridCanvasEffectsParams {
  gridNode: HTMLDivElement | null;
  searchInputRef: RefObject<HTMLInputElement | null>;
  ghostRef: MutableRefObject<HTMLDivElement | null>;
  hudRef: MutableRefObject<HTMLDivElement | null>;
  lastHudTextRef: MutableRefObject<string>;
  activeDragRef: MutableRefObject<ActiveDragState | null>;
  activeResizeRef: MutableRefObject<ActiveResizeState | null>;
  activeInteraction: ActiveInteractionSession | null;
  highlightedTopicId: string | null;
  rects: Record<string, GridRect>;
  onCanvasWidthChange: (width: number) => void;
}

/** Handles keyboard search focus, canvas ResizeObserver, highlight scrolling, and initial drag/resize ghost paint. */
export function useCardGridCanvasEffects({
  gridNode,
  searchInputRef,
  ghostRef,
  hudRef,
  lastHudTextRef,
  activeDragRef,
  activeResizeRef,
  activeInteraction,
  highlightedTopicId,
  rects,
  onCanvasWidthChange,
}: UseCardGridCanvasEffectsParams) {
  const { t } = useI18n();
  const lastScrolledHighlightRef = useRef<string | null>(null);

  // Pressing `/` outside text inputs, overlays, and drag/resize interactions focuses the wall search bar.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey) return;
      if (activeDragRef.current || activeResizeRef.current) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (document.querySelector(INTERACTIVE_OVERLAY_SELECTOR)) {
        return;
      }
      if (!searchInputRef.current) return;
      event.preventDefault();
      searchInputRef.current.focus();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [searchInputRef, activeDragRef, activeResizeRef]);

  useEffect(() => {
    if (!gridNode || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const next = Math.floor(gridNode.clientWidth);
      if (next > 0) onCanvasWidthChange(next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(gridNode);
    return () => observer.disconnect();
  }, [gridNode, onCanvasWidthChange]);

  // Scroll a newly highlighted topic card into view only when the target id changes.
  useEffect(() => {
    if (!highlightedTopicId) {
      lastScrolledHighlightRef.current = null;
      return;
    }
    if (!rects[highlightedTopicId] || lastScrolledHighlightRef.current === highlightedTopicId) return;
    lastScrolledHighlightRef.current = highlightedTopicId;
    const tile = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${highlightedTopicId}"]`);
    tile?.scrollIntoView?.({ behavior: "smooth", block: "nearest" });
  }, [highlightedTopicId, rects, gridNode]);

  // Position snap ghost and resize HUD on initial mount before first paint.
  useLayoutEffect(() => {
    if (!activeInteraction) return;
    const ghostEl = ghostRef.current;
    if (activeInteraction.mode === "drag" && activeDragRef.current) {
      const target = activeDragRef.current.lastTargetRect;
      if (ghostEl && target) {
        ghostEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        ghostEl.style.width = `${target.width}px`;
        ghostEl.style.height = `${target.height}px`;
      }
    } else if (activeInteraction.mode === "resize" && activeResizeRef.current) {
      const current = activeResizeRef.current;
      const target = current.lastTargetRect;
      if (ghostEl && target) {
        ghostEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        ghostEl.style.width = `${target.width}px`;
        ghostEl.style.height = `${target.height}px`;
      }
      const hudEl = hudRef.current;
      if (hudEl) {
        const hudX = current.liveX + current.liveWidth / 2;
        const hudY = current.liveY + current.liveHeight - 12;
        hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
        const text = t("topics.cards.sizeGrid", {
          cols: current.snapColSpan,
          rows: current.snapRowSpan,
        });
        hudEl.textContent = text;
        lastHudTextRef.current = text;
      }
    }
  }, [activeInteraction, activeDragRef, activeResizeRef, ghostRef, hudRef, lastHudTextRef, t]);
}
