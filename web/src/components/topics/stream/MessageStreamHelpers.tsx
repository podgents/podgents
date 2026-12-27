import { memo, useCallback, useEffect, useRef, type RefObject } from "react";
import { ArrowDown, ArrowUp, ChevronDown } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { useMessageScroller, useMessageScrollerScrollable } from "@/components/ui/message-scroller";
import { cn } from "@/lib/cn";
import type { Message } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";
import type { UnreadJumpTarget, UnreadScrollRequest, VisibleReadSnapshot } from "./useTopicReadingProgress";

export type UnreadPillPlacement = "top" | "bottom" | null;

const USER_INTENT_WINDOW_MS = 450;
const EDGE_TOLERANCE_PX = 24;
const VIEWPORT_MARGIN_PX = 8;

function escapeAttrValue(value: string): string {
  return typeof CSS !== "undefined" && typeof CSS.escape === "function"
    ? CSS.escape(value)
    : value.replace(/"/g, '\\"');
}

function findMessageRow(root: HTMLElement, messageId: string): HTMLElement | null {
  const escaped = escapeAttrValue(messageId);
  return (
    root.querySelector<HTMLElement>(`[data-message-id="${escaped}"]`) ??
    root.querySelector<HTMLElement>(`[data-message="${escaped}"]`)
  );
}

/**
 * Keeps the conversation pinned to the bottom when the current user posts a new message,
 * without registering historical messages as scroll anchors.
 */
export function FollowOwnMessage({
  messages,
  currentUserId,
}: {
  messages: Message[];
  currentUserId: string | null;
}) {
  const { scrollToEnd } = useMessageScroller();
  const lastIdRef = useRef<string | null>(null);

  useEffect(() => {
    const last = messages[messages.length - 1];
    const previous = lastIdRef.current;
    lastIdRef.current = last?.id ?? null;
    if (!last || previous === null || last.id === previous) return;
    if (last.author_kind !== "user" || last.author_id !== currentUserId) return;
    scrollToEnd({ behavior: "smooth" });
  }, [messages, currentUserId, scrollToEnd]);

  return null;
}

/** Scrolls the viewport to a requested provenance message once it is rendered in the DOM. */
export function JumpToMessage({
  target,
  viewport,
}: {
  target?: { messageId: string; nonce: number } | null;
  viewport: RefObject<HTMLDivElement | null>;
}) {
  const { scrollToMessage } = useMessageScroller();
  const reducedMotion = useReducedMotion();

  useEffect(() => {
    if (!target?.messageId) return;
    const behavior = reducedMotion ? "auto" : "smooth";
    const frame = window.requestAnimationFrame(() => {
      scrollToMessage(target.messageId, { align: "center", behavior });
      const root = viewport.current;
      if (!root) return;
      const node = findMessageRow(root, target.messageId);
      if (node && typeof node.scrollIntoView === "function") {
        node.scrollIntoView({ block: "center", behavior });
      }
    });
    return () => window.cancelAnimationFrame(frame);
  }, [target?.messageId, target?.nonce, scrollToMessage, reducedMotion, viewport]);

  return null;
}

/**
 * Scrolls to the unread anchor without introducing an empty bottom spacer when the
 * remaining unread messages already fit inside the viewport.
 */
export function ScrollToUnread({
  request,
  scrollToEndNonce = 0,
  unreadDividerMessageId,
  messagesCount = 0,
  viewport,
}: {
  request?: UnreadScrollRequest | null;
  scrollToEndNonce?: number;
  unreadDividerMessageId?: string | null;
  messagesCount?: number;
  viewport: RefObject<HTMLDivElement | null>;
}) {
  const { scrollToMessage, scrollToEnd } = useMessageScroller();
  const lastEndNonceRef = useRef(scrollToEndNonce);
  const consumedNonceRef = useRef<number | null>(null);
  const unreadDividerRef = useRef(unreadDividerMessageId);
  unreadDividerRef.current = unreadDividerMessageId;

  useEffect(() => {
    if (scrollToEndNonce === lastEndNonceRef.current) return;
    lastEndNonceRef.current = scrollToEndNonce;
    const frame = window.requestAnimationFrame(() => {
      scrollToEnd({ behavior: "auto" });
    });
    return () => window.cancelAnimationFrame(frame);
  }, [scrollToEndNonce, scrollToEnd]);

  useEffect(() => {
    if (!request?.messageId || consumedNonceRef.current === request.nonce) return;
    const frame = window.requestAnimationFrame(() => {
      if (consumedNonceRef.current === request.nonce) return;
      const root = viewport.current;
      const useDivider = unreadDividerRef.current === request.messageId;
      const dividerEl = useDivider ? root?.querySelector<HTMLElement>('[data-message-id="unread-divider"]') ?? null : null;
      const targetEl = dividerEl ?? (root ? findMessageRow(root, request.messageId) : null);
      const anchorId = dividerEl ? "unread-divider" : request.messageId;

      if (root && targetEl) {
        const vpRect = root.getBoundingClientRect();
        const elRect = targetEl.getBoundingClientRect();
        if (vpRect.height > 0) {
          const spacer = root.querySelector<HTMLElement>("[data-message-scroller-spacer]");
          const spacerHeight = spacer && !spacer.hidden ? spacer.getBoundingClientRect().height : 0;
          const targetTop = elRect.top - vpRect.top + root.scrollTop;
          const contentHeight = Math.max(0, root.scrollHeight - spacerHeight);
          const remaining = contentHeight - targetTop;
          if (remaining <= root.clientHeight) {
            consumedNonceRef.current = request.nonce;
            scrollToEnd({ behavior: request.behavior });
            return;
          }
        }
      }

      const scrolled = scrollToMessage(anchorId, {
        align: "start",
        scrollMargin: 12,
        behavior: request.behavior,
      });
      if (scrolled) {
        consumedNonceRef.current = request.nonce;
      } else if (targetEl && typeof targetEl.scrollIntoView === "function") {
        consumedNonceRef.current = request.nonce;
        targetEl.scrollIntoView({ block: "start", behavior: request.behavior });
      }
    });
    return () => window.cancelAnimationFrame(frame);
  }, [request?.messageId, request?.behavior, request?.nonce, messagesCount, scrollToMessage, scrollToEnd, viewport]);

  return null;
}

/**
 * Observes actual message rows inside the viewport to report visible read progress
 * and determine whether the jump-to-first-unread pill belongs at top, bottom, or hidden.
 */
export function ReadingProgressTracker({
  viewport,
  messages,
  searching,
  bottomInset = 0,
  currentReadWatermark,
  unreadJumpTarget,
  onVisibleReadProgress,
  onPillPlacementChange,
}: {
  viewport: RefObject<HTMLDivElement | null>;
  messages: Message[];
  searching: boolean;
  bottomInset?: number;
  currentReadWatermark?: number;
  unreadJumpTarget?: UnreadJumpTarget | null;
  onVisibleReadProgress?: (snapshot: VisibleReadSnapshot) => void;
  onPillPlacementChange: (placement: UnreadPillPlacement) => void;
}) {
  const sequenceByIdRef = useRef<Map<string, number>>(new Map());
  const lastScrollTopRef = useRef<number | null>(null);
  const lastUserIntentAtRef = useRef(0);
  const frameRef = useRef<number | null>(null);

  const seqMap = new Map<string, number>();
  for (const m of messages) seqMap.set(m.id, m.sequence);
  sequenceByIdRef.current = seqMap;

  const measure = useCallback(() => {
    const root = viewport.current;
    if (!root) {
      onPillPlacementChange(null);
      return;
    }

    const vpRect = root.getBoundingClientRect();
    const visibleHeight = vpRect.height;
    const scrollTop = root.scrollTop;
    const prevScrollTop = lastScrollTopRef.current;
    lastScrollTopRef.current = scrollTop;
    const delta = prevScrollTop === null ? 0 : scrollTop - prevScrollTop;
    const didScroll = Math.abs(delta) > 1;
    const scrollDirection: "up" | "down" | "none" = delta > 1 ? "down" : delta < -1 ? "up" : "none";
    const userDriven = Date.now() - lastUserIntentAtRef.current <= USER_INTENT_WINDOW_MS;

    if (vpRect.width <= 0 || visibleHeight <= 0) {
      if (!searching && unreadJumpTarget?.kind === "remote") {
        onPillPlacementChange(unreadJumpTarget.direction === "above" ? "top" : "bottom");
      } else {
        onPillPlacementChange(null);
      }
      return;
    }

    const visibleBottom = Math.max(vpRect.top + 16, vpRect.bottom - bottomInset);
    let minVisibleSequence = Infinity;
    let maxVisibleSequence = 0;
    const rows = root.querySelectorAll<HTMLElement>('[data-slot="message-group"] > [data-message-id]');
    for (const row of rows) {
      const id = row.dataset.messageId;
      if (!id) continue;
      const seq = sequenceByIdRef.current.get(id);
      if (seq === undefined) continue;
      const rect = row.getBoundingClientRect();
      if (rect.height <= 0) continue;
      const margin = Math.min(VIEWPORT_MARGIN_PX, rect.height / 3);
      if (rect.bottom > vpRect.top + margin && rect.top < visibleBottom - margin) {
        if (seq < minVisibleSequence) minVisibleSequence = seq;
        if (seq > maxVisibleSequence) maxVisibleSequence = seq;
      }
    }

    const spacer = root.querySelector<HTMLElement>("[data-message-scroller-spacer]");
    const spacerHeight = spacer && !spacer.hidden ? spacer.getBoundingClientRect().height : 0;
    const contentHeight = Math.max(0, root.scrollHeight - spacerHeight);
    const reachedEnd = contentHeight - scrollTop - root.clientHeight <= EDGE_TOLERANCE_PX;

    if (!searching && maxVisibleSequence > 0) {
      onVisibleReadProgress?.({
        minVisibleSequence: Number.isFinite(minVisibleSequence) ? minVisibleSequence : maxVisibleSequence,
        maxVisibleSequence,
        userDriven,
        didScroll,
        reachedEnd,
        scrollDirection,
      });
    }

    if (searching || !unreadJumpTarget) {
      onPillPlacementChange(null);
      return;
    }

    if (unreadJumpTarget.kind === "remote") {
      onPillPlacementChange(unreadJumpTarget.direction === "above" ? "top" : "bottom");
      return;
    }

    const targetRow = findMessageRow(root, unreadJumpTarget.messageId);
    if (!targetRow) {
      onPillPlacementChange(null);
      return;
    }

    const targetRect = targetRow.getBoundingClientRect();
    if (targetRect.bottom <= vpRect.top + VIEWPORT_MARGIN_PX) {
      onPillPlacementChange("top");
    } else if (targetRect.top >= visibleBottom - VIEWPORT_MARGIN_PX) {
      const lookingAtOlderHistory =
        currentReadWatermark !== undefined && maxVisibleSequence > 0 && maxVisibleSequence < currentReadWatermark;
      onPillPlacementChange(lookingAtOlderHistory ? "bottom" : null);
    } else {
      onPillPlacementChange(null);
    }
  }, [viewport, searching, bottomInset, currentReadWatermark, unreadJumpTarget, onVisibleReadProgress, onPillPlacementChange]);

  const scheduleMeasure = useCallback(() => {
    if (frameRef.current !== null) return;
    frameRef.current = window.requestAnimationFrame(() => {
      frameRef.current = null;
      measure();
    });
  }, [measure]);

  useEffect(() => {
    const root = viewport.current;
    if (!root) return;
    const markUserIntent = () => {
      lastUserIntentAtRef.current = Date.now();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "ArrowDown" || event.key === "ArrowUp" || event.key === "PageDown" || event.key === "PageUp" || event.key === "Home" || event.key === "End" || event.key === " ") {
        markUserIntent();
      }
    };
    root.addEventListener("scroll", scheduleMeasure, { passive: true });
    root.addEventListener("wheel", markUserIntent, { passive: true });
    root.addEventListener("touchmove", markUserIntent, { passive: true });
    root.addEventListener("pointerdown", markUserIntent, { passive: true });
    root.addEventListener("keydown", onKeyDown);

    let observer: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(scheduleMeasure);
      observer.observe(root);
    }

    scheduleMeasure();
    return () => {
      root.removeEventListener("scroll", scheduleMeasure);
      root.removeEventListener("wheel", markUserIntent);
      root.removeEventListener("touchmove", markUserIntent);
      root.removeEventListener("pointerdown", markUserIntent);
      root.removeEventListener("keydown", onKeyDown);
      observer?.disconnect();
      if (frameRef.current !== null) {
        window.cancelAnimationFrame(frameRef.current);
        frameRef.current = null;
      }
    };
  }, [viewport, scheduleMeasure]);

  useEffect(() => {
    scheduleMeasure();
  }, [messages, searching, bottomInset, currentReadWatermark, unreadJumpTarget, scheduleMeasure]);

  return null;
}

/** Floating stream jump controls reusing the message-scroller pill system without stacking banners. */
export function StreamNavigationControls({
  compact = false,
  hasLater = false,
  unreadPillPlacement,
  unreadTargetIsLatest = false,
  jumpingToUnread = false,
  onJumpToUnread,
  onJumpToLatest,
}: {
  compact?: boolean;
  hasLater?: boolean;
  unreadPillPlacement: UnreadPillPlacement;
  unreadTargetIsLatest?: boolean;
  jumpingToUnread?: boolean;
  onJumpToUnread?: () => void;
  onJumpToLatest?: () => void;
}) {
  const { t } = useI18n();
  const { scrollToEnd } = useMessageScroller();
  const scrollable = useMessageScrollerScrollable();
  const reducedMotion = useReducedMotion();

  const showTopUnread = unreadPillPlacement === "top" && Boolean(onJumpToUnread);
  const showBottomUnread = unreadPillPlacement === "bottom" && Boolean(onJumpToUnread);
  const showJumpToLatest = scrollable.end || hasLater;
  const showSeparateLatest = showJumpToLatest && (!showBottomUnread || hasLater || !unreadTargetIsLatest);
  const showEndCluster = showBottomUnread || showSeparateLatest;

  return (
    <>
      {showTopUnread ? (
        <Button
          type="button"
          variant="secondary"
          size="sm"
          data-slot="jump-to-unread-button"
          data-direction="start"
          disabled={jumpingToUnread}
          aria-label={t("chat.jumpToUnreadLabel")}
          onClick={onJumpToUnread}
          className={cn(
            "absolute start-1/2 z-10 -translate-x-1/2 gap-1.5 rounded-pill border border-line-2 bg-surface/95 text-ink shadow-md backdrop-blur-sm hover:bg-surface-2",
            compact ? "top-2 h-7 px-2.5 text-micro" : "top-3 h-8 px-3 text-small",
          )}
        >
          {jumpingToUnread ? (
            <MosaicSpinner size={compact ? 11 : 13} />
          ) : (
            <ArrowUp className={cn("text-brand-600", compact ? "size-3" : "size-3.5")} aria-hidden="true" />
          )}
          <span>{t("chat.jumpToUnread")}</span>
        </Button>
      ) : null}

      <div
        data-slot="message-scroller-end-controls"
        data-active={showEndCluster ? "true" : "false"}
        className={cn(
          "pointer-events-none absolute start-1/2 bottom-4 z-10 flex -translate-x-1/2 items-center gap-1.5 transition-[transform,opacity] duration-200 ease",
          showEndCluster ? "translate-y-0 opacity-100" : "translate-y-2 opacity-0",
        )}
      >
        {showBottomUnread ? (
          <Button
            type="button"
            variant="secondary"
            size="sm"
            data-slot="jump-to-unread-button"
            data-direction="end"
            disabled={jumpingToUnread}
            aria-label={t("chat.jumpToUnreadLabel")}
            onClick={onJumpToUnread}
            className={cn(
              "pointer-events-auto gap-1.5 rounded-pill border border-line-2 bg-surface/95 text-ink shadow-md backdrop-blur-sm hover:bg-surface-2",
              compact ? "h-7 px-2.5 text-micro" : "h-9 px-3.5 text-small",
            )}
          >
            {jumpingToUnread ? (
              <MosaicSpinner size={compact ? 11 : 13} />
            ) : (
              <ArrowDown className={cn("text-brand-600", compact ? "size-3" : "size-3.5")} aria-hidden="true" />
            )}
            <span>{t("chat.jumpToUnread")}</span>
          </Button>
        ) : null}

        {showSeparateLatest ? (
          <Button
            type="button"
            variant="secondary"
            size="sm"
            data-slot="message-scroller-button"
            data-direction="end"
            tabIndex={showEndCluster ? 0 : -1}
            aria-label={t("chat.jumpToLatest")}
            onClick={() => {
              if (hasLater && onJumpToLatest) {
                onJumpToLatest();
              } else {
                onJumpToLatest?.();
                scrollToEnd({ behavior: reducedMotion ? "auto" : "smooth" });
              }
            }}
            className={cn(
              "pointer-events-auto rounded-pill border border-line-2 bg-surface p-0 text-ink-2 hover:bg-surface-2 hover:text-ink",
              compact ? "size-7 shadow-sm" : "size-9 shadow-none",
            )}
          >
            <ChevronDown className={compact ? "size-3.5" : "ic"} aria-hidden="true" />
            <span className="sr-only">{t("chat.jumpToLatest")}</span>
          </Button>
        ) : null}
      </div>
    </>
  );
}

/** Restrained hairline divider marking where unread messages begin. */
export const UnreadMarker = memo(function UnreadMarker({ compact = false }: { compact?: boolean }) {
  const { t } = useI18n();
  return (
    <div
      data-slot="unread-divider"
      role="separator"
      aria-label={t("chat.unreadDivider")}
      className={cn(
        "flex items-center gap-2.5 text-tiny font-medium text-brand-600",
        compact ? "mx-3 my-1.5" : "mx-6 my-2.5",
      )}
    >
      <span className="h-px flex-1 bg-brand-500/35" aria-hidden="true" />
      <span className="inline-flex items-center gap-1.5">
        <span className="size-1.5 rounded-full bg-brand-500" aria-hidden="true" />
        <span>{t("chat.unreadDivider")}</span>
      </span>
      <span className="h-px flex-1 bg-brand-500/35" aria-hidden="true" />
    </div>
  );
});

/** Thin divider placed where a subtopic discussion was explicitly started. */
export const StartMarker = memo(function StartMarker() {
  const { t } = useI18n();
  return (
    <div className="mx-6 my-2 flex items-center gap-3 text-tiny text-ink-4 animate-rise">
      <span className="h-px flex-1 bg-line-soft" />
      <span>{t("subtopic.started")}</span>
      <span className="h-px flex-1 bg-line-soft" />
    </div>
  );
});
