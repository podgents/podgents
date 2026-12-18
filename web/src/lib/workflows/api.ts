import {
  createWorkspaceResourceClient,
  encodeSegment,
  getJson,
  patchJson,
  postJson,
  type ClientConfig,
} from "../api";
import type { ShadowDraft, ShadowResult, Workflow, WorkflowRun, WorkflowWrite } from "./types";

/** Automation recipe CRUD, execution, and shadow-replay API endpoints. */

const automations = createWorkspaceResourceClient("/automations");

/** `archived` selects the set-aside list; the default list only carries recipes in use. */
export function listWorkflows(
  config: ClientConfig,
  workspaceId: string,
  groupId?: string,
  signal?: AbortSignal,
  archived = false,
) {
  return automations.list<Workflow[]>(
    config,
    workspaceId,
    {
      work_group_id: groupId,
      archived: archived ? true : undefined,
    },
    signal,
  );
}

/** Returns automation routines bound to a specific Bot agent. */
export function listBotWorkflows(
  config: ClientConfig,
  workspaceId: string,
  botAgentId: string,
  signal?: AbortSignal,
  archived = false,
) {
  if (!botAgentId) return Promise.resolve<Workflow[]>([]);
  return automations.list<Workflow[]>(
    config,
    workspaceId,
    {
      bot_agent_id: botAgentId,
      archived: archived ? true : undefined,
    },
    signal,
  );
}

/** Archive or restore a recipe: archiving stops the schedule; a restore comes back disabled. */
export function setWorkflowArchived(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  archived: boolean,
) {
  return patchJson<Workflow>(config, automations.item(workspaceId, workflowId, "/archive"), { archived });
}

/** Copy a recipe into a new disabled one; the owner enables it when ready. */
export function duplicateWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return postJson<Workflow>(config, automations.item(workspaceId, workflowId, "/duplicate"));
}

export function getWorkflow(config: ClientConfig, workspaceId: string, workflowId: string, signal?: AbortSignal) {
  return automations.get<Workflow>(config, workspaceId, workflowId, signal);
}

export function createWorkflow(config: ClientConfig, workspaceId: string, body: WorkflowWrite) {
  return automations.create<Workflow>(config, workspaceId, body);
}

export function updateWorkflow(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  body: WorkflowWrite,
  version: number,
) {
  return automations.put<Workflow>(config, workspaceId, workflowId, body, { ifMatch: version });
}

export function deleteWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return automations.remove(config, workspaceId, workflowId);
}

export function runWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return postJson<WorkflowRun>(config, automations.item(workspaceId, workflowId, "/runs"));
}

export function shadowWorkflowRun(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  runId: string,
  draft?: ShadowDraft,
  signal?: AbortSignal,
) {
  return postJson<ShadowResult>(
    config,
    automations.item(workspaceId, workflowId, `/runs/${encodeSegment(runId)}/shadow`),
    draft ? { draft: { steps: draft.steps, work_group_id: draft.work_group_id } } : {},
    { signal },
  );
}

export function listWorkflowRuns(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  signal?: AbortSignal,
) {
  return getJson<WorkflowRun[]>(config, automations.item(workspaceId, workflowId, "/runs"), signal);
}

export function getWorkflowRun(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  runId: string,
  signal?: AbortSignal,
) {
  return getJson<WorkflowRun>(
    config,
    automations.item(workspaceId, workflowId, `/runs/${encodeSegment(runId)}`),
    signal,
  );
}
