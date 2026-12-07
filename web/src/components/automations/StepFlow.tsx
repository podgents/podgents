import { Fragment, useState, type DragEvent, type KeyboardEvent, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowRight,
  ArrowRightLeft,
  ArrowUp,
  Boxes,
  ChevronRight,
  CircleStop,
  GitBranch,
  GripVertical,
  Plus,
  Repeat2,
  Sparkles,
  Trash2,
  UserRound,
  type LucideIcon,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import {
  canRelocateStep,
  countSteps,
  type StepContainer,
  type WorkflowStep,
  type WorkflowStepKind,
} from "@/lib/workflows";

export const STEP_TONES: Record<WorkflowStepKind, { color: string; icon: LucideIcon }> = {
  agent: { color: "var(--terra)", icon: Sparkles },
  condition: { color: "var(--sky)", icon: GitBranch },
  loop: { color: "var(--plum)", icon: Repeat2 },
  break: { color: "var(--amber)", icon: CircleStop },
  handoff: { color: "var(--jade)", icon: ArrowRightLeft },
};

const LONG_TEXT_THRESHOLD = 110;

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

/** Collapses line breaks and repeated whitespace into a single readable preview line. */
export function stepSummaryText(text: string | undefined): string {
  if (!text) return "";
  return text.replace(/\s+/g, " ").trim();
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
  /** Display-only outline for detail pages with prompt disclosure and no edit controls. */
  readOnly?: boolean;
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

/**
 * Flat vertical step outline with single left guide rails for conditions and loops.
 * Avoids nested borders so deeply structured workflows keep full readable width.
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

  if (props.steps.length === 0) {
    if (readOnly) {
      return <EmptyHint className="py-10" title={t("automation.step.none")} />;
    }
    return (
      <div className="flex flex-col items-center justify-center gap-3 px-4 py-12 text-center">
        <span className="grid size-10 place-items-center rounded-xl border border-dashed border-line-2 bg-surface text-ink-3">
          <Plus className="h-4 w-4" aria-hidden="true" />
        </span>
        <span className="text-small text-ink-3">{t("automation.step.none")}</span>
        <AddStepMenu
          allowBreak={false}
          allowHandoff={false}
          groupScoped={props.groupScoped}
          onAdd={(kind) => props.onInsert?.(null, "root", 0, kind)}
          trigger={
            <Button size="sm" variant="default">
              <Plus className="ic" aria-hidden="true" />
              {t("automation.step.add")}
            </Button>
          }
        />
      </div>
    );
  }

  return (
    <div
      className={cn("flex min-w-0 flex-col", readOnly ? "gap-0.5" : "gap-0.5 pb-3")}
      onDragEnd={() => {
        setDraggingId(null);
        setDropTarget(null);
      }}
    >
      <StepList
        ctx={ctx}
        steps={props.steps}
        parentId={null}
        container="root"
        inLoop={false}
        depth={0}
      />
      {!readOnly ? (
        <div className="mt-2 px-1">
          <AddStepMenu
            allowBreak={false}
            allowHandoff
            groupScoped={props.groupScoped}
            onAdd={(kind) => props.onInsert?.(null, "root", props.steps.length, kind)}
            trigger={
              <button
                type="button"
                className="flex h-8 w-full items-center justify-center gap-1.5 rounded-[9px] border border-dashed border-line-2 text-small text-ink-3 transition-colors duration-150 hover:border-ink-4 hover:bg-surface hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                {t("automation.step.add")}
              </button>
            }
          />
        </div>
      ) : null}
    </div>
  );
}

function shortAria(text: string): string {
  return text.length > 80 ? `${text.slice(0, 80)}…` : text;
}

function StepList({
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
  const { t } = useI18n();
  const isRoot = depth === 0;
  const allowHandoffAt = (index: number) => !(isRoot && index === 0);

  return (
    <div className={cn("flex min-w-0 flex-col", ctx.readOnly && isRoot ? "divide-y divide-line-soft" : "gap-0.5")}>
      {steps.map((step, index) => (
        <Fragment key={step.id}>
          {!ctx.readOnly && index > 0 ? (
            <InsertGap
              ctx={ctx}
              parentId={parentId}
              container={container}
              index={index}
              allowBreak={inLoop}
              allowHandoff={allowHandoffAt(index)}
            />
          ) : null}
          <StepRow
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
      {!ctx.readOnly && ctx.draggingId ? (
        <TailDropZone
          ctx={ctx}
          parentId={parentId}
          container={container}
          index={steps.length}
          empty={steps.length === 0}
          label={t("automation.step.drag")}
        />
      ) : null}
    </div>
  );
}

/** Zero-height hover target between sibling steps for direct insertion without shifting layout. */
function InsertGap({
  ctx,
  parentId,
  container,
  index,
  allowBreak,
  allowHandoff,
}: {
  ctx: InternalFlowContext;
  parentId: string | null;
  container: StepContainer;
  index: number;
  allowBreak: boolean;
  allowHandoff: boolean;
}) {
  const { t } = useI18n();
  const [menuOpen, setMenuOpen] = useState(false);
  const target: DropTarget = { parentId, container, index };
  const activeDrop = sameDropTarget(ctx.dropTarget, target);

  if (ctx.draggingId) {
    return activeDrop ? <DropIndicator /> : null;
  }

  return (
    <div
      className={cn(
        "group/gap relative z-10 -my-1 flex h-2 items-center px-2",
        menuOpen && "z-20",
      )}
    >
      <span
        className={cn(
          "pointer-events-none h-px w-full bg-brand-400 transition-opacity duration-150",
          menuOpen ? "opacity-100" : "opacity-0 group-hover/gap:opacity-100 group-focus-within/gap:opacity-100",
        )}
        aria-hidden="true"
      />
      <AddStepMenu
        allowBreak={allowBreak}
        allowHandoff={allowHandoff}
        groupScoped={ctx.groupScoped}
        open={menuOpen}
        onOpenChange={setMenuOpen}
        onAdd={(kind) => ctx.onInsert?.(parentId, container, index, kind)}
        trigger={
          <button
            type="button"
            aria-label={t("automation.step.insertHere")}
            title={t("automation.step.insertHere")}
            className={cn(
              "absolute left-1/2 top-1/2 grid size-4.5 -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border border-brand-400 bg-surface text-brand-500 transition-all duration-150",
              "hover:scale-110 hover:bg-brand-solid hover:text-on-brand focus-visible:outline-none focus-visible:shadow-ring",
              menuOpen ? "opacity-100" : "opacity-0 group-hover/gap:opacity-100 group-focus-within/gap:opacity-100",
            )}
          >
            <Plus className="h-2.5 w-2.5" strokeWidth={2.4} aria-hidden="true" />
          </button>
        }
      />
    </div>
  );
}

function DropIndicator() {
  return (
    <div className="pointer-events-none relative my-0.5 flex items-center px-1" aria-hidden="true">
      <span className="size-1.5 rounded-full bg-brand-500" />
      <span className="h-[2px] flex-1 rounded-full bg-brand-500" />
    </div>
  );
}

function TailDropZone({
  ctx,
  parentId,
  container,
  index,
  empty,
  label,
}: {
  ctx: InternalFlowContext;
  parentId: string | null;
  container: StepContainer;
  index: number;
  empty: boolean;
  label: string;
}) {
  if (!ctx.draggingId) return null;
  const valid = canRelocateStep(ctx.rootSteps, ctx.draggingId, parentId, container, index);
  if (!valid) return null;
  const target: DropTarget = { parentId, container, index };
  const active = sameDropTarget(ctx.dropTarget, target);

  return (
    <div
      aria-label={label}
      onDragOver={(event) => {
        event.preventDefault();
        event.stopPropagation();
        event.dataTransfer.dropEffect = "move";
        if (!active) ctx.setDropTarget(target);
      }}
      onDrop={(event) => {
        event.preventDefault();
        event.stopPropagation();
        const dragged = ctx.draggingId || event.dataTransfer.getData("text/plain");
        if (dragged) ctx.onRelocate?.(dragged, parentId, container, index);
        ctx.setDraggingId(null);
        ctx.setDropTarget(null);
      }}
      className={cn(
        "rounded-[6px] transition-colors duration-100",
        empty ? "h-6 border border-dashed border-line-2" : "h-2.5",
        active && (empty ? "border-brand-500 bg-sage-50" : "bg-transparent"),
      )}
    >
      {active && !empty ? <DropIndicator /> : null}
    </div>
  );
}

function StepRow({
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
  const tone = STEP_TONES[step.kind];
  const Icon = tone.icon;
  const isContainer = step.kind === "condition" || step.kind === "loop";
  const collapsed = isContainer && ctx.collapsedIds.has(step.id);
  const selected = !ctx.readOnly && ctx.selectedId === step.id;
  const errorKey = !ctx.readOnly ? ctx.errors?.get(step.id) : undefined;
  const canMoveUp = index > 0;
  const canMoveDown = index < siblingCount - 1;
  const isDragging = ctx.draggingId === step.id;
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
  const showBeforeDrop = index === 0 && sameDropTarget(ctx.dropTarget, beforeTarget);
  const showAfterDrop =
    index === siblingCount - 1 && sameDropTarget(ctx.dropTarget, afterTarget);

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

  const usesAgentAvatar =
    step.kind === "agent" && Boolean(agent) && (!ctx.groupScoped || step.target === "fixed");

  const iconTile = usesAgentAvatar && agent ? (
    <AgentMark
      agentId={agent.id}
      name={agent.name}
      size={ctx.readOnly ? 28 : 24}
      showTitle={false}
    />
  ) : (
    <span
      className={cn(
        "grid flex-none place-items-center border",
        ctx.readOnly ? "size-7 rounded-[8px]" : "size-6 rounded-[7px]",
      )}
      style={{
        color: tone.color,
        borderColor: `color-mix(in srgb, ${tone.color} 24%, var(--line))`,
        background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
      }}
      aria-hidden="true"
    >
      <Icon className={ctx.readOnly ? "h-3.5 w-3.5" : "h-3 w-3"} strokeWidth={1.9} />
    </span>
  );

  const renderHeaderContent = () => {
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
                {!usesAgentAvatar ? (
                  <Boxes className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
                ) : null}
                {ctx.readOnly && step.target === "fixed" && agent ? (
                  <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
                    <EntityLink kind="agent" id={agent.id} name={agent.name} className="text-body font-semibold text-ink" />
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
                  <span className="flex-none rounded-pill bg-surface-3 px-1.5 py-px text-micro text-ink-3">
                    {step.outcome.trim()}
                  </span>
                ) : null}
              </>
            ) : agent ? (
              ctx.readOnly ? (
                <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
                  <EntityLink kind="agent" id={agent.id} name={agent.name} className="text-body font-semibold text-ink">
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
                "m-0 mt-0.5 text-small leading-relaxed",
                summary ? "text-ink-2" : "text-ink-4",
                ctx.readOnly ? "line-clamp-2" : "line-clamp-1",
              )}
            >
              {summary || t("automation.step.untitled")}
            </p>
          ) : null}
        </div>
      );
    }

    if (step.kind === "handoff") {
      const targetName = agent?.name || t("automation.step.byRules");
      return (
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="flex-none text-body font-semibold text-ink">{t("automation.step.handoff")}</span>
            <ArrowRight className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
            {ctx.readOnly && agent ? (
              <span className="relative z-10 min-w-0 truncate" onClick={(event) => event.stopPropagation()}>
                <EntityLink kind="agent" id={agent.id} name={agent.name} className="text-body font-medium text-ink-2" />
              </span>
            ) : (
              <span className="truncate text-body text-ink-2">{targetName}</span>
            )}
            {step.outcome?.trim() ? (
              <span className="flex-none rounded-pill bg-surface-3 px-1.5 py-px text-micro text-ink-3">
                {step.outcome.trim()}
              </span>
            ) : null}
          </div>
          {!expanded && summary ? (
            <p
              className={cn(
                "m-0 mt-0.5 text-small leading-relaxed text-ink-2",
                ctx.readOnly ? "line-clamp-2" : "line-clamp-1",
              )}
            >
              {summary}
            </p>
          ) : null}
        </div>
      );
    }

    if (step.kind === "condition") {
      const text = step.condition?.trim();
      return (
        <div className="min-w-0 flex-1 py-0.5">
          <p
            className={cn(
              "m-0 text-body leading-snug",
              text ? "font-medium text-ink" : "text-ink-4",
              ctx.readOnly ? "line-clamp-2" : "line-clamp-1",
            )}
          >
            {text || t("automation.step.condition")}
          </p>
        </div>
      );
    }

    if (step.kind === "loop") {
      const text = step.condition?.trim();
      return (
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1 py-0.5">
          <span
            className={cn(
              "min-w-0 truncate text-body font-medium",
              text ? "text-ink" : "text-ink-2",
            )}
          >
            {text || t("automation.step.loopFixed")}
          </span>
          <span className="flex-none rounded-pill bg-surface-3 px-2 py-px text-micro tabular-nums text-ink-3">
            {t("automation.step.iterations", { count: step.max_iterations ?? 5 })}
          </span>
        </div>
      );
    }

    return (
      <div className="min-w-0 flex-1 py-0.5">
        <span className="text-small font-medium text-ink-2">{t("automation.step.break")}</span>
      </div>
    );
  };

  const railIndent = ctx.readOnly
    ? depth === 0
      ? "ml-[47px]"
      : "ml-[21px]"
    : "ml-[19px]";

  const trueSteps = step.true_steps ?? [];
  const falseSteps = step.false_steps ?? [];
  const bodySteps = step.body ?? [];
  const showConditionBranches =
    step.kind === "condition" &&
    !collapsed &&
    (!ctx.readOnly || trueSteps.length > 0 || falseSteps.length > 0);
  const showLoopBody =
    step.kind === "loop" && !collapsed && (!ctx.readOnly || bodySteps.length > 0);

  return (
    <div
      data-step-id={step.id}
      className={cn(
        "min-w-0",
        ctx.readOnly && depth === 0 && "py-1.5 first:pt-0.5 last:pb-0.5",
        isDragging && "opacity-40",
      )}
    >
      {showBeforeDrop ? <DropIndicator /> : null}

      <div
        draggable={!ctx.readOnly}
        onDragStart={!ctx.readOnly ? handleDragStart : undefined}
        onDragOver={!ctx.readOnly ? handleDragOver : undefined}
        onDrop={!ctx.readOnly ? handleDrop : undefined}
        className={cn(
          "group/row relative flex min-w-0 items-start rounded-[10px] transition-colors duration-150",
          ctx.readOnly
            ? cn(
                "gap-2.5 rounded-[10px]",
                depth === 0 ? "px-2.5 py-1.5" : "px-2 py-1.5",
                step.kind === "break" && "py-1",
                expandable && "cursor-pointer hover:bg-surface-2",
              )
            : cn(
                "gap-2 rounded-[9px] px-2 py-1.5",
                step.kind === "break" && "py-1",
                selected
                  ? "bg-surface shadow-[0_1px_2px_rgba(20,32,27,0.06)] ring-1 ring-line-2"
                  : "hover:bg-surface-3",
                errorKey && !selected && "bg-err-bg ring-1 ring-err-line",
                errorKey && selected && "ring-1 ring-err",
              ),
        )}
      >
        {selected ? (
          <span
            className="pointer-events-none absolute bottom-2 left-[2.5px] top-2 w-[2.5px] rounded-full"
            style={{ background: errorKey ? "var(--err)" : tone.color }}
            aria-hidden="true"
          />
        ) : null}

        {!ctx.readOnly ? (
          <span
            className="pointer-events-none absolute -left-0.5 top-2.5 hidden text-ink-4 opacity-0 transition-opacity duration-150 group-hover/row:opacity-100 desk:block"
            aria-hidden="true"
          >
            <GripVertical className="h-3.5 w-3.5" />
          </span>
        ) : null}

        {ctx.readOnly && expandable ? (
          <button
            type="button"
            aria-expanded={expanded}
            aria-label={t(expanded ? "automation.step.collapse" : "automation.step.expand")}
            onClick={() => ctx.toggleExpand(step.id)}
            className="absolute inset-0 rounded-[10px] focus-visible:outline-none focus-visible:shadow-ring"
          />
        ) : null}

        {!ctx.readOnly ? (
          <button
            type="button"
            aria-current={selected ? "true" : undefined}
            aria-label={shortAria(
              step.kind === "agent"
                ? `${agent?.name || t("automation.step.agent")} ${summary}`.trim()
                : step.kind === "condition"
                  ? step.condition?.trim() || t("automation.step.condition")
                  : step.kind === "loop"
                    ? step.condition?.trim() || t("automation.step.loop")
                    : step.kind === "handoff"
                      ? t("automation.step.handoff")
                      : t("automation.step.break"),
            )}
            onClick={() => ctx.onSelect?.(step.id)}
            onKeyDown={handleKeyDown}
            className="absolute inset-0 rounded-[10px] focus-visible:outline-none focus-visible:shadow-ring"
          />
        ) : null}

        {ctx.readOnly && depth === 0 ? (
          <span className="mt-1.5 w-3.5 flex-none text-right font-mono text-micro tabular-nums text-ink-4">
            {index + 1}
          </span>
        ) : null}

        <div className="mt-px flex-none">{iconTile}</div>

        {renderHeaderContent()}

        {!ctx.readOnly ? (
          <div
            className={cn(
              "pointer-events-none absolute top-1.5 z-20 flex items-center gap-0.5 rounded-[7px] px-0.5 py-0.5 ring-1 ring-line-soft transition-opacity duration-150",
              "opacity-0 group-hover/row:pointer-events-auto group-hover/row:opacity-100 group-focus-within/row:pointer-events-auto group-focus-within/row:opacity-100",
              isContainer ? "right-8" : "right-1.5",
              selected ? "bg-surface" : "bg-surface-2",
            )}
          >
            {step.kind === "loop" ? (
              <AddStepMenu
                align="end"
                allowBreak
                allowHandoff
                groupScoped={ctx.groupScoped}
                onAdd={(kind) => ctx.onInsert?.(step.id, "body", bodySteps.length, kind)}
                trigger={
                  <button
                    type="button"
                    onClick={(event) => event.stopPropagation()}
                    aria-label={t("automation.step.addToBody")}
                    title={t("automation.step.addToBody")}
                    className="grid size-6 place-items-center rounded-[5px] text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    <Plus className="h-3 w-3" aria-hidden="true" />
                  </button>
                }
              />
            ) : null}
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
        ) : null}

        <div className="relative z-10 flex flex-none items-center gap-1 self-start pt-0.5">
          {errorKey ? (
            <span
              className="mr-0.5 size-2 rounded-full bg-err"
              title={t(errorKey)}
              aria-label={t(errorKey)}
            />
          ) : null}

          {isContainer && collapsed && childCount > 0 ? (
            <span className="rounded-pill bg-surface-3 px-1.5 py-px text-micro tabular-nums text-ink-3">
              {t("automation.step.count", { count: childCount })}
            </span>
          ) : null}

          {isContainer && (!ctx.readOnly || childCount > 0) ? (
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

          {expandable ? (
            <ChevronRight
              className={cn(
                "pointer-events-none mr-0.5 mt-1 h-3.5 w-3.5 text-ink-4 transition-transform duration-150",
                expanded && "rotate-90 text-ink-2",
              )}
              aria-hidden="true"
            />
          ) : null}
        </div>
      </div>

      {expanded ? (
        <div className={cn("mb-1.5 mr-2.5 mt-1", depth === 0 ? "ml-[62px]" : "ml-[48px]")}>
          <pre className="m-0 whitespace-pre-wrap break-words rounded-[10px] bg-surface-2 px-3.5 py-2.5 font-sans text-small leading-[1.68] text-ink-2">
            {fullBody.trim()}
          </pre>
        </div>
      ) : null}

      {showConditionBranches ? (
        <div className={cn(railIndent, "mt-0.5 flex min-w-0 flex-col gap-1.5 pb-0.5")}>
          {!ctx.readOnly || trueSteps.length > 0 ? (
            <BranchRail
              ctx={ctx}
              label={t("automation.step.then")}
              dotColor="var(--ok)"
              railColor="color-mix(in srgb, var(--ok) 28%, var(--line))"
              steps={trueSteps}
              parentId={step.id}
              container="true"
              inLoop={inLoop}
              depth={depth + 1}
            />
          ) : null}

          {!ctx.readOnly && falseSteps.length === 0 ? (
            <EmptyElseTrigger
              ctx={ctx}
              parentId={step.id}
              inLoop={inLoop}
            />
          ) : falseSteps.length > 0 ? (
            <BranchRail
              ctx={ctx}
              label={t("automation.step.else")}
              dotColor="var(--ink-4)"
              railColor="var(--line-2)"
              steps={falseSteps}
              parentId={step.id}
              container="false"
              inLoop={inLoop}
              depth={depth + 1}
            />
          ) : null}
        </div>
      ) : null}

      {showLoopBody ? (
        <div
          className={cn(
            railIndent,
            "mt-0.5 flex min-w-0 flex-col gap-0.5 border-l-[1.5px] pb-0.5",
            ctx.readOnly ? "pl-2.5" : "pl-2",
          )}
          style={{ borderColor: "color-mix(in srgb, var(--plum) 28%, var(--line))" }}
        >
          <StepList
            ctx={ctx}
            steps={bodySteps}
            parentId={step.id}
            container="body"
            inLoop
            depth={depth + 1}
          />
          {!ctx.readOnly && bodySteps.length === 0 ? (
            <InlineAddButton
              label={t("automation.step.addShort")}
              allowBreak
              allowHandoff
              groupScoped={ctx.groupScoped}
              onAdd={(kind) => ctx.onInsert?.(step.id, "body", 0, kind)}
            />
          ) : null}
        </div>
      ) : null}

      {showAfterDrop ? <DropIndicator /> : null}
    </div>
  );
}

function BranchRail({
  ctx,
  label,
  dotColor,
  railColor,
  steps,
  parentId,
  container,
  inLoop,
  depth,
}: {
  ctx: InternalFlowContext;
  label: string;
  dotColor: string;
  railColor: string;
  steps: WorkflowStep[];
  parentId: string;
  container: "true" | "false";
  inLoop: boolean;
  depth: number;
}) {
  const { t } = useI18n();
  return (
    <div
      className={cn(
        "group/branch flex min-w-0 flex-col gap-0.5 border-l-[1.5px]",
        ctx.readOnly ? "pl-2.5" : "pl-2",
      )}
      style={{ borderColor: railColor }}
    >
      <div className="flex items-center gap-1.5 px-1.5 py-0.5">
        <span className="size-1.5 flex-none rounded-full" style={{ background: dotColor }} aria-hidden="true" />
        <span className="text-micro font-medium text-ink-3">{label}</span>
        {!ctx.readOnly && steps.length > 0 ? (
          <AddStepMenu
            align="end"
            allowBreak={inLoop}
            allowHandoff
            groupScoped={ctx.groupScoped}
            onAdd={(kind) => ctx.onInsert?.(parentId, container, steps.length, kind)}
            trigger={
              <button
                type="button"
                aria-label={t(container === "true" ? "automation.step.addToThen" : "automation.step.addToElse")}
                title={t(container === "true" ? "automation.step.addToThen" : "automation.step.addToElse")}
                className="ml-auto grid size-5 place-items-center rounded-[5px] text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <Plus className="h-3 w-3" aria-hidden="true" />
              </button>
            }
          />
        ) : null}
      </div>
      <StepList
        ctx={ctx}
        steps={steps}
        parentId={parentId}
        container={container}
        inLoop={inLoop}
        depth={depth}
      />
      {!ctx.readOnly && steps.length === 0 ? (
        <InlineAddButton
          label={t("automation.step.addShort")}
          allowBreak={inLoop}
          allowHandoff
          groupScoped={ctx.groupScoped}
          onAdd={(kind) => ctx.onInsert?.(parentId, container, 0, kind)}
        />
      ) : null}
    </div>
  );
}

function EmptyElseTrigger({
  ctx,
  parentId,
  inLoop,
}: {
  ctx: InternalFlowContext;
  parentId: string;
  inLoop: boolean;
}) {
  const { t } = useI18n();
  const target: DropTarget = { parentId, container: "false", index: 0 };
  const activeDrop = sameDropTarget(ctx.dropTarget, target);
  const canDrop = Boolean(
    ctx.draggingId && canRelocateStep(ctx.rootSteps, ctx.draggingId, parentId, "false", 0),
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
          if (dragged) ctx.onRelocate?.(dragged, parentId, "false", 0);
        }}
        className={cn(
          "flex items-center gap-1.5 border-l-[1.5px] border-dashed border-line-2 pl-2 py-1 text-micro text-ink-3 transition-colors",
          activeDrop && "border-brand-500 bg-sage-50 text-brand-soft",
        )}
      >
        <span className="size-1.5 rounded-full bg-ink-4" aria-hidden="true" />
        {t("automation.step.else")}
      </div>
    );
  }

  return (
    <div className="border-l-[1.5px] border-dashed border-line pl-2.5">
      <AddStepMenu
        allowBreak={inLoop}
        allowHandoff
        groupScoped={ctx.groupScoped}
        onAdd={(kind) => ctx.onInsert?.(parentId, "false", 0, kind)}
        trigger={
          <button
            type="button"
            className="inline-flex items-center gap-1 rounded-[6px] px-1.5 py-0.5 text-micro text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <Plus className="h-3 w-3" aria-hidden="true" />
            {t("automation.step.addElse")}
          </button>
        }
      />
    </div>
  );
}

function InlineAddButton({
  label,
  allowBreak,
  allowHandoff,
  groupScoped,
  onAdd,
}: {
  label: string;
  allowBreak: boolean;
  allowHandoff: boolean;
  groupScoped: boolean;
  onAdd: (kind: WorkflowStepKind) => void;
}) {
  return (
    <div className="px-1 pt-0.5">
      <AddStepMenu
        allowBreak={allowBreak}
        allowHandoff={allowHandoff}
        groupScoped={groupScoped}
        onAdd={onAdd}
        trigger={
          <button
            type="button"
            className="inline-flex items-center gap-1 rounded-[6px] px-1.5 py-0.5 text-micro text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <Plus className="h-3 w-3" aria-hidden="true" />
            {label}
          </button>
        }
      />
    </div>
  );
}

/** Compact step-type picker popover shared by outline triggers and empty-state buttons. */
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
      <PopoverContent className="w-[244px] p-1.5" align={align}>
        <div className="flex flex-col gap-0.5">
          {options
            .filter((option) => option.enabled)
            .map((option) => {
              const tone = STEP_TONES[option.kind];
              const Icon = tone.icon;
              return (
                <button
                  key={option.kind}
                  type="button"
                  onClick={() => {
                    onAdd(option.kind);
                    setOpen(false);
                  }}
                  className="flex w-full items-center gap-2.5 rounded-[9px] px-2 py-1.5 text-left transition-colors duration-150 hover:bg-surface-3 focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <span
                    className="grid size-7 flex-none place-items-center rounded-[7px] border"
                    style={{
                      color: tone.color,
                      borderColor: `color-mix(in srgb, ${tone.color} 24%, var(--line))`,
                      background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
                    }}
                    aria-hidden="true"
                  >
                    <Icon className="h-3.5 w-3.5" strokeWidth={1.9} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <b className="block truncate text-small font-semibold text-ink">{option.title}</b>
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
