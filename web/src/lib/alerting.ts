import { request, type ClientConfig } from "./api";
import type { QueryResult } from "./monitoring";

function alertingPath(workspaceId: string, suffix: string) {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/alerting${suffix}`;
}

export type AlertScopeKind = "machine" | "cluster" | "environment" | "app" | "system";
export type AlertSeverity = "critical" | "warning" | "info";
export type AlertQueryMode = "visual" | "promql";
export type AlertEventState = "firing" | "acknowledged" | "resolved" | "closed";
export type AlertAggregation = "avg" | "max" | "min" | "sum" | "last" | "rate" | "increase";
export type AlertOperator = ">" | ">=" | "<" | "<=" | "==" | "!=";

export interface LabelMatcher {
  key: string;
  op: "=" | "!=" | "=~" | "!~";
  value: string;
}

export interface AlertRule {
  id: string;
  workspace_id: string;
  name: string;
  description: string;
  scope_kind: AlertScopeKind;
  scope_id?: string;
  target_name?: string;
  is_builtin: boolean;
  builtin_key?: string;
  preset_id?: string;
  enabled: boolean;
  severity: AlertSeverity;
  query_mode: AlertQueryMode;
  metric_name: string;
  aggregation: AlertAggregation;
  window_seconds: number;
  label_matchers: LabelMatcher[];
  operator: AlertOperator;
  threshold: number;
  no_data_behavior: "ignore" | "alert";
  promql_expr: string;
  compiled_promql: string;
  eval_interval_seconds: number;
  for_seconds: number;
  repeat_interval_seconds: number;
  notify_on_resolve: boolean;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  last_eval_at?: string;
  last_eval_error?: string;
  active_alert_count: number;
  subscribed: boolean;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

export interface AlertRuleInput {
  name: string;
  description?: string;
  scope_kind: AlertScopeKind;
  scope_id?: string;
  preset_id?: string;
  enabled?: boolean;
  severity: AlertSeverity;
  query_mode: AlertQueryMode;
  metric_name?: string;
  aggregation?: AlertAggregation;
  window_seconds?: number;
  label_matchers?: LabelMatcher[];
  operator?: AlertOperator;
  threshold: number;
  no_data_behavior?: "ignore" | "alert";
  promql_expr?: string;
  eval_interval_seconds?: number;
  for_seconds: number;
  repeat_interval_seconds: number;
  notify_on_resolve?: boolean;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
}

export interface AlertRulePreset {
  id: string;
  builtin_key?: string;
  is_builtin: boolean;
  default_disabled?: boolean;
  scope_kind: AlertScopeKind;
  category: string;
  name: Record<string, string>;
  summary: Record<string, string>;
  severity: AlertSeverity;
  query_mode: AlertQueryMode;
  metric_name: string;
  aggregation: AlertAggregation;
  window_seconds: number;
  label_matchers?: LabelMatcher[];
  operator: AlertOperator;
  threshold: number;
  unit: string;
  for_seconds: number;
  repeat_interval_seconds?: number;
  promql_expr?: string;
  no_data_behavior?: "ignore" | "alert";
}

export interface PreviewSeries {
  target_kind: string;
  target_id: string;
  labels: Record<string, string>;
  value: number;
  firing: boolean;
}

export interface AlertRulePreviewResult {
  valid: boolean;
  compiled_promql: string;
  error?: string;
  series_count: number;
  firing_count: number;
  series: PreviewSeries[];
}

export interface AlertEvent {
  id: string;
  workspace_id: string;
  rule_id?: string;
  fingerprint: string;
  rule_name: string;
  scope_kind: AlertScopeKind;
  scope_id?: string;
  target_name: string;
  severity: AlertSeverity;
  state: AlertEventState;
  metric_name: string;
  trigger_expr: string;
  trigger_value: number;
  threshold: number;
  operator: AlertOperator;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  started_at: string;
  last_eval_at: string;
  acked_at?: string;
  acked_by?: string;
  acked_by_name?: string;
  ack_note?: string;
  resolved_at?: string;
  resolved_by?: string;
  resolved_by_name?: string;
  resolve_reason?: string;
  closed_at?: string;
  closed_by?: string;
  closed_by_name?: string;
  close_note?: string;
  last_notified_at?: string;
  notify_count: number;
  silenced_by_id?: string;
  silenced: boolean;
  created_at: string;
  updated_at: string;
}

export interface AlertEventActivity {
  id: string;
  event_id: string;
  action: string;
  actor_kind: string;
  actor_id?: string;
  actor_name?: string;
  message?: string;
  metadata?: Record<string, unknown>;
  created_at: string;
}

export interface AlertDelivery {
  id: string;
  event_id: string;
  channel_id?: string;
  channel_type: string;
  recipient_user_id?: string;
  recipient_name?: string;
  status: "sent" | "failed" | "suppressed";
  error_message?: string;
  sent_at: string;
}

export interface AlertEventDetail {
  event: AlertEvent;
  activities: AlertEventActivity[];
  deliveries: AlertDelivery[];
}

export interface AlertDrilldownMetrics {
  event_id: string;
  from: string;
  to: string;
  primary?: QueryResult;
  companions: QueryResult[];
}

export interface AlertSummary {
  firing_total: number;
  firing_critical: number;
  firing_warning: number;
  firing_info: number;
  acknowledged: number;
  resolved_24h: number;
  active_silences: number;
  total_rules: number;
  enabled_rules: number;
  by_scope: Record<string, number>;
}

export interface AlertSilence {
  id: string;
  workspace_id: string;
  name: string;
  comment: string;
  scope_kind?: AlertScopeKind | "";
  scope_id?: string;
  target_name?: string;
  rule_id?: string;
  rule_name?: string;
  severity?: AlertSeverity | "";
  matchers: LabelMatcher[];
  starts_at: string;
  ends_at: string;
  expired_early_at?: string;
  status: "active" | "pending" | "expired";
  created_by?: string;
  created_by_name?: string;
  created_at: string;
}

export interface AlertSilenceInput {
  name?: string;
  comment?: string;
  scope_kind?: AlertScopeKind | "";
  scope_id?: string;
  rule_id?: string;
  event_id?: string;
  severity?: AlertSeverity | "";
  matchers?: LabelMatcher[];
  duration_minutes?: number;
  starts_at?: string;
  ends_at?: string;
}

export interface AlertSubscription {
  id: string;
  workspace_id: string;
  user_id: string;
  target_type: "rule" | "object" | "scope";
  scope_kind?: AlertScopeKind | "";
  scope_id?: string;
  target_name?: string;
  rule_id?: string;
  rule_name?: string;
  severities: AlertSeverity[];
  channel_ids: string[];
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface AlertSubscriptionInput {
  target_type: "rule" | "object" | "scope";
  scope_kind?: AlertScopeKind;
  scope_id?: string;
  rule_id?: string;
  severities?: AlertSeverity[];
  channel_ids?: string[];
  enabled?: boolean;
}

export interface AlertChannel {
  id: string;
  workspace_id: string;
  name: string;
  channel_type: string;
  enabled: boolean;
  is_default: boolean;
  config: Record<string, unknown>;
  has_secrets: boolean;
  secret_fields?: string[];
  created_at: string;
  updated_at: string;
}

export interface AlertChannelInput {
  name: string;
  channel_type?: string;
  enabled?: boolean;
  config?: Record<string, unknown>;
  secrets?: Record<string, string>;
  clear_secrets?: string[];
  secret_operation?: "keep" | "set" | "clear";
}

export interface AlertChannelDescriptor {
  type: string;
  name: Record<string, string>;
  available: boolean;
  built_in: boolean;
  fields?: Array<{
    key: string;
    type: string;
    required?: boolean;
    placeholder?: string;
    label: Record<string, string>;
  }>;
}

export function getAlertSummary(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<AlertSummary>(config, alertingPath(workspaceId, "/summary"), { signal });
}

export function listAlertPresets(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<AlertRulePreset[]>(config, alertingPath(workspaceId, "/presets"), { signal });
}

export function listAlertRules(
  config: ClientConfig,
  workspaceId: string,
  filter?: { scope_kind?: string; scope_id?: string; builtin?: string; severity?: string; enabled?: string; q?: string },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.scope_kind) params.set("scope_kind", filter.scope_kind);
  if (filter?.scope_id) params.set("scope_id", filter.scope_id);
  if (filter?.builtin) params.set("builtin", filter.builtin);
  if (filter?.severity) params.set("severity", filter.severity);
  if (filter?.enabled) params.set("enabled", filter.enabled);
  if (filter?.q) params.set("q", filter.q);
  const qs = params.toString();
  return request<AlertRule[]>(config, alertingPath(workspaceId, `/rules${qs ? `?${qs}` : ""}`), { signal });
}

export function createAlertRule(config: ClientConfig, workspaceId: string, body: AlertRuleInput) {
  return request<AlertRule>(config, alertingPath(workspaceId, "/rules"), { method: "POST", body });
}

export function updateAlertRule(config: ClientConfig, workspaceId: string, ruleId: string, body: AlertRuleInput) {
  return request<AlertRule>(config, alertingPath(workspaceId, `/rules/${encodeURIComponent(ruleId)}`), {
    method: "PUT",
    body,
  });
}

export function toggleAlertRule(config: ClientConfig, workspaceId: string, ruleId: string, enabled: boolean) {
  return request<AlertRule>(config, alertingPath(workspaceId, `/rules/${encodeURIComponent(ruleId)}/toggle`), {
    method: "POST",
    body: { enabled },
  });
}

export function resetAlertRule(config: ClientConfig, workspaceId: string, ruleId: string) {
  return request<AlertRule>(config, alertingPath(workspaceId, `/rules/${encodeURIComponent(ruleId)}/reset`), {
    method: "POST",
  });
}

export function deleteAlertRule(config: ClientConfig, workspaceId: string, ruleId: string) {
  return request<void>(config, alertingPath(workspaceId, `/rules/${encodeURIComponent(ruleId)}`), {
    method: "DELETE",
  });
}

export function previewAlertRule(config: ClientConfig, workspaceId: string, body: AlertRuleInput) {
  return request<AlertRulePreviewResult>(config, alertingPath(workspaceId, "/rules/preview"), {
    method: "POST",
    body,
  });
}

export function listAlertEvents(
  config: ClientConfig,
  workspaceId: string,
  filter?: { status?: string; severity?: string; scope_kind?: string; scope_id?: string; rule_id?: string; q?: string; limit?: number },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (filter?.status) params.set("status", filter.status);
  if (filter?.severity) params.set("severity", filter.severity);
  if (filter?.scope_kind) params.set("scope_kind", filter.scope_kind);
  if (filter?.scope_id) params.set("scope_id", filter.scope_id);
  if (filter?.rule_id) params.set("rule_id", filter.rule_id);
  if (filter?.q) params.set("q", filter.q);
  if (filter?.limit) params.set("limit", String(filter.limit));
  const qs = params.toString();
  return request<AlertEvent[]>(config, alertingPath(workspaceId, `/events${qs ? `?${qs}` : ""}`), { signal });
}

export function getAlertEventDetail(config: ClientConfig, workspaceId: string, eventId: string, signal?: AbortSignal) {
  return request<AlertEventDetail>(config, alertingPath(workspaceId, `/events/${encodeURIComponent(eventId)}`), { signal });
}

export function getAlertEventMetrics(
  config: ClientConfig,
  workspaceId: string,
  eventId: string,
  padMinutes = 30,
  signal?: AbortSignal,
) {
  return request<AlertDrilldownMetrics>(
    config,
    alertingPath(workspaceId, `/events/${encodeURIComponent(eventId)}/metrics?pad_minutes=${padMinutes}`),
    { signal },
  );
}

export function transitionAlertEvent(
  config: ClientConfig,
  workspaceId: string,
  eventId: string,
  action: "ack" | "unack" | "resolve" | "close" | "comment",
  note?: string,
) {
  return request<AlertEventDetail>(
    config,
    alertingPath(workspaceId, `/events/${encodeURIComponent(eventId)}/${action}`),
    { method: "POST", body: note ? { note } : {} },
  );
}

export function listAlertSilences(config: ClientConfig, workspaceId: string, activeOnly = false, signal?: AbortSignal) {
  return request<AlertSilence[]>(
    config,
    alertingPath(workspaceId, `/silences${activeOnly ? "?active=true" : ""}`),
    { signal },
  );
}

export function createAlertSilence(config: ClientConfig, workspaceId: string, body: AlertSilenceInput) {
  return request<AlertSilence>(config, alertingPath(workspaceId, "/silences"), { method: "POST", body });
}

export function expireAlertSilence(config: ClientConfig, workspaceId: string, silenceId: string) {
  return request<void>(config, alertingPath(workspaceId, `/silences/${encodeURIComponent(silenceId)}`), {
    method: "DELETE",
  });
}

export function listAlertSubscriptions(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<AlertSubscription[]>(config, alertingPath(workspaceId, "/subscriptions"), { signal });
}

export function upsertAlertSubscription(config: ClientConfig, workspaceId: string, body: AlertSubscriptionInput) {
  return request<AlertSubscription>(config, alertingPath(workspaceId, "/subscriptions"), { method: "POST", body });
}

export function batchAlertSubscriptions(
  config: ClientConfig,
  workspaceId: string,
  action: "subscribe" | "unsubscribe",
  items: AlertSubscriptionInput[],
) {
  return request<{ affected: number }>(config, alertingPath(workspaceId, "/subscriptions/batch"), {
    method: "POST",
    body: { action, items },
  });
}

export function deleteAlertSubscription(config: ClientConfig, workspaceId: string, subscriptionId: string) {
  return request<void>(config, alertingPath(workspaceId, `/subscriptions/${encodeURIComponent(subscriptionId)}`), {
    method: "DELETE",
  });
}

export function listAlertChannels(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<{ channels: AlertChannel[]; catalog: AlertChannelDescriptor[] }>(
    config,
    alertingPath(workspaceId, "/channels"),
    { signal },
  );
}

export function createAlertChannel(config: ClientConfig, workspaceId: string, body: AlertChannelInput) {
  return request<AlertChannel>(config, alertingPath(workspaceId, "/channels"), {
    method: "POST",
    body,
  });
}

export function updateAlertChannel(
  config: ClientConfig,
  workspaceId: string,
  channelId: string,
  body: AlertChannelInput,
) {
  return request<AlertChannel>(config, alertingPath(workspaceId, `/channels/${encodeURIComponent(channelId)}`), {
    method: "PUT",
    body,
  });
}

export function deleteAlertChannel(config: ClientConfig, workspaceId: string, channelId: string) {
  return request<void>(config, alertingPath(workspaceId, `/channels/${encodeURIComponent(channelId)}`), {
    method: "DELETE",
  });
}

export function testAlertChannel(config: ClientConfig, workspaceId: string, channelId: string) {
  return request<{ ok: boolean }>(config, alertingPath(workspaceId, `/channels/${encodeURIComponent(channelId)}/test`), {
    method: "POST",
  });
}
