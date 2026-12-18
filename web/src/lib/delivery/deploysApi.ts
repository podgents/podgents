import { baseUrl, encodeSegment, getJson, idempotencyKey, postJson, type ClientConfig } from "../api";
import { appEnvPath, appPath } from "./appsApi";
import type { AppEnvConfig, AppEnvConfigWrite } from "./configTypes";
import type {
  AppDeploy,
  AppDeployCreate,
  GitBranchInfo,
  GitCommitsResult,
  GitCompareInfo,
  ResolveConflictPayload,
  UnifiedLogPage,
  UnifiedLogQuery,
} from "./deployTypes";
import type { Release } from "./releaseTypes";

/** Git ref queries, unified deploys, conflict resolution, save-and-restart, and unified logs APIs. */

export function listAppGitBranches(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return getJson<GitBranchInfo[]>(config, appPath(workspaceId, appId, "/git/branches"), signal);
}

export function listAppGitCommits(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  branch?: string,
  limit = 20,
  signal?: AbortSignal,
) {
  return getJson<GitCommitsResult>(
    config,
    appPath(workspaceId, appId, "/git/commits", { limit, branch }),
    signal,
  );
}

export function compareAppGitBranches(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  base: string,
  head: string,
  signal?: AbortSignal,
) {
  return getJson<GitCompareInfo>(config, appPath(workspaceId, appId, "/git/compare", { base, head }), signal);
}

export function createAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  body: AppDeployCreate,
  key?: string,
) {
  return postJson<AppDeploy>(config, appPath(workspaceId, appId, "/deploys"), body, {
    idempotencyKey: key ?? idempotencyKey(),
  });
}

export function listAppDeploys(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId?: string,
  signal?: AbortSignal,
) {
  return getJson<AppDeploy[]>(
    config,
    appPath(workspaceId, appId, "/deploys", { environment_id: environmentId }),
    signal,
  );
}

export function getAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  signal?: AbortSignal,
) {
  return getJson<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeSegment(deployId)}`), signal);
}

export function resolveAppDeployConflict(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  body: ResolveConflictPayload,
  key?: string,
) {
  return postJson<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeSegment(deployId)}/resolve`), body, {
    idempotencyKey: key ?? idempotencyKey(),
  });
}

export function retryAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  key?: string,
) {
  return postJson<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeSegment(deployId)}/retry`), {}, {
    idempotencyKey: key ?? idempotencyKey(),
  });
}

export function cancelAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  key?: string,
) {
  return postJson<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeSegment(deployId)}/cancel`), {}, {
    idempotencyKey: key ?? idempotencyKey(),
  });
}

export function saveAndRestartAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: AppEnvConfigWrite,
  key?: string,
) {
  return postJson<{ config: AppEnvConfig; release: Release | null }>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/config/save-and-restart"),
    body,
    { idempotencyKey: key ?? idempotencyKey() },
  );
}

export function queryAppEnvironmentLogs(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  query: UnifiedLogQuery = {},
  signal?: AbortSignal,
) {
  return getJson<UnifiedLogPage>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/logs", {
      instance: query.instance,
      container: query.container,
      level: query.level,
      q: query.q,
      from: query.from,
      to: query.to,
      before_ts: query.before_ts,
      before_id: query.before_id || undefined,
      limit: query.limit || undefined,
    }),
    signal,
  );
}

export function unifiedLogStreamUrl(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  query: UnifiedLogQuery = {},
): string {
  const path = appEnvPath(workspaceId, appId, environmentId, "/logs", {
    follow: true,
    instance: query.instance,
    container: query.container,
    level: query.level,
    q: query.q,
  });
  return `${baseUrl({ ...config, baseUrl: config.baseUrl ?? "" })}${path}`;
}
