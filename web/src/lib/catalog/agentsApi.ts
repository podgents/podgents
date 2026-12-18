import {
  createWorkspaceResourceClient,
  getJson,
  postJson,
  putJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type {
  Agent,
  AgentConfigVersion,
  AgentWrite,
  ModelQuotaWrite,
  ModelService,
  ModelServiceWrite,
  ModelUsage,
  WorkspaceModel,
} from "./agentTypes";

/** Agent CRUD, config version history, permission grants, and workspace model-service APIs. */

const agents = createWorkspaceResourceClient("/agents");

interface AgentRestoreResult extends Agent {
  unrestored_secrets: string[];
}

interface AgentPermissionGrant {
  agent_id: string;
  user_id: string;
  permission_points: string[];
  grantable_permission_points: string[];
  can_use: boolean;
  updated_at?: string;
}

export function listAgents(config: ClientConfig, workspaceId: string, signal?: AbortSignal, archived = false) {
  return agents.list<Agent[]>(config, workspaceId, archived ? { archived: true } : undefined, signal);
}

export function listAgentsPage(
  config: ClientConfig,
  workspaceId: string,
  window: { limit?: number; cursor?: string },
  signal?: AbortSignal,
  archived = false,
) {
  return agents.listPage<Agent[]>(
    config,
    workspaceId,
    { limit: window.limit, cursor: window.cursor, archived: archived ? true : undefined },
    signal,
  );
}

export function getAgent(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return agents.get<Agent>(config, workspaceId, agentId, signal);
}

export function createAgent(config: ClientConfig, workspaceId: string, body: AgentWrite) {
  return agents.create<Agent>(config, workspaceId, body);
}

export function updateAgent(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: AgentWrite,
  ifMatch: number,
) {
  return agents.put<Agent>(config, workspaceId, agentId, body, { ifMatch });
}

export function listAgentVersions(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
) {
  return getJson<AgentConfigVersion[]>(config, agents.item(workspaceId, agentId, "/versions"), signal);
}

export function duplicateAgent(config: ClientConfig, workspaceId: string, agentId: string) {
  return postJson<Agent>(config, agents.item(workspaceId, agentId, "/duplicate"));
}

export function setAgentArchived(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  archived: boolean,
) {
  return agents.patch<Agent>(config, workspaceId, agentId, { archived });
}

export function restoreAgentVersion(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  version: number,
  ifMatch: number,
) {
  return postJson<AgentRestoreResult>(
    config,
    agents.item(workspaceId, agentId, `/versions/${version}/restore`),
    undefined,
    { ifMatch },
  );
}

export function setAgentPermissionGrant(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  permissionPoints: string[],
) {
  return putJson<AgentPermissionGrant>(config, agents.item(workspaceId, agentId, "/permissions"), {
    permission_points: permissionPoints,
  });
}

export function getModelService(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<ModelService>(config, workspacePath(workspaceId, "/model-service"), signal);
}

export function saveModelService(config: ClientConfig, workspaceId: string, body: ModelServiceWrite) {
  return putJson<ModelService>(config, workspacePath(workspaceId, "/model-service"), body);
}

export function testModelService(config: ClientConfig, workspaceId: string, body: ModelServiceWrite) {
  return postJson<{ ok: boolean; models: WorkspaceModel[] }>(
    config,
    workspacePath(workspaceId, "/model-service/test"),
    body,
  );
}

export function getModelUsage(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<ModelUsage>(config, workspacePath(workspaceId, "/model-usage"), signal);
}

export function saveModelQuota(config: ClientConfig, workspaceId: string, body: ModelQuotaWrite) {
  return putJson<ModelUsage>(config, workspacePath(workspaceId, "/model-quota"), body);
}
