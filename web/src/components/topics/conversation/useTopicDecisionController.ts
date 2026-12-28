import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { draftDecisionFromMessage, type DecisionDraftFromMessage } from "@/components/topics/decisionDisplay";
import { useToast } from "@/components/ui/toast";
import type { useConversation } from "@/hooks/useConversation";
import type { useTopicDecisions } from "@/hooks/useTopicDecisions";
import type { Message, MessageQuote, Topic, TopicDecision } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { EventEnvelope } from "@contracts/event-envelope";

export interface UseTopicDecisionControllerParams {
  topicId: string | null;
  topic: Topic | null;
  currentUserId: string | null;
  stream: { events: EventEnvelope[]; cursor: number };
  conversation: ReturnType<typeof useConversation>;
  topicDecisions: ReturnType<typeof useTopicDecisions>;
  searching: boolean;
  onClearSearch: () => void;
  onCloseDetailDrawer: () => void;
  onSelectTopic: (topicId: string) => void;
}

/** Manages topic decision ledger dialogs, provenance message jumps, and withdrawal sync. */
export function useTopicDecisionController({
  topicId,
  topic,
  currentUserId,
  stream,
  conversation,
  topicDecisions,
  searching,
  onClearSearch,
  onCloseDetailDrawer,
  onSelectTopic,
}: UseTopicDecisionControllerParams) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [decisionsOpen, setDecisionsOpen] = useState(false);
  const [decisionEditor, setDecisionEditor] = useState<{
    open: boolean;
    decision: TopicDecision | null;
    draft: DecisionDraftFromMessage | null;
  }>({ open: false, decision: null, draft: null });
  const [jumpTarget, setJumpTarget] = useState<{ messageId: string; nonce: number } | null>(null);
  const [highlightedMessageId, setHighlightedMessageId] = useState<string | null>(null);

  const highlightTimerRef = useRef<number | null>(null);
  const pendingCrossTopicJumpRef = useRef<{ topicId: string; messageId?: string; sequence?: number } | null>(null);
  const decisionWithdrawCursorRef = useRef(0);
  const decisionScopeRef = useRef(topicDecisions.scope);
  if (decisionScopeRef.current !== topicDecisions.scope) {
    decisionScopeRef.current = topicDecisions.scope;
    decisionWithdrawCursorRef.current = 0;
  }

  const resetForTopic = useCallback((cursor: number) => {
    setDecisionsOpen(false);
    setDecisionEditor({ open: false, decision: null, draft: null });
    setJumpTarget(null);
    setHighlightedMessageId(null);
    decisionWithdrawCursorRef.current = cursor;
  }, []);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (stream.cursor <= decisionWithdrawCursorRef.current) return;
    const fresh = stream.events.filter((event) => event.sequence > decisionWithdrawCursorRef.current);
    decisionWithdrawCursorRef.current = stream.cursor;
    if (!topicId) return;
    const subtopicIds = new Set(topic?.subtopics.map((item) => item.id) ?? []);
    const affected = fresh.some(
      (event) =>
        event.type === "message.withdrawn" &&
        event.subject?.topic_id &&
        (event.subject.topic_id === topicId || subtopicIds.has(event.subject.topic_id)),
    );
    if (affected) topicDecisions.reload();
  }, [topicDecisions.scope, stream.events, stream.cursor, topicId, topic, topicDecisions.reload]);

  const decisionCountsByMessage = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of topicDecisions.items) {
      if (!item.source_message_id || item.source_restricted) continue;
      if (item.source_topic_id && topic && item.source_topic_id !== topic.id) continue;
      counts.set(item.source_message_id, (counts.get(item.source_message_id) ?? 0) + 1);
    }
    return counts;
  }, [topicDecisions.items, topic]);

  const activeDecisionCount = useMemo(
    () => topicDecisions.items.filter((item) => item.status === "active").length,
    [topicDecisions.items],
  );

  const triggerMessageJump = useCallback((messageId: string) => {
    setJumpTarget((prev) => ({ messageId, nonce: (prev?.nonce ?? 0) + 1 }));
    setHighlightedMessageId(messageId);
    if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
    highlightTimerRef.current = window.setTimeout(() => {
      setHighlightedMessageId((current) => (current === messageId ? null : current));
      highlightTimerRef.current = null;
    }, 2400);
  }, []);

  const jumpToLocalMessage = useCallback(
    async (messageId?: string, sequence?: number, missingKey = "decision.sourceMissing") => {
      if (searching) onClearSearch();
      const existing = conversation.messages.find(
        (item) => (messageId && item.id === messageId) || (sequence && item.sequence === sequence),
      );
      if (existing) {
        triggerMessageJump(existing.id);
        return;
      }
      if (sequence && sequence > 0) {
        const found = await conversation.actions.loadUntilSequence(sequence);
        if (found) {
          if (messageId) {
            triggerMessageJump(messageId);
          } else {
            pendingCrossTopicJumpRef.current = topic ? { topicId: topic.id, sequence } : null;
          }
          return;
        }
      }
      toast({ message: t(missingKey) });
    },
    [searching, onClearSearch, conversation.messages, conversation.actions, triggerMessageJump, topic, toast, t],
  );

  useEffect(() => {
    const pending = pendingCrossTopicJumpRef.current;
    if (!pending || !topic || pending.topicId !== topic.id || conversation.loading) return;
    const matched = conversation.messages.find(
      (item) =>
        (pending.messageId && item.id === pending.messageId) ||
        (pending.sequence && item.sequence === pending.sequence),
    );
    if (matched) {
      pendingCrossTopicJumpRef.current = null;
      triggerMessageJump(matched.id);
      return;
    }
    if (pending.sequence && conversation.hasEarlier && !conversation.loadingEarlier) {
      void conversation.actions.loadUntilSequence(pending.sequence).then((found) => {
        if (!found) {
          pendingCrossTopicJumpRef.current = null;
          toast({ message: t("decision.sourceMissing") });
        }
      });
    } else if (!conversation.hasEarlier) {
      pendingCrossTopicJumpRef.current = null;
      toast({ message: t("decision.sourceMissing") });
    }
  }, [
    topic,
    conversation.loading,
    conversation.messages,
    conversation.hasEarlier,
    conversation.loadingEarlier,
    conversation.actions,
    triggerMessageJump,
    toast,
    t,
  ]);

  const handleJumpToDecisionSource = useCallback(
    (decision: TopicDecision) => {
      if (decision.source_restricted) return;
      onCloseDetailDrawer();
      setDecisionsOpen(false);
      if (decision.source_topic_id && topic && decision.source_topic_id !== topic.id) {
        pendingCrossTopicJumpRef.current = {
          topicId: decision.source_topic_id,
          messageId: decision.source_message_id,
          sequence: decision.source_sequence,
        };
        onSelectTopic(decision.source_topic_id);
        return;
      }
      void jumpToLocalMessage(decision.source_message_id, decision.source_sequence);
    },
    [topic, onCloseDetailDrawer, onSelectTopic, jumpToLocalMessage],
  );

  const handleJumpToQuote = useCallback(
    (quote: MessageQuote) => {
      if (quote.withdrawn || quote.restricted) return;
      void jumpToLocalMessage(quote.message_id, quote.sequence, "chat.quote.missing");
    },
    [jumpToLocalMessage],
  );

  const openCreateDecision = useCallback(() => {
    setDecisionsOpen(false);
    setDecisionEditor({ open: true, decision: null, draft: null });
  }, []);

  const openRecordDecisionFromMessage = useCallback(
    (message: Message) => {
      setDecisionEditor({
        open: true,
        decision: null,
        draft: draftDecisionFromMessage(message, currentUserId),
      });
    },
    [currentUserId],
  );

  const openEditDecision = useCallback((decision: TopicDecision) => {
    setDecisionsOpen(false);
    setDecisionEditor({ open: true, decision, draft: null });
  }, []);

  const closeDecisionEditor = useCallback(() => {
    setDecisionEditor({ open: false, decision: null, draft: null });
  }, []);

  const handleDecisionSaved = useCallback(
    (saved: TopicDecision, created: boolean, requestScope: string) => {
      if (requestScope !== decisionScopeRef.current) return;
      topicDecisions.upsert(saved, requestScope);
      setDecisionEditor({ open: false, decision: null, draft: null });
      toast({ message: t(created ? "decision.createdToast" : "decision.updatedToast") });
    },
    [topicDecisions, toast, t],
  );

  const handleDecisionDeleted = useCallback(
    (deletedId: string, requestScope: string) => {
      if (requestScope !== decisionScopeRef.current) return;
      topicDecisions.remove(deletedId, requestScope);
      setDecisionEditor({ open: false, decision: null, draft: null });
      toast({ message: t("decision.deletedToast") });
    },
    [topicDecisions, toast, t],
  );

  return {
    decisionsOpen,
    setDecisionsOpen,
    decisionEditor,
    jumpTarget,
    highlightedMessageId,
    decisionCountsByMessage,
    activeDecisionCount,
    resetForTopic,
    handleJumpToDecisionSource,
    handleJumpToQuote,
    openCreateDecision,
    openRecordDecisionFromMessage,
    openEditDecision,
    closeDecisionEditor,
    handleDecisionSaved,
    handleDecisionDeleted,
  };
}
