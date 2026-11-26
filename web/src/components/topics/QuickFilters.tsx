import { useEffect, useRef, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";

import { cn } from "@/lib/cn";
import type { TopicFilters } from "@/components/topics/TopicFilterMenu";
import { useI18n } from "@/lib/i18n";

/** Width of an expanded direction button, including the 4px gap to the chip row; matches `.tl-filters-nav`. */
const NAV_WIDTH = 20;

/**
 * Quick-filter chips for the topic list (prototype `.tl-filters`).
 *
 * Single row: when the narrow rail overflows, the chips scroll horizontally instead of
 * wrapping onto two lines. Two icon-only direction buttons (never overlapping the chips)
 * sit at the start and end of the row and appear only when that side can still scroll;
 * when hidden their width is zero, so the chip row initially aligns with the search box.
 * Vertical wheel scrolling becomes horizontal, and the clipped side fades out based on
 * scroll position. Less common filters stay in the funnel panel next to the title
 * (`TopicFilterMenu`); only the most common views live here.
 */
export function QuickFilters({
  value,
  onChange,
  hasQuery,
  onClear,
}: {
  value: TopicFilters;
  onChange: (next: TopicFilters) => void;
  /** When the search box has text, "All" no longer counts as active; summary and clear must handle both together. */
  hasQuery: boolean;
  onClear: () => void;
}) {
  const { t } = useI18n();
  const rail = useRef<HTMLDivElement | null>(null);
  const startShown = useRef(false);
  const [edges, setEdges] = useState({ start: false, end: false });

  /**
   * Scroll one page and snap to the start of a whole chip: fixed-pixel scrolling easily
   * leaves a partial chip at the left edge, while boundary alignment shows whole filters.
   */
  const scrollByPage = (direction: -1 | 1) => {
    const node = rail.current;
    if (!node) return;
    const chips = Array.from(node.querySelectorAll<HTMLElement>(".chip"));
    if (chips.length === 0) return;
    const base = node.getBoundingClientRect().left - node.scrollLeft;
    const starts = chips.map((chip) => Math.round(chip.getBoundingClientRect().left - base));
    const max = node.scrollWidth - node.clientWidth;
    const page = Math.max(120, Math.round(node.clientWidth * 0.72));
    const current = node.scrollLeft;
    let target: number;
    if (direction > 0) {
      const limit = Math.min(max, current + page);
      const candidates = starts.filter((start) => start > current + 4 && start <= limit + 1);
      target = candidates.length > 0 ? (candidates[candidates.length - 1] as number) : max;
      target = Math.max(target, current);
    } else {
      const floor = Math.max(0, current - page);
      const candidates = starts.filter((start) => start < current - 4 && start >= floor - 1);
      target = candidates.length > 0 ? (candidates[0] as number) : 0;
      target = Math.min(target, current);
    }
    const reduceMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
    node.scrollTo({ left: target, behavior: reduceMotion ? "auto" : "smooth" });
  };

  // A direction button appears only when its side still has content, and takes no space
  // otherwise: flush against that side, the row start aligns with the search box. Showing
  // or hiding the start button shifts the scroll area's left edge by NAV_WIDTH, so
  // scrollLeft is compensated in the same frame, keeping the chips still on screen while
  // only the arrow fades. Hiding requires scrolling past one arrow width first so the
  // compensation never bottoms out at a clipped edge.
  useEffect(() => {
    const node = rail.current;
    if (!node) return;
    const measure = () => {
      const max = node.scrollWidth - node.clientWidth;
      let sl = node.scrollLeft;
      const start = startShown.current ? sl >= NAV_WIDTH : sl > 2;
      if (start !== startShown.current) {
        startShown.current = start;
        sl = start ? sl + NAV_WIDTH : Math.max(0, sl - NAV_WIDTH);
        node.scrollLeft = sl;
      }
      setEdges({ start, end: max > 2 && sl < max - 2 });
    };
    measure();
    node.addEventListener("scroll", measure, { passive: true });
    // Width changes (sidebar hover expand, window resize) also recompute the fade; older browsers without ResizeObserver use scroll position only.
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(node);
    return () => {
      node.removeEventListener("scroll", measure);
      observer?.disconnect();
    };
  }, []);

  // Vertical wheel scrolling becomes horizontal on the filter row; the rest of the rail is unaffected.
  useEffect(() => {
    const node = rail.current;
    if (!node) return;
    const onWheel = (event: WheelEvent) => {
      const max = node.scrollWidth - node.clientWidth;
      if (max <= 2 || Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
      const next = Math.min(max, Math.max(0, node.scrollLeft + event.deltaY));
      if (next === node.scrollLeft) return;
      event.preventDefault();
      node.scrollLeft = next;
    };
    node.addEventListener("wheel", onWheel, { passive: false });
    return () => node.removeEventListener("wheel", onWheel);
  }, []);

  const statusChip = value.statuses.length === 1 ? value.statuses[0] : null;
  const untouched = !value.mine && !statusChip && !value.pendingOnly && !value.runningOnly && !value.archivedOnly && !hasQuery;

  return (
    <div className="tl-filters-row">
      {/* One per side: appears only when that side can still scroll (width expands from 0), takes no space when hidden. */}
      <button
        type="button"
        className="tl-filters-nav"
        data-dir="start"
        data-visible={edges.start ? "true" : undefined}
        aria-label={t("topics.filter.scrollLeft")}
        disabled={!edges.start}
        onClick={() => scrollByPage(-1)}
      >
        <ChevronLeft className="h-4 w-4" aria-hidden="true" />
      </button>
      <div
        ref={rail}
        className="tl-filters"
        role="group"
        aria-label={t("topics.filter.quick")}
        data-fade={edges.start && edges.end ? "both" : edges.start ? "start" : edges.end ? "end" : "none"}
      >
        <button type="button" className={cn("chip", untouched && "on")} aria-pressed={untouched} onClick={onClear}>
          {t("topics.filter.all")}
        </button>
        <button
          type="button"
          className={cn("chip", value.mine && "on")}
          aria-pressed={value.mine}
          onClick={() => onChange({ ...value, mine: !value.mine })}
        >
          {t("topics.filter.mine")}
        </button>
        <button
          type="button"
          className={cn("chip", statusChip === "in_progress" && "on")}
          aria-pressed={statusChip === "in_progress"}
          onClick={() => onChange({ ...value, statuses: statusChip === "in_progress" ? [] : ["in_progress"] })}
        >
          {t("topic.status.in_progress")}
        </button>
        <button
          type="button"
          className={cn("chip", value.pendingOnly && "on")}
          aria-pressed={value.pendingOnly}
          onClick={() => onChange({ ...value, pendingOnly: !value.pendingOnly })}
        >
          {t("topics.filter.pending")}
        </button>
        <button
          type="button"
          className={cn("chip", value.archivedOnly && "on")}
          aria-pressed={value.archivedOnly}
          onClick={() => onChange({ ...value, archivedOnly: !value.archivedOnly })}
        >
          {t("topics.filter.archived")}
        </button>
      </div>
      <button
        type="button"
        className="tl-filters-nav"
        data-dir="end"
        data-visible={edges.end ? "true" : undefined}
        aria-label={t("topics.filter.scrollRight")}
        disabled={!edges.end}
        onClick={() => scrollByPage(1)}
      >
        <ChevronRight className="h-4 w-4" aria-hidden="true" />
      </button>
    </div>
  );
}
