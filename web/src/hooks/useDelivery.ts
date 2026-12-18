import type { ClientConfig } from "@/lib/api";
import {
  getApp,
  getAppBuild,
  getBuildTarget,
  listAppBuilds,
  listAppBuildsPage,
  listAppEnvChangesPage,
  listAppEnvironments,
  listApps,
  listAppsPage,
  listAppVersions,
  listAppVersionsPage,
  listReleasesPage,
  type App,
  type AppBuild,
  type AppEnvChange,
  type AppEnvironmentSummary,
  type AppVersion,
  type BuildTarget,
  type ReleaseSummary,
} from "@/lib/delivery";
import { catalogKey, isCatalogReady, useResource } from "./useCatalog";
import { usePagedList } from "./usePagedList";
import { usePollingResource } from "./delivery/usePollingResource";

export {
  useAppConfig,
  useAppConfigEntry,
  useConfigDiff,
  useConfigKeys,
  useConfigVersion,
  useConfigVersionPage,
  useConfigVersions,
  useSecretHistory,
  useVariableHistory,
  type AppConfigEntry,
} from "./delivery/useAppConfigHooks";
export {
  useAppDeploy,
  useAppDeploys,
  useAppEnvironmentIndex,
  useAppEnvironmentLogs,
  useAppGitBranches,
  useAppGitCommits,
  useAppInstanceLogs,
  useAppInstances,
  useDeliveryConnections,
  useEnvironmentServices,
  useRelease,
} from "./delivery/useAppRuntimeHooks";

/**
 * Application delivery read state.
 *
 * Shares `useResource` with catalog and infra: loading, failure and empty list are kept separate,
 * and stale requests are aborted when the workspace/app changes. In-progress resources poll on
 * real server state and stop once terminal.
 */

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
  return usePollingResource(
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
  return usePollingResource(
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
