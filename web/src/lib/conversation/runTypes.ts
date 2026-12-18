import type { Message } from "./topicTypes";

/** Execution run, attempt, file-change, log, and approval operation contract types. */

export interface Usage {
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_creation_tokens?: number;
  completeness: "complete" | "partial" | "missing";
}

export interface RunToolCall {
  id?: string;
  name?: string;
  status?: string;
  duration_ms?: number;
  args_digest?: string;
  result_digest?: string;
  summary?: string;
}

export type RunFileChangeReason =
  | "not_git_worktree"
  | "no_base"
  | "git_unavailable"
  | "too_many_files"
  | "size_exceeded";

export interface RunFileChange {
  path: string;
  from_path?: string;
  added: number;
  removed: number;
  binary?: boolean;
  untracked?: boolean;
}

export interface RunFileChanges {
  base?: string;
  reason?: RunFileChangeReason | string;
  items: RunFileChange[];
  total_added: number;
  total_removed: number;
  truncated: boolean;
  sampled_files: number;
}

export interface RunAttempt {
  attempt_id: string;
  attempt_no: number;
  state: "leased" | "running" | "cancelled" | "succeeded" | "failed" | "unknown" | "abandoned" | "superseded";
  daemon_instance?: string;
  machine_id?: string;
  tool: string;
  tool_version?: string;
  model?: string;
  config_version?: number;
  session_ref?: string;
  session_reuse?: "resumed" | "rebuilt" | "new";
  dir_ref?: string;
  dir_reuse?: "resumed" | "recreated" | "new";
  context_gap?: string;
  prompt_prefix_hash?: string;
  failure_stage?: "lease" | "spawn" | "tool" | "auth" | "context" | "report" | "unknown";
  failure_reason?: string;
  failure_detail?: string;
  retryable?: boolean;
  continue_key?: string;
  usage?: Usage;
  tool_calls?: RunToolCall[];
  tool_call_count?: number;
  file_changes?: RunFileChanges;
  late_reports?: number;
  lease_expires_at?: string;
  last_heartbeat_at?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  duration_ms?: number;
}

export interface RunInput {
  id: string;
  message_id?: string;
  watermark: number;
  mode: "appended" | "queued";
  state: "delivered" | "consumed" | "requeued";
  created_at: string;
  consumed_at?: string;
}

export type RunState =
  | "queued"
  | "leased"
  | "running"
  | "waiting"
  | "cancelled"
  | "succeeded"
  | "failed"
  | "unknown";

/** Reports whether a run is still in progress or awaiting execution. */
export function isActiveRun(state: RunState | undefined): boolean {
  return state === "queued" || state === "leased" || state === "running" || state === "waiting";
}

export interface RunArtifact {
  id: string;
  app_id: string;
  kind: "build" | "image";
  state: "queued" | "running" | "succeeded" | "failed" | "cancelled" | "unknown";
  stage?: string;
  app_version_id?: string;
  commit_sha?: string;
  image_digest?: string;
  image_ref?: string;
  origin_run_id?: string;
  attempt?: number;
  created_at: string;
  updated_at?: string;
  error?: { stage?: string; code?: string; message?: string };
}

export interface Run {
  id: string;
  topic_id: string;
  round_id?: string;
  agent_id: string;
  machine_id?: string;
  work_item_id?: string;
  correlation_id?: string;
  trigger: "mention" | "direct" | "group_first" | "group_handoff" | "free" | "schedule";
  input_watermark: number;
  origin_user_id?: string;
  config_version?: number;
  state: RunState;
  waiting_reason?: string;
  attempt_count?: number;
  current_attempt_id?: string;
  failure_stage?: string;
  failure_reason?: string;
  failure_detail?: string;
  retryable?: boolean;
  continue_key?: string;
  result_outcome?: "replied" | "no_reply";
  result_message_id?: string;
  result_preview?: string;
  cancel_requested_at?: string;
  cancel_requested_by?: string;
  result_message?: Message;
  usage?: Usage;
  created_at: string;
  updated_at: string;
  attempts: RunAttempt[];
  inputs?: RunInput[];
  artifacts?: RunArtifact[];
}

export interface RunLogChunk {
  id: number;
  attempt_id?: string;
  stream: "assistant" | "tool" | "system";
  content: string;
  created_at: string;
}

export interface RunLogPage {
  items: RunLogChunk[];
  last_id: number;
  has_more: boolean;
}

export type OperationState =
  | "requested"
  | "approved"
  | "rejected"
  | "expired"
  | "voided"
  | "applied"
  | "failed"
  | "unknown";

export interface Operation {
  id: string;
  run_id: string;
  topic_id?: string;
  agent_id?: string;
  attempt_id?: string;
  permission_point: string;
  app_id?: string;
  target_resource?: string;
  params_digest?: string;
  summary_key?: string;
  state: OperationState;
  can_decide?: boolean;
  decision_blocked_reason?: string;
  requested_by?: string;
  decided_by?: string;
  decided_by_role?: "superadmin" | "admin" | "member";
  decided_at?: string;
  requested_at?: string;
  expires_at: string;
  note?: string;
  external_evidence?: string;
  result?: Record<string, unknown>;
}
