import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { useToast } from "@/components/ui/toast";
import { catalogKey } from "@/hooks/useCatalog";
import type { ClientConfig } from "@/lib/api";
import {
  DEFAULT_QUIET_END,
  DEFAULT_QUIET_START,
  enableBot,
  pauseBot,
  resumeBot,
  wakeBot,
  type BotView,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import {
  cancelRun,
  downloadFile,
  retryRun,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
  type Operation,
  type Run,
  type Topic,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { invalidateShared } from "@/lib/resourceCache";
import { navigate } from "@/lib/router";
import { enqueueDraftQuote, readDraft, readDraftQuote } from "@/lib/composerDraft";
import { interruptibleActiveRuns } from "@/components/topics/messageDelivery";

export interface BotWorkbenchConversationActions {
  send: (
    text: string,
    opts?: { mentions?: string[]; clientMessageId?: string; replyToMessageId?: string; deliveryMode?: MessageDeliveryMode },
  ) => Promise<unknown>;
  sync: (mode: "full" | "delta") => Promise<unknown>;
  loadEarlier: () => Promise<unknown> | void;
  loadUntilSequence?: (target: number) => Promise<boolean>;
  withdraw: (messageId: string) => Promise<unknown>;
  decide: (operation: Operation, decision: "approved" | "rejected") => Promise<unknown>;
  refreshOperations: () => Promise<unknown> | void;
  submitInteraction: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<unknown>;
}

export interface UseBotWorkbenchActionsOptions {
  config: ClientConfig;
  workspaceId: string;
  agentId: string;
  isDrawer: boolean;
  canManage: boolean;
  profileZone: string | null | undefined;
  bot: BotView | null;
  topic: Topic | null;
  runs: Run[];
  activeRuns: Run[];
  operations: Operation[];
  agents: Agent[];
  machines: Machine[];
  conversationActions: BotWorkbenchConversationActions;
  resetAttachments: () => void;
  setBotData: React.Dispatch<React.SetStateAction<BotView | null>>;
  reloadBot: () => void;
  reloadAgent: () => void;
  reloadWakeups: () => void;
  onClose?: () => void;
}

/** Provides stable callbacks and busy/error state for Bot lifecycle and home-conversation actions. */
export function useBotWorkbenchActions({
  config,
  workspaceId,
  agentId,
  isDrawer,
  canManage,
  profileZone,
  bot,
  topic,
  runs,
  activeRuns,
  operations,
  agents,
  machines,
  conversationActions,
  resetAttachments,
  setBotData,
  reloadBot,
  reloadAgent,
  reloadWakeups,
  onClose,
}: UseBotWorkbenchActionsOptions) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [enabling, setEnabling] = useState(false);
  const [pauseBusy, setPauseBusy] = useState(false);
  const [waking, setWaking] = useState(false);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<string | null>(null);
  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftRequest, setRestoreDraftRequest] = useState<{ topicId: string; text: string; seq: number } | null>(null);
  const activeTopicIdRef = useRef<string | null>(topic?.id ?? null);
  activeTopicIdRef.current = topic?.id ?? null;

  useEffect(() => {
    setSending(false);
    setSendError(null);
    setWithdrawingMessageId(null);
    setRestoreDraftRequest(null);
  }, [topic?.id]);

  const localizeFailure = useCallback(
    (error: unknown, fallbackKey = "error.internal_error") => {
      const failure = error instanceof ApiFailure ? error : null;
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const invalidateAgentCaches = useCallback(() => {
    invalidateShared(catalogKey(config, "agents"));
    invalidateShared(catalogKey(config, "agents:paged"));
    invalidateShared(catalogKey(config, `agent:${agentId}`));
  }, [config, agentId]);

  const navigateOut = useCallback(
    (path: string) => {
      if (isDrawer) onClose?.();
      navigate(path);
    },
    [isDrawer, onClose],
  );

  const handleEnable = useCallback(async () => {
    if (!workspaceId || !bot || enabling || !canManage) return;
    setEnabling(true);
    try {
      const updated = await enableBot(
        config,
        workspaceId,
        agentId,
        !bot.configured && profileZone
          ? {
              quiet_hours: {
                enabled: false,
                start: DEFAULT_QUIET_START,
                end: DEFAULT_QUIET_END,
                timezone: profileZone,
              },
            }
          : undefined,
        bot.version,
      );
      setBotData(updated);
      invalidateAgentCaches();
      reloadAgent();
      toast({ message: t("bot.action.enabledToast") });
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
    } finally {
      setEnabling(false);
    }
  }, [
    agentId,
    bot,
    canManage,
    config,
    enabling,
    invalidateAgentCaches,
    localizeFailure,
    profileZone,
    reloadAgent,
    setBotData,
    t,
    toast,
    workspaceId,
  ]);

  const handleTogglePause = useCallback(async () => {
    if (!workspaceId || !bot || pauseBusy || !canManage) return;
    setPauseBusy(true);
    try {
      const updated = bot.autonomy_paused
        ? await resumeBot(config, workspaceId, agentId, bot.version)
        : await pauseBot(config, workspaceId, agentId, bot.version);
      setBotData(updated);
      invalidateAgentCaches();
      toast({ message: t(updated.autonomy_paused ? "bot.action.pausedToast" : "bot.action.resumedToast") });
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
      reloadBot();
    } finally {
      setPauseBusy(false);
    }
  }, [
    agentId,
    bot,
    canManage,
    config,
    invalidateAgentCaches,
    localizeFailure,
    pauseBusy,
    reloadBot,
    setBotData,
    t,
    toast,
    workspaceId,
  ]);

  const handleWake = useCallback(async () => {
    if (!workspaceId || !bot || waking) return;
    setWaking(true);
    try {
      await wakeBot(config, workspaceId, agentId);
      toast({ message: t("bot.action.wokeToast") });
      reloadBot();
      reloadWakeups();
      invalidateAgentCaches();
      void conversationActions.sync("delta");
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
    } finally {
      setWaking(false);
    }
  }, [
    agentId,
    bot,
    config,
    conversationActions,
    invalidateAgentCaches,
    localizeFailure,
    reloadBot,
    reloadWakeups,
    t,
    toast,
    waking,
    workspaceId,
  ]);

  const send = useCallback(
    async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => {
      const originTopicId = topic?.id ?? null;
      setSending(true);
      setSendError(null);
      try {
        await conversationActions.send(text, {
          mentions,
          clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
          replyToMessageId,
          deliveryMode,
        });
        reloadBot();
        invalidateAgentCaches();
        if (activeTopicIdRef.current !== originTopicId) {
          return false;
        }
        resetAttachments();
        if (deliveryMode === "interrupt") {
          void conversationActions.sync("delta");
        }
        return true;
      } catch (error) {
        if (activeTopicIdRef.current === originTopicId) {
          setSendError(localizeFailure(error, "chat.sendFailed"));
        }
        return false;
      } finally {
        if (activeTopicIdRef.current === originTopicId) {
          setSending(false);
        }
      }
    },
    [topic?.id, conversationActions, invalidateAgentCaches, localizeFailure, reloadBot, resetAttachments],
  );

  const withdrawUserMessage = useCallback(
    async (message: Message) => {
      if (withdrawingMessageId) return;
      const originTopicId = topic?.id ?? null;
      setWithdrawingMessageId(message.id);
      try {
        await conversationActions.withdraw(message.id);
        reloadBot();
        if (!originTopicId || activeTopicIdRef.current !== originTopicId) {
          return;
        }
        if (!readDraft(originTopicId).trim() && !readDraftQuote(originTopicId) && message.quote && !message.quote.withdrawn && !message.quote.restricted && message.quote.message_id && message.quote.sequence) {
          enqueueDraftQuote(originTopicId, {
            messageId: message.quote.message_id,
            sequence: message.quote.sequence,
            verified: false,
          });
        }
        if (message.body?.trim()) {
          setRestoreDraftRequest((prev) => ({ topicId: originTopicId, text: message.body ?? "", seq: (prev?.seq ?? 0) + 1 }));
        }
      } catch (error) {
        if (activeTopicIdRef.current === originTopicId) {
          toast({ message: localizeFailure(error, "chat.delivery.withdrawFailed") });
          void conversationActions.sync("delta");
        }
      } finally {
        if (activeTopicIdRef.current === originTopicId) {
          setWithdrawingMessageId(null);
        }
      }
    },
    [conversationActions, localizeFailure, reloadBot, toast, topic?.id, withdrawingMessageId],
  );

  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, runs, agents, machines, mentions, { botHome: true }).length > 0,
    [topic, runs, agents, machines],
  );

  const stopRuns = useCallback(
    async (runIds: string[]) => {
      const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
      if (targets.length === 0 || stopPending) return;
      setStopPending(true);
      try {
        const results = await Promise.allSettled(targets.map((id) => cancelRun(config, id)));
        await conversationActions.sync("delta");
        reloadBot();
        invalidateAgentCaches();
        const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
        if (rejected) {
          toast({ message: localizeFailure(rejected.reason, "chat.stopFailed"), tone: "error" });
        }
      } finally {
        setStopPending(false);
      }
    },
    [activeRuns, config, conversationActions, invalidateAgentCaches, localizeFailure, reloadBot, stopPending, toast],
  );

  const retryRunById = useCallback(
    async (runId: string) => {
      if (retryingRunId) return;
      setRetryingRunId(runId);
      try {
        await retryRun(config, runId);
        await conversationActions.sync("delta");
        reloadBot();
      } catch (error) {
        toast({ message: localizeFailure(error, "chat.runNote.retryFailed"), tone: "error" });
      } finally {
        setRetryingRunId(null);
      }
    },
    [config, conversationActions, localizeFailure, reloadBot, retryingRunId, toast],
  );

  const decide = useCallback(
    async (operationId: string, decision: "approved" | "rejected") => {
      const operation = operations.find((item) => item.id === operationId);
      if (!operation) return;
      setDecidingId(operationId);
      setDecideError(null);
      try {
        await conversationActions.decide(operation, decision);
        void conversationActions.sync("delta");
        reloadBot();
        invalidateAgentCaches();
      } catch (error) {
        setDecideError(localizeFailure(error, "elev.decisionFailed"));
        void conversationActions.refreshOperations();
      } finally {
        setDecidingId(null);
      }
    },
    [conversationActions, invalidateAgentCaches, localizeFailure, operations, reloadBot],
  );

  const download = useCallback(
    async (attachment: MessageAttachment) => {
      try {
        await downloadFile(config, attachment.file_id, attachment.name);
      } catch (error) {
        toast({ message: localizeFailure(error, "chat.attachmentDownloadFailed"), tone: "error" });
      }
    },
    [config, localizeFailure, toast],
  );

  const resetActionErrors = useCallback(() => {
    setSendError(null);
    setDecideError(null);
  }, []);

  return useMemo(
    () => ({
      enabling, pauseBusy, waking, sending, sendError, stopPending, retryingRunId,
      decidingId, decideError, withdrawingMessageId, restoreDraftRequest,
      localizeFailure, invalidateAgentCaches, navigateOut,
      handleEnable, handleTogglePause, handleWake,
      send, withdrawUserMessage, canInterruptComposer, stopRuns, retryRunById, decide, download, resetActionErrors,
    }),
    [
      enabling, pauseBusy, waking, sending, sendError, stopPending, retryingRunId,
      decidingId, decideError, withdrawingMessageId, restoreDraftRequest,
      localizeFailure, invalidateAgentCaches, navigateOut,
      handleEnable, handleTogglePause, handleWake,
      send, withdrawUserMessage, canInterruptComposer, stopRuns, retryRunById, decide, download, resetActionErrors,
    ],
  );
}
