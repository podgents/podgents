import { useMemo } from "react";
import type { ClientConfig } from "@/lib/api";
import type { ApiFailure } from "@/lib/errors";
import { getStatsRuns, resolveStatsRange, statsSearchParams, type StatsRunRow } from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";
import { isCatalogReady, useCursorFeed } from "./useAsyncResource";
import { useVisiblePolling } from "./usePolling";
import { useStatsAgents, useStatsOverview, useStatsSeries } from "./useStats";

const ACTIVE = new Set(["running", "queued", "leased", "waiting"]);
export interface AgentRunFeed { items: StatsRunRow[]; active: StatsRunRow[]; loading: boolean; loadingMore: boolean; failure: ApiFailure | null; hasMore: boolean; loadMore: () => void; reload: () => void; }

function useAgentStatsInput(agentId?: string) {
  const { timeZone } = useFormat();
  const range = useMemo(() => resolveStatsRange("7d", timeZone), [timeZone]);
  const filters = useMemo(() => (agentId ? { agentId } : {}), [agentId]);
  return { input: useMemo(() => ({ range, filters, timeZone }), [range, filters, timeZone]), range };
}
export const useWorkspaceAgentRuns = (c: ClientConfig) => useStatsAgents(c, useAgentStatsInput().input);
export function useAgentStats(c: ClientConfig, id: string) { const ov = useStatsOverview(c, useAgentStatsInput(id).input); useVisiblePolling(ov.reload, Boolean(id), 15_000); return ov; }
export function useAgentDailyRuns(c: ClientConfig, id: string) { const { input, range } = useAgentStatsInput(id); return useStatsSeries(c, input, range.bucket); }

export function useAgentRuns(config: ClientConfig, agentId: string): AgentRunFeed {
  const { input } = useAgentStatsInput(agentId);
  const params = useMemo(() => statsSearchParams(input), [input]);
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${agentId}`;
  const feed = useCursorFeed<StatsRunRow>(scope, isCatalogReady(config), async (cursor, signal) => {
    const p = await getStatsRuns(config, config.workspaceId!, params, { limit: 20, ...(cursor ? { cursor } : {}) }, signal);
    return { items: p.items, nextCursor: p.next_cursor ?? null, hasMore: Boolean(p.next_cursor) };
  });
  useVisiblePolling(() => void feed.reload(), Boolean(agentId), 15_000);
  const active = useMemo(() => feed.items.filter((r) => ACTIVE.has(r.state)), [feed.items]);
  return { items: feed.items, active, loading: feed.loading && !feed.items.length, loadingMore: feed.loadingMore, failure: feed.failure, hasMore: feed.hasMore, loadMore: () => void feed.loadMore(), reload: () => void feed.reload() };
}
