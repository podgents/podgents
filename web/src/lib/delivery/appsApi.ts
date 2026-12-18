import {
  createWorkspaceResourceClient,
  encodeSegment,
  getJson,
  postJson,
  putJson,
  requestPage,
  withQuery,
  workspacePath,
  type ClientConfig,
  type PageResult,
  type QueryParamValue,
} from "../api";
import type {
  App,
  AppBuild,
  AppCreate,
  AppVersion,
  BuildStrategy,
  BuildTarget,
  EnvironmentServiceRegistry,
} from "./appTypes";
import type {
  AppEnvConfig,
  AppEnvConfigWrite,
  AppEnvironmentSummary,
  ConfigComparison,
  ConfigKeys,
  ConfigSyncPlan,
  ConfigSyncWrite,
  ConfigVersionSummary,
  SecretRevision,
  VariableRevision,
} from "./configTypes";

/** App, version, build, build-target, environment-config, and service-registry API endpoints. */

type AppUpdate = Partial<AppCreate>;

interface AppBuildCreate {
  branch?: string;
  commit?: string;
  build_args?: Record<string, string>;
  image_ref?: string;
  platform?: string;
  origin_run_id?: string;
}

export interface DeliveryWindow {
  limit?: number;
  cursor?: string;
}

const apps = createWorkspaceResourceClient("/apps");

export function appPath(
  workspaceId: string,
  appId: string,
  suffix = "",
  query?: Record<string, QueryParamValue>,
): string {
  return apps.item(workspaceId, appId, suffix, query);
}

export function appEnvPath(
  workspaceId: string,
  appId: string,
  environmentId: string,
  suffix = "",
  query?: Record<string, QueryParamValue>,
): string {
  return appPath(workspaceId, appId, `/environments/${encodeSegment(environmentId)}${suffix}`, query);
}

export function listApps(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return apps.list<App[]>(config, workspaceId, undefined, signal);
}

export function listAppsPage(
  config: ClientConfig,
  workspaceId: string,
  window: DeliveryWindow,
  signal?: AbortSignal,
) {
  return apps.listPage<App[]>(config, workspaceId, { limit: window.limit, cursor: window.cursor }, signal);
}

export function createApp(config: ClientConfig, workspaceId: string, body: AppCreate) {
  return apps.create<App>(config, workspaceId, body);
}

export function getApp(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return apps.get<App>(config, workspaceId, appId, signal);
}

export function updateApp(config: ClientConfig, workspaceId: string, appId: string, body: AppUpdate, version?: number) {
  return apps.patch<App>(config, workspaceId, appId, body, { ifMatch: version });
}

export function listAppVersions(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return getJson<AppVersion[]>(config, appPath(workspaceId, appId, "/versions"), signal);
}

export function listAppVersionsPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  page: DeliveryWindow = {},
  signal?: AbortSignal,
): Promise<PageResult<AppVersion[]>> {
  return requestPage<AppVersion[]>(
    config,
    appPath(workspaceId, appId, "/versions", { limit: page.limit, cursor: page.cursor }),
    { signal },
  );
}

export function listAppBuilds(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return getJson<AppBuild[]>(config, appPath(workspaceId, appId, "/builds"), signal);
}

export function listAppBuildsPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  page: DeliveryWindow = {},
  signal?: AbortSignal,
  originRunId?: string,
): Promise<PageResult<AppBuild[]>> {
  return requestPage<AppBuild[]>(
    config,
    appPath(workspaceId, appId, "/builds", {
      origin_run_id: originRunId,
      limit: page.limit,
      cursor: page.cursor,
    }),
    { signal },
  );
}

export function createAppBuild(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  body: AppBuildCreate = {},
  key?: string,
) {
  return postJson<AppBuild>(config, appPath(workspaceId, appId, "/builds"), body, { idempotencyKey: key });
}

export function getAppBuild(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  buildId: string,
  signal?: AbortSignal,
  logLimit?: number,
  beforeSeq?: number,
) {
  return getJson<AppBuild>(
    config,
    appPath(workspaceId, appId, `/builds/${encodeSegment(buildId)}`, {
      log_limit: logLimit || undefined,
      log_before_seq: beforeSeq,
    }),
    signal,
  );
}

export function retryAppBuild(config: ClientConfig, workspaceId: string, appId: string, buildId: string, key?: string) {
  return postJson<AppBuild>(config, appPath(workspaceId, appId, `/builds/${encodeSegment(buildId)}/retry`), undefined, {
    idempotencyKey: key,
  });
}

export function getBuildTarget(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<BuildTarget>(config, workspacePath(workspaceId, "/build-target"), signal);
}

export function setBuildTarget(
  config: ClientConfig,
  workspaceId: string,
  body: { strategy: BuildStrategy; machine_ids: string[] },
) {
  return putJson<BuildTarget>(config, workspacePath(workspaceId, "/build-target"), body);
}

export function getAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return getJson<AppEnvConfig>(config, appEnvPath(workspaceId, appId, environmentId, "/config"), signal);
}

export function saveAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: AppEnvConfigWrite,
  key?: string,
) {
  return putJson<AppEnvConfig>(config, appEnvPath(workspaceId, appId, environmentId, "/config"), body, {
    idempotencyKey: key,
  });
}

export function listAppEnvironments(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  signal?: AbortSignal,
) {
  return getJson<AppEnvironmentSummary[]>(config, appPath(workspaceId, appId, "/environments"), signal);
}

export function listAppEnvConfigVersions(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
  before?: number,
) {
  return getJson<ConfigVersionSummary[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/config/versions", {
      before: before && before > 0 ? before : undefined,
    }),
    signal,
  );
}

export function getAppEnvConfigVersion(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  configVersion: number,
  signal?: AbortSignal,
) {
  return getJson<AppEnvConfig>(
    config,
    appEnvPath(workspaceId, appId, environmentId, `/config/versions/${configVersion}`),
    signal,
  );
}

export function listAppEnvConfigVersionsPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  before?: number,
  signal?: AbortSignal,
): Promise<PageResult<ConfigVersionSummary[]>> {
  return requestPage<ConfigVersionSummary[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/config/versions", {
      before: before && before > 0 ? before : undefined,
    }),
    { signal },
  );
}

export function diffAppEnvConfigVersions(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  from: number,
  to: number,
  signal?: AbortSignal,
) {
  return getJson<ConfigComparison>(
    config,
    appEnvPath(workspaceId, appId, environmentId, "/config/diff", { from, to }),
    signal,
  );
}

export function listAppConfigKeys(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return getJson<ConfigKeys>(config, appEnvPath(workspaceId, appId, environmentId, "/config/keys"), signal);
}

export function listConfigVariableHistory(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  key: string,
  signal?: AbortSignal,
) {
  return getJson<VariableRevision[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, `/config/variables/${encodeSegment(key)}/history`),
    signal,
  );
}

export function listConfigSecretHistory(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  key: string,
  signal?: AbortSignal,
) {
  return getJson<SecretRevision[]>(
    config,
    appEnvPath(workspaceId, appId, environmentId, `/config/secrets/${encodeSegment(key)}/history`),
    signal,
  );
}

export function syncAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  targetEnvironmentId: string,
  body: ConfigSyncWrite,
  key?: string,
) {
  return postJson<ConfigSyncPlan>(config, appEnvPath(workspaceId, appId, targetEnvironmentId, "/config/sync"), body, {
    idempotencyKey: key,
  });
}

export function listEnvironmentServices(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return getJson<EnvironmentServiceRegistry>(
    config,
    workspacePath(workspaceId, withQuery(`/environments/${encodeSegment(environmentId)}/services`)),
    signal,
  );
}
