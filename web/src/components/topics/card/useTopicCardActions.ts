import { useCallback, useRef, useState } from "react";

import { useToast } from "@/components/ui/toast";
import type { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { useConversation } from "@/hooks/useConversation";
import type { ClientConfig } from "@/lib/api";
import { enqueueDraftQuote, enqueueDraftSnippet, readDraft, readDraftQuote, writeDraft } from "@/lib/composerDraft";
import { draftQuoteFromMessage } from "../MessageQuoteBar";
import {
  cancelRun,
  cancelTopicResponses,
  postMessage,
  retryRun,
  startSubtopic,
  updateTopic,
  type Message,
  type MessageDeliveryMode,
  type Run,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
} from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { createClientMessageId, localizeTopicFailure } from "../topicMutations";

export interface UseTopicCardActionsParams {
  config: ClientConfig;
  topic: Topic;
  hydrated: boolean;
  canManage: boolean;
  pinned: boolean;
  archived: boolean;
  activeRuns: Run[];
  quickDraft: string;
  setQuickDraft: (value: string) => void;
  setComposerActive: (active: boolean) => void;
  acknowledge: () => void;
  conversation: ReturnType<typeof useConversation>;
  attachmentDraft: ReturnType<typeof useAttachmentDraft>;
  onStatusChange?: (status: TopicStatus) => Promise<void>;
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onTopicUpdated: () => void;
}

/** Manages API mutations and async action state for a TopicCard with stable callbacks. */
export function useTopicCardActions({
  config,
  topic,
  hydrated,
  canManage,
  pinned,
  archived,
  activeRuns,
  quickDraft,
  setQuickDraft,
  setComposerActive,
  acknowledge,
  conversation,
  attachmentDraft,
  onStatusChange,
  onSetPinned,
  onSetArchived,
  onTopicUpdated,
}: UseTopicCardActionsParams) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [cancellingAll, setCancellingAll] = useState(false);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [busyAction, setBusyAction] = useState(false);
  const [startingSubtopic, setStartingSubtopic] = useState(false);
  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftRequest, setRestoreDraftRequest] = useState<{ topicId: string; text: string; seq: number } | null>(null);
  const activeTopicIdRef = useRef(topic.id);
  activeTopicIdRef.current = topic.id;
  const titleCancelled = useRef(false);

  const patchTopic = useCallback(
    async (body: TopicUpdate) => {
      try {
        await updateTopic(config, topic.id, body, topic.version);
        await conversation.actions.sync("delta");
        onTopicUpdated();
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.unknown"), tone: "error" });
      }
    },
    [config, topic.id, topic.version, conversation.actions, onTopicUpdated, toast, t],
  );

  const changeStatus = useCallback(
    async (status: TopicStatus) => {
      if (topic.status === status) return;
      if (onStatusChange) {
        await onStatusChange(status);
        return;
      }
      await patchTopic({ status });
    },
    [topic.status, onStatusChange, patchTopic],
  );

  const startRename = useCallback(() => {
    if (!canManage) return;
    titleCancelled.current = false;
    setTitleDraft(topic.title);
    setRenaming(true);
  }, [canManage, topic.title]);

  const cancelRename = useCallback(() => {
    titleCancelled.current = true;
    setRenaming(false);
  }, []);

  const commitTitle = useCallback(async () => {
    if (titleCancelled.current) return;
    titleCancelled.current = true;
    const next = titleDraft.trim();
    setRenaming(false);
    if (!next || next === topic.title) return;
    try {
      await updateTopic(config, topic.id, { title: next }, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "topic.renameFailed"), tone: "error" });
    }
  }, [titleDraft, topic.title, topic.id, topic.version, config, conversation.actions, onTopicUpdated, toast, t]);

  const resetAttachmentDraft = attachmentDraft.reset;
  const sendMessage = useCallback(
    async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => {
      const originTopicId = topic.id;
      acknowledge();
      setSending(true);
      setSendError(null);
      try {
        await conversation.actions.send(text, {
          mentions,
          clientMessageId: createClientMessageId(),
          replyToMessageId,
          deliveryMode,
        });
        onTopicUpdated();
        if (activeTopicIdRef.current !== originTopicId) {
          return false;
        }
        resetAttachmentDraft();
        if (deliveryMode === "interrupt") {
          void conversation.actions.sync("delta");
        }
        return true;
      } catch (error) {
        if (activeTopicIdRef.current === originTopicId) {
          setSendError(localizeTopicFailure(error, t, "chat.sendFailed"));
        }
        return false;
      } finally {
        if (activeTopicIdRef.current === originTopicId) {
          setSending(false);
        }
      }
    },
    [topic.id, acknowledge, conversation.actions, resetAttachmentDraft, onTopicUpdated, t],
  );

  const withdrawUserMessage = useCallback(
    async (message: Message) => {
      if (withdrawingMessageId) return;
      const originTopicId = topic.id;
      setWithdrawingMessageId(message.id);
      try {
        await conversation.actions.withdraw(message.id);
        onTopicUpdated();
        if (activeTopicIdRef.current !== originTopicId) {
          return;
        }
        if (!readDraft(originTopicId).trim() && !readDraftQuote(originTopicId) && message.quote && !message.quote.withdrawn && !message.quote.restricted && message.quote.message_id && message.quote.sequence) {
          setComposerActive(true);
          enqueueDraftQuote(originTopicId, {
            messageId: message.quote.message_id,
            sequence: message.quote.sequence,
            verified: false,
          });
        }
        if (message.body?.trim()) {
          setComposerActive(true);
          setRestoreDraftRequest((prev) => ({ topicId: originTopicId, text: message.body ?? "", seq: (prev?.seq ?? 0) + 1 }));
        }
      } catch (error) {
        if (activeTopicIdRef.current === originTopicId) {
          toast({ message: localizeTopicFailure(error, t, "chat.delivery.withdrawFailed") });
          void conversation.actions.sync("delta");
        }
      } finally {
        if (activeTopicIdRef.current === originTopicId) {
          setWithdrawingMessageId(null);
        }
      }
    },
    [withdrawingMessageId, conversation.actions, topic.id, setComposerActive, onTopicUpdated, toast, t],
  );

  const submitQuickReply = useCallback(async () => {
    const trimmed = quickDraft.trim();
    if (!trimmed || sending) return;
    acknowledge();
    setSending(true);
    setSendError(null);
    try {
      if (hydrated && conversation.topic) {
        await conversation.actions.send(trimmed, { clientMessageId: createClientMessageId() });
      } else {
        await postMessage(config, topic.id, {
          body_format: "markdown",
          body: trimmed,
          client_message_id: createClientMessageId(),
        });
      }
      setQuickDraft("");
      onTopicUpdated();
    } catch (error) {
      setSendError(localizeTopicFailure(error, t, "chat.sendFailed"));
    } finally {
      setSending(false);
    }
  }, [quickDraft, sending, acknowledge, hydrated, conversation.topic, conversation.actions, config, topic.id, setQuickDraft, onTopicUpdated, t]);

  const stopRuns = useCallback(
    async (runIds: string[]) => {
      const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
      if (targets.length === 0 || stopPending) return;
      setStopPending(true);
      try {
        const results = await Promise.allSettled(targets.map((id) => cancelRun(config, id)));
        await conversation.actions.sync("delta");
        const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
        if (rejected) {
          toast({ message: localizeTopicFailure(rejected.reason, t, "chat.stopFailed"), tone: "error" });
        }
      } finally {
        setStopPending(false);
      }
    },
    [activeRuns, stopPending, config, conversation.actions, toast, t],
  );

  const cancelAll = useCallback(async () => {
    if (cancellingAll) return;
    setCancellingAll(true);
    try {
      await cancelTopicResponses(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "chat.cancelAllFailed"), tone: "error" });
    } finally {
      setCancellingAll(false);
    }
  }, [cancellingAll, config, topic.id, conversation.actions, onTopicUpdated, toast, t]);

  const retryFailedRun = useCallback(
    async (runId: string) => {
      if (retryingRunId) return;
      setRetryingRunId(runId);
      try {
        await retryRun(config, runId);
        await conversation.actions.sync("delta");
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "chat.runNote.retryFailed"), tone: "error" });
      } finally {
        setRetryingRunId(null);
      }
    },
    [retryingRunId, config, conversation.actions, toast, t],
  );

  const decide = useCallback(
    async (operationId: string, decision: "approved" | "rejected") => {
      const operation = conversation.operations.find((item) => item.id === operationId);
      if (!operation) return;
      setDecidingId(operationId);
      setDecideError(null);
      try {
        await conversation.actions.decide(operation, decision);
        void conversation.actions.sync("delta");
        onTopicUpdated();
      } catch (error) {
        setDecideError({
          id: operationId,
          message: localizeTopicFailure(error, t, "elev.decisionFailed"),
        });
        void conversation.actions.refreshOperations();
      } finally {
        setDecidingId(null);
      }
    },
    [conversation.operations, conversation.actions, onTopicUpdated, t],
  );

  const runPinnedToggle = useCallback(async () => {
    if (busyAction) return;
    setBusyAction(true);
    try {
      await onSetPinned(topic, !pinned);
    } finally {
      setBusyAction(false);
    }
  }, [busyAction, onSetPinned, topic, pinned]);

  const runArchiveToggle = useCallback(async () => {
    if (busyAction) return;
    setBusyAction(true);
    try {
      await onSetArchived(topic, !archived);
    } finally {
      setBusyAction(false);
    }
  }, [busyAction, onSetArchived, topic, archived]);

  const runStartSubtopic = useCallback(async () => {
    if (startingSubtopic) return;
    setStartingSubtopic(true);
    try {
      await startSubtopic(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "error.unknown"), tone: "error" });
    } finally {
      setStartingSubtopic(false);
    }
  }, [startingSubtopic, config, topic.id, conversation.actions, onTopicUpdated, toast, t]);

  const handleSubmitInteraction = useCallback(
    async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
      await conversation.actions.submitInteraction(messageId, blockId, payload);
      onTopicUpdated();
    },
    [conversation.actions, onTopicUpdated],
  );

  const handleQuickReply = useCallback(
    async (text: string, replyTo: Message) => {
      const mentions =
        replyTo.author_kind === "agent" &&
        topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
          ? [replyTo.author_id]
          : undefined;
      await conversation.actions.send(text, { mentions });
      onTopicUpdated();
    },
    [topic.participants, conversation.actions, onTopicUpdated],
  );

  const handleQuoteToDraft = useCallback(
    (snippet: { text: string; mentionName?: string }) => {
      enqueueDraftSnippet(topic.id, snippet);
      setComposerActive(true);
      toast({ message: t("run.changes.quotedToast") });
    },
    [topic.id, setComposerActive, toast, t],
  );

  const handleQuoteReply = useCallback(
    (message: Message, authorName: string) => {
      if (quickDraft.trim() && !readDraft(topic.id).trim()) {
        writeDraft(topic.id, quickDraft);
      }
      enqueueDraftQuote(topic.id, draftQuoteFromMessage(message, authorName));
      setComposerActive(true);
    },
    [quickDraft, topic.id, setComposerActive],
  );

  return {
    sending,
    sendError,
    cancellingAll,
    stopPending,
    retryingRunId,
    decidingId,
    decideError,
    renaming,
    titleDraft,
    setTitleDraft,
    busyAction,
    startingSubtopic,
    withdrawingMessageId,
    restoreDraftRequest,
    changeStatus,
    startRename,
    cancelRename,
    commitTitle,
    sendMessage,
    withdrawUserMessage,
    submitQuickReply,
    stopRuns,
    cancelAll,
    retryFailedRun,
    decide,
    runPinnedToggle,
    runArchiveToggle,
    runStartSubtopic,
    handleSubmitInteraction,
    handleQuickReply,
    handleQuoteToDraft,
    handleQuoteReply,
  };
}
