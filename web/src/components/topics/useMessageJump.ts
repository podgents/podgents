import { useCallback, useEffect, useRef, useState } from "react";

import { useToast } from "@/components/ui/toast";
import type { Message, MessageQuote } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";

export interface UseMessageJumpParams {
  messages: Message[];
  loadUntilSequence?: (target: number) => Promise<boolean>;
  searching?: boolean;
  onClearSearch?: () => void;
}

/** Coordinates smooth scroll-to-message, bounded historical range loading, and brief highlight flash. */
export function useMessageJump({
  messages,
  loadUntilSequence,
  searching = false,
  onClearSearch,
}: UseMessageJumpParams) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [jumpTarget, setJumpTarget] = useState<{ messageId: string; nonce: number } | null>(null);
  const [highlightedMessageId, setHighlightedMessageId] = useState<string | null>(null);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  const resetJump = useCallback(() => {
    setJumpTarget(null);
    setHighlightedMessageId(null);
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const triggerJump = useCallback((messageId: string) => {
    setJumpTarget((prev) => ({ messageId, nonce: (prev?.nonce ?? 0) + 1 }));
    setHighlightedMessageId(messageId);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      setHighlightedMessageId((current) => (current === messageId ? null : current));
      timerRef.current = null;
    }, 2400);
  }, []);

  const jumpToMessage = useCallback(
    async (target: { messageId?: string; sequence?: number }, missingKey = "chat.quote.missing") => {
      if (searching) onClearSearch?.();
      const existing = messages.find(
        (item) => (target.messageId && item.id === target.messageId) || (target.sequence && item.sequence === target.sequence),
      );
      if (existing) {
        triggerJump(existing.id);
        return true;
      }
      if (target.sequence && target.sequence > 0 && loadUntilSequence) {
        const found = await loadUntilSequence(target.sequence);
        if (found && target.messageId) {
          triggerJump(target.messageId);
          return true;
        }
        if (found) return true;
      }
      toast({ message: t(missingKey) });
      return false;
    },
    [searching, onClearSearch, messages, loadUntilSequence, triggerJump, toast, t],
  );

  const jumpToQuote = useCallback(
    (quote: MessageQuote) => {
      if (quote.withdrawn || quote.restricted) return;
      void jumpToMessage({ messageId: quote.message_id, sequence: quote.sequence }, "chat.quote.missing");
    },
    [jumpToMessage],
  );

  return {
    jumpTarget,
    highlightedMessageId,
    triggerJump,
    jumpToMessage,
    jumpToQuote,
    resetJump,
  };
}
