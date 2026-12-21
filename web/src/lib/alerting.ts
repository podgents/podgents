import { createWorkspaceResourceClient, getJson, positiveInt, postJson, wsGet, type ClientConfig } from "./api";
import type { QueryResult } from "./monitoring";

/** Alerting rules, events, silences, subscriptions, notification channels, and API client. */

export type AlertScopeKind = "machine" | "cluster" | "environment" | "app" | "system";
export type AlertSeverity = "critical" | "warning" | "info";
export type AlertQueryMode = "visual" | "promql";
export type AlertEventState = "firing" | "acknowledged" | "resolved" | "closed";
export type AlertAggregation = "avg" | "max" | "min" | "sum" | "last" | "rate" | "increase";
export type AlertOperator = ">" | ">=" | "<" | "<=" | "==" | "!=";
export interface LabelMatcher { key: string; op: "=" | "!=" | "=~" | "!~"; value: string; }

interface AlertScopedMeta { id: string; workspace_id: string; scope_id?: string; target_name?: string; created_at: string; }
export interface AlertRule extends AlertScopedMeta {
  name: string; description: string; scope_kind: AlertScopeKind; is_builtin: boolean; builtin_key?: string; preset_id?: string;
  enabled: boolean; severity: AlertSeverity; query_mode: AlertQueryMode; metric_name: string; aggregation: AlertAggregation;
  window_seconds: number; label_matchers: LabelMatcher[]; operator: AlertOperator; threshold: number;
  no_data_behavior: "ignore" | "alert"; promql_expr: string; compiled_promql: string; eval_interval_seconds: number;
  for_seconds: number; repeat_interval_seconds: number; notify_on_resolve: boolean; labels: Record<string, string>;
  annotations: Record<string, string>; last_eval_at?: string; last_eval_error?: string; active_alert_count: number;
  subscribed: boolean; created_by?: string; updated_at: string;
}
export interface AlertRuleInput
  extends Pick<AlertRule, "name" | "scope_kind" | "severity" | "query_mode" | "threshold" | "for_seconds" | "repeat_interval_seconds">,
    Partial<Pick<AlertRule, "description" | "scope_id" | "preset_id" | "enabled" | "metric_name" | "aggregation" | "window_seconds" | "label_matchers" | "operator" | "no_data_behavior" | "promql_expr" | "eval_interval_seconds" | "notify_on_resolve" | "labels" | "annotations">> {}
export interface AlertRulePreset
  extends Pick<AlertRule, "id" | "builtin_key" | "is_builtin" | "scope_kind" | "severity" | "query_mode" | "metric_name" | "aggregation" | "window_seconds" | "operator" | "threshold" | "for_seconds">,
    Partial<Pick<AlertRule, "label_matchers" | "repeat_interval_seconds" | "promql_expr" | "no_data_behavior">> {
  default_disabled?: boolean; category: string; name: Record<string, string>; summary: Record<string, string>; unit: string;
}
export interface PreviewSeries { target_kind: string; target_id: string; labels: Record<string, string>; value: number; firing: boolean; }
export interface AlertRulePreviewResult { valid: boolean; compiled_promql: string; error?: string; series_count: number; firing_count: number; series: PreviewSeries[]; }
export interface AlertEvent extends AlertScopedMeta {
  rule_id?: string; fingerprint: string; rule_name: string; scope_kind: AlertScopeKind; target_name: string; severity: AlertSeverity;
  state: AlertEventState; metric_name: string; trigger_expr: string; trigger_value: number; threshold: number; operator: AlertOperator;
  labels: Record<string, string>; annotations: Record<string, string>; started_at: string; last_eval_at: string;
  acked_at?: string; acked_by?: string; acked_by_name?: string; ack_note?: string; resolved_at?: string; resolved_by?: string;
  resolved_by_name?: string; resolve_reason?: string; closed_at?: string; closed_by?: string; closed_by_name?: string;
  close_note?: string; last_notified_at?: string; notify_count: number; silenced_by_id?: string; silenced: boolean; updated_at: string;
}
export interface AlertEventActivity {
  id: string; event_id: string; action: string; actor_kind: string; actor_id?: string; actor_name?: string;
  message?: string; metadata?: Record<string, unknown>; created_at: string;
}
export interface AlertDelivery {
  id: string; event_id: string; channel_id?: string; channel_type: string; recipient_user_id?: string;
  recipient_name?: string; status: "sent" | "failed" | "suppressed"; error_message?: string; sent_at: string;
}
export interface AlertEventDetail { event: AlertEvent; activities: AlertEventActivity[]; deliveries: AlertDelivery[]; }
export interface AlertDrilldownMetrics { event_id: string; from: string; to: string; primary?: QueryResult; companions: QueryResult[]; }
export interface AlertSummary {
  firing_total: number; firing_critical: number; firing_warning: number; firing_info: number; acknowledged: number;
  resolved_24h: number; active_silences: number; total_rules: number; enabled_rules: number; by_scope: Record<string, number>;
}
export interface AlertSilence extends AlertScopedMeta {
  name: string; comment: string; scope_kind?: AlertScopeKind | ""; rule_id?: string; rule_name?: string;
  severity?: AlertSeverity | ""; matchers: LabelMatcher[]; starts_at: string; ends_at: string; expired_early_at?: string;
  status: "active" | "pending" | "expired"; created_by?: string; created_by_name?: string;
}
export interface AlertSilenceInput
  extends Partial<Pick<AlertSilence, "name" | "comment" | "scope_kind" | "scope_id" | "rule_id" | "severity" | "matchers" | "starts_at" | "ends_at">> {
  event_id?: string; duration_minutes?: number;
}
export interface AlertSubscription extends AlertScopedMeta {
  user_id: string; target_type: "rule" | "object" | "scope"; scope_kind?: AlertScopeKind | ""; rule_id?: string;
  rule_name?: string; severities: AlertSeverity[]; channel_ids: string[]; enabled: boolean; updated_at: string;
}
export interface AlertSubscriptionInput
  extends Pick<AlertSubscription, "target_type">, Partial<Pick<AlertSubscription, "scope_id" | "rule_id" | "severities" | "channel_ids" | "enabled">> {
  scope_kind?: AlertScopeKind;
}
export interface AlertChannel {
  id: string; workspace_id: string; name: string; channel_type: string; enabled: boolean; is_default: boolean;
  config: Record<string, unknown>; has_secrets: boolean; secret_fields?: string[]; created_at: string; updated_at: string;
}
export interface AlertChannelInput extends Pick<AlertChannel, "name">, Partial<Pick<AlertChannel, "channel_type" | "enabled" | "config">> {
  secrets?: Record<string, string>; clear_secrets?: string[]; secret_operation?: "keep" | "set" | "clear";
}
export interface AlertChannelDescriptor {
  type: string; name: Record<string, string>; available: boolean; built_in: boolean;
  fields?: Array<{ key: string; type: string; required?: boolean; placeholder?: string; label: Record<string, string> }>;
}

const rules = createWorkspaceResourceClient("/alerting/rules");
const events = createWorkspaceResourceClient("/alerting/events");
const silences = createWorkspaceResourceClient("/alerting/silences");
const subscriptions = createWorkspaceResourceClient("/alerting/subscriptions");
const channels = createWorkspaceResourceClient("/alerting/channels");

export const getAlertSummary = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<AlertSummary>(c, ws, "/alerting/summary", undefined, s);
export const listAlertPresets = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<AlertRulePreset[]>(c, ws, "/alerting/presets", undefined, s);
export const listAlertRules = (c: ClientConfig, ws: string, filter?: { scope_kind?: string; scope_id?: string; builtin?: string; severity?: string; enabled?: string; q?: string }, s?: AbortSignal) =>
  rules.list<AlertRule[]>(c, ws, filter, s);
export const createAlertRule = (c: ClientConfig, ws: string, body: AlertRuleInput) => rules.create<AlertRule>(c, ws, body);
export const updateAlertRule = (c: ClientConfig, ws: string, id: string, body: AlertRuleInput) => rules.put<AlertRule>(c, ws, id, body);
export const toggleAlertRule = (c: ClientConfig, ws: string, id: string, enabled: boolean) => postJson<AlertRule>(c, rules.item(ws, id, "/toggle"), { enabled });
export const resetAlertRule = (c: ClientConfig, ws: string, id: string) => postJson<AlertRule>(c, rules.item(ws, id, "/reset"));
export const deleteAlertRule = (c: ClientConfig, ws: string, id: string) => rules.remove(c, ws, id);
export const previewAlertRule = (c: ClientConfig, ws: string, body: AlertRuleInput) => postJson<AlertRulePreviewResult>(c, rules.base(ws, "/preview"), body);

export const listAlertEvents = (c: ClientConfig, ws: string, filter?: { status?: string; severity?: string; scope_kind?: string; scope_id?: string; rule_id?: string; q?: string; limit?: number }, s?: AbortSignal) =>
  events.list<AlertEvent[]>(c, ws, filter ? { ...filter, limit: positiveInt(filter.limit) } : undefined, s);
export const getAlertEventDetail = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => events.get<AlertEventDetail>(c, ws, id, s);
export const getAlertEventMetrics = (c: ClientConfig, ws: string, id: string, padMinutes = 30, s?: AbortSignal) =>
  getJson<AlertDrilldownMetrics>(c, events.item(ws, id, "/metrics", { pad_minutes: padMinutes }), s);
export const transitionAlertEvent = (c: ClientConfig, ws: string, id: string, action: "ack" | "unack" | "resolve" | "close" | "comment", note?: string) =>
  postJson<AlertEventDetail>(c, events.item(ws, id, `/${action}`), note ? { note } : {});

export const listAlertSilences = (c: ClientConfig, ws: string, activeOnly = false, s?: AbortSignal) =>
  silences.list<AlertSilence[]>(c, ws, activeOnly ? { active: true } : undefined, s);
export const createAlertSilence = (c: ClientConfig, ws: string, body: AlertSilenceInput) => silences.create<AlertSilence>(c, ws, body);
export const expireAlertSilence = (c: ClientConfig, ws: string, id: string) => silences.remove(c, ws, id);

export const listAlertSubscriptions = (c: ClientConfig, ws: string, s?: AbortSignal) => subscriptions.list<AlertSubscription[]>(c, ws, undefined, s);
export const upsertAlertSubscription = (c: ClientConfig, ws: string, body: AlertSubscriptionInput) => subscriptions.create<AlertSubscription>(c, ws, body);
export const batchAlertSubscriptions = (c: ClientConfig, ws: string, action: "subscribe" | "unsubscribe", items: AlertSubscriptionInput[]) =>
  postJson<{ affected: number }>(c, subscriptions.base(ws, "/batch"), { action, items });
export const deleteAlertSubscription = (c: ClientConfig, ws: string, id: string) => subscriptions.remove(c, ws, id);

export const listAlertChannels = (c: ClientConfig, ws: string, s?: AbortSignal) =>
  channels.list<{ channels: AlertChannel[]; catalog: AlertChannelDescriptor[] }>(c, ws, undefined, s);
export const createAlertChannel = (c: ClientConfig, ws: string, body: AlertChannelInput) => channels.create<AlertChannel>(c, ws, body);
export const updateAlertChannel = (c: ClientConfig, ws: string, id: string, body: AlertChannelInput) => channels.put<AlertChannel>(c, ws, id, body);
export const deleteAlertChannel = (c: ClientConfig, ws: string, id: string) => channels.remove(c, ws, id);
export const testAlertChannel = (c: ClientConfig, ws: string, id: string) => postJson<{ ok: boolean }>(c, channels.item(ws, id, "/test"));
