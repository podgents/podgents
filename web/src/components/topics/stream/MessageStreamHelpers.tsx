import { memo, useEffect, useRef, type RefObject } from "react";

import { useMessageScroller } from "@/components/ui/message-scroller";
import type { Message } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";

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
      const escaped =
        typeof CSS !== "undefined" && typeof CSS.escape === "function"
          ? CSS.escape(target.messageId)
          : target.messageId.replace(/"/g, '\\"');
      const node = root.querySelector<HTMLElement>(`[data-message="${escaped}"]`);
      if (node && typeof node.scrollIntoView === "function") {
        node.scrollIntoView({ block: "center", behavior });
      }
    });
    return () => window.cancelAnimationFrame(frame);
  }, [target?.messageId, target?.nonce, scrollToMessage, reducedMotion, viewport]);

  return null;
}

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
