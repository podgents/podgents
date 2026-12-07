import { request, type ClientConfig } from "./api";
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
  | "webhook";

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
  active_run_id?: string;
  active_run_started_at?: string;
  active_wakeup_source?: BotWakeupSource | "";
  last_wake_at?: string;
  last_wake_status?: BotWakeupStatus | "";
  memory_bytes: number;
  memory_max_bytes: number;
  browser_session: string;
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
export const DEFAULT_MEMORY_MAX_BYTES = 8192;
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
