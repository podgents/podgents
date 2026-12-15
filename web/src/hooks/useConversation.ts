import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  decideOperation,
  getMessage,
  getTopic,
  listMessages,
  listOperations,
  listTopicRuns,
  listTopicWorkItems,
  listTopics,
  postMessage,
  submitMessageInteraction,
  withdrawMessage,
  type Message,
  type MessageDeliveryMode,
  type Operation,
  type Run,
  type SubmitMessageInteractionResult,
  type Topic,
  type WorkItem,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { derivePresence, type PresenceEntry } from "@/lib/presence";
import type { EventEnvelope } from "@contracts/event-envelope";
import { useMinimumVisible } from "./useMinimumVisible";

const PAGE_SIZE = 100;
const MAX_PAGES = 10;
/** Topic page size; the server returns next_cursor/has_more with explicit pagination. */
const TOPIC_PAGE_SIZE = 50;

function toFailure(error: unknown): ApiFailure | null {
  return error instanceof ApiFailure ? error : null;
}

function isReady(config: ClientConfig): config is ClientConfig & { workspaceId: string; token: string } {
  return Boolean(config.workspaceId && config.token);
}

function mergeMessages(current: Message[], incoming: Message[]): Message[] {
  if (incoming.length === 0) return current;
  const byId = new Map(current.map((item) => [item.id, item]));
  for (const item of incoming) byId.set(item.id, item);
  return [...byId.values()].sort((a, b) => a.sequence - b.sequence);
}

function maxSequence(messages: Message[]): number {
  let value = 0;
  for (const item of messages) if (item.sequence > value) value = item.sequence;
  return value;
}

interface TopicListState {
  topics: Topic[];
  loading: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  loadingMore: boolean;
  reload: () => Promise<void>;
  loadMore: () => Promise<void>;
  /** Remove a topic locally: it no longer belongs to the list after archiving; don't wait for the next full refresh. */
  remove: (id: string) => void;
}

/** Server-side list scope the rail can narrow: the running filter changes which rows the first page contains. */
export interface TopicListOptions {
  /** Only topics with an agent executing right now; queued and waiting runs are not included. */
  running?: boolean;
}

/**
 * Topic list: root topics, refreshed on events (new messages in other topics also update summaries).
 * The list is display-only; visibility and membership still come from the control plane scoped to the caller.
 */
export function useTopicList(
  config: ClientConfig,
  events: readonly EventEnvelope[],
  streamCursor: number,
  options: TopicListOptions = {},
): TopicListState {
  const running = options.running ?? false;
  const [topics, setTopics] = useState<Topic[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  /** Observer callbacks can arrive before the state above commits; the ref keeps one request in flight. */
  const loadingMoreRef = useRef(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const nextCursorRef = useRef<string | null>(null);
  const cursorRef = useRef(0);
  /** Number of loaded pages; refresh merges summaries without resetting the next-page cursor back to page two. */
  const loadedPagesRef = useRef(1);
  /** List scope (workspace, credentials and the running filter); cursor and page count reset when it changes. */
  const scopeRef = useRef("");
  /** Latest request; a response that arrives after a newer reload must not touch the list. */
  const requestRef = useRef(0);

  /** Load the first page; event refreshes also use this, merging summaries with already-loaded pages instead of dropping later pages. */
  const reload = useCallback(async () => {
    if (!isReady(config)) return;
    const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${running ? "running" : "all"}`;
    if (scopeRef.current !== scope) {
      scopeRef.current = scope;
      loadedPagesRef.current = 1;
      nextCursorRef.current = null;
      setTopics([]);
      setHasMore(false);
    }
    const request = ++requestRef.current;
    setLoading(true);
    try {
      const page = await listTopics(config, { limit: TOPIC_PAGE_SIZE, running: running || undefined });
      if (request !== requestRef.current) return;
      if (running) {
        // The running view is a live snapshot: replacing is safer than merging rows whose run just ended.
        loadedPagesRef.current = 1;
        nextCursorRef.current = page.next_cursor ?? null;
        setHasMore(page.has_more);
        setTopics(page.items);
      } else {
        // Accept the first-page cursor only while still on page one; keep the deeper cursor
        // after loading another page, or the next request would restart from page two.
        if (loadedPagesRef.current <= 1) {
          nextCursorRef.current = page.next_cursor ?? null;
          setHasMore(page.has_more);
        }
        setTopics((current) => {
          if (current.length === 0) return page.items;
          const seen = new Set(page.items.map((item) => item.id));
          return [...page.items, ...current.filter((item) => !seen.has(item.id))];
        });
      }
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(toFailure(error));
    } finally {
      if (request === requestRef.current) setLoading(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, running]);

  /** Next topic page: consumes the server's next_cursor instead of computing offsets locally. */
  const loadMore = useCallback(async () => {
    const cursor = nextCursorRef.current;
    if (!isReady(config) || !cursor || loadingMoreRef.current) return;
    const request = requestRef.current;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    try {
      const page = await listTopics(config, { limit: TOPIC_PAGE_SIZE, cursor, running: running || undefined });
      if (request !== requestRef.current) return;
      loadedPagesRef.current += 1;
      nextCursorRef.current = page.next_cursor ?? null;
      setHasMore(page.has_more);
      setTopics((current) => {
        const seen = new Set(current.map((item) => item.id));
        return [...current, ...page.items.filter((item) => !seen.has(item.id))];
      });
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(toFailure(error));
    } finally {
      loadingMoreRef.current = false;
      setLoadingMore(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, running]);

  useEffect(() => {
    void reload();
  }, [reload]);

  // Refresh summaries on new topic events; debounce bursts.
  useEffect(() => {
    if (streamCursor <= cursorRef.current) return;
    cursorRef.current = streamCursor;
    if (!events.some((event) => event.subject?.topic_id)) return;
    const timer = window.setTimeout(() => void reload(), 600);
    return () => window.clearTimeout(timer);
  }, [events, streamCursor, reload]);

  // Minimum display time for skeletons/inline spinners.
  const loadingVisible = useMinimumVisible(loading);
  const loadingMoreVisible = useMinimumVisible(loadingMore);
  // A page refreshed after archiving omits the topic, but merging keeps the copy from older pages; remove it explicitly so archived rows don't linger.
  const remove = useCallback((id: string) => {
    setTopics((current) => current.filter((item) => item.id !== id));
  }, []);
  return { topics, loading: loadingVisible, failure, hasMore, loadingMore: loadingMoreVisible, reload, loadMore, remove };
}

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

  /**
   * Forward catch-up (SSE gap/reconnect): page forward from after, up to MAX_PAGES pages per call.
   * Only used to fill network-gap windows, not for the initial full topic read.
   * `more=true` means the server had more when the page cap was hit: callers must continue,
   * or the gap will be silently treated as caught up and recent messages lost.
   */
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

  /**
   * Initial load takes only the latest window: one page back from the topic watermark
   * (last message sequence), with "load earlier" paging from there. Long topics then
   * never show only the oldest 1000 messages and miss the newest.
   */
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
        // Only runs that might request escalation need inspection; avoids extra requests for every historical run.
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
        // Incremental events arriving before the initial window lands must not be caught up from sequence 0:
        // that degrades the "latest window" into "oldest 1000" and long topics still miss recent messages.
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
        // Gap exceeds one catch-up round: immediately schedule the next incremental sync until caught up or the page changes.
        // The cursor advances each round and an empty page sets more=false, so this won't spin.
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

  /** Previous page: load one page before the current oldest sequence; boundary overlap is allowed and deduped by id on merge. */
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

  // After reconnect or cursor invalidation, reconcile first: catch up messages and re-fetch topic, runs, and work items.
  // The first connection replays from `after_sequence=0`, which a long-lived workspace answers with
  // `stream.reset{cursor_expired}` (0 is older than event_replay_max). That reset lands while the initial full
  // load is still running, and reconciling then reads topic, messages, runs and work items a second time —
  // doubling the most expensive burst on every page open. Reconcile only once the initial load has settled, and
  // never on top of a sync that already covers the same state.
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

  const send = useCallback<ConversationActions["send"]>(
    async (body, options) => {
      if (!isReady(config) || !topicId) throw new ApiFailure({
        code: "unavailable",
        message_key: "error.unavailable",
        retryable: true,
        schema_version: "v1",
        details: {},
      });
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
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  const withdraw = useCallback<ConversationActions["withdraw"]>(
    async (messageId) => {
      if (!isReady(config) || !topicId) return null;
      const withdrawn = await withdrawMessage(config, topicId, messageId);
      const next = messagesRef.current.filter((item) => item.id !== messageId);
      messagesRef.current = next;
      setMessages(next);
      void syncRef.current?.("delta");
      return withdrawn;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  const submitInteraction = useCallback<ConversationActions["submitInteraction"]>(
    async (messageId, blockId, payload) => {
      if (!isReady(config) || !topicId) return null;
      const result = await submitMessageInteraction(config, topicId, messageId, blockId, payload);
      const incoming = result.reply_message ? [result.message, result.reply_message] : [result.message];
      const merged = mergeMessages(messagesRef.current, incoming);
      messagesRef.current = merged;
      setMessages(merged);
      void syncRef.current?.("delta");
      return result;
    },
    [config.baseUrl, config.workspaceId, config.token, topicId],
  );

  const decide = useCallback<ConversationActions["decide"]>(
    async (operation, decision, note) => {
      if (!isReady(config)) return null;
      const updated = await decideOperation(config, operation.id, decision, operation.params_digest, note);
      setOperations((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      return updated;
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  // Roles/app authorization may change elsewhere: re-read eligibility on return to the page so a stale false doesn't block forever.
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

  // Presence: derived only from this topic's events; agents without a run don't show as busy.
  const presence = useMemo(
    () =>
      applyPendingOperations(
        applyRunState(derivePresence(stream.events.filter((event) => event.subject?.topic_id === topicId)).agents, runs),
        operations,
        topicId,
      ),
    [stream.events, topicId, runs, operations],
  );

  // Minimum display time for skeletons/inline spinners.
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

/**
 * Fill presence gaps outside the event catch-up window using run snapshots.
 *
 * - The control plane's "waiting/queued" wins: stale thinking/working events can't override a real wait.
 * - Running/leased runs don't override more precise event states (thinking, working).
 * - Finished runs are ignored so a refresh doesn't show "busy".
 */
export function applyRunState(
  entries: Map<string, PresenceEntry>,
  runs: Run[],
): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const run of runs) {
    if (!["queued", "leased", "running", "waiting"].includes(run.state)) continue;
    const current = out.get(run.agent_id);
    const waiting = run.state === "waiting" || run.state === "queued";
    if (!waiting && current && (current.state === "thinking" || current.state === "working")) continue;
    out.set(run.agent_id, {
      agentId: run.agent_id,
      state: waiting ? "waiting" : "working",
      sequence: current?.sequence ?? 0,
      runId: run.id,
      eventType: `run.${run.state}`,
    });
  }
  return out;
}

/**
 * With a pending escalation request, the requester shows as "waiting for authorization":
 * this is server fact (operation.state=requested), not inferred from clicks or timers.
 * Handled/expired requests no longer affect presence.
 */
export function applyPendingOperations(
  entries: Map<string, PresenceEntry>,
  operations: Operation[],
  topicId: string | null,
): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const operation of operations) {
    if (operation.state !== "requested" || !operation.agent_id) continue;
    if (operation.topic_id && operation.topic_id !== topicId) continue;
    const current = out.get(operation.agent_id);
    out.set(operation.agent_id, {
      agentId: operation.agent_id,
      state: "waiting",
      sequence: current?.sequence ?? 0,
      runId: operation.run_id,
      eventType: "operation.requested",
    });
  }
  return out;
}
