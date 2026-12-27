import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ClientConfig } from "@/lib/api";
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
  const feed = useCursorFeed<conv.Topic>(`${config.baseUrl}|${config.workspaceId}|${config.token}|${running ? "running" : "all"}`, isCatalogReady(config), async (cursor) => { const p = await conv.listTopics(config, { limit: 50, ...(cursor ? { cursor } : {}), running: running || undefined }); return { items: p.items, nextCursor: p.next_cursor ?? null, hasMore: p.has_more }; }, { replaceOnRefresh: running, rawFailure: true });
  useEffect(() => { if (streamCursor <= seenRef.current) return; seenRef.current = streamCursor; if (!events.some((e) => e.subject?.topic_id)) return; const t = window.setTimeout(() => void feed.reload(), 600); return () => window.clearTimeout(t); }, [events, streamCursor, feed.reload]);
  return { topics: feed.items, loading: useMinimumVisible(feed.loading), failure: feed.failure, hasMore: feed.hasMore, loadingMore: useMinimumVisible(feed.loadingMore), reload: feed.reload, loadMore: feed.loadMore, remove: feed.remove };
}

export type LoadUnreadRangeResult =
  | { status: "found"; message: conv.Message }
  | { status: "empty" }
  | { status: "stale" }
  | { status: "error" };

const EMPTY_CONV = {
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

export function useConversation(config: ClientConfig, topicId: string | null, stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null }) {
  const [st, setSt] = useState(EMPTY_CONV);
  const rt = useRef({
    msgs: [] as conv.Message[],
    runs: [] as conv.Run[],
    gen: 0,
    windowGen: 0,
    seen: 0,
    opRuns: new Set<string>(),
    earlier: false,
    later: false,
    detached: false,
    windowEndSeq: 0,
    hasEarlier: false,
    inFlight: 0,
    initDone: false,
    catchUp: null as number | null,
    evTimer: null as number | null,
    sync: null as ((m?: "full" | "delta", signal?: AbortSignal) => Promise<boolean>) | null,
  });
  rt.current.msgs = st.messages;
  rt.current.runs = st.runs;
  rt.current.hasEarlier = st.hasEarlier;
  const setMsgs = useCallback((next: conv.Message[], patch?: Partial<typeof EMPTY_CONV>) => {
    rt.current.msgs = next;
    if (patch?.hasEarlier !== undefined) rt.current.hasEarlier = patch.hasEarlier;
    setSt((p) => ({ ...p, ...patch, messages: next }));
  }, []);

  const loadOps = useCallback(async (list: conv.Run[], signal?: AbortSignal) => {
    if (!isCatalogReady(config)) return [] as conv.Operation[];
    const ids = new Set<string>(rt.current.opRuns); for (const r of list) if (OP_RUNS.has(r.state)) ids.add(r.id);
    return (await Promise.all([...ids].map((id) => conv.listOperations(config, id, signal).catch(() => [] as conv.Operation[])))).flat().sort((a, b) => (a.requested_at ?? "").localeCompare(b.requested_at ?? ""));
  }, [config.baseUrl, config.workspaceId, config.token]);

  const sync = useCallback(async (mode: "full" | "delta" = "delta", signal?: AbortSignal): Promise<boolean> => {
    if (!isCatalogReady(config) || !topicId || signal?.aborted) return false;
    const gen = rt.current.gen;
    const startWindowGen = rt.current.windowGen;
    rt.current.inFlight += 1;
    try {
      const nextTopic = await conv.getTopic(config, topicId, signal);
      if (gen !== rt.current.gen || signal?.aborted) return false;
      const detached = mode === "delta" && rt.current.detached;
      const windowed = mode === "full" || (!detached && !rt.current.msgs.length);
      let incoming: conv.Message[] = [], more = false;
      let windowAfter = 0;
      if (windowed) {
        windowAfter = Math.max(0, nextTopic.watermark - PAGE);
        incoming = (await conv.listMessages(config, topicId, { afterSequence: windowAfter, limit: PAGE }, signal)).items;
      } else if (!detached) {
        for (let p = 0, cur = maxSeq(rt.current.msgs); p < MAX_PAGES; p++) {
          const r = await conv.listMessages(config, topicId, { afterSequence: cur, limit: PAGE }, signal);
          incoming = incoming.concat(r.items);
          const last = maxSeq(r.items);
          more = r.has_more && last > cur;
          if (!more) break;
          cur = last;
        }
      }
      const [workItems, runs] = await Promise.all([
        conv.listTopicWorkItems(config, topicId, signal),
        conv.listTopicRuns(config, topicId, 30, signal),
      ]);
      const operations = await loadOps(runs, signal);
      if (gen !== rt.current.gen || signal?.aborted) return false;

      if (mode === "delta" && (detached || rt.current.detached || rt.current.windowGen !== startWindowGen)) {
        if (rt.current.detached) {
          const windowEnd = rt.current.windowEndSeq || maxSeq(rt.current.msgs);
          setSt((p) => ({ ...p, topic: nextTopic, hasLater: nextTopic.watermark > windowEnd, workItems, runs, operations, failure: null }));
        }
        return true;
      }

      if (windowed) {
        if (rt.current.detached) rt.current.windowGen += 1;
        rt.current.detached = false;
        rt.current.windowEndSeq = 0;
      }
      const messages = windowed ? mergeMsgs([], incoming) : mergeMsgs(rt.current.msgs, incoming);
      const hasEarlier = windowed
        ? windowAfter > 0 && (messages[0]?.sequence ?? 0) > 1
        : rt.current.hasEarlier && (messages[0]?.sequence ?? 0) > 1;
      setMsgs(messages, { topic: nextTopic, hasEarlier, hasLater: false, workItems, runs, operations, failure: null });
      if (more) { if (rt.current.catchUp !== null) window.clearTimeout(rt.current.catchUp); rt.current.catchUp = window.setTimeout(() => { rt.current.catchUp = null; if (gen === rt.current.gen) void rt.current.sync?.("delta"); }, 0); }
      return true;
    } catch (err) {
      if (gen === rt.current.gen && !signal?.aborted) setSt((p) => ({ ...p, failure: asFail(err) }));
      return false;
    } finally { rt.current.inFlight -= 1; }
  }, [config.baseUrl, config.workspaceId, config.token, topicId, loadOps, setMsgs]);
  rt.current.sync = sync;

  const runEarlier = useCallback(async <R,>(fn: (gen: number) => Promise<R>, fb: R): Promise<R> => {
    const gen = rt.current.gen; rt.current.earlier = true; setSt((p) => ({ ...p, loadingEarlier: true }));
    try { return await fn(gen); } catch (err) { if (gen === rt.current.gen) setSt((p) => ({ ...p, failure: asFail(err) })); return fb; }
    finally { rt.current.earlier = false; setSt((p) => ({ ...p, loadingEarlier: false })); }
  }, []);

  const loadEarlier = useCallback(async () => {
    const oldest = rt.current.msgs[0]?.sequence ?? 0;
    if (!isCatalogReady(config) || !topicId || rt.current.earlier || !rt.current.msgs.length) return;
    if (oldest <= 1) { setSt((p) => ({ ...p, hasEarlier: false })); return; }
    const startWindowGen = rt.current.windowGen;
    await runEarlier(async (gen) => {
      const after = Math.max(0, oldest - 1 - PAGE);
      const page = await conv.listMessages(config, topicId, { afterSequence: after, toSequence: oldest - 1, limit: PAGE });
      if (gen === rt.current.gen && rt.current.windowGen === startWindowGen) {
        const msgs = mergeMsgs(rt.current.msgs, page.items);
        setMsgs(msgs, { hasEarlier: after > 0 && (msgs[0]?.sequence ?? 0) > 1, failure: null });
      }
    }, undefined);
  }, [config.baseUrl, config.workspaceId, config.token, topicId, runEarlier, setMsgs]);

  const loadLater = useCallback(async () => {
    if (!isCatalogReady(config) || !topicId || !rt.current.detached || rt.current.later || !rt.current.msgs.length) return;
    const gen = rt.current.gen;
    const startWindowGen = rt.current.windowGen;
    rt.current.later = true;
    setSt((p) => ({ ...p, loadingLater: true }));
    try {
      const curEnd = rt.current.windowEndSeq || maxSeq(rt.current.msgs);
      const page = await conv.listMessages(config, topicId, { afterSequence: curEnd, limit: PAGE });
      if (gen !== rt.current.gen || rt.current.windowGen !== startWindowGen) return;
      const msgs = mergeMsgs(rt.current.msgs, page.items);
      const nextEnd = Math.max(curEnd, maxSeq(page.items));
      const reachedEnd = !page.has_more;
      rt.current.windowEndSeq = reachedEnd ? 0 : nextEnd;
      if (reachedEnd) {
        rt.current.detached = false;
        rt.current.windowGen += 1;
      }
      setMsgs(msgs, { hasLater: !reachedEnd, failure: null });
      if (reachedEnd) void rt.current.sync?.("delta");
    } catch (err) {
      if (gen === rt.current.gen) setSt((p) => ({ ...p, failure: asFail(err) }));
    } finally {
      rt.current.later = false;
      setSt((p) => ({ ...p, loadingLater: false }));
    }
  }, [config.baseUrl, config.workspaceId, config.token, topicId, setMsgs]);

  /** Loads the sequence window containing the first visible message after `afterSequence` without advancing the live tail cursor when detached. */
  const loadRangeAfterSequence = useCallback(async (afterSequence: number): Promise<LoadUnreadRangeResult> => {
    if (!isCatalogReady(config) || !topicId) return { status: "stale" };
    const cur = rt.current.msgs;
    const coversBoundary = !rt.current.hasEarlier || (cur[0]?.sequence ?? Infinity) <= afterSequence + 1;
    if (coversBoundary) {
      const local = cur.find((x) => x.sequence > afterSequence) ?? null;
      if (local) return { status: "found", message: local };
    }
    const gen = rt.current.gen;
    const startWindowGen = rt.current.windowGen;
    setSt((p) => ({ ...p, loadingRange: true }));
    try {
      const after = Math.max(0, afterSequence - RANGE_CONTEXT_BEFORE);
      const page = await conv.listMessages(config, topicId, { afterSequence: after, limit: PAGE });
      if (gen !== rt.current.gen || rt.current.windowGen !== startWindowGen) return { status: "stale" };
      const firstUnread = page.items.find((x) => x.sequence > afterSequence) ?? null;
      if (!firstUnread) {
        return page.has_more ? { status: "error" } : { status: "empty" };
      }
      const fetchedMax = maxSeq(page.items);
      const currentMin = rt.current.msgs[0]?.sequence ?? Infinity;
      const connectsToLive = !rt.current.detached && (!page.has_more || fetchedMax >= currentMin - 1);
      if (connectsToLive) {
        const merged = mergeMsgs(rt.current.msgs, page.items);
        rt.current.detached = false;
        rt.current.windowEndSeq = 0;
        setMsgs(merged, {
          hasEarlier: after > 0 && (merged[0]?.sequence ?? 0) > 1,
          hasLater: false,
          failure: null,
        });
      } else {
        const ranged = mergeMsgs([], page.items);
        rt.current.windowGen += 1;
        rt.current.detached = page.has_more;
        rt.current.windowEndSeq = page.has_more ? fetchedMax : 0;
        setMsgs(ranged, {
          hasEarlier: after > 0 && (ranged[0]?.sequence ?? 0) > 1,
          hasLater: page.has_more,
          failure: null,
        });
      }
      return { status: "found", message: firstUnread };
    } catch (err) {
      if (gen === rt.current.gen) setSt((p) => ({ ...p, failure: asFail(err) }));
      return { status: "error" };
    } finally {
      if (gen === rt.current.gen) setSt((p) => ({ ...p, loadingRange: false }));
    }
  }, [config.baseUrl, config.workspaceId, config.token, topicId, setMsgs]);

  const jumpToLatest = useCallback(async (signal?: AbortSignal): Promise<boolean> => {
    if (!rt.current.detached) return true;
    return sync("full", signal);
  }, [sync]);

  const loadUntilSequence = useCallback(async (target: number): Promise<boolean> => {
    const cur = rt.current.msgs;
    if (!isCatalogReady(config) || !topicId || target <= 0) return false;
    if (cur.some((x) => x.sequence === target)) return true;
    if (cur.length && (cur[0]?.sequence ?? 0) <= target) return false;
    return runEarlier(async (gen) => {
      for (let cursor = (rt.current.msgs[0]?.sequence ?? 0) - 1; cursor >= target;) {
        const after = Math.max(target - 1, cursor - 200), page = await conv.listMessages(config, topicId, { afterSequence: after, toSequence: cursor, limit: 200 });
        if (gen !== rt.current.gen) return false;
        if (page.items.length) { const m = mergeMsgs(rt.current.msgs, page.items); setMsgs(m, { hasEarlier: after > 0 && (m[0]?.sequence ?? 0) > 1 }); } else if (after === 0) setSt((p) => ({ ...p, hasEarlier: false }));
        if (rt.current.msgs.some((x) => x.sequence === target)) return true;
        if (after <= target - 1 || after <= 0) break; cursor = after;
      }
      return rt.current.msgs.some((x) => x.sequence === target);
    }, false);
  }, [config.baseUrl, config.workspaceId, config.token, topicId, runEarlier, setMsgs]);

  const refreshOperations = useCallback(async () => { if (isCatalogReady(config)) try { const ops = await loadOps(rt.current.runs); setSt((p) => ({ ...p, operations: ops })); } catch { /* Keep */ } }, [config.baseUrl, config.workspaceId, config.token, loadOps]);

  useEffect(() => {
    const gen = ++rt.current.gen;
    rt.current.windowGen += 1;
    rt.current.msgs = [];
    rt.current.seen = 0;
    rt.current.opRuns = new Set();
    rt.current.earlier = false;
    rt.current.later = false;
    rt.current.detached = false;
    rt.current.windowEndSeq = 0;
    rt.current.hasEarlier = false;
    if (!topicId || !isCatalogReady(config)) { setSt(EMPTY_CONV); return; }
    rt.current.initDone = false; setSt({ ...EMPTY_CONV, loading: true });
    void sync("full").finally(() => { if (gen === rt.current.gen) { rt.current.initDone = true; setSt((p) => ({ ...p, loading: false })); } });
    return () => { if (rt.current.catchUp !== null) { window.clearTimeout(rt.current.catchUp); rt.current.catchUp = null; } if (rt.current.evTimer !== null) { window.clearTimeout(rt.current.evTimer); rt.current.evTimer = null; } };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [topicId, sync]);

  useEffect(() => {
    if (stream.status === "open" && topicId && isCatalogReady(config) && rt.current.initDone && !rt.current.inFlight && (stream.attempts > 1 || stream.resetReason)) {
      void sync(stream.resetReason && !rt.current.detached ? "full" : "delta");
    }
  }, [stream.status, stream.attempts, stream.resetReason, topicId, config, sync]);

  useEffect(() => {
    if (stream.cursor <= rt.current.seen) return;
    const fresh = stream.events.filter((e) => e.sequence > rt.current.seen); rt.current.seen = stream.cursor;
    let relevant = false; const withdrawn = new Set<string>(), interacted = new Set<string>();
    for (const e of fresh) {
      const sub = e.subject ?? {}; if (sub.topic_id && sub.topic_id !== topicId) continue;
      if (sub.run_id && e.type.startsWith("operation.")) rt.current.opRuns.add(sub.run_id);
      if (e.type === "message.withdrawn" && sub.topic_id === topicId && sub.message_id) withdrawn.add(sub.message_id);
      if (e.type === "message.interacted" && sub.topic_id === topicId && sub.message_id) interacted.add(sub.message_id);
      if (sub.topic_id === topicId || e.type.startsWith("operation.")) relevant = true;
    }
    if (withdrawn.size) setMsgs(rt.current.msgs.filter((x) => !withdrawn.has(x.id)));
    if (interacted.size && isCatalogReady(config) && topicId) {
      const gen = rt.current.gen;
      const startWindowGen = rt.current.windowGen;
      const targetIds = rt.current.detached
        ? [...interacted].filter((id) => rt.current.msgs.some((x) => x.id === id))
        : [...interacted];
      if (targetIds.length) {
        void Promise.all(targetIds.map((id) => conv.getMessage(config, topicId, id).catch(() => null))).then((res) => {
          if (gen !== rt.current.gen || rt.current.windowGen !== startWindowGen) return;
          const valid = res.filter((x): x is conv.Message => Boolean(x));
          if (!valid.length) return;
          if (rt.current.detached) {
            const loadedIds = new Set(rt.current.msgs.map((x) => x.id));
            const inWindow = valid.filter((x) => loadedIds.has(x.id));
            if (inWindow.length) setMsgs(mergeMsgs(rt.current.msgs, inWindow));
          } else {
            setMsgs(mergeMsgs(rt.current.msgs, valid));
          }
        });
      }
    }
    if (relevant) { if (rt.current.evTimer !== null) window.clearTimeout(rt.current.evTimer); rt.current.evTimer = window.setTimeout(() => { rt.current.evTimer = null; void sync("delta"); }, 300); }
  }, [stream.events, stream.cursor, topicId, sync, setMsgs]);

  const send = useCallback(async (body: string, o?: { attachmentIds?: string[]; mentions?: string[]; clientMessageId?: string; deliveryMode?: conv.MessageDeliveryMode }) => {
    if (!isCatalogReady(config) || !topicId) throw new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: {} });
    const msg = await conv.postMessage(config, topicId, { body_format: "markdown", body, mentions: o?.mentions, attachment_ids: o?.attachmentIds, client_message_id: o?.clientMessageId, delivery_mode: o?.deliveryMode });
    if (rt.current.detached) {
      void sync("full");
    } else {
      setSt((p) => ({ ...p, messages: mergeMsgs(p.messages, [msg]) }));
    }
    return msg;
  }, [config.baseUrl, config.workspaceId, config.token, topicId, sync]);
  const withdraw = useCallback(async (id: string) => { if (!isCatalogReady(config) || !topicId) return null; const w = await conv.withdrawMessage(config, topicId, id); setMsgs(rt.current.msgs.filter((x) => !x.id || x.id !== id)); void rt.current.sync?.("delta"); return w; }, [config.baseUrl, config.workspaceId, config.token, topicId, setMsgs]);
  const submitInteraction = useCallback(async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
    if (!isCatalogReady(config) || !topicId) return null;
    const r = await conv.submitMessageInteraction(config, topicId, messageId, blockId, payload);
    if (rt.current.detached) {
      const inWindow = rt.current.msgs.some((x) => x.id === r.message.id);
      if (inWindow) setMsgs(mergeMsgs(rt.current.msgs, [r.message]));
      if (r.reply_message) setSt((p) => ({ ...p, hasLater: true }));
    } else {
      setMsgs(mergeMsgs(rt.current.msgs, r.reply_message ? [r.message, r.reply_message] : [r.message]));
    }
    void rt.current.sync?.("delta");
    return r;
  }, [config.baseUrl, config.workspaceId, config.token, topicId, setMsgs]);
  const decide = useCallback(async (op: conv.Operation, decision: "approved" | "rejected", note?: string) => { if (!isCatalogReady(config)) return null; const u = await conv.decideOperation(config, op.id, decision, op.params_digest, note); setSt((p) => ({ ...p, operations: p.operations.map((x) => (x.id === u.id ? u : x)) })); return u; }, [config.baseUrl, config.workspaceId, config.token]);

  useEffect(() => { if (!topicId) return; const onVis = () => { if (document.visibilityState !== "hidden") void refreshOperations(); }; window.addEventListener("focus", onVis); document.addEventListener("visibilitychange", onVis); return () => { window.removeEventListener("focus", onVis); document.removeEventListener("visibilitychange", onVis); }; }, [topicId, refreshOperations]);

  const presence = useMemo(() => applyPendingOperations(applyRunState(derivePresence(stream.events.filter((e) => e.subject?.topic_id === topicId)).agents, st.runs), st.operations, topicId), [stream.events, topicId, st.runs, st.operations]);
  return {
    ...st,
    presence,
    loading: useMinimumVisible(st.loading),
    loadingEarlier: useMinimumVisible(st.loadingEarlier),
    loadingLater: useMinimumVisible(st.loadingLater),
    actions: { send, withdraw, submitInteraction, decide, sync, refreshOperations, loadEarlier, loadLater, loadRangeAfterSequence, jumpToLatest, loadUntilSequence },
  };
}
