import { memo, type ReactNode } from "react";
import { CircleStop, CornerUpRight, GripVertical, Repeat2, Trash2 } from "lucide-react";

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

/** Renders an inline loop-exit break step pill. */
export const BreakStepNode = memo(function BreakStepNode({
  ctx,
  step,
  selected,
  isDragging,
  errorKey,
  ariaLabel,
  handlers,
}: {
  ctx: InternalFlowContext;
  step: WorkflowStep;
  selected: boolean;
  isDragging: boolean;
  errorKey?: string;
  ariaLabel: string;
  handlers: StepInteractionHandlers;
}) {
  const { t } = useI18n();

  return (
    <div
      data-step-id={step.id}
      draggable={!ctx.readOnly}
      onDragStart={!ctx.readOnly ? handlers.handleDragStart : undefined}
      onDragOver={!ctx.readOnly ? handlers.handleDragOver : undefined}
      onDrop={!ctx.readOnly ? handlers.handleDrop : undefined}
      data-interactive={!ctx.readOnly ? "true" : undefined}
      data-selected={selected ? "true" : undefined}
      data-error={errorKey ? "true" : undefined}
      className={cn(
        "flow-node-card flow-break-node group/node relative inline-flex max-w-full items-center gap-1.5 rounded-[6px] px-2.5 py-1",
        isDragging && "opacity-40",
      )}
    >
      {!ctx.readOnly ? (
        <button
          type="button"
          aria-current={selected ? "true" : undefined}
          aria-label={ariaLabel}
          onClick={() => ctx.onSelect?.(step.id)}
          onKeyDown={handlers.handleKeyDown}
          className="absolute inset-0 rounded-[6px] focus-visible:outline-none focus-visible:shadow-ring"
        />
      ) : null}
      <CircleStop className="h-3.5 w-3.5 flex-none text-ink-3" strokeWidth={1.8} aria-hidden="true" />
      <span className="text-small font-medium text-ink-2">{t("automation.step.break")}</span>
      <CornerUpRight className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
      {!ctx.readOnly ? (
        <button
          type="button"
          onClick={(event) => {
            event.stopPropagation();
            ctx.onRemove?.(step.id);
          }}
          aria-label={t("automation.step.remove")}
          title={t("automation.step.remove")}
          className="relative z-10 -mr-1 grid size-4 place-items-center rounded-[4px] text-ink-4 opacity-0 transition-opacity hover:bg-err-bg hover:text-err group-hover/node:opacity-100 group-focus-within/node:opacity-100 focus-visible:outline-none focus-visible:shadow-ring"
        >
          <Trash2 className="h-2.5 w-2.5" aria-hidden="true" />
        </button>
      ) : null}
    </div>
  );
});

/** Renders a loop frame header and its collapsible inner body sequence. */
export const LoopStepNode = memo(function LoopStepNode({
  ctx,
  step,
  isRoot,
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
  const bodySteps = step.body ?? [];
  const text = step.condition?.trim();
  const showBody = !collapsed && (!ctx.readOnly || bodySteps.length > 0);

  return (
    <div
      data-step-id={step.id}
      data-selected={selected ? "true" : undefined}
      data-error={errorKey ? "true" : undefined}
      className={cn(
        "flow-loop-frame w-full min-w-0",
        isRoot ? "max-w-[508px]" : "max-w-full",
        isDragging && "opacity-40",
      )}
    >
      <div
        draggable={!ctx.readOnly}
        onDragStart={!ctx.readOnly ? handlers.handleDragStart : undefined}
        onDragOver={!ctx.readOnly ? handlers.handleDragOver : undefined}
        onDrop={!ctx.readOnly ? handlers.handleDrop : undefined}
        className={cn(
          "group/node relative flex items-center gap-2.5 bg-surface px-3 py-2",
          showBody ? "rounded-t-[9px] border-b border-line" : "rounded-[9px]",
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
            className={cn(
              "absolute inset-0 focus-visible:outline-none focus-visible:shadow-ring",
              showBody ? "rounded-t-[9px]" : "rounded-[9px]",
            )}
          />
        ) : null}

        <span
          className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
          aria-hidden="true"
        >
          <Repeat2 className="h-3.5 w-3.5" strokeWidth={1.8} />
        </span>

        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
          <span className={cn("min-w-0 truncate text-body font-medium", text ? "text-ink" : "text-ink-2")}>
            {text || t("automation.step.loopFixed")}
          </span>
          <span className="flex-none rounded-[5px] border border-line bg-surface-2 px-1.5 py-px font-mono text-micro tabular-nums text-ink-3">
            {t("automation.step.iterations", { count: step.max_iterations ?? 5 })}
          </span>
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

      {showBody ? (
        <div className="flex flex-col items-center px-3 py-2.5">
          {!ctx.readOnly && ctx.draggingId ? (
            <FlowStem
              ctx={ctx}
              heightClass="h-4"
              insertTarget={{
                parentId: step.id,
                container: "body",
                index: 0,
                allowBreak: true,
                allowHandoff: true,
              }}
            />
          ) : null}

          {bodySteps.length > 0
            ? renderSequence({
                steps: bodySteps,
                parentId: step.id,
                container: "body",
                inLoop: true,
                depth: depth + 1,
              })
            : null}

          {!ctx.readOnly ? (
            <>
              {bodySteps.length > 0 ? (
                <FlowStem
                  ctx={ctx}
                  heightClass="h-4"
                  insertTarget={
                    ctx.draggingId
                      ? {
                          parentId: step.id,
                          container: "body",
                          index: bodySteps.length,
                          allowBreak: true,
                          allowHandoff: true,
                        }
                      : undefined
                  }
                />
              ) : null}
              <EmptyLaneSlot
                ctx={ctx}
                parentId={step.id}
                container="body"
                index={bodySteps.length}
                allowBreak
                label={bodySteps.length === 0 ? t("automation.step.addToBody") : t("automation.step.addShort")}
                compact={bodySteps.length > 0}
              />
            </>
          ) : null}
        </div>
      ) : null}
    </div>
  );
});
