import { useCallback, useRef, useState, type PointerEvent } from "react";

import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

/** Rail width in pixels: one column of the chat grid, kept inside a usable range. */
export const RAIL_WIDTH_DEFAULT = 288;
const RAIL_WIDTH_MIN = 232;
const RAIL_WIDTH_MAX = 480;
const RAIL_WIDTH_STEP = 16;
const STORAGE_KEY = "podgents.topicRailWidth";

function clampWidth(value: number): number {
  return Math.min(RAIL_WIDTH_MAX, Math.max(RAIL_WIDTH_MIN, Math.round(value)));
}

/** Rail width, restored from this browser; the conversation column takes the remaining space. */
export function useRailWidth() {
  const [width, setWidth] = useState(() => {
    try {
      const stored = Number(window.localStorage.getItem(STORAGE_KEY));
      return Number.isFinite(stored) && stored > 0 ? clampWidth(stored) : RAIL_WIDTH_DEFAULT;
    } catch {
      return RAIL_WIDTH_DEFAULT;
    }
  });

  const resize = useCallback((value: number) => {
    const next = clampWidth(value);
    setWidth(next);
    try {
      window.localStorage.setItem(STORAGE_KEY, String(next));
    } catch {
      // Storage can be unavailable in private windows; the width then lasts for this session only.
    }
  }, []);

  return { width, resize };
}

/**
 * Drag handle between the topic rail and the conversation.
 *
 * The width is written straight to the layout element while dragging, so the conversation
 * follows the pointer without re-rendering the page; the committed value goes back to the
 * page (and this browser) on release. Arrow keys move it, double-click restores the default.
 */
export function RailSplitter({ width, onResize }: { width: number; onResize: (width: number) => void }) {
  const { t } = useI18n();
  const origin = useRef<{ x: number; width: number } | null>(null);
  const [dragging, setDragging] = useState(false);

  const paint = (element: HTMLElement | null, value: number) => {
    element?.style.setProperty("--rail-w", `${clampWidth(value)}px`);
  };

  const commit = (element: HTMLElement | null, value: number) => {
    element?.removeAttribute("data-resizing");
    document.body.classList.remove("col-resizing");
    setDragging(false);
    onResize(clampWidth(value));
  };

  const end = (event: PointerEvent<HTMLDivElement>) => {
    if (!origin.current) return;
    const value = origin.current.width + (event.clientX - origin.current.x);
    origin.current = null;
    commit(event.currentTarget.parentElement, value);
  };

  return (
    <div
      className={cn("chat-split", dragging && "is-dragging")}
      role="separator"
      aria-orientation="vertical"
      aria-label={t("chat.rail.resize")}
      aria-valuenow={width}
      aria-valuemin={RAIL_WIDTH_MIN}
      aria-valuemax={RAIL_WIDTH_MAX}
      tabIndex={0}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
        origin.current = { x: event.clientX, width };
        event.currentTarget.parentElement?.setAttribute("data-resizing", "true");
        document.body.classList.add("col-resizing");
        setDragging(true);
      }}
      onPointerMove={(event) => {
        if (!origin.current) return;
        paint(event.currentTarget.parentElement, origin.current.width + (event.clientX - origin.current.x));
      }}
      onPointerUp={end}
      onPointerCancel={end}
      onDoubleClick={(event) => commit(event.currentTarget.parentElement, RAIL_WIDTH_DEFAULT)}
      onKeyDown={(event) => {
        if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
        event.preventDefault();
        const delta = (event.key === "ArrowLeft" ? -1 : 1) * RAIL_WIDTH_STEP;
        onResize(width + delta);
      }}
    >
      <span aria-hidden="true" />
    </div>
  );
}
