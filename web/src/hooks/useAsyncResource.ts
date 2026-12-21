import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ClientConfig, PageMeta } from "@/lib/api";
import { desktopLiveStageBridge, type DesktopLiveStageStatus } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { readStorage, removeStorage, writeStorage } from "@/lib/storage";
import { useMinimumVisible } from "./useMinimumVisible";
import { usePagedList } from "./usePagedList";
import { toApiFailure, useResource, type ResourceState } from "./useResourceCore";

export { toApiFailure, useResource, type ResourceState };
export interface LiveResourceState<T> extends ResourceState<T> { setData: Dispatch<SetStateAction<T | null>>; }
export interface BotStreamSource { events: EventEnvelope[]; cursor?: number; resetReason?: string | null; resetCount?: number; }
export interface WsResourceOptions<T> { enabled?: boolean; pollMs?: number; pollWhen?: (data: T | null) => boolean; notFound?: T; }

export const catalogKey = (c: ClientConfig, s = "") => `${c.baseUrl}|${c.workspaceId ?? ""}|${c.token ? "t" : ""}|${s}`;
export const isCatalogReady = (c: ClientConfig): c is ClientConfig & { workspaceId: string; token: string } => Boolean(c.workspaceId && c.token);
export const lsGet = (k: string): string | null => readStorage(k);
export const lsSet = (k: string, v: string | null) => (v === null ? removeStorage(k) : writeStorage(k, v));
export function findScrollParent(el: HTMLElement | null): HTMLElement | null {
  for (let cur = el?.parentElement ?? null; cur; cur = cur.parentElement) if (/^(auto|scroll)$/.test(window.getComputedStyle(cur).overflowY)) return cur;
  return null;
}

export function useWsResource<T>(c: ClientConfig, suffix: string, load: (ws: string, s: AbortSignal) => Promise<T>, arg: boolean | WsResourceOptions<T> = true): ResourceState<T> {
  const o: WsResourceOptions<T> = typeof arg === "boolean" ? { enabled: arg } : arg, ready = isCatalogReady(c) && (o.enabled ?? true), ws = c.workspaceId ?? "";
  const state = useResource<T>(catalogKey(c, suffix), async (sig) => {
    try { return await load(ws, sig); }
    catch (err) { if ("notFound" in o && (err as { code?: string } | null)?.code === "not_found") return o.notFound as T; throw err; }
  }, ready);
  const ref = useRef({ data: state.data, pollWhen: o.pollWhen }); ref.current = { data: state.data, pollWhen: o.pollWhen };
  useEffect(() => {
    if (!ready || !o.pollMs || o.pollMs <= 0) return;
    const t = setInterval(() => { if ((typeof document === "undefined" || document.visibilityState !== "hidden") && (!ref.current.pollWhen || ref.current.pollWhen(ref.current.data))) state.reload(); }, o.pollMs);
    return () => clearInterval(t);
  }, [ready, o.pollMs, state.reload]);
  return state;
}

export const useWsPaged = <T,>(c: ClientConfig, suffix: string, load: (ws: string, w: { limit?: number; cursor?: string }, s?: AbortSignal) => Promise<{ data: T[]; page: PageMeta }>, enabled = true) =>
  usePagedList<T>(catalogKey(c, suffix), (w, s) => load(c.workspaceId ?? "", w, s), isCatalogReady(c) && enabled);

export function useScopedFetch<T>(scope: string, enabled: boolean, load: (s: AbortSignal) => Promise<T>, opts?: { minVisible?: boolean; resetOnDisable?: boolean; silentReload?: boolean; refreshKey?: string }) {
  const [st, setSt] = useState<{ scope: string; data: T | null; failure: ApiFailure | null; settled: boolean; loading: boolean }>({ scope, data: null, failure: null, settled: false, loading: enabled }), [tick, setTick] = useState(0);
  const rt = useRef({ load, scope, loadedScope: null as string | null, gen: 0 });
  rt.current.load = load; rt.current.scope = scope;
  const setData = useCallback<Dispatch<SetStateAction<T | null>>>((val) => {
    rt.current.gen += 1; const a = rt.current.scope;
    setSt((p) => ({ ...p, scope: a, data: typeof val === "function" ? (val as (x: T | null) => T | null)(p.scope === a ? p.data : null) : val }));
  }, []);
  useEffect(() => {
    if (!enabled) { setSt((p) => (opts?.resetOnDisable || rt.current.loadedScope !== scope ? { scope, data: null, failure: null, settled: false, loading: false } : { ...p, loading: false })); return; }
    if (rt.current.loadedScope !== scope || !opts?.silentReload) setSt((p) => ({ scope, data: p.scope === scope ? p.data : null, failure: null, settled: p.scope === scope ? p.settled : false, loading: true }));
    const ctrl = new AbortController(), gen = ++rt.current.gen;
    void rt.current.load(ctrl.signal).then(
      (data) => { if (!ctrl.signal.aborted && gen === rt.current.gen && rt.current.scope === scope) { rt.current.loadedScope = scope; setSt({ scope, data, failure: null, settled: true, loading: false }); } },
      (err) => { if (!ctrl.signal.aborted && gen === rt.current.gen && rt.current.scope === scope) setSt((p) => ({ scope, data: p.scope === scope ? p.data : null, failure: toApiFailure(err), settled: true, loading: false })); },
    );
    return () => ctrl.abort();
  }, [scope, enabled, tick, opts?.refreshKey, opts?.resetOnDisable, opts?.silentReload]);
  const reload = useCallback(() => setTick((v) => v + 1), []), inScope = st.scope === scope, rawLoading = inScope && st.loading, visible = useMinimumVisible(rawLoading);
  return useMemo(() => ({ data: inScope ? st.data : null, loading: opts?.minVisible ? visible : rawLoading, failure: inScope ? st.failure : null, settled: inScope && st.settled, failed: inScope && st.failure !== null, reload, setData }), [inScope, st.data, st.failure, st.settled, opts?.minVisible, visible, rawLoading, reload, setData]);
}

export function useCursorFeed<T extends { id: string }>(scope: string, enabled: boolean, fetchPage: (cursor: string | null, signal: AbortSignal) => Promise<{ items: T[]; nextCursor: string | null; hasMore: boolean }>, opts?: { replaceOnRefresh?: boolean; rawFailure?: boolean }) {
  const [st, setSt] = useState<{ scope: string; items: T[]; hasMore: boolean; loading: boolean; loadingMore: boolean; failure: ApiFailure | null }>({ scope, items: [], hasMore: false, loading: false, loadingMore: false, failure: null });
  const rt = useRef({ scope, cursor: null as string | null, pages: 1, req: 0, more: false, ctrl: null as AbortController | null, mounted: true, fetchPage, enabled, replace: opts?.replaceOnRefresh ?? false, rawFail: opts?.rawFailure ?? false });
  Object.assign(rt.current, { scope, fetchPage, enabled, replace: opts?.replaceOnRefresh ?? false, rawFail: opts?.rawFailure ?? false });
  useEffect(() => {
    rt.current.mounted = true;
    return () => { rt.current.mounted = false; rt.current.ctrl?.abort(); };
  }, []);
  const toFail = (err: unknown) => (rt.current.rawFail ? (err instanceof ApiFailure ? err : null) : toApiFailure(err));
  const reload = useCallback(async () => {
    if (!rt.current.enabled) return;
    const sc = rt.current.scope, ctrl = new AbortController(), req = ++rt.current.req;
    rt.current.ctrl?.abort(); rt.current.ctrl = ctrl;
    setSt((p) => (p.scope !== sc ? { scope: sc, items: [], hasMore: false, loading: true, loadingMore: false, failure: null } : { ...p, loading: true }));
    try {
      const page = await rt.current.fetchPage(null, ctrl.signal);
      if (!rt.current.mounted || ctrl.signal.aborted || req !== rt.current.req) return;
      if (rt.current.replace) { rt.current.pages = 1; rt.current.cursor = page.nextCursor; }
      else if (rt.current.pages <= 1) rt.current.cursor = page.nextCursor;
      setSt((p) => { const same = p.scope === sc && !rt.current.replace && p.items.length > 0; return { scope: sc, items: same ? [...page.items, ...p.items.filter((x) => !page.items.some((y) => y.id === x.id))] : page.items, hasMore: same && rt.current.pages > 1 ? p.hasMore : page.hasMore, loading: false, loadingMore: p.loadingMore, failure: null }; });
    } catch (err) { if (rt.current.mounted && !ctrl.signal.aborted && req === rt.current.req) setSt((p) => ({ ...p, loading: false, failure: toFail(err) })); }
  }, [scope, enabled]);
  useEffect(() => {
    rt.current.pages = 1; rt.current.cursor = null;
    setSt({ scope, items: [], hasMore: false, loading: enabled, loadingMore: false, failure: null }); void reload();
  }, [scope, enabled, reload]);
  const loadMore = useCallback(async () => {
    const cursor = rt.current.cursor; if (!rt.current.enabled || !cursor || rt.current.more) return;
    const sc = rt.current.scope, req = rt.current.req;
    rt.current.more = true; setSt((p) => ({ ...p, loadingMore: true }));
    try {
      const page = await rt.current.fetchPage(cursor, new AbortController().signal);
      if (!rt.current.mounted || req !== rt.current.req || sc !== rt.current.scope) return;
      rt.current.pages += 1; rt.current.cursor = page.nextCursor;
      setSt((p) => ({ ...p, items: [...p.items, ...page.items.filter((x) => !p.items.some((y) => y.id === x.id))], hasMore: page.hasMore, failure: null }));
    } catch (err) { if (rt.current.mounted && req === rt.current.req) setSt((p) => ({ ...p, failure: toFail(err) })); }
    finally { rt.current.more = false; if (rt.current.mounted) setSt((p) => ({ ...p, loadingMore: false })); }
  }, []);
  const remove = useCallback((id: string) => setSt((p) => ({ ...p, items: p.items.filter((x) => x.id !== id) })), []);
  return { items: st.scope === scope ? st.items : [], loading: st.loading, loadingMore: st.loadingMore, failure: st.failure, hasMore: st.scope === scope && st.hasMore, reload, loadMore, remove };
}

export function useEventRefresh(stream: BotStreamSource | undefined, enabled: boolean, predicate: (e: EventEnvelope) => boolean, onMatch: () => void, opts?: { debounceMs?: number; onReset?: () => void; scopeKey?: string }) {
  const { events, cursor, resetReason, resetCount } = stream ?? {}, ms = opts?.debounceMs ?? 0, scopeKey = opts?.scopeKey;
  const rt = useRef({ seq: events?.at(-1)?.sequence ?? 0, reset: resetCount ?? 0, reason: resetReason ?? null as string | null, predicate, onMatch, onReset: opts?.onReset, enabled, scopeKey, pending: false, timer: null as number | null });
  Object.assign(rt.current, { predicate, onMatch, onReset: opts?.onReset, enabled, scopeKey });
  const cancel = useCallback(() => {
    rt.current.pending = false;
    if (rt.current.timer !== null) { window.clearTimeout(rt.current.timer); rt.current.timer = null; }
  }, []);
  const schedule = useCallback(() => {
    if (ms > 0) {
      if (rt.current.timer !== null) window.clearTimeout(rt.current.timer);
      const cap = rt.current.scopeKey;
      rt.current.timer = window.setTimeout(() => { rt.current.timer = null; if (rt.current.enabled && cap === rt.current.scopeKey) rt.current.onMatch(); }, ms);
    } else if (!rt.current.pending) {
      rt.current.pending = true;
      queueMicrotask(() => { if (rt.current.pending) { rt.current.pending = false; if (rt.current.enabled) rt.current.onMatch(); } });
    }
  }, [ms]);
  useEffect(() => { Object.assign(rt.current, { seq: 0, reset: 0, reason: null }); cancel(); }, [scopeKey, cancel]);
  useEffect(() => { if (!enabled) cancel(); return cancel; }, [enabled, cancel]);
  useEffect(() => {
    if (!enabled) return;
    if (resetCount !== undefined ? resetCount > rt.current.reset : Boolean(resetReason && resetReason !== rt.current.reason)) {
      Object.assign(rt.current, { ...(resetCount !== undefined ? { reset: resetCount } : {}), reason: resetReason ?? null, seq: cursor ?? 0 });
      cancel(); if (rt.current.onReset) rt.current.onReset(); else schedule();
      return;
    }
    if (!events?.length) return;
    let maxSeq = rt.current.seq, hit = false;
    for (const env of events) if (env.sequence > rt.current.seq) { if (env.sequence > maxSeq) maxSeq = env.sequence; if (rt.current.predicate(env)) hit = true; }
    if (maxSeq > rt.current.seq) rt.current.seq = maxSeq;
    if (hit) schedule();
  }, [resetCount, resetReason, cursor, events, enabled, cancel, schedule]);
}

export function useDesktopStageBridge(onStatus?: (s: DesktopLiveStageStatus) => void) {
  const bridge = useMemo(() => desktopLiveStageBridge(), []), [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const cbRef = useRef(onStatus); cbRef.current = onStatus;
  useEffect(() => {
    if (!bridge) { setStatus(null); return; }
    let on = true;
    const apply = (s: DesktopLiveStageStatus | null) => { if (on && s) { setStatus(s); cbRef.current?.(s); } };
    void bridge.status().then(apply).catch(() => undefined); const unsub = bridge.onStatus?.(apply);
    return () => { on = false; unsub?.(); };
  }, [bridge]);
  return { bridge, status, setStatus };
}
