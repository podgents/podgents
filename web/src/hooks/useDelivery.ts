import { useEffect, useRef } from "react";

import type { ClientConfig, PageResult } from "@/lib/api";
import type { Connection } from "@/lib/identity";
import { listConnections } from "@/lib/api";
import { listDeploymentTargets, listEnvironmentScopes } from "@/lib/infra";
import {
  getApp,
  getAppBuild,
  getAppDeploy,
  diffAppEnvConfigVersions,
  getAppEnvConfig,
  getAppEnvConfigVersion,
  getAppInstanceLogs,
  getBuildTarget,
  getRelease,
  listAppBuilds,
  listAppBuildsPage,
  listAppConfigKeys,
  listAppDeploys,
  listAppEnvironments,
  listAppGitBranches,
  listAppGitCommits,
  listConfigSecretHistory,
  listConfigVariableHistory,
  listAppEnvChangesPage,
  listAppEnvConfigVersions,
  listAppEnvConfigVersionsPage,
  listAppInstances,
  listAppVersions,
  listAppVersionsPage,
  listEnvironmentServices,
  listApps,
  listAppsPage,
  listReleasesPage,
  queryAppEnvironmentLogs,
  type App,
  type AppBuild,
  type AppDeploy,
  type AppEnvChange,
  type AppEnvConfig,
  type AppEnvironmentSummary,
  type ConfigKeys,
  type AppLogPage,
  type AppVersion,
  type BuildTarget,
  type ConfigComparison,
  type ConfigVersionSummary,
  type EnvironmentServiceRegistry,
  type GitBranchInfo,
  type GitCommitsResult,
  type InstanceFilter,
  type InstanceReport,
  type LogQuery,
  type Release,
  type ReleaseSummary,
  type SecretRevision,
  type UnifiedLogPage,
  type UnifiedLogQuery,
  type VariableRevision,
} from "@/lib/delivery";
import { catalogKey, isCatalogReady, useResource, type ResourceState } from "./useCatalog";
import { usePagedList } from "./usePagedList";

/**
 * Application delivery read state.
 *
 * Shares `useResource` with catalog and infra: loading, failure and empty list are kept separate,
 * and stale requests are aborted when the workspace/app changes. In-progress resources (builds,
 * releases, instances, logs) poll on real state: keep fetching only while the server still reports
 * queued/running, and stop once terminal instead of faking progress with a fixed duration.
 */

function usePolling<T>(state: ResourceState<T>, enabled: boolean, pollMs: number, active: (data: T | null) => boolean) {
  const dataRef = useRef<T | null>(state.data);
  dataRef.current = state.data;
  const activeRef = useRef(active);
  activeRef.current = active;
  const reload = state.reload;

  useEffect(() => {
    if (!enabled || pollMs <= 0) return;
    const timer = setInterval(() => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      if (activeRef.current(dataRef.current)) reload();
    }, pollMs);
    return () => clearInterval(timer);
  }, [enabled, pollMs, reload]);

  return state;
}

export function useApps(config: ClientConfig, enabled = true) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<App[]>(
    catalogKey(config, "apps"),
    (signal) => listApps(config, workspaceId, signal),
    isCatalogReady(config) && enabled,
  );
}

/** App cards page by cursor; other views keep the full list for lookups. */
export function useAppsPaged(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<App>(
    catalogKey(config, "apps:paged"),
    (window, signal) => listAppsPage(config, workspaceId, window, signal),
    isCatalogReady(config),
  );
}

export function useApp(config: ClientConfig, appId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<App>(
    catalogKey(config, `app:${appId}`),
    (signal) => getApp(config, workspaceId, appId, signal),
    isCatalogReady(config) && Boolean(appId),
  );
}

export function useAppVersions(config: ClientConfig, appId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppVersion[]>(
    catalogKey(config, `app:${appId}:versions`),
    (signal) => listAppVersions(config, workspaceId, appId, signal),
    isCatalogReady(config) && Boolean(appId),
  );
}

/** Version list: driven by the page header; falls back to a full read when the endpoint has no pagination. */
export function useAppVersionsPaged(config: ClientConfig, appId: string) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<AppVersion>(
    catalogKey(config, `app:${appId}:versions:paged`),
    (window, signal) => listAppVersionsPage(config, workspaceId, appId, window, signal),
    isCatalogReady(config) && Boolean(appId),
  );
}

/** Build list: paged window; the caller decides whether to poll while builds are still running. */
export function useAppBuildsPaged(config: ClientConfig, appId: string, originRunId?: string) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<AppBuild>(
    catalogKey(config, `app:${appId}:builds:paged${originRunId ? `:origin:${originRunId}` : ""}`),
    (window, signal) => listAppBuildsPage(config, workspaceId, appId, window, signal, originRunId),
    isCatalogReady(config) && Boolean(appId),
  );
}

/** Release history, optionally scoped to one environment on the server. */
export function useReleasesPaged(config: ClientConfig, appId: string, environmentId?: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<ReleaseSummary>(
    catalogKey(config, `app:${appId}:releases:${environmentId ?? "all"}:paged`),
    (window, signal) =>
      listReleasesPage(
        config,
        workspaceId,
        appId,
        environmentId ? { ...window, environment_id: environmentId } : window,
        signal,
      ),
    isCatalogReady(config) && Boolean(appId) && (environmentId === undefined || Boolean(environmentId)),
  );
}

/** Change records. */
export function useAppChangesPaged(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<AppEnvChange>(
    catalogKey(config, `app:${appId}:changes:${environmentId ?? ""}:paged`),
    (window, signal) => listAppEnvChangesPage(config, workspaceId, appId, environmentId ?? "", window, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useAppBuilds(config: ClientConfig, appId: string) {
  const workspaceId = config.workspaceId ?? "";
  return usePolling(
    useResource<AppBuild[]>(
      catalogKey(config, `app:${appId}:builds`),
      (signal) => listAppBuilds(config, workspaceId, appId, signal),
      isCatalogReady(config) && Boolean(appId),
    ),
    isCatalogReady(config) && Boolean(appId),
    4000,
    (data) => Boolean(data?.some((build) => build.state === "queued" || build.state === "running")),
  );
}

export function useAppBuild(config: ClientConfig, appId: string, buildId: string | null, logLimit = 200) {
  const workspaceId = config.workspaceId ?? "";
  return usePolling(
    useResource<AppBuild>(
      catalogKey(config, `app:${appId}:build:${buildId ?? ""}:logs:${logLimit}`),
      (signal) => getAppBuild(config, workspaceId, appId, buildId ?? "", signal, logLimit),
      isCatalogReady(config) && Boolean(appId) && Boolean(buildId),
    ),
    isCatalogReady(config) && Boolean(buildId),
    3000,
    (data) => Boolean(data && (data.state === "queued" || data.state === "running")),
  );
}

export function useBuildTarget(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<BuildTarget>(
    catalogKey(config, "app:build-target"),
    (signal) => getBuildTarget(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useAppEnvironments(config: ClientConfig, appId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvironmentSummary[]>(
    catalogKey(config, `app:${appId}:environments`),
    (signal) => listAppEnvironments(config, workspaceId, appId, signal),
    isCatalogReady(config) && Boolean(appId),
  );
}

export interface AppConfigEntry {
  environmentId: string;
  config: AppEnvConfig | null;
}

/** Config read tagged with the environment it belongs to, so a key change cannot expose the previous environment's data. */
export function useAppConfigEntry(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppConfigEntry>(
    catalogKey(config, `app:${appId}:config-entry:${environmentId ?? ""}`),
    async (signal) => {
      try {
        return {
          environmentId: environmentId ?? "",
          config: await getAppEnvConfig(config, workspaceId, appId, environmentId ?? "", signal),
        };
      } catch (error) {
        if (error && typeof error === "object" && "code" in error && (error as { code?: string }).code === "not_found") {
          return { environmentId: environmentId ?? "", config: null };
        }
        throw error;
      }
    },
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useAppConfig(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvConfig | null>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}`),
    async (signal) => {
      try {
        return await getAppEnvConfig(config, workspaceId, appId, environmentId ?? "", signal);
      } catch (error) {
        // No config version exists before the first save: the server returns not_found, so show "unconfigured" instead of a failure.
        if (error && typeof error === "object" && "code" in error && (error as { code?: string }).code === "not_found") {
          return null;
        }
        throw error;
      }
    },
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersions(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigVersionSummary[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:versions`),
    (signal) => listAppEnvConfigVersions(config, workspaceId, appId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersionPage(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<PageResult<ConfigVersionSummary[]>>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:versions:page`),
    (signal) => listAppEnvConfigVersionsPage(config, workspaceId, appId, environmentId ?? "", undefined, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersion(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  configVersion: number | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvConfig>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:v${configVersion ?? ""}`),
    (signal) =>
      getAppEnvConfigVersion(config, workspaceId, appId, environmentId ?? "", configVersion ?? 0, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(configVersion),
  );
}

export function useConfigDiff(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  from: number | null,
  to: number | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigComparison>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:diff:${from ?? 0}:${to ?? 0}`),
    (signal) => diffAppEnvConfigVersions(config, workspaceId, appId, environmentId ?? "", from ?? 0, to ?? 0, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && from !== null && to !== null && to > 0,
  );
}

export function useConfigKeys(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigKeys>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:keys`),
    (signal) => listAppConfigKeys(config, workspaceId, appId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useVariableHistory(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  key: string | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<VariableRevision[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:variable:${key ?? ""}`),
    (signal) => listConfigVariableHistory(config, workspaceId, appId, environmentId ?? "", key ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(key),
  );
}

export function useSecretHistory(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  key: string | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<SecretRevision[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:secret:${key ?? ""}`),
    (signal) => listConfigSecretHistory(config, workspaceId, appId, environmentId ?? "", key ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(key),
  );
}

export function useRelease(config: ClientConfig, appId: string, releaseId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return usePolling(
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
  return usePolling(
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

// —— Cross-environment aggregation (one read for the app list instead of per-app N+1 requests) ——

interface AppEnvironmentIndex {
  nameById: Map<string, string>;
  clusterIdsByEnv: Map<string, string[]>;
  /** app_id → scopes and target states per environment. */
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
  return usePolling(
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
  return usePolling(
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
