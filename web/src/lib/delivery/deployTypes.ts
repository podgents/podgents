/** Git ref inspection, unified deploy, conflict resolution, and unified log store types. */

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
