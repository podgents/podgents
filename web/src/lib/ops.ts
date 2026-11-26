import { request, type ClientConfig } from "./api";

export type OpsObjectKind = "machine" | "cluster" | "environment" | "app" | "project";
export type OpsAutonomyMode = "auto" | "observe";
export type OpsIncidentState =
  | "queued"
  | "investigating"
  | "acting"
  | "awaiting_approval"
  | "resolved"
  | "failed"
  | "cancelled";

export interface OpsIncidentSummary {
  id: string;
  state: OpsIncidentState;
  trigger_kind: "alert" | "manual_check" | "alert_resolved";
  title: string;
  topic_id?: string;
  run_id?: string;
  actions_count: number;
  started_at: string;
  updated_at: string;
}

export interface OpsAssignment {
  id: string;
  workspace_id: string;
  object_kind: OpsObjectKind;
  object_id: string;
  object_name: string;
  agent_id: string;
  agent_name: string;
  agent_avatar?: string;
  agent_enabled: boolean;
  assigned_by: string;
  assigned_by_name?: string;
  autonomy_mode: OpsAutonomyMode;
  alert_severities: string[];
  cooldown_seconds: number;
  notify_on_action: boolean;
  note?: string;
  relevant_permissions?: string[];
  granted_permissions?: string[];
  active_incident?: OpsIncidentSummary;
  recent_incidents_count: number;
  recent_actions_count: number;
  last_activity_at?: string;
  created_at: string;
  updated_at: string;
}

export interface OpsResolvedAssignment {
  assignment?: OpsAssignment;
  inherited: boolean;
  inherited_from_kind?: OpsObjectKind;
  inherited_from_id?: string;
  inherited_from_name?: string;
}

export interface OpsActionRecord {
  id: string;
  workspace_id: string;
  agent_id: string;
  agent_name: string;
  agent_avatar?: string;
  run_id?: string;
  topic_id?: string;
  incident_id?: string;
  delegated_by?: string;
  delegated_by_name?: string;
  permission_point: string;
  http_method: string;
  target_path: string;
  object_kind?: string;
  object_id?: string;
  object_name?: string;
  action_label: string;
  auth_mode: "pregranted" | "elevated";
  operation_id?: string;
  status_code: number;
  outcome: "succeeded" | "failed" | "denied" | "awaiting_approval";
  request_summary?: Record<string, unknown>;
  response_summary?: Record<string, unknown>;
  duration_ms: number;
  notified: boolean;
  created_at: string;
}

export interface OpsIncident {
  id: string;
  workspace_id: string;
  assignment_id?: string;
  object_kind: OpsObjectKind;
  object_id: string;
  object_name: string;
  agent_id: string;
  agent_name: string;
  agent_avatar?: string;
  delegated_by: string;
  delegated_by_name?: string;
  trigger_kind: "alert" | "manual_check" | "alert_resolved";
  alert_event_id?: string;
  alert_rule_name?: string;
  alert_severity?: string;
  alert_state?: string;
  topic_id?: string;
  run_id?: string;
  state: OpsIncidentState;
  title: string;
  diagnosis?: string;
  resolution?: string;
  actions_count: number;
  started_at: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
  actions?: OpsActionRecord[];
}

export interface OpsOnDutyAgent {
  agent_id: string;
  agent_name: string;
  agent_avatar?: string;
  agent_enabled: boolean;
  guarded_count: number;
  active_incidents: number;
  actions_24h: number;
  live_state: "guarding" | "investigating" | "acting" | "awaiting_approval" | "paused";
  latest_incident?: OpsIncidentSummary;
}

export interface OpsOverview {
  assigned_objects: number;
  active_agents: number;
  active_incidents: number;
  resolved_incidents_24h: number;
  autonomous_actions_24h: number;
  awaiting_approvals: number;
  on_duty_agents: OpsOnDutyAgent[];
}

export interface OpsObjectDetail {
  resolved: OpsResolvedAssignment;
  relevant_permissions: string[];
  recent_incidents: OpsIncident[];
  recent_actions: OpsActionRecord[];
}

export interface OpsAssignmentInput {
  object_kind: OpsObjectKind;
  object_id: string;
  agent_id: string;
  autonomy_mode?: OpsAutonomyMode;
  alert_severities?: string[];
  cooldown_seconds?: number;
  notify_on_action?: boolean;
  note?: string;
}

const OPS_SYNC_EVENT = "podgents:ops-changed";

export function notifyOpsChanged(detail?: { objectKind?: OpsObjectKind; objectId?: string; agentId?: string }) {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent(OPS_SYNC_EVENT, { detail: detail ?? {} }));
}

export function subscribeOpsChanges(
  handler: (detail: { objectKind?: OpsObjectKind; objectId?: string; agentId?: string }) => void,
) {
  if (typeof window === "undefined") return () => {};
  const listener = (event: Event) => {
    const custom = event as CustomEvent<{ objectKind?: OpsObjectKind; objectId?: string; agentId?: string }>;
    handler(custom.detail ?? {});
  };
  window.addEventListener(OPS_SYNC_EVENT, listener);
  return () => window.removeEventListener(OPS_SYNC_EVENT, listener);
}

export function getOpsOverview(config: ClientConfig, workspaceId: string, signal?: AbortSignal): Promise<OpsOverview> {
  return request<OpsOverview>(config, `/api/v1/workspaces/${workspaceId}/ops/overview`, { signal });
}

export function listOpsAssignments(
  config: ClientConfig,
  workspaceId: string,
  params?: { object_kind?: OpsObjectKind; object_id?: string; agent_id?: string },
  signal?: AbortSignal,
): Promise<OpsAssignment[]> {
  const qs = new URLSearchParams();
  if (params?.object_kind) qs.set("object_kind", params.object_kind);
  if (params?.object_id) qs.set("object_id", params.object_id);
  if (params?.agent_id) qs.set("agent_id", params.agent_id);
  const query = qs.toString();
  return request<OpsAssignment[]>(config, `/api/v1/workspaces/${workspaceId}/ops/assignments${query ? `?${query}` : ""}`, {
    signal,
  });
}

export function upsertOpsAssignment(
  config: ClientConfig,
  workspaceId: string,
  input: OpsAssignmentInput,
): Promise<OpsAssignment> {
  return request<OpsAssignment>(config, `/api/v1/workspaces/${workspaceId}/ops/assignments`, {
    method: "PUT",
    body: input,
  });
}

export function deleteOpsAssignment(
  config: ClientConfig,
  workspaceId: string,
  objectKind: OpsObjectKind,
  objectId: string,
): Promise<void> {
  return request<void>(config, `/api/v1/workspaces/${workspaceId}/ops/assignments/${objectKind}/${objectId}`, {
    method: "DELETE",
  });
}

export function getOpsObjectDetail(
  config: ClientConfig,
  workspaceId: string,
  objectKind: OpsObjectKind,
  objectId: string,
  signal?: AbortSignal,
): Promise<OpsObjectDetail> {
  return request<OpsObjectDetail>(config, `/api/v1/workspaces/${workspaceId}/ops/objects/${objectKind}/${objectId}`, {
    signal,
  });
}

export function triggerOpsPatrol(
  config: ClientConfig,
  workspaceId: string,
  objectKind: OpsObjectKind,
  objectId: string,
  note?: string,
): Promise<OpsIncident> {
  return request<OpsIncident>(config, `/api/v1/workspaces/${workspaceId}/ops/objects/${objectKind}/${objectId}/patrol`, {
    method: "POST",
    body: { note: note ?? "" },
  });
}

export function dispatchAlertToAgent(
  config: ClientConfig,
  workspaceId: string,
  eventId: string,
): Promise<OpsIncident> {
  return request<OpsIncident>(config, `/api/v1/workspaces/${workspaceId}/ops/alerts/${eventId}/dispatch`, {
    method: "POST",
    body: {},
  });
}

export function listOpsIncidents(
  config: ClientConfig,
  workspaceId: string,
  params?: {
    object_kind?: OpsObjectKind;
    object_id?: string;
    agent_id?: string;
    alert_event_id?: string;
    state?: string;
    limit?: number;
  },
  signal?: AbortSignal,
): Promise<OpsIncident[]> {
  const qs = new URLSearchParams();
  if (params?.object_kind) qs.set("object_kind", params.object_kind);
  if (params?.object_id) qs.set("object_id", params.object_id);
  if (params?.agent_id) qs.set("agent_id", params.agent_id);
  if (params?.alert_event_id) qs.set("alert_event_id", params.alert_event_id);
  if (params?.state) qs.set("state", params.state);
  if (params?.limit) qs.set("limit", String(params.limit));
  const query = qs.toString();
  return request<OpsIncident[]>(config, `/api/v1/workspaces/${workspaceId}/ops/incidents${query ? `?${query}` : ""}`, {
    signal,
  });
}

export function getOpsIncidentDetail(
  config: ClientConfig,
  workspaceId: string,
  incidentId: string,
  signal?: AbortSignal,
): Promise<OpsIncident> {
  return request<OpsIncident>(config, `/api/v1/workspaces/${workspaceId}/ops/incidents/${incidentId}`, { signal });
}

export function listOpsActions(
  config: ClientConfig,
  workspaceId: string,
  params?: {
    agent_id?: string;
    object_kind?: OpsObjectKind;
    object_id?: string;
    incident_id?: string;
    auth_mode?: "pregranted" | "elevated";
    outcome?: string;
    limit?: number;
  },
  signal?: AbortSignal,
): Promise<OpsActionRecord[]> {
  const qs = new URLSearchParams();
  if (params?.agent_id) qs.set("agent_id", params.agent_id);
  if (params?.object_kind) qs.set("object_kind", params.object_kind);
  if (params?.object_id) qs.set("object_id", params.object_id);
  if (params?.incident_id) qs.set("incident_id", params.incident_id);
  if (params?.auth_mode) qs.set("auth_mode", params.auth_mode);
  if (params?.outcome) qs.set("outcome", params.outcome);
  if (params?.limit) qs.set("limit", String(params.limit));
  const query = qs.toString();
  return request<OpsActionRecord[]>(config, `/api/v1/workspaces/${workspaceId}/ops/actions${query ? `?${query}` : ""}`, {
    signal,
  });
}

export function objectDetailRoute(kind: string | undefined, id: string | undefined): string | null {
  if (!kind || !id) return null;
  switch (kind) {
    case "machine":
      return `infra/machines/${id}`;
    case "cluster":
      return `infra/clusters/${id}`;
    case "environment":
      return `infra/environments/${id}`;
    case "app":
      return `apps/${id}`;
    case "project":
      return `projects/${id}`;
    default:
      return null;
  }
}

export function isIncidentActive(state?: OpsIncidentState | string): boolean {
  return state === "queued" || state === "investigating" || state === "acting" || state === "awaiting_approval";
}
