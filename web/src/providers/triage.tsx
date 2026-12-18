import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { toApiFailure, useEventRefresh } from "@/hooks/useAsyncResource";
import { useEventStream } from "@/hooks/useControlPlane";
import { useVisiblePolling } from "@/hooks/usePolling";
import type { ClientConfig } from "@/lib/api";
import type { ApiFailure } from "@/lib/errors";
import { EMPTY_TRIAGE_COUNTS, listTriage, type TriageCounts, type TriageFilter, type TriageItem, type TriageKind, type TriageResponse } from "@/lib/triage";

const TRIAGE_EVENTS = new Set(["operation.requested", "operation.decided", "operation.expired", "operation.voided", "operation.result", "bot.takeover.updated", "message.created", "message.interacted", "message.withdrawn", "run.failed", "run.result_unknown", "run.queued", "run.succeeded", "run.cancelled", "alert.fired", "alert.acknowledged", "alert.resolved", "alert.closed", "workflow.run.failed", "workflow.run.started", "workflow.run.succeeded"]);
const PAGE_SIZE = 50, MAX_PAGE = 100, MAX_WINDOW = 1000;

export interface TriageCategoryView { items: TriageItem[]; counts: TriageCounts; total: number; hasMore: boolean; unavailableKinds: TriageKind[]; loading: boolean; refreshing: boolean; loadingMore: boolean; failure: ApiFailure | null; refresh: () => Promise<void>; loadMore: () => Promise<void>; dismissLocal: (id: string) => void; }
export interface TriageValue extends Omit<TriageCategoryView, "dismissLocal"> { config: ClientConfig; scope: string; enabled: boolean; syncVersion: number; dismissLocal: (id: string, kind?: TriageKind) => void; syncSummary: (res: TriageResponse, expectedScope: string) => void; }
const Ctx = createContext<TriageValue | null>(null);
const EMPTY_FEED = { items: [] as TriageItem[], counts: EMPTY_TRIAGE_COUNTS, total: 0, hasMore: false, unavailableKinds: [] as TriageKind[], loading: false, refreshing: false, loadingMore: false, failure: null as ApiFailure | null };
const mergeUnique = (a: TriageItem[], b: TriageItem[]) => (!b.length ? a : [...a, ...b.filter((x) => !a.some((y) => y.id === x.id))]);

async function fetchWindow(config: ClientConfig, kind: TriageFilter, targetCount: number, signal: AbortSignal): Promise<TriageResponse> {
  const desired = Math.min(Math.max(targetCount, PAGE_SIZE), MAX_WINDOW);
  if (desired <= MAX_PAGE) return listTriage(config, { kind, limit: desired, signal });
  let collected: TriageItem[] = [], offset = 0, last: TriageResponse | null = null;
  while (collected.length < desired) {
    const limit = Math.min(desired - collected.length, MAX_PAGE);
    const res = await listTriage(config, { kind, limit, offset: offset > 0 ? offset : undefined, signal });
    if (signal.aborted) return res;
    last = res; const batch = res.items ?? []; collected = mergeUnique(collected, batch); offset += batch.length;
    if (!res.has_more || batch.length < limit) break;
  }
  return last ? { ...last, items: collected } : { total: 0, counts: EMPTY_TRIAGE_COUNTS, items: [], has_more: false };
}

function useTriageFeed(config: ClientConfig, scope: string, enabled: boolean, filter: TriageFilter, active: boolean, onSummary?: (res: TriageResponse, s: string) => void) {
  const [st, setSt] = useState(EMPTY_FEED);
  const key = `${scope}|${filter}`;
  const rt = useRef({ key, loadedKey: null as string | null, items: st.items, seq: 0, abort: null as AbortController | null, moreAbort: null as AbortController | null, loadingMore: false, onSummary, load: async (_s = false, _p = false) => undefined as void });
  rt.current.key = key; rt.current.items = st.items; rt.current.onSummary = onSummary;

  const cancelMore = useCallback(() => { rt.current.moreAbort?.abort(); rt.current.moreAbort = null; if (rt.current.loadingMore) { rt.current.loadingMore = false; setSt((p) => ({ ...p, loadingMore: false })); } }, []);

  const load = useCallback(async (silent = false, preserveCount = false) => {
    if (!active || key !== rt.current.key || !enabled || !config.workspaceId || !config.token) return;
    cancelMore(); rt.current.abort?.abort();
    const ctrl = new AbortController(); rt.current.abort = ctrl; const reqId = ++rt.current.seq;
    setSt((p) => (rt.current.loadedKey !== key && !silent ? { ...p, loading: true } : { ...p, refreshing: true }));
    try {
      const res = await fetchWindow(config, filter, preserveCount ? rt.current.items.length : PAGE_SIZE, ctrl.signal);
      if (ctrl.signal.aborted || key !== rt.current.key || reqId !== rt.current.seq) return;
      rt.current.loadedKey = key;
      setSt((p) => ({ ...p, items: res.items ?? [], counts: res.counts ?? EMPTY_TRIAGE_COUNTS, total: res.total ?? 0, hasMore: Boolean(res.has_more), unavailableKinds: res.unavailable_kinds ?? [], failure: null, loading: false, refreshing: false }));
      rt.current.onSummary?.(res, scope);
    } catch (err) { if (!ctrl.signal.aborted && key === rt.current.key && reqId === rt.current.seq) setSt((p) => ({ ...p, failure: toApiFailure(err, true), loading: false, refreshing: false })); }
  }, [active, key, scope, filter, enabled, config.baseUrl, config.workspaceId, config.token, cancelMore]);
  rt.current.load = load;

  useEffect(() => {
    if (!active) { cancelMore(); rt.current.abort?.abort(); return; }
    if (rt.current.loadedKey !== key) { rt.current.seq += 1; cancelMore(); rt.current.abort?.abort(); rt.current.abort = null; setSt(EMPTY_FEED); }
    void rt.current.load(false, false);
    return () => { cancelMore(); rt.current.abort?.abort(); };
  }, [active, key, load, cancelMore]);

  const loadMore = useCallback(async () => {
    if (!active || key !== rt.current.key || !enabled || !config.workspaceId || !config.token || rt.current.loadingMore || !st.hasMore) return;
    const ctrl = new AbortController(); rt.current.moreAbort = ctrl; rt.current.loadingMore = true; const reqId = ++rt.current.seq;
    setSt((p) => ({ ...p, loadingMore: true }));
    try {
      const res = await listTriage(config, { ...(filter !== "all" ? { kind: filter } : {}), limit: PAGE_SIZE, offset: rt.current.items.length, signal: ctrl.signal });
      if (ctrl.signal.aborted || key !== rt.current.key || reqId !== rt.current.seq) return;
      setSt((p) => ({ ...p, items: mergeUnique(p.items, res.items ?? []), counts: res.counts ?? EMPTY_TRIAGE_COUNTS, total: res.total ?? 0, hasMore: Boolean(res.has_more), unavailableKinds: res.unavailable_kinds ?? [], failure: null }));
      rt.current.onSummary?.(res, scope);
    } catch (err) { if (!ctrl.signal.aborted && key === rt.current.key && reqId === rt.current.seq) setSt((p) => ({ ...p, failure: toApiFailure(err, true) })); }
    finally { if (rt.current.moreAbort === ctrl) { rt.current.moreAbort = null; rt.current.loadingMore = false; setSt((p) => ({ ...p, loadingMore: false })); } }
  }, [active, key, scope, filter, enabled, config.baseUrl, config.workspaceId, config.token, st.hasMore]);

  return { st, setSt, rt, load, loadMore };
}

export function TriageProvider({ config, scope, stallTimeoutMs = null, enabled = true, children }: { config: ClientConfig; scope: string; stallTimeoutMs?: number | null; enabled?: boolean; children: ReactNode }) {
  const stream = useEventStream(config, enabled && Boolean(config.workspaceId && config.token), { stallTimeoutMs });
  const [syncVersion, setSyncVersion] = useState(0);
  const scopeRef = useRef(scope); scopeRef.current = scope;
  const feed = useTriageFeed(config, scope, enabled, "all", true);
  const triggerSync = useCallback(() => { setSyncVersion((v) => v + 1); void feed.rt.current.load(true, true); }, [feed.rt]);
  useEventRefresh(stream, enabled, (e) => TRIAGE_EVENTS.has(e.type), triggerSync, { debounceMs: 250, onReset: triggerSync, scopeKey: scope });
  useVisiblePolling(triggerSync, enabled, 45_000);

  const refresh = useCallback(async () => { if (scope === scopeRef.current) await feed.load(true, true); }, [scope, feed.load]);
  const dismissLocal = useCallback((id: string, fallbackKind?: TriageKind) => {
    if (scope !== scopeRef.current) return;
    const target = feed.rt.current.items.find((x) => x.id === id), kind = target?.kind ?? fallbackKind;
    feed.setSt((p) => ({ ...p, items: target ? p.items.filter((x) => x.id !== id) : p.items, counts: kind ? { ...p.counts, [kind]: Math.max(0, p.counts[kind] - 1) } : p.counts, total: kind ? Math.max(0, p.total - 1) : p.total }));
  }, [scope, feed.rt, feed.setSt]);
  const syncSummary = useCallback((res: TriageResponse, expected: string) => { if (expected === scopeRef.current) feed.setSt((p) => ({ ...p, counts: res.counts ?? EMPTY_TRIAGE_COUNTS, total: res.total ?? 0, unavailableKinds: res.unavailable_kinds ?? [] })); }, [feed.setSt]);

  const value = useMemo<TriageValue>(() => ({ config, scope, enabled, ...feed.st, syncVersion, refresh, loadMore: feed.loadMore, dismissLocal, syncSummary }), [config, scope, enabled, feed.st, syncVersion, refresh, feed.loadMore, dismissLocal, syncSummary]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useTriageCategoryView(filter: TriageFilter): TriageCategoryView {
  const t = useTriage(), isAll = filter === "all";
  const feed = useTriageFeed(t.config, t.scope, t.enabled, filter, !isAll, t.syncSummary);
  const prevSync = useRef(t.syncVersion);
  useEffect(() => { if (prevSync.current !== t.syncVersion) { prevSync.current = t.syncVersion; if (!isAll) void feed.rt.current.load(true, true); } }, [isAll, t.syncVersion, feed.rt]);
  const refresh = useCallback(async () => { await Promise.all([feed.load(true, true), t.refresh()]); }, [feed.load, t.refresh]);
  const dismissLocal = useCallback((id: string) => { feed.setSt((p) => ({ ...p, items: p.items.filter((x) => x.id !== id) })); t.dismissLocal(id, isAll ? undefined : filter); }, [feed.setSt, t.dismissLocal, isAll, filter]);
  return isAll
    ? { items: t.items, counts: t.counts, total: t.total, hasMore: t.hasMore, unavailableKinds: t.unavailableKinds, loading: t.loading, refreshing: t.refreshing, loadingMore: t.loadingMore, failure: t.failure, refresh: t.refresh, loadMore: t.loadMore, dismissLocal: t.dismissLocal }
    : { ...feed.st, counts: t.counts, total: t.total, unavailableKinds: feed.st.unavailableKinds.length ? feed.st.unavailableKinds : t.unavailableKinds, refresh, loadMore: feed.loadMore, dismissLocal };
}

export function useTriage(): TriageValue { const v = useContext(Ctx); if (!v) throw new Error("useTriage must be used inside TriageProvider"); return v; }
export const useOptionalTriage = (): TriageValue | null => useContext(Ctx);
