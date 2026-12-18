import { Fragment, memo, useCallback, type DragEvent, type KeyboardEvent } from "react";

import { ConditionStepNode } from "@/components/automations/FlowConditionNode";
import { BreakStepNode, LoopStepNode } from "@/components/automations/FlowLoopAndBreakNodes";
import { CardStepNode } from "@/components/automations/FlowStepCardNode";
import { FlowStem } from "@/components/automations/StepFlowConnectors";
import {
  sameDropTarget,
  shortAria,
  stepHasLongText,
  StepHoverToolbar,
  stepSummaryText,
  type DropTarget,
  type InternalFlowContext,
  type SequenceRenderer,
} from "@/components/automations/stepFlowHelpers";
import { useI18n } from "@/lib/i18n";
import { canRelocateStep, countSteps, type StepContainer, type WorkflowStep } from "@/lib/workflows";

/** Renders an ordered sequence of workflow steps separated by directional stems. */
export const StepSequence = memo(function StepSequence({
  ctx,
  steps,
  parentId,
  container,
  inLoop,
  depth,
}: {
  ctx: InternalFlowContext;
  steps: WorkflowStep[];
  parentId: string | null;
  container: StepContainer;
  inLoop: boolean;
  depth: number;
}) {
  const isRoot = depth === 0;
  const isBranchLane = container === "true" || container === "false";
  const allowHandoffAt = (index: number) => !(isRoot && index === 0);

  return (
    <div className="flow-sequence flex w-full min-w-0 flex-col items-center">
      {steps.map((step, index) => (
        <Fragment key={step.id}>
          {index > 0 ? (
            <FlowStem
              ctx={ctx}
              heightClass={ctx.readOnly ? (isRoot ? "h-4" : "h-3.5") : isRoot ? "h-7" : "h-6"}
              arrow
              inlineAlign={isBranchLane}
              insertTarget={
                !ctx.readOnly
                  ? {
                      parentId,
                      container,
                      index,
                      allowBreak: inLoop,
                      allowHandoff: allowHandoffAt(index),
                    }
                  : undefined
              }
            />
          ) : null}
          <FlowStepNode
            ctx={ctx}
            step={step}
            parentId={parentId}
            container={container}
            index={index}
            siblingCount={steps.length}
            inLoop={inLoop}
            depth={depth}
          />
        </Fragment>
      ))}
    </div>
  );
});

const FlowStepNode = memo(function FlowStepNode({
  ctx,
  step,
  parentId,
  container,
  index,
  siblingCount,
  inLoop,
  depth,
}: {
  ctx: InternalFlowContext;
  step: WorkflowStep;
  parentId: string | null;
  container: StepContainer;
  index: number;
  siblingCount: number;
  inLoop: boolean;
  depth: number;
}) {
  const { t } = useI18n();
  const isContainer = step.kind === "condition" || step.kind === "loop";
  const collapsed = isContainer && ctx.collapsedIds.has(step.id);
  const selected = !ctx.readOnly && ctx.selectedId === step.id;
  const errorKey = !ctx.readOnly ? ctx.errors?.get(step.id) : undefined;
  const canMoveUp = index > 0;
  const canMoveDown = index < siblingCount - 1;
  const isDragging = ctx.draggingId === step.id;
  const isRoot = depth === 0;
  const childCount = isContainer
    ? countSteps(step.kind === "loop" ? step.body : [...(step.true_steps ?? []), ...(step.false_steps ?? [])])
    : 0;

  const expandable = ctx.readOnly && stepHasLongText(step);
  const expanded = expandable && ctx.expandedIds.has(step.id);

  const agent = step.agent_id ? ctx.agentsById.get(step.agent_id) : undefined;
  const fullBody = step.kind === "agent" ? step.instruction ?? "" : step.kind === "handoff" ? step.note ?? "" : "";
  const summary = stepSummaryText(fullBody);

  const handleDragStart = (event: DragEvent<HTMLDivElement>) => {
    event.stopPropagation();
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", step.id);
    ctx.setDraggingId(step.id);
  };

  const handleDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!ctx.draggingId || ctx.draggingId === step.id) return;
    const rect = event.currentTarget.getBoundingClientRect();
    const upper = event.clientY < rect.top + rect.height / 2;
    const nextTarget: DropTarget = upper
      ? { parentId, container, index }
      : { parentId, container, index: index + 1 };
    if (!canRelocateStep(ctx.rootSteps, ctx.draggingId, nextTarget.parentId, nextTarget.container, nextTarget.index)) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    event.dataTransfer.dropEffect = "move";
    if (!sameDropTarget(ctx.dropTarget, nextTarget)) {
      ctx.setDropTarget(nextTarget);
    }
  };

  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!ctx.draggingId || !ctx.dropTarget) return;
    event.preventDefault();
    event.stopPropagation();
    const dragged = ctx.draggingId;
    const target = ctx.dropTarget;
    ctx.setDraggingId(null);
    ctx.setDropTarget(null);
    ctx.onRelocate?.(dragged, target.parentId, target.container, target.index);
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (ctx.readOnly || !event.altKey) return;
    if (event.key === "ArrowUp" && canMoveUp) {
      event.preventDefault();
      ctx.onMove?.(step.id, -1);
    } else if (event.key === "ArrowDown" && canMoveDown) {
      event.preventDefault();
      ctx.onMove?.(step.id, 1);
    }
  };

  const handlers = { handleDragStart, handleDragOver, handleDrop, handleKeyDown };

  const renderSequence: SequenceRenderer = useCallback(
    (seqProps) => <StepSequence ctx={ctx} {...seqProps} />,
    [ctx],
  );

  const ariaLabel = shortAria(
    step.kind === "agent"
      ? `${agent?.name || t("automation.step.agent")} ${summary}`.trim()
      : step.kind === "condition"
        ? step.condition?.trim() || t("automation.step.condition")
        : step.kind === "loop"
          ? step.condition?.trim() || t("automation.step.loop")
          : step.kind === "human_gate"
            ? step.gate?.title.trim() || t("automation.step.human_gate")
            : t(`automation.step.${step.kind}`),
  );

  const hoverToolbar = !ctx.readOnly ? (
    <StepHoverToolbar
      stepId={step.id}
      isContainer={isContainer}
      canMoveUp={canMoveUp}
      canMoveDown={canMoveDown}
      onMove={ctx.onMove}
      onRemove={ctx.onRemove}
    />
  ) : null;

  if (step.kind === "break") {
    return (
      <BreakStepNode
        ctx={ctx}
        step={step}
        selected={selected}
        isDragging={isDragging}
        errorKey={errorKey}
        ariaLabel={ariaLabel}
        handlers={handlers}
      />
    );
  }

  if (step.kind === "loop") {
    return (
      <LoopStepNode
        ctx={ctx}
        step={step}
        isRoot={isRoot}
        depth={depth}
        selected={selected}
        collapsed={collapsed}
        childCount={childCount}
        isDragging={isDragging}
        errorKey={errorKey}
        ariaLabel={ariaLabel}
        hoverToolbar={hoverToolbar}
        handlers={handlers}
        renderSequence={renderSequence}
      />
    );
  }

  if (step.kind === "condition") {
    return (
      <ConditionStepNode
        ctx={ctx}
        step={step}
        isRoot={isRoot}
        inLoop={inLoop}
        depth={depth}
        selected={selected}
        collapsed={collapsed}
        childCount={childCount}
        isDragging={isDragging}
        errorKey={errorKey}
        ariaLabel={ariaLabel}
        hoverToolbar={hoverToolbar}
        handlers={handlers}
        renderSequence={renderSequence}
      />
    );
  }

  return (
    <CardStepNode
      ctx={ctx}
      step={step}
      agent={agent}
      fullBody={fullBody}
      summary={summary}
      index={index}
      isRoot={isRoot}
      selected={selected}
      expandable={expandable}
      expanded={expanded}
      isDragging={isDragging}
      errorKey={errorKey}
      ariaLabel={ariaLabel}
      hoverToolbar={hoverToolbar}
      handlers={handlers}
    />
  );
});
