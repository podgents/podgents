import type { AppHealthCheck, AppResources } from "./configTypes";

/** Release, health receipt, environment change, instance report, and pod log types. */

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
