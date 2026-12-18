import {
  authHeaders, baseUrl, deleteJson, encodeSegment, getJson, parseResponseFailure, patchJson,
  positiveInt, postJson, putJson, triggerBlobDownload, withQuery, workspacePath, wsGet,
  type ClientConfig, type QueryParams,
} from "./api";
import { ApiFailure } from "./errors";
import type { BotVirtualDesktopSummary } from "./vdesktop";
import { listBotWorkflows, type Workflow } from "./workflows";

/** Bot lifecycle, memory, todos, wakeups, watchers, webhooks, takeovers, remote stage, and APIs. */

export type BotState = "disabled" | "offline" | "working" | "queued" | "needs_you" | "budget_reached" | "paused" | "sleeping";
export type BotWakeupSource = "followup" | "routine" | "heartbeat" | "alert" | "manual_wake" | "watcher" | "webhook" | "takeover";
export type BotWakeupStatus = "scheduled" | "queued" | "running" | "completed" | "silent" | "skipped_quiet_hours" | "skipped_budget" | "skipped_done" | "skipped_unchanged" | "skipped_filtered" | "failed" | "cancelled";
export type BotTodoStatus = "open" | "done" | "cancelled";
export type BotMemoryKind = "semantic" | "episodic" | "procedural";
export type BotMemoryStatus = "active" | "superseded" | "archived";
export type BotDotTone = "ok" | "run" | "warn" | "idle" | "off" | "err";
export type BotDesktopPreference = "host_first" | "virtual_first" | "virtual_only";
export type BotDesktopSource = "auto" | "local" | "pool";
export type BotWatcherKind = "http" | "command" | "file";
export type BotFieldFilterOp = "equals" | "contains";
export type BotTakeoverStatus = "pending" | "in_control" | "completed" | "skipped" | "expired" | "cancelled";
export type BotStageStreamState = "waiting_daemon" | "waiting_session" | "live" | "stopped" | "error";

export const DEFAULT_DESKTOP_PREFERENCE: BotDesktopPreference = "host_first";
export const DEFAULT_DESKTOP_SOURCE: BotDesktopSource = "auto";
export const VIRTUAL_DESKTOP_STAGE_SESSION = "vdesktop";
export const HOST_DESKTOP_STAGE_SESSION = "desktop";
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

interface BotEntity { id: string; workspace_id: string; agent_id: string; version: number; created_at: string; updated_at: string; }
export interface BotSummary { enabled: boolean; autonomy_paused: boolean; state: BotState; home_topic_id?: string; next_wake_at?: string; }
export interface BotQuietHours { enabled: boolean; start: string; end: string; timezone: string; }
export interface BotConfig {
  agent_id: string; workspace_id: string; configured: boolean; enabled: boolean; autonomy_paused: boolean; delegated_by?: string;
  delegated_by_name?: string; home_topic_id?: string; wake_slot_id: string; quiet_hours: BotQuietHours; daily_wake_limit: number;
  daily_token_budget: number; min_wake_interval_seconds: number; heartbeat_enabled: boolean; heartbeat_interval_minutes: number;
  heartbeat_prompt: string; desktop_preference?: BotDesktopPreference; desktop_source?: BotDesktopSource; desktop_machine_id?: string;
  next_heartbeat_at?: string; version: number; created_at?: string; updated_at?: string;
}
export interface BotStatus {
  state: BotState; next_wake_at?: string; today_wake_count: number; today_token_usage: number; open_todo_count: number;
  pending_followup_count: number; routine_count: number; watcher_count?: number; webhook_count?: number; today_zero_token_skips?: number;
  pending_approval_count: number; pending_takeover_count?: number; active_takeover_id?: string; active_takeover_status?: BotTakeoverStatus | "";
  active_run_id?: string; active_run_topic_id?: string; active_run_topic_title?: string; active_run_started_at?: string;
  active_wakeup_source?: BotWakeupSource | ""; last_wake_at?: string; last_wake_status?: BotWakeupStatus | "";
  memory_bytes: number; memory_max_bytes: number; memory_entry_count?: number; browser_session: string; virtual_desktop?: BotVirtualDesktopSummary;
}
export interface BotView extends BotConfig { status: BotStatus; }
export type BotUpdateInput = Partial<Pick<BotConfig, "enabled" | "autonomy_paused" | "delegated_by" | "wake_slot_id" | "quiet_hours" | "daily_wake_limit" | "daily_token_budget" | "min_wake_interval_seconds" | "heartbeat_enabled" | "heartbeat_interval_minutes" | "heartbeat_prompt" | "desktop_preference" | "desktop_source" | "desktop_machine_id">>;
export interface BotWakeInput { prompt?: string; slot_id?: string; }
export interface BotMemory { workspace_id: string; agent_id: string; content: string; size_bytes: number; max_bytes: number; remaining_bytes: number; version: number; updated_by_kind?: string; updated_by_id?: string; updated_at?: string; }
export interface BotMemoryEntry extends BotEntity {
  kind: BotMemoryKind; summary: string; content: string; tags: string[]; importance: number; pinned: boolean; status: BotMemoryStatus;
  superseded_by?: string; recall_count: number; last_recalled_at?: string; retention: number; source_kind: string; source_id?: string;
  source_topic_id?: string; source_run_id?: string; provenance?: string; has_embedding: boolean; archived_at?: string;
}
export interface BotMemoryEntryFilter { kind?: BotMemoryKind | "all"; status?: BotMemoryStatus | "all"; tag?: string; pinned?: boolean; q?: string; limit?: number; }
export interface BotMemoryEntryCreateInput extends Pick<BotMemoryEntry, "summary" | "content">, Partial<Pick<BotMemoryEntry, "kind" | "tags" | "importance" | "pinned" | "source_topic_id">> { supersedes_id?: string; }
export interface BotMemoryEntryUpdateInput extends Partial<Pick<BotMemoryEntry, "kind" | "summary" | "content" | "tags" | "importance" | "pinned">> { status?: "active" | "archived"; }
export interface BotMemoryRecallInput { query?: string; kind?: BotMemoryKind | "all"; tags?: string[]; limit?: number; include_archived?: boolean; reinforce?: boolean; }
export interface BotMemoryRecallItem { entry: BotMemoryEntry; score: number; relevance: number; retention: number; salience: number; }
export interface BotMemoryRecallResult { query: string; mode: "lexical" | "hybrid" | "salience"; candidate_count: number; items: BotMemoryRecallItem[]; }
export interface BotMemoryConsolidateResult { archived_count: number; superseded_count: number; distilled_count: number; distilled_ids?: string[]; }
export interface BotTodo extends BotEntity { title: string; note: string; status: BotTodoStatus; due_at?: string; follow_up_at?: string; created_by_kind: string; created_by_id: string; }
export interface BotTodoCreateInput extends Pick<BotTodo, "title">, Partial<Pick<BotTodo, "note" | "due_at" | "follow_up_at">> {}
export interface BotTodoUpdateInput extends Partial<Pick<BotTodo, "title" | "note" | "status" | "due_at" | "follow_up_at">> { clear_due_at?: boolean; clear_follow_up_at?: boolean; }
export interface BotWakeup {
  id: string; workspace_id: string; agent_id: string; source: BotWakeupSource; source_id?: string; provenance?: string; todo_id?: string;
  prompt: string; slot_id?: string; scheduled_at: string; status: BotWakeupStatus; run_id?: string; work_item_id?: string; reason?: string;
  created_at: string; finished_at?: string;
}
export interface BotFollowupCreateInput { prompt: string; scheduled_at?: string; in_seconds?: number; todo_id?: string; slot_id?: string; }
export interface BotWakeupFilter { source?: BotWakeupSource; status?: BotWakeupStatus; limit?: number; }
export interface BotFieldFilter { path: string; op: BotFieldFilterOp; value: string; }
export interface BotWatcherFilter { keywords?: string[]; field_filters?: BotFieldFilter[]; }
export interface BotWatcherConfig { method?: "GET" | "HEAD"; headers?: Record<string, string>; cwd?: string; timeout_seconds?: number; }
export interface BotWatcher extends BotEntity {
  name: string; kind: BotWatcherKind; target: string; config: BotWatcherConfig; filter: BotWatcherFilter; prompt: string; slot_id?: string;
  interval_minutes: number; enabled: boolean; last_digest?: string; last_checked_at?: string; last_changed_at?: string; last_error?: string;
  next_check_at?: string; skip_unchanged_count: number; skip_filtered_count: number; trigger_count: number;
}
export interface BotWatcherCreateInput extends Pick<BotWatcher, "name" | "kind" | "target">, Partial<Pick<BotWatcher, "config" | "filter" | "prompt" | "slot_id" | "interval_minutes" | "enabled">> {}
export type BotWatcherUpdateInput = Partial<Omit<BotWatcherCreateInput, "kind">>;
export interface BotWatcherRunResult { status: string; changed: boolean; digest?: string; diff?: string; reason?: string; error?: string; wakeup_id?: string; watcher: BotWatcher; }
export interface BotWebhook extends BotEntity {
  name: string; ingest_path?: string; webhook_url?: string; secret_version: number; event_types: string[]; keywords: string[];
  field_filters: BotFieldFilter[]; prompt: string; slot_id?: string; enabled: boolean; last_received_at?: string; last_triggered_at?: string;
  skip_filtered_count: number; trigger_count: number;
}
export interface BotWebhookWithSecret extends BotWebhook { secret: string; }
export interface BotWebhookCreateInput extends Pick<BotWebhook, "name">, Partial<Pick<BotWebhook, "event_types" | "keywords" | "field_filters" | "prompt" | "slot_id" | "enabled">> {}
export type BotWebhookUpdateInput = Partial<BotWebhookCreateInput>;
export interface BotWebhookTestInput { event_type?: string; payload?: unknown; }
export interface BotWebhookDeliveryResult { status: string; reason?: string; wakeup_id?: string; delivery_id?: string; event_type?: string; signature_verified?: boolean; }
export interface BotTakeover extends BotEntity {
  topic_id: string; run_id?: string; message_id?: string; reason: string; target_url?: string; session_name: string; status: BotTakeoverStatus;
  controller_user_id?: string; controller_name?: string; resolved_by_user_id?: string; resolved_by_name?: string; note?: string;
  resume_wakeup_id?: string; created_by_kind: string; created_by_id?: string; origin_user_id?: string; expires_at: string; taken_over_at?: string; resolved_at?: string;
}
export interface BotTakeoverCreateInput { reason: string; target_url?: string; session_name?: string; topic_id?: string; expires_in_seconds?: number; }
export interface BotTakeoverResolveInput { note?: string; }
export interface BotTakeoverFilter { status?: BotTakeoverStatus | "active" | "all"; topic_id?: string; limit?: number; }
export interface BotStageController { user_id: string; user_name?: string; viewer_id?: string; takeover_id?: string; acquired_at: string; }
export interface BotStageStatus {
  supported: boolean; reason?: string; machine_id?: string; machine_name?: string; session_id?: string; session_name: string;
  stream_state: BotStageStreamState; streaming: boolean; viewer_count: number; has_frame: boolean; frame_url?: string; frame_title?: string;
  frame_width?: number; frame_height?: number; frame_at?: string; controller: BotStageController | null;
}
export interface BotStageTicketInput { session_name?: string; takeover_id?: string; max_fps?: number; max_width?: number; quality?: number; }
export interface BotStageTicket { ticket: string; websocket_path: string; session_name: string; machine_id: string; machine_name?: string; takeover_id?: string; }
export interface BotStageFrame { seq: number; data: string; content_type: string; width: number; height: number; url?: string; title?: string; source?: "stream" | "screenshot"; captured_at: string; }
export interface BotStageInputMouse { type: "input_mouse"; event_type: "mousePressed" | "mouseReleased" | "mouseMoved" | "mouseWheel"; x: number; y: number; button?: "left" | "middle" | "right"; click_count?: number; delta_x?: number; delta_y?: number; modifiers?: number; }
export interface BotStageInputKeyboard { type: "input_keyboard"; event_type: "keyDown" | "keyUp" | "char"; key?: string; code?: string; text?: string; modifiers?: number; }
export type BotStageInput = BotStageInputMouse | BotStageInputKeyboard;

// Pure helpers
const textEncoder = typeof TextEncoder !== "undefined" ? new TextEncoder() : null;
const BOT_STATE_TONE: Record<BotState, BotDotTone> = { working: "run", queued: "run", needs_you: "warn", budget_reached: "warn", paused: "idle", sleeping: "ok", offline: "off", disabled: "off" };
export const isVirtualDesktopStageSession = (s?: string | null): boolean => { const t = (s ?? "").trim(); return t === VIRTUAL_DESKTOP_STAGE_SESSION || t.startsWith("vdesktop-"); };
export const isHostDesktopStageSession = (s?: string | null): boolean => (s ?? "").trim() === HOST_DESKTOP_STAGE_SESSION;
export function supportsHostDesktopSurface(machine?: { kind?: string; os?: string; owner_user_id?: string } | null, options?: { isOfficial?: boolean; isOtherUsersDesktop?: boolean; hasLocalDesktopSession?: boolean }): boolean {
  if (options?.isOfficial || options?.isOtherUsersDesktop) return false;
  if (options?.hasLocalDesktopSession) return true;
  const os = (machine?.os ?? "").toLowerCase();
  return Boolean(machine && (machine.kind === "desktop" || os === "darwin" || os === "windows"));
}
export const utf8ByteLength = (text: string): number => textEncoder ? textEncoder.encode(text).length : unescape(encodeURIComponent(text)).length;
export const formatBytesCompact = (bytes: number): string => bytes < 1024 ? `${bytes} B` : `${bytes / 1024 >= 10 || Number.isInteger(bytes / 1024) ? Math.round(bytes / 1024) : (bytes / 1024).toFixed(1)} KB`;
export const botStateTone = (state: BotState): BotDotTone => BOT_STATE_TONE[state] ?? "off";
export const isSkippedWakeup = (status: BotWakeupStatus): boolean => status.startsWith("skipped_");
export const formatWatcherInterval = (m: number): string => (m >= 60 && m % 60 === 0 ? `${m / 60}h` : `${m}m`);
export function isSafeHttpUrl(raw: string | undefined): boolean {
  if (!raw) return false;
  try { const p = new URL(raw); return p.protocol === "http:" || p.protocol === "https:"; } catch { return false; }
}
export function compactUrlLabel(raw: string | undefined): string {
  const t = (raw ?? "").trim();
  if (!t) return "";
  try {
    const p = new URL(t), s = p.hostname.replace(/^www\./i, "") + (p.pathname && p.pathname !== "/" ? p.pathname : "");
    return s.length > 48 ? `${s.slice(0, 47)}…` : s;
  } catch { return t.replace(/^https?:\/\//i, "").slice(0, 48); }
}

// Bot API endpoints
const ifMatchOf = (v?: number) => (typeof v === "number" && Number.isInteger(v) && v >= 1 ? v : undefined);
const botPath = (ws: string, a: string, s = "", q?: QueryParams) => workspacePath(ws, withQuery(`/agents/${encodeSegment(a)}/bot${s}`, q));
const bGet = <T>(c: ClientConfig, ws: string, a: string, s = "", q?: QueryParams, sig?: AbortSignal) => getJson<T>(c, botPath(ws, a, s, q), sig);
const bPost = <T>(c: ClientConfig, ws: string, a: string, s: string, body?: unknown, ver?: number, sig?: AbortSignal) => postJson<T>(c, botPath(ws, a, s), body, { ifMatch: ifMatchOf(ver), signal: sig });
const bPatch = <T>(c: ClientConfig, ws: string, a: string, s: string, body: unknown, ver?: number) => patchJson<T>(c, botPath(ws, a, s), body, { ifMatch: ifMatchOf(ver) });
const bDel = <T = void>(c: ClientConfig, ws: string, a: string, s: string, ver?: number) => deleteJson<T>(c, botPath(ws, a, s), { ifMatch: ifMatchOf(ver) });

export const getBot = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => bGet<BotView>(c, ws, a, "", undefined, s);
export const updateBot = (c: ClientConfig, ws: string, a: string, body: BotUpdateInput, ver?: number) => bPatch<BotView>(c, ws, a, "", body, ver);
export const enableBot = (c: ClientConfig, ws: string, a: string, body?: BotUpdateInput, ver?: number) => bPost<BotView>(c, ws, a, "/enable", body, ver);
export const disableBot = (c: ClientConfig, ws: string, a: string, ver?: number) => bPost<BotView>(c, ws, a, "/disable", undefined, ver);
export const pauseBot = (c: ClientConfig, ws: string, a: string, ver?: number) => bPost<BotView>(c, ws, a, "/pause", undefined, ver);
export const resumeBot = (c: ClientConfig, ws: string, a: string, ver?: number) => bPost<BotView>(c, ws, a, "/resume", undefined, ver);
export const wakeBot = (c: ClientConfig, ws: string, a: string, body?: BotWakeInput) => bPost<BotWakeup>(c, ws, a, "/wake", body);
export const getBotMemory = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => bGet<BotMemory>(c, ws, a, "/memory", undefined, s);
export const setBotMemory = (c: ClientConfig, ws: string, a: string, content: string, ver?: number) => putJson<BotMemory>(c, botPath(ws, a, "/memory"), { content }, { ifMatch: ifMatchOf(ver) });
export const appendBotMemory = (c: ClientConfig, ws: string, a: string, content: string, ver?: number) => bPost<BotMemory>(c, ws, a, "/memory/append", { content }, ver);
export const clearBotMemory = (c: ClientConfig, ws: string, a: string, ver?: number) => bDel<BotMemory>(c, ws, a, "/memory", ver);
export const listBotMemoryEntries = (c: ClientConfig, ws: string, a: string, f?: BotMemoryEntryFilter, s?: AbortSignal) => bGet<BotMemoryEntry[]>(c, ws, a, "/memory/entries", { ...f, limit: positiveInt(f?.limit) }, s);
export const createBotMemoryEntry = (c: ClientConfig, ws: string, a: string, body: BotMemoryEntryCreateInput) => bPost<BotMemoryEntry>(c, ws, a, "/memory/entries", body);
export const updateBotMemoryEntry = (c: ClientConfig, ws: string, a: string, id: string, body: BotMemoryEntryUpdateInput, ver?: number) => bPatch<BotMemoryEntry>(c, ws, a, `/memory/entries/${encodeSegment(id)}`, body, ver);
export const deleteBotMemoryEntry = (c: ClientConfig, ws: string, a: string, id: string) => bDel(c, ws, a, `/memory/entries/${encodeSegment(id)}`);
export const recallBotMemory = (c: ClientConfig, ws: string, a: string, body: BotMemoryRecallInput, s?: AbortSignal) => bPost<BotMemoryRecallResult>(c, ws, a, "/memory/recall", body, undefined, s);
export const consolidateBotMemory = (c: ClientConfig, ws: string, a: string, body?: { distill?: boolean }) => bPost<BotMemoryConsolidateResult>(c, ws, a, "/memory/consolidate", body ?? {});
export const listBotTodos = (c: ClientConfig, ws: string, a: string, status?: BotTodoStatus, s?: AbortSignal) => bGet<BotTodo[]>(c, ws, a, "/todos", { status }, s);
export const createBotTodo = (c: ClientConfig, ws: string, a: string, body: BotTodoCreateInput) => bPost<BotTodo>(c, ws, a, "/todos", body);
export const updateBotTodo = (c: ClientConfig, ws: string, a: string, id: string, body: BotTodoUpdateInput, ver?: number) => bPatch<BotTodo>(c, ws, a, `/todos/${encodeSegment(id)}`, body, ver);
export const deleteBotTodo = (c: ClientConfig, ws: string, a: string, id: string) => bDel(c, ws, a, `/todos/${encodeSegment(id)}`);
export const listBotFollowups = (c: ClientConfig, ws: string, a: string, o?: { status?: BotWakeupStatus; limit?: number }, s?: AbortSignal) => bGet<BotWakeup[]>(c, ws, a, "/followups", { status: o?.status, limit: positiveInt(o?.limit) }, s);
export const createBotFollowup = (c: ClientConfig, ws: string, a: string, body: BotFollowupCreateInput) => bPost<BotWakeup>(c, ws, a, "/followups", body);
export const cancelBotFollowup = (c: ClientConfig, ws: string, a: string, id: string) => bDel<BotWakeup>(c, ws, a, `/followups/${encodeSegment(id)}`);
export const listBotWakeups = (c: ClientConfig, ws: string, a: string, f?: BotWakeupFilter, s?: AbortSignal) => bGet<BotWakeup[]>(c, ws, a, "/wakeups", { source: f?.source, status: f?.status, limit: positiveInt(f?.limit) }, s);
export const listBotRoutines = (c: ClientConfig, ws: string, a: string, s?: AbortSignal): Promise<Workflow[]> => listBotWorkflows(c, ws, a, s);
export const listBotWatchers = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => bGet<BotWatcher[]>(c, ws, a, "/watchers", undefined, s);
export const createBotWatcher = (c: ClientConfig, ws: string, a: string, body: BotWatcherCreateInput) => bPost<BotWatcher>(c, ws, a, "/watchers", body);
export const updateBotWatcher = (c: ClientConfig, ws: string, a: string, id: string, body: BotWatcherUpdateInput, ver?: number) => bPatch<BotWatcher>(c, ws, a, `/watchers/${encodeSegment(id)}`, body, ver);
export const deleteBotWatcher = (c: ClientConfig, ws: string, a: string, id: string) => bDel(c, ws, a, `/watchers/${encodeSegment(id)}`);
export const runBotWatcher = (c: ClientConfig, ws: string, a: string, id: string) => bPost<BotWatcherRunResult>(c, ws, a, `/watchers/${encodeSegment(id)}/run`);
export const listBotWebhooks = (c: ClientConfig, ws: string, a: string, s?: AbortSignal) => bGet<BotWebhook[]>(c, ws, a, "/webhooks", undefined, s);
export const createBotWebhook = (c: ClientConfig, ws: string, a: string, body: BotWebhookCreateInput) => bPost<BotWebhookWithSecret>(c, ws, a, "/webhooks", body);
export const updateBotWebhook = (c: ClientConfig, ws: string, a: string, id: string, body: BotWebhookUpdateInput, ver?: number) => bPatch<BotWebhook>(c, ws, a, `/webhooks/${encodeSegment(id)}`, body, ver);
export const deleteBotWebhook = (c: ClientConfig, ws: string, a: string, id: string) => bDel(c, ws, a, `/webhooks/${encodeSegment(id)}`);
export const rotateBotWebhookSecret = (c: ClientConfig, ws: string, a: string, id: string) => bPost<BotWebhookWithSecret>(c, ws, a, `/webhooks/${encodeSegment(id)}/rotate-secret`);
export const testBotWebhook = (c: ClientConfig, ws: string, a: string, id: string, body?: BotWebhookTestInput) => bPost<BotWebhookDeliveryResult>(c, ws, a, `/webhooks/${encodeSegment(id)}/test`, body);
export const listBotTakeovers = (c: ClientConfig, ws: string, a: string, f?: BotTakeoverFilter, s?: AbortSignal) => bGet<BotTakeover[]>(c, ws, a, "/takeovers", { status: f?.status, topic_id: f?.topic_id, limit: positiveInt(f?.limit) }, s);
export const listTopicTakeovers = (c: ClientConfig, ws: string, topicId: string, f?: Omit<BotTakeoverFilter, "topic_id">, s?: AbortSignal) => wsGet<BotTakeover[]>(c, ws, `/topics/${encodeSegment(topicId)}/takeovers`, { status: f?.status, limit: positiveInt(f?.limit) }, s);
export const requestBotTakeover = (c: ClientConfig, ws: string, a: string, body: BotTakeoverCreateInput) => bPost<BotTakeover>(c, ws, a, "/takeovers", body);
export const startBotTakeover = (c: ClientConfig, ws: string, a: string, id: string) => bPost<BotTakeover>(c, ws, a, `/takeovers/${encodeSegment(id)}/start`);
export const releaseBotTakeover = (c: ClientConfig, ws: string, a: string, id: string) => bPost<BotTakeover>(c, ws, a, `/takeovers/${encodeSegment(id)}/release`);
export const completeBotTakeover = (c: ClientConfig, ws: string, a: string, id: string, body?: BotTakeoverResolveInput) => bPost<BotTakeover>(c, ws, a, `/takeovers/${encodeSegment(id)}/complete`, body);
export const skipBotTakeover = (c: ClientConfig, ws: string, a: string, id: string, body?: BotTakeoverResolveInput) => bPost<BotTakeover>(c, ws, a, `/takeovers/${encodeSegment(id)}/skip`, body);
export const cancelBotTakeover = (c: ClientConfig, ws: string, a: string, id: string, body?: BotTakeoverResolveInput) => bPost<BotTakeover>(c, ws, a, `/takeovers/${encodeSegment(id)}/cancel`, body);
export const getBotStageStatus = (c: ClientConfig, ws: string, a: string, params?: { session_name?: string; takeover_id?: string }, s?: AbortSignal) => bGet<BotStageStatus>(c, ws, a, "/stage", params, s);
export const createBotStageTicket = (c: ClientConfig, ws: string, a: string, body?: BotStageTicketInput, s?: AbortSignal) => bPost<BotStageTicket>(c, ws, a, "/stage/tickets", body ?? {}, undefined, s);

export function botStageWebSocketUrl(config: ClientConfig, path: string, ticket: string): string {
  const p = new URL(baseUrl(config) || (typeof window !== "undefined" ? window.location.origin : ""));
  return `${p.protocol === "https:" ? "wss" : "ws"}://${p.host}${p.pathname.replace(/\/+$/, "")}${path}?ticket=${encodeURIComponent(ticket)}`;
}
export async function downloadBotStageScreenshot(config: ClientConfig, ws: string, agentId: string, body?: { session_name?: string; takeover_id?: string; fresh?: boolean }): Promise<string> {
  const res = await fetch(`${baseUrl(config)}${botPath(ws, agentId, "/stage/screenshot")}`, {
    method: "POST", headers: authHeaders(config.token, { "Content-Type": "application/json", Accept: "image/jpeg, image/png, application/json" }), body: JSON.stringify(body ?? {}),
  });
  if (!res.ok) throw (await parseResponseFailure(res)) ?? new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { status: res.status } });
  const cd = res.headers.get("Content-Disposition") ?? "", star = /filename\*=UTF-8''([^;]+)/i.exec(cd)?.[1]?.trim();
  let filename = /filename="([^"]+)"/i.exec(cd)?.[1]?.trim() || `bot-stage-${body?.session_name || "frame"}.jpg`;
  if (star) { try { filename = decodeURIComponent(star); } catch { /* keep fallback */ } }
  triggerBlobDownload(await res.blob(), filename, 1000);
  return filename;
}
