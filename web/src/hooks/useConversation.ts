import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ClientConfig } from "@/lib/api";
import * as conv from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { derivePresence, type PresenceEntry } from "@/lib/presence";
import { isCatalogReady, useCursorFeed } from "./useAsyncResource";
import { useMinimumVisible } from "./useMinimumVisible";

const PAGE = 100, MAX_PAGES = 10, ACTIVE_RUNS = new Set(["queued", "leased", "running", "waiting"]), OP_RUNS = new Set(["waiting", "unknown", "running", "failed"]);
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

const EMPTY_CONV = { scope: "", topic: null as conv.Topic | null, messages: [] as conv.Message[], workItems: [] as conv.WorkItem[], runs: [] as conv.Run[], operations: [] as conv.Operation[], loading: false, failure: null as ApiFailure | null, hasEarlier: false, loadingEarlier: false };

export function useConversation(config: ClientConfig, topicId: string | null, stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null }) {
  const scopeKey = topicId ? `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}` : "";
  const [st, setSt] = useState(() => ({ ...EMPTY_CONV, scope: scopeKey }));
  const activeSt = st.scope === scopeKey
    ? st
    : (topicId && isCatalogReady(config)
      ? { ...EMPTY_CONV, scope: scopeKey, loading: true }
      : { ...EMPTY_CONV, scope: scopeKey });
  const rt = useRef({ scope: scopeKey, msgs: [] as conv.Message[], runs: [] as conv.Run[], gen: 0, seen: 0, opRuns: new Set<string>(), earlier: false, inFlight: 0, initDone: false, catchUp: null as number | null, evTimer: null as number | null, sync: null as ((m?: "full" | "delta") => Promise<void>) | null });
  rt.current.msgs = activeSt.messages; rt.current.runs = activeSt.runs;
  const setMsgs = useCallback((next: conv.Message[], patch?: Partial<typeof EMPTY_CONV>, expectedGen?: number) => {
    if (expectedGen !== undefined && expectedGen !== rt.current.gen) return;
    rt.current.msgs = next;
    setSt((p) => (p.scope === rt.current.scope ? { ...p, ...patch, messages: next } : { ...EMPTY_CONV, ...patch, scope: rt.current.scope, messages: next }));
  }, []);

  const loadOps = useCallback(async (list: conv.Run[]) => {
    if (!isCatalogReady(config)) return [] as conv.Operation[];
    const ids = new Set<string>(rt.current.opRuns); for (const r of list) if (OP_RUNS.has(r.state)) ids.add(r.id);
    return (await Promise.all([...ids].map((id) => conv.listOperations(config, id).catch(() => [] as conv.Operation[])))).flat().sort((a, b) => (a.requested_at ?? "").localeCompare(b.requested_at ?? ""));
  }, [config.baseUrl, config.workspaceId, config.token]);

  const sync = useCallback(async (mode: "full" | "delta" = "delta") => {
    if (!isCatalogReady(config) || !topicId) return;
    const gen = rt.current.gen; rt.current.inFlight += 1;
    try {
      const nextTopic = await conv.getTopic(config, topicId), windowed = mode === "full" || !rt.current.msgs.length;
      let incoming: conv.Message[] = [], more = false;
      if (windowed) incoming = (await conv.listMessages(config, topicId, { afterSequence: Math.max(0, nextTopic.watermark - PAGE), limit: PAGE })).items;
      else for (let p = 0, cur = maxSeq(rt.current.msgs); p < MAX_PAGES; p++) { const r = await conv.listMessages(config, topicId, { afterSequence: cur, limit: PAGE }); incoming = incoming.concat(r.items); const last = maxSeq(r.items); more = r.has_more && last > cur; if (!more) break; cur = last; }
      const [workItems, runs] = await Promise.all([conv.listTopicWorkItems(config, topicId), conv.listTopicRuns(config, topicId, 30)]);
      const operations = await loadOps(runs); if (gen !== rt.current.gen) return;
      const messages = windowed ? mergeMsgs([], incoming) : mergeMsgs(rt.current.msgs, incoming);
      setMsgs(messages, { topic: nextTopic, hasEarlier: (messages[0]?.sequence ?? 0) > 1, workItems, runs, operations, failure: null }, gen);
      if (more) { if (rt.current.catchUp !== null) window.clearTimeout(rt.current.catchUp); rt.current.catchUp = window.setTimeout(() => { rt.current.catchUp = null; if (gen === rt.current.gen) void rt.current.sync?.("delta"); }, 0); }
    } catch (err) { if (gen === rt.current.gen) setSt((p) => (p.scope === rt.current.scope ? { ...p, failure: asFail(err) } : p)); } finally { rt.current.inFlight -= 1; }
  }, [config.baseUrl, config.workspaceId, config.token, topicId, loadOps, setMsgs]);
  rt.current.sync = sync;

  const runEarlier = useCallback(async <R,>(fn: (gen: number) => Promise<R>, fb: R): Promise<R> => {
    const gen = rt.current.gen; rt.current.earlier = true; setSt((p) => (p.scope === rt.current.scope ? { ...p, loadingEarlier: true } : p));
    try { return await fn(gen); } catch (err) { if (gen === rt.current.gen) setSt((p) => (p.scope === rt.current.scope ? { ...p, failure: asFail(err) } : p)); return fb; }
    finally { rt.current.earlier = false; if (gen === rt.current.gen) setSt((p) => (p.scope === rt.current.scope ? { ...p, loadingEarlier: false } : p)); }
  }, []);

  const loadEarlier = useCallback(async () => {
    const oldest = rt.current.msgs[0]?.sequence ?? 0;
    if (!isCatalogReady(config) || !topicId || rt.current.earlier || !rt.current.msgs.length) return;
    if (oldest <= 1) { setSt((p) => (p.scope === scopeKey ? { ...p, hasEarlier: false } : p)); return; }
    await runEarlier(async (gen) => {
      const page = await conv.listMessages(config, topicId, { afterSequence: Math.max(0, oldest - 1 - PAGE), limit: PAGE });
      if (gen === rt.current.gen) { const msgs = mergeMsgs(rt.current.msgs, page.items); setMsgs(msgs, { hasEarlier: (msgs[0]?.sequence ?? 0) > 1, failure: null }, gen); }
    }, undefined);
  }, [config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, runEarlier, setMsgs]);

  const loadUntilSequence = useCallback(async (target: number): Promise<boolean> => {
    const cur = rt.current.msgs;
    if (!isCatalogReady(config) || !topicId || target <= 0) return false;
    if (cur.some((x) => x.sequence === target)) return true;
    if (cur.length && (cur[0]?.sequence ?? 0) <= target) return false;
    return runEarlier(async (gen) => {
      for (let cursor = (rt.current.msgs[0]?.sequence ?? 0) - 1; cursor >= target;) {
        const after = Math.max(target - 1, cursor - 200), page = await conv.listMessages(config, topicId, { afterSequence: after, toSequence: cursor, limit: 200 });
        if (gen !== rt.current.gen) return false;
        if (page.items.length) { const m = mergeMsgs(rt.current.msgs, page.items); setMsgs(m, { hasEarlier: after > 0 && (m[0]?.sequence ?? 0) > 1 }, gen); } else if (after === 0) setSt((p) => (p.scope === scopeKey ? { ...p, hasEarlier: false } : p));
        if (rt.current.msgs.some((x) => x.sequence === target)) return true;
        if (after <= target - 1 || after <= 0) break; cursor = after;
      }
      return rt.current.msgs.some((x) => x.sequence === target);
    }, false);
  }, [config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, runEarlier, setMsgs]);

  const refreshOperations = useCallback(async () => {
    if (!isCatalogReady(config)) return;
    const gen = rt.current.gen;
    const targetScope = scopeKey;
    try {
      const ops = await loadOps(rt.current.runs);
      if (gen === rt.current.gen && rt.current.scope === targetScope) {
        setSt((p) => (p.scope === targetScope ? { ...p, operations: ops } : p));
      }
    } catch { /* Keep */ }
  }, [config.baseUrl, config.workspaceId, config.token, scopeKey, loadOps]);

  useEffect(() => {
    const gen = ++rt.current.gen;
    rt.current.scope = scopeKey;
    rt.current.msgs = []; rt.current.seen = 0; rt.current.opRuns = new Set(); rt.current.earlier = false;
    if (!topicId || !isCatalogReady(config)) { setSt({ ...EMPTY_CONV, scope: scopeKey }); return; }
    rt.current.initDone = false; setSt({ ...EMPTY_CONV, scope: scopeKey, loading: true });
    void sync("full").finally(() => { if (gen === rt.current.gen) { rt.current.initDone = true; setSt((p) => (p.scope === scopeKey ? { ...p, loading: false } : p)); } });
    return () => { if (rt.current.catchUp !== null) { window.clearTimeout(rt.current.catchUp); rt.current.catchUp = null; } if (rt.current.evTimer !== null) { window.clearTimeout(rt.current.evTimer); rt.current.evTimer = null; } };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [topicId, sync]);

  useEffect(() => { if (stream.status === "open" && topicId && isCatalogReady(config) && rt.current.initDone && !rt.current.inFlight && (stream.attempts > 1 || stream.resetReason)) void sync(stream.resetReason ? "full" : "delta"); }, [stream.status, stream.attempts, stream.resetReason, topicId, config, sync]);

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
    if (withdrawn.size) setMsgs(rt.current.msgs.filter((x) => !withdrawn.has(x.id)), undefined, rt.current.gen);
    if (interacted.size && isCatalogReady(config) && topicId) {
      const gen = rt.current.gen;
      void Promise.all([...interacted].map((id) => conv.getMessage(config, topicId, id).catch(() => null))).then((res) => { if (gen === rt.current.gen) { const v = res.filter((x): x is conv.Message => Boolean(x)); if (v.length) setMsgs(mergeMsgs(rt.current.msgs, v), undefined, gen); } });
    }
    if (relevant) { if (rt.current.evTimer !== null) window.clearTimeout(rt.current.evTimer); rt.current.evTimer = window.setTimeout(() => { rt.current.evTimer = null; void sync("delta"); }, 300); }
  }, [stream.events, stream.cursor, topicId, sync, setMsgs]);

  const send = useCallback(async (body: string, o?: { attachmentIds?: string[]; mentions?: string[]; clientMessageId?: string; deliveryMode?: conv.MessageDeliveryMode }) => {
    if (!isCatalogReady(config) || !topicId) throw new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: {} });
    const gen = rt.current.gen;
    const targetScope = scopeKey;
    const msg = await conv.postMessage(config, topicId, { body_format: "markdown", body, mentions: o?.mentions, attachment_ids: o?.attachmentIds, client_message_id: o?.clientMessageId, delivery_mode: o?.deliveryMode });
    if (gen === rt.current.gen && rt.current.scope === targetScope) {
      setSt((p) => (p.scope === targetScope ? { ...p, messages: mergeMsgs(p.messages, [msg]) } : p));
    }
    return msg;
  }, [config.baseUrl, config.workspaceId, config.token, topicId, scopeKey]);

  const withdraw = useCallback(async (id: string) => {
    if (!isCatalogReady(config) || !topicId) return null;
    const gen = rt.current.gen;
    const targetScope = scopeKey;
    const w = await conv.withdrawMessage(config, topicId, id);
    if (gen === rt.current.gen && rt.current.scope === targetScope) {
      setMsgs(rt.current.msgs.filter((x) => x.id !== id), undefined, gen);
      void rt.current.sync?.("delta");
    }
    return w;
  }, [config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs]);

  const submitInteraction = useCallback(async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
    if (!isCatalogReady(config) || !topicId) return null;
    const gen = rt.current.gen;
    const targetScope = scopeKey;
    const r = await conv.submitMessageInteraction(config, topicId, messageId, blockId, payload);
    if (gen === rt.current.gen && rt.current.scope === targetScope) {
      setMsgs(mergeMsgs(rt.current.msgs, r.reply_message ? [r.message, r.reply_message] : [r.message]), undefined, gen);
      void rt.current.sync?.("delta");
    }
    return r;
  }, [config.baseUrl, config.workspaceId, config.token, topicId, scopeKey, setMsgs]);

  const decide = useCallback(async (op: conv.Operation, decision: "approved" | "rejected", note?: string) => {
    if (!isCatalogReady(config)) return null;
    const gen = rt.current.gen;
    const targetScope = scopeKey;
    const u = await conv.decideOperation(config, op.id, decision, op.params_digest, note);
    if (gen === rt.current.gen && rt.current.scope === targetScope) {
      setSt((p) => (p.scope === targetScope ? { ...p, operations: p.operations.map((x) => (x.id === u.id ? u : x)) } : p));
    }
    return u;
  }, [config.baseUrl, config.workspaceId, config.token, scopeKey]);

  useEffect(() => { if (!topicId) return; const onVis = () => { if (document.visibilityState !== "hidden") void refreshOperations(); }; window.addEventListener("focus", onVis); document.addEventListener("visibilitychange", onVis); return () => { window.removeEventListener("focus", onVis); document.removeEventListener("visibilitychange", onVis); }; }, [topicId, refreshOperations]);

  const presence = useMemo(() => applyPendingOperations(applyRunState(derivePresence(stream.events.filter((e) => e.subject?.topic_id === topicId)).agents, activeSt.runs), activeSt.operations, topicId), [stream.events, topicId, activeSt.runs, activeSt.operations]);
  return { ...activeSt, presence, loading: useMinimumVisible(activeSt.loading), loadingEarlier: useMinimumVisible(activeSt.loadingEarlier), actions: { send, withdraw, submitInteraction, decide, sync, refreshOperations, loadEarlier, loadUntilSequence } };
}
