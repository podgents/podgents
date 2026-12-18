import type { WorkflowStep, WorkflowStepKind } from "./types";

/** Pure tree traversal and immutable editing helpers for recursive workflow steps. */

/** Stable ids for new nodes; the server also fills missing ids. */
export function newStepId(): string {
  const crypto = globalThis.crypto;
  if (crypto && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `step-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** Counts nodes recursively, used by gallery cards. */
export function countSteps(steps: WorkflowStep[] | undefined): number {
  if (!steps) return 0;
  return steps.reduce(
    (total, step) =>
      total + 1 + countSteps(step.true_steps) + countSteps(step.false_steps) + countSteps(step.body),
    0,
  );
}

/** Finds a step by id without copying the tree. */
export function findStep(steps: WorkflowStep[], id: string): WorkflowStep | null {
  for (const step of steps) {
    if (step.id === id) return step;
    const nested =
      findStep(step.true_steps ?? [], id) ??
      findStep(step.false_steps ?? [], id) ??
      findStep(step.body ?? [], id);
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

/** Constructs an empty workflow step node initialized for the given kind. */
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
