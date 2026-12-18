import type { AppEnvironmentScope } from "../infra";
import type {
  ClusterTopology,
  ComponentConfig,
  ServiceLink,
  ServicePort,
  VolumeClaim,
  WorkloadKind,
} from "./appTypes";
import type { ReleaseState } from "./releaseTypes";

/** App environment configuration, versioning, diff, sync, variables, and secrets types. */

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
  secrets?: {
    added?: ConfigSecretVersion[];
    changed?: ConfigSecretChange[];
    removed?: ConfigSecretVersion[];
    unavailable?: string[];
  };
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
