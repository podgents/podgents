import { useCallback, useRef, useState } from "react";

import { useToast } from "@/components/ui/toast";
import type { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { useConversation } from "@/hooks/useConversation";
import type { ClientConfig } from "@/lib/api";
import { enqueueDraftQuote, enqueueDraftSnippet, readDraft, scopedDraftKey, writeDraft, type DraftScope } from "@/lib/composerDraft";
import { draftQuoteFromMessage } from "../MessageQuoteBar";
import {
  cancelRun,
  cancelTopicResponses,
  retryRun,
  startSubtopic,
  updateTopic,
  type Message,
  type Run,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
} from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { localizeTopicFailure } from "../topicMutations";
import { useTopicMessageActions } from "../useTopicMessageActions";

export interface UseTopicCardActionsParams {
  config: ClientConfig;
  draftScope?: DraftScope;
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
  draftScope,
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

  const draftKey = scopedDraftKey(topic.id, draftScope);
  const [cancellingAll, setCancellingAll] = useState(false);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [busyAction, setBusyAction] = useState(false);
  const [startingSubtopic, setStartingSubtopic] = useState(false);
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

  const {
    sending, sendError, send: sendMessage, withdrawUserMessage, withdrawingMessageId, restoreDraftRequest,
    handleSubmitInteraction, handleQuickReply, submitQuickReply,
  } = useTopicMessageActions({
    config, draftKey, draftScope, topic, conversation, attachmentDraft, acknowledge, hydrated, quickDraft, setQuickDraft,
    onTopicMutated: onTopicUpdated, onWithdraw: () => setComposerActive(true),
  });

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

  const handleQuoteToDraft = useCallback(
    (snippet: { text: string; mentionName?: string }) => {
      enqueueDraftSnippet(topic.id, snippet, draftScope);
      setComposerActive(true);
      toast({ message: t("run.changes.quotedToast") });
    },
    [topic.id, draftScope?.userId, draftScope?.workspaceId, setComposerActive, toast, t],
  );

  const handleQuoteReply = useCallback(
    (message: Message, authorName: string) => {
      if (quickDraft.trim() && !readDraft(topic.id, draftScope).trim()) {
        writeDraft(topic.id, quickDraft, draftScope);
      }
      enqueueDraftQuote(topic.id, draftQuoteFromMessage(message, authorName), draftScope);
      setComposerActive(true);
    },
    [quickDraft, topic.id, draftScope?.userId, draftScope?.workspaceId, setComposerActive],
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
