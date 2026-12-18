import type { ClientConfig } from "@/lib/api";
import { listConnections } from "@/lib/api";
import type { Connection } from "@/lib/identity";
import { listDeploymentTargets, listEnvironmentScopes } from "@/lib/infra";
import {
  getAppDeploy,
  getAppInstanceLogs,
  getRelease,
  listAppDeploys,
  listAppGitBranches,
  listAppGitCommits,
  listAppInstances,
  listEnvironmentServices,
  queryAppEnvironmentLogs,
  type AppDeploy,
  type AppLogPage,
  type EnvironmentServiceRegistry,
  type GitBranchInfo,
  type GitCommitsResult,
  type InstanceFilter,
  type InstanceReport,
  type LogQuery,
  type Release,
  type UnifiedLogPage,
  type UnifiedLogQuery,
} from "@/lib/delivery";
import { catalogKey, isCatalogReady, useResource } from "../useCatalog";
import { usePollingResource } from "./usePollingResource";

export function useRelease(config: ClientConfig, appId: string, releaseId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePollingResource(
    useResource<Release>(
      catalogKey(config, `app:${appId}:release:${releaseId ?? ""}`),
      (signal) => getRelease(config, workspaceId, appId, releaseId ?? "", signal),
      isCatalogReady(config) && Boolean(appId) && Boolean(releaseId),
    ),
    isCatalogReady(config) && Boolean(releaseId),
    2000,
    (data) => Boolean(data && (data.state === "created" || data.state === "deploying" || data.health_receipt?.status === "observing")),
  );
}

export function useAppInstances(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  filter: InstanceFilter,
  enabled = true,
) {
  const workspaceId = config.workspaceId ?? "";
  const filterKey = `${filter.cluster_id ?? ""}|${filter.state ?? ""}|${filter.q ?? ""}`;
  return usePollingResource(
    useResource<InstanceReport>(
      catalogKey(config, `app:${appId}:instances:${environmentId ?? ""}:${filterKey}`),
      (signal) => listAppInstances(config, workspaceId, appId, environmentId ?? "", filter, signal),
      isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && enabled,
    ),
    isCatalogReady(config) && enabled,
    15000,
    () => true,
  );
}

export function useAppInstanceLogs(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  pod: string | null,
  query: LogQuery,
  enabled: boolean,
) {
  const workspaceId = config.workspaceId ?? "";
  const key = `${pod ?? ""}|${query.cluster_id ?? ""}|${query.keyword ?? ""}|${query.since ?? ""}|${query.tail ?? ""}`;
  return useResource<AppLogPage>(
    catalogKey(config, `app:${appId}:logs:${environmentId ?? ""}:${key}`),
    (signal) =>
      getAppInstanceLogs(config, workspaceId, appId, environmentId ?? "", pod ?? "", query, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(pod) && enabled,
  );
}

/** Build/release forms need Git and registry connections; fetch only those two kinds — MCP/SMTP do not appear in apps. */
export function useDeliveryConnections(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Connection[]>(
    catalogKey(config, "app:connections"),
    async (signal) => {
      const items = await listConnections(config, workspaceId, signal);
      return items.filter((connection) => connection.kind === "git" || connection.kind === "registry");
    },
    isCatalogReady(config),
  );
}

interface AppEnvironmentIndex {
  nameById: Map<string, string>;
  clusterIdsByEnv: Map<string, string[]>;
  /** app_id -> scopes and target states per environment. */
  byApp: Map<string, Map<string, { clusterIds: string[]; states: string[] }>>;
}

export function useAppEnvironmentIndex(config: ClientConfig, environments: { id: string; name: string; cluster_ids?: string[] }[]) {
  const workspaceId = config.workspaceId ?? "";
  const ids = environments.map((environment) => environment.id).sort();
  const key = ids.join(",");
  return useResource<AppEnvironmentIndex>(
    catalogKey(config, `app:env-index:${key}`),
    async (signal) => {
      const [scopes, targets] = await Promise.all([
        Promise.all(ids.map((id) => listEnvironmentScopes(config, workspaceId, id, signal))),
        Promise.all(ids.map((id) => listDeploymentTargets(config, workspaceId, id, signal))),
      ]);
      const byApp = new Map<string, Map<string, { clusterIds: string[]; states: string[] }>>();
      const clusterIdsByEnv = new Map<string, string[]>();
      ids.forEach((environmentId, index) => {
        const environmentClusterIds = environments.find((item) => item.id === environmentId)?.cluster_ids ?? [];
        clusterIdsByEnv.set(environmentId, environmentClusterIds);
        for (const scope of scopes[index] ?? []) {
          const exit = new Set(scope.deltas?.exit ?? []);
          const clusterIds = (scope.cluster_ids ?? []).filter((clusterId) => !exit.has(clusterId));
          const states = (targets[index] ?? [])
            .filter((target) => target.app_id === scope.app_id && target.environment_id === environmentId)
            .map((target) => target.state);
          const perApp = byApp.get(scope.app_id) ?? new Map<string, { clusterIds: string[]; states: string[] }>();
          perApp.set(environmentId, { clusterIds, states });
          byApp.set(scope.app_id, perApp);
        }
      });
      return {
        nameById: new Map(environments.map((environment) => [environment.id, environment.name])),
        clusterIdsByEnv,
        byApp,
      };
    },
    isCatalogReady(config) && ids.length > 0,
  );
}

/** Unified deploy history for an app environment, polling while any deploy is building or deploying. */
export function useAppDeploys(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePollingResource(
    useResource<AppDeploy[]>(
      catalogKey(config, `app:${appId}:deploys:${environmentId ?? ""}`),
      (signal) => listAppDeploys(config, workspaceId, appId, environmentId ?? undefined, signal),
      isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
    ),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
    3000,
    (data) => Boolean(data?.some((d) => d.state === "building" || d.state === "deploying")),
  );
}

/** Single deploy detail, polling while building or deploying. */
export function useAppDeploy(config: ClientConfig, appId: string, deployId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePollingResource(
    useResource<AppDeploy>(
      catalogKey(config, `app:${appId}:deploy:${deployId ?? ""}`),
      (signal) => getAppDeploy(config, workspaceId, appId, deployId ?? "", signal),
      isCatalogReady(config) && Boolean(appId) && Boolean(deployId),
    ),
    isCatalogReady(config) && Boolean(appId) && Boolean(deployId),
    3000,
    (data) => Boolean(data && (data.state === "building" || data.state === "deploying")),
  );
}

/** Remote Git branches fetched on demand for a Git-sourced app. */
export function useAppGitBranches(config: ClientConfig, appId: string, enabled: boolean) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<GitBranchInfo[]>(
    catalogKey(config, `app:${appId}:git:branches`),
    (signal) => listAppGitBranches(config, workspaceId, appId, signal),
    isCatalogReady(config) && Boolean(appId) && enabled,
  );
}

/** Recent commits on a branch fetched from the hosting API when supported. */
export function useAppGitCommits(
  config: ClientConfig,
  appId: string,
  branch: string | undefined,
  enabled: boolean,
  limit = 20,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<GitCommitsResult>(
    catalogKey(config, `app:${appId}:git:commits:${branch ?? ""}:${limit}`),
    (signal) => listAppGitCommits(config, workspaceId, appId, branch, limit, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(branch) && enabled,
  );
}

/** Unified PG-backed application environment logs query. */
export function useAppEnvironmentLogs(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  query: UnifiedLogQuery,
  enabled = true,
) {
  const workspaceId = config.workspaceId ?? "";
  const queryKey = JSON.stringify(query);
  return useResource<UnifiedLogPage>(
    catalogKey(config, `app:${appId}:env:${environmentId ?? ""}:logs:${queryKey}`),
    (signal) => queryAppEnvironmentLogs(config, workspaceId, appId, environmentId ?? "", query, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && enabled,
  );
}

/** Native service registry for one environment. */
export function useEnvironmentServices(config: ClientConfig, environmentId: string | null, enabled = true) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<EnvironmentServiceRegistry>(
    catalogKey(config, `env:${environmentId ?? ""}:services`),
    (signal) => listEnvironmentServices(config, workspaceId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(environmentId) && enabled,
  );
}
