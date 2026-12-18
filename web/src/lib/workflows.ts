import { createWorkspaceResourceClient, encodeSegment, getJson, idempotencyKey, patchJson, postJson, type ClientConfig } from "./api";
import type { ConfirmBlock, FormBlock } from "./richBlocks";

/** Automation recipe contracts, presets, API client, and recursive step-tree utilities. */

export type WorkflowStepKind = "agent" | "condition" | "loop" | "break" | "handoff" | "human_gate";
export type WorkflowScheduleMode = "cron" | "at" | "interval";
export type WorkflowEvent = "topic.created" | "message.posted" | "handoff.created";
export type WorkflowColor = "terra" | "jade" | "sky" | "amber" | "plum" | "sage";
export type WorkflowIcon = "sparkles" | "bot" | "cloud" | "leaf" | "sun" | "moon" | "zap" | "globe" | "palette" | "code" | "chart" | "mail" | "bell" | "compass" | "hammer" | "rocket";
export type WorkflowRunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "cancelled";

export interface WorkflowStep {
  id: string; kind: WorkflowStepKind; agent_id?: string; target?: "first" | "fixed" | "rule"; outcome?: string; note?: string;
  instruction?: string; gate?: ConfirmBlock | FormBlock; condition?: string; max_iterations?: number;
  true_steps?: WorkflowStep[]; false_steps?: WorkflowStep[]; body?: WorkflowStep[];
}
export interface WorkflowTrigger { kind: "manual" | "schedule" | "event"; event?: WorkflowEvent; mode?: WorkflowScheduleMode; cron?: string; at?: string; interval_minutes?: number; timezone?: string; }
export interface WorkflowWrite {
  work_group_id: string; bot_agent_id?: string; target_topic_id?: string; silent_on_no_reply?: boolean; slot_id?: string;
  name: string; description: string; icon: WorkflowIcon; color: WorkflowColor; enabled: boolean; hide_topic?: boolean;
  trigger: WorkflowTrigger; steps: WorkflowStep[];
}
export interface Workflow extends Omit<WorkflowWrite, "work_group_id"> {
  id: string; workspace_id: string; work_group_id?: string; work_group_name?: string; next_run_at?: string;
  last_run_at?: string; last_run_status?: WorkflowRunStatus; run_count: number; created_by: string;
  created_at: string; updated_at: string; archived_at?: string; version: number;
}
export interface WorkflowRunStep {
  id: string; step_id: string; parent_step_id?: string; kind: WorkflowStepKind; status: "running" | "waiting" | "succeeded" | "failed" | "skipped";
  message_id?: string; block_id?: string; iteration?: number; input?: string; output?: string; error?: string; decision_id?: string;
  result?: { actor_id: string; message_id: string; block_id: string; kind: "form" | "confirm"; decision: "confirmed" | "submitted" | "cancelled"; values?: Record<string, unknown>; note?: string };
  created_at: string; started_at?: string; finished_at?: string;
}
export interface WorkflowRun {
  id: string; workspace_id: string; workflow_id: string; status: WorkflowRunStatus; trigger: "manual" | "schedule" | "event" | "handoff";
  topic_id?: string; definition_version?: number; input: string; output: string; error: string; created_by?: string;
  created_at: string; started_at?: string; finished_at?: string; steps?: WorkflowRunStep[];
}
export type ShadowDraft = Pick<WorkflowWrite, "steps" | "work_group_id">;
export interface ShadowStep {
  step_id: string; kind: WorkflowStepKind; rounds?: number[]; input?: string; target?: WorkflowStep["target"]; agent_id?: string;
  outcome?: string; max_iterations?: number; decision?: boolean; source: "recorded" | "sample" | "local" | "fixed" | "unknown";
  excerpt?: string; match?: string; evidence_step?: number; no_match?: boolean; changed?: boolean;
}
export interface ShadowResult {
  run_id: string; definition_version: number; current_version: number; before: ShadowStep[]; after: ShadowStep[];
  first_change?: number; first_divergence?: number; stopped?: "missing_sample" | "unknown_condition" | "shadow_limit";
}

export const WORKFLOW_COLORS: WorkflowColor[] = ["terra", "jade", "sky", "amber", "plum", "sage"];
export const WORKFLOW_ICONS: WorkflowIcon[] = ["sparkles", "bot", "cloud", "leaf", "sun", "moon", "zap", "globe", "palette", "code", "chart", "mail", "bell", "compass", "hammer", "rocket"];
export const CRON_PRESETS: { cron: string; key: string }[] = [
  { cron: "0 9 * * *", key: "automation.cron.daily9" }, { cron: "0 9 * * 1-5", key: "automation.cron.weekdays9" },
  { cron: "0 18 * * 1-5", key: "automation.cron.weekdays18" }, { cron: "0 10 * * 1", key: "automation.cron.monday10" },
  { cron: "0 18 * * 5", key: "automation.cron.friday18" }, { cron: "0 * * * *", key: "automation.cron.hourly" },
];
export const cronPresetKey = (cron: string | undefined): string | null => CRON_PRESETS.find((p) => p.cron === (cron ?? "").trim())?.key ?? null;

const automations = createWorkspaceResourceClient("/automations");
export const listWorkflows = (c: ClientConfig, ws: string, groupId?: string, s?: AbortSignal, archived = false) =>
  automations.list<Workflow[]>(c, ws, { work_group_id: groupId, archived: archived ? true : undefined }, s);
export const listBotWorkflows = (c: ClientConfig, ws: string, botAgentId: string, s?: AbortSignal, archived = false) =>
  !botAgentId ? Promise.resolve<Workflow[]>([]) : automations.list<Workflow[]>(c, ws, { bot_agent_id: botAgentId, archived: archived ? true : undefined }, s);
export const setWorkflowArchived = (c: ClientConfig, ws: string, id: string, archived: boolean) => patchJson<Workflow>(c, automations.item(ws, id, "/archive"), { archived });
export const duplicateWorkflow = (c: ClientConfig, ws: string, id: string) => postJson<Workflow>(c, automations.item(ws, id, "/duplicate"));
export const getWorkflow = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => automations.get<Workflow>(c, ws, id, s);
export const createWorkflow = (c: ClientConfig, ws: string, body: WorkflowWrite) => automations.create<Workflow>(c, ws, body);
export const updateWorkflow = (c: ClientConfig, ws: string, id: string, body: WorkflowWrite, version: number) => automations.put<Workflow>(c, ws, id, body, { ifMatch: version });
export const deleteWorkflow = (c: ClientConfig, ws: string, id: string) => automations.remove(c, ws, id);
export const runWorkflow = (c: ClientConfig, ws: string, id: string) => postJson<WorkflowRun>(c, automations.item(ws, id, "/runs"));
export const shadowWorkflowRun = (c: ClientConfig, ws: string, id: string, runId: string, draft?: ShadowDraft, s?: AbortSignal) =>
  postJson<ShadowResult>(c, automations.item(ws, id, `/runs/${encodeSegment(runId)}/shadow`), draft ? { draft: { steps: draft.steps, work_group_id: draft.work_group_id } } : {}, { signal: s });
export const listWorkflowRuns = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<WorkflowRun[]>(c, automations.item(ws, id, "/runs"), s);
export const getWorkflowRun = (c: ClientConfig, ws: string, id: string, runId: string, s?: AbortSignal) => getJson<WorkflowRun>(c, automations.item(ws, id, `/runs/${encodeSegment(runId)}`), s);

export type StepContainer = "root" | "true" | "false" | "body";
export interface StepPathSegment { step: WorkflowStep; container: Exclude<StepContainer, "root">; }
export interface StepLocation { step: WorkflowStep; parentId: string | null; container: StepContainer; index: number; siblings: WorkflowStep[]; path: StepPathSegment[]; inLoop: boolean; }

const BRANCHES = [["true_steps", "true"], ["false_steps", "false"], ["body", "body"]] as const;
export const newStepId = (): string => idempotencyKey();

export function countSteps(steps: WorkflowStep[] | undefined): number {
  let n = 0;
  for (const s of steps ?? []) n += 1 + countSteps(s.true_steps) + countSteps(s.false_steps) + countSteps(s.body);
  return n;
}
export function findStep(steps: WorkflowStep[], id: string): WorkflowStep | null {
  for (const s of steps) {
    if (s.id === id) return s;
    const hit = (s.true_steps && findStep(s.true_steps, id)) || (s.false_steps && findStep(s.false_steps, id)) || (s.body && findStep(s.body, id));
    if (hit) return hit;
  }
  return null;
}
export function findStepLocation(
  steps: WorkflowStep[], id: string, parentId: string | null = null, container: StepContainer = "root", path: StepPathSegment[] = [], inLoop = false,
): StepLocation | null {
  for (let index = 0; index < steps.length; index += 1) {
    const step = steps[index]!;
    if (step.id === id) return { step, parentId, container, index, siblings: steps, path, inLoop };
    for (const [key, branch] of BRANCHES) {
      const list = step[key];
      if (!list?.length) continue;
      const found = findStepLocation(list, id, step.id, branch, [...path, { step, container: branch }], inLoop || branch === "body");
      if (found) return found;
    }
  }
  return null;
}
export const containsUnguardedBreak = (step: WorkflowStep): boolean =>
  step.kind === "break" ? true : step.kind === "loop" ? false : Boolean(step.true_steps?.some(containsUnguardedBreak) || step.false_steps?.some(containsUnguardedBreak));
export const isStepDescendant = (step: WorkflowStep, targetId: string): boolean =>
  step.id === targetId || Boolean(step.true_steps?.some((c) => isStepDescendant(c, targetId)) || step.false_steps?.some((c) => isStepDescendant(c, targetId)) || step.body?.some((c) => isStepDescendant(c, targetId)));

function mapChildren(step: WorkflowStep, fn: (list: WorkflowStep[]) => WorkflowStep[]): WorkflowStep {
  const t = step.true_steps ? fn(step.true_steps) : step.true_steps;
  const f = step.false_steps ? fn(step.false_steps) : step.false_steps;
  const b = step.body ? fn(step.body) : step.body;
  return t === step.true_steps && f === step.false_steps && b === step.body
    ? step
    : { ...step, ...(t !== undefined ? { true_steps: t } : {}), ...(f !== undefined ? { false_steps: f } : {}), ...(b !== undefined ? { body: b } : {}) };
}
function mapTree(steps: WorkflowStep[], fn: (step: WorkflowStep) => WorkflowStep): WorkflowStep[] {
  let changed = false;
  const next = steps.map((s) => { const m = fn(s); if (m !== s) changed = true; return m; });
  return changed ? next : steps;
}
const insertAt = (list: WorkflowStep[], index: number, step: WorkflowStep) => {
  const i = Math.max(0, Math.min(index, list.length));
  return [...list.slice(0, i), step, ...list.slice(i)];
};

export const cloneStep = (step: WorkflowStep): WorkflowStep => ({ ...mapChildren(step, (l) => l.map(cloneStep)), id: newStepId() });
export const patchStep = (steps: WorkflowStep[], id: string, patch: Partial<WorkflowStep>): WorkflowStep[] =>
  mapTree(steps, (s) => (s.id === id ? { ...s, ...patch } : mapChildren(s, (l) => patchStep(l, id, patch))));
export function removeStep(steps: WorkflowStep[], id: string): WorkflowStep[] {
  let changed = false;
  const out: WorkflowStep[] = [];
  for (const s of steps) {
    if (s.id === id) { changed = true; continue; }
    const m = mapChildren(s, (l) => removeStep(l, id));
    if (m !== s) changed = true;
    out.push(m);
  }
  return changed ? out : steps;
}
export function insertStep(steps: WorkflowStep[], parentId: string | null, container: StepContainer, index: number, step: WorkflowStep): WorkflowStep[] {
  if (!parentId) return insertAt(steps, index, step);
  return mapTree(steps, (item) => {
    if (item.id !== parentId) return mapChildren(item, (l) => insertStep(l, parentId, container, index, step));
    const key = container === "false" ? "false_steps" : container === "body" ? "body" : "true_steps";
    return { ...item, [key]: insertAt(item[key] ?? [], index, step) };
  });
}
export const appendStep = (steps: WorkflowStep[], parentId: string | null, container: StepContainer, step: WorkflowStep) =>
  insertStep(steps, parentId, container, Number.MAX_SAFE_INTEGER, step);
export function moveStep(steps: WorkflowStep[], id: string, direction: -1 | 1): WorkflowStep[] {
  const i = steps.findIndex((s) => s.id === id);
  if (i >= 0) {
    const j = i + direction;
    if (j < 0 || j >= steps.length) return steps;
    const next = [...steps];
    [next[i], next[j]] = [next[j]!, next[i]!];
    return next;
  }
  return mapTree(steps, (s) => mapChildren(s, (l) => moveStep(l, id, direction)));
}
export function canRelocateStep(steps: WorkflowStep[], id: string, targetParentId: string | null, targetContainer: StepContainer, targetIndex: number): boolean {
  const src = findStepLocation(steps, id);
  if (!src || (targetParentId && isStepDescendant(src.step, targetParentId))) return false;
  let inLoop = false;
  if (targetParentId) {
    const parent = findStepLocation(steps, targetParentId);
    if (!parent) return false;
    inLoop = parent.inLoop || (parent.step.kind === "loop" && targetContainer === "body");
  }
  if (!inLoop && containsUnguardedBreak(src.step)) return false;
  return !(src.parentId === targetParentId && src.container === targetContainer && (targetIndex === src.index || targetIndex === src.index + 1));
}
export function relocateStep(steps: WorkflowStep[], id: string, targetParentId: string | null, targetContainer: StepContainer, targetIndex: number): WorkflowStep[] {
  if (!canRelocateStep(steps, id, targetParentId, targetContainer, targetIndex)) return steps;
  const src = findStepLocation(steps, id)!;
  const adj = src.parentId === targetParentId && src.container === targetContainer && targetIndex > src.index ? targetIndex - 1 : targetIndex;
  return insertStep(removeStep(steps, id), targetParentId, targetContainer, adj, src.step);
}
export function blankStep(kind: WorkflowStepKind, groupScoped: boolean): WorkflowStep {
  const id = newStepId();
  if (kind === "agent") return { id, kind, instruction: "", ...(groupScoped ? { target: "first" } : { agent_id: "" }) };
  if (kind === "human_gate") return { id, kind, gate: { id: "review", type: "confirm", title: "", respondent: "owner" } };
  if (kind === "handoff") return { id, kind, outcome: "", note: "" };
  if (kind === "condition") return { id, kind, condition: "", true_steps: [], false_steps: [] };
  if (kind === "loop") return { id, kind, condition: "", max_iterations: 5, body: [] };
  return { id, kind };
}
