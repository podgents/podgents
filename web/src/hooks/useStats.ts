import { useMemo } from "react";
import type { ClientConfig } from "@/lib/api";
import { listAgents, listProjects } from "@/lib/catalog";
import { listEnvironments } from "@/lib/infra";
import * as stats from "@/lib/stats";
import { useWsResource } from "./useAsyncResource";

interface StatsInput { range: stats.ResolvedStatsRange; filters: stats.StatsFilters; timeZone: string; }
const keyOf = ({ range, filters: f, timeZone }: StatsInput, s: string) =>
  ["stats", s, range.from.toISOString(), range.to.toISOString(), timeZone, f.projectId ?? "", f.agentId ?? "", f.tool ?? "", f.appId ?? "", f.environmentId ?? ""].join(":");

export const useStatsOverview = (c: ClientConfig, i: StatsInput) => useWsResource(c, keyOf(i, "overview"), (ws, s) => stats.getStatsOverview(c, ws, stats.statsSearchParams(i), s));
export const useStatsSeries = (c: ClientConfig, i: StatsInput, bucket: "day" | "hour") => useWsResource(c, keyOf(i, `series:${bucket}`), (ws, s) => stats.getStatsSeries(c, ws, stats.statsSearchParams({ ...i, bucket }), s));
export const useStatsAgents = (c: ClientConfig, i: StatsInput) => useWsResource(c, keyOf(i, "breakdown:agent"), (ws, s) => stats.getStatsBreakdown(c, ws, stats.statsSearchParams(i), "agent", s));
export const useStatsQuotas = (c: ClientConfig) => useWsResource(c, "stats:quotas", (ws, s) => stats.getStatsQuotas(c, ws, s));
export const useStatsEnvironments = (c: ClientConfig, i: StatsInput) => useWsResource(c, keyOf(i, "breakdown:environment"), (ws, s) => stats.getStatsBreakdown(c, ws, stats.statsSearchParams(i), "environment", s));

export function useStatsFilterOptions(c: ClientConfig) {
  const projects = useWsResource(c, "stats:options:projects", (ws, s) => listProjects(c, ws, s));
  const agents = useWsResource(c, "stats:options:agents", (ws, s) => listAgents(c, ws, s));
  const apps = useWsResource(c, "stats:options:apps", (ws, s) => stats.listAppOptions(c, ws, s));
  const environments = useWsResource(c, "stats:options:environments", (ws, s) => listEnvironments(c, ws, s));
  return useMemo(() => ({ projects, agents, apps, environments }), [projects, agents, apps, environments]);
}
