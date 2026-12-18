import { useCallback, type Dispatch, type MutableRefObject, type SetStateAction } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  decideOperation,
  postMessage,
  submitMessageInteraction,
  withdrawMessage,
  type Message,
  type MessageDeliveryMode,
  type Operation,
  type SubmitMessageInteractionResult,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { isReady, mergeMessages } from "./helpers";

export interface ConversationMutationParams {
  config: ClientConfig;
  topicId: string | null;
  messagesRef: MutableRefObject<Message[]>;
  syncRef: MutableRefObject<((mode?: "full" | "delta") => Promise<void>) | null>;
  setMessages: Dispatch<SetStateAction<Message[]>>;
  setOperations: Dispatch<SetStateAction<Operation[]>>;
}

/**
 * Provides message and escalation mutations for an active conversation view.
 */
export function useConversationMutations({
  config,
  topicId,
  messagesRef,
  syncRef,
  setMessages,
  setOperations,
}: ConversationMutationParams) {
  const send = useCallback(
    async (
      body: string,
      options?: {
        attachmentIds?: string[];
        mentions?: string[];
        clientMessageId?: string;
        deliveryMode?: MessageDeliveryMode;
      },
    ): Promise<Message | null> => {
      if (!isReady(config) || !topicId) {
        throw new ApiFailure({
          code: "unavailable",
          message_key: "error.unavailable",
          retryable: true,
          schema_version: "v1",
          details: {},
        });
      }
      const message = await postMessage(config, topicId, {
        body_format: "markdown",
        body,
        mentions: options?.mentions,
        attachment_ids: options?.attachmentIds,
        client_message_id: options?.clientMessageId,
        delivery_mode: options?.deliveryMode,
      });
      // Optimistic insert: show your own message before SSE arrives; SSE overwrites the same row by id.
      setMessages((current) => mergeMessages(current, [message]));
      return message;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId, setMessages],
  );

  const withdraw = useCallback(
    async (messageId: string): Promise<Message | null> => {
      if (!isReady(config) || !topicId) return null;
      const withdrawn = await withdrawMessage(config, topicId, messageId);
      const next = messagesRef.current.filter((item) => item.id !== messageId);
      messagesRef.current = next;
      setMessages(next);
      void syncRef.current?.("delta");
      return withdrawn;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId, messagesRef, setMessages, syncRef],
  );

  const submitInteraction = useCallback(
    async (
      messageId: string,
      blockId: string,
      payload: Record<string, unknown>,
    ): Promise<SubmitMessageInteractionResult | null> => {
      if (!isReady(config) || !topicId) return null;
      const result = await submitMessageInteraction(config, topicId, messageId, blockId, payload);
      const incoming = result.reply_message ? [result.message, result.reply_message] : [result.message];
      const merged = mergeMessages(messagesRef.current, incoming);
      messagesRef.current = merged;
      setMessages(merged);
      void syncRef.current?.("delta");
      return result;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId, messagesRef, setMessages, syncRef],
  );

  const decide = useCallback(
    async (operation: Operation, decision: "approved" | "rejected", note?: string): Promise<Operation | null> => {
      if (!isReady(config)) return null;
      const updated = await decideOperation(config, operation.id, decision, operation.params_digest, note);
      setOperations((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      return updated;
    },
    [config.baseUrl, config.workspaceId, config.token, setOperations],
  );

  return { send, withdraw, submitInteraction, decide };
}
