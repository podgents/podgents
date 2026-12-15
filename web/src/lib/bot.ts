import { baseUrl, request, type ClientConfig } from "./api";
import { ApiFailure, parseApiFailure } from "./errors";
import type { BotVirtualDesktopSummary } from "./vdesktop";
import { listBotWorkflows, type Workflow } from "./workflows";

/**
 * Always-on Bot mode API client and contract types.
 *
 * Mirrors `server/internal/bot/model.go` and `/api/v1/workspaces/{workspace_id}/agents/{agent_id}/bot*`.
 */

export type BotState =
  | "disabled"
  | "offline"
  | "working"
  | "queued"
  | "needs_you"
  | "budget_reached"
  | "paused"
  | "sleeping";

export type BotWakeupSource =
  | "followup"
  | "routine"
  | "heartbeat"
  | "alert"
  | "manual_wake"
  | "watcher"
  | "webhook"
  | "takeover";

export type BotWakeupStatus =
  | "scheduled"
  | "queued"
  | "running"
  | "completed"
  | "silent"
  | "skipped_quiet_hours"
  | "skipped_budget"
  | "skipped_done"
  | "skipped_unchanged"
  | "skipped_filtered"
  | "failed"
  | "cancelled";

export type BotWatcherKind = "http" | "command" | "file";

export type BotFieldFilterOp = "equals" | "contains";

export type BotTodoStatus = "open" | "done" | "cancelled";

export type BotMemoryKind = "semantic" | "episodic" | "procedural";

export type BotMemoryStatus = "active" | "superseded" | "archived";

export type BotDotTone = "ok" | "run" | "warn" | "idle" | "off" | "err";

export interface BotSummary {
  enabled: boolean;
  autonomy_paused: boolean;
  state: BotState;
  home_topic_id?: string;
  next_wake_at?: string;
}

export interface BotQuietHours {
  enabled: boolean;
  start: string;
  end: string;
  timezone: string;
}

export interface BotConfig {
  agent_id: string;
  workspace_id: string;
  configured: boolean;
  enabled: boolean;
  autonomy_paused: boolean;
  delegated_by?: string;
  delegated_by_name?: string;
  home_topic_id?: string;
  wake_slot_id: string;
  quiet_hours: BotQuietHours;
  daily_wake_limit: number;
  daily_token_budget: number;
  min_wake_interval_seconds: number;
  heartbeat_enabled: boolean;
  heartbeat_interval_minutes: number;
  heartbeat_prompt: string;
  desktop_preference?: BotDesktopPreference;
  desktop_source?: BotDesktopSource;
  desktop_machine_id?: string;
  next_heartbeat_at?: string;
  version: number;
  created_at?: string;
  updated_at?: string;
}

export interface BotStatus {
  state: BotState;
  next_wake_at?: string;
  today_wake_count: number;
  today_token_usage: number;
  open_todo_count: number;
  pending_followup_count: number;
  routine_count: number;
  watcher_count?: number;
  webhook_count?: number;
  today_zero_token_skips?: number;
  pending_approval_count: number;
  pending_takeover_count?: number;
  active_takeover_id?: string;
  active_takeover_status?: BotTakeoverStatus | "";
  active_run_id?: string;
  active_run_topic_id?: string;
  active_run_topic_title?: string;
  active_run_started_at?: string;
  active_wakeup_source?: BotWakeupSource | "";
  last_wake_at?: string;
  last_wake_status?: BotWakeupStatus | "";
  memory_bytes: number;
  memory_max_bytes: number;
  memory_entry_count?: number;
  browser_session: string;
  virtual_desktop?: BotVirtualDesktopSummary;
}

export interface BotView extends BotConfig {
  status: BotStatus;
}

export interface BotUpdateInput {
  enabled?: boolean;
  autonomy_paused?: boolean;
  delegated_by?: string;
  wake_slot_id?: string;
  quiet_hours?: BotQuietHours;
  daily_wake_limit?: number;
  daily_token_budget?: number;
  min_wake_interval_seconds?: number;
  heartbeat_enabled?: boolean;
  heartbeat_interval_minutes?: number;
  heartbeat_prompt?: string;
  desktop_preference?: BotDesktopPreference;
  desktop_source?: BotDesktopSource;
  desktop_machine_id?: string;
}

export type BotDesktopPreference = "host_first" | "virtual_first" | "virtual_only";
export type BotDesktopSource = "auto" | "local" | "pool";

export const DEFAULT_DESKTOP_PREFERENCE: BotDesktopPreference = "host_first";
export const DEFAULT_DESKTOP_SOURCE: BotDesktopSource = "auto";
export const VIRTUAL_DESKTOP_STAGE_SESSION = "vdesktop";
export const HOST_DESKTOP_STAGE_SESSION = "desktop";

/** Reports whether a stage session name targets either the local virtual desktop or a remote pool instance. */
export function isVirtualDesktopStageSession(sessionName?: string | null): boolean {
  const s = (sessionName ?? "").trim();
  return s === VIRTUAL_DESKTOP_STAGE_SESSION || s.startsWith("vdesktop-");
}

/** Reports whether a stage session name targets the machine's host OS desktop. */
export function isHostDesktopStageSession(sessionName?: string | null): boolean {
  return (sessionName ?? "").trim() === HOST_DESKTOP_STAGE_SESSION;
}

/** Reports whether a machine exposes a host OS desktop surface alongside browser and virtual surfaces. */
export function supportsHostDesktopSurface(
  machine?: { kind?: string; os?: string; owner_user_id?: string } | null,
  options?: {
    isOfficial?: boolean;
    isOtherUsersDesktop?: boolean;
    hasLocalDesktopSession?: boolean;
  },
): boolean {
  if (options?.isOfficial || options?.isOtherUsersDesktop) return false;
  if (options?.hasLocalDesktopSession) return true;
  if (!machine) return false;
  if (machine.kind === "desktop") return true;
  const os = (machine.os ?? "").toLowerCase();
  return os === "darwin" || os === "windows";
}

export interface BotWakeInput {
  prompt?: string;
  slot_id?: string;
}

export interface BotMemory {
  workspace_id: string;
  agent_id: string;
  content: string;
  size_bytes: number;
  max_bytes: number;
  remaining_bytes: number;
  version: number;
  updated_by_kind?: string;
  updated_by_id?: string;
  updated_at?: string;
}

export interface BotMemoryEntry {
  id: string;
  workspace_id: string;
  agent_id: string;
  kind: BotMemoryKind;
  summary: string;
  content: string;
  tags: string[];
  importance: number;
  pinned: boolean;
  status: BotMemoryStatus;
  superseded_by?: string;
  recall_count: number;
  last_recalled_at?: string;
  retention: number;
  source_kind: string;
  source_id?: string;
  source_topic_id?: string;
  source_run_id?: string;
  provenance?: string;
  has_embedding: boolean;
  version: number;
  created_at: string;
  updated_at: string;
  archived_at?: string;
}

export interface BotMemoryEntryFilter {
  kind?: BotMemoryKind | "all";
  status?: BotMemoryStatus | "all";
  tag?: string;
  pinned?: boolean;
  q?: string;
  limit?: number;
}

export interface BotMemoryEntryCreateInput {
  kind?: BotMemoryKind;
  summary: string;
  content: string;
  tags?: string[];
  importance?: number;
  pinned?: boolean;
  supersedes_id?: string;
  source_topic_id?: string;
}

export interface BotMemoryEntryUpdateInput {
  kind?: BotMemoryKind;
  summary?: string;
  content?: string;
  tags?: string[];
  importance?: number;
  pinned?: boolean;
  status?: "active" | "archived";
}

export interface BotMemoryRecallInput {
  query?: string;
  kind?: BotMemoryKind | "all";
  tags?: string[];
  limit?: number;
  include_archived?: boolean;
  reinforce?: boolean;
}

export interface BotMemoryRecallItem {
  entry: BotMemoryEntry;
  score: number;
  relevance: number;
  retention: number;
  salience: number;
}

export interface BotMemoryRecallResult {
  query: string;
  mode: "lexical" | "hybrid" | "salience";
  candidate_count: number;
  items: BotMemoryRecallItem[];
}

export interface BotMemoryConsolidateResult {
  archived_count: number;
  superseded_count: number;
  distilled_count: number;
  distilled_ids?: string[];
}

export interface BotTodo {
  id: string;
  workspace_id: string;
  agent_id: string;
  title: string;
  note: string;
  status: BotTodoStatus;
  due_at?: string;
  follow_up_at?: string;
  created_by_kind: string;
  created_by_id: string;
  version: number;
  created_at: string;
  updated_at: string;
}

export interface BotTodoCreateInput {
  title: string;
  note?: string;
  due_at?: string;
  follow_up_at?: string;
}

export interface BotTodoUpdateInput {
  title?: string;
  note?: string;
  status?: BotTodoStatus;
  due_at?: string;
  clear_due_at?: boolean;
  follow_up_at?: string;
  clear_follow_up_at?: boolean;
}

export interface BotWakeup {
  id: string;
  workspace_id: string;
  agent_id: string;
  source: BotWakeupSource;
  source_id?: string;
  provenance?: string;
  todo_id?: string;
  prompt: string;
  slot_id?: string;
  scheduled_at: string;
  status: BotWakeupStatus;
  run_id?: string;
  work_item_id?: string;
  reason?: string;
  created_at: string;
  finished_at?: string;
}

export interface BotFollowupCreateInput {
  prompt: string;
  scheduled_at?: string;
  in_seconds?: number;
  todo_id?: string;
  slot_id?: string;
}

export interface BotWakeupFilter {
  source?: BotWakeupSource;
  status?: BotWakeupStatus;
  limit?: number;
}

export interface BotFieldFilter {
  path: string;
  op: BotFieldFilterOp;
  value: string;
}

export interface BotWatcherFilter {
  keywords?: string[];
  field_filters?: BotFieldFilter[];
}

export interface BotWatcherConfig {
  method?: "GET" | "HEAD";
  headers?: Record<string, string>;
  cwd?: string;
  timeout_seconds?: number;
}

export interface BotWatcher {
  id: string;
  workspace_id: string;
  agent_id: string;
  name: string;
  kind: BotWatcherKind;
  target: string;
  config: BotWatcherConfig;
  filter: BotWatcherFilter;
  prompt: string;
  slot_id?: string;
  interval_minutes: number;
  enabled: boolean;
  last_digest?: string;
  last_checked_at?: string;
  last_changed_at?: string;
  last_error?: string;
  next_check_at?: string;
  skip_unchanged_count: number;
  skip_filtered_count: number;
  trigger_count: number;
  version: number;
  created_at: string;
  updated_at: string;
}

export interface BotWatcherCreateInput {
  name: string;
  kind: BotWatcherKind;
  target: string;
  config?: BotWatcherConfig;
  filter?: BotWatcherFilter;
  prompt?: string;
  slot_id?: string;
  interval_minutes?: number;
  enabled?: boolean;
}

export interface BotWatcherUpdateInput {
  name?: string;
  target?: string;
  config?: BotWatcherConfig;
  filter?: BotWatcherFilter;
  prompt?: string;
  slot_id?: string;
  interval_minutes?: number;
  enabled?: boolean;
}

export interface BotWatcherRunResult {
  status: string;
  changed: boolean;
  digest?: string;
  diff?: string;
  reason?: string;
  error?: string;
  wakeup_id?: string;
  watcher: BotWatcher;
}

export interface BotWebhook {
  id: string;
  workspace_id: string;
  agent_id: string;
  name: string;
  ingest_path?: string;
  webhook_url?: string;
  secret_version: number;
  event_types: string[];
  keywords: string[];
  field_filters: BotFieldFilter[];
  prompt: string;
  slot_id?: string;
  enabled: boolean;
  last_received_at?: string;
  last_triggered_at?: string;
  skip_filtered_count: number;
  trigger_count: number;
  version: number;
  created_at: string;
  updated_at: string;
}

export interface BotWebhookWithSecret extends BotWebhook {
  secret: string;
}

export interface BotWebhookCreateInput {
  name: string;
  event_types?: string[];
  keywords?: string[];
  field_filters?: BotFieldFilter[];
  prompt?: string;
  slot_id?: string;
  enabled?: boolean;
}

export interface BotWebhookUpdateInput {
  name?: string;
  event_types?: string[];
  keywords?: string[];
  field_filters?: BotFieldFilter[];
  prompt?: string;
  slot_id?: string;
  enabled?: boolean;
}

export interface BotWebhookTestInput {
  event_type?: string;
  payload?: unknown;
}

export interface BotWebhookDeliveryResult {
  status: string;
  reason?: string;
  wakeup_id?: string;
  delivery_id?: string;
  event_type?: string;
  signature_verified?: boolean;
}

export type BotTakeoverStatus =
  | "pending"
  | "in_control"
  | "completed"
  | "skipped"
  | "expired"
  | "cancelled";

export interface BotTakeover {
  id: string;
  workspace_id: string;
  agent_id: string;
  topic_id: string;
  run_id?: string;
  message_id?: string;
  reason: string;
  target_url?: string;
  session_name: string;
  status: BotTakeoverStatus;
  controller_user_id?: string;
  controller_name?: string;
  resolved_by_user_id?: string;
  resolved_by_name?: string;
  note?: string;
  resume_wakeup_id?: string;
  created_by_kind: string;
  created_by_id?: string;
  origin_user_id?: string;
  version: number;
  expires_at: string;
  taken_over_at?: string;
  resolved_at?: string;
  created_at: string;
  updated_at: string;
}

export interface BotTakeoverCreateInput {
  reason: string;
  target_url?: string;
  session_name?: string;
  topic_id?: string;
  expires_in_seconds?: number;
}

export interface BotTakeoverResolveInput {
  note?: string;
}

export interface BotTakeoverFilter {
  status?: BotTakeoverStatus | "active" | "all";
  topic_id?: string;
  limit?: number;
}

export type BotStageStreamState =
  | "waiting_daemon"
  | "waiting_session"
  | "live"
  | "stopped"
  | "error";

export interface BotStageController {
  user_id: string;
  user_name?: string;
  viewer_id?: string;
  takeover_id?: string;
  acquired_at: string;
}

export interface BotStageStatus {
  supported: boolean;
  reason?: string;
  machine_id?: string;
  machine_name?: string;
  session_id?: string;
  session_name: string;
  stream_state: BotStageStreamState;
  streaming: boolean;
  viewer_count: number;
  has_frame: boolean;
  frame_url?: string;
  frame_title?: string;
  frame_width?: number;
  frame_height?: number;
  frame_at?: string;
  controller: BotStageController | null;
}

export interface BotStageTicketInput {
  session_name?: string;
  takeover_id?: string;
  max_fps?: number;
  max_width?: number;
  quality?: number;
}

export interface BotStageTicket {
  ticket: string;
  websocket_path: string;
  session_name: string;
  machine_id: string;
  machine_name?: string;
  takeover_id?: string;
}

export interface BotStageFrame {
  seq: number;
  data: string;
  content_type: string;
  width: number;
  height: number;
  url?: string;
  title?: string;
  source?: "stream" | "screenshot";
  captured_at: string;
}

export interface BotStageInputMouse {
  type: "input_mouse";
  event_type: "mousePressed" | "mouseReleased" | "mouseMoved" | "mouseWheel";
  x: number;
  y: number;
  button?: "left" | "middle" | "right";
  click_count?: number;
  delta_x?: number;
  delta_y?: number;
  modifiers?: number;
}

export interface BotStageInputKeyboard {
  type: "input_keyboard";
  event_type: "keyDown" | "keyUp" | "char";
  key?: string;
  code?: string;
  text?: string;
  modifiers?: number;
}

export type BotStageInput = BotStageInputMouse | BotStageInputKeyboard;

export const MIN_WATCHER_INTERVAL_MINUTES = 5;
export const MAX_WATCHER_INTERVAL_MINUTES = 1440;
export const DEFAULT_WATCHER_INTERVAL_MINUTES = 15;

export const DEFAULT_DAILY_WAKE_LIMIT = 48;
export const MAX_DAILY_WAKE_LIMIT = 10000;
export const DEFAULT_MIN_WAKE_INTERVAL_SECONDS = 60;
export const MAX_MIN_WAKE_INTERVAL_SECONDS = 86400;
export const DEFAULT_HEARTBEAT_INTERVAL_MINUTES = 60;
export const MIN_HEARTBEAT_INTERVAL_MINUTES = 5;
export const MAX_HEARTBEAT_INTERVAL_MINUTES = 10080;
export const DEFAULT_MEMORY_MAX_BYTES = 32768;
export const DEFAULT_QUIET_START = "22:00";
export const DEFAULT_QUIET_END = "08:00";

const textEncoder = typeof TextEncoder !== "undefined" ? new TextEncoder() : null;

/** Computes the exact UTF-8 byte length matching the server's memory byte budget. */
export function utf8ByteLength(text: string): number {
  if (textEncoder) return textEncoder.encode(text).length;
  return unescape(encodeURIComponent(text)).length;
}

/** Formats a byte count compactly for the memory capacity bar. */
export function formatBytesCompact(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  return `${kb >= 10 || Number.isInteger(kb) ? Math.round(kb) : kb.toFixed(1)} KB`;
}

/** Maps a derived Bot state to its semantic status-dot tone. */
export function botStateTone(state: BotState): BotDotTone {
  switch (state) {
    case "working":
    case "queued":
      return "run";
    case "needs_you":
    case "budget_reached":
      return "warn";
    case "paused":
      return "idle";
    case "sleeping":
      return "ok";
    case "offline":
    case "disabled":
    default:
      return "off";
  }
}

/** Reports whether a wakeup ended by skipping autonomous execution. */
export function isSkippedWakeup(status: BotWakeupStatus): boolean {
  return (
    status === "skipped_quiet_hours" ||
    status === "skipped_budget" ||
    status === "skipped_done" ||
    status === "skipped_unchanged" ||
    status === "skipped_filtered"
  );
}

/** Formats a watcher interval in minutes compactly (e.g. 15m, 1h, 24h). */
export function formatWatcherInterval(minutes: number): string {
  if (minutes >= 60 && minutes % 60 === 0) return `${minutes / 60}h`;
  return `${minutes}m`;
}

/** Sends `If-Match` only when the resource already has a persisted version (>= 1). */
function ifMatchOf(version?: number): number | undefined {
  return typeof version === "number" && Number.isInteger(version) && version >= 1 ? version : undefined;
}

function botPath(workspaceId: string, agentId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/agents/${encodeURIComponent(agentId)}/bot${suffix}`;
}

export function getBot(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return request<BotView>(config, botPath(workspaceId, agentId), { signal });
}

export function updateBot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotUpdateInput,
  version?: number,
) {
  return request<BotView>(config, botPath(workspaceId, agentId), {
    method: "PATCH",
    body,
    ifMatch: ifMatchOf(version),
  });
}

export function enableBot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: BotUpdateInput,
  version?: number,
) {
  return request<BotView>(config, botPath(workspaceId, agentId, "/enable"), {
    method: "POST",
    body,
    ifMatch: ifMatchOf(version),
  });
}

export function disableBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return request<BotView>(config, botPath(workspaceId, agentId, "/disable"), {
    method: "POST",
    ifMatch: ifMatchOf(version),
  });
}

export function pauseBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return request<BotView>(config, botPath(workspaceId, agentId, "/pause"), {
    method: "POST",
    ifMatch: ifMatchOf(version),
  });
}

export function resumeBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return request<BotView>(config, botPath(workspaceId, agentId, "/resume"), {
    method: "POST",
    ifMatch: ifMatchOf(version),
  });
}

export function wakeBot(config: ClientConfig, workspaceId: string, agentId: string, body?: BotWakeInput) {
  return request<BotWakeup>(config, botPath(workspaceId, agentId, "/wake"), {
    method: "POST",
    body,
  });
}

export function getBotMemory(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return request<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), { signal });
}

export function setBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  content: string,
  version?: number,
) {
  return request<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), {
    method: "PUT",
    body: { content },
    ifMatch: ifMatchOf(version),
  });
}

export function appendBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  content: string,
  version?: number,
) {
  return request<BotMemory>(config, botPath(workspaceId, agentId, "/memory/append"), {
    method: "POST",
    body: { content },
    ifMatch: ifMatchOf(version),
  });
}

export function clearBotMemory(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return request<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), {
    method: "DELETE",
    ifMatch: ifMatchOf(version),
  });
}

export function listBotMemoryEntries(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotMemoryEntryFilter,
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.kind) params.set("kind", filter.kind);
  if (filter?.status) params.set("status", filter.status);
  if (filter?.tag) params.set("tag", filter.tag);
  if (filter?.pinned !== undefined) params.set("pinned", String(filter.pinned));
  if (filter?.q) params.set("q", filter.q);
  if (filter?.limit && filter.limit > 0) params.set("limit", String(filter.limit));
  const query = params.toString() ? `?${params.toString()}` : "";
  return request<BotMemoryEntry[]>(config, botPath(workspaceId, agentId, `/memory/entries${query}`), { signal });
}

export function createBotMemoryEntry(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotMemoryEntryCreateInput,
) {
  return request<BotMemoryEntry>(config, botPath(workspaceId, agentId, "/memory/entries"), {
    method: "POST",
    body,
  });
}

export function updateBotMemoryEntry(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  entryId: string,
  body: BotMemoryEntryUpdateInput,
  version?: number,
) {
  return request<BotMemoryEntry>(
    config,
    botPath(workspaceId, agentId, `/memory/entries/${encodeURIComponent(entryId)}`),
    {
      method: "PATCH",
      body,
      ifMatch: ifMatchOf(version),
    },
  );
}

export function deleteBotMemoryEntry(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  entryId: string,
) {
  return request<void>(config, botPath(workspaceId, agentId, `/memory/entries/${encodeURIComponent(entryId)}`), {
    method: "DELETE",
  });
}

export function recallBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotMemoryRecallInput,
  signal?: AbortSignal,
) {
  return request<BotMemoryRecallResult>(config, botPath(workspaceId, agentId, "/memory/recall"), {
    method: "POST",
    body,
    signal,
  });
}

export function consolidateBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: { distill?: boolean },
) {
  return request<BotMemoryConsolidateResult>(config, botPath(workspaceId, agentId, "/memory/consolidate"), {
    method: "POST",
    body: body ?? {},
  });
}

export function listBotTodos(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  status?: BotTodoStatus,
  signal?: AbortSignal,
) {
  const query = status ? `?status=${encodeURIComponent(status)}` : "";
  return request<BotTodo[]>(config, botPath(workspaceId, agentId, `/todos${query}`), { signal });
}

export function createBotTodo(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotTodoCreateInput,
) {
  return request<BotTodo>(config, botPath(workspaceId, agentId, "/todos"), {
    method: "POST",
    body,
  });
}

export function updateBotTodo(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  todoId: string,
  body: BotTodoUpdateInput,
  version?: number,
) {
  return request<BotTodo>(config, botPath(workspaceId, agentId, `/todos/${encodeURIComponent(todoId)}`), {
    method: "PATCH",
    body,
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotTodo(config: ClientConfig, workspaceId: string, agentId: string, todoId: string) {
  return request<void>(config, botPath(workspaceId, agentId, `/todos/${encodeURIComponent(todoId)}`), {
    method: "DELETE",
  });
}

export function listBotFollowups(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  options?: { status?: BotWakeupStatus; limit?: number },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (options?.status) params.set("status", options.status);
  if (options?.limit && options.limit > 0) params.set("limit", String(options.limit));
  const query = params.toString() ? `?${params.toString()}` : "";
  return request<BotWakeup[]>(config, botPath(workspaceId, agentId, `/followups${query}`), { signal });
}

export function createBotFollowup(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotFollowupCreateInput,
) {
  return request<BotWakeup>(config, botPath(workspaceId, agentId, "/followups"), {
    method: "POST",
    body,
  });
}

export function cancelBotFollowup(config: ClientConfig, workspaceId: string, agentId: string, wakeupId: string) {
  return request<BotWakeup>(config, botPath(workspaceId, agentId, `/followups/${encodeURIComponent(wakeupId)}`), {
    method: "DELETE",
  });
}

export function listBotWakeups(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotWakeupFilter,
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.source) params.set("source", filter.source);
  if (filter?.status) params.set("status", filter.status);
  if (filter?.limit && filter.limit > 0) params.set("limit", String(filter.limit));
  const query = params.toString() ? `?${params.toString()}` : "";
  return request<BotWakeup[]>(config, botPath(workspaceId, agentId, `/wakeups${query}`), { signal });
}

export function listBotRoutines(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
): Promise<Workflow[]> {
  return listBotWorkflows(config, workspaceId, agentId, signal);
}

export function listBotWatchers(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
) {
  return request<BotWatcher[]>(config, botPath(workspaceId, agentId, "/watchers"), { signal });
}

export function createBotWatcher(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotWatcherCreateInput,
) {
  return request<BotWatcher>(config, botPath(workspaceId, agentId, "/watchers"), {
    method: "POST",
    body,
  });
}

export function updateBotWatcher(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  watcherId: string,
  body: BotWatcherUpdateInput,
  version?: number,
) {
  return request<BotWatcher>(config, botPath(workspaceId, agentId, `/watchers/${encodeURIComponent(watcherId)}`), {
    method: "PATCH",
    body,
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotWatcher(config: ClientConfig, workspaceId: string, agentId: string, watcherId: string) {
  return request<void>(config, botPath(workspaceId, agentId, `/watchers/${encodeURIComponent(watcherId)}`), {
    method: "DELETE",
  });
}

export function runBotWatcher(config: ClientConfig, workspaceId: string, agentId: string, watcherId: string) {
  return request<BotWatcherRunResult>(
    config,
    botPath(workspaceId, agentId, `/watchers/${encodeURIComponent(watcherId)}/run`),
    { method: "POST" },
  );
}

export function listBotWebhooks(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
) {
  return request<BotWebhook[]>(config, botPath(workspaceId, agentId, "/webhooks"), { signal });
}

export function createBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotWebhookCreateInput,
) {
  return request<BotWebhookWithSecret>(config, botPath(workspaceId, agentId, "/webhooks"), {
    method: "POST",
    body,
  });
}

export function updateBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  webhookId: string,
  body: BotWebhookUpdateInput,
  version?: number,
) {
  return request<BotWebhook>(config, botPath(workspaceId, agentId, `/webhooks/${encodeURIComponent(webhookId)}`), {
    method: "PATCH",
    body,
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotWebhook(config: ClientConfig, workspaceId: string, agentId: string, webhookId: string) {
  return request<void>(config, botPath(workspaceId, agentId, `/webhooks/${encodeURIComponent(webhookId)}`), {
    method: "DELETE",
  });
}

export function rotateBotWebhookSecret(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  webhookId: string,
) {
  return request<BotWebhookWithSecret>(
    config,
    botPath(workspaceId, agentId, `/webhooks/${encodeURIComponent(webhookId)}/rotate-secret`),
    { method: "POST" },
  );
}

export function testBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  webhookId: string,
  body?: BotWebhookTestInput,
) {
  return request<BotWebhookDeliveryResult>(
    config,
    botPath(workspaceId, agentId, `/webhooks/${encodeURIComponent(webhookId)}/test`),
    { method: "POST", body },
  );
}

export function listBotTakeovers(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotTakeoverFilter,
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (filter?.status) query.set("status", filter.status);
  if (filter?.topic_id) query.set("topic_id", filter.topic_id);
  if (filter?.limit && filter.limit > 0) query.set("limit", String(filter.limit));
  const suffix = query.toString() ? `/takeovers?${query.toString()}` : "/takeovers";
  return request<BotTakeover[]>(config, botPath(workspaceId, agentId, suffix), { signal });
}

export function listTopicTakeovers(
  config: ClientConfig,
  workspaceId: string,
  topicId: string,
  filter?: Omit<BotTakeoverFilter, "topic_id">,
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (filter?.status) query.set("status", filter.status);
  if (filter?.limit && filter.limit > 0) query.set("limit", String(filter.limit));
  const suffix = query.toString() ? `/takeovers?${query.toString()}` : "/takeovers";
  return request<BotTakeover[]>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/topics/${encodeURIComponent(topicId)}${suffix}`,
    { signal },
  );
}

export function requestBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotTakeoverCreateInput,
) {
  return request<BotTakeover>(config, botPath(workspaceId, agentId, "/takeovers"), {
    method: "POST",
    body,
  });
}

export function startBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
) {
  return request<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeURIComponent(takeoverId)}/start`),
    { method: "POST" },
  );
}

export function releaseBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
) {
  return request<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeURIComponent(takeoverId)}/release`),
    { method: "POST" },
  );
}

export function completeBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return request<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeURIComponent(takeoverId)}/complete`),
    { method: "POST", body },
  );
}

export function skipBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return request<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeURIComponent(takeoverId)}/skip`),
    { method: "POST", body },
  );
}

export function cancelBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return request<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeURIComponent(takeoverId)}/cancel`),
    { method: "POST", body },
  );
}

export function getBotStageStatus(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  params?: { session_name?: string; takeover_id?: string },
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (params?.session_name) query.set("session_name", params.session_name);
  if (params?.takeover_id) query.set("takeover_id", params.takeover_id);
  const suffix = query.toString() ? `/stage?${query.toString()}` : "/stage";
  return request<BotStageStatus>(config, botPath(workspaceId, agentId, suffix), { signal });
}

export function createBotStageTicket(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: BotStageTicketInput,
  signal?: AbortSignal,
) {
  return request<BotStageTicket>(config, botPath(workspaceId, agentId, "/stage/tickets"), {
    method: "POST",
    body: body ?? {},
    signal,
  });
}

/** Builds the WebSocket URL for the remote stage relay with its short-lived signed ticket. */
export function botStageWebSocketUrl(config: ClientConfig, path: string, ticket: string): string {
  const root = baseUrl(config) || (typeof window !== "undefined" ? window.location.origin : "");
  const parsed = new URL(root);
  const scheme = parsed.protocol === "https:" ? "wss" : "ws";
  const prefix = parsed.pathname.replace(/\/+$/, "");
  return `${scheme}://${parsed.host}${prefix}${path}?ticket=${encodeURIComponent(ticket)}`;
}

function parseFilenameFromDisposition(header: string | null, fallback: string): string {
  if (!header) return fallback;
  const star = /filename\*=UTF-8''([^;]+)/i.exec(header);
  if (star?.[1]) {
    try {
      return decodeURIComponent(star[1].trim());
    } catch {
      /* Fall back to quoted filename below. */
    }
  }
  const plain = /filename="([^"]+)"/i.exec(header);
  return plain?.[1]?.trim() || fallback;
}

/** Requests the current authorized remote stage frame as a binary JPEG download and triggers saving. */
export async function downloadBotStageScreenshot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: { session_name?: string; takeover_id?: string; fresh?: boolean },
): Promise<string> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    Accept: "image/jpeg, image/png, application/json",
  };
  if (config.token) headers["Authorization"] = `Bearer ${config.token}`;
  const response = await fetch(`${baseUrl(config)}${botPath(workspaceId, agentId, "/stage/screenshot")}`, {
    method: "POST",
    headers,
    body: JSON.stringify(body ?? {}),
  });
  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    const parsed = parseApiFailure(payload);
    if (parsed) throw parsed;
    throw new ApiFailure({
      code: "unavailable",
      message_key: "error.unavailable",
      retryable: true,
      schema_version: "v1",
      details: { status: response.status },
    });
  }
  const blob = await response.blob();
  const fallback = `bot-stage-${body?.session_name || "frame"}.jpg`;
  const filename = parseFilenameFromDisposition(response.headers.get("Content-Disposition"), fallback);
  if (typeof window !== "undefined" && typeof document !== "undefined") {
    const objectUrl = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = objectUrl;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
  }
  return filename;
}

/** Safely returns true only for http/https URLs suitable for opening in a new tab. */
export function isSafeHttpUrl(raw: string | undefined): boolean {
  if (!raw) return false;
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

/** Formats a URL down to a compact host + short path for inline chips and address pills. */
export function compactUrlLabel(raw: string | undefined): string {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return "";
  try {
    const parsed = new URL(trimmed);
    const host = parsed.hostname.replace(/^www\./i, "");
    const path = parsed.pathname && parsed.pathname !== "/" ? parsed.pathname : "";
    const combined = host + path;
    return combined.length > 48 ? `${combined.slice(0, 47)}…` : combined;
  } catch {
    return trimmed.replace(/^https?:\/\//i, "").slice(0, 48);
  }
}
