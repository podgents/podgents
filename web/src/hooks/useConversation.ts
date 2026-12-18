import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  getMessage,
  getTopic,
  listMessages,
  listOperations,
  listTopicRuns,
  listTopicWorkItems,
  type Message,
  type MessageDeliveryMode,
  type Operation,
  type Run,
  type SubmitMessageInteractionResult,
  type Topic,
  type WorkItem,
} from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import { derivePresence, type PresenceEntry } from "@/lib/presence";
import type { EventEnvelope } from "@contracts/event-envelope";
import { useMinimumVisible } from "./useMinimumVisible";
import {
  applyPendingOperations,
  applyRunState,
  isReady,
  MAX_PAGES,
  maxSequence,
  mergeMessages,
  PAGE_SIZE,
  toFailure,
} from "./conversation/helpers";
import { useConversationMutations } from "./conversation/useConversationMutations";

export { applyPendingOperations, applyRunState } from "./conversation/helpers";
export { useTopicList, type TopicListOptions } from "./conversation/useTopicList";

interface ConversationActions {
  send: (
    body: string,
    options?: {
      attachmentIds?: string[];
      mentions?: string[];
      clientMessageId?: string;
      deliveryMode?: MessageDeliveryMode;
    },
  ) => Promise<Message | null>;
  withdraw: (messageId: string) => Promise<Message | null>;
  submitInteraction: (
    messageId: string,
    blockId: string,
    payload: Record<string, unknown>,
  ) => Promise<SubmitMessageInteractionResult | null>;
  decide: (operation: Operation, decision: "approved" | "rejected", note?: string) => Promise<Operation | null>;
  sync: (mode?: "full" | "delta") => Promise<void>;
  /** Re-read decide eligibility for escalation requests (after role/app authorization changes or a rejection). */
  refreshOperations: () => Promise<void>;
  /** Load an earlier page of messages and update whether more remain. */
  loadEarlier: () => Promise<void>;
  /** Load earlier pages until a target message sequence is inside the loaded window. */
  loadUntilSequence: (targetSequence: number) => Promise<boolean>;
}

interface ConversationView {
  topic: Topic | null;
  messages: Message[];
  workItems: WorkItem[];
  runs: Run[];
  operations: Operation[];
  presence: Map<string, PresenceEntry>;
  loading: boolean;
  failure: ApiFailure | null;
  /** Whether earlier messages exist before the loaded window (false at 0). */
  hasEarlier: boolean;
  loadingEarlier: boolean;
  actions: ConversationActions;
}

/**
 * Conversation view for a single topic.
 *
 * All data comes from the control plane: topic watermark, turn silence, pending work items, runs, and escalation requests.
 * SSE only signals "new facts"; the UI re-fetches authoritative snapshots on events,
 * never advancing state on timers or treating delivery as handled or silence as topic completion.
 */
export function useConversation(
  config: ClientConfig,
  topicId: string | null,
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null },
): ConversationView {
  const [topic, setTopic] = useState<Topic | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const [workItems, setWorkItems] = useState<WorkItem[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [operations, setOperations] = useState<Operation[]>([]);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const messagesRef = useRef<Message[]>([]);
  messagesRef.current = messages;
  const generationRef = useRef(0);
  const seenCursorRef = useRef(0);
  const operationRunsRef = useRef(new Set<string>());
  const [hasEarlier, setHasEarlier] = useState(false);
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  /** One earlier page at a time, even when two scroll events land in the same frame. */
  const loadingEarlierRef = useRef(false);
  /** Syncs in flight: a stream reset that arrives mid-sync must not start a second, identical read. */
  const syncInFlightRef = useRef(0);
  /** Whether this topic's initial full load has settled (success or failure) since the last topic switch. */
  const initialSyncRef = useRef(false);
  // When an incremental catch-up page still has more, schedule another sync so gaps beyond the page limit aren't silently dropped.
  const catchUpTimerRef = useRef<number | null>(null);
  const eventTimerRef = useRef<number | null>(null);
  const syncRef = useRef<((mode?: "full" | "delta") => Promise<void>) | null>(null);

  /** Forward catch-up (SSE gap/reconnect): page forward from after, up to MAX_PAGES pages per call. */
  const loadMessages = useCallback(
    async (after: number) => {
      if (!isReady(config) || !topicId) return { items: [] as Message[], more: false };
      let cursor = after;
      let collected: Message[] = [];
      let more = false;
      for (let page = 0; page < MAX_PAGES; page += 1) {
        const result = await listMessages(config, topicId, { afterSequence: cursor, limit: PAGE_SIZE });
        collected = collected.concat(result.items);
        const last = maxSequence(result.items);
        more = result.has_more && last > cursor;
        if (!more) break;
        cursor = last;
      }
      return { items: collected, more };
    },
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  /** Initial load takes only the latest window: one page back from the topic watermark. */
  const loadLatestWindow = useCallback(
    async (watermark: number) => {
      if (!isReady(config) || !topicId) return [] as Message[];
      const after = Math.max(0, watermark - PAGE_SIZE);
      const result = await listMessages(config, topicId, { afterSequence: after, limit: PAGE_SIZE });
      return result.items;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  const loadOperations = useCallback(
    async (list: Run[]) => {
      if (!isReady(config)) return [] as Operation[];
      const ids = new Set<string>();
      for (const run of list) {
        if (run.state === "waiting" || run.state === "unknown" || run.state === "running" || run.state === "failed") {
          ids.add(run.id);
        }
      }
      for (const id of operationRunsRef.current) ids.add(id);
      const results = await Promise.all(
        [...ids].map((id) => listOperations(config, id).catch(() => [] as Operation[])),
      );
      return results.flat().sort((a, b) => (a.requested_at ?? "").localeCompare(b.requested_at ?? ""));
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  const sync = useCallback(
    async (mode: "full" | "delta" = "delta") => {
      if (!isReady(config) || !topicId) return;
      const generation = generationRef.current;
      syncInFlightRef.current += 1;
      try {
        const nextTopic = await getTopic(config, topicId);
        const windowed = mode === "full" || messagesRef.current.length === 0;
        const delta = windowed ? null : await loadMessages(maxSequence(messagesRef.current));
        const incomingMessages = windowed
          ? await loadLatestWindow(nextTopic.watermark)
          : delta?.items ?? [];
        const [nextWorkItems, nextRuns] = await Promise.all([
          listTopicWorkItems(config, topicId),
          listTopicRuns(config, topicId, 30),
        ]);
        const nextOperations = await loadOperations(nextRuns);
        if (generation !== generationRef.current) return;
        setTopic(nextTopic);
        const merged = windowed ? mergeMessages([], incomingMessages) : mergeMessages(messagesRef.current, incomingMessages);
        setMessages(merged);
        messagesRef.current = merged;
        setHasEarlier((merged[0]?.sequence ?? 0) > 1);
        setWorkItems(nextWorkItems);
        setRuns(nextRuns);
        setOperations(nextOperations);
        setFailure(null);
        if (delta?.more) {
          if (catchUpTimerRef.current !== null) window.clearTimeout(catchUpTimerRef.current);
          catchUpTimerRef.current = window.setTimeout(() => {
            catchUpTimerRef.current = null;
            if (generation !== generationRef.current) return;
            void syncRef.current?.("delta");
          }, 0);
        }
      } catch (error) {
        if (generation !== generationRef.current) return;
        setFailure(toFailure(error));
      } finally {
        syncInFlightRef.current -= 1;
      }
    },
    [config.baseUrl, config.workspaceId, config.token, topicId, loadMessages, loadLatestWindow, loadOperations],
  );
  syncRef.current = sync;

  /** Previous page: load one page before the current oldest sequence; boundary overlap is deduped by id on merge. */
  const loadEarlier = useCallback(async () => {
    if (!isReady(config) || !topicId || loadingEarlierRef.current) return;
    const current = messagesRef.current;
    if (current.length === 0) return;
    const oldest = current[0]?.sequence ?? 0;
    if (oldest <= 1) {
      setHasEarlier(false);
      return;
    }
    const generation = generationRef.current;
    loadingEarlierRef.current = true;
    setLoadingEarlier(true);
    try {
      const after = Math.max(0, oldest - 1 - PAGE_SIZE);
      const page = await listMessages(config, topicId, { afterSequence: after, limit: PAGE_SIZE });
      if (generation !== generationRef.current) return;
      const merged = mergeMessages(messagesRef.current, page.items);
      messagesRef.current = merged;
      setMessages(merged);
      setHasEarlier((merged[0]?.sequence ?? 0) > 1);
      setFailure(null);
    } catch (error) {
      if (generation !== generationRef.current) return;
      setFailure(toFailure(error));
    } finally {
      loadingEarlierRef.current = false;
      setLoadingEarlier(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, topicId]);

  const loadUntilSequence = useCallback(
    async (targetSequence: number): Promise<boolean> => {
      if (!isReady(config) || !topicId || targetSequence <= 0) return false;
      const current = messagesRef.current;
      if (current.some((item) => item.sequence === targetSequence)) return true;
      if (current.length > 0 && (current[0]?.sequence ?? 0) <= targetSequence) return false;
      const generation = generationRef.current;
      const batchSize = 200;
      loadingEarlierRef.current = true;
      setLoadingEarlier(true);
      try {
        let cursor = (messagesRef.current[0]?.sequence ?? 0) - 1;
        while (cursor >= targetSequence) {
          const after = Math.max(targetSequence - 1, cursor - batchSize);
          const page = await listMessages(config, topicId, {
            afterSequence: after,
            toSequence: cursor,
            limit: batchSize,
          });
          if (generation !== generationRef.current) return false;
          if (page.items.length > 0) {
            const merged = mergeMessages(messagesRef.current, page.items);
            messagesRef.current = merged;
            setMessages(merged);
            setHasEarlier(after > 0 && (merged[0]?.sequence ?? 0) > 1);
          } else if (after === 0) {
            setHasEarlier(false);
          }
          if (messagesRef.current.some((item) => item.sequence === targetSequence)) {
            return true;
          }
          if (after <= targetSequence - 1 || after <= 0) break;
          cursor = after;
        }
        return messagesRef.current.some((item) => item.sequence === targetSequence);
      } catch (error) {
        if (generation === generationRef.current) setFailure(toFailure(error));
        return false;
      } finally {
        loadingEarlierRef.current = false;
        setLoadingEarlier(false);
      }
    },
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  /** Eligibility can change with roles/authorization: re-read runs and requests instead of cached `can_decide`. */
  const refreshOperations = useCallback(async () => {
    if (!isReady(config)) return;
    try {
      const next = await loadOperations(runs);
      setOperations(next);
    } catch {
      /* Keep the previous result; the page's own error UI reports failures. */
    }
  }, [config.baseUrl, config.workspaceId, config.token, loadOperations, runs]);

  // Topic switch: rebuild page state so the previous topic's messages aren't merged in.
  useEffect(() => {
    generationRef.current += 1;
    const generation = generationRef.current;
    messagesRef.current = [];
    seenCursorRef.current = 0;
    operationRunsRef.current = new Set();
    setTopic(null);
    setMessages([]);
    setWorkItems([]);
    setRuns([]);
    setOperations([]);
    setHasEarlier(false);
    setLoadingEarlier(false);
    loadingEarlierRef.current = false;
    setFailure(null);
    if (!topicId || !isReady(config)) return;
    initialSyncRef.current = false;
    setLoading(true);
    void sync("full").finally(() => {
      if (generation !== generationRef.current) return;
      initialSyncRef.current = true;
      setLoading(false);
    });
    // sync is already bound to the topic; rebuild only when the topic switches.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [topicId, sync]);

  // Pending syncs belong to this topic and client, not to a particular stream render.
  useEffect(
    () => () => {
      if (catchUpTimerRef.current !== null) window.clearTimeout(catchUpTimerRef.current);
      if (eventTimerRef.current !== null) window.clearTimeout(eventTimerRef.current);
      catchUpTimerRef.current = null;
      eventTimerRef.current = null;
    },
    [sync],
  );

  // After reconnect or cursor invalidation, reconcile once the initial full load has settled.
  useEffect(() => {
    if (stream.status !== "open" || !topicId || !isReady(config)) return;
    if (!initialSyncRef.current || syncInFlightRef.current > 0) return;
    if (stream.attempts <= 1 && !stream.resetReason) return;
    void sync(stream.resetReason ? "full" : "delta");
  }, [stream.status, stream.attempts, stream.resetReason, topicId, config, sync]);

  // New events: refresh only facts relevant to this topic; track escalation events by run.
  useEffect(() => {
    if (stream.cursor <= seenCursorRef.current) return;
    const fresh = stream.events.filter((event) => event.sequence > seenCursorRef.current);
    seenCursorRef.current = stream.cursor;
    let relevant = false;
    const withdrawnIds = new Set<string>();
    const interactedIds = new Set<string>();
    for (const event of fresh) {
      const subject = event.subject ?? {};
      if (subject.topic_id && subject.topic_id !== topicId) continue;
      if (subject.run_id && event.type.startsWith("operation.")) operationRunsRef.current.add(subject.run_id);
      if (event.type === "message.withdrawn" && subject.topic_id === topicId && subject.message_id) {
        withdrawnIds.add(subject.message_id);
      }
      if (event.type === "message.interacted" && subject.topic_id === topicId && subject.message_id) {
        interactedIds.add(subject.message_id);
      }
      if (subject.topic_id === topicId) relevant = true;
      else if (event.type.startsWith("operation.")) relevant = true;
    }
    if (withdrawnIds.size > 0) {
      const filtered = messagesRef.current.filter((item) => !withdrawnIds.has(item.id));
      messagesRef.current = filtered;
      setMessages(filtered);
    }
    if (interactedIds.size > 0 && isReady(config) && topicId) {
      const generation = generationRef.current;
      void Promise.all(
        [...interactedIds].map((id) => getMessage(config, topicId, id).catch(() => null)),
      ).then((updated) => {
        if (generation !== generationRef.current) return;
        const valid = updated.filter((item): item is Message => Boolean(item));
        if (valid.length === 0) return;
        const merged = mergeMessages(messagesRef.current, valid);
        messagesRef.current = merged;
        setMessages(merged);
      });
    }
    if (!relevant) return;
    if (eventTimerRef.current !== null) window.clearTimeout(eventTimerRef.current);
    eventTimerRef.current = window.setTimeout(() => {
      eventTimerRef.current = null;
      void sync("delta");
    }, 300);
  }, [stream.events, stream.cursor, topicId, sync]);

  const { send, withdraw, submitInteraction, decide } = useConversationMutations({
    config,
    topicId,
    messagesRef,
    syncRef,
    setMessages,
    setOperations,
  });

  // Roles/app authorization may change elsewhere: re-read eligibility on return to the page.
  useEffect(() => {
    if (!topicId) return;
    const refresh = () => {
      if (document.visibilityState === "hidden") return;
      void refreshOperations();
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [topicId, refreshOperations]);

  const presence = useMemo(
    () =>
      applyPendingOperations(
        applyRunState(derivePresence(stream.events.filter((event) => event.subject?.topic_id === topicId)).agents, runs),
        operations,
        topicId,
      ),
    [stream.events, topicId, runs, operations],
  );

  const loadingVisible = useMinimumVisible(loading);
  const loadingEarlierVisible = useMinimumVisible(loadingEarlier);

  return {
    topic,
    messages,
    workItems,
    runs,
    operations,
    presence,
    loading: loadingVisible,
    failure,
    hasEarlier,
    loadingEarlier: loadingEarlierVisible,
    actions: { send, withdraw, submitInteraction, decide, sync, refreshOperations, loadEarlier, loadUntilSequence },
  };
}
