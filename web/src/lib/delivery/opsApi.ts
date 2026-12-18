import {
  baseUrl,
  encodeSegment,
  getJson,
  postJson,
  putJson,
  requestPage,
  type ClientConfig,
  type PageResult,
} from "../api";
import { appEnvPath, appPath, type DeliveryWindow } from "./appsApi";
import type {
  AppEnvChange,
  AppLogPage,
  InstanceFilter,
  InstanceReport,
  LogQuery,
  Release,
  ReleaseSummary,
} from "./releaseTypes";

/** Release history, rollback/retry, scaling/restarts, and per-pod instance log endpoints. */

interface ReleaseCreate {
  health_receipt_id?: string;
  environment_id: string;
  app_version_id?: string;
  app_config_version?: number;
  intent?: "deploy" | "rollback";
  rollback_of_release_id?: string;
  acknowledge_scope_change?: boolean;
  replica_choice?: "config" | "baseline";
}

interface RestartInput {
  cluster_ids?: string[];
}

interface ScaleInput {
  replicas: number;
  cluster_ids?: string[];
}

export function listReleases(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  params: { environment_id?: string; limit?: number } = {},
  signal?: AbortSignal,
) {
  return getJson<ReleaseSummary[]>(
    config,
    appPath(workspaceId, appId, "/releases", {
      environment_id: params.environment_id,
      limit: params.limit || undefined,
    }),
    signal,
  );
}

export function listReleasesPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  params: { environment_id?: string } & DeliveryWindow = {},
  signal?: AbortSignal,
): Promise<PageResult<ReleaseSummary[]>> {
  return requestPage<ReleaseSummary[]>(
    config,
    appPath(workspaceId, appId, "/releases", {
      environment_id: params.environment_id,
      limit: params.limit,
      cursor: params.cursor,
    }),
    { signal },
  );
}

export function createRelease(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  body: ReleaseCreate,
  key?: string,
) {
  return postJson<Release>(config, appPath(workspaceId, appId, "/releases"), body, { idempotencyKey: key });
}

export function getRelease(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  releaseId: string,
  signal?: AbortSignal,
) {
  return getJson<Release>(config, appPath(workspaceId, appId, `/releases/${encodeSegment(releaseId)}`), signal);
}

export function retryFailedTargets(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  releaseId: string,
  key?: string,
) {
  return postJson<Release>(
    config,
    appPath(workspaceId, appId, `/releases/${encodeSegment(releaseId)}/retry-failed`),
    undefined,
    { idempotencyKey: key },
  );
}

export function restartAppInstances(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: RestartInput = {},
  key?: string,
) {
  return postJson<AppEnvChange>(config, appEnvPath(workspaceId, appId, environmentId, "/restart"), body, {
    idempotencyKey: key,
  });
}

export function scaleAppReplicas(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: ScaleInput,
  key?: string,
) {
  return putJson<AppEnvChange>(config, appEnvPath(workspaceId, appId, environmentId, "/replicas"), body, {
    idempotencyKey: key,
  });
}

export function listAppEnvChanges(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  limit = 50,
  signal?: AbortSignal,
) {
  return getJson<AppEnvChange[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/changes", { limit }),
    signal,
  );
}

export function listAppEnvChangesPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  page: DeliveryWindow = {},
  signal?: AbortSignal,
): Promise<PageResult<AppEnvChange[]>> {
  return requestPage<AppEnvChange[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/changes", { limit: page.limit, cursor: page.cursor }),
    { signal },
  );
}

export function listAppInstances(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  filter: InstanceFilter = {},
  signal?: AbortSignal,
) {
  return getJson<InstanceReport>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/instances", {
      cluster_id: filter.cluster_id,
      state: filter.state,
      q: filter.q,
    }),
    signal,
  );
}

export function getAppInstanceLogs(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  pod: string,
  query: LogQuery = {},
  signal?: AbortSignal,
) {
  return getJson<AppLogPage>(
    config,
    appEnvPath(workspaceId, appId, environmentId, `/instances/${encodeSegment(pod)}/logs`, {
      cluster_id: query.cluster_id,
      container: query.container,
      tail: query.tail,
      since: query.since,
      keyword: query.keyword,
    }),
    signal,
  );
}

/** Builds the SSE URL for following pod logs with optional `since` resume cursor. */
export function logStreamUrl(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  pod: string,
  query: LogQuery = {},
): string {
  const path = appEnvPath(workspaceId, appId, environmentId, `/instances/${encodeSegment(pod)}/logs`, {
    follow: true,
    cluster_id: query.cluster_id,
    container: query.container,
    tail: query.tail,
    since: query.since,
    keyword: query.keyword,
  });
  return `${baseUrl({ ...config, baseUrl: config.baseUrl ?? "" })}${path}`;
}
