import { memo, type ReactNode } from "react";
import { GitBranch, GripVertical } from "lucide-react";

import { EmptyLaneSlot, FlowStem } from "@/components/automations/StepFlowConnectors";
import {
  ContainerCollapseControls,
  type InternalFlowContext,
  type SequenceRenderer,
  type StepInteractionHandlers,
} from "@/components/automations/stepFlowHelpers";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { WorkflowStep } from "@/lib/workflows";

/** Renders a condition decision node along with its single-bypass or dual-lane branch tree. */
export const ConditionStepNode = memo(function ConditionStepNode({
  ctx,
  step,
  isRoot,
  inLoop,
  depth,
  selected,
  collapsed,
  childCount,
  isDragging,
  errorKey,
  ariaLabel,
  hoverToolbar,
  handlers,
  renderSequence,
}: {
  ctx: InternalFlowContext;
  step: WorkflowStep;
  isRoot: boolean;
  inLoop: boolean;
  depth: number;
  selected: boolean;
  collapsed: boolean;
  childCount: number;
  isDragging: boolean;
  errorKey?: string;
  ariaLabel: string;
  hoverToolbar: ReactNode;
  handlers: StepInteractionHandlers;
  renderSequence: SequenceRenderer;
}) {
  const { t } = useI18n();
  const trueSteps = step.true_steps ?? [];
  const falseSteps = step.false_steps ?? [];
  const text = step.condition?.trim();
  const showBranches = !collapsed && (!ctx.readOnly || trueSteps.length > 0 || falseSteps.length > 0);
  const singleBypassReadOnly = ctx.readOnly && falseSteps.length === 0 && trueSteps.length > 0;

  return (
    <div
      data-step-id={step.id}
      className={cn("flex w-full min-w-0 flex-col items-center", isDragging && "opacity-40")}
    >
      <div
        draggable={!ctx.readOnly}
        onDragStart={!ctx.readOnly ? handlers.handleDragStart : undefined}
        onDragOver={!ctx.readOnly ? handlers.handleDragOver : undefined}
        onDrop={!ctx.readOnly ? handlers.handleDrop : undefined}
        data-interactive={!ctx.readOnly ? "true" : undefined}
        data-selected={selected ? "true" : undefined}
        data-error={errorKey ? "true" : undefined}
        className={cn(
          "flow-node-card group/node relative flex w-full items-center gap-2.5 rounded-[8px] px-3 py-2",
          isRoot ? "max-w-[460px]" : "max-w-full",
        )}
      >
        {!ctx.readOnly ? (
          <span
            className="pointer-events-none absolute left-1 top-1/2 hidden -translate-y-1/2 text-ink-4 opacity-0 transition-opacity duration-150 group-hover/node:opacity-100 desk:block"
            aria-hidden="true"
          >
            <GripVertical className="h-3 w-3" />
          </span>
        ) : null}

        {!ctx.readOnly ? (
          <button
            type="button"
            aria-current={selected ? "true" : undefined}
            aria-label={ariaLabel}
            onClick={() => ctx.onSelect?.(step.id)}
            onKeyDown={handlers.handleKeyDown}
            className="absolute inset-0 rounded-[8px] focus-visible:outline-none focus-visible:shadow-ring"
          />
        ) : null}

        <span
          className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
          aria-hidden="true"
        >
          <GitBranch className="h-3.5 w-3.5" strokeWidth={1.8} />
        </span>

        <div className="min-w-0 flex-1">
          <p
            className={cn(
              "m-0 line-clamp-2 text-body leading-snug",
              text ? "font-medium text-ink" : "text-ink-4",
            )}
          >
            {text === "gate.approved" ? t("automation.gate.approved") : text || t("automation.step.condition")}
          </p>
        </div>

        {hoverToolbar}

        <ContainerCollapseControls
          stepId={step.id}
          readOnly={ctx.readOnly}
          collapsed={collapsed}
          childCount={childCount}
          errorKey={errorKey}
          onToggleCollapse={ctx.toggleCollapse}
        />
      </div>

      {showBranches ? (
        singleBypassReadOnly ? (
          depth >= 1 ? (
            <div className="mt-2 flex w-full flex-col">
              <div className="ml-[23px] flex flex-col gap-1.5 border-l border-line-2 pl-3">
                <div>
                  <span className="inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2">
                    <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                    {t("automation.step.then")}
                  </span>
                </div>
                <div className="flow-compact-lane flex w-full flex-col items-start">
                  {renderSequence({
                    steps: trueSteps,
                    parentId: step.id,
                    container: "true",
                    inLoop,
                    depth: depth + 1,
                  })}
                </div>
              </div>
            </div>
          ) : (
            <div className="flex w-full flex-col items-center">
              <span className="h-2.5 w-px bg-line-2" aria-hidden="true" />
              <div className="relative flex w-full max-w-[508px] flex-col items-center">
                <span
                  className="pointer-events-none absolute bottom-0 left-1/2 right-1.5 top-0 hidden rounded-r-[8px] border-b border-r border-t border-dashed border-line sm:block"
                  aria-hidden="true"
                />
                <span className="relative z-10 h-2.5 w-px bg-line-2" aria-hidden="true" />
                <span className="relative z-10 inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2">
                  <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                  {t("automation.step.then")}
                </span>
                <FlowStem ctx={ctx} heightClass="h-3" arrow />
                <div className="relative z-10 w-full px-0 sm:px-6">
                  {renderSequence({
                    steps: trueSteps,
                    parentId: step.id,
                    container: "true",
                    inLoop,
                    depth: depth + 1,
                  })}
                </div>
                <span className="relative z-10 h-2.5 w-px bg-line-2" aria-hidden="true" />
              </div>
            </div>
          )
        ) : (
          <div className="flex w-full flex-col items-center">
            <span
              className="flow-fork-entry h-2.5 w-px bg-line-2"
              data-compact={depth >= 1 ? "true" : undefined}
              aria-hidden="true"
            />

            <div className="flow-fork" data-compact={depth >= 1 ? "true" : undefined}>
              <BranchForkLane
                ctx={ctx}
                stepId={step.id}
                side="true"
                steps={trueSteps}
                inLoop={inLoop}
                depth={depth}
                renderSequence={renderSequence}
              />
              <BranchForkLane
                ctx={ctx}
                stepId={step.id}
                side="false"
                steps={falseSteps}
                inLoop={inLoop}
                depth={depth}
                renderSequence={renderSequence}
              />
            </div>
          </div>
        )
      ) : null}
    </div>
  );
});

const BranchForkLane = memo(function BranchForkLane({
  ctx,
  stepId,
  side,
  steps,
  inLoop,
  depth,
  renderSequence,
}: {
  ctx: InternalFlowContext;
  stepId: string;
  side: "true" | "false";
  steps: WorkflowStep[];
  inLoop: boolean;
  depth: number;
  renderSequence: SequenceRenderer;
}) {
  const { t } = useI18n();
  const isTrue = side === "true";
  const dashed = !isTrue && steps.length === 0;
  const showHeader = isTrue || steps.length > 0;

  return (
    <div className="flow-fork-lane">
      <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
        <span
          className={cn(
            "absolute inset-y-0 border-t border-line-2",
            isTrue ? "right-0 rounded-tl-[6px] border-l" : "left-0 rounded-tr-[6px] border-r",
            dashed && "border-dashed",
          )}
          style={isTrue ? { left: "calc(50% - 0.5px)" } : { right: "calc(50% - 0.5px)" }}
        />
      </div>

      <div className="flow-fork-lane-body">
        {showHeader ? (
          <>
            <div className="flow-fork-pill-wrap flex w-full items-center justify-center">
              <span
                className={cn(
                  "inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium",
                  isTrue ? "text-ink-2" : "text-ink-3",
                )}
              >
                <span className={cn("size-1.5 rounded-full", isTrue ? "bg-ok" : "bg-ink-4")} aria-hidden="true" />
                {t(isTrue ? "automation.step.then" : "automation.step.else")}
              </span>
            </div>

            {isTrue ? (
              steps.length > 0 || !ctx.readOnly ? (
                <FlowStem
                  ctx={ctx}
                  heightClass={steps.length > 0 ? "h-3" : "h-2.5"}
                  arrow={steps.length > 0}
                  inlineAlign
                  insertTarget={
                    !ctx.readOnly && ctx.draggingId
                      ? {
                          parentId: stepId,
                          container: "true",
                          index: 0,
                          allowBreak: inLoop,
                          allowHandoff: true,
                        }
                      : undefined
                  }
                />
              ) : null
            ) : (
              <FlowStem
                ctx={ctx}
                heightClass="h-3"
                arrow
                inlineAlign
                insertTarget={
                  !ctx.readOnly && ctx.draggingId
                    ? {
                        parentId: stepId,
                        container: "false",
                        index: 0,
                        allowBreak: inLoop,
                        allowHandoff: true,
                      }
                    : undefined
                }
              />
            )}
          </>
        ) : null}

        {steps.length > 0
          ? renderSequence({
              steps,
              parentId: stepId,
              container: side,
              inLoop,
              depth: depth + 1,
            })
          : null}

        {!ctx.readOnly ? (
          <>
            {steps.length > 0 ? (
              <FlowStem
                ctx={ctx}
                heightClass="h-4"
                inlineAlign
                insertTarget={
                  ctx.draggingId
                    ? {
                        parentId: stepId,
                        container: side,
                        index: steps.length,
                        allowBreak: inLoop,
                        allowHandoff: true,
                      }
                    : undefined
                }
              />
            ) : null}
            <EmptyLaneSlot
              ctx={ctx}
              parentId={stepId}
              container={side}
              index={steps.length}
              allowBreak={inLoop}
              label={
                steps.length === 0
                  ? t(isTrue ? "automation.step.addToThen" : "automation.step.addElse")
                  : t("automation.step.addShort")
              }
              compact={steps.length > 0}
            />
          </>
        ) : null}

        <span
          className={cn(
            "flow-fork-tail min-h-[10px] w-px flex-1",
            dashed ? "border-l border-dashed border-line-2 bg-transparent" : "bg-line-2",
          )}
          aria-hidden="true"
        />
      </div>

      <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
        <span
          className={cn(
            "absolute inset-y-0 border-b border-line-2",
            isTrue ? "right-0 rounded-bl-[6px] border-l" : "left-0 rounded-br-[6px] border-r",
            dashed && "border-dashed",
          )}
          style={isTrue ? { left: "calc(50% - 0.5px)" } : { right: "calc(50% - 0.5px)" }}
        />
      </div>
    </div>
  );
});
