import {
  createWorkspaceResourceClient,
  getJson,
  postJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type {
  AlertChannel,
  AlertChannelDescriptor,
  AlertChannelInput,
  AlertDrilldownMetrics,
  AlertEvent,
  AlertEventDetail,
  AlertRule,
  AlertRuleInput,
  AlertRulePreset,
  AlertRulePreviewResult,
  AlertSilence,
  AlertSilenceInput,
  AlertSubscription,
  AlertSubscriptionInput,
  AlertSummary,
} from "./types";

/** Alerting API client for rules, events, silences, subscriptions, and notification channels. */

const rules = createWorkspaceResourceClient("/alerting/rules");
const events = createWorkspaceResourceClient("/alerting/events");
const silences = createWorkspaceResourceClient("/alerting/silences");
const subscriptions = createWorkspaceResourceClient("/alerting/subscriptions");
const channels = createWorkspaceResourceClient("/alerting/channels");

export function getAlertSummary(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<AlertSummary>(config, workspacePath(workspaceId, "/alerting/summary"), signal);
}

export function listAlertPresets(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<AlertRulePreset[]>(config, workspacePath(workspaceId, "/alerting/presets"), signal);
}

export function listAlertRules(
  config: ClientConfig,
  workspaceId: string,
  filter?: { scope_kind?: string; scope_id?: string; builtin?: string; severity?: string; enabled?: string; q?: string },
  signal?: AbortSignal,
) {
  return rules.list<AlertRule[]>(config, workspaceId, filter, signal);
}

export function createAlertRule(config: ClientConfig, workspaceId: string, body: AlertRuleInput) {
  return rules.create<AlertRule>(config, workspaceId, body);
}

export function updateAlertRule(config: ClientConfig, workspaceId: string, ruleId: string, body: AlertRuleInput) {
  return rules.put<AlertRule>(config, workspaceId, ruleId, body);
}

export function toggleAlertRule(config: ClientConfig, workspaceId: string, ruleId: string, enabled: boolean) {
  return postJson<AlertRule>(config, rules.item(workspaceId, ruleId, "/toggle"), { enabled });
}

export function resetAlertRule(config: ClientConfig, workspaceId: string, ruleId: string) {
  return postJson<AlertRule>(config, rules.item(workspaceId, ruleId, "/reset"));
}

export function deleteAlertRule(config: ClientConfig, workspaceId: string, ruleId: string) {
  return rules.remove(config, workspaceId, ruleId);
}

export function previewAlertRule(config: ClientConfig, workspaceId: string, body: AlertRuleInput) {
  return postJson<AlertRulePreviewResult>(config, rules.base(workspaceId, "/preview"), body);
}

export function listAlertEvents(
  config: ClientConfig,
  workspaceId: string,
  filter?: {
    status?: string;
    severity?: string;
    scope_kind?: string;
    scope_id?: string;
    rule_id?: string;
    q?: string;
    limit?: number;
  },
  signal?: AbortSignal,
) {
  return events.list<AlertEvent[]>(
    config,
    workspaceId,
    filter
      ? {
          status: filter.status,
          severity: filter.severity,
          scope_kind: filter.scope_kind,
          scope_id: filter.scope_id,
          rule_id: filter.rule_id,
          q: filter.q,
          limit: filter.limit || undefined,
        }
      : undefined,
    signal,
  );
}

export function getAlertEventDetail(config: ClientConfig, workspaceId: string, eventId: string, signal?: AbortSignal) {
  return events.get<AlertEventDetail>(config, workspaceId, eventId, signal);
}

export function getAlertEventMetrics(
  config: ClientConfig,
  workspaceId: string,
  eventId: string,
  padMinutes = 30,
  signal?: AbortSignal,
) {
  return getJson<AlertDrilldownMetrics>(
    config,
    events.item(workspaceId, eventId, "/metrics", { pad_minutes: padMinutes }),
    signal,
  );
}

export function transitionAlertEvent(
  config: ClientConfig,
  workspaceId: string,
  eventId: string,
  action: "ack" | "unack" | "resolve" | "close" | "comment",
  note?: string,
) {
  return postJson<AlertEventDetail>(
    config,
    events.item(workspaceId, eventId, `/${action}`),
    note ? { note } : {},
  );
}

export function listAlertSilences(config: ClientConfig, workspaceId: string, activeOnly = false, signal?: AbortSignal) {
  return silences.list<AlertSilence[]>(config, workspaceId, activeOnly ? { active: true } : undefined, signal);
}

export function createAlertSilence(config: ClientConfig, workspaceId: string, body: AlertSilenceInput) {
  return silences.create<AlertSilence>(config, workspaceId, body);
}

export function expireAlertSilence(config: ClientConfig, workspaceId: string, silenceId: string) {
  return silences.remove(config, workspaceId, silenceId);
}

export function listAlertSubscriptions(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return subscriptions.list<AlertSubscription[]>(config, workspaceId, undefined, signal);
}

export function upsertAlertSubscription(config: ClientConfig, workspaceId: string, body: AlertSubscriptionInput) {
  return subscriptions.create<AlertSubscription>(config, workspaceId, body);
}

export function batchAlertSubscriptions(
  config: ClientConfig,
  workspaceId: string,
  action: "subscribe" | "unsubscribe",
  items: AlertSubscriptionInput[],
) {
  return postJson<{ affected: number }>(config, subscriptions.base(workspaceId, "/batch"), { action, items });
}

export function deleteAlertSubscription(config: ClientConfig, workspaceId: string, subscriptionId: string) {
  return subscriptions.remove(config, workspaceId, subscriptionId);
}

export function listAlertChannels(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return channels.list<{ channels: AlertChannel[]; catalog: AlertChannelDescriptor[] }>(
    config,
    workspaceId,
    undefined,
    signal,
  );
}

export function createAlertChannel(config: ClientConfig, workspaceId: string, body: AlertChannelInput) {
  return channels.create<AlertChannel>(config, workspaceId, body);
}

export function updateAlertChannel(
  config: ClientConfig,
  workspaceId: string,
  channelId: string,
  body: AlertChannelInput,
) {
  return channels.put<AlertChannel>(config, workspaceId, channelId, body);
}

export function deleteAlertChannel(config: ClientConfig, workspaceId: string, channelId: string) {
  return channels.remove(config, workspaceId, channelId);
}

export function testAlertChannel(config: ClientConfig, workspaceId: string, channelId: string) {
  return postJson<{ ok: boolean }>(config, channels.item(workspaceId, channelId, "/test"));
}
