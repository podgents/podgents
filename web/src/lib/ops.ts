import { deleteJson, getJson, postJson, putJson, withQuery, workspacePath, type ClientConfig } from "./api";
import { entityPath, isEntityKind } from "./entityRoutes";

export type OpsObjectKind = "machine" | "cluster" | "environment" | "app" | "project";
export type OpsAutonomyMode = "auto" | "observe";
export type OpsIncidentState = "queued" | "investigating" | "acting" | "awaiting_approval" | "resolved" | "failed" | "cancelled";
export interface OpsIncidentSummary { id: string; state: OpsIncidentState; trigger_kind: "alert" | "manual_check" | "alert_resolved"; title: string; topic_id?: string; run_id?: string; actions_count: number; started_at: string; updated_at: string }
export interface OpsAssignment { id: string; workspace_id: string; object_kind: OpsObjectKind; object_id: string; object_name: string; agent_id: string; agent_name: string; agent_avatar?: string; agent_enabled: boolean; assigned_by: string; assigned_by_name?: string; autonomy_mode: OpsAutonomyMode; alert_severities: string[]; cooldown_seconds: number; notify_on_action: boolean; note?: string; relevant_permissions?: string[]; granted_permissions?: string[]; active_incident?: OpsIncidentSummary; recent_incidents_count: number; recent_actions_count: number; last_activity_at?: string; created_at: string; updated_at: string }
export interface OpsResolvedAssignment { assignment?: OpsAssignment; inherited: boolean; inherited_from_kind?: OpsObjectKind; inherited_from_id?: string; inherited_from_name?: string }
export interface OpsActionRecord { id: string; workspace_id: string; agent_id: string; agent_name: string; agent_avatar?: string; run_id?: string; topic_id?: string; incident_id?: string; delegated_by?: string; delegated_by_name?: string; permission_point: string; http_method: string; target_path: string; object_kind?: string; object_id?: string; object_name?: string; action_label: string; auth_mode: "pregranted" | "elevated"; operation_id?: string; status_code: number; outcome: "succeeded" | "failed" | "denied" | "awaiting_approval"; request_summary?: Record<string, unknown>; response_summary?: Record<string, unknown>; duration_ms: number; notified: boolean; created_at: string }
export interface OpsIncident { id: string; workspace_id: string; assignment_id?: string; object_kind: OpsObjectKind; object_id: string; object_name: string; agent_id: string; agent_name: string; agent_avatar?: string; delegated_by: string; delegated_by_name?: string; trigger_kind: "alert" | "manual_check" | "alert_resolved"; alert_event_id?: string; alert_rule_name?: string; alert_severity?: string; alert_state?: string; topic_id?: string; run_id?: string; state: OpsIncidentState; title: string; diagnosis?: string; resolution?: string; actions_count: number; started_at: string; finished_at?: string; created_at: string; updated_at: string; actions?: OpsActionRecord[] }
export interface OpsOnDutyAgent { agent_id: string; agent_name: string; agent_avatar?: string; agent_enabled: boolean; guarded_count: number; active_incidents: number; actions_24h: number; live_state: "guarding" | "investigating" | "acting" | "awaiting_approval" | "paused"; latest_incident?: OpsIncidentSummary }
export interface OpsOverview { assigned_objects: number; active_agents: number; active_incidents: number; resolved_incidents_24h: number; autonomous_actions_24h: number; awaiting_approvals: number; on_duty_agents: OpsOnDutyAgent[] }
export interface OpsObjectDetail { resolved: OpsResolvedAssignment; relevant_permissions: string[]; recent_incidents: OpsIncident[]; recent_actions: OpsActionRecord[] }
export interface OpsAssignmentInput { object_kind: OpsObjectKind; object_id: string; agent_id: string; autonomy_mode?: OpsAutonomyMode; alert_severities?: string[]; cooldown_seconds?: number; notify_on_action?: boolean; note?: string }

type OpsChangeDetail = { objectKind?: OpsObjectKind; objectId?: string; agentId?: string };
const OPS_EVENT = "podgents:ops-changed", ACTIVE = new Set(["queued", "investigating", "acting", "awaiting_approval"]);
const opsPath = (ws: string, s: string) => workspacePath(ws, `/ops${s}`);

export const notifyOpsChanged = (detail?: OpsChangeDetail) => { if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent(OPS_EVENT, { detail: detail ?? {} })); };
export function subscribeOpsChanges(handler: (detail: OpsChangeDetail) => void) {
  if (typeof window === "undefined") return () => {};
  const fn = (e: Event) => handler((e as CustomEvent<OpsChangeDetail>).detail ?? {});
  window.addEventListener(OPS_EVENT, fn);
  return () => window.removeEventListener(OPS_EVENT, fn);
}
export const getOpsOverview = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<OpsOverview>(c, opsPath(ws, "/overview"), s);
export const listOpsAssignments = (c: ClientConfig, ws: string, p?: { object_kind?: OpsObjectKind; object_id?: string; agent_id?: string }, s?: AbortSignal) => getJson<OpsAssignment[]>(c, withQuery(opsPath(ws, "/assignments"), p), s);
export const upsertOpsAssignment = (c: ClientConfig, ws: string, body: OpsAssignmentInput) => putJson<OpsAssignment>(c, opsPath(ws, "/assignments"), body);
export const deleteOpsAssignment = (c: ClientConfig, ws: string, k: OpsObjectKind, id: string) => deleteJson<void>(c, opsPath(ws, `/assignments/${k}/${id}`));
export const getOpsObjectDetail = (c: ClientConfig, ws: string, k: OpsObjectKind, id: string, s?: AbortSignal) => getJson<OpsObjectDetail>(c, opsPath(ws, `/objects/${k}/${id}`), s);
export const triggerOpsPatrol = (c: ClientConfig, ws: string, k: OpsObjectKind, id: string, note?: string) => postJson<OpsIncident>(c, opsPath(ws, `/objects/${k}/${id}/patrol`), { note: note ?? "" });
export const dispatchAlertToAgent = (c: ClientConfig, ws: string, eventId: string) => postJson<OpsIncident>(c, opsPath(ws, `/alerts/${eventId}/dispatch`), {});
export const listOpsIncidents = (c: ClientConfig, ws: string, p?: { object_kind?: OpsObjectKind; object_id?: string; agent_id?: string; alert_event_id?: string; state?: string; limit?: number }, s?: AbortSignal) => getJson<OpsIncident[]>(c, withQuery(opsPath(ws, "/incidents"), p ? { ...p, limit: p.limit || undefined } : undefined), s);
export const getOpsIncidentDetail = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<OpsIncident>(c, opsPath(ws, `/incidents/${id}`), s);
export const listOpsActions = (c: ClientConfig, ws: string, p?: { agent_id?: string; object_kind?: OpsObjectKind; object_id?: string; incident_id?: string; auth_mode?: "pregranted" | "elevated"; outcome?: string; limit?: number }, s?: AbortSignal) => getJson<OpsActionRecord[]>(c, withQuery(opsPath(ws, "/actions"), p ? { ...p, limit: p.limit || undefined } : undefined), s);
export const objectDetailRoute = (kind?: string, id?: string) => (kind && id && isEntityKind(kind) ? entityPath(kind, id) : null);
export const isIncidentActive = (state?: OpsIncidentState | string) => Boolean(state && ACTIVE.has(state));
