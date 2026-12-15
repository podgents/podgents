import { idempotencyKey, request, requestPage, type ClientConfig, type PageResult } from "./api";
import type { AppEnvironmentScope } from "./infra";
import type { MessageKey } from "./messages";

/**
 * App delivery and operations contract.
 *
 * Mirrors the `delivery` group of `contracts/api/v1/openapi.yaml`
 * (App, AppVersion, AppBuild, BuildTarget, AppEnvConfig, Release, AppEnvChange,
 * InstanceReport, AppLogPage); implemented in `server/internal/app` and `server/internal/release`.
 *
 * Holds only the fields and display derivations the UI needs.
 * Status, phase, health, ingress, pending state and snapshots follow server records, never local timers.
 */

export interface StableKey {
  body: string;
  key: string;
}

/**
 * Retries of one logical operation reuse its idempotency key:
 * the same body keeps the key, a changed body is a new operation.
 */
export function stableKey(current: StableKey | null, body: unknown): StableKey {
  const encoded = JSON.stringify(body);
  if (current && current.body === encoded) return current;
  return { body: encoded, key: idempotencyKey() };
}

function workspacePath(workspaceId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

function appPath(workspaceId: string, appId: string, suffix = ""): string {
  return workspacePath(workspaceId, `/apps/${encodeURIComponent(appId)}${suffix}`);
}

// Apps and versions

export type AppSource = "git" | "image";
export type WorkloadKind = "deployment" | "statefulset";
export type PodAntiAffinityMode = "none" | "preferred" | "required";
export type PodManagementPolicy = "OrderedReady" | "Parallel";

export interface ServicePort {
  name: string;
  port: number;
  target_port?: number;
  protocol?: "TCP" | "UDP";
}

export interface AutoscalingConfig {
  enabled: boolean;
  min_replicas?: number;
  max_replicas?: number;
  target_cpu_utilization?: number;
}

export interface ClusterTopology {
  pod_anti_affinity?: PodAntiAffinityMode;
  headless_service?: boolean;
  pod_management_policy?: PodManagementPolicy;
  min_available?: string;
  autoscaling?: AutoscalingConfig;
}

export interface VolumeClaim {
  name: string;
  mount_path: string;
  size: string;
  storage_class?: string;
  access_mode?: "ReadWriteOnce" | "ReadWriteMany" | "ReadOnlyMany";
}

export interface ComponentConfig {
  name: string;
  workload_kind: WorkloadKind;
  image_ref?: string;
  registry_connection_id?: string;
  service_port: number;
  ports?: ServicePort[];
  replicas: number;
  command?: string[];
  args?: string[];
  resources?: AppResources;
  health_check?: AppHealthCheck;
  env?: Record<string, string>;
  secrets?: SecretRef[];
  secret_ops?: SecretWrite[];
  cluster?: ClusterTopology;
  volumes?: VolumeClaim[];
}

export interface ServiceLink {
  app_id: string;
  component_name?: string;
  alias?: string;
}

export interface EnvironmentServicePort {
  name: string;
  port: number;
  target_port?: number;
  protocol: string;
}

export interface EnvironmentServiceCluster {
  cluster_id: string;
  cluster_name: string;
  namespace: string;
  state: string;
  replicas: number;
}

export interface EnvironmentService {
  app_id: string;
  app_name: string;
  component_name?: string;
  service_name: string;
  short_dns: string;
  dns_name: string;
  headless_dns?: string;
  workload_kind: WorkloadKind;
  namespace: string;
  ports: EnvironmentServicePort[];
  state: string;
  clusters: EnvironmentServiceCluster[];
  updated_at: string;
}

export interface EnvironmentServiceRegistry {
  environment_id: string;
  environment_name: string;
  isolation_policy: string;
  services: EnvironmentService[];
}

export interface GitSource {
  connection_id?: string;
  repository: string;
  branch?: string;
  commit?: string;
  dockerfile_path: string;
  context_dir: string;
  build_command?: string;
  build_args?: Record<string, string>;
  registry_connection_id?: string;
  image_repository: string;
  image_tag?: string;
}

export interface ImageSource {
  connection_id?: string;
  reference: string;
  platform?: string;
}

export interface VersionDigest {
  id: string;
  image_digest: string;
  commit_sha?: string;
  commit_message?: string;
  commit_author?: string;
  commit_at?: string;
  created_at: string;
}

export interface App {
  id: string;
  name: string;
  description: string;
  owner_id: string;
  source: AppSource;
  trunk_branch?: string;
  service_port: number;
  service_name?: string;
  workload_kind?: WorkloadKind;
  source_connection_id?: string;
  git?: GitSource;
  image?: ImageSource;
  project_ids: string[];
  avatar: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  version: number;
  latest_version?: VersionDigest;
}

export interface AppCreate {
  name: string;
  description?: string;
  owner_id?: string;
  source: AppSource;
  trunk_branch?: string;
  service_port?: number;
  service_name?: string;
  workload_kind?: WorkloadKind;
  project_ids?: string[];
  git?: GitSource;
  image?: ImageSource;
  avatar?: string;
}

type AppUpdate = Partial<AppCreate>;

export interface AppVersion {
  id: string;
  app_id: string;
  source: AppSource;
  commit_sha?: string;
  commit_message?: string;
  commit_author?: string;
  commit_at?: string;
  image_digest: string;
  image_ref: string;
  architecture?: string;
  os?: string;
  build_id?: string;
  created_by?: string;
  created_at: string;
}

// Builds

export type BuildKind = "build" | "image";
export type BuildState = "queued" | "running" | "conflict" | "succeeded" | "failed" | "cancelled" | "unknown";
export type BuildStage =
  | "queued"
  | "preparing"
  | "resolving"
  | "merging"
  | "conflict"
  | "building"
  | "pushing"
  | "inspecting"
  | "succeeded"
  | "failed";

export interface BuildLogLine {
  seq: number;
  at: string;
  level: "info" | "warn" | "error";
  stage?: string;
  message: string;
}

export interface AppBuild {
  id: string;
  app_id: string;
  kind: BuildKind;
  state: BuildState;
  stage: BuildStage;
  params?: {
    kind?: BuildKind;
    git?: GitSource;
    image?: ImageSource;
  };
  commit_sha?: string;
  commit_pinned_at?: string;
  machine_id?: string;
  image_digest?: string;
  image_ref?: string;
  architecture?: string;
  os?: string;
  app_version_id?: string;
  error?: { stage?: string; code?: string; message?: string };
  attempt: number;
  retry_of_build_id?: string;
  /** Source run as declared by the caller; empty means unlinked, a link is not causation. */
  origin_run_id?: string;
  waiting_reason?: string;
  created_by?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at?: string;
  version?: number;
  logs?: BuildLogLine[];
  /** Detail endpoint: whether older retained log lines exist (always present). */
  logs_truncated?: boolean;
  /** Detail endpoint: cursor for reading further back (only when truncated). */
  log_next_before_seq?: number;
}

interface AppBuildCreate {
  branch?: string;
  commit?: string;
  build_args?: Record<string, string>;
  image_ref?: string;
  platform?: string;
  /** Source run as declared by the caller; the server checks workspace and visibility. */
  origin_run_id?: string;
}

/** How a queued build picks one of the configured machines. */
export type BuildStrategy = "auto" | "round_robin" | "preferred";

export interface BuildTargetMachine {
  machine_id: string;
  machine_name?: string;
  os?: string;
  arch?: string;
  daemon_state?: "online" | "offline" | "unknown";
  revoked?: boolean;
}

export interface BuildTarget {
  strategy: BuildStrategy;
  /** Scheduling order: the first entry wins under `preferred`. */
  machines: BuildTargetMachine[];
  updated_at?: string;
}

// Environment config

export interface AppResources {
  cpu_request_millicores?: number;
  cpu_limit_millicores?: number;
  memory_request_bytes?: number;
  memory_limit_bytes?: number;
}

export type HealthCheckType = "http" | "tcp" | "exec";

export interface AppHealthCheck {
  type?: HealthCheckType;
  path?: string;
  port?: number;
  command?: string[];
  initial_delay_seconds?: number;
  period_seconds?: number;
  timeout_seconds?: number;
  failure_threshold?: number;
}

export interface SecretRef {
  key: string;
  secret_id?: string;
  secret_version: number;
}

export interface EffectiveConfig {
  target_id: string;
  cluster_id: string;
  config_version: number;
  app_version_id?: string;
  release_id?: string;
}

export interface DeployIntent {
  requested: boolean;
  status: string;
  requested_at?: string;
  requested_by?: string;
  snapshot_digest?: string;
  app_version_id?: string;
  config_version?: number;
  cluster_ids?: string[];
  secret_refs?: string[];
}

export interface AppEnvConfig {
  id: string;
  app_id: string;
  environment_id: string;
  config_version: number;
  app_version_id: string;
  image_digest?: string;
  image_ref?: string;
  service_port?: number;
  command?: string[];
  args?: string[];
  pre_deploy_command?: string[];
  resources?: AppResources;
  replicas?: number;
  health_check?: AppHealthCheck;
  workload_kind?: WorkloadKind;
  ports?: ServicePort[];
  cluster?: ClusterTopology;
  volumes?: VolumeClaim[];
  components?: ComponentConfig[];
  service_links?: ServiceLink[];
  env?: Record<string, string>;
  secrets?: SecretRef[];
  unavailable_secret_keys?: string[];
  cluster_ids?: string[];
  scope?: AppEnvironmentScope;
  pending?: boolean;
  effective?: EffectiveConfig[];
  deploy_intent?: DeployIntent;
  change_summary?: ConfigChange;
  origin?: ConfigOrigin;
  saved_by?: string;
  saved_at?: string;
}

export interface ConfigChange {
  initial?: boolean;
  runtime?: string[];
  image?: boolean;
  env?: { added?: string[]; changed?: string[]; removed?: string[] };
  secrets?: { added?: string[]; changed?: string[]; removed?: string[] };
  scope?: { added?: string[]; removed?: string[] };
}

export interface ConfigOrigin {
  kind: "save" | "restore" | "sync";
  source_environment_id?: string;
  source_config_version?: number;
}

export interface ConfigVersionSummary {
  config_version: number;
  environment_id: string;
  app_version_id: string;
  deploy_intent?: boolean;
  change_summary?: ConfigChange;
  origin?: ConfigOrigin;
  saved_by?: string;
  saved_at: string;
}

export interface AppEnvironmentSummary {
  environment_id: string;
  name: string;
  description: string;
  cluster_count: number;
  config_version: number;
  config_pending: boolean;
  config_saved_at?: string;
  last_release_state?: ReleaseState;
  last_release_at?: string;
}

export interface ConfigFieldDiff {
  field: string;
  from?: unknown;
  to?: unknown;
}

export interface ConfigEnvValue {
  key: string;
  value: string;
}

export interface ConfigEnvChange {
  key: string;
  from: string;
  to: string;
}

export interface ConfigSecretVersion {
  key: string;
  secret_version: number;
}

export interface ConfigSecretChange {
  key: string;
  from_version: number;
  to_version: number;
}

export interface ConfigDiff {
  initial?: boolean;
  runtime?: ConfigFieldDiff[];
  image?: ConfigFieldDiff;
  env?: { added?: ConfigEnvValue[]; changed?: ConfigEnvChange[]; removed?: ConfigEnvValue[] };
  secrets?: { added?: ConfigSecretVersion[]; changed?: ConfigSecretChange[]; removed?: ConfigSecretVersion[]; unavailable?: string[] };
  scope?: { added?: string[]; removed?: string[] };
}

export interface ConfigComparison {
  from: number;
  to: number;
  changes: ConfigDiff;
}

export interface ConfigSyncIssue {
  code: string;
  keys?: string[];
}

export interface ConfigSyncWrite {
  source_environment_id: string;
  source_config_version?: number;
  expected_target_config_version: number;
  sections: ("runtime" | "env" | "secrets" | "image")[];
  dry_run: boolean;
}

export interface ConfigSyncPlan {
  source_environment_id: string;
  source_config_version: number;
  target_environment_id: string;
  target_config_version: number;
  target_cluster_ids: string[];
  sections: string[];
  changed: boolean;
  changes: ConfigDiff;
  change_summary: ConfigChange;
  warnings: ConfigSyncIssue[];
  blockers: ConfigSyncIssue[];
  config?: AppEnvConfig;
}

export interface ConfigKeys {
  environment_id: string;
  variables: string[];
  secrets: string[];
}

export interface VariableRevision {
  config_version: number;
  operation: "set" | "clear";
  value?: string;
  saved_by?: string;
  saved_at: string;
}

export interface SecretRevision {
  config_version: number;
  operation: "set" | "rotate" | "clear";
  secret_version?: number;
  saved_by?: string;
  saved_at: string;
}

export type VariableOperation = "keep" | "set" | "clear";

export interface EnvVarWrite {
  key: string;
  value_operation: VariableOperation;
  value?: string;
}

export interface SecretWrite {
  key: string;
  operation: VariableOperation;
  value?: string;
  secret_ref?: string;
}

export interface AppEnvConfigWrite {
  origin: { config_version: number };
  app_version_id?: string;
  service_port?: number;
  command?: string[];
  args?: string[];
  pre_deploy_command?: string[];
  resources?: AppResources;
  replicas?: number;
  health_check?: AppHealthCheck;
  workload_kind?: WorkloadKind;
  ports?: ServicePort[];
  cluster?: ClusterTopology;
  volumes?: VolumeClaim[];
  components?: ComponentConfig[];
  service_links?: ServiceLink[];
  cluster_ids?: string[];
  scope_mode?: "all" | "selected";
  env?: EnvVarWrite[];
  secrets?: SecretWrite[];
  restore_from_config_version?: number;
  deploy_now: boolean;
  acknowledge_scope_change?: boolean;
}

// Releases

export type ReleaseState = "created" | "deploying" | "succeeded" | "partial" | "failed";
export type ReleaseIntent = "deploy" | "rollback" | "retry_failed";
export type TargetState = "pending" | "deploying" | "verifying" | "succeeded" | "failed" | "unknown" | "exited";
export type TargetHealth = "unknown" | "ready" | "not_ready";
export type TargetIngress = "unknown" | "ready" | "not_ready" | "not_configured";
export type ChangeKind = "release" | "rollback" | "retry_failed" | "restart" | "scale";

export interface ReleaseReason {
  code: string;
  target?: string;
  field?: string;
  detail?: string;
}

export interface ReleaseActor {
  kind: "user" | "agent";
  id: string;
  run_id?: string;
}

export interface ReleaseTarget {
  target_id: string;
  cluster_id: string;
  cluster_name?: string;
  namespace?: string;
  state: TargetState;
  health: TargetHealth;
  ingress: TargetIngress;
  detail?: string;
  config_version?: number;
  replicas?: number;
  workload?: Record<string, unknown>;
  evidence?: Record<string, unknown>;
  error?: { stage?: string; code?: string; message?: string };
  attempt?: number;
  started_at?: string;
  finished_at?: string;
}

export interface ReleaseSnapshot {
  app_id?: string;
  environment_id?: string;
  app_version_id: string;
  app_config_version: number;
  image_ref?: string;
  image_digest?: string;
  secret_refs?: string[];
  targets?: { cluster_id: string; replicas: number }[];
  exited_targets?: string[];
  replica_choice?: "config" | "baseline" | "snapshot";
  replica_baseline?: Record<string, number>;
  database_notice?: string;
  config?: {
    service_port?: number;
    command?: string[];
    args?: string[];
    resources?: AppResources;
    health_check?: AppHealthCheck;
    env?: Record<string, string>;
    replicas?: number;
  };
  snapshot_digest?: string;
}

export interface ReleaseSummary {
  id: string;
  app_id: string;
  environment_id: string;
  state: ReleaseState;
  intent: ReleaseIntent;
  app_version_id: string;
  app_config_version: number;
  source?: "git" | "image";
  branch?: string;
  merge_branches?: string[];
  image_ref?: string;
  image_digest?: string;
  commit_sha?: string;
  commit_message?: string;
  commit_author?: string;
  commit_at?: string;
  actor: ReleaseActor;
  targets_total: number;
  targets_ok: number;
  targets_failed: number;
  created_at: string;
  finished_at?: string;
}

interface HealthUsage {
  cpu_millicores: number;
  memory_bytes: number;
  at: string;
}

export interface HealthReceipt {
  id: string;
  app_name?: string;
  environment_name?: string;
  status: "observing" | "healthy" | "degraded" | "inconclusive" | "superseded";
  started_at: string;
  ends_at: string;
  observed_at?: string;
  samples: number;
  ready: number;
  expected: number;
  readiness_gap?: boolean;
  unready_target?: string;
  logs?: { errors: number; pod?: string; incomplete?: boolean };
  metrics?: { baseline?: HealthUsage; latest?: HealthUsage; cpu_spike?: boolean; memory_spike?: boolean };
  rollback_release_id?: string;
}

export interface Release {
  health_receipt?: HealthReceipt;
  id: string;
  app_id: string;
  environment_id: string;
  state: ReleaseState;
  intent: ReleaseIntent;
  app_version_id: string;
  app_config_version: number;
  image_ref?: string;
  image_digest?: string;
  snapshot: ReleaseSnapshot;
  snapshot_digest: string;
  rollback_of_release_id?: string;
  retry_of_release_id?: string;
  reasons: ReleaseReason[];
  actor: ReleaseActor;
  targets: ReleaseTarget[];
  exited_targets?: ReleaseTarget[];
  scope?: { add?: string[]; exit?: string[]; detail?: string };
  trace_id?: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
  summary: ReleaseSummary;
}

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

export interface AppEnvChange {
  id: string;
  app_id: string;
  environment_id: string;
  kind: ChangeKind;
  state: "running" | "succeeded" | "partial" | "failed";
  release_id?: string;
  actor: ReleaseActor;
  target?: Record<string, unknown>;
  result?: Record<string, unknown>;
  trace_id?: string;
  started_at: string;
  finished_at?: string;
}

// Operations

export interface ResourceSample {
  cpu_millicores?: number;
  memory_bytes?: number;
  sampled_at?: string;
  source: string;
  missing_reason?: "metrics_unavailable" | "sample_missing" | "sample_unparsable";
  stale: boolean;
}

export interface InstanceContainer {
  name: string;
  ready: boolean;
  restarts: number;
  waiting_reason?: string;
}

export interface Instance {
  name: string;
  cluster_id: string;
  cluster?: string;
  namespace: string;
  phase: string;
  ready: boolean;
  restarts: number;
  node?: string;
  started_at?: string;
  deleting?: boolean;
  containers: InstanceContainer[];
  metrics?: ResourceSample;
}

export interface InstanceCluster {
  cluster_id: string;
  cluster?: string;
  namespace: string;
  error?: string;
  pods: Instance[];
  observed_at: string;
}

export interface InstanceReport {
  app_id: string;
  environment_id: string;
  observed_at: string;
  clusters: InstanceCluster[];
  completeness: "complete" | "partial" | "missing";
  detail?: string;
  metrics_note: string;
  log_retention_note: string;
  warnings?: string[];
}

export interface AppLogLine {
  timestamp?: string;
  text: string;
}

export interface AppLogPage {
  pod: string;
  cluster_id: string;
  namespace: string;
  container: string;
  lines: AppLogLine[];
  returned: number;
  truncated: boolean;
  next_since?: string;
  retention_note: string;
  observed_at: string;
}

export interface InstanceFilter {
  cluster_id?: string;
  state?: "ready" | "not_ready" | "unknown";
  q?: string;
}

export interface LogQuery {
  cluster_id?: string;
  container?: string;
  tail?: number;
  since?: string;
  keyword?: string;
}

interface RestartInput {
  cluster_ids?: string[];
}

interface ScaleInput {
  replicas: number;
  cluster_ids?: string[];
}

// Requests

export function listApps(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<App[]>(config, workspacePath(workspaceId, "/apps"), { signal });
}

/** One window of the app list, with the server's page headers and filter totals. */
export function listAppsPage(
  config: ClientConfig,
  workspaceId: string,
  window: { limit?: number; cursor?: string },
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (window.limit !== undefined) query.set("limit", String(window.limit));
  if (window.cursor) query.set("cursor", window.cursor);
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return requestPage<App[]>(config, workspacePath(workspaceId, `/apps${suffix}`), { signal });
}

export function createApp(config: ClientConfig, workspaceId: string, body: AppCreate) {
  return request<App>(config, workspacePath(workspaceId, "/apps"), { method: "POST", body });
}

export function getApp(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return request<App>(config, appPath(workspaceId, appId), { signal });
}

export function updateApp(config: ClientConfig, workspaceId: string, appId: string, body: AppUpdate, version?: number) {
  return request<App>(config, appPath(workspaceId, appId), { method: "PATCH", body, ifMatch: version });
}

export function listAppVersions(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return request<AppVersion[]>(config, appPath(workspaceId, appId, "/versions"), { signal });
}

interface DeliveryWindow {
  limit?: number;
  cursor?: string;
}

function windowQuery(extra: Record<string, string | number | undefined>, page: DeliveryWindow): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(extra)) {
    if (value === undefined || value === "") continue;
    params.set(key, String(value));
  }
  if (page.limit !== undefined) params.set("limit", String(page.limit));
  if (page.cursor) params.set("cursor", page.cursor);
  const query = params.toString();
  return query ? `?${query}` : "";
}

/** App version page window; endpoints without paging fall back to a full read. */
export function listAppVersionsPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  page: DeliveryWindow = {},
  signal?: AbortSignal,
): Promise<PageResult<AppVersion[]>> {
  return requestPage<AppVersion[]>(config, appPath(workspaceId, appId, `/versions${windowQuery({}, page)}`), { signal });
}

export function listAppBuilds(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return request<AppBuild[]>(config, appPath(workspaceId, appId, "/builds"), { signal });
}

export function listAppBuildsPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  page: DeliveryWindow = {},
  signal?: AbortSignal,
  originRunId?: string,
): Promise<PageResult<AppBuild[]>> {
  const filter: Record<string, string> = {};
  if (originRunId) filter.origin_run_id = originRunId;
  return requestPage<AppBuild[]>(
    config,
    appPath(workspaceId, appId, `/builds${windowQuery(filter, page)}`),
    { signal },
  );
}

export function createAppBuild(config: ClientConfig, workspaceId: string, appId: string, body: AppBuildCreate = {}, key?: string) {
  return request<AppBuild>(config, appPath(workspaceId, appId, "/builds"), { method: "POST", body, idempotencyKey: key });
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
  // Retained log window is capped server-side; `log_before_seq` reads further back.
  const params = new URLSearchParams();
  if (logLimit) params.set("log_limit", String(logLimit));
  if (beforeSeq !== undefined) params.set("log_before_seq", String(beforeSeq));
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<AppBuild>(config, appPath(workspaceId, appId, `/builds/${encodeURIComponent(buildId)}${suffix}`), { signal });
}

/** Retry reuses the original parameter snapshot: build identity only, no new params. */
export function retryAppBuild(config: ClientConfig, workspaceId: string, appId: string, buildId: string, key?: string) {
  return request<AppBuild>(config, appPath(workspaceId, appId, `/builds/${encodeURIComponent(buildId)}/retry`), {
    method: "POST",
    idempotencyKey: key,
  });
}

export function getBuildTarget(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<BuildTarget>(config, workspacePath(workspaceId, "/build-target"), { signal });
}

export function setBuildTarget(
  config: ClientConfig,
  workspaceId: string,
  body: { strategy: BuildStrategy; machine_ids: string[] },
) {
  return request<BuildTarget>(config, workspacePath(workspaceId, "/build-target"), {
    method: "PUT",
    body,
  });
}

export function getAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return request<AppEnvConfig>(config, appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config`), {
    signal,
  });
}

export function saveAppEnvConfig(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: AppEnvConfigWrite,
  key?: string,
) {
  return request<AppEnvConfig>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config`),
    { method: "PUT", body, idempotencyKey: key },
  );
}

export function listAppEnvironments(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  signal?: AbortSignal,
) {
  return request<AppEnvironmentSummary[]>(config, appPath(workspaceId, appId, "/environments"), { signal });
}

export function listAppEnvConfigVersions(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
  before?: number,
) {
  const query = before && before > 0 ? `?before=${before}` : "";
  return request<ConfigVersionSummary[]>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/versions${query}`),
    { signal },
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
  return request<AppEnvConfig>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/versions/${configVersion}`),
    { signal },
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
  const query = before && before > 0 ? `?before=${before}` : "";
  return requestPage<ConfigVersionSummary[]>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/versions${query}`),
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
  const query = new URLSearchParams({ from: String(from), to: String(to) });
  return request<ConfigComparison>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/diff?${query.toString()}`),
    { signal },
  );
}

export function listAppConfigKeys(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return request<ConfigKeys>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/keys`),
    { signal },
  );
}

export function listConfigVariableHistory(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  key: string,
  signal?: AbortSignal,
) {
  return request<VariableRevision[]>(
    config,
    appPath(
      workspaceId,
      appId,
      `/environments/${encodeURIComponent(environmentId)}/config/variables/${encodeURIComponent(key)}/history`,
    ),
    { signal },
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
  return request<SecretRevision[]>(
    config,
    appPath(
      workspaceId,
      appId,
      `/environments/${encodeURIComponent(environmentId)}/config/secrets/${encodeURIComponent(key)}/history`,
    ),
    { signal },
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
  return request<ConfigSyncPlan>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(targetEnvironmentId)}/config/sync`),
    { method: "POST", body, idempotencyKey: key },
  );
}

export function listReleases(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  params: { environment_id?: string; limit?: number } = {},
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (params.environment_id) query.set("environment_id", params.environment_id);
  if (params.limit) query.set("limit", String(params.limit));
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return request<ReleaseSummary[]>(config, appPath(workspaceId, appId, `/releases${suffix}`), { signal });
}

/** Release history page window. */
export function listReleasesPage(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  params: { environment_id?: string } & DeliveryWindow = {},
  signal?: AbortSignal,
): Promise<PageResult<ReleaseSummary[]>> {
  const suffix = windowQuery({ environment_id: params.environment_id }, params);
  return requestPage<ReleaseSummary[]>(config, appPath(workspaceId, appId, `/releases${suffix}`), { signal });
}

export function createRelease(config: ClientConfig, workspaceId: string, appId: string, body: ReleaseCreate, key?: string) {
  return request<Release>(config, appPath(workspaceId, appId, "/releases"), { method: "POST", body, idempotencyKey: key });
}

export function getRelease(config: ClientConfig, workspaceId: string, appId: string, releaseId: string, signal?: AbortSignal) {
  return request<Release>(config, appPath(workspaceId, appId, `/releases/${encodeURIComponent(releaseId)}`), { signal });
}

export function retryFailedTargets(config: ClientConfig, workspaceId: string, appId: string, releaseId: string, key?: string) {
  return request<Release>(config, appPath(workspaceId, appId, `/releases/${encodeURIComponent(releaseId)}/retry-failed`), {
    method: "POST",
    idempotencyKey: key,
  });
}

export function restartAppInstances(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: RestartInput = {},
  key?: string,
) {
  return request<AppEnvChange>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/restart`),
    { method: "POST", body, idempotencyKey: key },
  );
}

export function scaleAppReplicas(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  body: ScaleInput,
  key?: string,
) {
  return request<AppEnvChange>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/replicas`),
    { method: "PUT", body, idempotencyKey: key },
  );
}

export function listAppEnvChanges(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  limit = 50,
  signal?: AbortSignal,
) {
  return request<AppEnvChange[]>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/changes?limit=${limit}`),
    { signal },
  );
}

/** Change log page window. */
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
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/changes${windowQuery({}, page)}`),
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
  const query = new URLSearchParams();
  if (filter.cluster_id) query.set("cluster_id", filter.cluster_id);
  if (filter.state) query.set("state", filter.state);
  if (filter.q) query.set("q", filter.q);
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return request<InstanceReport>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/instances${suffix}`),
    { signal },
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
  const params = new URLSearchParams();
  if (query.cluster_id) params.set("cluster_id", query.cluster_id);
  if (query.container) params.set("container", query.container);
  if (query.tail !== undefined) params.set("tail", String(query.tail));
  if (query.since) params.set("since", query.since);
  if (query.keyword) params.set("keyword", query.keyword);
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<AppLogPage>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/instances/${encodeURIComponent(pod)}/logs${suffix}`),
    { signal },
  );
}

/** SSE URL for log follow; reconnect passes `since` (last timestamp) to resume. */
export function logStreamUrl(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  pod: string,
  query: LogQuery = {},
): string {
  const params = new URLSearchParams({ follow: "true" });
  if (query.cluster_id) params.set("cluster_id", query.cluster_id);
  if (query.container) params.set("container", query.container);
  if (query.tail !== undefined) params.set("tail", String(query.tail));
  if (query.since) params.set("since", query.since);
  if (query.keyword) params.set("keyword", query.keyword);
  const base = (config.baseUrl ?? "").replace(/\/+$/, "");
  return `${base}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/apps/${encodeURIComponent(appId)}/environments/${encodeURIComponent(environmentId)}/instances/${encodeURIComponent(pod)}/logs?${params.toString()}`;
}

// Display derivations: mapping only, no business decisions

type DeliveryTone = "ok" | "warn" | "err" | "info" | "run" | "neutral";

const BUILD_STAGE_ORDER: Record<BuildKind, BuildStage[]> = {
  build: ["queued", "preparing", "resolving", "building", "pushing", "succeeded"],
  image: ["queued", "preparing", "inspecting", "succeeded"],
};

export const BUILD_STRATEGY_KEY: Record<BuildStrategy, string> = {
  auto: "apps.buildTarget.strategyAuto",
  round_robin: "apps.buildTarget.strategyRoundRobin",
  preferred: "apps.buildTarget.strategyPreferred",
};

export const BUILD_STAGE_KEY: Record<BuildStage, string> = {
  queued: "apps.build.stage.queued",
  preparing: "apps.build.stage.preparing",
  resolving: "apps.build.stage.resolving",
  merging: "apps.deploy.stage.merging",
  conflict: "apps.deploy.state.conflict",
  building: "apps.build.stage.building",
  pushing: "apps.build.stage.pushing",
  inspecting: "apps.build.stage.inspecting",
  succeeded: "apps.build.stage.succeeded",
  failed: "apps.build.stage.failed",
};

export const BUILD_STATE_KEY: Record<BuildState, string> = {
  queued: "apps.build.state.queued",
  running: "apps.build.state.running",
  conflict: "apps.deploy.state.conflict",
  succeeded: "apps.build.state.succeeded",
  failed: "apps.build.state.failed",
  cancelled: "apps.build.state.cancelled",
  unknown: "apps.build.state.unknown",
};

export const RELEASE_STATE_KEY: Record<ReleaseState, string> = {
  created: "apps.release.state.created",
  deploying: "apps.release.state.deploying",
  succeeded: "apps.release.state.succeeded",
  partial: "apps.release.state.partial",
  failed: "apps.release.state.failed",
};

export const RELEASE_INTENT_KEY: Record<ReleaseIntent, string> = {
  deploy: "apps.release.intent.deploy",
  rollback: "apps.release.intent.rollback",
  retry_failed: "apps.release.intent.retryFailed",
};

export const TARGET_STATE_KEY: Record<TargetState, string> = {
  pending: "apps.target.state.pending",
  deploying: "apps.target.state.deploying",
  verifying: "apps.target.state.verifying",
  succeeded: "apps.target.state.succeeded",
  failed: "apps.target.state.failed",
  unknown: "apps.target.state.unknown",
  exited: "apps.target.state.exited",
};

export const HEALTH_KEY: Record<TargetHealth, string> = {
  unknown: "apps.health.unknown",
  ready: "apps.health.ready",
  not_ready: "apps.health.notReady",
};

export const INGRESS_KEY: Record<TargetIngress, string> = {
  unknown: "apps.ingress.unknown",
  ready: "apps.ingress.ready",
  not_ready: "apps.ingress.notReady",
  not_configured: "apps.ingress.notConfigured",
};

export const CHANGE_KIND_KEY: Record<ChangeKind, string> = {
  release: "apps.change.kind.release",
  rollback: "apps.change.kind.rollback",
  retry_failed: "apps.change.kind.retryFailed",
  restart: "apps.change.kind.restart",
  scale: "apps.change.kind.scale",
};

export function isBuildRunning(build?: AppBuild | null): boolean {
  return Boolean(build && (build.state === "queued" || build.state === "running"));
}

export function isReleaseRunning(state: ReleaseState): boolean {
  return state === "created" || state === "deploying";
}

export function buildTone(state: BuildState): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "failed":
      return "err";
    case "unknown":
      return "warn";
    case "cancelled":
      return "neutral";
    case "queued":
      return "info";
    case "running":
      return "run";
    default:
      return "neutral";
  }
}

export function releaseTone(state: ReleaseState): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "partial":
      return "warn";
    case "failed":
      return "err";
    case "deploying":
      return "run";
    default:
      return "info";
  }
}

export function changeTone(state: AppEnvChange["state"]): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "partial":
      return "warn";
    case "failed":
      return "err";
    default:
      return "run";
  }
}

export function healthTone(health: TargetHealth, stopped = false): DeliveryTone {
  if (stopped) return "neutral";
  if (health === "ready") return "ok";
  if (health === "not_ready") return "err";
  return "warn";
}

export function ingressToneState(ingress: TargetIngress): DeliveryTone {
  if (ingress === "ready") return "ok";
  if (ingress === "not_ready") return "err";
  if (ingress === "not_configured") return "neutral";
  return "warn";
}

/** Build stage progress: counts server stages only, never derived from time. */
function buildStageIndex(build: AppBuild): number {
  const order = BUILD_STAGE_ORDER[build.kind] ?? BUILD_STAGE_ORDER.build;
  const index = order.indexOf(build.stage);
  return index < 0 ? 0 : index;
}

export function buildStages(build: AppBuild): { stage: BuildStage; state: "done" | "active" | "pending" | "failed" }[] {
  const order = BUILD_STAGE_ORDER[build.kind] ?? BUILD_STAGE_ORDER.build;
  // A failed build reports `failed` as its stage; the real failure point is `error.stage`.
  const errorIndex = build.error?.stage ? order.indexOf(build.error.stage as BuildStage) : -1;
  const index = build.state === "failed" && errorIndex >= 0 ? errorIndex : buildStageIndex(build);
  const failedAt = build.state === "failed" ? index : -1;
  return order.map((stage, position) => {
    if (build.state === "failed") {
      if (position < failedAt) return { stage, state: "done" as const };
      if (position === failedAt) return { stage, state: "failed" as const };
      return { stage, state: "pending" as const };
    }
    if (build.state === "succeeded") return { stage, state: "done" as const };
    if (position < index) return { stage, state: "done" as const };
    if (position === index) return { stage, state: build.state === "queued" ? ("pending" as const) : ("active" as const) };
    return { stage, state: "pending" as const };
  });
}

/** Record id without the rel-/build- prefix, so it stays readable. */
export function shortId(id?: string | null): string {
  if (!id) return "—";
  const trimmed = id.replace(/^[a-z]+-/i, "");
  return trimmed.slice(0, 6);
}

export function shortDigest(digest?: string | null, head = 8, tail = 4): string {
  if (!digest) return "—";
  const value = digest.startsWith("sha256:") ? digest.slice(7) : digest;
  if (value.length <= head + tail + 1) return value;
  return `${value.slice(0, head)}…${value.slice(-tail)}`;
}

export function digestOf(ref?: string | null): string {
  if (!ref) return "—";
  const at = ref.indexOf("@");
  return shortDigest(at >= 0 ? ref.slice(at + 1) : ref);
}

/** Actual replicas per target; falls back to the snapshot target spec when unreported. */
export function targetReplicas(target: ReleaseTarget, release?: Release | null): number {
  if (typeof target.replicas === "number") return target.replicas;
  const match = release?.snapshot.targets?.find((item) => item.cluster_id === target.cluster_id);
  return match?.replicas ?? 0;
}

/** Ready instances come from observed server evidence, never estimated. */
export function readyReplicas(target: ReleaseTarget): number {
  const value = target.evidence?.ready_replicas;
  return typeof value === "number" ? value : 0;
}

export function targetStopped(target: ReleaseTarget): boolean {
  return target.evidence?.stopped === true;
}

interface ReleasePhase {
  key: "prepare" | "deploy" | "health" | "ingress";
  state: "done" | "active" | "partial" | "pending" | "skipped";
  detailKey: string;
  detailParams: Record<string, number | string>;
}

/**
 * The four release phases (prepare, deploy, instance health, ingress ready) derive from the release record:
 * partial success is not success, missing ingress is not failure, zero replicas means stopped.
 */
export function releasePhases(release: Release): ReleasePhase[] {
  const targets = release.targets ?? [];
  const total = targets.length;
  const deployed = targets.filter((target) => target.state === "succeeded" || target.state === "exited").length;
  const failed = targets.filter((target) => target.state === "failed").length;
  const active = targets.filter((target) => target.state === "deploying" || target.state === "verifying").length;
  const ready = targets.filter((target) => target.health === "ready" && !targetStopped(target)).length;
  const stopped = targets.filter((target) => targetStopped(target)).length;
  const ingressTotal = targets.filter((target) => target.ingress !== "not_configured" && target.state !== "exited").length;
  const ingressReady = targets.filter((target) => target.ingress === "ready").length;
  const running = isReleaseRunning(release.state);

  const prepare: ReleasePhase = {
    key: "prepare",
    state: release.reasons.length > 0 ? "partial" : "done",
    detailKey: release.reasons.length > 0 ? "apps.release.phase.prepareBlocked" : "apps.release.phase.prepareDone",
    detailParams: {},
  };

  const deploy: ReleasePhase = {
    key: "deploy",
    state:
      total === 0
        ? "pending"
        : failed > 0
          ? "partial"
          : deployed === total
            ? "done"
            : running
              ? "active"
              : "partial",
    detailKey: "apps.release.phase.deployDetail",
    detailParams: { done: deployed - targets.filter((target) => target.state === "exited").length, total: total - targets.filter((target) => target.state === "exited").length },
  };
  if (active > 0 && deploy.state !== "partial") deploy.state = "active";

  const health: ReleasePhase = {
    key: "health",
    state: total === 0 ? "pending" : ready === total ? "done" : stopped + ready === total ? "done" : failed > 0 || release.state === "failed" ? "partial" : running && deployed < total ? "pending" : "partial",
    detailKey: stopped > 0 ? "apps.release.phase.healthStopped" : "apps.release.phase.healthDetail",
    detailParams: stopped > 0 ? { stopped, total } : { ready, total },
  };

  const ingress: ReleasePhase = {
    key: "ingress",
    state: ingressTotal === 0 ? "skipped" : ingressReady === ingressTotal ? "done" : running ? "pending" : "partial",
    detailKey: ingressTotal === 0 ? "apps.release.phase.ingressNone" : "apps.release.phase.ingressDetail",
    detailParams: { ready: ingressReady, total: ingressTotal },
  };

  return [prepare, deploy, health, ingress];
}
interface ScopeDelta {
  add: string[];
  exit: string[];
}

/** Scope delta comes from the server `deltas`; empty when unreported. */
export function scopeDelta(scope?: AppEnvironmentScope | null): ScopeDelta {
  if (!scope?.deltas) return { add: [], exit: [] };
  return { add: scope.deltas.add ?? [], exit: scope.deltas.exit ?? [] };
}

interface EffectiveDrift {
  cluster_id: string;
  configVersion: number;
  releaseId?: string;
  inSync: boolean;
}

/** Difference between each target and the saved version; a missing target is pending. */
export function effectiveDrift(config: AppEnvConfig | null, clusterIds: string[]): EffectiveDrift[] {
  const effective = config?.effective ?? [];
  return clusterIds.map((clusterId) => {
    const match = effective.find((item) => item.cluster_id === clusterId);
    if (!match) return { cluster_id: clusterId, configVersion: 0, inSync: false };
    return {
      cluster_id: clusterId,
      configVersion: match.config_version,
      releaseId: match.release_id,
      inSync: config ? match.config_version === config.config_version : false,
    };
  });
}

/** Replica preview: per cluster current to adjusted plus a total; zero means stopped. */
export function replicaPreview(clusters: { id: string; name: string; current: number }[], next: number) {
  const rows = clusters.map((cluster) => ({ ...cluster, next, delta: next - cluster.current }));
  const currentTotal = rows.reduce((total, row) => total + row.current, 0);
  return { rows, currentTotal, nextTotal: rows.length * next };
}
/**
 * Totals for one collection. CPU and memory are judged separately: missing CPU samples still allow a memory total;
 * an unreadable cluster or a missing column is never counted as zero.
 */
export interface UsageSample {
  at: string;
  cpuMillicores: number | null;
  memoryBytes: number | null;
  /** Instances without CPU samples in this collection. */
  cpuMissing: number;
  /** Instances without memory samples in this collection. */
  memoryMissing: number;
  /** Environment-level gaps: a cluster read failed or a report was incomplete. */
  partial: boolean;
}

/** Whether one instance column is usable: a real 0 is a sample, missing or stale is not. */
export function hasSample(metrics: ResourceSample | undefined, column: "cpu" | "memory"): boolean {
  if (!metrics || metrics.stale) return false;
  return column === "cpu" ? metrics.cpu_millicores !== undefined : metrics.memory_bytes !== undefined;
}

export function sampleReport(report: InstanceReport | null): UsageSample | null {
  if (!report) return null;
  let cpu = 0;
  let memory = 0;
  let cpuPresent = 0;
  let memoryPresent = 0;
  let cpuMissing = 0;
  let memoryMissing = 0;
  const unreadable = report.clusters.some((cluster) => Boolean(cluster.error));
  for (const cluster of report.clusters) {
    for (const pod of cluster.pods) {
      if (hasSample(pod.metrics, "cpu")) {
        cpu += pod.metrics?.cpu_millicores ?? 0;
        cpuPresent += 1;
      } else {
        cpuMissing += 1;
      }
      if (hasSample(pod.metrics, "memory")) {
        memory += pod.metrics?.memory_bytes ?? 0;
        memoryPresent += 1;
      } else {
        memoryMissing += 1;
      }
    }
  }
  const partial = unreadable || cpuMissing > 0 || memoryMissing > 0 || report.completeness !== "complete";
  return {
    at: report.observed_at,
    cpuMillicores: cpuPresent > 0 ? cpu : null,
    memoryBytes: memoryPresent > 0 ? memory : null,
    cpuMissing,
    memoryMissing,
    partial,
  };
}

/**
 * Log read failure reason to message key. Only stable server reasons and browser-side breaks are known;
 * anything else falls back to a generic failure message instead of showing internal ids.
 *
 * Each of timeout, cancel, line limit, stream break, permission and not-found has its own code,
 * so the UI never merges several causes into one sentence.
 */
export function logReasonKey(reason: string | null | undefined): MessageKey {
  switch (reason) {
    case "log_stream_timeout":
      return "apps.ops.logError.reason.log_stream_timeout";
    case "log_stream_canceled":
      return "apps.ops.logError.reason.log_stream_canceled";
    case "log_stream_truncated":
      return "apps.ops.logError.reason.log_stream_truncated";
    case "log_stream_broken":
      return "apps.ops.logError.reason.log_stream_broken";
    case "log_forbidden":
      return "apps.ops.logError.reason.log_forbidden";
    case "log_unavailable":
      return "apps.ops.logError.reason.log_unavailable";
    case "cluster_unreachable":
      return "apps.ops.logError.reason.cluster_unreachable";
    case "pod_or_container_not_found":
    case "not_found":
      return "apps.ops.logError.reason.not_found";
    // Older or reason-less responses fall back to the error code, which carries the same meaning.
    case "forbidden":
    case "permission_denied":
      return "apps.ops.logError.reason.log_forbidden";
    case "unauthorized":
      return "apps.ops.logError.reason.unauthorized";
    case "streaming_unsupported":
      return "apps.ops.logError.reason.streaming_unsupported";
    case "stream_reconnect_exhausted":
      return "apps.ops.logError.reason.stream_reconnect_exhausted";
    case "stream_error":
    case "network":
    case "TypeError":
      return "apps.ops.logError.reason.network";
    default:
      return "apps.ops.logError.reason.unknown";
  }
}

/** Weight of the failure block: cancel is not a failure, a follow limit is only a hint. */
type LogFailureTone = "err" | "warn" | "neutral";

export function logFailureTone(reason: string | null | undefined): LogFailureTone {
  switch (reason) {
    case "log_stream_canceled":
      return "neutral";
    case "log_stream_truncated":
      return "warn";
    default:
      return "err";
  }
}

/**
 * Whether to offer a retry entry.
 *
 * The server-provided `retryable` wins: `false` must survive, not be overridden by "has a reason";
 * only when absent (older server, browser-side cause) is it derived from the code, and permission, cancel, not-found never retry.
 */
export function logRetryable(reason: string | null | undefined, serverRetryable?: boolean | null): boolean {
  if (typeof serverRetryable === "boolean") return serverRetryable;
  switch (reason) {
    case "log_stream_canceled":
    case "log_forbidden":
    case "forbidden":
    case "permission_denied":
    case "unauthorized":
    case "pod_or_container_not_found":
    case "not_found":
    case "streaming_unsupported":
      return false;
    default:
      return true;
  }
}

/** Log level only drives colour; the original text is never rewritten. */
export function logLevel(text: string): "info" | "warn" | "error" {
  if (/(^|\s|\b)(ERROR|ERR|FATAL|panic)\b/i.test(text)) return "error";
  if (/(^|\s|\b)(WARN|WARNING)\b/i.test(text)) return "warn";
  return "info";
}

// Git refs, unified deploys, conflict resolution, save-and-restart, and unified log store

export interface GitBranchInfo {
  name: string;
  commit_sha: string;
  is_trunk: boolean;
}

export interface GitCommitInfo {
  sha: string;
  short_sha: string;
  title: string;
  author: string;
  authored_at?: string;
}

export interface GitCommitsResult {
  branch: string;
  api_supported: boolean;
  commits: GitCommitInfo[];
}

export interface GitCompareInfo {
  base: string;
  head: string;
  ahead_by?: number;
  behind_by?: number;
  api_supported: boolean;
}

export type AppDeployMode = "trunk" | "ref" | "integration" | "image";
export type AppDeployState = "building" | "conflict" | "deploying" | "succeeded" | "partial" | "failed" | "cancelled";

export interface ConflictFile {
  path: string;
  base?: string;
  ours?: string;
  theirs?: string;
  conflict_content: string;
  binary?: boolean;
}

export interface MergeConflict {
  branch: string;
  branch_sha?: string;
  trunk_branch: string;
  trunk_sha?: string;
  merged_branches?: string[];
  remaining_branches?: string[];
  merge_heads?: Record<string, string>;
  files: ConflictFile[];
}

export interface AppDeploy {
  id: string;
  app_id: string;
  environment_id: string;
  mode: AppDeployMode;
  state: AppDeployState;
  ref?: string;
  commit_sha?: string;
  commit_message?: string;
  commit_author?: string;
  commit_at?: string;
  trunk_branch?: string;
  trunk_sha?: string;
  merge_branches?: string[];
  merge_heads?: Record<string, string>;
  image_ref?: string;
  conflict?: MergeConflict;
  resolved_branches?: string[];
  build_id?: string;
  build_stage?: string;
  app_version_id?: string;
  release_id?: string;
  error?: { stage?: string; code?: string; message?: string };
  actor_kind: "user" | "agent";
  actor_id: string;
  agent_run_id?: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
}

export interface AppDeployCreate {
  environment_id: string;
  mode: AppDeployMode;
  ref?: string;
  commit?: string;
  merge_branches?: string[];
  image_tag?: string;
  image_ref?: string;
  platform?: string;
}

export interface ResolveConflictPayload {
  branch: string;
  files: Record<string, string>;
}

export type UnifiedLogLevel = "debug" | "info" | "warn" | "error";

export interface UnifiedLogEntry {
  id: number;
  workspace_id: string;
  ts: string;
  source: string;
  resource_id: string;
  environment_id?: string;
  scope?: {
    cluster_id?: string;
    cluster?: string;
    namespace?: string;
    pod?: string;
    container?: string;
    stage?: string;
  };
  level: UnifiedLogLevel;
  message: string;
  attrs?: Record<string, unknown>;
}

export interface UnifiedLogPage {
  items: UnifiedLogEntry[];
  has_more: boolean;
  next_before_ts?: string;
  next_before_id?: number;
  retention_days: number;
  instances?: string[];
}

export interface UnifiedLogQuery {
  instance?: string;
  container?: string;
  level?: string;
  q?: string;
  from?: string;
  to?: string;
  before_ts?: string;
  before_id?: number;
  limit?: number;
}

export function listAppGitBranches(config: ClientConfig, workspaceId: string, appId: string, signal?: AbortSignal) {
  return request<GitBranchInfo[]>(config, appPath(workspaceId, appId, "/git/branches"), { signal });
}

export function listAppGitCommits(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  branch?: string,
  limit = 20,
  signal?: AbortSignal,
) {
  const params = new URLSearchParams({ limit: String(limit) });
  if (branch) params.set("branch", branch);
  return request<GitCommitsResult>(config, appPath(workspaceId, appId, `/git/commits?${params.toString()}`), { signal });
}

export function compareAppGitBranches(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  base: string,
  head: string,
  signal?: AbortSignal,
) {
  const params = new URLSearchParams({ base, head });
  return request<GitCompareInfo>(config, appPath(workspaceId, appId, `/git/compare?${params.toString()}`), { signal });
}

export function createAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  body: AppDeployCreate,
  key?: string,
) {
  return request<AppDeploy>(config, appPath(workspaceId, appId, "/deploys"), {
    method: "POST",
    body,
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
  const query = environmentId ? `?environment_id=${encodeURIComponent(environmentId)}` : "";
  return request<AppDeploy[]>(config, appPath(workspaceId, appId, `/deploys${query}`), { signal });
}

export function getAppDeploy(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  signal?: AbortSignal,
) {
  return request<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeURIComponent(deployId)}`), { signal });
}

export function resolveAppDeployConflict(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  deployId: string,
  body: ResolveConflictPayload,
  key?: string,
) {
  return request<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeURIComponent(deployId)}/resolve`), {
    method: "POST",
    body,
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
  return request<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeURIComponent(deployId)}/retry`), {
    method: "POST",
    body: {},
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
  return request<AppDeploy>(config, appPath(workspaceId, appId, `/deploys/${encodeURIComponent(deployId)}/cancel`), {
    method: "POST",
    body: {},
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
  return request<{ config: AppEnvConfig; release: Release | null }>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/config/save-and-restart`),
    {
      method: "POST",
      body,
      idempotencyKey: key ?? idempotencyKey(),
    },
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
  const params = new URLSearchParams();
  if (query.instance) params.set("instance", query.instance);
  if (query.container) params.set("container", query.container);
  if (query.level) params.set("level", query.level);
  if (query.q) params.set("q", query.q);
  if (query.from) params.set("from", query.from);
  if (query.to) params.set("to", query.to);
  if (query.before_ts) params.set("before_ts", query.before_ts);
  if (query.before_id) params.set("before_id", String(query.before_id));
  if (query.limit) params.set("limit", String(query.limit));
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<UnifiedLogPage>(
    config,
    appPath(workspaceId, appId, `/environments/${encodeURIComponent(environmentId)}/logs${suffix}`),
    { signal },
  );
}

export function unifiedLogStreamUrl(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
  query: UnifiedLogQuery = {},
): string {
  const params = new URLSearchParams({ follow: "true" });
  if (query.instance) params.set("instance", query.instance);
  if (query.container) params.set("container", query.container);
  if (query.level) params.set("level", query.level);
  if (query.q) params.set("q", query.q);
  const base = (config.baseUrl ?? "").replace(/\/+$/, "");
  return `${base}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/apps/${encodeURIComponent(appId)}/environments/${encodeURIComponent(environmentId)}/logs?${params.toString()}`;
}

export function listEnvironmentServices(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return request<EnvironmentServiceRegistry>(
    config,
    workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}/services`),
    { signal },
  );
}
