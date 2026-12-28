import { useCallback, useLayoutEffect, useMemo, useState } from "react";

import { useToast } from "@/components/ui/toast";
import type { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { useConversation } from "@/hooks/useConversation";
import type { ClientConfig } from "@/lib/api";
import { referencedAttachmentIds } from "@/lib/attachmentRef";
import { enqueueDraftQuote, readDraft, readDraftQuote, type DraftScope } from "@/lib/composerDraft";
import { postMessage, type Message, type MessageDeliveryMode, type Topic } from "@/lib/conversation";
import { ApiFailure, isNetworkFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { createClientMessageId, localizeTopicFailure } from "./topicMutations";

interface Params {
  config: ClientConfig;
  draftKey?: string;
  draftScope?: DraftScope;
  topic: Topic | null;
  conversation: ReturnType<typeof useConversation>;
  attachmentDraft: ReturnType<typeof useAttachmentDraft>;
  onTopicMutated?: () => void;
  onWithdraw?: () => void;
  acknowledge?: () => void;
  quickDraft?: string;
  setQuickDraft?: (text: string) => void;
  hydrated?: boolean;
}

function uncertain(error: unknown) {
  if (isNetworkFailure(error) || (error instanceof DOMException && ["AbortError", "TimeoutError"].includes(error.name))) return true;
  if (!(error instanceof ApiFailure) || !error.retryable) return false;
  const status = Number(error.details.status);
  if (status >= 400 && status < 500) return status === 408;
  return error.code === "unavailable" || error.code === "internal_error";
}

export function useTopicMessageActions({
  config, draftKey, draftScope, topic, conversation, attachmentDraft, onTopicMutated, onWithdraw,
  acknowledge, quickDraft, setQuickDraft, hydrated = true,
}: Params) {
  const { t } = useI18n();
  const { toast } = useToast();
  const effectiveKey = draftKey ?? topic?.id ?? "__none__";
  const [sending, setSending] = useState(false);
  const [sendErrorState, setSendErrorState] = useState<{ key: string; message: string } | null>(null);
  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftState, setRestoreDraftState] = useState<{ text: string; seq: number; draftKey: string } | null>(null);
  const session = useMemo(() => ({
    active: false, busy: false, draft: "", attachments: attachmentDraft.items,
    retries: new Map<string, { payload: string; id: string }>(),
  }), [config.baseUrl, config.workspaceId, config.token, topic?.id, effectiveKey]);
  useLayoutEffect(() => {
    session.active = true;
    setSending(false);
    setSendErrorState(null);
    setWithdrawingMessageId(null);
    setRestoreDraftState(null);
    return () => { session.active = false; };
  }, [session]);
  const sendError = sendErrorState?.key === effectiveKey ? sendErrorState.message : null;
  const restoreDraftRequest = restoreDraftState?.draftKey === effectiveKey ? restoreDraftState : null;
  useLayoutEffect(() => {
    session.draft = quickDraft ?? "";
    session.attachments = attachmentDraft.items;
  }, [session, quickDraft, attachmentDraft.items]);

  const submit = useCallback(async (source: "composer" | "quick" | Message, text: string, mentions?: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => {
    if (!topic || !session.active || session.busy) return false;
    const refs = new Set(referencedAttachmentIds(text));
    const submitted = source === "composer" ? attachmentDraft.items.filter((item) => item.status === "ready" && refs.has(item.id.toLowerCase())) : [];
    const attachmentIds = submitted.map((item) => item.id);
    const key = typeof source === "string" ? source : `reply:${source.id}`;
    const payload = JSON.stringify([text, mentions, attachmentIds, deliveryMode, replyToMessageId]);
    const retry = session.retries.get(key);
    const resuming = retry?.payload === payload;
    const clientMessageId = resuming ? retry.id : createClientMessageId();
    // A withdrawal can arrive before a lost send receipt times out.
    session.retries.set(key, { payload, id: clientMessageId });
    const current = () => session.active && session.retries.get(key)?.id === clientMessageId;
    session.busy = true;
    acknowledge?.();
    setSending(true);
    setSendErrorState(null);
    try {
      const result = source === "quick" && (!hydrated || !conversation.topic)
        ? await postMessage(config, topic.id, { body_format: "markdown", body: text, client_message_id: clientMessageId })
        : await conversation.actions.send(text, { mentions, clientMessageId, replyToMessageId, deliveryMode, attachmentIds: attachmentIds.length ? attachmentIds : undefined });
      if (!current() || result.topic_id !== topic.id) return false;
      session.retries.delete(key);
    } catch (error) {
      if (!current()) return false;
      // A rejected retry says nothing about whether the first request committed.
      const withdrawn = error instanceof ApiFailure && error.code === "not_found" && error.details.reason === "message_withdrawn";
      if (withdrawn || (!resuming && !uncertain(error))) session.retries.delete(key);
      if (typeof source !== "string") throw error;
      setSendErrorState({ key: effectiveKey, message: localizeTopicFailure(error, t, "chat.sendFailed") });
      return false;
    } finally {
      session.busy = false;
      if (session.active) setSending(false);
    }
    // Reselecting a file can reproduce the exact same Markdown with a new draft instance.
    const reselected = source === "composer" && session.attachments.some((item) =>
      refs.has(item.id.toLowerCase()) && !submitted.some((sent) => sent.draftId === item.draftId));
    if (source === "composer") attachmentDraft.removeSubmitted(submitted);
    if (source === "quick" && session.draft === quickDraft) setQuickDraft?.("");
    if (deliveryMode === "interrupt") void conversation.actions.sync("delta");
    onTopicMutated?.();
    return !reselected;
  }, [session, effectiveKey, topic, attachmentDraft, acknowledge, hydrated, conversation, config, quickDraft, setQuickDraft, onTopicMutated, t]);

  const send = useCallback((text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) =>
    submit("composer", text, mentions, deliveryMode, replyToMessageId), [submit]);
  const submitQuickReply = useCallback(async () => {
    if (quickDraft?.trim()) await submit("quick", quickDraft.trim());
  }, [quickDraft, submit]);
  const handleQuickReply = useCallback(async (text: string, replyTo: Message) => {
    const mentions = replyTo.author_kind === "agent" && topic?.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
      ? [replyTo.author_id] : undefined;
    if (!await submit(replyTo, text, mentions)) throw new Error("Quick reply was not sent");
  }, [topic, submit]);
  const handleSubmitInteraction = useCallback(async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
    if (!session.active) return;
    const result = await conversation.actions.submitInteraction(messageId, blockId, payload);
    if (session.active && result) onTopicMutated?.();
  }, [session, conversation.actions, onTopicMutated]);

  const withdrawUserMessage = useCallback(async (message: Message) => {
    if (!session.active || withdrawingMessageId || message.topic_id !== topic?.id) return;
    setWithdrawingMessageId(message.id);
    try {
      const receipt = await conversation.actions.withdraw(message.id);
      if (!session.active || !receipt) return;
      for (const [key, attempt] of session.retries) {
        if (attempt.id === receipt.client_message_id) session.retries.delete(key);
      }
      onWithdraw?.();
      if (topic && !readDraft(topic.id, draftScope).trim() && !readDraftQuote(topic.id, draftScope) && message.quote && !message.quote.withdrawn && !message.quote.restricted && message.quote.message_id && message.quote.sequence) {
        enqueueDraftQuote(topic.id, {
          messageId: message.quote.message_id,
          sequence: message.quote.sequence,
          verified: false,
        }, draftScope);
      }
      if (message.body?.trim()) {
        setRestoreDraftState((prev) => ({ text: message.body ?? "", seq: (prev?.seq ?? 0) + 1, draftKey: effectiveKey }));
      }
      onTopicMutated?.();
    } catch (error) {
      if (!session.active) return;
      toast({ message: localizeTopicFailure(error, t, "chat.delivery.withdrawFailed") });
      void conversation.actions.sync("delta");
    } finally {
      if (session.active) setWithdrawingMessageId(null);
    }
  }, [session, effectiveKey, draftScope?.userId, draftScope?.workspaceId, topic?.id, withdrawingMessageId, conversation.actions, onWithdraw, onTopicMutated, toast, t]);

  return { sending, sendError, send, withdrawUserMessage, withdrawingMessageId, restoreDraftRequest, handleSubmitInteraction, handleQuickReply, submitQuickReply };
}
