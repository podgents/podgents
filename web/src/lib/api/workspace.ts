import type {
  Connection,
  DeletionImpact,
  FieldDefinition,
  Invitation,
  InvitationCreated,
  Member,
  UserRole,
  Workspace,
  WorkspaceDeletion,
  WorkspaceRole,
} from "../identity";
import {
  createWorkspaceResourceClient,
  deleteJson,
  getJson,
  patchJson,
  postJson,
  putJson,
  workspacePath,
  type ClientConfig,
} from "./client";

/** Workspace lifecycle, member management, invitations, roles, connections, and custom fields. */

const members = createWorkspaceResourceClient("/members");
const invitations = createWorkspaceResourceClient("/invitations");
const roles = createWorkspaceResourceClient("/roles");
const connections = createWorkspaceResourceClient("/connections");
const fields = createWorkspaceResourceClient("/fields");

export function createWorkspace(config: ClientConfig, name: string, key?: string) {
  return postJson<Workspace>(config, "/api/v1/workspaces", { name }, { idempotencyKey: key });
}

export function getWorkspace(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<Workspace>(config, workspacePath(workspaceId), signal);
}

export function updateWorkspace(
  config: ClientConfig,
  workspaceId: string,
  body: { name?: string; settings?: Record<string, unknown> },
  ifMatch: number,
) {
  return patchJson<Workspace>(config, workspacePath(workspaceId), body, { ifMatch });
}

export function deletionImpact(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<DeletionImpact>(config, workspacePath(workspaceId, "/deletion-impact"), signal);
}

export function deleteWorkspace(config: ClientConfig, workspaceId: string, confirmName: string) {
  return deleteJson<WorkspaceDeletion>(config, workspacePath(workspaceId), {
    body: { confirm_name: confirmName },
  });
}

export function listMembers(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return members.list<Member[]>(config, workspaceId, undefined, signal);
}

export function updateMember(
  config: ClientConfig,
  workspaceId: string,
  userId: string,
  appIds: string[],
  ifMatch?: number,
) {
  return members.patch<Member>(config, workspaceId, userId, { app_ids: appIds }, { ifMatch });
}

export function updateMemberRole(
  config: ClientConfig,
  workspaceId: string,
  userId: string,
  role: UserRole,
  roleId: string | null,
  ifMatch?: number,
) {
  return putJson<Member>(config, members.item(workspaceId, userId, "/role"), { role, role_id: roleId }, { ifMatch });
}

export function removeMember(config: ClientConfig, workspaceId: string, userId: string) {
  return members.remove(config, workspaceId, userId);
}

export function transferSuperAdmin(config: ClientConfig, workspaceId: string, userId: string) {
  return postJson<Member>(config, workspacePath(workspaceId, "/transfer-superadmin"), { user_id: userId });
}

export function listInvitations(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return invitations.list<Invitation[]>(config, workspaceId, undefined, signal);
}

/** Without an email the server returns a share link that can be accepted by more than one person. */
export function createInvitation(config: ClientConfig, workspaceId: string, role: UserRole, roleId?: string | null) {
  return invitations.create<InvitationCreated>(config, workspaceId, roleId ? { role, role_id: roleId } : { role });
}

export function revokeInvitation(config: ClientConfig, workspaceId: string, invitationId: string) {
  return invitations.remove(config, workspaceId, invitationId);
}

export interface RoleWrite {
  name: string;
  description: string;
  permission_points: string[];
}

export function listRoles(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return roles.list<WorkspaceRole[]>(config, workspaceId, undefined, signal);
}

export function createRole(config: ClientConfig, workspaceId: string, input: RoleWrite) {
  return roles.create<WorkspaceRole>(config, workspaceId, input);
}

export function updateRole(config: ClientConfig, workspaceId: string, roleId: string, input: RoleWrite, ifMatch?: number) {
  return roles.put<WorkspaceRole>(config, workspaceId, roleId, input, { ifMatch });
}

export function deleteRole(config: ClientConfig, workspaceId: string, roleId: string) {
  return roles.remove(config, workspaceId, roleId);
}

export function listConnections(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return connections.list<Connection[]>(config, workspaceId, undefined, signal);
}

export function createConnection(
  config: ClientConfig,
  workspaceId: string,
  body: { kind: string; name: string; endpoint?: string; secret?: string },
) {
  return connections.create<Connection>(config, workspaceId, body);
}

export function updateConnection(
  config: ClientConfig,
  workspaceId: string,
  connectionId: string,
  body: { name?: string; endpoint?: string; secret_operation: "keep" | "set" | "clear"; secret?: string },
  ifMatch: number,
) {
  return connections.patch<Connection>(config, workspaceId, connectionId, body, { ifMatch });
}

export function deleteConnection(config: ClientConfig, workspaceId: string, connectionId: string) {
  return connections.remove(config, workspaceId, connectionId);
}

export function listFields(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return fields.list<FieldDefinition[]>(config, workspaceId, undefined, signal);
}

export function createField(
  config: ClientConfig,
  workspaceId: string,
  body: { resource_kind: string; key: string; label: string; field_type: string; options?: string[]; required?: boolean },
) {
  return fields.create<FieldDefinition>(config, workspaceId, body);
}

export function updateField(
  config: ClientConfig,
  workspaceId: string,
  fieldId: string,
  body: { label?: string; field_type?: string; options?: string[]; required?: boolean },
  ifMatch: number,
) {
  return fields.patch<FieldDefinition>(config, workspaceId, fieldId, body, { ifMatch });
}

export function deleteField(config: ClientConfig, workspaceId: string, fieldId: string) {
  return fields.remove(config, workspaceId, fieldId);
}
