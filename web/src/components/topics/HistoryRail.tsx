import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type RefObject,
} from "react";

import { useMessageScroller, useMessageScrollerScrollable } from "@/components/ui/message-scroller";
import { useIsMobile } from "@/hooks/use-mobile";
import { cn } from "@/lib/cn";
import type { Message } from "@/lib/conversation";
import {
  historyMarks,
  historyStops,
  markIndexAtOrAbove,
  topVisibleStop,
  type HistoryMark,
} from "@/lib/conversationNav";
import { useI18n, type Translate } from "@/lib/i18n";
import { previewText } from "@/lib/topicRail";
import { useFormat } from "@/lib/useFormat";
import { useReducedMotion } from "@/providers/preferences";

import type { Directory } from "./directory";

/**
 * History rail.
 *
 * A hairline strip on the trailing edge of the conversation: every message people and agents wrote
 * is a stop, so the strip maps the loaded history at a glance. Person authored stops are wider than
 * agent replies, and the topmost visible message is the only colored mark. Pointing anywhere on the
 * strip previews the nearest message; clicking, or arrow keys and Enter, jump to it.
 *
 * The stops themselves are the whole control. The strip fills the conversation's available height,
 * so more history spreads the stops down the column instead of packing them into a fixed block.
 * It only appears once the loaded window actually scrolls, and stays off narrow screens where the
 * screen edge belongs to the conversation itself. A narrow conversation gets a compact strip so it
 * keeps clear of both the messages and the panel edge.
 */
export function HistoryRail({ messages, directory, viewport }: {
  messages: Message[];
  directory: Directory;
  viewport: RefObject<HTMLDivElement | null>;
}) {
  const stops = useMemo(() => historyStops(messages), [messages]);
  const marks = useMemo(() => historyMarks(stops, MARK_LIMIT), [stops]);
  const scrollable = useMessageScrollerScrollable();
  const { scrollToMessage } = useMessageScroller();
  const reducedMotion = useReducedMotion();
  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const mobile = useIsMobile();

  // Rows are nested in one history group. Track crossings instead of measuring rows on scroll.
  useEffect(() => {
    const root = viewport.current;
    if (!root || mobile || marks.length < 3 || typeof IntersectionObserver === "undefined") return;
    const stopIndexes = new Map(stops.map((stop, index) => [stop.id, index]));
    const visible = new Set<string>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        const id = (entry.target as HTMLElement).dataset.messageId;
        if (!id) continue;
        if (entry.isIntersecting) visible.add(id);
        else visible.delete(id);
      }
      setActiveIndex(markIndexAtOrAbove(marks, topVisibleStop(stopIndexes, visible)));
    }, { root, rootMargin: "-64px 0px 0px" }); // Match the scroller’s previous-item peek.
    for (const row of root.querySelectorAll<HTMLElement>('[data-slot="message-group"] > [data-message-id]')) {
      const id = row.dataset.messageId;
      if (id && stopIndexes.has(id)) observer.observe(row);
    }
    return () => observer.disconnect();
  }, [viewport, mobile, marks, stops]);

  // Nothing overflows yet (short topic) or there is nowhere to jump: keep the conversation clean.
  if (mobile || (!scrollable.start && !scrollable.end)) return null;

  return (
    <HistoryRailView
      marks={marks}
      activeIndex={activeIndex}
      directory={directory}
      onJump={(messageId) => {
        scrollToMessage(messageId, { align: "start", scrollMargin: 8, behavior: reducedMotion ? "auto" : "smooth" });
      }}
    />
  );
}

export interface HistoryRailViewProps {
  marks: HistoryMark[];
  activeIndex: number | null;
  directory: Directory;
  onJump: (messageId: string) => void;
  className?: string;
}

const PREVIEW_CHARS = 140;
/** A fixed pitch keeps the rail readable; the mark cap keeps history from packing it tighter. */
const MARK_LIMIT = 32;
const MARK_STEP = 12;
const RAIL_PADDING = 8;

/** Presentational rail, split out so the strip and its previews can be exercised without a scroll runtime. */
export function HistoryRailView({ marks, activeIndex, directory, onJump, className }: HistoryRailViewProps) {
  const { t } = useI18n();
  const format = useFormat();
  const helpId = useId();
  const trackRef = useRef<HTMLDivElement | null>(null);
  const [previewIndex, setPreviewIndex] = useState<number | null>(null);
  const [focused, setFocused] = useState(false);

  const total = marks.length;
  const previewStop = previewIndex !== null && previewIndex >= 0 && previewIndex < total ? marks[previewIndex]?.message : undefined;
  const currentStop = activeIndex !== null ? marks[activeIndex]?.message : undefined;
  const preferredHeight = (marks.length - 1) * MARK_STEP + RAIL_PADDING * 2;

  const positionOf = useCallback(
    (index: number) => (total <= 1 ? 0 : (index / (total - 1)) * 100),
    [total],
  );

  const indexAt = useCallback(
    (clientY: number): number | null => {
      const track = trackRef.current;
      if (!track || total < 2) return null;
      const rect = track.getBoundingClientRect();
      if (rect.height <= 0) return null;
      const ratio = (clientY - rect.top) / rect.height;
      return Math.min(total - 1, Math.max(0, Math.round(ratio * (total - 1))));
    },
    [total],
  );

  const jumpTo = (index: number) => {
    const stop = marks[index]?.message;
    if (stop) onJump(stop.id);
  };

  const handleMouseMove = (event: ReactMouseEvent<HTMLElement>) => {
    const next = indexAt(event.clientY);
    setPreviewIndex((current) => (current === next ? current : next));
  };
  const handleMouseLeave = () => {
    if (!focused) setPreviewIndex(null);
  };
  const handleClick = (event: ReactMouseEvent<HTMLElement>) => {
    // A click always resolves against the pointer first: the preview may still belong to a keyboard stop.
    const index = indexAt(event.clientY) ?? previewIndex ?? activeIndex ?? 0;
    jumpTo(index);
  };
  const handleFocus = () => {
    setFocused(true);
    setPreviewIndex((current) => current ?? activeIndex ?? 0);
  };
  const handleBlur = () => {
    setFocused(false);
    setPreviewIndex(null);
  };
  const handleKeyDown = (event: ReactKeyboardEvent<HTMLElement>) => {
    if (total === 0) return;
    const move = (delta: number) => {
      event.preventDefault();
      const current = previewIndex ?? activeIndex ?? 0;
      setPreviewIndex(Math.min(total - 1, Math.max(0, current + delta)));
    };

    switch (event.key) {
      case "ArrowDown":
      case "ArrowRight":
        move(1);
        break;
      case "ArrowUp":
      case "ArrowLeft":
        move(-1);
        break;
      case "Home":
        event.preventDefault();
        setPreviewIndex(0);
        break;
      case "End":
        event.preventDefault();
        setPreviewIndex(total - 1);
        break;
      case "Enter":
      case " ":
        event.preventDefault();
        jumpTo(previewIndex ?? activeIndex ?? 0);
        break;
      case "Escape":
        setPreviewIndex(null);
        break;
      default:
        break;
    }
  };

  if (total < 3) return null;

  const below = previewIndex !== null && previewIndex < total / 2;
  const activeLabel = previewStop
    ? t("chat.history.item", {
        author: directory.get(previewStop.author_kind, previewStop.author_id).name,
        time: whenLabel(previewStop.created_at, format),
        preview: stopPreview(previewStop, t),
      })
    : "";

  return (
    <div
      data-slot="history-rail-frame"
      className={cn(
        "pointer-events-none absolute end-4 top-3 z-[3] hidden w-3.5 desk:block",
        "bottom-[calc(var(--composer-h,0px)+var(--composer-fade,0px)+10px)]",
        "transition-[inset-inline-end] duration-200 ease-out motion-reduce:transition-none",
        className,
      )}
    >
      <nav
        data-slot="history-rail"
        aria-label={t("chat.history.nav")}
        aria-describedby={helpId}
        tabIndex={0}
        style={{ height: `min(${preferredHeight}px, 100%)` }}
        className="pointer-events-auto absolute inset-y-0 my-auto w-full cursor-pointer select-none rounded-full outline-none focus-visible:shadow-ring"
        onMouseMove={handleMouseMove}
        onMouseLeave={handleMouseLeave}
        onClick={handleClick}
        onFocus={handleFocus}
        onBlur={handleBlur}
        onKeyDown={handleKeyDown}
      >
        <div
          ref={trackRef}
          data-slot="history-rail-track"
          className="absolute inset-x-0"
          style={{ top: RAIL_PADDING, bottom: RAIL_PADDING }}
        >
          {marks.map((mark, index) => {
            const stop = mark.message;
            const current = currentStop?.id === stop.id;
            const previewing = previewIndex === index;
            return (
              <span
                key={stop.id}
                aria-hidden="true"
                data-slot="history-tick"
                data-kind={stop.author_kind}
                data-current={current ? "true" : undefined}
                data-previewing={previewing ? "true" : undefined}
                className={cn(
                  "pointer-events-none absolute right-0 -translate-y-1/2 rounded-full transition-[width,background-color] duration-150 ease-out",
                  current
                    ? "h-[2px] w-3.5 bg-brand-500"
                    : previewing
                      ? "h-[2px] w-3.5 bg-ink-2"
                      : stop.author_kind === "user"
                        ? "h-[2px] w-2.5 bg-ink-3"
                        : "h-px w-1.5 bg-ink-4",
                )}
                style={{ top: `${positionOf(index)}%` }}
              />
            );
          })}

          {previewStop ? (
            <HistoryPreview
              stop={previewStop}
              directory={directory}
              top={positionOf(previewIndex ?? 0)}
              below={below}
            />
          ) : null}
        </div>

        <span id={helpId} className="sr-only">
          {t("chat.history.help")}
        </span>
        <span className="sr-only" role="status" aria-live="polite">
          {focused ? activeLabel : ""}
        </span>
      </nav>
    </div>
  );
}

/** Hover/keyboard preview: who spoke, when, and enough of the message to recognize the stop. */
function HistoryPreview({
  stop,
  directory,
  top,
  below,
}: {
  stop: Message;
  directory: Directory;
  top: number;
  below: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const author = directory.get(stop.author_kind, stop.author_id);
  return (
    <div
      data-slot="history-preview"
      className="pointer-events-none absolute end-full z-20 me-2 w-56 animate-tip-in rounded-lg border border-line bg-surface p-2 shadow-sm"
      style={below ? { top: `calc(${top}% + 10px)` } : { bottom: `calc(${100 - top}% + 10px)` }}
    >
      <div className="flex items-baseline gap-2 text-micro">
        <b className="min-w-0 truncate font-semibold text-ink-2">{author.name}</b>
        <time className="ms-auto flex-none font-mono tabular-nums text-ink-4" dateTime={stop.created_at}>
          {whenLabel(stop.created_at, format)}
        </time>
      </div>
      <p className="mt-1 line-clamp-2 text-small leading-snug text-ink-2">{stopPreview(stop, t)}</p>
    </div>
  );
}

/** Plain text for the stop: body first, then attachment count, then a neutral fallback. */
function stopPreview(message: Message, t: Translate): string {
  const body = previewText(message.body);
  if (body) return clip(body, PREVIEW_CHARS);
  const count = message.attachments?.length ?? 0;
  if (count > 0) return t("topics.preview.attachments", { count });
  return t("chat.history.message");
}

function clip(value: string, max: number): string {
  return value.length > max ? `${value.slice(0, max).trimEnd()}…` : value;
}

/** Time for today, date and time for older stops: history spans days. */
function whenLabel(value: string, format: ReturnType<typeof useFormat>): string {
  return format.date(value) === format.date(Date.now())
    ? format.time(value)
    : `${format.date(value)} ${format.time(value)}`;
}
