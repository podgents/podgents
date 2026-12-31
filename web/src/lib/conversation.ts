import {
  authHeaders, baseUrl, deleteJson, encodeSegment, getJson, idempotencyKey, parseResponseFailure,
  patchJson, positiveInt, postJson, readSseBody, requireWorkspace, triggerBlobDownload, withQuery, workspacePath,
  type ClientConfig, type QueryParams,
} from "./api";
import type { DirectModelInfo, DirectModelInput, RoutingRule } from "./catalog";
import { loadFileBlob } from "./fileCache";
import type { MessageBlock, MessageInteraction } from "./richBlocks";

/** Topics, messages, decisions, runs, live log streaming, approval operations, and file attachments. */

export type TopicVisibility = "public" | "private";
export type TopicMode = "directed" | "free";
export type TopicStatus = "todo" | "in_progress" | "awaiting_feedback" | "done" | "cancelled";
export type ParticipantKind = "user" | "agent";
export type MessageDeliveryMode = "queue" | "interrupt";
export type TopicResourceKind = "file" | "link";
export type TopicDecisionStatus = "active" | "superseded" | "reverted";
export type TopicDecisionReferenceKind = "pull_request" | "issue" | "commit" | "link";
export type TopicDecisionSourceKind = "message" | "conclusion";
export type RunFileChangeReason = "not_git_worktree" | "no_base" | "git_unavailable" | "too_many_files" | "size_exceeded";
export type RunState = "queued" | "leased" | "running" | "waiting" | "cancelled" | "succeeded" | "failed" | "unknown";
export type OperationState = "requested" | "approved" | "rejected" | "expired" | "voided" | "applied" | "failed" | "unknown";

type BodyFormat = "markdown" | "code" | "attachment_only";
type ParticipantRef = { kind: ParticipantKind; id: string };

export interface TopicOwner extends ParticipantRef { name?: string; avatar?: string; }
export type TopicDecisionActor = TopicOwner;
export interface TopicParticipant extends TopicOwner { role: "owner" | "member"; is_bot?: boolean; is_direct_model?: boolean; }
export interface SubtopicSummary { id: string; title: string; visibility: TopicVisibility; status: TopicStatus; mode: TopicMode; owner: TopicOwner; running_agents?: string[]; started_at?: string; created_at: string; }
export interface SubtopicProgress { total: number; todo: number; in_progress: number; awaiting_feedback: number; done: number; cancelled: number; }
export interface TopicFieldValue { field_id: string; key: string; label: string; field_type: "text" | "number" | "date" | "select"; required?: boolean; options?: string[]; value: unknown; definition_removed?: boolean; updated_at?: string; }
export interface Round { id: string; topic_id: string; state: "open" | "ended"; mode: TopicMode; opened_at?: string; ended_at?: string; ended_by?: string; silent: boolean; in_flight?: number; cancelled_free_replies?: number; watermark: number; }
export interface TopicGroupSnapshot { group_id: string; name: string; prompt?: string; first_handler_agent_id?: string; routing_rules: RoutingRule[]; roster: string[]; }
export interface TopicLastMessage { kind: "user" | "agent" | "system"; author_id: string; author_name?: string; body_format: BodyFormat; excerpt: string; attachments: number; sequence: number; created_at: string; }
export type TopicKind = "standard" | "bot_home" | "project_lead" | "project_task";
export interface Topic {
  id: string; workspace_id: string; parent_topic_id?: string; kind?: TopicKind; title: string; visibility: TopicVisibility; status: TopicStatus; mode: TopicMode;
  owner: TopicOwner; participants: TopicParticipant[]; project_id?: string; group?: TopicGroupSnapshot; direct_model?: DirectModelInfo; background?: string;
  subtopics: SubtopicSummary[]; subtopic_progress?: SubtopicProgress; fields?: TopicFieldValue[]; round?: Round; watermark: number;
  pending_work: number; last_message?: TopicLastMessage; running_agents?: string[]; creator?: TopicOwner; started_at?: string;
  started_by?: string; created_by: string; created_at: string; updated_at: string; pinned_at?: string; archived_at?: string; version: number;
}
export interface MessageAttachment { file_id: string; name: string; content_type?: string; size_bytes?: number; checksum?: string; status: "attached" | "missing"; uploaded_by?: string; created_at?: string; }
export interface MessageQuote { message_id?: string; sequence?: number; author_kind?: "user" | "agent" | "system"; author_id?: string; author_name?: string; excerpt?: string; attachment_count?: number; withdrawn?: boolean; restricted?: boolean; }
export interface Message {
  id: string; topic_id: string; round_id?: string; state: "pending" | "delivered" | "processed" | "failed"; sequence: number;
  author_kind: "user" | "agent" | "system"; author_id: string; caused_by?: string; body_format: BodyFormat; body?: string;
  mentions?: string[]; meta?: Record<string, unknown>; quote?: MessageQuote; blocks?: MessageBlock[]; interactions?: MessageInteraction[];
  attachments?: MessageAttachment[]; withdrawn_at?: string; withdrawn_by?: string; client_message_id?: string; created_at: string;
}
export interface WorkItem {
  id: string; workspace_id: string; topic_id: string; round_id: string; agent_id: string; source_event_key: string;
  triggers: Array<"mention" | "direct" | "group_first" | "group_handoff" | "free">; trigger_message_id?: string;
  input_watermark: number; origin_user_id: string; state: "pending" | "claimed" | "completed" | "cancelled";
  outcome?: "replied" | "no_reply" | "failed"; created_at: string; claimed_at?: string; completed_at?: string;
}
export interface TopicUpdate { title?: string; status?: TopicStatus; mode?: TopicMode; visibility?: TopicVisibility; owner?: ParticipantRef; participants?: ParticipantRef[]; project_id?: string; direct_model?: DirectModelInput; fields?: Record<string, unknown>; pinned?: boolean; archived?: boolean; }
export interface SubmitMessageInteractionResult { interaction: MessageInteraction; message: Message; reply_message?: Message; }
export interface TopicResourceLink { url: string; title?: string; message_id?: string; }
export interface TopicResource { kind: TopicResourceKind; created_at: string; file?: MessageAttachment; link?: TopicResourceLink; }
export interface TopicDecisionReference { url: string; title?: string; kind?: TopicDecisionReferenceKind; }
export interface TopicDecision {
  id: string; workspace_id: string; topic_id: string; title: string; rationale?: string; status: TopicDecisionStatus;
  decided_by: TopicDecisionActor; decided_at: string; source_topic_id?: string; source_topic_title?: string; source_message_id?: string;
  source_sequence?: number; source_kind?: TopicDecisionSourceKind; source_excerpt?: string; source_restricted?: boolean;
  references: TopicDecisionReference[]; created_by: TopicDecisionActor; created_at: string; updated_at: string;
}
export interface CreateTopicDecisionInput { title: string; rationale?: string; status?: TopicDecisionStatus; decided_by?: ParticipantRef; decided_at?: string; source_message_id?: string; source_excerpt?: string; references?: TopicDecisionReference[]; }
export type UpdateTopicDecisionInput = Partial<CreateTopicDecisionInput>;

export interface Usage { input_tokens?: number; output_tokens?: number; cache_read_tokens?: number; cache_creation_tokens?: number; completeness: "complete" | "partial" | "missing"; }
export interface RunToolCall { id?: string; name?: string; status?: string; duration_ms?: number; args_digest?: string; result_digest?: string; summary?: string; }
export interface RunFileChange { path: string; from_path?: string; added: number; removed: number; binary?: boolean; untracked?: boolean; }
export interface RunFileChanges { base?: string; reason?: RunFileChangeReason | string; items: RunFileChange[]; total_added: number; total_removed: number; truncated: boolean; sampled_files: number; }
export interface RunAttempt {
  attempt_id: string; attempt_no: number; state: "leased" | "running" | "cancelled" | "succeeded" | "failed" | "unknown" | "abandoned" | "superseded";
  daemon_instance?: string; machine_id?: string; tool: string; tool_version?: string; model?: string; config_version?: number;
  session_ref?: string; session_reuse?: "resumed" | "rebuilt" | "new"; dir_ref?: string; dir_reuse?: "resumed" | "recreated" | "new";
  context_gap?: string; prompt_prefix_hash?: string; failure_stage?: "lease" | "spawn" | "tool" | "auth" | "context" | "report" | "unknown";
  failure_reason?: string; failure_detail?: string; retryable?: boolean; continue_key?: string; usage?: Usage; tool_calls?: RunToolCall[];
  tool_call_count?: number; file_changes?: RunFileChanges; late_reports?: number; lease_expires_at?: string; last_heartbeat_at?: string;
  started_at?: string; finished_at?: string; created_at: string; duration_ms?: number;
}
export interface RunInput { id: string; message_id?: string; watermark: number; mode: "appended" | "queued"; state: "delivered" | "consumed" | "requeued"; created_at: string; consumed_at?: string; }
export const isActiveRun = (state: RunState | undefined): boolean => state === "queued" || state === "leased" || state === "running" || state === "waiting";
export interface RunArtifact {
  id: string; app_id: string; kind: "build" | "image"; state: "queued" | "running" | "succeeded" | "failed" | "cancelled" | "unknown";
  stage?: string; app_version_id?: string; commit_sha?: string; image_digest?: string; image_ref?: string; origin_run_id?: string;
  attempt?: number; created_at: string; updated_at?: string; error?: { stage?: string; code?: string; message?: string };
}
export interface Run {
  id: string; topic_id: string; round_id?: string; agent_id: string; machine_id?: string; work_item_id?: string; correlation_id?: string;
  trigger: "mention" | "direct" | "group_first" | "group_handoff" | "free" | "schedule"; input_watermark: number; origin_user_id?: string;
  config_version?: number; state: RunState; waiting_reason?: string; attempt_count?: number; current_attempt_id?: string;
  failure_stage?: string; failure_reason?: string; failure_detail?: string; retryable?: boolean; continue_key?: string;
  result_outcome?: "replied" | "no_reply"; result_message_id?: string; result_preview?: string; cancel_requested_at?: string;
  cancel_requested_by?: string; result_message?: Message; usage?: Usage; created_at: string; updated_at: string;
  attempts: RunAttempt[]; inputs?: RunInput[]; artifacts?: RunArtifact[];
}
export interface RunLogChunk { id: number; attempt_id?: string; stream: "assistant" | "tool" | "system"; content: string; created_at: string; }
export interface RunLogPage { items: RunLogChunk[]; last_id: number; has_more: boolean; }
export interface Operation {
  id: string; run_id: string; topic_id?: string; agent_id?: string; attempt_id?: string; permission_point: string; app_id?: string;
  target_resource?: string; params_digest?: string; summary_key?: string; state: OperationState; can_decide?: boolean;
  decision_blocked_reason?: string; requested_by?: string; decided_by?: string; decided_by_role?: "superadmin" | "admin" | "member";
  decided_at?: string; requested_at?: string; expires_at: string; note?: string; external_evidence?: string; result?: Record<string, unknown>;
}

// Topic, message, run, operation, and file APIs
interface MessageWrite { body_format: BodyFormat; body?: string; blocks?: MessageBlock[]; mentions?: string[]; attachment_ids?: string[]; client_message_id?: string; reply_to_message_id?: string; delivery_mode?: MessageDeliveryMode; }
interface TopicWrite { title?: string; visibility: TopicVisibility; mode: TopicMode; owner?: ParticipantRef; participants?: ParticipantRef[]; project_id?: string; group_id?: string; direct_model?: DirectModelInput; first_message: Omit<MessageWrite, "blocks" | "delivery_mode">; fields?: Record<string, unknown>; }

const cfgPath = (c: ClientConfig, suffix: string, q?: QueryParams) => workspacePath(requireWorkspace(c), withQuery(suffix, q));
const tPath = (c: ClientConfig, id: string, suffix = "", q?: QueryParams) => cfgPath(c, `/topics/${encodeSegment(id)}${suffix}`, q);
const rPath = (c: ClientConfig, id: string, suffix = "", q?: QueryParams) => cfgPath(c, `/runs/${encodeSegment(id)}${suffix}`, q);

export const listTopics = (c: ClientConfig, query: { q?: string; status?: TopicStatus; visibility?: TopicVisibility; archived?: boolean; project_id?: string; participant_id?: string; running?: boolean; parent_topic_id?: string; limit?: number; cursor?: string } = {}, s?: AbortSignal) =>
  getJson<{ items: Topic[]; next_cursor?: string; has_more: boolean }>(c, cfgPath(c, "/topics", query), s);
export const getTopic = (c: ClientConfig, id: string, s?: AbortSignal) => getJson<Topic>(c, tPath(c, id), s);
export const createTopic = (c: ClientConfig, body: TopicWrite, key?: string) => postJson<Topic>(c, cfgPath(c, "/topics"), body, { idempotencyKey: key });
export const updateTopic = (c: ClientConfig, id: string, body: TopicUpdate, ifMatch?: number) => patchJson<Topic>(c, tPath(c, id), body, { ifMatch });
export interface MessagePage { items: Message[]; after_sequence: number; has_more: boolean; }

// Only a completed scan covers withdrawn sequence numbers up to the topic watermark.
export function scannedThrough(page: MessagePage, after: number, watermark: number): number {
  return Math.max(after, page.after_sequence ?? 0, page.items.at(-1)?.sequence ?? 0, page.has_more ? 0 : watermark);
}

export const listMessages = (c: ClientConfig, id: string, o: { afterSequence?: number; toSequence?: number; limit?: number } = {}, s?: AbortSignal) =>
  getJson<MessagePage>(c, tPath(c, id, "/messages", { after_sequence: o.afterSequence, to_sequence: o.toSequence, limit: o.limit }), s);
export const getMessage = (c: ClientConfig, topicId: string, msgId: string, s?: AbortSignal) => getJson<Message>(c, tPath(c, topicId, `/messages/${encodeSegment(msgId)}`), s);
export const submitMessageInteraction = (c: ClientConfig, topicId: string, msgId: string, blockId: string, payload: Record<string, unknown>, o?: { clientMessageId?: string; idempotencyKey?: string }) =>
  postJson<SubmitMessageInteractionResult>(c, tPath(c, topicId, `/messages/${encodeSegment(msgId)}/interactions/${encodeSegment(blockId)}/submit`), { payload, ...(o?.clientMessageId ? { client_message_id: o.clientMessageId } : {}) }, { idempotencyKey: o?.idempotencyKey ?? idempotencyKey() });
export const postMessage = (c: ClientConfig, id: string, body: MessageWrite, key?: string, s?: AbortSignal) => postJson<Message>(c, tPath(c, id, "/messages"), body, { idempotencyKey: key, signal: s });
export const withdrawMessage = (c: ClientConfig, topicId: string, msgId: string, key?: string) => postJson<Message>(c, tPath(c, topicId, `/messages/${encodeSegment(msgId)}/withdraw`), undefined, { idempotencyKey: key });
export const createSubtopic = (c: ClientConfig, id: string, body: { title?: string; mode?: TopicMode; owner: ParticipantRef; participants: ParticipantRef[]; background?: string; first_message: MessageWrite; fields?: Record<string, unknown> }) =>
  postJson<Topic>(c, tPath(c, id, "/subtopics"), body);
export const startSubtopic = (c: ClientConfig, id: string) => postJson<Topic>(c, tPath(c, id, "/start"), {});
export const postConclusion = (c: ClientConfig, id: string, body: string) => postJson<Message>(c, tPath(c, id, "/conclusions"), { body });
export const listTopicWorkItems = (c: ClientConfig, id: string, s?: AbortSignal) => getJson<WorkItem[]>(c, tPath(c, id, "/work-items"), s);
export type MessageLocation = Pick<Message, "id" | "sequence">;
export const listMessageLocations = (c: ClientConfig, id: string, query: string, afterSequence: number, signal: AbortSignal) =>
  getJson<{ items: MessageLocation[]; after_sequence: number; has_more: boolean }>(c, tPath(c, id, "/messages", {
    query, view: "locations", after_sequence: afterSequence, limit: 200,
  }), signal);
export const listTopicResources = (c: ClientConfig, id: string, s?: AbortSignal) => getJson<TopicResource[]>(c, tPath(c, id, "/resources"), s);
export const listTopicDecisions = (c: ClientConfig, id: string, o: { status?: TopicDecisionStatus } = {}, s?: AbortSignal) => getJson<TopicDecision[]>(c, tPath(c, id, "/decisions", { status: o.status }), s);
export const createTopicDecision = (c: ClientConfig, id: string, body: CreateTopicDecisionInput, key?: string) => postJson<TopicDecision>(c, tPath(c, id, "/decisions"), body, { idempotencyKey: key });
export const updateTopicDecision = (c: ClientConfig, topicId: string, decId: string, body: UpdateTopicDecisionInput, key?: string) =>
  patchJson<TopicDecision>(c, tPath(c, topicId, `/decisions/${encodeSegment(decId)}`), body, { idempotencyKey: key });
export const deleteTopicDecision = (c: ClientConfig, topicId: string, decId: string, key?: string) =>
  deleteJson<void>(c, tPath(c, topicId, `/decisions/${encodeSegment(decId)}`), { idempotencyKey: key });
export const cancelTopicResponses = (c: ClientConfig, id: string) => postJson<{ cancel_requested: boolean }>(c, tPath(c, id, "/cancel"));

export const getRun = (c: ClientConfig, id: string, s?: AbortSignal) => getJson<Run>(c, rPath(c, id), s);
export const cancelRun = (c: ClientConfig, id: string) => postJson<{ run: Run; settled: boolean }>(c, rPath(c, id, "/cancel"));
export const retryRun = (c: ClientConfig, id: string) => postJson<{ run: Run }>(c, rPath(c, id, "/retry"));
export const listTopicRuns = (c: ClientConfig, topicId: string, limit = 30, s?: AbortSignal, beforeId?: string) => getJson<Run[]>(c, tPath(c, topicId, "/runs", { limit, before_id: beforeId }), s);
export const listRunLogs = (c: ClientConfig, id: string, o: { after?: number; tail?: boolean; limit?: number } = {}, s?: AbortSignal) =>
  getJson<RunLogPage>(c, rPath(c, id, "/logs", { tail: o.tail ? "1" : undefined, after: positiveInt(o.after), limit: positiveInt(o.limit) }), s);
export const listOperations = (c: ClientConfig, id: string, s?: AbortSignal) => getJson<Operation[]>(c, rPath(c, id, "/operations"), s);
export const decideOperation = (c: ClientConfig, opId: string, decision: "approved" | "rejected", paramsDigest?: string, note?: string) =>
  postJson<Operation>(c, cfgPath(c, `/operations/${encodeSegment(opId)}/decision`), { decision, params_digest: paramsDigest, note });

export async function streamRunLogs(
  config: ClientConfig, runId: string,
  options: { after: number; signal: AbortSignal; onChunk: (chunk: RunLogChunk) => void; onReset?: (reason: string) => void; fetchImpl?: typeof fetch },
): Promise<void> {
  const res = await (options.fetchImpl ?? fetch)(`${baseUrl(config)}${rPath(config, runId, "/logs/stream", { after: Math.max(0, options.after) })}`, {
    method: "GET", headers: authHeaders(config.token, { Accept: "text/event-stream" }), signal: options.signal,
  });
  if (!res.ok) throw (await parseResponseFailure(res)) ?? new Error(`run log stream failed: ${res.status}`);
  if (!res.body) return;
  await readSseBody(res.body, (frames) => {
    for (const f of frames) {
      if (f.event === "chunk") { try { options.onChunk(JSON.parse(f.data) as RunLogChunk); } catch { /* Ignore */ } }
      else if (f.event === "stream.reset") {
        let reason = "unknown";
        try { const p = JSON.parse(f.data) as { reason?: unknown }; if (typeof p.reason === "string") reason = p.reason; } catch { /* Ignore */ }
        options.onReset?.(reason);
      }
    }
  });
}

interface UploadedFile { id: string; workspace_id?: string; name: string; content_type?: string; size_bytes?: number; checksum?: string; created_at?: string; }
export async function uploadFile(config: ClientConfig, file: File, key?: string): Promise<UploadedFile> {
  const form = new FormData();
  form.append("file", file, file.name);
  const res = await fetch(`${baseUrl(config)}${cfgPath(config, "/files")}`, {
    method: "POST", headers: authHeaders(config.token, { Accept: "application/json", "Idempotency-Key": key ?? idempotencyKey() }), body: form,
  });
  if (!res.ok) throw (await parseResponseFailure(res)) ?? new Error(`upload_failed_${res.status}`);
  return (await res.json()) as UploadedFile;
}
export async function fetchFileBlob(config: ClientConfig, fileId: string, signal?: AbortSignal): Promise<Blob> {
  return loadFileBlob(config, fileId, async () => {
    const res = await fetch(`${baseUrl(config)}${cfgPath(config, `/files/${encodeSegment(fileId)}/content`)}`, { headers: authHeaders(config.token), signal });
    if (!res.ok) throw (await parseResponseFailure(res)) ?? new Error(`download_failed_${res.status}`);
    return res.blob();
  });
}
export async function downloadFile(config: ClientConfig, fileId: string, name: string): Promise<void> {
  triggerBlobDownload(await fetchFileBlob(config, fileId), name);
}
