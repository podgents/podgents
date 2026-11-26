import { useMemo } from "react";

import { catalogKey, isCatalogReady, useResource, type ResourceState } from "@/hooks/useCatalog";
import type { ClientConfig } from "@/lib/api";
import { listAgents, listProjects, type Agent, type Project } from "@/lib/catalog";
import { listEnvironments, type Environment } from "@/lib/infra";
import {
  getStatsBreakdown,
  getStatsOverview,
  getStatsQuotas,
  getStatsSeries,
  listAppOptions,
  statsSearchParams,
  type StatsAppOption,
  type StatsBreakdown,
  type StatsFilters,
  type StatsOverview,
  type StatsQuotasOverview,
  type ResolvedStatsRange,
  type StatsSeries,
} from "@/lib/stats";

/**
 * Stats reading.
 *
 * Each view issues its own request; the key combines the absolute time window,
 * time zone, and filters: switching language does not refetch (display only),
 * changing time or filters does. Loading, failure, and empty data are distinct
 * states from `useResource`, so failures are never rendered as "no data".
 */

interface StatsInput {
  range: ResolvedStatsRange;
  filters: StatsFilters;
  timeZone: string;
}

function queryKey(config: ClientConfig, input: StatsInput, suffix: string): string {
  const { filters } = input;
  return catalogKey(
    config,
    [
      "stats",
      suffix,
      input.range.from.toISOString(),
      input.range.to.toISOString(),
      input.timeZone,
      filters.projectId ?? "",
      filters.agentId ?? "",
      filters.tool ?? "",
      filters.appId ?? "",
      filters.environmentId ?? "",
    ].join(":"),
  );
}

export function useStatsOverview(config: ClientConfig, input: StatsInput): ResourceState<StatsOverview> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<StatsOverview>(
    queryKey(config, input, "overview"),
    (signal) => getStatsOverview(config, workspaceId, statsSearchParams(input), signal),
    isCatalogReady(config),
  );
}

export function useStatsSeries(config: ClientConfig, input: StatsInput, bucket: "day" | "hour"): ResourceState<StatsSeries> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<StatsSeries>(
    queryKey(config, input, `series:${bucket}`),
    (signal) => getStatsSeries(config, workspaceId, statsSearchParams({ ...input, bucket }), signal),
    isCatalogReady(config),
  );
}

/** Run counts per agent: the runs segment with `dimension=agent`. */
export function useStatsAgents(config: ClientConfig, input: StatsInput): ResourceState<StatsBreakdown> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<StatsBreakdown>(
    queryKey(config, input, "breakdown:agent"),
    (signal) => getStatsBreakdown(config, workspaceId, statsSearchParams(input), "agent", signal),
    isCatalogReady(config),
  );
}

export function useStatsQuotas(config: ClientConfig): ResourceState<StatsQuotasOverview> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<StatsQuotasOverview>(
    catalogKey(config, "stats:quotas"),
    (signal) => getStatsQuotas(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

/** Deploys and rollbacks by environment; cards show rollback rate, or "—" when the denominator is zero. */
export function useStatsEnvironments(config: ClientConfig, input: StatsInput): ResourceState<StatsBreakdown> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<StatsBreakdown>(
    queryKey(config, input, "breakdown:environment"),
    (signal) => getStatsBreakdown(config, workspaceId, statsSearchParams(input), "environment", signal),
    isCatalogReady(config),
  );
}

interface StatsFilterOptions {
  projects: ResourceState<Project[]>;
  agents: ResourceState<Agent[]>;
  apps: ResourceState<StatsAppOption[]>;
  environments: ResourceState<Environment[]>;
}

/**
 * Options for the filter chips.
 * The app catalog may be empty for members without permission, so chips show
 * only existing items and never fake an "all apps" entry.
 */
export function useStatsFilterOptions(config: ClientConfig): StatsFilterOptions {
  const workspaceId = config.workspaceId ?? "";
  const ready = isCatalogReady(config);
  const projects = useResource<Project[]>(
    catalogKey(config, "stats:options:projects"),
    (signal) => listProjects(config, workspaceId, signal),
    ready,
  );
  const agents = useResource<Agent[]>(
    catalogKey(config, "stats:options:agents"),
    (signal) => listAgents(config, workspaceId, signal),
    ready,
  );
  const apps = useResource<StatsAppOption[]>(
    catalogKey(config, "stats:options:apps"),
    (signal) => listAppOptions(config, workspaceId, signal),
    ready,
  );
  const environments = useResource<Environment[]>(
    catalogKey(config, "stats:options:environments"),
    (signal) => listEnvironments(config, workspaceId, signal),
    ready,
  );
  return useMemo(() => ({ projects, agents, apps, environments }), [projects, agents, apps, environments]);
}
