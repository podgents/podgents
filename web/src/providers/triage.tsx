import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { useEventStream } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure, isNetworkFailure } from "@/lib/errors";
import {
  EMPTY_TRIAGE_COUNTS,
  listTriage,
  type TriageCounts,
  type TriageFilter,
  type TriageItem,
  type TriageKind,
  type TriageResponse,
} from "@/lib/triage";

const TRIAGE_EVENT_TYPES = new Set([
  "operation.requested",
  "operation.decided",
  "operation.expired",
  "operation.voided",
  "operation.result",
  "bot.takeover.updated",
  "message.created",
  "message.interacted",
  "message.withdrawn",
  "run.failed",
  "run.result_unknown",
  "run.queued",
  "run.succeeded",
  "run.cancelled",
  "alert.fired",
  "alert.acknowledged",
  "alert.resolved",
  "alert.closed",
  "workflow.run.failed",
  "workflow.run.started",
  "workflow.run.succeeded",
]);

const POLL_INTERVAL_MS = 45_000;
const SSE_DEBOUNCE_MS = 250;
const TRIAGE_PAGE_SIZE = 50;
const TRIAGE_MAX_PAGE_LIMIT = 100;
const TRIAGE_MAX_WINDOW = 1000;

export interface TriageValue {
  config: ClientConfig;
  scope: string;
  enabled: boolean;
  items: TriageItem[];
  counts: TriageCounts;
  total: number;
  hasMore: boolean;
  unavailableKinds: TriageKind[];
  loading: boolean;
  refreshing: boolean;
  loadingMore: boolean;
  failure: ApiFailure | null;
  syncVersion: number;
  refresh: () => Promise<void>;
  loadMore: () => Promise<void>;
  dismissLocal: (id: string, kind?: TriageKind) => void;
  syncSummary: (res: TriageResponse, expectedScope: string) => void;
}

const TriageContext = createContext<TriageValue | null>(null);

function asFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  if (isNetworkFailure(error)) {
    return new ApiFailure({
      code: "unavailable",
      message_key: "error.unavailable",
      retryable: true,
      schema_version: "v1",
      details: {},
    });
  }
  return new ApiFailure({
    code: "internal_error",
    message_key: "error.internal_error",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

function decrementCount(counts: TriageCounts, kind: TriageKind): TriageCounts {
  return { ...counts, [kind]: Math.max(0, counts[kind] - 1) };
}

function mergeUniqueItems(existing: TriageItem[], incoming: TriageItem[]): TriageItem[] {
  if (incoming.length === 0) return existing;
  const seen = new Set(existing.map((item) => item.id));
  const merged = [...existing];
  for (const item of incoming) {
    if (!seen.has(item.id)) {
      seen.add(item.id);
      merged.push(item);
    }
  }
  return merged;
}

/**
 * Fetches up to `targetCount` items (at least one page, capped at the server window) across
 * consecutive pages so background refreshes preserve items and in-progress drafts on later pages.
 */
async function fetchTriageWindow(
  config: ClientConfig,
  kind: TriageFilter,
  targetCount: number,
  signal: AbortSignal,
): Promise<TriageResponse> {
  const desired = Math.min(Math.max(targetCount, TRIAGE_PAGE_SIZE), TRIAGE_MAX_WINDOW);
  if (desired <= TRIAGE_MAX_PAGE_LIMIT) {
    return listTriage(config, { kind, limit: desired, signal });
  }

  let collected: TriageItem[] = [];
  let offset = 0;
  let lastRes: TriageResponse | null = null;

  while (collected.length < desired) {
    const remaining = desired - collected.length;
    const pageLimit = Math.min(remaining, TRIAGE_MAX_PAGE_LIMIT);
    const res = await listTriage(config, {
      kind,
      limit: pageLimit,
      offset: offset > 0 ? offset : undefined,
      signal,
    });
    if (signal.aborted) {
      return res;
    }
    lastRes = res;
    const batch = res.items ?? [];
    collected = mergeUniqueItems(collected, batch);
    offset += batch.length;
    if (!res.has_more || batch.length < pageLimit) {
      break;
    }
  }

  if (!lastRes) {
    return {
      total: 0,
      counts: EMPTY_TRIAGE_COUNTS,
      items: [],
      has_more: false,
    };
  }
  return {
    ...lastRes,
    items: collected,
  };
}

/**
 * Owns the unified Needs You triage queue across the workspace, subscribing directly to the
 * workspace SSE stream so live updates arrive even in workspaces without Bots.
 */
export function TriageProvider({
  config,
  scope,
  stallTimeoutMs = null,
  enabled = true,
  children,
}: {
  config: ClientConfig;
  scope: string;
  stallTimeoutMs?: number | null;
  enabled?: boolean;
  children: ReactNode;
}) {
  const stream = useEventStream(
    config,
    enabled && Boolean(config.workspaceId && config.token),
    { stallTimeoutMs },
  );

  const [items, setItems] = useState<TriageItem[]>([]);
  const [counts, setCounts] = useState<TriageCounts>(EMPTY_TRIAGE_COUNTS);
  const [total, setTotal] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [unavailableKinds, setUnavailableKinds] = useState<TriageKind[]>([]);
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [syncVersion, setSyncVersion] = useState(0);

  // Updated synchronously on render so stale closures from a previous workspace exit before aborting new work.
  const scopeRef = useRef(scope);
  scopeRef.current = scope;

  const prevScopeRef = useRef(scope);
  const loadedOnceRef = useRef(false);
  const requestSeqRef = useRef(0);
  const itemsRef = useRef<TriageItem[]>(items);
  itemsRef.current = items;
  const loadingMoreRef = useRef(false);
  const lastSeqRef = useRef(0);
  const lastResetRef = useRef(0);
  const debounceTimerRef = useRef<number | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const loadMoreAbortRef = useRef<AbortController | null>(null);

  const cancelLoadMore = useCallback(() => {
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
    if (loadingMoreRef.current) {
      loadingMoreRef.current = false;
      setLoadingMore(false);
    }
  }, []);

  const clearDebounce = useCallback(() => {
    if (debounceTimerRef.current !== null) {
      window.clearTimeout(debounceTimerRef.current);
      debounceTimerRef.current = null;
    }
  }, []);

  const load = useCallback(
    async (silent = false, preserveLoadedCount = false) => {
      const capturedScope = scope;
      if (capturedScope !== scopeRef.current) return;
      if (!enabled || !config.workspaceId || !config.token) return;

      cancelLoadMore();
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const reqId = ++requestSeqRef.current;

      if (!loadedOnceRef.current && !silent) setLoading(true);
      else setRefreshing(true);

      const targetCount = preserveLoadedCount ? itemsRef.current.length : TRIAGE_PAGE_SIZE;

      try {
        const res = await fetchTriageWindow(config, "all", targetCount, controller.signal);
        if (controller.signal.aborted || capturedScope !== scopeRef.current || reqId !== requestSeqRef.current) {
          return;
        }
        setItems(res.items ?? []);
        setCounts(res.counts ?? EMPTY_TRIAGE_COUNTS);
        setTotal(res.total ?? 0);
        setHasMore(Boolean(res.has_more));
        setUnavailableKinds(res.unavailable_kinds ?? []);
        setFailure(null);
        loadedOnceRef.current = true;
      } catch (err) {
        if (!controller.signal.aborted && capturedScope === scopeRef.current && reqId === requestSeqRef.current) {
          setFailure(asFailure(err));
        }
      } finally {
        if (!controller.signal.aborted && capturedScope === scopeRef.current && reqId === requestSeqRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [scope, enabled, config.baseUrl, config.workspaceId, config.token, cancelLoadMore],
  );

  const loadRef = useRef(load);
  loadRef.current = load;

  // Reset queue state and SSE cursors on workspace or account switch.
  useEffect(() => {
    if (prevScopeRef.current !== scope) {
      prevScopeRef.current = scope;
      loadedOnceRef.current = false;
      requestSeqRef.current += 1;
      lastSeqRef.current = 0;
      lastResetRef.current = 0;
      clearDebounce();
      cancelLoadMore();
      abortRef.current?.abort();
      abortRef.current = null;
      setItems([]);
      setCounts(EMPTY_TRIAGE_COUNTS);
      setTotal(0);
      setHasMore(false);
      setUnavailableKinds([]);
      setFailure(null);
    }
    void loadRef.current(false, false);
    return () => {
      clearDebounce();
      cancelLoadMore();
      abortRef.current?.abort();
    };
  }, [scope, load, clearDebounce, cancelLoadMore]);

  // Reload immediately when the SSE stream resets (old cursor unusable).
  useEffect(() => {
    if (!enabled) return;
    if (stream.resetCount > lastResetRef.current) {
      lastResetRef.current = stream.resetCount;
      lastSeqRef.current = stream.cursor;
      clearDebounce();
      setSyncVersion((v) => v + 1);
      void loadRef.current(true, true);
    }
  }, [enabled, stream.resetCount, stream.cursor, clearDebounce]);

  // Process every newly arrived SSE envelope by sequence rather than inspecting only the last element.
  useEffect(() => {
    if (!enabled || stream.events.length === 0) return;
    let maxSeq = lastSeqRef.current;
    let matched = false;
    for (const envelope of stream.events) {
      if (envelope.sequence <= lastSeqRef.current) continue;
      if (envelope.sequence > maxSeq) maxSeq = envelope.sequence;
      if (TRIAGE_EVENT_TYPES.has(envelope.type)) {
        matched = true;
      }
    }
    if (maxSeq > lastSeqRef.current) {
      lastSeqRef.current = maxSeq;
    }
    if (!matched) return;

    const timerScope = scopeRef.current;
    clearDebounce();
    debounceTimerRef.current = window.setTimeout(() => {
      debounceTimerRef.current = null;
      if (timerScope !== scopeRef.current) return;
      setSyncVersion((v) => v + 1);
      void loadRef.current(true, true);
    }, SSE_DEBOUNCE_MS);
  }, [enabled, stream.events, clearDebounce]);

  useEffect(() => clearDebounce, [clearDebounce]);

  // Periodic background refresh for alerts and TTL expiries while the tab is visible.
  useEffect(() => {
    if (!enabled) return;
    const onVisible = () => {
      if (document.visibilityState === "visible") {
        setSyncVersion((v) => v + 1);
        void loadRef.current(true, true);
      }
    };
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        setSyncVersion((v) => v + 1);
        void loadRef.current(true, true);
      }
    }, POLL_INTERVAL_MS);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [enabled]);

  const refresh = useCallback(async () => {
    const capturedScope = scope;
    if (capturedScope !== scopeRef.current) return;
    await load(true, true);
  }, [scope, load]);

  const loadMore = useCallback(async () => {
    const capturedScope = scope;
    if (capturedScope !== scopeRef.current) return;
    if (!enabled || !config.workspaceId || !config.token || loadingMoreRef.current || !hasMore) return;

    const controller = new AbortController();
    loadMoreAbortRef.current = controller;
    loadingMoreRef.current = true;
    const reqId = ++requestSeqRef.current;
    setLoadingMore(true);

    try {
      const res = await listTriage(config, {
        limit: TRIAGE_PAGE_SIZE,
        offset: itemsRef.current.length,
        signal: controller.signal,
      });
      if (controller.signal.aborted || capturedScope !== scopeRef.current || reqId !== requestSeqRef.current) {
        return;
      }
      setItems((prev) => mergeUniqueItems(prev, res.items ?? []));
      setCounts(res.counts ?? EMPTY_TRIAGE_COUNTS);
      setTotal(res.total ?? 0);
      setHasMore(Boolean(res.has_more));
      setUnavailableKinds(res.unavailable_kinds ?? []);
      setFailure(null);
    } catch (err) {
      if (!controller.signal.aborted && capturedScope === scopeRef.current && reqId === requestSeqRef.current) {
        setFailure(asFailure(err));
      }
    } finally {
      if (loadMoreAbortRef.current === controller) {
        loadMoreAbortRef.current = null;
        loadingMoreRef.current = false;
        setLoadingMore(false);
      }
    }
  }, [scope, enabled, config.baseUrl, config.workspaceId, config.token, hasMore]);

  const dismissLocal = useCallback(
    (id: string, fallbackKind?: TriageKind) => {
      const capturedScope = scope;
      if (capturedScope !== scopeRef.current) return;
      const target = itemsRef.current.find((item) => item.id === id);
      const resolvedKind = target?.kind ?? fallbackKind;
      if (target) {
        setItems((current) => current.filter((item) => item.id !== id));
      }
      if (resolvedKind) {
        setCounts((prev) => decrementCount(prev, resolvedKind));
        setTotal((prev) => Math.max(0, prev - 1));
      }
    },
    [scope],
  );

  const syncSummary = useCallback((res: TriageResponse, expectedScope: string) => {
    if (expectedScope !== scopeRef.current) return;
    setCounts(res.counts ?? EMPTY_TRIAGE_COUNTS);
    setTotal(res.total ?? 0);
    setUnavailableKinds(res.unavailable_kinds ?? []);
  }, []);

  const value = useMemo<TriageValue>(
    () => ({
      config,
      scope,
      enabled,
      items,
      counts,
      total,
      hasMore,
      unavailableKinds,
      loading,
      refreshing,
      loadingMore,
      failure,
      syncVersion,
      refresh,
      loadMore,
      dismissLocal,
      syncSummary,
    }),
    [
      config,
      scope,
      enabled,
      items,
      counts,
      total,
      hasMore,
      unavailableKinds,
      loading,
      refreshing,
      loadingMore,
      failure,
      syncVersion,
      refresh,
      loadMore,
      dismissLocal,
      syncSummary,
    ],
  );

  return <TriageContext.Provider value={value}>{children}</TriageContext.Provider>;
}

export interface TriageCategoryView {
  items: TriageItem[];
  counts: TriageCounts;
  total: number;
  hasMore: boolean;
  unavailableKinds: TriageKind[];
  loading: boolean;
  refreshing: boolean;
  loadingMore: boolean;
  failure: ApiFailure | null;
  refresh: () => Promise<void>;
  loadMore: () => Promise<void>;
  dismissLocal: (id: string) => void;
}

/**
 * Provides server-backed category filtering and pagination for the inbox drawer's Needs You tab.
 * For `filter === "all"`, it shares TriageProvider's live state directly; for specific kinds,
 * it queries `?kind=<filter>` so categories remain reachable even when another category overflows.
 */
export function useTriageCategoryView(filter: TriageFilter): TriageCategoryView {
  const triage = useTriage();
  const [kindItems, setKindItems] = useState<TriageItem[]>([]);
  const [kindHasMore, setKindHasMore] = useState(false);
  const [kindLoading, setKindLoading] = useState(false);
  const [kindRefreshing, setKindRefreshing] = useState(false);
  const [kindLoadingMore, setKindLoadingMore] = useState(false);
  const [kindFailure, setKindFailure] = useState<ApiFailure | null>(null);
  const [kindUnavailable, setKindUnavailable] = useState<TriageKind[]>([]);

  const activeKey = `${triage.scope}|${filter}`;
  const activeKeyRef = useRef(activeKey);
  activeKeyRef.current = activeKey;
  const reqSeqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const loadMoreAbortRef = useRef<AbortController | null>(null);
  const kindLoadingMoreRef = useRef(false);
  const kindItemsRef = useRef<TriageItem[]>(kindItems);
  kindItemsRef.current = kindItems;
  const loadedKeyRef = useRef<string | null>(null);

  const cancelKindLoadMore = useCallback(() => {
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
    if (kindLoadingMoreRef.current) {
      kindLoadingMoreRef.current = false;
      setKindLoadingMore(false);
    }
  }, []);

  const fetchKind = useCallback(
    async (silent: boolean, preserveLoadedCount = false) => {
      if (filter === "all") return;
      const capturedKey = `${triage.scope}|${filter}`;
      const capturedScope = triage.scope;
      if (capturedKey !== activeKeyRef.current) return;
      if (!triage.enabled || !triage.config.workspaceId || !triage.config.token) return;

      cancelKindLoadMore();
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const reqId = ++reqSeqRef.current;

      if (loadedKeyRef.current !== capturedKey && !silent) setKindLoading(true);
      else setKindRefreshing(true);

      const targetCount = preserveLoadedCount ? kindItemsRef.current.length : TRIAGE_PAGE_SIZE;

      try {
        const res = await fetchTriageWindow(triage.config, filter, targetCount, controller.signal);
        if (controller.signal.aborted || capturedKey !== activeKeyRef.current || reqId !== reqSeqRef.current) {
          return;
        }
        setKindItems(res.items ?? []);
        setKindHasMore(Boolean(res.has_more));
        setKindUnavailable(res.unavailable_kinds ?? []);
        setKindFailure(null);
        loadedKeyRef.current = capturedKey;
        triage.syncSummary(res, capturedScope);
      } catch (err) {
        if (!controller.signal.aborted && capturedKey === activeKeyRef.current && reqId === reqSeqRef.current) {
          setKindFailure(asFailure(err));
        }
      } finally {
        if (!controller.signal.aborted && capturedKey === activeKeyRef.current && reqId === reqSeqRef.current) {
          setKindLoading(false);
          setKindRefreshing(false);
        }
      }
    },
    [filter, triage.scope, triage.enabled, triage.config, triage.syncSummary, cancelKindLoadMore],
  );

  // Reset and fetch whenever the selected category or workspace scope changes.
  useEffect(() => {
    if (filter === "all") {
      cancelKindLoadMore();
      abortRef.current?.abort();
      return;
    }
    if (loadedKeyRef.current !== activeKey) {
      cancelKindLoadMore();
      setKindItems([]);
      setKindHasMore(false);
      setKindFailure(null);
    }
    void fetchKind(false, false);
    return () => {
      cancelKindLoadMore();
      abortRef.current?.abort();
    };
  }, [filter, activeKey, fetchKind, cancelKindLoadMore]);

  // Keep filtered view synchronized with SSE / periodic refreshes while preserving the loaded window.
  const prevSyncRef = useRef(triage.syncVersion);
  useEffect(() => {
    if (prevSyncRef.current === triage.syncVersion) return;
    prevSyncRef.current = triage.syncVersion;
    if (filter !== "all") {
      void fetchKind(true, true);
    }
  }, [filter, triage.syncVersion, fetchKind]);

  const loadMoreKind = useCallback(async () => {
    if (filter === "all") return;
    const capturedKey = `${triage.scope}|${filter}`;
    const capturedScope = triage.scope;
    if (capturedKey !== activeKeyRef.current) return;
    if (!triage.enabled || !triage.config.workspaceId || !triage.config.token || kindLoadingMoreRef.current || !kindHasMore) {
      return;
    }

    const controller = new AbortController();
    loadMoreAbortRef.current = controller;
    kindLoadingMoreRef.current = true;
    const reqId = ++reqSeqRef.current;
    setKindLoadingMore(true);

    try {
      const res = await listTriage(triage.config, {
        kind: filter,
        limit: TRIAGE_PAGE_SIZE,
        offset: kindItemsRef.current.length,
        signal: controller.signal,
      });
      if (controller.signal.aborted || capturedKey !== activeKeyRef.current || reqId !== reqSeqRef.current) {
        return;
      }
      setKindItems((prev) => mergeUniqueItems(prev, res.items ?? []));
      setKindHasMore(Boolean(res.has_more));
      setKindUnavailable(res.unavailable_kinds ?? []);
      setKindFailure(null);
      triage.syncSummary(res, capturedScope);
    } catch (err) {
      if (!controller.signal.aborted && capturedKey === activeKeyRef.current && reqId === reqSeqRef.current) {
        setKindFailure(asFailure(err));
      }
    } finally {
      if (loadMoreAbortRef.current === controller) {
        loadMoreAbortRef.current = null;
        kindLoadingMoreRef.current = false;
        setKindLoadingMore(false);
      }
    }
  }, [filter, triage.scope, triage.enabled, triage.config, triage.syncSummary, kindHasMore]);

  const refreshKind = useCallback(async () => {
    const capturedKey = `${triage.scope}|${filter}`;
    if (capturedKey !== activeKeyRef.current) return;
    await Promise.all([fetchKind(true, true), triage.refresh()]);
  }, [filter, triage.scope, triage.refresh, fetchKind]);

  const dismissKindLocal = useCallback(
    (id: string) => {
      const capturedKey = `${triage.scope}|${filter}`;
      if (capturedKey !== activeKeyRef.current) return;
      setKindItems((prev) => prev.filter((item) => item.id !== id));
      triage.dismissLocal(id, filter === "all" ? undefined : filter);
    },
    [filter, triage.scope, triage.dismissLocal],
  );

  if (filter === "all") {
    return {
      items: triage.items,
      counts: triage.counts,
      total: triage.total,
      hasMore: triage.hasMore,
      unavailableKinds: triage.unavailableKinds,
      loading: triage.loading,
      refreshing: triage.refreshing,
      loadingMore: triage.loadingMore,
      failure: triage.failure,
      refresh: triage.refresh,
      loadMore: triage.loadMore,
      dismissLocal: triage.dismissLocal,
    };
  }

  return {
    items: kindItems,
    counts: triage.counts,
    total: triage.total,
    hasMore: kindHasMore,
    unavailableKinds: kindUnavailable.length > 0 ? kindUnavailable : triage.unavailableKinds,
    loading: kindLoading,
    refreshing: kindRefreshing,
    loadingMore: kindLoadingMore,
    failure: kindFailure,
    refresh: refreshKind,
    loadMore: loadMoreKind,
    dismissLocal: dismissKindLocal,
  };
}

export function useTriage(): TriageValue {
  const value = useContext(TriageContext);
  if (!value) throw new Error("useTriage must be used inside TriageProvider");
  return value;
}

export function useOptionalTriage(): TriageValue | null {
  return useContext(TriageContext);
}
