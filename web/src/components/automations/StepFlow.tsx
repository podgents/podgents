import { useCallback, useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { StepSequence } from "@/components/automations/FlowStepNode";
import { AddStepMenu, TriggerNode } from "@/components/automations/StepFlowChrome";
import { FlowStem } from "@/components/automations/StepFlowConnectors";
import {
  collectContainerStepIds,
  collectExpandableStepIds,
  STEP_TONES,
  stepHasLongText,
  stepSummaryText,
  type DropTarget,
  type InternalFlowContext,
} from "@/components/automations/stepFlowHelpers";
import { EmptyHint } from "@/components/ui/empty";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type {
  StepContainer,
  WorkflowColor,
  WorkflowStep,
  WorkflowStepKind,
  WorkflowTrigger,
} from "@/lib/workflows";

export {
  AddStepMenu,
  collectContainerStepIds,
  collectExpandableStepIds,
  STEP_TONES,
  stepHasLongText,
  stepSummaryText,
};

export interface StepFlowProps {
  steps: WorkflowStep[];
  agents: Agent[];
  groupName: string;
  groupScoped: boolean;
  /** Optional trigger rendered as the starting head node of the flowchart. */
  trigger?: WorkflowTrigger;
  nextRunAt?: string;
  workflowColor?: WorkflowColor;
  enabled?: boolean;
  triggerSelected?: boolean;
  triggerError?: string;
  onSelectTrigger?: () => void;
  selectedId?: string | null;
  onSelect?: (id: string) => void;
  onInsert?: (parentId: string | null, container: StepContainer, index: number, kind: WorkflowStepKind) => void;
  onRemove?: (id: string) => void;
  onMove?: (id: string, direction: -1 | 1) => void;
  onRelocate?: (id: string, parentId: string | null, container: StepContainer, index: number) => void;
  /** Map of step id to i18n validation error key. */
  errors?: Map<string, string>;
  /** Collapsed branch/loop step ids controlled by parent (optional). */
  collapsedIds?: Set<string>;
  onToggleCollapse?: (id: string) => void;
  /** Expanded body step ids for read-only long-prompt disclosure (optional). */
  expandedIds?: Set<string>;
  onToggleExpand?: (id: string) => void;
  /** Display-only flowchart for detail pages with prompt disclosure and no edit controls. */
  readOnly?: boolean;
  className?: string;
}

const STARTER_KINDS: WorkflowStepKind[] = ["agent", "human_gate", "condition", "loop"];

/**
 * Structured flowchart for automations.
 *
 * Renders triggers, agent tasks, condition forks, loop containers, and break exits
 * along a clean vertical spine with inline insertion points and drag reordering.
 */
export function StepFlow(props: StepFlowProps) {
  const { t } = useI18n();
  const [localCollapsed, setLocalCollapsed] = useState<Set<string>>(() => new Set());
  const [localExpanded, setLocalExpanded] = useState<Set<string>>(() => new Set());
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dropTarget, setDropTarget] = useState<DropTarget | null>(null);

  const collapsedIds = props.collapsedIds ?? localCollapsed;
  const expandedIds = props.expandedIds ?? localExpanded;

  const { onToggleCollapse, onToggleExpand } = props;

  const toggleCollapse = useCallback(
    (id: string) => {
      if (onToggleCollapse) {
        onToggleCollapse(id);
        return;
      }
      setLocalCollapsed((current) => {
        const next = new Set(current);
        if (next.has(id)) next.delete(id);
        else next.add(id);
        return next;
      });
    },
    [onToggleCollapse],
  );

  const toggleExpand = useCallback(
    (id: string) => {
      if (onToggleExpand) {
        onToggleExpand(id);
        return;
      }
      setLocalExpanded((current) => {
        const next = new Set(current);
        if (next.has(id)) next.delete(id);
        else next.add(id);
        return next;
      });
    },
    [onToggleExpand],
  );

  const agentsById = useMemo(
    () => new Map(props.agents.map((agent) => [agent.id, agent])),
    [props.agents],
  );
  const readOnly = Boolean(props.readOnly);
  const live = props.enabled !== false;

  const ctx: InternalFlowContext = useMemo(
    () => ({
      rootSteps: props.steps,
      agentsById,
      groupName: props.groupName,
      groupScoped: props.groupScoped,
      readOnly,
      selectedId: props.selectedId ?? null,
      errors: props.errors,
      collapsedIds,
      toggleCollapse,
      expandedIds,
      toggleExpand,
      onSelect: props.onSelect,
      onInsert: props.onInsert,
      onRemove: props.onRemove,
      onMove: props.onMove,
      onRelocate: props.onRelocate,
      draggingId,
      setDraggingId,
      dropTarget,
      setDropTarget,
    }),
    [
      props.steps,
      agentsById,
      props.groupName,
      props.groupScoped,
      readOnly,
      props.selectedId,
      props.errors,
      collapsedIds,
      toggleCollapse,
      expandedIds,
      toggleExpand,
      props.onSelect,
      props.onInsert,
      props.onRemove,
      props.onMove,
      props.onRelocate,
      draggingId,
      dropTarget,
    ],
  );

  return (
    <div
      className={cn(
        "automation-flow-stage flex min-w-0 flex-col items-center px-4 py-4 desk:px-6 desk:py-5",
        !readOnly && "min-h-full",
        props.className,
      )}
      onDragEnd={() => {
        setDraggingId(null);
        setDropTarget(null);
      }}
    >
      <div className="flex w-full max-w-[760px] flex-col items-center">
        {props.trigger ? (
          <TriggerNode
            trigger={props.trigger}
            nextRunAt={props.nextRunAt}
            enabled={live}
            selected={Boolean(!readOnly && props.triggerSelected)}
            errorKey={!readOnly ? props.triggerError : undefined}
            readOnly={readOnly}
            onSelect={props.onSelectTrigger}
          />
        ) : null}

        {props.steps.length === 0 ? (
          <>
            {props.trigger ? <FlowStem ctx={ctx} heightClass="h-5" arrow /> : null}

            {readOnly ? (
              <div className="flow-node-card w-full max-w-[400px] rounded-[8px] border-dashed px-4 py-6">
                <EmptyHint className="py-0" title={t("automation.step.none")} />
              </div>
            ) : (
              <div className="flow-node-card flow-node-enter w-full max-w-[440px] rounded-[8px] p-2.5">
                <div className="flex flex-col gap-1.5">
                  {STARTER_KINDS.map((kind) => {
                    const Icon = STEP_TONES[kind].icon;
                    return (
                      <button
                        key={kind}
                        type="button"
                        onClick={() => props.onInsert?.(null, "root", 0, kind)}
                        className="group flex items-center gap-2.5 rounded-[7px] border border-line bg-surface-2 px-2.5 py-2 text-left transition-colors duration-150 hover:border-line-2 hover:bg-surface focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <span
                          className="grid size-7 flex-none place-items-center rounded-[6px] border border-line bg-surface text-ink-2"
                          aria-hidden="true"
                        >
                          <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
                        </span>
                        <span className="min-w-0 flex-1">
                          <b className="block text-body font-medium text-ink">{t(`automation.step.${kind}`)}</b>
                          <span className="block truncate text-micro text-ink-3">
                            {t(`automation.step.${kind}Hint`)}
                          </span>
                        </span>
                        <Plus
                          className="h-3.5 w-3.5 flex-none text-ink-4 transition-colors duration-150 group-hover:text-ink"
                          aria-hidden="true"
                        />
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </>
        ) : (
          <>
            {props.trigger ? (
              <FlowStem
                ctx={ctx}
                heightClass={readOnly ? "h-4" : "h-7"}
                arrow
                insertTarget={
                  !readOnly
                    ? { parentId: null, container: "root", index: 0, allowBreak: false, allowHandoff: false }
                    : undefined
                }
              />
            ) : null}

            <StepSequence
              ctx={ctx}
              steps={props.steps}
              parentId={null}
              container="root"
              inLoop={false}
              depth={0}
            />

            <FlowStem
              ctx={ctx}
              heightClass={readOnly ? "h-3.5" : "h-5"}
              insertTarget={
                !readOnly && ctx.draggingId
                  ? {
                      parentId: null,
                      container: "root",
                      index: props.steps.length,
                      allowBreak: false,
                      allowHandoff: true,
                    }
                  : undefined
              }
            />

            {readOnly ? (
              <span className="size-2 rounded-full bg-line-2" aria-hidden="true" />
            ) : (
              <AddStepMenu
                align="center"
                allowBreak={false}
                allowHandoff
                groupScoped={props.groupScoped}
                onAdd={(kind) => props.onInsert?.(null, "root", props.steps.length, kind)}
                trigger={
                  <button
                    type="button"
                    className="inline-flex h-7 items-center gap-1.5 rounded-[7px] border border-dashed border-line-2 bg-surface px-3 text-small font-medium text-ink-2 transition-colors duration-150 hover:border-brand-500 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("automation.step.add")}
                  </button>
                }
              />
            )}
          </>
        )}
      </div>
    </div>
  );
}
