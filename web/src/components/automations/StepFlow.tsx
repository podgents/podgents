import { Fragment, useState, type DragEvent, type KeyboardEvent, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowRight,
  ArrowRightLeft,
  ArrowUp,
  Boxes,
  ChevronRight,
  CircleStop,
  CornerUpRight,
  GitBranch,
  GripVertical,
  Plus,
  Repeat2,
  Sparkles,
  Trash2,
  UserRound,
  UserCheck,
  type LucideIcon,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { triggerIcon, triggerLabel, triggerMode } from "@/components/automations/TriggerPopover";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import {
  canRelocateStep,
  countSteps,
  type StepContainer,
  type WorkflowColor,
  type WorkflowStep,
  type WorkflowStepKind,
  type WorkflowTrigger,
} from "@/lib/workflows";

export const STEP_TONES: Record<WorkflowStepKind, { color: string; icon: LucideIcon }> = {
  agent: { color: "var(--ink-2)", icon: Sparkles },
  condition: { color: "var(--ink-2)", icon: GitBranch },
  loop: { color: "var(--ink-2)", icon: Repeat2 },
  break: { color: "var(--ink-2)", icon: CircleStop },
  human_gate: { color: "var(--amber)", icon: UserCheck },
  handoff: { color: "var(--ink-2)", icon: ArrowRightLeft },
};

const LONG_TEXT_THRESHOLD = 110;
const PREVIOUS_TOKEN_RE = /(\{\{previous\}\})/g;

/** Returns true when a step carries multi-line or long body text worth expanding on demand. */
export function stepHasLongText(step: WorkflowStep): boolean {
  const text = step.kind === "agent" ? step.instruction : step.kind === "handoff" ? step.note : "";
  if (!text) return false;
  const trimmed = text.trim();
  return trimmed.includes("\n") || trimmed.length > LONG_TEXT_THRESHOLD;
}

/** Collects every step id in the tree whose body text can expand in read-only mode. */
export function collectExpandableStepIds(steps: WorkflowStep[]): string[] {
  const ids: string[] = [];
  const walk = (list: WorkflowStep[]) => {
    for (const step of list) {
      if (stepHasLongText(step)) ids.push(step.id);
      if (step.true_steps) walk(step.true_steps);
      if (step.false_steps) walk(step.false_steps);
      if (step.body) walk(step.body);
    }
  };
  walk(steps);
  return ids;
}

/** Collects every container step id (condition or loop) in the tree. */
export function collectContainerStepIds(steps: WorkflowStep[]): string[] {
  const ids: string[] = [];
  const walk = (list: WorkflowStep[]) => {
    for (const step of list) {
      if (step.kind === "condition" || step.kind === "loop") ids.push(step.id);
      if (step.true_steps) walk(step.true_steps);
      if (step.false_steps) walk(step.false_steps);
      if (step.body) walk(step.body);
    }
  };
  walk(steps);
  return ids;
}

/** Collapses line breaks and repeated whitespace into a single readable preview line. */
export function stepSummaryText(text: string | undefined): string {
  if (!text) return "";
  return text.replace(/\s+/g, " ").trim();
}

/** Renders text with `{{previous}}` data-flow tokens highlighted as compact monospace chips. */
function TokenizedText({ text }: { text: string }) {
  const parts = text.split(PREVIOUS_TOKEN_RE);
  if (parts.length === 1) return <>{text}</>;
  return (
    <>
      {parts.map((part, index) =>
        part === "{{previous}}" ? (
          <code
            key={index}
            className="mx-0.5 inline-flex items-center rounded-[4px] border border-line bg-surface-2 px-1 py-0 align-baseline font-mono text-[10.5px] font-medium text-ink-2"
          >
            {part}
          </code>
        ) : (
          <Fragment key={index}>{part}</Fragment>
        ),
      )}
    </>
  );
}

interface DropTarget {
  parentId: string | null;
  container: StepContainer;
  index: number;
}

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

interface InternalFlowContext {
  rootSteps: WorkflowStep[];
  agentsById: Map<string, Agent>;
  groupName: string;
  groupScoped: boolean;
  readOnly: boolean;
  selectedId: string | null;
  errors?: Map<string, string>;
  collapsedIds: Set<string>;
  toggleCollapse: (id: string) => void;
  expandedIds: Set<string>;
  toggleExpand: (id: string) => void;
  onSelect?: (id: string) => void;
  onInsert?: (parentId: string | null, container: StepContainer, index: number, kind: WorkflowStepKind) => void;
  onRemove?: (id: string) => void;
  onMove?: (id: string, direction: -1 | 1) => void;
  onRelocate?: (id: string, parentId: string | null, container: StepContainer, index: number) => void;
  draggingId: string | null;
  setDraggingId: (id: string | null) => void;
  dropTarget: DropTarget | null;
  setDropTarget: (target: DropTarget | null) => void;
}

function sameDropTarget(left: DropTarget | null, right: DropTarget): boolean {
  return Boolean(
    left &&
      left.parentId === right.parentId &&
      left.container === right.container &&
      left.index === right.index,
  );
}

function shortAria(text: string): string {
  return text.length > 80 ? `${text.slice(0, 80)}…` : text;
}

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

  const toggleCollapse = (id: string) => {
    if (props.onToggleCollapse) {
      props.onToggleCollapse(id);
      return;
    }
    setLocalCollapsed((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleExpand = (id: string) => {
    if (props.onToggleExpand) {
      props.onToggleExpand(id);
      return;
    }
    setLocalExpanded((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const agentsById = new Map(props.agents.map((agent) => [agent.id, agent]));
  const readOnly = Boolean(props.readOnly);
  const live = props.enabled !== false;

  const ctx: InternalFlowContext = {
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
  };

  const starterKinds: WorkflowStepKind[] = ["agent", "human_gate", "condition", "loop"];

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
                  {starterKinds.map((kind) => {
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

/** Head trigger node anchored at the start of the flowchart. */
function TriggerNode({
  trigger,
  nextRunAt,
  enabled,
  selected,
  errorKey,
  readOnly,
  onSelect,
}: {
  trigger: WorkflowTrigger;
  nextRunAt?: string;
  enabled: boolean;
  selected: boolean;
  errorKey?: string;
  readOnly: boolean;
  onSelect?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const mode = triggerMode(trigger);
  const Icon = triggerIcon(trigger);
  const label = triggerLabel(trigger, t, format.dateTime);
  const interactive = !readOnly && Boolean(onSelect);

  const metaParts: string[] = [];
  if (nextRunAt) {
    metaParts.push(t("automation.trigger.next", { time: format.dateTime(nextRunAt) }));
  }
  if (mode !== "manual" && mode !== "event" && trigger.timezone) {
    metaParts.push(trigger.timezone);
  }
  const metaText = metaParts.join(" · ");

  const content = (
    <div className="flex min-w-0 items-center gap-2.5">
      <span
        className="grid size-7 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
        aria-hidden="true"
      >
        <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center gap-2">
          <b className="truncate text-body font-semibold text-ink">{label}</b>
          <span
            className={cn(
              "size-1.5 flex-none rounded-full",
              enabled ? "bg-ok" : "bg-ink-4",
            )}
            aria-hidden="true"
          />
        </span>
        {metaText ? (
          <span className="mt-0.5 block truncate font-mono text-micro tabular-nums text-ink-3">
            {metaText}
          </span>
        ) : null}
      </span>
      {errorKey ? (
        <span className="size-2 flex-none rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
      ) : null}
      {interactive ? (
        <ChevronRight
          className={cn(
            "h-3.5 w-3.5 flex-none transition-colors duration-150",
            selected ? "text-ink-2" : "text-ink-4",
          )}
          aria-hidden="true"
        />
      ) : null}
    </div>
  );

  if (interactive) {
    return (
      <button
        type="button"
        data-flow-node="trigger"
        data-interactive="true"
        data-selected={selected ? "true" : undefined}
        data-error={errorKey ? "true" : undefined}
        aria-current={selected ? "true" : undefined}
        aria-label={`${t("automation.trigger")} · ${label}`}
        onClick={onSelect}
        className="flow-node-card w-full max-w-[460px] rounded-[8px] px-3 py-2 text-left focus-visible:outline-none focus-visible:shadow-ring"
      >
        {content}
      </button>
    );
  }

  return (
    <div
      data-flow-node="trigger"
      className="flow-node-card w-full max-w-[460px] rounded-[8px] px-3 py-2"
    >
      {content}
    </div>
  );
}

interface InsertSpec {
  parentId: string | null;
  container: StepContainer;
  index: number;
  allowBreak: boolean;
  allowHandoff: boolean;
}

/**
 * Directional vertical connector stem between sequential flowchart nodes.
 * Hosts an inline `+` insertion trigger in edit mode and serves as a drag-and-drop landing slot.
 */
function FlowStem({
  ctx,
  heightClass = "h-5",
  arrow = false,
  inlineAlign = false,
  insertTarget,
}: {
  ctx: InternalFlowContext;
  heightClass?: string;
  arrow?: boolean;
  inlineAlign?: boolean;
  insertTarget?: InsertSpec;
}) {
  const { t } = useI18n();
  const [menuOpen, setMenuOpen] = useState(false);

  const dropSpec: DropTarget | null = insertTarget
    ? { parentId: insertTarget.parentId, container: insertTarget.container, index: insertTarget.index }
    : null;
  const canDrop = Boolean(
    ctx.draggingId &&
      dropSpec &&
      canRelocateStep(ctx.rootSteps, ctx.draggingId, dropSpec.parentId, dropSpec.container, dropSpec.index),
  );
  const activeDrop = Boolean(dropSpec && sameDropTarget(ctx.dropTarget, dropSpec));

  if (ctx.draggingId && canDrop && dropSpec) {
    return (
      <div
        onDragOver={(event) => {
          event.preventDefault();
          event.stopPropagation();
          event.dataTransfer.dropEffect = "move";
          if (!activeDrop) ctx.setDropTarget(dropSpec);
        }}
        onDrop={(event) => {
          event.preventDefault();
          event.stopPropagation();
          const dragged = ctx.draggingId || event.dataTransfer.getData("text/plain");
          ctx.setDraggingId(null);
          ctx.setDropTarget(null);
          if (dragged) ctx.onRelocate?.(dragged, dropSpec.parentId, dropSpec.container, dropSpec.index);
        }}
        className="relative flex h-8 w-full max-w-[420px] items-center justify-center py-1"
      >
        <div
          className={cn(
            "flex h-5 w-full items-center justify-center rounded-[6px] border border-dashed transition-colors duration-150",
            activeDrop
              ? "border-brand-500 bg-sage-50"
              : "border-line-2 bg-surface/60",
          )}
        >
          <span className={cn("h-0.5 w-10 rounded-full", activeDrop ? "bg-brand-500" : "bg-line-2")} />
        </div>
      </div>
    );
  }

  return (
    <div
      className={cn(
        "group/stem relative flex w-full flex-none items-center justify-center",
        inlineAlign && "flow-stem-inline",
        heightClass,
        menuOpen && "z-30",
      )}
    >
      <span className="relative flex h-full flex-col items-center">
        <span className="h-full w-px bg-line-2" aria-hidden="true" />
        {arrow ? (
          <svg
            width="7"
            height="5"
            viewBox="0 0 7 5"
            className="pointer-events-none absolute -bottom-px left-1/2 -translate-x-1/2 text-ink-4"
            aria-hidden="true"
          >
            <path
              d="M0.75 0.75L3.5 3.75L6.25 0.75"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.25"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        ) : null}

        {!ctx.readOnly && insertTarget && !ctx.draggingId ? (
          <AddStepMenu
            align="center"
            allowBreak={insertTarget.allowBreak}
            allowHandoff={insertTarget.allowHandoff}
            groupScoped={ctx.groupScoped}
            open={menuOpen}
            onOpenChange={setMenuOpen}
            onAdd={(kind) =>
              ctx.onInsert?.(insertTarget.parentId, insertTarget.container, insertTarget.index, kind)
            }
            trigger={
              <button
                type="button"
                aria-label={t("automation.step.insertHere")}
                title={t("automation.step.insertHere")}
                className={cn(
                  "absolute left-1/2 top-1/2 z-10 grid size-4 -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
                  menuOpen
                    ? "border-brand-500 bg-brand-solid text-on-brand"
                    : "border-line-2 bg-surface text-ink-4 hover:border-brand-500 hover:bg-brand-solid hover:text-on-brand",
                )}
              >
                <Plus className="h-2.5 w-2.5" strokeWidth={2.4} aria-hidden="true" />
              </button>
            }
          />
        ) : null}
      </span>
    </div>
  );
}

function StepSequence({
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
}

function FlowStepNode({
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
  const Icon = STEP_TONES[step.kind].icon;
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

  const beforeTarget: DropTarget = { parentId, container, index };
  const afterTarget: DropTarget = { parentId, container, index: index + 1 };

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
    const nextTarget = upper ? beforeTarget : afterTarget;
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
    <div
      className={cn(
        "pointer-events-none absolute top-1.5 z-20 flex items-center gap-0.5 rounded-[6px] border border-line bg-surface px-0.5 py-0.5 transition-opacity duration-150",
        "opacity-0 group-hover/node:pointer-events-auto group-hover/node:opacity-100 group-focus-within/node:pointer-events-auto group-focus-within/node:opacity-100",
        isContainer ? "right-8" : "right-1.5",
      )}
    >
      {canMoveUp ? (
        <button
          type="button"
          onClick={(event) => {
            event.stopPropagation();
            ctx.onMove?.(step.id, -1);
          }}
          aria-label={t("automation.step.moveUp")}
          title={t("automation.step.moveUp")}
          className="grid size-6 place-items-center rounded-[5px] text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
        >
          <ArrowUp className="h-3 w-3" aria-hidden="true" />
        </button>
      ) : null}
      {canMoveDown ? (
        <button
          type="button"
          onClick={(event) => {
            event.stopPropagation();
            ctx.onMove?.(step.id, 1);
          }}
          aria-label={t("automation.step.moveDown")}
          title={t("automation.step.moveDown")}
          className="grid size-6 place-items-center rounded-[5px] text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
        >
          <ArrowDown className="h-3 w-3" aria-hidden="true" />
        </button>
      ) : null}
      <button
        type="button"
        onClick={(event) => {
          event.stopPropagation();
          ctx.onRemove?.(step.id);
        }}
        aria-label={t("automation.step.remove")}
        title={t("automation.step.remove")}
        className="grid size-6 place-items-center rounded-[5px] text-ink-3 transition-colors hover:bg-err-bg hover:text-err focus-visible:outline-none focus-visible:shadow-ring"
      >
        <Trash2 className="h-3 w-3" aria-hidden="true" />
      </button>
    </div>
  ) : null;

  /* ---- Break node ---- */
  if (step.kind === "break") {
    return (
      <div
        data-step-id={step.id}
        draggable={!ctx.readOnly}
        onDragStart={!ctx.readOnly ? handleDragStart : undefined}
        onDragOver={!ctx.readOnly ? handleDragOver : undefined}
        onDrop={!ctx.readOnly ? handleDrop : undefined}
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
            onKeyDown={handleKeyDown}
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
  }

  /* ---- Loop container ---- */
  if (step.kind === "loop") {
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
          onDragStart={!ctx.readOnly ? handleDragStart : undefined}
          onDragOver={!ctx.readOnly ? handleDragOver : undefined}
          onDrop={!ctx.readOnly ? handleDrop : undefined}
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
              onKeyDown={handleKeyDown}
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

          <div className="relative z-10 flex flex-none items-center gap-1">
            {errorKey ? (
              <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
            ) : null}
            {collapsed && childCount > 0 ? (
              <span className="rounded-[5px] border border-line bg-surface-2 px-1.5 py-px font-mono text-micro tabular-nums text-ink-3">
                {t("automation.step.count", { count: childCount })}
              </span>
            ) : null}
            {!ctx.readOnly || childCount > 0 ? (
              <button
                type="button"
                aria-expanded={!collapsed}
                aria-label={t(collapsed ? "automation.step.expand" : "automation.step.collapse")}
                onClick={(event) => {
                  event.stopPropagation();
                  ctx.toggleCollapse(step.id);
                }}
                className="grid size-6 place-items-center rounded-[6px] text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <ChevronRight
                  className={cn("h-3.5 w-3.5 transition-transform duration-150", !collapsed && "rotate-90")}
                  aria-hidden="true"
                />
              </button>
            ) : null}
          </div>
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

            {bodySteps.length > 0 ? (
              <StepSequence
                ctx={ctx}
                steps={bodySteps}
                parentId={step.id}
                container="body"
                inLoop
                depth={depth + 1}
              />
            ) : null}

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
  }

  /* ---- Condition decision node + branches ---- */
  if (step.kind === "condition") {
    const trueSteps = step.true_steps ?? [];
    const falseSteps = step.false_steps ?? [];
    const text = step.condition?.trim();
    const showBranches = !collapsed && (!ctx.readOnly || trueSteps.length > 0 || falseSteps.length > 0);
    const singleBypassReadOnly = ctx.readOnly && falseSteps.length === 0 && trueSteps.length > 0;

    return (
      <div
        data-step-id={step.id}
        className={cn(
          "flex w-full min-w-0 flex-col items-center",
          isDragging && "opacity-40",
        )}
      >
        <div
          draggable={!ctx.readOnly}
          onDragStart={!ctx.readOnly ? handleDragStart : undefined}
          onDragOver={!ctx.readOnly ? handleDragOver : undefined}
          onDrop={!ctx.readOnly ? handleDrop : undefined}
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
              onKeyDown={handleKeyDown}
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

          <div className="relative z-10 flex flex-none items-center gap-1">
            {errorKey ? (
              <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
            ) : null}
            {collapsed && childCount > 0 ? (
              <span className="rounded-[5px] border border-line bg-surface-2 px-1.5 py-px font-mono text-micro tabular-nums text-ink-3">
                {t("automation.step.count", { count: childCount })}
              </span>
            ) : null}
            {!ctx.readOnly || childCount > 0 ? (
              <button
                type="button"
                aria-expanded={!collapsed}
                aria-label={t(collapsed ? "automation.step.expand" : "automation.step.collapse")}
                onClick={(event) => {
                  event.stopPropagation();
                  ctx.toggleCollapse(step.id);
                }}
                className="grid size-6 place-items-center rounded-[6px] text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <ChevronRight
                  className={cn("h-3.5 w-3.5 transition-transform duration-150", !collapsed && "rotate-90")}
                  aria-hidden="true"
                />
              </button>
            ) : null}
          </div>
        </div>

        {showBranches ? (
          singleBypassReadOnly ? (
            depth >= 1 ? (
              /* Nested read-only single branch: align cleanly along an indented left rail */
              <div className="mt-2 flex w-full flex-col">
                <div className="ml-[23px] flex flex-col gap-1.5 border-l border-line-2 pl-3">
                  <div>
                    <span className="inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2">
                      <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                      {t("automation.step.then")}
                    </span>
                  </div>
                  <div className="flow-compact-lane flex w-full flex-col items-start">
                    <StepSequence
                      ctx={ctx}
                      steps={trueSteps}
                      parentId={step.id}
                      container="true"
                      inLoop={inLoop}
                      depth={depth + 1}
                    />
                  </div>
                </div>
              </div>
            ) : (
              /* Root read-only single branch: keep true steps centered with a quiet dashed bypass */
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
                    <StepSequence
                      ctx={ctx}
                      steps={trueSteps}
                      parentId={step.id}
                      container="true"
                      inLoop={inLoop}
                      depth={depth + 1}
                    />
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
                {/* True branch lane */}
                <div className="flow-fork-lane">
                  <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
                    <span
                      className="absolute inset-y-0 right-0 rounded-tl-[6px] border-l border-t border-line-2"
                      style={{ left: "calc(50% - 0.5px)" }}
                    />
                  </div>

                  <div className="flow-fork-lane-body">
                    <div className="flow-fork-pill-wrap flex w-full items-center justify-center">
                      <span className="inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2">
                        <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                        {t("automation.step.then")}
                      </span>
                    </div>

                    {trueSteps.length > 0 || !ctx.readOnly ? (
                      <FlowStem
                        ctx={ctx}
                        heightClass={trueSteps.length > 0 ? "h-3" : "h-2.5"}
                        arrow={trueSteps.length > 0}
                        inlineAlign
                        insertTarget={
                          !ctx.readOnly && ctx.draggingId
                            ? {
                                parentId: step.id,
                                container: "true",
                                index: 0,
                                allowBreak: inLoop,
                                allowHandoff: true,
                              }
                            : undefined
                        }
                      />
                    ) : null}

                    {trueSteps.length > 0 ? (
                      <StepSequence
                        ctx={ctx}
                        steps={trueSteps}
                        parentId={step.id}
                        container="true"
                        inLoop={inLoop}
                        depth={depth + 1}
                      />
                    ) : null}

                    {!ctx.readOnly ? (
                      <>
                        {trueSteps.length > 0 ? (
                          <FlowStem
                            ctx={ctx}
                            heightClass="h-4"
                            inlineAlign
                            insertTarget={
                              ctx.draggingId
                                ? {
                                    parentId: step.id,
                                    container: "true",
                                    index: trueSteps.length,
                                    allowBreak: inLoop,
                                    allowHandoff: true,
                                  }
                                : undefined
                            }
                          />
                        ) : null}
                        <EmptyLaneSlot
                          ctx={ctx}
                          parentId={step.id}
                          container="true"
                          index={trueSteps.length}
                          allowBreak={inLoop}
                          label={trueSteps.length === 0 ? t("automation.step.addToThen") : t("automation.step.addShort")}
                          compact={trueSteps.length > 0}
                        />
                      </>
                    ) : null}

                    <span className="flow-fork-tail min-h-[10px] w-px flex-1 bg-line-2" aria-hidden="true" />
                  </div>

                  <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
                    <span
                      className="absolute inset-y-0 right-0 rounded-bl-[6px] border-b border-l border-line-2"
                      style={{ left: "calc(50% - 0.5px)" }}
                    />
                  </div>
                </div>

                {/* False branch lane */}
                <div className="flow-fork-lane">
                  <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
                    <span
                      className={cn(
                        "absolute inset-y-0 left-0 rounded-tr-[6px] border-r border-t border-line-2",
                        falseSteps.length === 0 && "border-dashed",
                      )}
                      style={{ right: "calc(50% - 0.5px)" }}
                    />
                  </div>

                  <div className="flow-fork-lane-body">
                    {falseSteps.length > 0 ? (
                      <>
                        <div className="flow-fork-pill-wrap flex w-full items-center justify-center">
                          <span className="inline-flex items-center gap-1.5 rounded-[5px] border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-3">
                            <span className="size-1.5 rounded-full bg-ink-4" aria-hidden="true" />
                            {t("automation.step.else")}
                          </span>
                        </div>
                        <FlowStem
                          ctx={ctx}
                          heightClass="h-3"
                          arrow
                          inlineAlign
                          insertTarget={
                            !ctx.readOnly && ctx.draggingId
                              ? {
                                  parentId: step.id,
                                  container: "false",
                                  index: 0,
                                  allowBreak: inLoop,
                                  allowHandoff: true,
                                }
                              : undefined
                          }
                        />
                      </>
                    ) : null}

                    {falseSteps.length > 0 ? (
                      <StepSequence
                        ctx={ctx}
                        steps={falseSteps}
                        parentId={step.id}
                        container="false"
                        inLoop={inLoop}
                        depth={depth + 1}
                      />
                    ) : null}

                    {!ctx.readOnly ? (
                      <>
                        {falseSteps.length > 0 ? (
                          <FlowStem
                            ctx={ctx}
                            heightClass="h-4"
                            inlineAlign
                            insertTarget={
                              ctx.draggingId
                                ? {
                                    parentId: step.id,
                                    container: "false",
                                    index: falseSteps.length,
                                    allowBreak: inLoop,
                                    allowHandoff: true,
                                  }
                                : undefined
                            }
                          />
                        ) : null}
                        <EmptyLaneSlot
                          ctx={ctx}
                          parentId={step.id}
                          container="false"
                          index={falseSteps.length}
                          allowBreak={inLoop}
                          label={
                            falseSteps.length === 0 ? t("automation.step.addElse") : t("automation.step.addShort")
                          }
                          compact={falseSteps.length > 0}
                        />
                      </>
                    ) : null}

                    <span
                      className={cn(
                        "flow-fork-tail min-h-[10px] w-px flex-1",
                        falseSteps.length === 0
                          ? "border-l border-dashed border-line-2 bg-transparent"
                          : "bg-line-2",
                      )}
                      aria-hidden="true"
                    />
                  </div>

                  <div className="flow-fork-curve relative h-3.5 w-full" aria-hidden="true">
                    <span
                      className={cn(
                        "absolute inset-y-0 left-0 rounded-br-[6px] border-b border-r border-line-2",
                        falseSteps.length === 0 && "border-dashed",
                      )}
                      style={{ right: "calc(50% - 0.5px)" }}
                    />
                  </div>
                </div>
              </div>
            </div>
          )
        ) : null}
      </div>
    );
  }

  /* ---- Agent task & Handoff cards ---- */
  const usesAgentAvatar =
    step.kind === "agent" && Boolean(agent) && (!ctx.groupScoped || step.target === "fixed");

  const iconTile =
    usesAgentAvatar && agent ? (
      <AgentMark agentId={agent.id} name={agent.name} size={24} showTitle={false} />
    ) : (
      <span
        className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
        aria-hidden="true"
      >
        <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
      </span>
    );

  const renderCardBody = () => {
    if (step.kind === "human_gate") {
      return (
        <div className="min-w-0 flex-1">
          <b className="block text-body font-semibold text-ink">{t("automation.step.human_gate")}</b>
          <p className="m-0 mt-0.5 line-clamp-2 break-words text-small text-ink-2">
            {step.gate?.title || t("automation.gate.question")}
          </p>
        </div>
      );
    }
    if (step.kind === "agent") {
      const targetLabel = ctx.groupScoped
        ? step.target === "fixed"
          ? agent?.name || t("automation.step.agentEmpty")
          : step.target === "rule"
            ? t("automation.step.byRules")
            : ctx.groupName || t("automation.step.target.first")
        : agent?.name || t("automation.step.agentEmpty");
      const missingAgent =
        (!ctx.groupScoped && !agent) || (ctx.groupScoped && step.target === "fixed" && !agent);

      return (
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            {ctx.groupScoped ? (
              <>
                {!usesAgentAvatar ? <Boxes className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" /> : null}
                {ctx.readOnly && step.target === "fixed" && agent ? (
                  <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
                    <EntityLink
                      kind="agent"
                      id={agent.id}
                      name={agent.name}
                      className="text-body font-semibold text-ink"
                    />
                  </span>
                ) : (
                  <span
                    className={cn(
                      "truncate text-body font-semibold",
                      missingAgent ? "font-medium text-ink-4" : "text-ink",
                    )}
                  >
                    {targetLabel}
                  </span>
                )}
                {step.target === "rule" && step.outcome?.trim() ? (
                  <span className="flex-none rounded-[5px] border border-line bg-surface-2 px-1.5 py-px text-micro text-ink-3">
                    {step.outcome.trim()}
                  </span>
                ) : null}
              </>
            ) : agent ? (
              ctx.readOnly ? (
                <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
                  <EntityLink
                    kind="agent"
                    id={agent.id}
                    name={agent.name}
                    className="text-body font-semibold text-ink"
                  >
                    <span className="truncate">{agent.name}</span>
                  </EntityLink>
                </span>
              ) : (
                <span className="truncate text-body font-semibold text-ink">{agent.name}</span>
              )
            ) : (
              <>
                <UserRound className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                <span className="truncate text-body font-medium text-ink-4">{targetLabel}</span>
              </>
            )}
          </div>

          {!expanded ? (
            <p
              className={cn(
                "m-0 mt-0.5 line-clamp-2 text-small leading-[1.48]",
                summary ? "text-ink-2" : "text-ink-4",
              )}
            >
              {summary ? <TokenizedText text={summary} /> : t("automation.step.untitled")}
            </p>
          ) : null}
        </div>
      );
    }

    const targetName = agent?.name || t("automation.step.byRules");
    return (
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5">
          <span className="flex-none text-body font-semibold text-ink">{t("automation.step.handoff")}</span>
          <ArrowRight className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
          {ctx.readOnly && agent ? (
            <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
              <EntityLink
                kind="agent"
                id={agent.id}
                name={agent.name}
                className="text-body font-medium text-ink-2"
              />
            </span>
          ) : (
            <span className="truncate text-body text-ink-2">{targetName}</span>
          )}
          {step.outcome?.trim() ? (
            <span className="flex-none rounded-[5px] border border-line bg-surface-2 px-1.5 py-px text-micro text-ink-3">
              {step.outcome.trim()}
            </span>
          ) : null}
        </div>
        {!expanded && summary ? (
          <p className="m-0 mt-0.5 line-clamp-2 text-small leading-[1.48] text-ink-2">{summary}</p>
        ) : null}
      </div>
    );
  };

  return (
    <div
      data-step-id={step.id}
      draggable={!ctx.readOnly}
      onDragStart={!ctx.readOnly ? handleDragStart : undefined}
      onDragOver={!ctx.readOnly ? handleDragOver : undefined}
      onDrop={!ctx.readOnly ? handleDrop : undefined}
      data-interactive={!ctx.readOnly || expandable ? "true" : undefined}
      data-selected={selected ? "true" : undefined}
      data-error={errorKey ? "true" : undefined}
      className={cn(
        "flow-node-card group/node relative w-full min-w-0 rounded-[8px] px-3 py-2",
        isRoot ? "max-w-[460px]" : "max-w-full",
        isDragging && "opacity-40",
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

      {ctx.readOnly && expandable ? (
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={t(expanded ? "automation.step.collapse" : "automation.step.expand")}
          onClick={() => ctx.toggleExpand(step.id)}
          className="absolute inset-0 rounded-[8px] focus-visible:outline-none focus-visible:shadow-ring"
        />
      ) : null}

      {!ctx.readOnly ? (
        <button
          type="button"
          aria-current={selected ? "true" : undefined}
          aria-label={ariaLabel}
          onClick={() => ctx.onSelect?.(step.id)}
          onKeyDown={handleKeyDown}
          className="absolute inset-0 rounded-[8px] focus-visible:outline-none focus-visible:shadow-ring"
        />
      ) : null}

      <div className="flex min-w-0 items-start gap-2.5">
        <div className="mt-0.5 flex-none">{iconTile}</div>
        {renderCardBody()}
        <div className="relative z-10 flex flex-none items-center gap-1 pt-0.5">
          {errorKey ? (
            <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
          ) : null}
          {isRoot && !errorKey && !expandable ? (
            <span
              className={cn(
                "font-mono text-[10.5px] tabular-nums text-ink-4 transition-opacity duration-150",
                !ctx.readOnly && "group-hover/node:opacity-0 group-focus-within/node:opacity-0",
              )}
            >
              {String(index + 1).padStart(2, "0")}
            </span>
          ) : null}
          {expandable ? (
            <ChevronRight
              className={cn(
                "pointer-events-none h-3.5 w-3.5 text-ink-4 transition-transform duration-150",
                expanded && "rotate-90 text-ink-2",
              )}
              aria-hidden="true"
            />
          ) : null}
        </div>
      </div>

      {hoverToolbar}

      {expanded ? (
        <div className="relative z-10 mt-2 border-t border-line-soft pt-2">
          <pre className="m-0 whitespace-pre-wrap break-words rounded-[6px] border border-line-soft bg-surface-2 px-2.5 py-2 font-sans text-small leading-[1.6] text-ink-2">
            <TokenizedText text={fullBody.trim()} />
          </pre>
        </div>
      ) : null}
    </div>
  );
}

/** Dashed inline button & drag-drop landing slot inside a branch or loop container. */
function EmptyLaneSlot({
  ctx,
  parentId,
  container,
  index,
  allowBreak,
  label,
  compact = false,
}: {
  ctx: InternalFlowContext;
  parentId: string;
  container: Exclude<StepContainer, "root">;
  index: number;
  allowBreak: boolean;
  label: string;
  compact?: boolean;
}) {
  const target: DropTarget = { parentId, container, index };
  const activeDrop = sameDropTarget(ctx.dropTarget, target);
  const canDrop = Boolean(
    ctx.draggingId && canRelocateStep(ctx.rootSteps, ctx.draggingId, parentId, container, index),
  );

  if (ctx.draggingId) {
    if (!canDrop) return null;
    return (
      <div
        onDragOver={(event) => {
          event.preventDefault();
          event.stopPropagation();
          event.dataTransfer.dropEffect = "move";
          if (!activeDrop) ctx.setDropTarget(target);
        }}
        onDrop={(event) => {
          event.preventDefault();
          event.stopPropagation();
          const dragged = ctx.draggingId;
          ctx.setDraggingId(null);
          ctx.setDropTarget(null);
          if (dragged) ctx.onRelocate?.(dragged, parentId, container, index);
        }}
        className={cn(
          "flex w-full items-center justify-center rounded-[7px] border border-dashed px-3 py-2 text-micro font-medium transition-colors duration-150",
          activeDrop
            ? "border-brand-500 bg-sage-50 text-brand-soft"
            : "border-line-2 bg-surface/60 text-ink-3",
        )}
      >
        {label}
      </div>
    );
  }

  return (
    <AddStepMenu
      align="center"
      allowBreak={allowBreak}
      allowHandoff
      groupScoped={ctx.groupScoped}
      onAdd={(kind) => ctx.onInsert?.(parentId, container, index, kind)}
      trigger={
        <button
          type="button"
          className={cn(
            "inline-flex items-center justify-center gap-1.5 border border-dashed border-line-2 bg-surface/70 text-ink-3 transition-colors duration-150 hover:border-brand-500 hover:bg-surface hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
            compact
              ? "flow-lane-slot-compact h-7 rounded-[6px] px-2.5 text-micro font-medium"
              : "w-full rounded-[7px] px-3 py-2 text-small font-medium",
          )}
        >
          <Plus className="h-3 w-3 flex-none" aria-hidden="true" />
          <span className="truncate">{label}</span>
        </button>
      }
    />
  );
}

/** Compact step-type picker popover shared by inline connectors and empty-state buttons. */
export function AddStepMenu({
  onAdd,
  allowBreak,
  allowHandoff,
  groupScoped,
  trigger,
  align = "start",
  open: controlledOpen,
  onOpenChange,
}: {
  onAdd: (kind: WorkflowStepKind) => void;
  allowBreak: boolean;
  allowHandoff: boolean;
  groupScoped: boolean;
  trigger: ReactNode;
  align?: "start" | "center" | "end";
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  const { t } = useI18n();
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const open = controlledOpen ?? uncontrolledOpen;
  const setOpen = onOpenChange ?? setUncontrolledOpen;

  const options: { kind: WorkflowStepKind; title: string; hint: string; enabled: boolean }[] = [
    { kind: "agent", title: t("automation.step.agent"), hint: t("automation.step.agentHint"), enabled: true },
    { kind: "human_gate", title: t("automation.step.human_gate"), hint: t("automation.step.human_gateHint"), enabled: true },
    {
      kind: "handoff",
      title: t("automation.step.handoff"),
      hint: t("automation.step.handoffHint"),
      enabled: groupScoped && allowHandoff,
    },
    {
      kind: "condition",
      title: t("automation.step.condition"),
      hint: t("automation.step.conditionHint"),
      enabled: true,
    },
    { kind: "loop", title: t("automation.step.loop"), hint: t("automation.step.loopHint"), enabled: true },
    { kind: "break", title: t("automation.step.break"), hint: t("automation.step.breakHint"), enabled: allowBreak },
  ];

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent className="w-[240px] p-1" align={align}>
        <div className="flex flex-col gap-0.5">
          {options
            .filter((option) => option.enabled)
            .map((option) => {
              const Icon = STEP_TONES[option.kind].icon;
              return (
                <button
                  key={option.kind}
                  type="button"
                  onClick={() => {
                    onAdd(option.kind);
                    setOpen(false);
                  }}
                  className="flex w-full items-center gap-2.5 rounded-[7px] px-2 py-1.5 text-left transition-colors duration-150 hover:bg-surface-3 focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <span
                    className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
                    aria-hidden="true"
                  >
                    <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <b className="block truncate text-small font-medium text-ink">{option.title}</b>
                    <span className="block truncate text-micro text-ink-3">{option.hint}</span>
                  </span>
                </button>
              );
            })}
        </div>
      </PopoverContent>
    </Popover>
  );
}
