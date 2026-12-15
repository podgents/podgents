import { request, type ClientConfig } from "./api";
import type { ConfirmBlock, FormBlock } from "./richBlocks";

/**
 * Automation recipes.
 *
 * A recipe is a recursive step tree: agent tasks, natural-language conditions, loops with an
 * explicit break, plus a manual or scheduled trigger. The server owns validation, schedule
 * computation and execution; the UI only edits and renders the same tree.
 */

export type WorkflowStepKind = "agent" | "condition" | "loop" | "break" | "handoff" | "human_gate";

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
  gate?: ConfirmBlock | FormBlock;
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

export type WorkflowRunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "cancelled";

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
  status: "running" | "waiting" | "succeeded" | "failed" | "skipped";
  message_id?: string;
  block_id?: string;
  result?: {
    actor_id: string;
    message_id: string;
    block_id: string;
    kind: "form" | "confirm";
    decision: "confirmed" | "submitted" | "cancelled";
    values?: Record<string, unknown>;
    note?: string;
  };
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

export type ShadowDraft = Pick<WorkflowWrite, "steps" | "work_group_id">;

export interface ShadowStep {
  step_id: string;
  kind: WorkflowStepKind;
  rounds?: number[];
  input?: string;
  target?: WorkflowStep["target"];
  agent_id?: string;
  outcome?: string;
  max_iterations?: number;
  decision?: boolean;
  source: "recorded" | "sample" | "local" | "fixed" | "unknown";
  excerpt?: string;
  match?: string;
  evidence_step?: number;
  no_match?: boolean;
  changed?: boolean;
}

export interface ShadowResult {
  run_id: string;
  definition_version: number;
  current_version: number;
  before: ShadowStep[];
  after: ShadowStep[];
  first_change?: number;
  first_divergence?: number;
  stopped?: "missing_sample" | "unknown_condition" | "shadow_limit";
}

export function shadowWorkflowRun(
  config: ClientConfig,
  workspaceId: string,
  workflowId: string,
  runId: string,
  draft?: ShadowDraft,
  signal?: AbortSignal,
) {
  return request<ShadowResult>(
    config,
    `/api/v1/workspaces/${workspaceId}/automations/${workflowId}/runs/${runId}/shadow`,
    { method: "POST", body: draft ? { draft: { steps: draft.steps, work_group_id: draft.work_group_id } } : {}, signal },
  );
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

export type StepContainer = "root" | "true" | "false" | "body";

export interface StepPathSegment {
  step: WorkflowStep;
  container: Exclude<StepContainer, "root">;
}

export interface StepLocation {
  step: WorkflowStep;
  parentId: string | null;
  container: StepContainer;
  index: number;
  siblings: WorkflowStep[];
  path: StepPathSegment[];
  inLoop: boolean;
}

/** Finds a step and its parent container, index, ancestor path, and enclosing loop status. */
export function findStepLocation(
  steps: WorkflowStep[],
  id: string,
  parentId: string | null = null,
  container: StepContainer = "root",
  path: StepPathSegment[] = [],
  inLoop = false,
): StepLocation | null {
  for (let index = 0; index < steps.length; index += 1) {
    const step = steps[index];
    if (!step) continue;
    if (step.id === id) {
      return { step, parentId, container, index, siblings: steps, path, inLoop };
    }
    const found =
      findStepLocation(step.true_steps ?? [], id, step.id, "true", [...path, { step, container: "true" }], inLoop) ??
      findStepLocation(step.false_steps ?? [], id, step.id, "false", [...path, { step, container: "false" }], inLoop) ??
      findStepLocation(step.body ?? [], id, step.id, "body", [...path, { step, container: "body" }], true);
    if (found) return found;
  }
  return null;
}

/** Checks whether moving this step outside a loop would leave an unguarded break node. */
export function containsUnguardedBreak(step: WorkflowStep): boolean {
  if (step.kind === "break") return true;
  if (step.kind === "loop") return false;
  return (
    (step.true_steps ?? []).some(containsUnguardedBreak) ||
    (step.false_steps ?? []).some(containsUnguardedBreak)
  );
}

/** Checks whether `targetId` equals `step.id` or lies inside its nested subtrees. */
export function isStepDescendant(step: WorkflowStep, targetId: string): boolean {
  if (step.id === targetId) return true;
  return (
    (step.true_steps ?? []).some((child) => isStepDescendant(child, targetId)) ||
    (step.false_steps ?? []).some((child) => isStepDescendant(child, targetId)) ||
    (step.body ?? []).some((child) => isStepDescendant(child, targetId))
  );
}

/** Deep-clones a step subtree with fresh step identifiers. */
export function cloneStep(step: WorkflowStep): WorkflowStep {
  return {
    ...step,
    id: newStepId(),
    ...(step.true_steps ? { true_steps: step.true_steps.map(cloneStep) } : {}),
    ...(step.false_steps ? { false_steps: step.false_steps.map(cloneStep) } : {}),
    ...(step.body ? { body: step.body.map(cloneStep) } : {}),
  };
}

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

function insertAt(list: WorkflowStep[], index: number, step: WorkflowStep): WorkflowStep[] {
  const clamped = Math.max(0, Math.min(index, list.length));
  return [...list.slice(0, clamped), step, ...list.slice(clamped)];
}

/** Inserts a node at a specific index inside the root list or a parent branch container. */
export function insertStep(
  steps: WorkflowStep[],
  parentId: string | null,
  container: StepContainer,
  index: number,
  step: WorkflowStep,
): WorkflowStep[] {
  if (!parentId) return insertAt(steps, index, step);
  return steps.map((item) => {
    if (item.id !== parentId) {
      return {
        ...item,
        ...(item.true_steps ? { true_steps: insertStep(item.true_steps, parentId, container, index, step) } : {}),
        ...(item.false_steps ? { false_steps: insertStep(item.false_steps, parentId, container, index, step) } : {}),
        ...(item.body ? { body: insertStep(item.body, parentId, container, index, step) } : {}),
      };
    }
    if (container === "true") return { ...item, true_steps: insertAt(item.true_steps ?? [], index, step) };
    if (container === "false") return { ...item, false_steps: insertAt(item.false_steps ?? [], index, step) };
    if (container === "body") return { ...item, body: insertAt(item.body ?? [], index, step) };
    return { ...item, true_steps: insertAt(item.true_steps ?? [], index, step) };
  });
}

/** Appends a node to the root or to a specific branch of a parent node. */
export function appendStep(
  steps: WorkflowStep[],
  parentId: string | null,
  container: StepContainer,
  step: WorkflowStep,
): WorkflowStep[] {
  return insertStep(steps, parentId, container, Number.MAX_SAFE_INTEGER, step);
}

/** Moves a node one slot up or down within its containing sibling list. */
export function moveStep(steps: WorkflowStep[], id: string, direction: -1 | 1): WorkflowStep[] {
  const index = steps.findIndex((step) => step.id === id);
  if (index >= 0) {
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
  let changed = false;
  const next = steps.map((step) => {
    const nextTrue = step.true_steps ? moveStep(step.true_steps, id, direction) : step.true_steps;
    const nextFalse = step.false_steps ? moveStep(step.false_steps, id, direction) : step.false_steps;
    const nextBody = step.body ? moveStep(step.body, id, direction) : step.body;
    if (nextTrue === step.true_steps && nextFalse === step.false_steps && nextBody === step.body) {
      return step;
    }
    changed = true;
    return {
      ...step,
      ...(nextTrue !== undefined ? { true_steps: nextTrue } : {}),
      ...(nextFalse !== undefined ? { false_steps: nextFalse } : {}),
      ...(nextBody !== undefined ? { body: nextBody } : {}),
    };
  });
  return changed ? next : steps;
}

/** Checks whether dropping `id` into the target container is structurally valid. */
export function canRelocateStep(
  steps: WorkflowStep[],
  id: string,
  targetParentId: string | null,
  targetContainer: StepContainer,
  targetIndex: number,
): boolean {
  const source = findStepLocation(steps, id);
  if (!source) return false;
  if (targetParentId && isStepDescendant(source.step, targetParentId)) return false;

  let targetInLoop = false;
  if (targetParentId) {
    const parentLoc = findStepLocation(steps, targetParentId);
    if (!parentLoc) return false;
    targetInLoop = parentLoc.inLoop || (parentLoc.step.kind === "loop" && targetContainer === "body");
  }

  if (!targetInLoop && containsUnguardedBreak(source.step)) return false;

  if (source.parentId === targetParentId && source.container === targetContainer) {
    if (targetIndex === source.index || targetIndex === source.index + 1) return false;
  }

  return true;
}

/** Relocates a step to a target container and index while keeping loop/tree invariants intact. */
export function relocateStep(
  steps: WorkflowStep[],
  id: string,
  targetParentId: string | null,
  targetContainer: StepContainer,
  targetIndex: number,
): WorkflowStep[] {
  if (!canRelocateStep(steps, id, targetParentId, targetContainer, targetIndex)) return steps;
  const source = findStepLocation(steps, id);
  if (!source) return steps;
  const adjustedIndex =
    source.parentId === targetParentId && source.container === targetContainer && targetIndex > source.index
      ? targetIndex - 1
      : targetIndex;
  const stripped = removeStep(steps, id);
  return insertStep(stripped, targetParentId, targetContainer, adjustedIndex, source.step);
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
    case "human_gate":
      return { id, kind, gate: { id: "review", type: "confirm", title: "", respondent: "owner" } };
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
