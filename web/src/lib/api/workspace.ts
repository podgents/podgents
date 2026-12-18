import type { Connection, DeletionImpact, FieldDefinition, Invitation, InvitationCreated, Member, UserRole, Workspace, WorkspaceDeletion, WorkspaceRole } from "../identity";
import { createWorkspaceResourceClient, positiveInt, postJson, putJson, wsDel, wsGet, wsPatch, wsPost, type ClientConfig } from "../api";

const members = /*#__PURE__*/ createWorkspaceResourceClient("/members");
const invitations = /*#__PURE__*/ createWorkspaceResourceClient("/invitations");
const roles = /*#__PURE__*/ createWorkspaceResourceClient("/roles");
const connections = /*#__PURE__*/ createWorkspaceResourceClient("/connections");
const fields = /*#__PURE__*/ createWorkspaceResourceClient("/fields");

export interface RoleWrite { name: string; description: string; permission_points: string[]; }
export const createWorkspace = (c: ClientConfig, name: string, key?: string) => postJson<Workspace>(c, "/api/v1/workspaces", { name }, { idempotencyKey: key });
export const getWorkspace = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<Workspace>(c, ws, "", undefined, s);
export const updateWorkspace = (c: ClientConfig, ws: string, body: { name?: string; settings?: Record<string, unknown> }, ifMatch: number) => wsPatch<Workspace>(c, ws, "", body, { ifMatch });
export const deletionImpact = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<DeletionImpact>(c, ws, "/deletion-impact", undefined, s);
export const deleteWorkspace = (c: ClientConfig, ws: string, confirmName: string) => wsDel<WorkspaceDeletion>(c, ws, "", { body: { confirm_name: confirmName } });
export const listMembers = (c: ClientConfig, ws: string, s?: AbortSignal) => members.list<Member[]>(c, ws, undefined, s);
export const updateMember = (c: ClientConfig, ws: string, userId: string, appIds: string[], ifMatch?: number) => members.patch<Member>(c, ws, userId, { app_ids: appIds }, { ifMatch });
export const updateMemberRole = (c: ClientConfig, ws: string, userId: string, role: UserRole, roleId: string | null, ifMatch?: number) =>
  putJson<Member>(c, members.item(ws, userId, "/role"), { role, role_id: roleId }, { ifMatch });
export const removeMember = (c: ClientConfig, ws: string, userId: string) => members.remove(c, ws, userId);
export const transferSuperAdmin = (c: ClientConfig, ws: string, userId: string) => wsPost<Member>(c, ws, "/transfer-superadmin", { user_id: userId });
export const listInvitations = (c: ClientConfig, ws: string, s?: AbortSignal) => invitations.list<Invitation[]>(c, ws, undefined, s);
export const createInvitation = (c: ClientConfig, ws: string, role: UserRole, roleId?: string | null) =>
  invitations.create<InvitationCreated>(c, ws, roleId ? { role, role_id: roleId } : { role });
export const revokeInvitation = (c: ClientConfig, ws: string, id: string) => invitations.remove(c, ws, id);
export const listRoles = (c: ClientConfig, ws: string, s?: AbortSignal) => roles.list<WorkspaceRole[]>(c, ws, undefined, s);
export const createRole = (c: ClientConfig, ws: string, input: RoleWrite) => roles.create<WorkspaceRole>(c, ws, input);
export const updateRole = (c: ClientConfig, ws: string, id: string, input: RoleWrite, ifMatch?: number) => roles.put<WorkspaceRole>(c, ws, id, input, { ifMatch });
export const deleteRole = (c: ClientConfig, ws: string, id: string) => roles.remove(c, ws, id);
export const listConnections = (c: ClientConfig, ws: string, s?: AbortSignal) => connections.list<Connection[]>(c, ws, undefined, s);
export const createConnection = (c: ClientConfig, ws: string, body: { kind: string; name: string; endpoint?: string; secret?: string }) => connections.create<Connection>(c, ws, body);
export const updateConnection = (c: ClientConfig, ws: string, id: string, body: { name?: string; endpoint?: string; secret_operation: "keep" | "set" | "clear"; secret?: string }, ifMatch: number) =>
  connections.patch<Connection>(c, ws, id, body, { ifMatch });
export const deleteConnection = (c: ClientConfig, ws: string, id: string) => connections.remove(c, ws, id);
export const listFields = (c: ClientConfig, ws: string, s?: AbortSignal) => fields.list<FieldDefinition[]>(c, ws, undefined, s);
export const createField = (c: ClientConfig, ws: string, body: { resource_kind: string; key: string; label: string; field_type: string; options?: string[]; required?: boolean }) =>
  fields.create<FieldDefinition>(c, ws, body);
export const updateField = (c: ClientConfig, ws: string, id: string, body: { label?: string; field_type?: string; options?: string[]; required?: boolean }, ifMatch: number) =>
  fields.patch<FieldDefinition>(c, ws, id, body, { ifMatch });
export const deleteField = (c: ClientConfig, ws: string, id: string) => fields.remove(c, ws, id);

export type SearchResultKind =
  | "topic" | "agent" | "project" | "app" | "work_group" | "automation" | "machine" | "cluster"
  | "environment" | "ingress" | "certificate" | "dashboard" | "alert_rule" | "alert_event"
  | "ops_incident" | "monitoring_config" | "skill" | "repository" | "connection" | "member" | "role" | "field";
export interface SearchResultItem { id: string; kind: SearchResultKind; title: string; path: string; subtitle?: string; status?: string; avatar?: string; updated_at?: string; }
export interface WorkspaceSearchResponse { query: string; items: SearchResultItem[]; }
export const searchWorkspace = (c: ClientConfig, ws: string, query: string, s?: AbortSignal, limit?: number) =>
  wsGet<WorkspaceSearchResponse>(c, ws, "/search", { q: query.trim() || undefined, limit: positiveInt(limit) }, s);

export interface AuditLogRecord {
  id: number; workspace_id?: string; actor_kind: string; actor_id: string; actor_name?: string; action: string;
  target_kind: string; target_id: string; target_name?: string; request_id?: string; trace_id?: string;
  details: Record<string, unknown>; created_at: string;
}
export interface AuditLogPage { items: AuditLogRecord[]; has_more: boolean; next_before_id?: number; }
export interface AuditLogQuery {
  from?: string; to?: string; actor_kind?: string; actor_id?: string; action?: string; action_prefix?: string;
  target_kind?: string; target_id?: string; q?: string; before_id?: number; limit?: number;
}
export const listAuditLogs = (c: ClientConfig, ws: string, query: AuditLogQuery = {}, s?: AbortSignal) =>
  wsGet<AuditLogPage>(c, ws, "/audit-logs", { ...query, q: query.q?.trim() || undefined, before_id: positiveInt(query.before_id), limit: positiveInt(query.limit) }, s);
