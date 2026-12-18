import { getJson, withQuery, workspacePath, type ClientConfig } from "./client";

/** Workspace global search and audit log query endpoints. */

export type SearchResultKind =
  | "topic"
  | "agent"
  | "project"
  | "app"
  | "work_group"
  | "automation"
  | "machine"
  | "cluster"
  | "environment"
  | "ingress"
  | "certificate"
  | "dashboard"
  | "alert_rule"
  | "alert_event"
  | "ops_incident"
  | "monitoring_config"
  | "skill"
  | "repository"
  | "connection"
  | "member"
  | "role"
  | "field";

export interface SearchResultItem {
  id: string;
  kind: SearchResultKind;
  title: string;
  subtitle?: string;
  status?: string;
  path: string;
  avatar?: string;
  updated_at?: string;
}

export interface WorkspaceSearchResponse {
  query: string;
  items: SearchResultItem[];
}

export function searchWorkspace(
  config: ClientConfig,
  workspaceId: string,
  query: string,
  signal?: AbortSignal,
  limit?: number,
): Promise<WorkspaceSearchResponse> {
  const path = workspacePath(
    workspaceId,
    withQuery("/search", {
      q: query.trim() || undefined,
      limit: limit && limit > 0 ? limit : undefined,
    }),
  );
  return getJson<WorkspaceSearchResponse>(config, path, signal);
}

export interface AuditLogRecord {
  id: number;
  workspace_id?: string;
  actor_kind: string;
  actor_id: string;
  actor_name?: string;
  action: string;
  target_kind: string;
  target_id: string;
  target_name?: string;
  request_id?: string;
  trace_id?: string;
  details: Record<string, unknown>;
  created_at: string;
}

export interface AuditLogPage {
  items: AuditLogRecord[];
  has_more: boolean;
  next_before_id?: number;
}

export interface AuditLogQuery {
  from?: string;
  to?: string;
  actor_kind?: string;
  actor_id?: string;
  action?: string;
  action_prefix?: string;
  target_kind?: string;
  target_id?: string;
  q?: string;
  before_id?: number;
  limit?: number;
}

export function listAuditLogs(
  config: ClientConfig,
  workspaceId: string,
  query: AuditLogQuery = {},
  signal?: AbortSignal,
): Promise<AuditLogPage> {
  const path = workspacePath(
    workspaceId,
    withQuery("/audit-logs", {
      from: query.from,
      to: query.to,
      actor_kind: query.actor_kind,
      actor_id: query.actor_id,
      action: query.action,
      action_prefix: query.action_prefix,
      target_kind: query.target_kind,
      target_id: query.target_id,
      q: query.q?.trim() || undefined,
      before_id: query.before_id && query.before_id > 0 ? query.before_id : undefined,
      limit: query.limit && query.limit > 0 ? query.limit : undefined,
    }),
  );
  return getJson<AuditLogPage>(config, path, signal);
}
