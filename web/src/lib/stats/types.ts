import type { AgentTool, ModelUsage, ToolQuota } from "../catalog";

/** Stats overview, timeseries, breakdown, drilldown, and quota overview contracts. */

export type StatsCompleteness = "complete" | "partial" | "missing";

export type StatsReason =
  | "not_sampled"
  | "no_app_access"
  | "usage_not_reported"
  | "no_samples"
  | "zero_denominator"
  | "stale"
  | "metrics_unavailable"
  | "partial_sample";

export type StatsDimension = "agent" | "tool" | "project" | "app" | "environment";
type StatsDeliveryScope = "all_apps" | "authorized_apps" | "no_app_access";

export interface StatsRange {
  from: string;
  to: string;
}

export interface StatsFilterView {
  project_id?: string;
  topic_id?: string;
  agent_id?: string;
  tool?: AgentTool;
  app_id?: string;
  environment_id?: string;
}

export interface StatsScope {
  runs: "member_visible_topics";
  delivery: StatsDeliveryScope;
}

export interface StatsTokens {
  input_including_cache: number | null;
  output: number | null;
  total: number | null;
  cache_read: number | null;
  cache_creation: number | null;
  attempts: number;
  usage_samples: number;
  completeness: StatsCompleteness;
  missing_fields?: string[];
}

interface StatsPercentile {
  ms: number | null;
  sample: number;
}

export interface StatsRunsSection {
  total: number;
  succeeded: number;
  failed: number;
  unknown: number;
  in_flight: number;
  waiting: number;
  terminal: number;
  success_rate: number | null;
  wait_ms: StatsPercentile;
  run_ms: StatsPercentile;
  no_reply: number;
  tokens: StatsTokens;
  completeness: StatsCompleteness;
}

export interface StatsReleasesSection {
  total: number;
  succeeded: number;
  partial: number;
  failed: number;
  in_flight: number;
  terminal: number;
  rollbacks: number;
  retries: number;
  success_rate: number | null;
  duration_ms: StatsPercentile;
  completeness: StatsCompleteness;
}

interface StatsInstances {
  total: number | null;
  healthy: number | null;
  observed_at?: string;
  stale: boolean;
  completeness: StatsCompleteness;
  reason?: StatsReason;
}

export interface StatsResources {
  machines_total: number;
  machines_online: number;
  instances: StatsInstances;
  cpu_cores_used: number | null;
  memory_bytes_used: number | null;
  cpu_unit: "cores";
  memory_unit: "bytes";
  sample_sampled_at?: string;
  sample_observed_at?: string;
  sample_stale: boolean;
  sample_reason?: StatsReason;
  sample_targets_total: number;
  sample_targets_sampled: number;
  completeness: StatsCompleteness;
}

export interface StatsAttentionItem {
  kind: "run_failed" | "run_retried" | "release_not_succeeded";
  code: string;
  severity: "info" | "warn" | "error";
  resource_type: "run" | "release";
  resource_id: string;
  occurred_at: string;
  topic_id?: string;
  agent_id?: string;
  app_id?: string;
  environment_id?: string;
  attempt_count?: number;
}

export interface StatsComparison {
  range: StatsRange;
  runs_total: number;
  runs_total_percent: number | null;
  runs_success_rate: number | null;
  releases_total: number | null;
  releases_total_percent: number | null;
}

export interface StatsOverview {
  generated_at: string;
  range: StatsRange;
  filters: StatsFilterView;
  scope: StatsScope;
  runs: StatsRunsSection;
  releases: StatsReleasesSection;
  resources: StatsResources;
  attention: StatsAttentionItem[];
  previous?: StatsComparison;
  completeness: StatsCompleteness;
}

export interface StatsBucket {
  start: string;
  end: string;
  label: string;
  runs: number;
  succeeded: number;
  failed: number;
  in_flight: number;
  tokens: StatsTokens;
  completeness: StatsCompleteness;
}

export interface StatsSeries {
  range: StatsRange;
  filters: StatsFilterView;
  timezone: string;
  bucket: "day" | "hour";
  buckets: StatsBucket[];
  completeness: StatsCompleteness;
}

export interface StatsBreakdownRow {
  key: string;
  name?: string;
  runs: number;
  succeeded: number;
  failed: number;
  unknown: number;
  in_flight: number;
  terminal: number;
  success_rate: number | null;
  tokens: StatsTokens;
  releases: number;
  rollbacks: number;
}

export interface StatsBreakdown {
  range: StatsRange;
  filters: StatsFilterView;
  dimension: StatsDimension;
  scope: StatsScope;
  total: StatsRunsSection;
  rows: StatsBreakdownRow[];
  completeness: StatsCompleteness;
}

export type StatsRangePreset = "today" | "7d" | "30d" | "custom";

/** Custom ranges use viewer-calendar dates (`YYYY-MM-DD`), inclusive on both ends. */
export interface StatsCustomRange {
  from: string;
  to: string;
}

export interface ResolvedStatsRange {
  from: Date;
  to: Date;
  preset: StatsRangePreset;
  bucket: "day" | "hour";
}

export interface StatsFilters {
  projectId?: string;
  agentId?: string;
  tool?: string;
  appId?: string;
  environmentId?: string;
}

export interface StatsRunRow {
  id: string;
  topic_id: string;
  topic_title: string;
  project_id?: string;
  agent_id: string;
  agent_name: string;
  tool: string;
  state: string;
  result_outcome?: string;
  attempt_count: number;
  created_at: string;
  updated_at: string;
  wait_ms: number | null;
  duration_ms: number | null;
  usage?: {
    input_including_cache?: number | null;
    output?: number | null;
    completeness?: StatsCompleteness;
  } | null;
}

export interface StatsReleaseRow {
  id: string;
  app_id: string;
  app_name: string;
  environment_id: string;
  environment_name: string;
  intent: string;
  state: string;
  rollback_of_release_id?: string;
  retry_of_release_id?: string;
  actor_kind: string;
  created_at: string;
  finished_at?: string;
}

export interface StatsAppOption {
  id: string;
  name: string;
}

export interface MachineToolQuotaItem {
  machine_id: string;
  machine_name: string;
  machine_kind: string;
  daemon_state: "online" | "offline" | "unknown";
  quota: ToolQuota;
}

export interface StatsQuotasOverview {
  summary: {
    total: number;
    healthy: number;
    warning: number;
    exhausted: number;
    unavailable: number;
    unconfigured: number;
  };
  machine_quotas: MachineToolQuotaItem[];
  model_service?: ModelUsage;
}
