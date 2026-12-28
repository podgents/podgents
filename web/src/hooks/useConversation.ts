import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { MessageInteraction } from "@/lib/richBlocks";
import type { ClientConfig } from "@/lib/api";
import { clearDraftQuoteIfMatch } from "@/lib/composerDraft";
import * as conv from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { derivePresence, type PresenceEntry } from "@/lib/presence";
import { isCatalogReady, useCursorFeed } from "./useAsyncResource";
import { useMinimumVisible } from "./useMinimumVisible";

const PAGE = 100, RANGE_CONTEXT_BEFORE = 5, MAX_PAGES = 10, ACTIVE_RUNS = new Set(["queued", "leased", "running", "waiting"]), OP_RUNS = new Set(["waiting", "unknown", "running", "failed"]);
const asFail = (e: unknown): ApiFailure | null => (e instanceof ApiFailure ? e : null);
const maxSeq = (m: conv.Message[]) => m.reduce((a, x) => (x.sequence > a ? x.sequence : a), 0);
const mergeMsgs = (cur: conv.Message[], inc: conv.Message[]) => (!inc.length ? cur : [...new Map([...cur, ...inc].map((x) => [x.id, x])).values()].sort((a, b) => a.sequence - b.sequence));

export function applyRunState(entries: Map<string, PresenceEntry>, runs: conv.Run[]): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const r of runs) {
    if (!ACTIVE_RUNS.has(r.state)) continue;
    const cur = out.get(r.agent_id), w = r.state === "waiting" || r.state === "queued";
    if (w || !cur || (cur.state !== "thinking" && cur.state !== "working")) out.set(r.agent_id, { agentId: r.agent_id, state: w ? "waiting" : "working", sequence: cur?.sequence ?? 0, runId: r.id, eventType: `run.${r.state}` });
  }
  return out;
}

export function applyPendingOperations(entries: Map<string, PresenceEntry>, ops: conv.Operation[], topicId: string | null): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const op of ops) if (op.state === "requested" && op.agent_id && (!op.topic_id || op.topic_id === topicId)) out.set(op.agent_id, { agentId: op.agent_id, state: "waiting", sequence: out.get(op.agent_id)?.sequence ?? 0, runId: op.run_id, eventType: "operation.requested" });
  return out;
}

export interface TopicListOptions { running?: boolean; }
export function useTopicList(config: ClientConfig, events: readonly EventEnvelope[], streamCursor: number, options: TopicListOptions = {}) {
  const running = options.running ?? false, seenRef = useRef(0);
  const connKey = `${config.baseUrl}|${config.workspaceId}|${config.token}`;
  const connRef = useRef(connKey);
  if (connRef.current !== connKey) { connRef.current = connKey; seenRef.current = 0; }
  const feed = useCursorFeed<conv.Topic>(`${connKey}|${running ? "running" : "all"}`, isCatalogReady(config), async (cursor) => { const p = await conv.listTopics(config, { limit: 50, ...(cursor ? { cursor } : {}), running: running || undefined }); return { items: p.items, nextCursor: p.next_cursor ?? null, hasMore: p.has_more }; }, { replaceOnRefresh: running, rawFailure: true });
  useEffect(() => { if (streamCursor <= seenRef.current) return; seenRef.current = streamCursor; if (!events.some((e) => e.subject?.topic_id)) return; const t = window.setTimeout(() => void feed.reload(), 600); return () => window.clearTimeout(t); }, [connKey, events, streamCursor, feed.reload]);
  return { topics: feed.items, loading: useMinimumVisible(feed.loading), failure: feed.failure, hasMore: feed.hasMore, loadingMore: useMinimumVisible(feed.loadingMore), reload: feed.reload, loadMore: feed.loadMore, remove: feed.remove };
}

export type LoadUnreadRangeResult =
  | { status: "found"; message: conv.Message }
  | { status: "empty" }
  | { status: "stale" }
  | { status: "error" };

const EMPTY_CONV = {
  scope: "",
  topic: null as conv.Topic | null,
  messages: [] as conv.Message[],
  workItems: [] as conv.WorkItem[],
  runs: [] as conv.Run[],
  operations: [] as conv.Operation[],
  loading: false,
  failure: null as ApiFailure | null,
  hasEarlier: false,
  loadingEarlier: false,
  hasLater: false,
  loadingLater: false,
  loadingRange: false,
};

export function useConversation(config: ClientConfig, topicId: string | null, stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null; resetCount?: number }) {
  const scopeKey = topicId ? `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}` : "";
  const [st, setSt] = useState(() => ({ ...EMPTY_CONV, scope: scopeKey }));
  const activeSt = st.scope === scopeKey
    ? st
    : (topicId && isCatalogReady(config)
      ? { ...EMPTY_CONV, scope: scopeKey, loading: true }
      : { ...EMPTY_CONV, scope: scopeKey });
  // Each committed connection has its own cursors and callbacks, even after A → B → A.
  const rt = useMemo(() => ({
    active: false, gen: 0, windowGen: 0, readEpoch: 0, seen: 0, previousStream: stream,
    earlier: false, later: false, detached: false, windowEndSeq: 0,
    before: 0, through: null as number | null, withdrawn: new Set<string>(),
    msgs: [] as conv.Message[], runs: [] as conv.Run[], opRuns: new Set<string>(),
    syncing: null as Promise<boolean> | null,
    pending: null as "full" | "delta" | null,
    pendingSignal: undefined as AbortSignal | undefined,
    catchUp: null as number | null, evTimer: null as number | null,
  }), [config.baseUrl, config.workspaceId, config.token, topicId]);

  const setMsgs = useCallback((next: conv.Message[], patch?: Partial<typeof EMPTY_CONV>) => {
    const messages: conv.Message[] = [];
    const hidden = (i: MessageInteraction) => i.reply_message_id && rt.withdrawn.has(i.reply_message_id);
    for (const m of next) {
      if (m.topic_id !== topicId || m.withdrawn_at || rt.withdrawn.has(m.id)) continue;
      let item = m;
      // The source form also contains a copy of its reply payload.
      if (item.interactions?.some(hidden)) {
        item = { ...item, interactions: item.interactions.map((i) => (hidden(i) ? { ...i, payload: {} } : i)) };
      }
      // Redact quote previews whose target message has already been withdrawn.
      if (item.quote?.message_id && rt.withdrawn.has(item.quote.message_id)) {
        item = { ...item, quote: { withdrawn: true } };
      }
      messages.push(item);
    }
    rt.msgs = messages;
    setSt((p) => (p.scope === scopeKey
      ? { ...p, ...patch, messages, hasEarlier: rt.before > 0 }
      : { ...EMPTY_CONV, ...patch, scope: scopeKey, messages, hasEarlier: rt.before > 0 }));
  }, [rt, topicId, scopeKey]);

  const loadOps = useCallback(async (list: conv.Run[], signal?: AbortSignal) => {
    if (!isCatalogReady(config)) return [] as conv.Operation[];
    const ids = new Set(rt.opRuns);
    for (const r of list) if (OP_RUNS.has(r.state)) ids.add(r.id);
    return (await Promise.all([...ids].map((id) => conv.listOperations(config, id, signal).catch(() => [] as conv.Operation[])))).flat().sort((a, b) => (a.requested_at ?? "").localeCompare(b.requested_at ?? ""));
  }, [rt, config.baseUrl, config.workspaceId, config.token]);

  const sync = useCallback(async (mode: "full" | "delta" = "delta", signal?: AbortSignal): Promise<boolean> => {
    if (!rt.active || !isCatalogReady(config) || !topicId || signal?.aborted) return false;
    if (rt.syncing) {
      if (rt.pending !== "full") {
        rt.pending = mode;
        rt.pendingSignal = mode === "full" ? signal : undefined;
      } else if (mode === "full") {
        rt.pendingSignal = signal;
      }
      return rt.syncing;
    }
    const gen = rt.gen;
    const startWindowGen = rt.windowGen;
    const scan = async (): Promise<boolean> => {
      const nextTopic = await conv.getTopic(config, topicId, signal);
      if (gen !== rt.gen || signal?.aborted) return false;
      const detached = mode === "delta" && rt.detached;
      const windowed = mode === "full" || (!detached && rt.through === null);
      const start = windowed ? Math.max(0, nextTopic.watermark - PAGE) : (rt.through ?? 0);
      const incoming: conv.Message[] = [];
      let through = start, more = false;
      if (windowed || !detached) {
        for (let p = 0; p < MAX_PAGES; p++) {
          const page = await conv.listMessages(config, topicId, { afterSequence: through, limit: PAGE }, signal);
          if (gen !== rt.gen || signal?.aborted) return false;
          incoming.push(...page.items);
          const last = conv.scannedThrough(page, through, nextTopic.watermark);
          more = page.has_more && last > through;
          through = last;
          if (!more) break;
        }
      }
      const [workItems, runs] = await Promise.all([
        conv.listTopicWorkItems(config, topicId, signal),
        conv.listTopicRuns(config, topicId, 30, signal),
      ]);
      if (gen !== rt.gen || signal?.aborted) return false;
      const operations = await loadOps(runs, signal);
      if (gen !== rt.gen || signal?.aborted || rt.pending === "full") return false;

      if (mode === "delta" && (detached || rt.detached || rt.windowGen !== startWindowGen)) {
        if (rt.detached) {
          const windowEnd = rt.windowEndSeq || maxSeq(rt.msgs);
          rt.runs = runs;
          setSt((p) => (p.scope === scopeKey
            ? { ...p, topic: nextTopic, hasLater: nextTopic.watermark > windowEnd, workItems, runs, operations, failure: null }
            : p));
        }
        return true;
      }

      if (windowed) {
        if (rt.detached) rt.windowGen += 1;
        rt.detached = false;
        rt.windowEndSeq = 0;
        rt.before = start;
      }
      rt.through = through;
      rt.runs = runs;
      // A receipt may have arrived while the page was being fetched.
      const keep = windowed ? rt.msgs.filter((m) => m.sequence > through) : rt.msgs;
      setMsgs(mergeMsgs(keep, incoming), { topic: nextTopic, hasLater: false, workItems, runs, operations, failure: null });
      if (more && rt.catchUp === null) rt.catchUp = window.setTimeout(() => {
        rt.catchUp = null;
        if (gen === rt.gen) void sync("delta");
      }, 0);
      return true;
    };
    const runPromise = scan().catch((err) => {
      if (gen === rt.gen && !signal?.aborted) setSt((p) => (p.scope === scopeKey ? { ...p, failure: asFail(err) } : p));
      return false;
    }).then((ok) => {
      if (gen !== rt.gen) return ok;
      rt.syncing = null;
      const pending = rt.pending;
      const pendingSignal = rt.pendingSignal;
      rt.pending = null;
      rt.pendingSignal = undefined;
      if (pending) return sync(pending, pendingSignal);
      return ok;
    });
    rt.syncing = runPromise;
    return runPromise;
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, loadOps, setMsgs]);

  const loadHistory = useCallback(async (target?: number): Promise<boolean> => {
    if (!rt.active || !isCatalogReady(config) || !topicId) return false;
    if (target !== undefined && rt.msgs.some((m) => m.sequence === target)) return true;
    if (rt.earlier || !rt.before || (target !== undefined && (target <= 0 || target > rt.before))) return false;
    const gen = rt.gen, epoch = rt.readEpoch, startWindowGen = rt.windowGen;
    const current = () => gen === rt.gen && epoch === rt.readEpoch && startWindowGen === rt.windowGen;
    rt.earlier = true;
    setSt((p) => (p.scope === scopeKey ? { ...p, loadingEarlier: true } : p));
    try {
      while (rt.before > 0) {
        const end = rt.before, limit = target === undefined ? PAGE : 200;
        const after = Math.max((target ?? 1) - 1, end - limit);
        const page = await conv.listMessages(config, topicId, { afterSequence: after, toSequence: end, limit });
        if (!current() || end !== rt.before) return false;
        // The whole bounded range was scanned, including empty or withdrawn rows.
        rt.before = after;
        setMsgs(mergeMsgs(rt.msgs, page.items), { failure: null });
        if (target === undefined || after < target) break;
      }
      return rt.msgs.some((m) => m.sequence === target);
    } catch (err) {
      if (current()) setSt((p) => (p.scope === scopeKey ? { ...p, failure: asFail(err) } : p));
      return false;
    } finally {
      if (current()) {
        rt.earlier = false;
        setSt((p) => (p.scope === scopeKey ? { ...p, loadingEarlier: false } : p));
      }
    }
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs]);
  const loadEarlier = useCallback(async () => { await loadHistory(); }, [loadHistory]);
  const loadUntilSequence = useCallback((target: number) => loadHistory(target), [loadHistory]);

  const loadLater = useCallback(async () => {
    if (!rt.active || !isCatalogReady(config) || !topicId || !rt.detached || rt.later || !rt.msgs.length) return;
    const gen = rt.gen, epoch = rt.readEpoch, startWindowGen = rt.windowGen;
    const current = () => gen === rt.gen && epoch === rt.readEpoch && startWindowGen === rt.windowGen;
    rt.later = true;
    setSt((p) => (p.scope === scopeKey ? { ...p, loadingLater: true } : p));
    try {
      const curEnd = rt.windowEndSeq || maxSeq(rt.msgs);
      const page = await conv.listMessages(config, topicId, { afterSequence: curEnd, limit: PAGE });
      if (!current()) return;
      const msgs = mergeMsgs(rt.msgs, page.items);
      const nextEnd = Math.max(curEnd, maxSeq(page.items));
      const reachedEnd = !page.has_more;
      rt.windowEndSeq = reachedEnd ? 0 : nextEnd;
      if (reachedEnd) {
        rt.detached = false;
        rt.windowGen += 1;
        rt.through = nextEnd;
      }
      setMsgs(msgs, { hasLater: !reachedEnd, failure: null });
      if (reachedEnd) void sync("delta");
    } catch (err) {
      if (current()) setSt((p) => (p.scope === scopeKey ? { ...p, failure: asFail(err) } : p));
    } finally {
      if (gen === rt.gen) {
        rt.later = false;
        setSt((p) => (p.scope === scopeKey ? { ...p, loadingLater: false } : p));
      }
    }
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs, sync]);

  /** Loads the sequence window containing the first visible message after `afterSequence` without advancing the live tail cursor when detached. */
  const loadRangeAfterSequence = useCallback(async (afterSequence: number): Promise<LoadUnreadRangeResult> => {
    if (!rt.active || !isCatalogReady(config) || !topicId) return { status: "stale" };
    const coversBoundary = rt.before === 0 || (rt.msgs[0]?.sequence ?? Infinity) <= afterSequence + 1;
    if (coversBoundary) {
      const local = rt.msgs.find((x) => x.sequence > afterSequence) ?? null;
      if (local) return { status: "found", message: local };
    }
    const gen = rt.gen, epoch = rt.readEpoch, startWindowGen = rt.windowGen;
    setSt((p) => (p.scope === scopeKey ? { ...p, loadingRange: true } : p));
    try {
      const after = Math.max(0, afterSequence - RANGE_CONTEXT_BEFORE);
      const page = await conv.listMessages(config, topicId, { afterSequence: after, limit: PAGE });
      if (gen !== rt.gen || epoch !== rt.readEpoch || rt.windowGen !== startWindowGen) return { status: "stale" };
      const visibleItems = page.items.filter((x) => x.topic_id === topicId && !x.withdrawn_at && !rt.withdrawn.has(x.id));
      const firstUnread = visibleItems.find((x) => x.sequence > afterSequence) ?? null;
      if (!firstUnread) {
        return page.has_more ? { status: "error" } : { status: "empty" };
      }
      const fetchedMax = maxSeq(page.items);
      const currentMin = rt.msgs[0]?.sequence ?? Infinity;
      const connectsToLive = !rt.detached && (!page.has_more || fetchedMax >= currentMin - 1);
      if (connectsToLive) {
        const merged = mergeMsgs(rt.msgs, page.items);
        rt.detached = false;
        rt.windowEndSeq = 0;
        rt.before = after;
        setMsgs(merged, { hasLater: false, failure: null });
      } else {
        const ranged = mergeMsgs([], page.items);
        rt.windowGen += 1;
        rt.detached = page.has_more;
        rt.windowEndSeq = page.has_more ? fetchedMax : 0;
        rt.before = after;
        setMsgs(ranged, { hasLater: page.has_more, failure: null });
      }
      return { status: "found", message: firstUnread };
    } catch (err) {
      if (gen === rt.gen) setSt((p) => (p.scope === scopeKey ? { ...p, failure: asFail(err) } : p));
      return { status: "error" };
    } finally {
      if (gen === rt.gen) setSt((p) => (p.scope === scopeKey ? { ...p, loadingRange: false } : p));
    }
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs]);

  const jumpToLatest = useCallback(async (signal?: AbortSignal): Promise<boolean> => {
    if (!rt.detached) return true;
    return sync("full", signal);
  }, [rt, sync]);

  const refreshOperations = useCallback(async () => {
    if (!rt.active || !isCatalogReady(config)) return;
    const gen = rt.gen;
    const operations = await loadOps(rt.runs);
    if (gen === rt.gen) setSt((p) => (p.scope === scopeKey ? { ...p, operations } : p));
  }, [rt, config.baseUrl, config.workspaceId, config.token, scopeKey, loadOps]);

  useLayoutEffect(() => {
    const gen = ++rt.gen;
    rt.windowGen += 1;
    rt.active = true;
    rt.detached = false;
    rt.windowEndSeq = 0;
    rt.earlier = false;
    rt.later = false;
    const ready = !!topicId && isCatalogReady(config);
    setSt({ ...EMPTY_CONV, scope: scopeKey, loading: ready });
    if (ready) void sync("full").finally(() => {
      if (gen !== rt.gen) return;
      setSt((p) => (p.scope === scopeKey ? { ...p, loading: false } : p));
    });
    return () => {
      rt.active = false;
      rt.gen++;
      rt.windowGen++;
      rt.syncing = null;
      rt.pending = null;
      rt.pendingSignal = undefined;
      if (rt.catchUp !== null) window.clearTimeout(rt.catchUp);
      if (rt.evTimer !== null) window.clearTimeout(rt.evTimer);
    };
  }, [rt, topicId, scopeKey, sync]);

  useLayoutEffect(() => {
    // The initial full scan covers resets already present at mount. Later resets must queue behind it.
    const previous = rt.previousStream;
    rt.previousStream = stream;
    const reset = (stream.resetCount ?? 0) > (previous.resetCount ?? 0) ||
      (stream.resetReason && stream.resetReason !== previous.resetReason) ||
      (stream.resetReason === "cursor_ahead" && stream.cursor < rt.seen);
    if (reset) {
      // Missed withdrawals invalidate earlier snapshots, even at the same topic watermark.
      rt.readEpoch++;
      if (rt.earlier) {
        rt.earlier = false;
        setSt((p) => ({ ...p, loadingEarlier: false }));
      }
      if (rt.evTimer !== null) window.clearTimeout(rt.evTimer);
      rt.evTimer = null;
      rt.seen = 0;
      void sync(rt.detached ? "delta" : "full");
    } else if (stream.status === "open" && stream.attempts > 1 &&
      (previous.status !== "open" || previous.attempts !== stream.attempts)) {
      void sync("delta");
    }
    if (stream.cursor <= rt.seen) return;
    const fresh = stream.events.filter((e) => e.sequence > rt.seen);
    rt.seen = stream.cursor;
    let relevant = false, withdrawn = false;
    const interacted = new Set<string>();
    for (const e of fresh) {
      if (e.workspace_id && e.workspace_id !== config.workspaceId) continue;
      const sub = e.subject ?? {};
      if (sub.topic_id && sub.topic_id !== topicId) continue;
      if (sub.run_id && e.type.startsWith("operation.")) rt.opRuns.add(sub.run_id);
      if (e.type === "message.withdrawn" && sub.topic_id === topicId && sub.message_id) {
        rt.withdrawn.add(sub.message_id);
        clearDraftQuoteIfMatch(topicId, sub.message_id, { workspaceId: config.workspaceId });
        withdrawn = true;
      }
      if (e.type === "message.interacted" && sub.topic_id === topicId && sub.message_id) interacted.add(sub.message_id);
      if (sub.topic_id === topicId || e.type.startsWith("operation.")) relevant = true;
    }
    if (withdrawn) setMsgs(rt.msgs);
    if (interacted.size && isCatalogReady(config) && topicId) {
      const gen = rt.gen, epoch = rt.readEpoch, startWindowGen = rt.windowGen;
      const targetIds = rt.detached
        ? [...interacted].filter((id) => rt.msgs.some((x) => x.id === id))
        : [...interacted];
      if (targetIds.length) {
        void Promise.all(targetIds.map((id) => conv.getMessage(config, topicId, id).catch(() => null))).then((res) => {
          const messages = res.filter((x): x is conv.Message => Boolean(x));
          if (gen !== rt.gen || epoch !== rt.readEpoch || rt.windowGen !== startWindowGen || !messages.length) return;
          if (rt.detached) {
            const loadedIds = new Set(rt.msgs.map((x) => x.id));
            const inWindow = messages.filter((x) => loadedIds.has(x.id));
            if (inWindow.length) setMsgs(mergeMsgs(rt.msgs, inWindow));
          } else {
            setMsgs(mergeMsgs(rt.msgs, messages));
          }
        });
      }
    }
    if (relevant) {
      if (rt.evTimer !== null) window.clearTimeout(rt.evTimer);
      rt.evTimer = window.setTimeout(() => { rt.evTimer = null; void sync("delta"); }, 300);
    }
  }, [stream, rt, config.baseUrl, config.workspaceId, config.token, topicId, sync, setMsgs]);

  const send = useCallback(async (body: string, o?: { attachmentIds?: string[]; mentions?: string[]; clientMessageId?: string; replyToMessageId?: string; deliveryMode?: conv.MessageDeliveryMode }) => {
    if (!rt.active || !isCatalogReady(config) || !topicId) throw new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: {} });
    const gen = rt.gen, epoch = rt.readEpoch;
    const msg = await conv.postMessage(config, topicId, { body_format: "markdown", body, mentions: o?.mentions, attachment_ids: o?.attachmentIds, client_message_id: o?.clientMessageId, reply_to_message_id: o?.replyToMessageId, delivery_mode: o?.deliveryMode });
    if (gen === rt.gen && msg.topic_id === topicId) {
      if (rt.detached) void sync("full");
      else if (epoch === rt.readEpoch) setMsgs(mergeMsgs(rt.msgs, [msg]));
      else void sync("delta");
    }
    return msg;
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, setMsgs, sync]);

  const withdraw = useCallback(async (id: string) => {
    if (!rt.active || !isCatalogReady(config) || !topicId) return null;
    const gen = rt.gen;
    const w = await conv.withdrawMessage(config, topicId, id);
    clearDraftQuoteIfMatch(topicId, id, { workspaceId: config.workspaceId });
    if (gen !== rt.gen || w.topic_id !== topicId || w.id !== id) return null;
    rt.withdrawn.add(id);
    setMsgs(rt.msgs);
    void sync("delta");
    return w;
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, setMsgs, sync]);

  const submitInteraction = useCallback(async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
    if (!rt.active || !isCatalogReady(config) || !topicId) return null;
    const gen = rt.gen, epoch = rt.readEpoch;
    const r = await conv.submitMessageInteraction(config, topicId, messageId, blockId, payload);
    if (gen !== rt.gen || r.message.topic_id !== topicId) return null;
    if (rt.detached) {
      if (rt.msgs.some((x) => x.id === r.message.id)) setMsgs(mergeMsgs(rt.msgs, [r.message]));
      if (r.reply_message) setSt((p) => (p.scope === scopeKey ? { ...p, hasLater: true } : p));
      void sync("delta");
    } else if (epoch === rt.readEpoch) {
      setMsgs(mergeMsgs(rt.msgs, r.reply_message ? [r.message, r.reply_message] : [r.message]));
      void sync("delta");
    } else void sync("full");
    return r;
  }, [rt, config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs, sync]);

  const decide = useCallback(async (op: conv.Operation, decision: "approved" | "rejected", note?: string) => {
    if (!rt.active || !isCatalogReady(config)) return null;
    const gen = rt.gen;
    const u = await conv.decideOperation(config, op.id, decision, op.params_digest, note);
    if (gen === rt.gen) setSt((p) => (p.scope === scopeKey ? { ...p, operations: p.operations.map((x) => (x.id === u.id ? u : x)) } : p));
    return u;
  }, [rt, config.baseUrl, config.workspaceId, config.token, scopeKey]);

  useEffect(() => { if (!topicId) return; const onVis = () => { if (document.visibilityState !== "hidden") void refreshOperations(); }; window.addEventListener("focus", onVis); document.addEventListener("visibilitychange", onVis); return () => { window.removeEventListener("focus", onVis); document.removeEventListener("visibilitychange", onVis); }; }, [topicId, refreshOperations]);

  const presence = useMemo(() => applyPendingOperations(applyRunState(derivePresence(stream.events.filter((e) => e.subject?.topic_id === topicId)).agents, activeSt.runs), activeSt.operations, topicId), [stream.events, topicId, activeSt.runs, activeSt.operations]);
  return {
    ...activeSt,
    presence,
    loading: useMinimumVisible(activeSt.loading),
    loadingEarlier: useMinimumVisible(activeSt.loadingEarlier),
    loadingLater: useMinimumVisible(activeSt.loadingLater),
    actions: { send, withdraw, submitInteraction, decide, sync, refreshOperations, loadEarlier, loadLater, loadRangeAfterSequence, jumpToLatest, loadUntilSequence },
  };
}
