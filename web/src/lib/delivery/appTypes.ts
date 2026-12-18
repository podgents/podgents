import { idempotencyKey } from "../api";
import type { AppHealthCheck, AppResources, SecretRef, SecretWrite } from "./configTypes";

/** App, component topology, service registry, version, and build contract types. */

export interface StableKey {
  body: string;
  key: string;
}

/** Reuses the idempotency key for retries of an unchanged request payload. */
export function stableKey(current: StableKey | null, body: unknown): StableKey {
  const encoded = JSON.stringify(body);
  if (current && current.body === encoded) return current;
  return { body: encoded, key: idempotencyKey() };
}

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
  origin_run_id?: string;
  waiting_reason?: string;
  created_by?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at?: string;
  version?: number;
  logs?: BuildLogLine[];
  logs_truncated?: boolean;
  log_next_before_seq?: number;
}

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
  machines: BuildTargetMachine[];
  updated_at?: string;
}
