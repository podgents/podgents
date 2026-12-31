import { useCallback, useRef, useState, type PointerEvent } from "react";

import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export const LEAD_DOCK_DEFAULT = 440;
export const LEAD_DOCK_MIN = 320;
export const LEAD_DOCK_MAX = 760;
export const WORKSPACE_MIN_WIDTH = 320;
const LEAD_DOCK_STEP = 20;
const STORAGE_KEY = "podgents.projectLeadDockWidth";

function clampDockWidth(value: number, containerWidth?: number): number {
  if (!containerWidth || containerWidth <= 0) {
    return Math.min(LEAD_DOCK_MAX, Math.max(LEAD_DOCK_MIN, Math.round(value)));
  }
  const maxByRatio = Math.round(containerWidth * 0.65);
  const maxByWorkspace = Math.round(containerWidth - WORKSPACE_MIN_WIDTH);
  const upper = Math.max(LEAD_DOCK_MIN, Math.min(LEAD_DOCK_MAX, maxByRatio, maxByWorkspace));
  return Math.min(upper, Math.max(LEAD_DOCK_MIN, Math.round(value)));
}

/**
 * Persisted width for the docked Lead Room panel inside the Project Workbench.
 */
export function useLeadDockWidth() {
  const [width, setWidth] = useState(() => {
    try {
      const stored = Number(window.localStorage.getItem(STORAGE_KEY));
      return Number.isFinite(stored) && stored > 0 ? clampDockWidth(stored) : LEAD_DOCK_DEFAULT;
    } catch {
      return LEAD_DOCK_DEFAULT;
    }
  });

  const resize = useCallback((value: number, containerWidth?: number) => {
    const next = clampDockWidth(value, containerWidth);
    setWidth(next);
    try {
      window.localStorage.setItem(STORAGE_KEY, String(next));
    } catch {
      // Ignore storage failures in restricted browsing contexts.
    }
  }, []);

  return { width, resize };
}

/**
 * Vertical drag splitter between the project task workspace and the docked Lead Room.
 * Updates `--lead-w` directly on the parent container while dragging for smooth resizing,
 * commits on release, supports keyboard arrow resizing, and resets on double-click.
 */
export function ProjectLeadSplitter({
  width,
  onResize,
}: {
  width: number;
  onResize: (width: number, containerWidth?: number) => void;
}) {
  const { t } = useI18n();
  const origin = useRef<{ x: number; width: number; containerWidth: number } | null>(null);
  const [dragging, setDragging] = useState(false);

  const resolveContainer = (el: HTMLElement | null): HTMLElement | null =>
    el?.closest<HTMLElement>("[data-lead-split]") ?? el?.parentElement ?? null;

  const paint = (container: HTMLElement | null, value: number, containerWidth?: number) => {
    container?.style.setProperty("--lead-w", `${clampDockWidth(value, containerWidth)}px`);
  };

  const commit = (container: HTMLElement | null, value: number, containerWidth?: number) => {
    document.body.classList.remove("col-resizing");
    setDragging(false);
    paint(container, value, containerWidth);
    onResize(value, containerWidth);
  };

  const finish = (event: PointerEvent<HTMLDivElement>) => {
    if (!origin.current) return;
    const { x, width: startW, containerWidth } = origin.current;
    origin.current = null;
    // Dragging left widens the right-docked Lead Room; dragging right narrows it.
    const next = startW + (x - event.clientX);
    commit(resolveContainer(event.currentTarget), next, containerWidth);
  };

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t("projects.leadRoom.resize")}
      aria-valuenow={width}
      aria-valuemin={LEAD_DOCK_MIN}
      aria-valuemax={LEAD_DOCK_MAX}
      tabIndex={0}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
        const container = resolveContainer(event.currentTarget);
        const containerWidth = container?.getBoundingClientRect().width ?? 0;
        const rawVisual = Number.parseFloat(container?.style.getPropertyValue("--lead-w") || "") || width;
        const startWidth = clampDockWidth(rawVisual, containerWidth);
        origin.current = { x: event.clientX, width: startWidth, containerWidth };
        paint(container, startWidth, containerWidth);
        document.body.classList.add("col-resizing");
        setDragging(true);
      }}
      onPointerMove={(event) => {
        if (!origin.current) return;
        const { x, width: startW, containerWidth } = origin.current;
        paint(resolveContainer(event.currentTarget), startW + (x - event.clientX), containerWidth);
      }}
      onPointerUp={finish}
      onPointerCancel={finish}
      onDoubleClick={(event) => {
        const container = resolveContainer(event.currentTarget);
        commit(container, LEAD_DOCK_DEFAULT, container?.getBoundingClientRect().width);
      }}
      onKeyDown={(event) => {
        if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
        event.preventDefault();
        const delta = (event.key === "ArrowLeft" ? 1 : -1) * LEAD_DOCK_STEP;
        const container = resolveContainer(event.currentTarget);
        const containerWidth = container?.getBoundingClientRect().width;
        const current = clampDockWidth(width, containerWidth);
        const next = clampDockWidth(current + delta, containerWidth);
        paint(container, next, containerWidth);
        onResize(next, containerWidth);
      }}
      className="group absolute -left-[6px] bottom-0 top-0 z-10 flex w-[11px] cursor-col-resize touch-none select-none items-center justify-center outline-none"
    >
      <span
        aria-hidden="true"
        className={cn(
          "h-full w-[3px] rounded-full transition-colors duration-150",
          dragging
            ? "bg-terra"
            : "bg-transparent group-hover:bg-line-2 group-focus-visible:bg-brand",
        )}
      />
    </div>
  );
}
