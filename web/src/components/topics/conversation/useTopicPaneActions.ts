import { useCallback, useEffect, useRef, useState } from "react";

import { useToast } from "@/components/ui/toast";
import type { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { useConversation } from "@/hooks/useConversation";
import type { useTopicDecisions } from "@/hooks/useTopicDecisions";
import type { ClientConfig } from "@/lib/api";
import {
  cancelRun,
  cancelTopicResponses,
  retryRun,
  startSubtopic,
  updateTopic,
  type Message,
  type MessageDeliveryMode,
  type Run,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
  type TopicVisibility,
} from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { WorkProgress } from "@/lib/workQueue";
import { createClientMessageId, localizeTopicFailure } from "../topicMutations";

export interface UseTopicPaneActionsParams {
  config: ClientConfig;
  draftKey: string;
  topic: Topic | null;
  activeRuns: Run[];
  workStates: WorkProgress[];
  conversation: ReturnType<typeof useConversation>;
  attachmentDraft: ReturnType<typeof useAttachmentDraft>;
  topicDecisions: ReturnType<typeof useTopicDecisions>;
  onTopicMutated?: () => void;
}

/** Manages conversation mutations, run controls, inline rename, and approvals for TopicConversationPane. */
export function useTopicPaneActions({
  config,
  draftKey,
  topic,
  activeRuns,
  workStates,
  conversation,
  attachmentDraft,
  topicDecisions,
  onTopicMutated,
}: UseTopicPaneActionsParams) {
  const { t } = useI18n();
  const { toast } = useToast();

  const activeDraftKeyRef = useRef(draftKey);
  activeDraftKeyRef.current = draftKey;
  const [sending, setSending] = useState(false);
  const [sendErrorState, setSendErrorState] = useState<{ draftKey: string; message: string } | null>(null);
  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftState, setRestoreDraftState] = useState<{ text: string; seq: number; draftKey: string } | null>(null);
  const [cancellingAll, setCancellingAll] = useState(false);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [startingSubtopic, setStartingSubtopic] = useState(false);
  const [statusUpdating, setStatusUpdating] = useState(false);
  const statusUpdatingRef = useRef(false);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const titleCancelled = useRef(false);

  useEffect(() => {
    setSendErrorState(null);
    setRestoreDraftState(null);
  }, [draftKey]);

  const sendError = sendErrorState?.draftKey === draftKey ? sendErrorState.message : null;
  const restoreDraftRequest = restoreDraftState?.draftKey === draftKey ? restoreDraftState : null;

  const send = useCallback(
    async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode) => {
      const targetKey = activeDraftKeyRef.current;
      setSending(true);
      setSendErrorState(null);
      try {
        await conversation.actions.send(text, {
          mentions,
          clientMessageId: createClientMessageId(),
          deliveryMode,
        });
        if (activeDraftKeyRef.current === targetKey) {
          attachmentDraft.reset();
        }
        if (deliveryMode === "interrupt" && activeDraftKeyRef.current === targetKey) {
          void conversation.actions.sync("delta");
        }
        onTopicMutated?.();
        return true;
      } catch (error) {
        if (activeDraftKeyRef.current === targetKey) {
          setSendErrorState({ draftKey: targetKey, message: localizeTopicFailure(error, t, "chat.sendFailed") });
        }
        return false;
      } finally {
        setSending(false);
      }
    },
    [conversation.actions, attachmentDraft, onTopicMutated, t],
  );

  const withdrawUserMessage = useCallback(
    async (message: Message) => {
      if (withdrawingMessageId) return;
      const targetKey = activeDraftKeyRef.current;
      setWithdrawingMessageId(message.id);
      try {
        await conversation.actions.withdraw(message.id);
        if (activeDraftKeyRef.current !== targetKey) {
          onTopicMutated?.();
          return;
        }
        topicDecisions.reload();
        if (message.body?.trim()) {
          setRestoreDraftState((prev) => ({
            text: message.body ?? "",
            seq: (prev?.seq ?? 0) + 1,
            draftKey: targetKey,
          }));
        }
        onTopicMutated?.();
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "chat.delivery.withdrawFailed") });
        if (activeDraftKeyRef.current === targetKey) {
          void conversation.actions.sync("delta");
        }
      } finally {
        setWithdrawingMessageId((cur) => (cur === message.id ? null : cur));
      }
    },
    [withdrawingMessageId, conversation.actions, topicDecisions.reload, onTopicMutated, toast, t],
  );

  const cancelAll = useCallback(async () => {
    if (!topic || cancellingAll) return;
    setCancellingAll(true);
    try {
      await cancelTopicResponses(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "chat.cancelAllFailed") });
    } finally {
      setCancellingAll(false);
    }
  }, [topic, cancellingAll, config, conversation.actions, onTopicMutated, toast, t]);

  const stopRuns = useCallback(
    async (runIds: string[]) => {
      const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
      if (targets.length === 0 || stopPending) return;
      setStopPending(true);
      try {
        const results = await Promise.allSettled(targets.map((id) => cancelRun(config, id)));
        await conversation.actions.sync("delta");
        onTopicMutated?.();
        const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
        if (rejected) {
          toast({ message: localizeTopicFailure(rejected.reason, t, "chat.stopFailed") });
        }
      } finally {
        setStopPending(false);
      }
    },
    [activeRuns, stopPending, config, conversation.actions, onTopicMutated, toast, t],
  );

  const retryRuns = useCallback(
    async (runId: string) => {
      if (retryingRunId) return;
      setRetryingRunId(runId);
      try {
        await retryRun(config, runId);
        await conversation.actions.sync("delta");
        onTopicMutated?.();
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "chat.runNote.retryFailed") });
      } finally {
        setRetryingRunId(null);
      }
    },
    [retryingRunId, config, conversation.actions, onTopicMutated, toast, t],
  );

  const changeMode = useCallback(
    async (mode: "directed" | "free") => {
      if (!topic || topic.mode === mode) return;
      try {
        const updated = await updateTopic(config, topic.id, { mode }, topic.version);
        conversation.actions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("chat.modeSwitched", { mode: t(`topic.mode.${updated.mode}`) }) });
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "chat.modeSwitchFailed") });
      }
    },
    [topic, config, conversation.actions, onTopicMutated, toast, t],
  );

  const startDiscussion = useCallback(async () => {
    if (!topic || startingSubtopic) return;
    setStartingSubtopic(true);
    try {
      await startSubtopic(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
      toast({ message: t("subtopic.startedToast") });
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "subtopic.startFailed") });
    } finally {
      setStartingSubtopic(false);
    }
  }, [topic, startingSubtopic, config, conversation.actions, onTopicMutated, toast, t]);

  const changeStatus = useCallback(
    async (status: TopicStatus) => {
      if (!topic || statusUpdatingRef.current) return;
      statusUpdatingRef.current = true;
      setStatusUpdating(true);
      try {
        await updateTopic(config, topic.id, { status }, topic.version);
        await conversation.actions.sync("delta");
        onTopicMutated?.();
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.unknown") });
      } finally {
        statusUpdatingRef.current = false;
        setStatusUpdating(false);
      }
    },
    [topic, config, conversation.actions, onTopicMutated, toast, t],
  );

  const patchTopic = useCallback(
    async (body: TopicUpdate) => {
      if (!topic) return;
      try {
        await updateTopic(config, topic.id, body, topic.version);
        conversation.actions.sync("delta");
        onTopicMutated?.();
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.unknown") });
      }
    },
    [topic, config, conversation.actions, onTopicMutated, toast, t],
  );

  const changeVisibility = useCallback(
    async (visibility: TopicVisibility) => {
      if (!topic) return;
      try {
        await updateTopic(config, topic.id, { visibility }, topic.version);
        conversation.actions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("chat.visibilityChanged", { value: t(`topic.visibility.${visibility}`) }) });
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.unknown") });
      }
    },
    [topic, config, conversation.actions, onTopicMutated, toast, t],
  );

  const startRename = useCallback(() => {
    if (!topic) return;
    titleCancelled.current = false;
    setTitleDraft(topic.title);
    setRenaming(true);
  }, [topic]);

  const cancelRename = useCallback(() => {
    titleCancelled.current = true;
    setRenaming(false);
  }, []);

  const commitTitle = useCallback(async () => {
    if (!topic || titleCancelled.current) return;
    titleCancelled.current = true;
    const next = titleDraft.trim();
    setRenaming(false);
    if (!next || next === topic.title) return;
    try {
      await updateTopic(config, topic.id, { title: next }, topic.version);
      conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "topic.renameFailed") });
    }
  }, [topic, titleDraft, config, conversation.actions, onTopicMutated, toast, t]);

  const decide = useCallback(
    async (operationId: string, decision: "approved" | "rejected") => {
      const operation = conversation.operations.find((item) => item.id === operationId);
      if (!operation) return;
      setDecidingId(operationId);
      setDecideError(null);
      try {
        await conversation.actions.decide(operation, decision);
        void conversation.actions.sync("delta");
        onTopicMutated?.();
      } catch (error) {
        setDecideError({ id: operationId, message: localizeTopicFailure(error, t, "elev.decisionFailed") });
        void conversation.actions.refreshOperations();
      } finally {
        setDecidingId(null);
      }
    },
    [conversation.operations, conversation.actions, onTopicMutated, t],
  );

  const waitingDetail = useCallback(
    (agentId: string) => {
      const pending = conversation.operations.some(
        (operation) => operation.agent_id === agentId && operation.state === "requested",
      );
      if (pending) return t("chat.presence.waitingApproval");
      const queuedWork = workStates.find((state) => state.item.agent_id === agentId && state.phase === "waiting");
      if (queuedWork) return t(queuedWork.reasonKey);
      const run = conversation.runs.find(
        (item) => item.agent_id === agentId && (item.state === "waiting" || item.state === "queued"),
      );
      if (!run) return undefined;
      if (run.state === "queued") return t("run.state.queued");
      return (run.waiting_reason ? t(`run.waiting.${run.waiting_reason}`) : "") || t("run.state.waiting");
    },
    [conversation.operations, conversation.runs, workStates, t],
  );

  const handleSubmitInteraction = useCallback(
    async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
      await conversation.actions.submitInteraction(messageId, blockId, payload);
      onTopicMutated?.();
    },
    [conversation.actions, onTopicMutated],
  );

  const handleQuickReply = useCallback(
    async (text: string, replyTo: Message) => {
      const mentions =
        topic &&
        replyTo.author_kind === "agent" &&
        topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
          ? [replyTo.author_id]
          : undefined;
      await conversation.actions.send(text, { mentions });
      onTopicMutated?.();
    },
    [topic, conversation.actions, onTopicMutated],
  );

  return {
    sending,
    sendError,
    withdrawingMessageId,
    restoreDraftRequest,
    cancellingAll,
    stopPending,
    retryingRunId,
    startingSubtopic,
    statusUpdating,
    decidingId,
    decideError,
    renaming,
    titleDraft,
    setTitleDraft,
    send,
    withdrawUserMessage,
    cancelAll,
    stopRuns,
    retryRuns,
    changeMode,
    startDiscussion,
    changeStatus,
    patchTopic,
    changeVisibility,
    startRename,
    cancelRename,
    commitTitle,
    decide,
    waitingDetail,
    handleSubmitInteraction,
    handleQuickReply,
  };
}
