import {
  createWorkspaceResourceClient,
  deleteJson,
  encodeSegment,
  getJson,
  patchJson,
  postJson,
  putJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type { Connection } from "../identity";
import type { Machine, Project, RoutingRule, WorkGroup, WorkspaceLink } from "./orgTypes";

/** Work groups, projects, workspace links, machines, and MCP connections API endpoints. */

const workGroups = createWorkspaceResourceClient("/work-groups");
const projects = createWorkspaceResourceClient("/projects");
const machines = createWorkspaceResourceClient("/machines");

interface WorkGroupWrite {
  name: string;
  description?: string;
  group_prompt?: string;
  members: string[];
  first_handler_agent_id?: string;
  routing_rules?: RoutingRule[];
  avatar?: string;
}

interface ProjectWrite {
  name: string;
  description?: string;
  avatar?: string;
  links?: string[];
  apps?: string[];
}

export function listWorkGroups(
  config: ClientConfig,
  workspaceId: string,
  signal?: AbortSignal,
  archived = false,
) {
  return workGroups.list<WorkGroup[]>(config, workspaceId, archived ? { archived: true } : undefined, signal);
}

export function setWorkGroupArchived(
  config: ClientConfig,
  workspaceId: string,
  groupId: string,
  archived: boolean,
) {
  return patchJson<WorkGroup>(config, workGroups.item(workspaceId, groupId, "/archive"), { archived });
}

export function createWorkGroup(config: ClientConfig, workspaceId: string, body: WorkGroupWrite) {
  return workGroups.create<WorkGroup>(config, workspaceId, body);
}

export function updateWorkGroup(
  config: ClientConfig,
  workspaceId: string,
  groupId: string,
  body: WorkGroupWrite,
  ifMatch: number,
) {
  return workGroups.put<WorkGroup>(config, workspaceId, groupId, body, { ifMatch });
}

export function duplicateWorkGroup(config: ClientConfig, workspaceId: string, groupId: string) {
  return postJson<WorkGroup>(config, workGroups.item(workspaceId, groupId, "/duplicate"));
}

export function deleteWorkGroup(config: ClientConfig, workspaceId: string, groupId: string) {
  return workGroups.remove(config, workspaceId, groupId);
}

export function listProjects(config: ClientConfig, workspaceId: string, signal?: AbortSignal, archived = false) {
  return projects.list<Project[]>(config, workspaceId, archived ? { archived: true } : undefined, signal);
}

export function setProjectArchived(
  config: ClientConfig,
  workspaceId: string,
  projectId: string,
  archived: boolean,
) {
  return patchJson<Project>(config, projects.item(workspaceId, projectId, "/archive"), { archived });
}

export function listWorkspaceLinks(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<WorkspaceLink[]>(config, workspacePath(workspaceId, "/links"), signal);
}

export function getProject(config: ClientConfig, workspaceId: string, projectId: string, signal?: AbortSignal) {
  return projects.get<Project>(config, workspaceId, projectId, signal);
}

export function createProject(config: ClientConfig, workspaceId: string, body: ProjectWrite) {
  return projects.create<Project>(config, workspaceId, body);
}

export function updateProject(
  config: ClientConfig,
  workspaceId: string,
  projectId: string,
  body: ProjectWrite,
  ifMatch: number,
) {
  return projects.patch<Project>(config, workspaceId, projectId, body, { ifMatch });
}

export function deleteProject(config: ClientConfig, workspaceId: string, projectId: string) {
  return projects.remove(config, workspaceId, projectId);
}

export function linkProjectApp(config: ClientConfig, workspaceId: string, projectId: string, appId: string) {
  return putJson<Project>(config, projects.item(workspaceId, projectId, `/apps/${encodeSegment(appId)}`));
}

export function unlinkProjectApp(config: ClientConfig, workspaceId: string, projectId: string, appId: string) {
  return deleteJson<Project>(config, projects.item(workspaceId, projectId, `/apps/${encodeSegment(appId)}`));
}

export function listMachines(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return machines.list<Machine[]>(config, workspaceId, undefined, signal);
}

export function probeMachineTools(config: ClientConfig, workspaceId: string, machineId: string) {
  return postJson<{ requested: boolean }>(config, machines.item(workspaceId, machineId, "/tool-probe"));
}

export function listMcpConnections(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<Connection[]>(config, workspacePath(workspaceId, "/connections"), signal);
}
