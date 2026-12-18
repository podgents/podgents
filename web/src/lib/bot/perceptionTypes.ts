/** Bot watchers, inbound webhooks, human takeover, and remote live-stage contract types. */

export type BotWatcherKind = "http" | "command" | "file";
export type BotFieldFilterOp = "equals" | "contains";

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
