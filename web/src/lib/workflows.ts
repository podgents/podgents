import { request, type ClientConfig } from "./api";

/**
 * Automation recipes.
 *
 * A recipe is a recursive step tree: agent tasks, natural-language conditions, loops with an
 * explicit break, plus a manual or scheduled trigger. The server owns validation, schedule
 * computation and execution; the UI only edits and renders the same tree.
 */

export type WorkflowStepKind = "agent" | "condition" | "loop" | "break" | "handoff";

export interface WorkflowStep {
  id: string;
  kind: WorkflowStepKind;
  agent_id?: string;
  /** How an agent step picks its executor; handoff steps always use group rules. */
  target?: "first" | "fixed" | "rule";
  /** Handoff outcome or rule-step outcome. */
  outcome?: string;
  /** Handoff note; rule steps use it as context for the decision. */
  note?: string;
  instruction?: string;
  condition?: string;
  max_iterations?: number;
  true_steps?: WorkflowStep[];
  false_steps?: WorkflowStep[];
  body?: WorkflowStep[];
}

export type WorkflowScheduleMode = "cron" | "at" | "interval";

export type WorkflowEvent = "topic.created" | "message.posted" | "handoff.created";

export interface WorkflowTrigger {
  kind: "manual" | "schedule" | "event";
  event?: WorkflowEvent;
  mode?: WorkflowScheduleMode;
  cron?: string;
  at?: string;
  interval_minutes?: number;
  timezone?: string;
}

export type WorkflowColor = "terra" | "jade" | "sky" | "amber" | "plum" | "sage";
export type WorkflowIcon =
  | "sparkles"
  | "bot"
  | "cloud"
  | "leaf"
  | "sun"
  | "moon"
  | "zap"
  | "globe"
  | "palette"
  | "code"
  | "chart"
  | "mail"
  | "bell"
  | "compass"
  | "hammer"
  | "rocket";

export type WorkflowRunStatus = "queued" | "running" | "succeeded" | "failed" | "cancelled";

export interface Workflow {
  id: string;
  workspace_id: string;
  work_group_id?: string;
  work_group_name?: string;
  bot_agent_id?: string;
  target_topic_id?: string;
  silent_on_no_reply?: boolean;
  slot_id?: string;
  name: string;
  description: string;
  icon: WorkflowIcon;
  color: WorkflowColor;
  enabled: boolean;
  /** Keep this automation's run topic out of topic lists; it stays reachable from the run record. */
  hide_topic?: boolean;
  trigger: WorkflowTrigger;
  steps: WorkflowStep[];
  next_run_at?: string;
  last_run_at?: string;
  last_run_status?: WorkflowRunStatus;
  run_count: number;
  created_by: string;
  created_at: string;
  updated_at: string;
  /** Set when the recipe is archived: the schedule stops, the definition and history stay. */
  archived_at?: string;
  version: number;
}

export interface WorkflowWrite {
  work_group_id: string;
  bot_agent_id?: string;
  target_topic_id?: string;
  silent_on_no_reply?: boolean;
  slot_id?: string;
  name: string;
  description: string;
  icon: WorkflowIcon;
  color: WorkflowColor;
  enabled: boolean;
  hide_topic?: boolean;
  trigger: WorkflowTrigger;
  steps: WorkflowStep[];
}

export interface WorkflowRun {
  id: string;
  workspace_id: string;
  workflow_id: string;
  status: WorkflowRunStatus;
  trigger: "manual" | "schedule" | "event" | "handoff";
  topic_id?: string;
  definition_version?: number;
  input: string;
  output: string;
  error: string;
  created_by?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  steps?: WorkflowRunStep[];
}

export interface WorkflowRunStep {
  id: string;
  step_id: string;
  parent_step_id?: string;
  kind: WorkflowStepKind;
  status: "running" | "succeeded" | "failed" | "skipped";
  iteration?: number;
  input?: string;
  output?: string;
  error?: string;
  decision_id?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
}

export const WORKFLOW_COLORS: WorkflowColor[] = ["terra", "jade", "sky", "amber", "plum", "sage"];

export const WORKFLOW_ICONS: WorkflowIcon[] = [
  "sparkles",
  "bot",
  "cloud",
  "leaf",
  "sun",
  "moon",
  "zap",
  "globe",
  "palette",
  "code",
  "chart",
  "mail",
  "bell",
  "compass",
  "hammer",
  "rocket",
];

/** `archived` selects the set-aside list; the default list only carries recipes in use. */
export function listWorkflows(
  config: ClientConfig,
  workspaceId: string,
  groupId?: string,
  signal?: AbortSignal,
  archived = false,
) {
  const query = new URLSearchParams();
  if (groupId) query.set("work_group_id", groupId);
  if (archived) query.set("archived", "true");
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return request<Workflow[]>(config, `/api/v1/workspaces/${workspaceId}/automations${suffix}`, { signal });
}

/** Returns non-archived automation routines bound to a specific Bot agent. */
export function listBotWorkflows(
  config: ClientConfig,
  workspaceId: string,
  botAgentId: string,
  signal?: AbortSignal,
  archived = false,
) {
  const query = new URLSearchParams({ bot_agent_id: botAgentId });
  if (archived) query.set("archived", "true");
  return request<Workflow[]>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/automations?${query.toString()}`,
    { signal },
  );
}

/** Archive or restore a recipe: archiving stops the schedule; a restore comes back disabled. */
export function setWorkflowArchived(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  archived: boolean,
) {
  return request<Workflow>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}/archive`, {
    method: "PATCH",
    body: { archived },
  });
}

/** Copy a recipe into a new disabled one; the owner enables it when ready. */
export function duplicateWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return request<Workflow>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/automations/${encodeURIComponent(workflowId)}/duplicate`,
    { method: "POST" },
  );
}

export function getWorkflow(config: ClientConfig, workspaceId: string, workflowId: string, signal?: AbortSignal) {
  return request<Workflow>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}`, { signal });
}

export function createWorkflow(config: ClientConfig, workspaceId: string, body: WorkflowWrite) {
  return request<Workflow>(config, `/api/v1/workspaces/${workspaceId}/automations`, { method: "POST", body });
}

export function updateWorkflow(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  body: WorkflowWrite,
  version: number,
) {
  return request<Workflow>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}`, {
    method: "PUT",
    body,
    ifMatch: version,
  });
}

export function deleteWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return request<void>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}`, { method: "DELETE" });
}

export function runWorkflow(config: ClientConfig, workspaceId: string, workflowId: string) {
  return request<WorkflowRun>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}/runs`, {
    method: "POST",
  });
}

export function listWorkflowRuns(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  signal?: AbortSignal,
) {
  return request<WorkflowRun[]>(config, `/api/v1/workspaces/${workspaceId}/automations/${workflowId}/runs`, { signal });
}

export function getWorkflowRun(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  runId: string,
  signal?: AbortSignal,
) {
  return request<WorkflowRun>(
    config,
    `/api/v1/workspaces/${workspaceId}/automations/${workflowId}/runs/${runId}`,
    { signal },
  );
}

/** Common cron expressions exposed as presets; the editor still accepts a custom expression. */
export const CRON_PRESETS: { cron: string; key: string }[] = [
  { cron: "0 9 * * *", key: "automation.cron.daily9" },
  { cron: "0 9 * * 1-5", key: "automation.cron.weekdays9" },
  { cron: "0 18 * * 1-5", key: "automation.cron.weekdays18" },
  { cron: "0 10 * * 1", key: "automation.cron.monday10" },
  { cron: "0 18 * * 5", key: "automation.cron.friday18" },
  { cron: "0 * * * *", key: "automation.cron.hourly" },
];

export function cronPresetKey(cron: string | undefined): string | null {
  return CRON_PRESETS.find((preset) => preset.cron === (cron ?? "").trim())?.key ?? null;
}

/** Stable ids for new nodes; the server also fills missing ids. */
export function newStepId(): string {
  const crypto = globalThis.crypto;
  if (crypto && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `step-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** Counts nodes recursively, used by the gallery cards. */
export function countSteps(steps: WorkflowStep[] | undefined): number {
  if (!steps) return 0;
  return steps.reduce(
    (total, step) =>
      total +
      1 +
      countSteps(step.true_steps) +
      countSteps(step.false_steps) +
      countSteps(step.body),
    0,
  );
}

/** Finds a step by id without copying the tree. */
export function findStep(steps: WorkflowStep[], id: string): WorkflowStep | null {
  for (const step of steps) {
    if (step.id === id) return step;
    const nested = findStep(step.true_steps ?? [], id) ?? findStep(step.false_steps ?? [], id) ?? findStep(step.body ?? [], id);
    if (nested) return nested;
  }
  return null;
}

type StepContainer = "root" | "true" | "false" | "body";

/** Returns a new tree with one node patched; ancestors are shallow-copied. */
export function patchStep(steps: WorkflowStep[], id: string, patch: Partial<WorkflowStep>): WorkflowStep[] {
  return steps.map((step) => {
    if (step.id === id) return { ...step, ...patch };
    return {
      ...step,
      ...(step.true_steps ? { true_steps: patchStep(step.true_steps, id, patch) } : {}),
      ...(step.false_steps ? { false_steps: patchStep(step.false_steps, id, patch) } : {}),
      ...(step.body ? { body: patchStep(step.body, id, patch) } : {}),
    };
  });
}

/** Returns a new tree with one node removed. */
export function removeStep(steps: WorkflowStep[], id: string): WorkflowStep[] {
  return steps
    .filter((step) => step.id !== id)
    .map((step) => ({
      ...step,
      ...(step.true_steps ? { true_steps: removeStep(step.true_steps, id) } : {}),
      ...(step.false_steps ? { false_steps: removeStep(step.false_steps, id) } : {}),
      ...(step.body ? { body: removeStep(step.body, id) } : {}),
    }));
}

/** Appends a node to the root or to a specific branch of a parent node. */
export function appendStep(
  steps: WorkflowStep[],
  parentId: string | null,
  container: StepContainer,
  step: WorkflowStep,
): WorkflowStep[] {
  if (!parentId) return [...steps, step];
  return steps.map((item) => {
    if (item.id !== parentId) {
      return {
        ...item,
        ...(item.true_steps ? { true_steps: appendStep(item.true_steps, parentId, container, step) } : {}),
        ...(item.false_steps ? { false_steps: appendStep(item.false_steps, parentId, container, step) } : {}),
        ...(item.body ? { body: appendStep(item.body, parentId, container, step) } : {}),
      };
    }
    if (container === "true") return { ...item, true_steps: [...(item.true_steps ?? []), step] };
    if (container === "false") return { ...item, false_steps: [...(item.false_steps ?? []), step] };
    if (container === "body") return { ...item, body: [...(item.body ?? []), step] };
    return { ...item, true_steps: [...(item.true_steps ?? []), step] };
  });
}

/** Moves a root-level node one slot up or down. Nested branches keep their authored order. */
export function moveStep(steps: WorkflowStep[], id: string, direction: -1 | 1): WorkflowStep[] {
  const index = steps.findIndex((step) => step.id === id);
  if (index < 0) return steps;
  const target = index + direction;
  if (target < 0 || target >= steps.length) return steps;
  const next = [...steps];
  const current = next[index];
  const other = next[target];
  if (!current || !other) return steps;
  next[index] = other;
  next[target] = current;
  return next;
}

export function blankStep(kind: WorkflowStepKind, groupScoped: boolean): WorkflowStep {
  const id = newStepId();
  switch (kind) {
    case "agent":
      return {
        id,
        kind,
        instruction: "",
        ...(groupScoped ? { target: "first" } : { agent_id: "" }),
      };
    case "handoff":
      return { id, kind, outcome: "", note: "" };
    case "condition":
      return { id, kind, condition: "", true_steps: [], false_steps: [] };
    case "loop":
      return { id, kind, condition: "", max_iterations: 5, body: [] };
    case "break":
      return { id, kind };
  }
}
