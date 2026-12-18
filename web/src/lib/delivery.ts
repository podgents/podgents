import {
  baseUrl, createWorkspaceResourceClient, encodeSegment, getJson, idempotencyKey, positiveInt,
  postJson, putJson, requestPage, wsGet, wsPut, type ClientConfig, type PageResult, type QueryParams,
} from "./api";
import type { AppEnvironmentScope } from "./infra";
import type { MessageKey } from "./messages";

/** App delivery: apps, builds, configs, releases, deploys, logs, display tones, and metrics. */

export interface StableKey { body: string; key: string; }
export const stableKey = (current: StableKey | null, body: unknown): StableKey => {
  const encoded = JSON.stringify(body);
  return current?.body === encoded ? current : { body: encoded, key: idempotencyKey() };
};

export type AppSource = "git" | "image";
export type WorkloadKind = "deployment" | "statefulset";
export type PodAntiAffinityMode = "none" | "preferred" | "required";
export type PodManagementPolicy = "OrderedReady" | "Parallel";
export type BuildKind = "build" | "image";
export type BuildState = "queued" | "running" | "conflict" | "succeeded" | "failed" | "cancelled" | "unknown";
export type BuildStage = "queued" | "preparing" | "resolving" | "merging" | "conflict" | "building" | "pushing" | "inspecting" | "succeeded" | "failed";
export type BuildStrategy = "auto" | "round_robin" | "preferred";
export type HealthCheckType = "http" | "tcp" | "exec";
export type VariableOperation = "keep" | "set" | "clear";
export type ReleaseState = "created" | "deploying" | "succeeded" | "partial" | "failed";
export type ReleaseIntent = "deploy" | "rollback" | "retry_failed";
export type TargetState = "pending" | "deploying" | "verifying" | "succeeded" | "failed" | "unknown" | "exited";
export type TargetHealth = "unknown" | "ready" | "not_ready";
export type TargetIngress = "unknown" | "ready" | "not_ready" | "not_configured";
export type ChangeKind = "release" | "rollback" | "retry_failed" | "restart" | "scale";
export type AppDeployMode = "trunk" | "ref" | "integration" | "image";
export type AppDeployState = "building" | "conflict" | "deploying" | "succeeded" | "partial" | "failed" | "cancelled";
export type UnifiedLogLevel = "debug" | "info" | "warn" | "error";

interface CommitMeta { commit_sha?: string; commit_message?: string; commit_author?: string; commit_at?: string; }
interface ErrorDetail { stage?: string; code?: string; message?: string; }
export interface ServicePort { name: string; port: number; target_port?: number; protocol?: "TCP" | "UDP"; }
export interface AutoscalingConfig { enabled: boolean; min_replicas?: number; max_replicas?: number; target_cpu_utilization?: number; }
export interface ClusterTopology { pod_anti_affinity?: PodAntiAffinityMode; headless_service?: boolean; pod_management_policy?: PodManagementPolicy; min_available?: string; autoscaling?: AutoscalingConfig; }
export interface VolumeClaim { name: string; mount_path: string; size: string; storage_class?: string; access_mode?: "ReadWriteOnce" | "ReadWriteMany" | "ReadOnlyMany"; }
export interface AppResources { cpu_request_millicores?: number; cpu_limit_millicores?: number; memory_request_bytes?: number; memory_limit_bytes?: number; }
export interface AppHealthCheck { type?: HealthCheckType; path?: string; port?: number; command?: string[]; initial_delay_seconds?: number; period_seconds?: number; timeout_seconds?: number; failure_threshold?: number; }
export interface SecretRef { key: string; secret_id?: string; secret_version: number; }
export interface EnvVarWrite { key: string; value_operation: VariableOperation; value?: string; }
export interface SecretWrite { key: string; operation: VariableOperation; value?: string; secret_ref?: string; }
export interface ComponentConfig {
  name: string; workload_kind: WorkloadKind; image_ref?: string; registry_connection_id?: string; service_port: number;
  ports?: ServicePort[]; replicas: number; command?: string[]; args?: string[]; resources?: AppResources;
  health_check?: AppHealthCheck; env?: Record<string, string>; secrets?: SecretRef[]; secret_ops?: SecretWrite[];
  cluster?: ClusterTopology; volumes?: VolumeClaim[];
}
export interface ServiceLink { app_id: string; component_name?: string; alias?: string; }
export interface EnvironmentServicePort { name: string; port: number; target_port?: number; protocol: string; }
export interface EnvironmentServiceCluster { cluster_id: string; cluster_name: string; namespace: string; state: string; replicas: number; }
export interface EnvironmentService {
  app_id: string; app_name: string; component_name?: string; service_name: string; short_dns: string; dns_name: string;
  headless_dns?: string; workload_kind: WorkloadKind; namespace: string; ports: EnvironmentServicePort[]; state: string;
  clusters: EnvironmentServiceCluster[]; updated_at: string;
}
export interface EnvironmentServiceRegistry { environment_id: string; environment_name: string; isolation_policy: string; services: EnvironmentService[]; }
export interface GitSource {
  connection_id?: string; repository: string; branch?: string; commit?: string; dockerfile_path: string; context_dir: string;
  build_command?: string; build_args?: Record<string, string>; registry_connection_id?: string; image_repository: string; image_tag?: string;
}
export interface ImageSource { connection_id?: string; reference: string; platform?: string; }
export interface VersionDigest extends CommitMeta { id: string; image_digest: string; created_at: string; }
export interface App {
  id: string; name: string; description: string; owner_id: string; source: AppSource; trunk_branch?: string; service_port: number;
  service_name?: string; workload_kind?: WorkloadKind; source_connection_id?: string; git?: GitSource; image?: ImageSource;
  project_ids: string[]; avatar: string; created_by: string; created_at: string; updated_at: string; version: number; latest_version?: VersionDigest;
}
export interface AppCreate
  extends Pick<App, "name" | "source">,
    Partial<Pick<App, "description" | "owner_id" | "trunk_branch" | "service_port" | "service_name" | "workload_kind" | "project_ids" | "git" | "image" | "avatar">> {}
export interface AppVersion extends CommitMeta { id: string; app_id: string; source: AppSource; image_digest: string; image_ref: string; architecture?: string; os?: string; build_id?: string; created_by?: string; created_at: string; }
export interface BuildLogLine { seq: number; at: string; level: "info" | "warn" | "error"; stage?: string; message: string; }
export interface AppBuild {
  id: string; app_id: string; kind: BuildKind; state: BuildState; stage: BuildStage; params?: { kind?: BuildKind; git?: GitSource; image?: ImageSource };
  commit_sha?: string; commit_pinned_at?: string; machine_id?: string; image_digest?: string; image_ref?: string; architecture?: string;
  os?: string; app_version_id?: string; error?: ErrorDetail; attempt: number; retry_of_build_id?: string; origin_run_id?: string;
  waiting_reason?: string; created_by?: string; created_at: string; started_at?: string; finished_at?: string; updated_at?: string;
  version?: number; logs?: BuildLogLine[]; logs_truncated?: boolean; log_next_before_seq?: number;
}
export interface BuildTargetMachine { machine_id: string; machine_name?: string; os?: string; arch?: string; daemon_state?: "online" | "offline" | "unknown"; revoked?: boolean; }
export interface BuildTarget { strategy: BuildStrategy; machines: BuildTargetMachine[]; updated_at?: string; }

interface EnvRuntimeFields {
  service_port?: number; command?: string[]; args?: string[]; pre_deploy_command?: string[]; resources?: AppResources; replicas?: number;
  health_check?: AppHealthCheck; workload_kind?: WorkloadKind; ports?: ServicePort[]; cluster?: ClusterTopology;
  volumes?: VolumeClaim[]; components?: ComponentConfig[]; service_links?: ServiceLink[]; cluster_ids?: string[];
}
export interface EffectiveConfig { target_id: string; cluster_id: string; config_version: number; app_version_id?: string; release_id?: string; }
export interface DeployIntent { requested: boolean; status: string; requested_at?: string; requested_by?: string; snapshot_digest?: string; app_version_id?: string; config_version?: number; cluster_ids?: string[]; secret_refs?: string[]; }
export interface ConfigChange { initial?: boolean; runtime?: string[]; image?: boolean; env?: { added?: string[]; changed?: string[]; removed?: string[] }; secrets?: { added?: string[]; changed?: string[]; removed?: string[] }; scope?: { added?: string[]; removed?: string[] }; }
export interface ConfigOrigin { kind: "save" | "restore" | "sync"; source_environment_id?: string; source_config_version?: number; }
export interface AppEnvConfig extends EnvRuntimeFields {
  id: string; app_id: string; environment_id: string; config_version: number; app_version_id: string; image_digest?: string; image_ref?: string;
  env?: Record<string, string>; secrets?: SecretRef[]; unavailable_secret_keys?: string[]; scope?: AppEnvironmentScope; pending?: boolean;
  effective?: EffectiveConfig[]; deploy_intent?: DeployIntent; change_summary?: ConfigChange; origin?: ConfigOrigin; saved_by?: string; saved_at?: string;
}
export interface AppEnvConfigWrite extends EnvRuntimeFields {
  origin: { config_version: number }; app_version_id?: string; scope_mode?: "all" | "selected"; env?: EnvVarWrite[];
  secrets?: SecretWrite[]; restore_from_config_version?: number; deploy_now: boolean; acknowledge_scope_change?: boolean;
}
export interface ConfigVersionSummary { config_version: number; environment_id: string; app_version_id: string; deploy_intent?: boolean; change_summary?: ConfigChange; origin?: ConfigOrigin; saved_by?: string; saved_at: string; }
export interface AppEnvironmentSummary { environment_id: string; name: string; description: string; cluster_count: number; config_version: number; config_pending: boolean; config_saved_at?: string; last_release_state?: ReleaseState; last_release_at?: string; }
export interface ConfigFieldDiff { field: string; from?: unknown; to?: unknown; }
export interface ConfigEnvValue { key: string; value: string; }
export interface ConfigEnvChange { key: string; from: string; to: string; }
export interface ConfigSecretVersion { key: string; secret_version: number; }
export interface ConfigSecretChange { key: string; from_version: number; to_version: number; }
export interface ConfigDiff {
  initial?: boolean; runtime?: ConfigFieldDiff[]; image?: ConfigFieldDiff;
  env?: { added?: ConfigEnvValue[]; changed?: ConfigEnvChange[]; removed?: ConfigEnvValue[] };
  secrets?: { added?: ConfigSecretVersion[]; changed?: ConfigSecretChange[]; removed?: ConfigSecretVersion[]; unavailable?: string[] };
  scope?: { added?: string[]; removed?: string[] };
}
export interface ConfigComparison { from: number; to: number; changes: ConfigDiff; }
export interface ConfigSyncIssue { code: string; keys?: string[]; }
export interface ConfigSyncWrite { source_environment_id: string; source_config_version?: number; expected_target_config_version: number; sections: ("runtime" | "env" | "secrets" | "image")[]; dry_run: boolean; }
export interface ConfigSyncPlan {
  source_environment_id: string; source_config_version: number; target_environment_id: string; target_config_version: number;
  target_cluster_ids: string[]; sections: string[]; changed: boolean; changes: ConfigDiff; change_summary: ConfigChange;
  warnings: ConfigSyncIssue[]; blockers: ConfigSyncIssue[]; config?: AppEnvConfig;
}
export interface ConfigKeys { environment_id: string; variables: string[]; secrets: string[]; }
export interface VariableRevision { config_version: number; operation: "set" | "clear"; value?: string; saved_by?: string; saved_at: string; }
export interface SecretRevision { config_version: number; operation: "set" | "rotate" | "clear"; secret_version?: number; saved_by?: string; saved_at: string; }

export interface ReleaseReason { code: string; target?: string; field?: string; detail?: string; }
export interface ReleaseActor { kind: "user" | "agent"; id: string; run_id?: string; }
export interface ReleaseTarget {
  target_id: string; cluster_id: string; cluster_name?: string; namespace?: string; state: TargetState; health: TargetHealth;
  ingress: TargetIngress; detail?: string; config_version?: number; replicas?: number; workload?: Record<string, unknown>;
  evidence?: Record<string, unknown>; error?: ErrorDetail; attempt?: number; started_at?: string; finished_at?: string;
}
export interface ReleaseSnapshot {
  app_id?: string; environment_id?: string; app_version_id: string; app_config_version: number; image_ref?: string; image_digest?: string;
  secret_refs?: string[]; targets?: { cluster_id: string; replicas: number }[]; exited_targets?: string[];
  replica_choice?: "config" | "baseline" | "snapshot"; replica_baseline?: Record<string, number>; database_notice?: string; snapshot_digest?: string;
  config?: { service_port?: number; command?: string[]; args?: string[]; resources?: AppResources; health_check?: AppHealthCheck; env?: Record<string, string>; replicas?: number };
}
interface ReleaseCore { id: string; app_id: string; environment_id: string; state: ReleaseState; intent: ReleaseIntent; app_version_id: string; app_config_version: number; image_ref?: string; image_digest?: string; actor: ReleaseActor; created_at: string; finished_at?: string; }
export interface ReleaseSummary extends ReleaseCore, CommitMeta { source?: "git" | "image"; branch?: string; merge_branches?: string[]; targets_total: number; targets_ok: number; targets_failed: number; }
interface HealthUsage { cpu_millicores: number; memory_bytes: number; at: string; }
export interface HealthReceipt {
  id: string; app_name?: string; environment_name?: string; status: "observing" | "healthy" | "degraded" | "inconclusive" | "superseded";
  started_at: string; ends_at: string; observed_at?: string; samples: number; ready: number; expected: number; readiness_gap?: boolean;
  unready_target?: string; logs?: { errors: number; pod?: string; incomplete?: boolean };
  metrics?: { baseline?: HealthUsage; latest?: HealthUsage; cpu_spike?: boolean; memory_spike?: boolean }; rollback_release_id?: string;
}
export interface Release extends ReleaseCore {
  health_receipt?: HealthReceipt; snapshot: ReleaseSnapshot; snapshot_digest: string; rollback_of_release_id?: string; retry_of_release_id?: string;
  reasons: ReleaseReason[]; targets: ReleaseTarget[]; exited_targets?: ReleaseTarget[]; scope?: { add?: string[]; exit?: string[]; detail?: string };
  trace_id?: string; updated_at: string; summary: ReleaseSummary;
}
export interface AppEnvChange { id: string; app_id: string; environment_id: string; kind: ChangeKind; state: "running" | "succeeded" | "partial" | "failed"; release_id?: string; actor: ReleaseActor; target?: Record<string, unknown>; result?: Record<string, unknown>; trace_id?: string; started_at: string; finished_at?: string; }
export interface ResourceSample { cpu_millicores?: number; memory_bytes?: number; sampled_at?: string; source: string; missing_reason?: "metrics_unavailable" | "sample_missing" | "sample_unparsable"; stale: boolean; }
export interface InstanceContainer { name: string; ready: boolean; restarts: number; waiting_reason?: string; }
export interface Instance { name: string; cluster_id: string; cluster?: string; namespace: string; phase: string; ready: boolean; restarts: number; node?: string; started_at?: string; deleting?: boolean; containers: InstanceContainer[]; metrics?: ResourceSample; }
export interface InstanceCluster { cluster_id: string; cluster?: string; namespace: string; error?: string; pods: Instance[]; observed_at: string; }
export interface InstanceReport { app_id: string; environment_id: string; observed_at: string; clusters: InstanceCluster[]; completeness: "complete" | "partial" | "missing"; detail?: string; metrics_note: string; log_retention_note: string; warnings?: string[]; }
export interface AppLogLine { timestamp?: string; text: string; }
export interface AppLogPage { pod: string; cluster_id: string; namespace: string; container: string; lines: AppLogLine[]; returned: number; truncated: boolean; next_since?: string; retention_note: string; observed_at: string; }
export interface InstanceFilter { cluster_id?: string; state?: "ready" | "not_ready" | "unknown"; q?: string; }
export interface LogQuery { cluster_id?: string; container?: string; tail?: number; since?: string; keyword?: string; }
export interface GitBranchInfo { name: string; commit_sha: string; is_trunk: boolean; }
export interface GitCommitInfo { sha: string; short_sha: string; title: string; author: string; authored_at?: string; }
export interface GitCommitsResult { branch: string; api_supported: boolean; commits: GitCommitInfo[]; }
export interface GitCompareInfo { base: string; head: string; ahead_by?: number; behind_by?: number; api_supported: boolean; }
export interface ConflictFile { path: string; base?: string; ours?: string; theirs?: string; conflict_content: string; binary?: boolean; }
export interface MergeConflict { branch: string; branch_sha?: string; trunk_branch: string; trunk_sha?: string; merged_branches?: string[]; remaining_branches?: string[]; merge_heads?: Record<string, string>; files: ConflictFile[]; }
export interface AppDeploy extends CommitMeta {
  id: string; app_id: string; environment_id: string; mode: AppDeployMode; state: AppDeployState; ref?: string; trunk_branch?: string;
  trunk_sha?: string; merge_branches?: string[]; merge_heads?: Record<string, string>; image_ref?: string; conflict?: MergeConflict;
  resolved_branches?: string[]; build_id?: string; build_stage?: string; app_version_id?: string; release_id?: string;
  error?: ErrorDetail; actor_kind: "user" | "agent"; actor_id: string; agent_run_id?: string; created_at: string; updated_at: string; finished_at?: string;
}
export interface AppDeployCreate { environment_id: string; mode: AppDeployMode; ref?: string; commit?: string; merge_branches?: string[]; image_tag?: string; image_ref?: string; platform?: string; }
export interface ResolveConflictPayload { branch: string; files: Record<string, string>; }
export interface UnifiedLogEntry { id: number; workspace_id: string; ts: string; source: string; resource_id: string; environment_id?: string; scope?: { cluster_id?: string; cluster?: string; namespace?: string; pod?: string; container?: string; stage?: string }; level: UnifiedLogLevel; message: string; attrs?: Record<string, unknown>; }
export interface UnifiedLogPage { items: UnifiedLogEntry[]; has_more: boolean; next_before_ts?: string; next_before_id?: number; retention_days: number; instances?: string[]; }
export interface UnifiedLogQuery { instance?: string; container?: string; level?: string; q?: string; from?: string; to?: string; before_ts?: string; before_id?: number; limit?: number; }

// Delivery API endpoints
type DeliveryWindow = { limit?: number; cursor?: string };
type AppBuildCreate = { branch?: string; commit?: string; build_args?: Record<string, string>; image_ref?: string; platform?: string; origin_run_id?: string };
type ReleaseCreate = { health_receipt_id?: string; environment_id: string; app_version_id?: string; app_config_version?: number; intent?: "deploy" | "rollback"; rollback_of_release_id?: string; acknowledge_scope_change?: boolean; replica_choice?: "config" | "baseline" };

const apps = createWorkspaceResourceClient("/apps");
const appPath = (ws: string, a: string, s = "", q?: QueryParams) => apps.item(ws, a, s, q);
const envPath = (ws: string, a: string, e: string, s = "", q?: QueryParams) => appPath(ws, a, `/environments/${encodeSegment(e)}${s}`, q);
const aGet = <T>(c: ClientConfig, ws: string, a: string, s: string, q?: QueryParams, sig?: AbortSignal) => getJson<T>(c, appPath(ws, a, s, q), sig);
const aPage = <T>(c: ClientConfig, ws: string, a: string, s: string, q?: QueryParams, sig?: AbortSignal) => requestPage<T>(c, appPath(ws, a, s, q), { signal: sig });
const aPost = <T>(c: ClientConfig, ws: string, a: string, s: string, b?: unknown, key?: string) => postJson<T>(c, appPath(ws, a, s), b, { idempotencyKey: key });
const aeGet = <T>(c: ClientConfig, ws: string, a: string, e: string, s: string, q?: QueryParams, sig?: AbortSignal) => getJson<T>(c, envPath(ws, a, e, s, q), sig);
const aePage = <T>(c: ClientConfig, ws: string, a: string, e: string, s: string, q?: QueryParams, sig?: AbortSignal) => requestPage<T>(c, envPath(ws, a, e, s, q), { signal: sig });
const aePost = <T>(c: ClientConfig, ws: string, a: string, e: string, s: string, b?: unknown, key?: string) => postJson<T>(c, envPath(ws, a, e, s), b, { idempotencyKey: key });
const aePut = <T>(c: ClientConfig, ws: string, a: string, e: string, s: string, b?: unknown, key?: string) => putJson<T>(c, envPath(ws, a, e, s), b, { idempotencyKey: key });
const streamRoot = (c: ClientConfig) => baseUrl({ ...c, baseUrl: c.baseUrl ?? "" });

export const listApps = (c: ClientConfig, ws: string, s?: AbortSignal) => apps.list<App[]>(c, ws, undefined, s);
export const listAppsPage = (c: ClientConfig, ws: string, win: DeliveryWindow, s?: AbortSignal) => apps.listPage<App[]>(c, ws, win, s);
export const createApp = (c: ClientConfig, ws: string, body: AppCreate) => apps.create<App>(c, ws, body);
export const getApp = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => apps.get<App>(c, ws, a, s);
export const updateApp = (c: ClientConfig, ws: string, a: string, body: Partial<AppCreate>, ver?: number) => apps.patch<App>(c, ws, a, body, { ifMatch: ver });
export const listAppVersions = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => aGet<AppVersion[]>(c, ws, a, "/versions", undefined, s);
export const listAppVersionsPage = (c: ClientConfig, ws: string, a: string, p: DeliveryWindow = {}, s?: AbortSignal): Promise<PageResult<AppVersion[]>> => aPage(c, ws, a, "/versions", p, s);
export const listAppBuilds = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => aGet<AppBuild[]>(c, ws, a, "/builds", undefined, s);
export const listAppBuildsPage = (c: ClientConfig, ws: string, a: string, p: DeliveryWindow = {}, s?: AbortSignal, originRunId?: string): Promise<PageResult<AppBuild[]>> => aPage(c, ws, a, "/builds", { origin_run_id: originRunId, ...p }, s);
export const createAppBuild = (c: ClientConfig, ws: string, a: string, body: AppBuildCreate = {}, key?: string) => aPost<AppBuild>(c, ws, a, "/builds", body, key);
export const getAppBuild = (c: ClientConfig, ws: string, a: string, id: string, s?: AbortSignal, logLimit?: number, beforeSeq?: number) => aGet<AppBuild>(c, ws, a, `/builds/${encodeSegment(id)}`, { log_limit: positiveInt(logLimit), log_before_seq: beforeSeq }, s);
export const retryAppBuild = (c: ClientConfig, ws: string, a: string, id: string, key?: string) => aPost<AppBuild>(c, ws, a, `/builds/${encodeSegment(id)}/retry`, undefined, key);
export const getBuildTarget = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<BuildTarget>(c, ws, "/build-target", undefined, s);
export const setBuildTarget = (c: ClientConfig, ws: string, body: { strategy: BuildStrategy; machine_ids: string[] }) => wsPut<BuildTarget>(c, ws, "/build-target", body);
export const getAppEnvConfig = (c: ClientConfig, ws: string, a: string, e: string, s?: AbortSignal) => aeGet<AppEnvConfig>(c, ws, a, e, "/config", undefined, s);
export const saveAppEnvConfig = (c: ClientConfig, ws: string, a: string, e: string, body: AppEnvConfigWrite, key?: string) => aePut<AppEnvConfig>(c, ws, a, e, "/config", body, key);
export const listAppEnvironments = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => aGet<AppEnvironmentSummary[]>(c, ws, a, "/environments", undefined, s);
export const listAppEnvConfigVersions = (c: ClientConfig, ws: string, a: string, e: string, s?: AbortSignal, before?: number) => aeGet<ConfigVersionSummary[]>(c, ws, a, e, "/config/versions", { before: positiveInt(before) }, s);
export const getAppEnvConfigVersion = (c: ClientConfig, ws: string, a: string, e: string, ver: number, s?: AbortSignal) => aeGet<AppEnvConfig>(c, ws, a, e, `/config/versions/${ver}`, undefined, s);
export const listAppEnvConfigVersionsPage = (c: ClientConfig, ws: string, a: string, e: string, before?: number, s?: AbortSignal): Promise<PageResult<ConfigVersionSummary[]>> => aePage(c, ws, a, e, "/config/versions", { before: positiveInt(before) }, s);
export const diffAppEnvConfigVersions = (c: ClientConfig, ws: string, a: string, e: string, from: number, to: number, s?: AbortSignal) => aeGet<ConfigComparison>(c, ws, a, e, "/config/diff", { from, to }, s);
export const listAppConfigKeys = (c: ClientConfig, ws: string, a: string, e: string, s?: AbortSignal) => aeGet<ConfigKeys>(c, ws, a, e, "/config/keys", undefined, s);
export const listConfigVariableHistory = (c: ClientConfig, ws: string, a: string, e: string, k: string, s?: AbortSignal) => aeGet<VariableRevision[]>(c, ws, a, e, `/config/variables/${encodeSegment(k)}/history`, undefined, s);
export const listConfigSecretHistory = (c: ClientConfig, ws: string, a: string, e: string, k: string, s?: AbortSignal) => aeGet<SecretRevision[]>(c, ws, a, e, `/config/secrets/${encodeSegment(k)}/history`, undefined, s);
export const syncAppEnvConfig = (c: ClientConfig, ws: string, a: string, targetEnvId: string, body: ConfigSyncWrite, key?: string) => aePost<ConfigSyncPlan>(c, ws, a, targetEnvId, "/config/sync", body, key);
export const listEnvironmentServices = (c: ClientConfig, ws: string, envId: string, s?: AbortSignal) => wsGet<EnvironmentServiceRegistry>(c, ws, `/environments/${encodeSegment(envId)}/services`, undefined, s);
export const listReleases = (c: ClientConfig, ws: string, a: string, p: { environment_id?: string; limit?: number } = {}, s?: AbortSignal) => aGet<ReleaseSummary[]>(c, ws, a, "/releases", { environment_id: p.environment_id, limit: positiveInt(p.limit) }, s);
export const listReleasesPage = (c: ClientConfig, ws: string, a: string, p: { environment_id?: string } & DeliveryWindow = {}, s?: AbortSignal): Promise<PageResult<ReleaseSummary[]>> => aPage(c, ws, a, "/releases", p, s);
export const createRelease = (c: ClientConfig, ws: string, a: string, body: ReleaseCreate, key?: string) => aPost<Release>(c, ws, a, "/releases", body, key);
export const getRelease = (c: ClientConfig, ws: string, a: string, relId: string, s?: AbortSignal) => aGet<Release>(c, ws, a, `/releases/${encodeSegment(relId)}`, undefined, s);
export const retryFailedTargets = (c: ClientConfig, ws: string, a: string, relId: string, key?: string) => aPost<Release>(c, ws, a, `/releases/${encodeSegment(relId)}/retry-failed`, undefined, key);
export const restartAppInstances = (c: ClientConfig, ws: string, a: string, e: string, body: { cluster_ids?: string[] } = {}, key?: string) => aePost<AppEnvChange>(c, ws, a, e, "/restart", body, key);
export const scaleAppReplicas = (c: ClientConfig, ws: string, a: string, e: string, body: { replicas: number; cluster_ids?: string[] }, key?: string) => aePut<AppEnvChange>(c, ws, a, e, "/replicas", body, key);
export const listAppEnvChanges = (c: ClientConfig, ws: string, a: string, e: string, limit = 50, s?: AbortSignal) => aeGet<AppEnvChange[]>(c, ws, a, e, "/changes", { limit }, s);
export const listAppEnvChangesPage = (c: ClientConfig, ws: string, a: string, e: string, p: DeliveryWindow = {}, s?: AbortSignal): Promise<PageResult<AppEnvChange[]>> => aePage(c, ws, a, e, "/changes", p, s);
export const listAppInstances = (c: ClientConfig, ws: string, a: string, e: string, filter: InstanceFilter = {}, s?: AbortSignal) => aeGet<InstanceReport>(c, ws, a, e, "/instances", { ...filter }, s);
export const getAppInstanceLogs = (c: ClientConfig, ws: string, a: string, e: string, pod: string, q: LogQuery = {}, s?: AbortSignal) => aeGet<AppLogPage>(c, ws, a, e, `/instances/${encodeSegment(pod)}/logs`, { ...q }, s);
export const logStreamUrl = (c: ClientConfig, ws: string, a: string, e: string, pod: string, q: LogQuery = {}): string => `${streamRoot(c)}${envPath(ws, a, e, `/instances/${encodeSegment(pod)}/logs`, { follow: true, ...q })}`;
export const listAppGitBranches = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => aGet<GitBranchInfo[]>(c, ws, a, "/git/branches", undefined, s);
export const listAppGitCommits = (c: ClientConfig, ws: string, a: string, branch?: string, limit = 20, s?: AbortSignal) => aGet<GitCommitsResult>(c, ws, a, "/git/commits", { limit, branch }, s);
export const compareAppGitBranches = (c: ClientConfig, ws: string, a: string, base: string, head: string, s?: AbortSignal) => aGet<GitCompareInfo>(c, ws, a, "/git/compare", { base, head }, s);
export const createAppDeploy = (c: ClientConfig, ws: string, a: string, body: AppDeployCreate, key?: string) => aPost<AppDeploy>(c, ws, a, "/deploys", body, key ?? idempotencyKey());
export const listAppDeploys = (c: ClientConfig, ws: string, a: string, environmentId?: string, s?: AbortSignal) => aGet<AppDeploy[]>(c, ws, a, "/deploys", { environment_id: environmentId }, s);
export const getAppDeploy = (c: ClientConfig, ws: string, a: string, id: string, s?: AbortSignal) => aGet<AppDeploy>(c, ws, a, `/deploys/${encodeSegment(id)}`, undefined, s);
export const resolveAppDeployConflict = (c: ClientConfig, ws: string, a: string, id: string, body: ResolveConflictPayload, key?: string) => aPost<AppDeploy>(c, ws, a, `/deploys/${encodeSegment(id)}/resolve`, body, key ?? idempotencyKey());
export const retryAppDeploy = (c: ClientConfig, ws: string, a: string, id: string, key?: string) => aPost<AppDeploy>(c, ws, a, `/deploys/${encodeSegment(id)}/retry`, {}, key ?? idempotencyKey());
export const cancelAppDeploy = (c: ClientConfig, ws: string, a: string, id: string, key?: string) => aPost<AppDeploy>(c, ws, a, `/deploys/${encodeSegment(id)}/cancel`, {}, key ?? idempotencyKey());
export const saveAndRestartAppEnvConfig = (c: ClientConfig, ws: string, a: string, e: string, body: AppEnvConfigWrite, key?: string) => aePost<{ config: AppEnvConfig; release: Release | null }>(c, ws, a, e, "/config/save-and-restart", body, key ?? idempotencyKey());
export const queryAppEnvironmentLogs = (c: ClientConfig, ws: string, a: string, e: string, q: UnifiedLogQuery = {}, s?: AbortSignal) => aeGet<UnifiedLogPage>(c, ws, a, e, "/logs", { ...q, before_id: positiveInt(q.before_id), limit: positiveInt(q.limit) }, s);
export const unifiedLogStreamUrl = (c: ClientConfig, ws: string, a: string, e: string, q: UnifiedLogQuery = {}): string => `${streamRoot(c)}${envPath(ws, a, e, "/logs", { follow: true, instance: q.instance, container: q.container, level: q.level, q: q.q })}`;

// Display mappings, status tones, formatting, and release phases
type DeliveryTone = "ok" | "warn" | "err" | "info" | "run" | "neutral";
const keyMap = <K extends string>(prefix: string, keys: readonly K[], ov?: Partial<Record<K, string>>): Record<K, string> =>
  Object.fromEntries(keys.map((k) => [k, ov?.[k] ?? `${prefix}${k}`])) as Record<K, string>;

const BUILD_STAGE_ORDER: Record<BuildKind, BuildStage[]> = {
  build: ["queued", "preparing", "resolving", "building", "pushing", "succeeded"],
  image: ["queued", "preparing", "inspecting", "succeeded"],
};
export const BUILD_STRATEGY_KEY: Record<BuildStrategy, string> = { auto: "apps.buildTarget.strategyAuto", round_robin: "apps.buildTarget.strategyRoundRobin", preferred: "apps.buildTarget.strategyPreferred" };
export const BUILD_STAGE_KEY = keyMap<BuildStage>("apps.build.stage.", ["queued", "preparing", "resolving", "merging", "conflict", "building", "pushing", "inspecting", "succeeded", "failed"], { merging: "apps.deploy.stage.merging", conflict: "apps.deploy.state.conflict" });
export const BUILD_STATE_KEY = keyMap<BuildState>("apps.build.state.", ["queued", "running", "conflict", "succeeded", "failed", "cancelled", "unknown"], { conflict: "apps.deploy.state.conflict" });
export const RELEASE_STATE_KEY = keyMap<ReleaseState>("apps.release.state.", ["created", "deploying", "succeeded", "partial", "failed"]);
export const RELEASE_INTENT_KEY = keyMap<ReleaseIntent>("apps.release.intent.", ["deploy", "rollback", "retry_failed"], { retry_failed: "apps.release.intent.retryFailed" });
export const TARGET_STATE_KEY = keyMap<TargetState>("apps.target.state.", ["pending", "deploying", "verifying", "succeeded", "failed", "unknown", "exited"]);
export const HEALTH_KEY = keyMap<TargetHealth>("apps.health.", ["unknown", "ready", "not_ready"], { not_ready: "apps.health.notReady" });
export const INGRESS_KEY = keyMap<TargetIngress>("apps.ingress.", ["unknown", "ready", "not_ready", "not_configured"], { not_ready: "apps.ingress.notReady", not_configured: "apps.ingress.notConfigured" });
export const CHANGE_KIND_KEY = keyMap<ChangeKind>("apps.change.kind.", ["release", "rollback", "retry_failed", "restart", "scale"], { retry_failed: "apps.change.kind.retryFailed" });

const BUILD_TONES: Record<BuildState, DeliveryTone> = { succeeded: "ok", failed: "err", unknown: "warn", cancelled: "neutral", queued: "info", running: "run", conflict: "neutral" };
const RELEASE_TONES: Record<ReleaseState, DeliveryTone> = { succeeded: "ok", partial: "warn", failed: "err", deploying: "run", created: "info" };
const CHANGE_TONES: Record<AppEnvChange["state"], DeliveryTone> = { succeeded: "ok", partial: "warn", failed: "err", running: "run" };

export const isBuildRunning = (b?: AppBuild | null): boolean => Boolean(b && (b.state === "queued" || b.state === "running"));
export const isReleaseRunning = (s: ReleaseState): boolean => s === "created" || s === "deploying";
export const buildTone = (s: BuildState): DeliveryTone => BUILD_TONES[s] ?? "neutral";
export const releaseTone = (s: ReleaseState): DeliveryTone => RELEASE_TONES[s] ?? "info";
export const changeTone = (s: AppEnvChange["state"]): DeliveryTone => CHANGE_TONES[s] ?? "run";
export const healthTone = (h: TargetHealth, stopped = false): DeliveryTone => (stopped ? "neutral" : h === "ready" ? "ok" : h === "not_ready" ? "err" : "warn");
export const ingressToneState = (i: TargetIngress): DeliveryTone => (i === "ready" ? "ok" : i === "not_ready" ? "err" : i === "not_configured" ? "neutral" : "warn");

export function buildStages(build: AppBuild): { stage: BuildStage; state: "done" | "active" | "pending" | "failed" }[] {
  const order = BUILD_STAGE_ORDER[build.kind] ?? BUILD_STAGE_ORDER.build;
  const errIdx = build.error?.stage ? order.indexOf(build.error.stage as BuildStage) : -1;
  const idx = build.state === "failed" && errIdx >= 0 ? errIdx : Math.max(0, order.indexOf(build.stage));
  return order.map((stage, pos) => ({
    stage,
    state: build.state === "failed" ? (pos < idx ? "done" : pos === idx ? "failed" : "pending")
      : build.state === "succeeded" ? "done"
      : pos < idx ? "done" : pos === idx ? (build.state === "queued" ? "pending" : "active") : "pending",
  }));
}
export const shortId = (id?: string | null): string => (id ? id.replace(/^[a-z]+-/i, "").slice(0, 6) : "—");
export function shortDigest(digest?: string | null, head = 8, tail = 4): string {
  if (!digest) return "—";
  const v = digest.startsWith("sha256:") ? digest.slice(7) : digest;
  return v.length <= head + tail + 1 ? v : `${v.slice(0, head)}…${v.slice(-tail)}`;
}
export const digestOf = (ref?: string | null): string => (!ref ? "—" : shortDigest(ref.includes("@") ? ref.slice(ref.indexOf("@") + 1) : ref));
export const targetReplicas = (t: ReleaseTarget, release?: Release | null): number =>
  typeof t.replicas === "number" ? t.replicas : (release?.snapshot.targets?.find((i) => i.cluster_id === t.cluster_id)?.replicas ?? 0);
export const readyReplicas = (t: ReleaseTarget): number => (typeof t.evidence?.ready_replicas === "number" ? t.evidence.ready_replicas : 0);
export const targetStopped = (t: ReleaseTarget): boolean => t.evidence?.stopped === true;

interface ReleasePhase { key: "prepare" | "deploy" | "health" | "ingress"; state: "done" | "active" | "partial" | "pending" | "skipped"; detailKey: string; detailParams: Record<string, number | string>; }

/** Derives the four release progress phases in a single pass over targets. */
export function releasePhases(release: Release): ReleasePhase[] {
  const targets = release.targets ?? [], total = targets.length;
  let deployed = 0, failed = 0, active = 0, ready = 0, stopped = 0, ingressTotal = 0, ingressReady = 0, exited = 0;
  for (const t of targets) {
    const isStopped = targetStopped(t);
    if (t.state === "exited") exited += 1;
    if (t.state === "succeeded" || t.state === "exited") deployed += 1;
    else if (t.state === "failed") failed += 1;
    else if (t.state === "deploying" || t.state === "verifying") active += 1;
    if (isStopped) stopped += 1; else if (t.health === "ready") ready += 1;
    if (t.ingress !== "not_configured" && t.state !== "exited") ingressTotal += 1;
    if (t.ingress === "ready") ingressReady += 1;
  }
  const running = isReleaseRunning(release.state);
  return [
    { key: "prepare", state: release.reasons.length ? "partial" : "done", detailKey: release.reasons.length ? "apps.release.phase.prepareBlocked" : "apps.release.phase.prepareDone", detailParams: {} },
    { key: "deploy", state: total === 0 ? "pending" : failed > 0 ? "partial" : active > 0 ? "active" : deployed === total ? "done" : running ? "active" : "partial", detailKey: "apps.release.phase.deployDetail", detailParams: { done: deployed - exited, total: total - exited } },
    { key: "health", state: total === 0 ? "pending" : ready === total || stopped + ready === total ? "done" : failed > 0 || release.state === "failed" ? "partial" : running && deployed < total ? "pending" : "partial", detailKey: stopped > 0 ? "apps.release.phase.healthStopped" : "apps.release.phase.healthDetail", detailParams: stopped > 0 ? { stopped, total } : { ready, total } },
    { key: "ingress", state: ingressTotal === 0 ? "skipped" : ingressReady === ingressTotal ? "done" : running ? "pending" : "partial", detailKey: ingressTotal === 0 ? "apps.release.phase.ingressNone" : "apps.release.phase.ingressDetail", detailParams: { ready: ingressReady, total: ingressTotal } },
  ];
}

// Scope drift, replica preview, instance metrics, and log classifiers
export const scopeDelta = (scope?: AppEnvironmentScope | null) => ({ add: scope?.deltas?.add ?? [], exit: scope?.deltas?.exit ?? [] });
export function effectiveDrift(config: AppEnvConfig | null, clusterIds: string[]) {
  const byCluster = new Map((config?.effective ?? []).map((i) => [i.cluster_id, i]));
  return clusterIds.map((cluster_id) => {
    const m = byCluster.get(cluster_id);
    return m ? { cluster_id, configVersion: m.config_version, releaseId: m.release_id, inSync: Boolean(config && m.config_version === config.config_version) } : { cluster_id, configVersion: 0, inSync: false };
  });
}
export function replicaPreview(clusters: { id: string; name: string; current: number }[], next: number) {
  const rows = clusters.map((c) => ({ ...c, next, delta: next - c.current }));
  return { rows, currentTotal: rows.reduce((sum, r) => sum + r.current, 0), nextTotal: rows.length * next };
}
export interface UsageSample { at: string; cpuMillicores: number | null; memoryBytes: number | null; cpuMissing: number; memoryMissing: number; partial: boolean; }
export const hasSample = (m: ResourceSample | undefined, col: "cpu" | "memory"): boolean =>
  Boolean(m && !m.stale && (col === "cpu" ? m.cpu_millicores !== undefined : m.memory_bytes !== undefined));

export function sampleReport(report: InstanceReport | null): UsageSample | null {
  if (!report) return null;
  let cpu = 0, mem = 0, cpuOk = 0, memOk = 0, cpuMissing = 0, memoryMissing = 0, unreadable = false;
  for (const cluster of report.clusters) {
    if (cluster.error) unreadable = true;
    for (const pod of cluster.pods) {
      if (hasSample(pod.metrics, "cpu")) { cpu += pod.metrics?.cpu_millicores ?? 0; cpuOk += 1; } else cpuMissing += 1;
      if (hasSample(pod.metrics, "memory")) { mem += pod.metrics?.memory_bytes ?? 0; memOk += 1; } else memoryMissing += 1;
    }
  }
  return { at: report.observed_at, cpuMillicores: cpuOk ? cpu : null, memoryBytes: memOk ? mem : null, cpuMissing, memoryMissing, partial: unreadable || cpuMissing > 0 || memoryMissing > 0 || report.completeness !== "complete" };
}

const LOG_REASON_ALIAS: Record<string, string> = {
  log_stream_timeout: "log_stream_timeout", log_stream_canceled: "log_stream_canceled", log_stream_truncated: "log_stream_truncated",
  log_stream_broken: "log_stream_broken", log_forbidden: "log_forbidden", forbidden: "log_forbidden", permission_denied: "log_forbidden",
  log_unavailable: "log_unavailable", cluster_unreachable: "cluster_unreachable", pod_or_container_not_found: "not_found",
  not_found: "not_found", unauthorized: "unauthorized", streaming_unsupported: "streaming_unsupported",
  stream_reconnect_exhausted: "stream_reconnect_exhausted", stream_error: "network", network: "network", TypeError: "network",
};
const NON_RETRYABLE = new Set(["log_stream_canceled", "log_forbidden", "forbidden", "permission_denied", "unauthorized", "pod_or_container_not_found", "not_found", "streaming_unsupported"]);

export const logReasonKey = (reason: string | null | undefined): MessageKey => `apps.ops.logError.reason.${(reason && LOG_REASON_ALIAS[reason]) || "unknown"}` as MessageKey;
export const logFailureTone = (reason: string | null | undefined): "err" | "warn" | "neutral" => reason === "log_stream_canceled" ? "neutral" : reason === "log_stream_truncated" ? "warn" : "err";
export const logRetryable = (reason: string | null | undefined, serverRetryable?: boolean | null): boolean => typeof serverRetryable === "boolean" ? serverRetryable : !(reason && NON_RETRYABLE.has(reason));
export const logLevel = (text: string): "info" | "warn" | "error" => /(^|\s|\b)(ERROR|ERR|FATAL|panic)\b/i.test(text) ? "error" : /(^|\s|\b)(WARN|WARNING)\b/i.test(text) ? "warn" : "info";
