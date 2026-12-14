import { baseUrl, idempotencyKey, request, type ClientConfig } from "./api";
import type { RoutingRule } from "./catalog";
import { parseApiFailure } from "./errors";
import { loadFileBlob } from "./fileCache";
import type { MessageBlock, MessageInteraction } from "./richBlocks";
import { SseDecoder } from "./sse";

/**
 * Contract mappings for topics, messages, rounds, runs, and escalations.
 *
 * Fields correspond one-to-one with server JSON (Topic / Message / Round /
 * WorkItem / Run / Operation in `contracts/api/v1/openapi.yaml`). Only fields
 * the UI actually consumes are declared here: watermark, pending count, round
 * silence, attempt chain, and escalation state all come from the server, not
 * computed by the frontend.
 */

export type TopicVisibility = "public" | "private";
export type TopicMode = "directed" | "free";
export type TopicStatus = "todo" | "in_progress" | "awaiting_feedback" | "done" | "cancelled";
export type ParticipantKind = "user" | "agent";

export interface TopicOwner {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
}

export interface TopicParticipant {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
  role: "owner" | "member";
  is_bot?: boolean;
}

export interface SubtopicSummary {
  id: string;
  title: string;
  visibility: TopicVisibility;
  status: TopicStatus;
  mode: TopicMode;
  owner: TopicOwner;
  /** Agents executing in this subtopic right now. */
  running_agents?: string[];
  /** Missing while the subtopic is still dormant. */
  started_at?: string;
  created_at: string;
}

export interface SubtopicProgress {
  total: number;
  todo: number;
  in_progress: number;
  awaiting_feedback: number;
  done: number;
  cancelled: number;
}

export interface TopicFieldValue {
  field_id: string;
  key: string;
  label: string;
  field_type: "text" | "number" | "date" | "select";
  required?: boolean;
  options?: string[];
  value: unknown;
  definition_removed?: boolean;
  updated_at?: string;
}

export interface Round {
  id: string;
  topic_id: string;
  state: "open" | "ended";
  mode: TopicMode;
  opened_at?: string;
  ended_at?: string;
  ended_by?: string;
  silent: boolean;
  in_flight?: number;
  cancelled_free_replies?: number;
  watermark: number;
}

export interface TopicGroupSnapshot {
  group_id: string;
  name: string;
  prompt?: string;
  first_handler_agent_id?: string;
  routing_rules: RoutingRule[];
  roster: string[];
}

export interface Topic {
  id: string;
  workspace_id: string;
  parent_topic_id?: string;
  title: string;
  visibility: TopicVisibility;
  status: TopicStatus;
  mode: TopicMode;
  owner: TopicOwner;
  participants: TopicParticipant[];
  project_id?: string;
  group?: TopicGroupSnapshot;
  background?: string;
  subtopics: SubtopicSummary[];
  subtopic_progress?: SubtopicProgress;
  fields?: TopicFieldValue[];
  round?: Round;
  watermark: number;
  pending_work: number;
  /** Newest message, filled by the list endpoint only: a one-line preview for rows. */
  last_message?: TopicLastMessage;
  /** Agents executing in the topic right now, filled by the list endpoint only. */
  running_agents?: string[];
  /** Who created the topic: a user or an agent. Older snapshots may omit it. */
  creator?: TopicOwner;
  /** Present once a subtopic discussion has started; root topics are started at creation. */
  started_at?: string;
  /** User who pressed start, when a subtopic was started later. */
  started_by?: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  /** Pin time; non-null means pinned, sorted first in lists. */
  pinned_at?: string;
  /** Archive time; non-null means archived, collapsed by default in lists. */
  archived_at?: string;
  version: number;
}

interface TopicList {
  items: Topic[];
  next_cursor?: string;
  has_more: boolean;
}

/** Newest message of a topic as flattened by the server for list rows. */
export interface TopicLastMessage {
  kind: "user" | "agent" | "system";
  author_id: string;
  author_name?: string;
  body_format: "markdown" | "code" | "attachment_only";
  excerpt: string;
  attachments: number;
  sequence: number;
  created_at: string;
}

export interface MessageAttachment {
  file_id: string;
  name: string;
  content_type?: string;
  size_bytes?: number;
  checksum?: string;
  status: "attached" | "missing";
  uploaded_by?: string;
  created_at?: string;
}

export interface Message {
  id: string;
  topic_id: string;
  round_id?: string;
  state: "pending" | "delivered" | "processed" | "failed";
  sequence: number;
  author_kind: "user" | "agent" | "system";
  author_id: string;
  caused_by?: string;
  body_format: "markdown" | "code" | "attachment_only";
  body?: string;
  mentions?: string[];
  meta?: Record<string, unknown>;
  blocks?: MessageBlock[];
  interactions?: MessageInteraction[];
  attachments?: MessageAttachment[];
  withdrawn_at?: string;
  withdrawn_by?: string;
  created_at: string;
}

interface MessageList {
  items: Message[];
  after_sequence: number;
  has_more: boolean;
}

export interface WorkItem {
  id: string;
  workspace_id: string;
  topic_id: string;
  round_id: string;
  agent_id: string;
  source_event_key: string;
  triggers: Array<"mention" | "direct" | "group_first" | "group_handoff" | "free">;
  trigger_message_id?: string;
  input_watermark: number;
  origin_user_id: string;
  state: "pending" | "claimed" | "completed" | "cancelled";
  outcome?: "replied" | "no_reply" | "failed";
  created_at: string;
  claimed_at?: string;
  completed_at?: string;
}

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
  /** Stable machine code: workdir_too_long / tool_exited / tool_timeout, etc. */
  failure_reason?: string;
  /** Redacted diagnostic text (≤500 chars), displayed verbatim without re-translation. */
  failure_detail?: string;
  retryable?: boolean;
  continue_key?: string;
  usage?: Usage;
  /**
   * Tool calls of this attempt. List responses omit the trace and set `tool_call_count`;
   * run detail returns the calls themselves, so read the count from `toolCallCount()`.
   */
  tool_calls?: RunToolCall[];
  /** Tool call count for list responses that omit the trace. */
  tool_call_count?: number;
  /**
   * File change stats for this attempt.
   * Missing = unknown (old daemon or historical records); do not fabricate 0.
   * When `reason` is non-empty, no numbers are shown.
   */
  file_changes?: RunFileChanges;
  late_reports?: number;
  lease_expires_at?: string;
  last_heartbeat_at?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  duration_ms?: number;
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

/** Sampling scope is decided by the daemon: based on git state at attempt start, excluding already-modified files; it does not determine attribution. */
export interface RunFileChanges {
  base?: string;
  reason?: RunFileChangeReason | string;
  items: RunFileChange[];
  total_added: number;
  total_removed: number;
  truncated: boolean;
  sampled_files: number;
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

/** Cancellation is a human decision, not an execution failure: it shows no "retryable" and produces no reply. */
export function isActiveRun(state: RunState | undefined): boolean {
  return state === "queued" || state === "leased" || state === "running" || state === "waiting";
}

/** Builds explicitly linked to this run (`GET /runs/{id}.artifacts`). Linkage does not imply causation. */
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
  /** One-line summary of the final reply read back in bulk by the run list, at most 240 chars; omitted when there is no reply. */
  result_preview?: string;
  /** When the user requested cancellation; the state is not yet settled to cancelled while the executor is still running. */
  cancel_requested_at?: string;
  cancel_requested_by?: string;
  /** The reply (including attachments) for result_message_id, read directly by run detail; still usable when not found in older windows. */
  result_message?: Message;
  usage?: Usage;
  created_at: string;
  updated_at: string;
  attempts: RunAttempt[];
  inputs?: RunInput[];
  /** Only builds explicitly linked and visible to the caller; may be empty, window capped at 50. */
  artifacts?: RunArtifact[];
}

/** A runtime log chunk (the executor transcribes it into readable text, not the tool's raw JSON lines). */
export interface RunLogChunk {
  id: number;
  attempt_id?: string;
  stream: "assistant" | "tool" | "system";
  content: string;
  created_at: string;
}

/** One page of runtime logs; use tail on first open, then last_id as the incremental cursor. */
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
  /** Whether the current viewer can decide this request right now (read-only, not cached; the server re-evaluates on decision). */
  can_decide?: boolean;
  /** Present only when `can_decide=false`; values see `DecisionBlockedReason`. */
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

interface TopicWrite {
  /** Generated by the server from the first message when omitted. */
  title?: string;
  visibility: TopicVisibility;
  mode: TopicMode;
  owner?: { kind: ParticipantKind; id: string };
  participants?: Array<{ kind: ParticipantKind; id: string }>;
  project_id?: string;
  group_id?: string;
  first_message: {
    body_format: "markdown" | "code" | "attachment_only";
    body?: string;
    mentions?: string[];
    attachment_ids?: string[];
    client_message_id?: string;
  };
  fields?: Record<string, unknown>;
}

export interface TopicUpdate {
  title?: string;
  status?: TopicStatus;
  mode?: TopicMode;
  visibility?: TopicVisibility;
  owner?: { kind: ParticipantKind; id: string };
  participants?: Array<{ kind: ParticipantKind; id: string }>;
  project_id?: string;
  fields?: Record<string, unknown>;
  /** Pin / archive are topic list operations and do not change status or visibility. */
  pinned?: boolean;
  archived?: boolean;
}

export type MessageDeliveryMode = "queue" | "interrupt";

interface MessageWrite {
  body_format: "markdown" | "code" | "attachment_only";
  body?: string;
  blocks?: MessageBlock[];
  mentions?: string[];
  attachment_ids?: string[];
  client_message_id?: string;
  delivery_mode?: MessageDeliveryMode;
}

export interface SubmitMessageInteractionResult {
  interaction: MessageInteraction;
  message: Message;
  reply_message?: Message;
}

interface UploadedFile {
  id: string;
  workspace_id?: string;
  name: string;
  content_type?: string;
  size_bytes?: number;
  checksum?: string;
  created_at?: string;
}

function workspacePath(workspaceId: string, suffix: string): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

function requireWorkspace(config: ClientConfig): string {
  if (!config.workspaceId) throw new Error("workspaceId is required");
  return config.workspaceId;
}

export function listTopics(
  config: ClientConfig,
  query: {
    q?: string;
    status?: TopicStatus;
    visibility?: TopicVisibility;
    archived?: boolean;
    project_id?: string;
    participant_id?: string;
    /** Only topics with an agent executing right now; queued/waiting runs are not included. */
    running?: boolean;
    parent_topic_id?: string;
    limit?: number;
    cursor?: string;
  } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === "" || value === null) continue;
    params.set(key, String(value));
  }
  const suffix = params.toString() ? `/topics?${params.toString()}` : "/topics";
  return request<TopicList>(config, workspacePath(requireWorkspace(config), suffix), { signal });
}

export function getTopic(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return request<Topic>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}`), {
    signal,
  });
}

export function createTopic(config: ClientConfig, body: TopicWrite, key?: string) {
  return request<Topic>(config, workspacePath(requireWorkspace(config), "/topics"), {
    method: "POST",
    body,
    idempotencyKey: key,
  });
}

/**
 * Update a topic. When `ifMatch` is omitted no If-Match is sent: pin/archive are
 * independent list toggles, and a list snapshot may lag behind someone else's
 * just-changed state, so enforcing the version would only make the user click twice.
 */
export function updateTopic(config: ClientConfig, topicId: string, body: TopicUpdate, ifMatch?: number) {
  return request<Topic>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}`), {
    method: "PATCH",
    body,
    ifMatch,
  });
}

export function listMessages(
  config: ClientConfig,
  topicId: string,
  options: { afterSequence?: number; toSequence?: number; limit?: number } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (options.afterSequence !== undefined) params.set("after_sequence", String(options.afterSequence));
  if (options.toSequence !== undefined) params.set("to_sequence", String(options.toSequence));
  if (options.limit !== undefined) params.set("limit", String(options.limit));
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<MessageList>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/messages${suffix}`),
    { signal },
  );
}

/** Fetch a single message by ID including its latest interactive block states. */
export function getMessage(config: ClientConfig, topicId: string, messageId: string, signal?: AbortSignal) {
  return request<Message>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/messages/${encodeURIComponent(messageId)}`),
    { signal },
  );
}

/** Submit a user's response to an interactive block (form, confirm, or checklist) on a message. */
export function submitMessageInteraction(
  config: ClientConfig,
  topicId: string,
  messageId: string,
  blockId: string,
  payload: Record<string, unknown>,
  options?: { clientMessageId?: string; idempotencyKey?: string },
) {
  return request<SubmitMessageInteractionResult>(
    config,
    workspacePath(
      requireWorkspace(config),
      `/topics/${encodeURIComponent(topicId)}/messages/${encodeURIComponent(messageId)}/interactions/${encodeURIComponent(blockId)}/submit`,
    ),
    {
      method: "POST",
      body: {
        payload,
        ...(options?.clientMessageId ? { client_message_id: options.clientMessageId } : {}),
      },
      idempotencyKey: options?.idempotencyKey ?? idempotencyKey(),
    },
  );
}

/** Send a message: 200 stored, 202 queued for continuation; both return a message of the same shape. */
export function postMessage(
  config: ClientConfig,
  topicId: string,
  body: MessageWrite,
  key?: string,
  signal?: AbortSignal,
) {
  return request<Message>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/messages`), {
    method: "POST",
    body,
    idempotencyKey: key,
    signal,
  });
}

/** Withdraw an unread user message before any agent claims or consumes it. */
export function withdrawMessage(config: ClientConfig, topicId: string, messageId: string, key?: string) {
  return request<Message>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/messages/${encodeURIComponent(messageId)}/withdraw`),
    {
      method: "POST",
      idempotencyKey: key,
    },
  );
}

export function createSubtopic(
  config: ClientConfig,
  topicId: string,
  body: {
    /** Generated by the server from the background and first message when omitted. */
    title?: string;
    mode?: TopicMode;
    owner: { kind: ParticipantKind; id: string };
    participants: Array<{ kind: ParticipantKind; id: string }>;
    background?: string;
    first_message: MessageWrite;
    fields?: Record<string, unknown>;
  },
) {
  return request<Topic>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/subtopics`), {
    method: "POST",
    body,
  });
}

export function startSubtopic(config: ClientConfig, topicId: string) {
  return request<Topic>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/start`), {
    method: "POST",
    body: {},
  });
}

export function postConclusion(config: ClientConfig, topicId: string, body: string) {
  return request<Message>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/conclusions`), {
    method: "POST",
    body: { body },
  });
}

export function listTopicWorkItems(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return request<WorkItem[]>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/work-items`),
    { signal },
  );
}

/** What a topic produced: files shared in messages and links found in message text. */
export type TopicResourceKind = "file" | "link";

export interface TopicResourceLink {
  url: string;
  /** Link text from the message; empty when the message carried a bare URL. */
  title?: string;
  message_id?: string;
}

export interface TopicResource {
  kind: TopicResourceKind;
  created_at: string;
  file?: MessageAttachment;
  link?: TopicResourceLink;
}

/** Topic resources (files and links), newest first; each file or URL is listed once at its newest mention. */
export function listTopicResources(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return request<TopicResource[]>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/resources`),
    { signal },
  );
}

/** Recorded decisions in a topic's decision ledger, optionally linked to source messages and external PRs/resources. */
export type TopicDecisionStatus = "active" | "superseded" | "reverted";
export type TopicDecisionReferenceKind = "pull_request" | "issue" | "commit" | "link";
export type TopicDecisionSourceKind = "message" | "conclusion";

export interface TopicDecisionActor {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
}

export interface TopicDecisionReference {
  url: string;
  title?: string;
  kind?: TopicDecisionReferenceKind;
}

export interface TopicDecision {
  id: string;
  workspace_id: string;
  topic_id: string;
  title: string;
  rationale?: string;
  status: TopicDecisionStatus;
  decided_by: TopicDecisionActor;
  decided_at: string;
  source_topic_id?: string;
  source_topic_title?: string;
  source_message_id?: string;
  source_sequence?: number;
  source_kind?: TopicDecisionSourceKind;
  source_excerpt?: string;
  source_restricted?: boolean;
  references: TopicDecisionReference[];
  created_by: TopicDecisionActor;
  created_at: string;
  updated_at: string;
}

export interface CreateTopicDecisionInput {
  title: string;
  rationale?: string;
  status?: TopicDecisionStatus;
  decided_by?: { kind: ParticipantKind; id: string };
  decided_at?: string;
  source_message_id?: string;
  source_excerpt?: string;
  references?: TopicDecisionReference[];
}

export interface UpdateTopicDecisionInput {
  title?: string;
  rationale?: string;
  status?: TopicDecisionStatus;
  decided_by?: { kind: ParticipantKind; id: string };
  decided_at?: string;
  source_message_id?: string;
  source_excerpt?: string;
  references?: TopicDecisionReference[];
}

export function listTopicDecisions(
  config: ClientConfig,
  topicId: string,
  options: { status?: TopicDecisionStatus } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (options.status) params.set("status", options.status);
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<TopicDecision[]>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/decisions${suffix}`),
    { signal },
  );
}

export function createTopicDecision(
  config: ClientConfig,
  topicId: string,
  body: CreateTopicDecisionInput,
  key?: string,
) {
  return request<TopicDecision>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/decisions`),
    { method: "POST", body, idempotencyKey: key },
  );
}

export function updateTopicDecision(
  config: ClientConfig,
  topicId: string,
  decisionId: string,
  body: UpdateTopicDecisionInput,
  key?: string,
) {
  return request<TopicDecision>(
    config,
    workspacePath(
      requireWorkspace(config),
      `/topics/${encodeURIComponent(topicId)}/decisions/${encodeURIComponent(decisionId)}`,
    ),
    { method: "PATCH", body, idempotencyKey: key },
  );
}

export function deleteTopicDecision(config: ClientConfig, topicId: string, decisionId: string, key?: string) {
  return request<void>(
    config,
    workspacePath(
      requireWorkspace(config),
      `/topics/${encodeURIComponent(topicId)}/decisions/${encodeURIComponent(decisionId)}`,
    ),
    { method: "DELETE", idempotencyKey: key },
  );
}

/** Cancel all free-discussion activity: stops automatic replies, pending work, and active runs together. */
export function cancelTopicResponses(config: ClientConfig, topicId: string) {
  return request<{ cancel_requested: boolean }>(config, workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/cancel`), { method: "POST" });
}

export function getRun(config: ClientConfig, runId: string, signal?: AbortSignal) {
  return request<Run>(config, workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}`), { signal });
}

/**
 * Abort a run.
 *
 * Queued runs and runs with an expired lease are settled directly by the
 * control plane; for a running run the cancel request is recorded first, and
 * the state settles only after the executor terminates the process during
 * control-plane polling (`settled=false`).
 * Cancellation is a human decision, not a failure: no reply is produced and no
 * automatic retry happens.
 */
export function cancelRun(config: ClientConfig, runId: string) {
  return request<{ run: Run; settled: boolean }>(
    config,
    workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}/cancel`),
    { method: "POST" },
  );
}

/** Queue a failed or unverified run again; the same logical work runs once more. */
export function retryRun(config: ClientConfig, runId: string) {
  return request<{ run: Run }>(
    config,
    workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}/retry`),
    { method: "POST" },
  );
}

export function listTopicRuns(config: ClientConfig, topicId: string, limit = 30, signal?: AbortSignal, beforeId?: string) {
  return request<Run[]>(
    config,
    workspacePath(requireWorkspace(config), `/topics/${encodeURIComponent(topicId)}/runs?limit=${limit}${beforeId ? `&before_id=${encodeURIComponent(beforeId)}` : ""}`),
    { signal },
  );
}

/**
 * Runtime logs: `tail` fetches the latest page (first open), otherwise fetch
 * incrementally after `after`. Logs are a troubleshooting aid, not business
 * facts; callers just advance by last_id.
 */
export function listRunLogs(
  config: ClientConfig,
  runId: string,
  options: { after?: number; tail?: boolean; limit?: number } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (options.tail) params.set("tail", "1");
  if (options.after && options.after > 0) params.set("after", String(options.after));
  if (options.limit) params.set("limit", String(options.limit));
  const query = params.toString();
  return request<RunLogPage>(
    config,
    workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}/logs${query ? `?${query}` : ""}`),
    { signal },
  );
}

/** Live stream URL for runtime logs; `after` is the last id the client already has. */
function runLogStreamUrl(config: ClientConfig, runId: string, after: number): string {
  const params = new URLSearchParams({ after: String(Math.max(0, after)) });
  return `${baseUrl(config)}${workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}/logs/stream`)}?${params.toString()}`;
}

/**
 * Follow the live run log stream: the server first backfills from `after`,
 * then pushes new chunks.
 *
 * Frame semantics: `chunk` carries a chunk id; `stream.reset` means the cursor
 * is unreliable (too far behind or subscription overflowed), so the caller
 * must refetch the latest page before reconnecting rather than splicing old
 * and new chunks together.
 */
export async function streamRunLogs(
  config: ClientConfig,
  runId: string,
  options: {
    after: number;
    signal: AbortSignal;
    onChunk: (chunk: RunLogChunk) => void;
    onReset?: (reason: string) => void;
    fetchImpl?: typeof fetch;
  },
): Promise<void> {
  const doFetch = options.fetchImpl ?? fetch;
  const response = await doFetch(runLogStreamUrl(config, runId, options.after), {
    method: "GET",
    headers: {
      Accept: "text/event-stream",
      ...(config.token ? { Authorization: `Bearer ${config.token}` } : {}),
    },
    signal: options.signal,
  });
  if (!response.ok) {
    let body: unknown = null;
    try {
      body = await response.json();
    } catch {
      body = null;
    }
    throw parseApiFailure(body) ?? new Error(`run log stream failed: ${response.status}`);
  }
  if (!response.body) return;

  const decoder = new SseDecoder();
  const reader = response.body.getReader();
  const textDecoder = new TextDecoder();
  const consume = (frames: ReturnType<SseDecoder["push"]>) => {
    for (const frame of frames) {
      if (frame.event === "chunk") {
        try {
          options.onChunk(JSON.parse(frame.data) as RunLogChunk);
        } catch {
          // A corrupted frame does not affect later chunks: logs are not business facts.
        }
        continue;
      }
      if (frame.event === "stream.reset") {
        let reason = "unknown";
        try {
          const payload = JSON.parse(frame.data) as { reason?: unknown };
          if (typeof payload.reason === "string") reason = payload.reason;
        } catch {
          // keep unknown
        }
        options.onReset?.(reason);
      }
    }
  };
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      consume(decoder.push(textDecoder.decode(value, { stream: true })));
    }
    consume(decoder.flush());
  } finally {
    reader.releaseLock();
  }
}

export function listOperations(config: ClientConfig, runId: string, signal?: AbortSignal) {
  return request<Operation[]>(config, workspacePath(requireWorkspace(config), `/runs/${encodeURIComponent(runId)}/operations`), {
    signal,
  });
}

/** Approve/reject: `params_digest` is echoed back as-is so the server can confirm the UI matches the request. */
export function decideOperation(
  config: ClientConfig,
  operationId: string,
  decision: "approved" | "rejected",
  paramsDigest?: string,
  note?: string,
) {
  return request<Operation>(config, workspacePath(requireWorkspace(config), `/operations/${encodeURIComponent(operationId)}/decision`), {
    method: "POST",
    body: { decision, params_digest: paramsDigest, note },
  });
}

/** Upload an attachment: identical content returns the same file, so retries do not create duplicates. */
export async function uploadFile(config: ClientConfig, file: File, key?: string): Promise<UploadedFile> {
  const workspaceId = requireWorkspace(config);
  const form = new FormData();
  form.append("file", file, file.name);
  const response = await fetch(`${baseUrl(config)}${workspacePath(workspaceId, "/files")}`, {
    method: "POST",
    headers: {
      Accept: "application/json",
      ...(config.token ? { Authorization: `Bearer ${config.token}` } : {}),
      "Idempotency-Key": key ?? idempotencyKey(),
    },
    body: form,
  });
  if (!response.ok) {
    // Reuse the shared error parser: attachment failures use the same error codes and messages as other requests.
    const body = await response.json().catch(() => null);
    const failure = parseApiFailure(body);
    if (failure) throw failure;
    throw new Error(`upload_failed_${response.status}`);
  }
  return (await response.json()) as UploadedFile;
}

/**
 * Fetch attachment content: download and preview share the same authenticated
 * request. The file API only accepts the `Authorization` header (no long-lived
 * public links), so `<img src>` cannot connect directly; previews must fetch the
 * bytes first and let the caller turn them into an object URL.
 *
 * Bytes are kept on the device, so content already shown is not downloaded again.
 */
export async function fetchFileBlob(config: ClientConfig, fileId: string, signal?: AbortSignal): Promise<Blob> {
  const workspaceId = requireWorkspace(config);
  return loadFileBlob(config, fileId, async () => {
    const response = await fetch(
      `${baseUrl(config)}${workspacePath(workspaceId, `/files/${encodeURIComponent(fileId)}/content`)}`,
      {
        headers: config.token ? { Authorization: `Bearer ${config.token}` } : {},
        signal,
      },
    );
    if (!response.ok) {
      const body = await response.json().catch(() => null);
      const failure = parseApiFailure(body);
      if (failure) throw failure;
      throw new Error(`download_failed_${response.status}`);
    }
    return response.blob();
  });
}

/**
 * Download an attachment: re-authenticates each time, then triggers a single
 * save under the original file name.
 */
export async function downloadFile(config: ClientConfig, fileId: string, name: string): Promise<void> {
  const blob = await fetchFileBlob(config, fileId);
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = name;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}
