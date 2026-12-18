import type { BotVirtualDesktopSummary } from "../vdesktop";
import type { BotTakeoverStatus } from "./perceptionTypes";

/** Core Bot lifecycle, memory, todo, wakeup, and default budget constants and types. */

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

export type BotTodoStatus = "open" | "done" | "cancelled";
export type BotMemoryKind = "semantic" | "episodic" | "procedural";
export type BotMemoryStatus = "active" | "superseded" | "archived";
export type BotDotTone = "ok" | "run" | "warn" | "idle" | "off" | "err";
export type BotDesktopPreference = "host_first" | "virtual_first" | "virtual_only";
export type BotDesktopSource = "auto" | "local" | "pool";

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
