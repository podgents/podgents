import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { useVisiblePolling } from "@/hooks/usePolling";
import { useStatsAgents, useStatsOverview, useStatsSeries } from "@/hooks/useStats";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import {
  getStatsRuns,
  resolveStatsRange,
  statsSearchParams,
  type StatsRunRow,
} from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";

/** The console reads one week of activity; the window is fixed until the viewer time zone changes. */
const PAGE_SIZE = 20;
const REFRESH_MS = 15_000;

function toFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

/** Stats input shared by the agent summary card and its run feed, so both describe the same window and filters. */
function useAgentStatsInput(agentId: string) {
  const { timeZone } = useFormat();
  const range = useMemo(() => resolveStatsRange("7d", timeZone), [timeZone]);
  const filters = useMemo(() => ({ agentId }), [agentId]);
  const input = useMemo(() => ({ range, filters, timeZone }), [range, filters, timeZone]);
  return { input, range, filters };
}

/** Week totals per agent for the list view: one request covers every card. */
export function useWorkspaceAgentRuns(config: ClientConfig) {
  const { timeZone } = useFormat();
  const range = useMemo(() => resolveStatsRange("7d", timeZone), [timeZone]);
  const input = useMemo(() => ({ range, filters: {}, timeZone }), [range, timeZone]);
  return useStatsAgents(config, input);
}

/** Week totals for one agent: run counts, success rate, median durations and tokens, as reported by the server. */
export function useAgentStats(config: ClientConfig, agentId: string) {
  const { input } = useAgentStatsInput(agentId);
  const overview = useStatsOverview(config, input);
  // Refresh on an interval so totals follow real runs without a page reload.
  useVisiblePolling(overview.reload, Boolean(agentId), REFRESH_MS);
  return overview;
}

/** Daily buckets of the same window, used for the small run histogram. */
export function useAgentDailyRuns(config: ClientConfig, agentId: string) {
  const { input, range } = useAgentStatsInput(agentId);
  return useStatsSeries(config, input, range.bucket);
}

interface RunFeedState {
  key: string;
  items: StatsRunRow[];
  cursor: string | null;
  hasMore: boolean;
}

export interface AgentRunFeed {
  items: StatsRunRow[];
  active: StatsRunRow[];
  loading: boolean;
  loadingMore: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  loadMore: () => void;
  reload: () => void;
}

/**
 * Recent runs of one agent, newest first.
 *
 * The first page is replaced on refresh so settled runs update in place; older pages
 * append and are never rewritten by polling. Pagination uses the server cursor only.
 */
export function useAgentRuns(config: ClientConfig, agentId: string): AgentRunFeed {
  const { input } = useAgentStatsInput(agentId);
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${agentId}`;
  const params = useMemo(() => statsSearchParams(input), [input]);

  const [state, setState] = useState<RunFeedState>({ key: scope, items: [], cursor: null, hasMore: false });
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  /** Keep a second observer callback from requesting the same cursor before state commits. */
  const loadingMoreRef = useRef(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const requestRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestRef.current?.abort();
    };
  }, []);

  // A different agent or workspace starts from an empty feed instead of showing the previous agent's runs.
  useEffect(() => {
    setState({ key: scope, items: [], cursor: null, hasMore: false });
    setFailure(null);
    setLoading(true);
  }, [scope]);

  const fetchFirstPage = useCallback(async () => {
    if (!config.workspaceId || !config.token) return;
    requestRef.current?.abort();
    const controller = new AbortController();
    requestRef.current = controller;
    setLoading(true);
    try {
      const page = await getStatsRuns(config, config.workspaceId, params, { limit: PAGE_SIZE }, controller.signal);
      if (!mountedRef.current || controller.signal.aborted) return;
      setState((current) => {
        // Refreshing the first page keeps older pages the user already loaded instead of collapsing the list.
        if (current.key !== scope) {
          return { key: scope, items: page.items, cursor: page.next_cursor ?? null, hasMore: Boolean(page.next_cursor) };
        }
        const seen = new Set(page.items.map((row) => row.id));
        return {
          key: scope,
          items: [...page.items, ...current.items.filter((row) => !seen.has(row.id))],
          cursor: current.cursor,
          hasMore: current.cursor ? current.hasMore : Boolean(page.next_cursor),
        };
      });
      setFailure(null);
    } catch (error) {
      if (!mountedRef.current || controller.signal.aborted) return;
      setFailure(toFailure(error));
    } finally {
      if (mountedRef.current && !controller.signal.aborted) setLoading(false);
    }
  }, [config, params, scope]);

  useEffect(() => {
    void fetchFirstPage();
  }, [fetchFirstPage]);

  useVisiblePolling(() => void fetchFirstPage(), Boolean(agentId), REFRESH_MS);

  const loadMore = useCallback(async () => {
    if (!config.workspaceId || !config.token) return;
    if (loadingMoreRef.current || state.key !== scopeRef.current || !state.cursor) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    try {
      const page = await getStatsRuns(config, config.workspaceId, params, {
        limit: PAGE_SIZE,
        cursor: state.cursor,
      });
      if (!mountedRef.current) return;
      setState((current) =>
        current.key !== scope
          ? current
          : {
              key: scope,
              items: [...current.items, ...page.items.filter((row) => !current.items.some((item) => item.id === row.id))],
              cursor: page.next_cursor ?? null,
              hasMore: Boolean(page.next_cursor),
            },
      );
    } catch (error) {
      if (mountedRef.current) setFailure(toFailure(error));
    } finally {
      loadingMoreRef.current = false;
      if (mountedRef.current) setLoadingMore(false);
    }
  }, [config, params, scope, state.cursor, state.key]);

  const items = state.key === scope ? state.items : [];
  const active = useMemo(() => items.filter((row) => row.state === "running" || row.state === "queued" || row.state === "leased" || row.state === "waiting"), [items]);

  return {
    items,
    active,
    loading: loading && items.length === 0,
    loadingMore,
    failure,
    hasMore: state.hasMore,
    loadMore: () => void loadMore(),
    reload: () => void fetchFirstPage(),
  };
}
