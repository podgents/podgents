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
  type LucideIcon,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { WORKFLOW_COLOR_VARS } from "@/components/automations/AutomationMark";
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
  agent: { color: "var(--terra)", icon: Sparkles },
  condition: { color: "var(--sky)", icon: GitBranch },
  loop: { color: "var(--plum)", icon: Repeat2 },
  break: { color: "var(--amber)", icon: CircleStop },
  handoff: { color: "var(--jade)", icon: ArrowRightLeft },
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

/** Renders text with `{{previous}}` data-flow tokens highlighted as subtle inline chips. */
function TokenizedText({ text }: { text: string }) {
  const parts = text.split(PREVIOUS_TOKEN_RE);
  if (parts.length === 1) return <>{text}</>;
  return (
    <>
      {parts.map((part, index) =>
        part === "{{previous}}" ? (
          <code
            key={index}
            className="mx-0.5 inline-flex items-center rounded-[5px] border border-sage-200 bg-sage-50 px-1 py-0 align-baseline font-mono text-[10.5px] font-medium text-brand-soft"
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
  live: boolean;
  accentColor: string;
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
 * Structured visual flowchart for automations.
 *
 * Auto-lays out triggers, agent tasks, side-by-side condition forks, framed loop cycles,
 * and break exits along a centered vertical spine with inline insertion points and drag reordering.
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
  const accentColor = props.workflowColor ? WORKFLOW_COLOR_VARS[props.workflowColor] : "var(--brand-500)";

  const ctx: InternalFlowContext = {
    rootSteps: props.steps,
    agentsById,
    groupName: props.groupName,
    groupScoped: props.groupScoped,
    readOnly,
    live,
    accentColor,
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

  const starterKinds: WorkflowStepKind[] = ["agent", "condition", "loop"];

  return (
    <div
      className={cn(
        "automation-flow-stage flex min-w-0 flex-col items-center px-4 py-6 desk:px-6 desk:py-7",
        readOnly ? "rounded-[14px]" : "min-h-full",
        props.className,
      )}
      onDragEnd={() => {
        setDraggingId(null);
        setDropTarget(null);
      }}
    >
      <div className="flex w-full max-w-[740px] flex-col items-center">
        {props.trigger ? (
          <TriggerNode
            trigger={props.trigger}
            nextRunAt={props.nextRunAt}
            accentColor={accentColor}
            enabled={live}
            selected={Boolean(!readOnly && props.triggerSelected)}
            errorKey={!readOnly ? props.triggerError : undefined}
            readOnly={readOnly}
            onSelect={props.onSelectTrigger}
          />
        ) : null}

        {props.steps.length === 0 ? (
          <>
            {props.trigger ? (
              <FlowStem
                ctx={ctx}
                heightClass="h-8"
                arrow
                beamDelay="0s"
              />
            ) : null}

            {readOnly ? (
              <div className="flow-node-card w-full max-w-[360px] rounded-[16px] border-dashed px-4 py-7">
                <EmptyHint className="py-0" title={t("automation.step.none")} />
              </div>
            ) : (
              <div className="flow-node-card flow-node-enter w-full max-w-[404px] rounded-[16px] p-3.5">
                <div className="flex flex-col gap-2">
                  {starterKinds.map((kind) => {
                    const tone = STEP_TONES[kind];
                    const Icon = tone.icon;
                    return (
                      <button
                        key={kind}
                        type="button"
                        onClick={() => props.onInsert?.(null, "root", 0, kind)}
                        className="group flex items-center gap-3 rounded-[12px] border border-line bg-surface-2 px-3 py-2.5 text-left transition-all duration-150 hover:border-line-2 hover:bg-surface hover:shadow-xs focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <span
                          className="grid size-8 flex-none place-items-center rounded-[9px] border transition-transform duration-200 group-hover:scale-105"
                          style={{
                            color: tone.color,
                            borderColor: `color-mix(in srgb, ${tone.color} 26%, var(--line))`,
                            background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
                          }}
                          aria-hidden="true"
                        >
                          <Icon className="h-4 w-4" strokeWidth={1.9} />
                        </span>
                        <span className="min-w-0 flex-1">
                          <b className="block text-body font-semibold text-ink">{t(`automation.step.${kind}`)}</b>
                          <span className="block truncate text-micro text-ink-3">
                            {t(`automation.step.${kind}Hint`)}
                          </span>
                        </span>
                        <Plus
                          className="h-3.5 w-3.5 flex-none text-ink-4 transition-transform duration-150 group-hover:scale-110 group-hover:text-ink"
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
                heightClass={readOnly ? "h-7" : "h-9"}
                arrow
                beamDelay="0s"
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
              heightClass={readOnly ? "h-6" : "h-7"}
              beamDelay="1.2s"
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
              <span
                className="grid size-4 place-items-center rounded-full border border-line-2 bg-surface"
                aria-hidden="true"
              >
                <span className="size-1.5 rounded-full bg-ink-4" />
              </span>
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
                    className="group inline-flex h-8 items-center gap-1.5 rounded-full border border-dashed border-line-2 bg-surface px-3.5 text-small font-medium text-ink-2 shadow-[0_1px_2px_rgba(20,32,27,0.03)] transition-all duration-150 hover:-translate-y-px hover:border-brand-400 hover:bg-sage-50 hover:text-brand-soft focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    <Plus className="h-3.5 w-3.5 transition-transform duration-150 group-hover:rotate-90" aria-hidden="true" />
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

/** Head trigger node anchored at the start of the visual flow. */
function TriggerNode({
  trigger,
  nextRunAt,
  accentColor,
  enabled,
  selected,
  errorKey,
  readOnly,
  onSelect,
}: {
  trigger: WorkflowTrigger;
  nextRunAt?: string;
  accentColor: string;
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
    <div className="flex min-w-0 items-center gap-3">
      <span
        className="relative grid size-9 flex-none place-items-center rounded-[11px] border"
        style={{
          color: accentColor,
          borderColor: `color-mix(in srgb, ${accentColor} 28%, var(--line))`,
          background: `color-mix(in srgb, ${accentColor} 11%, var(--surface))`,
        }}
        aria-hidden="true"
      >
        <Icon className="h-4 w-4" strokeWidth={1.9} />
        <span
          className={cn(
            "absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-surface",
            enabled ? "bg-ok animate-pulse-dot" : "bg-ink-4",
          )}
        />
      </span>
      <span className="min-w-0 flex-1">
        <b className="block truncate text-body font-semibold text-ink">{label}</b>
        {metaText ? <span className="mt-0.5 block truncate text-micro text-ink-3">{metaText}</span> : null}
      </span>
      {errorKey ? (
        <span className="size-2 flex-none rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
      ) : null}
      {interactive ? (
        <ChevronRight
          className={cn(
            "h-3.5 w-3.5 flex-none transition-transform duration-150",
            selected ? "translate-x-0.5 text-ink-2" : "text-ink-4",
          )}
          aria-hidden="true"
        />
      ) : null}
    </div>
  );

  const style = {
    "--trigger-tone": accentColor,
    "--node-tone": errorKey ? "var(--err)" : accentColor,
  } as React.CSSProperties;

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
        style={style}
        className="flow-node-card flow-trigger-card w-full max-w-[388px] rounded-[16px] px-3.5 py-2.5 text-left focus-visible:outline-none focus-visible:shadow-ring"
      >
        {content}
      </button>
    );
  }

  return (
    <div
      data-flow-node="trigger"
      style={style}
      className="flow-node-card flow-trigger-card w-full max-w-[388px] rounded-[16px] px-3.5 py-2.5"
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
 * Hosts an unobtrusive inline `+` insertion button and doubles as a drag-and-drop landing slot.
 */
function FlowStem({
  ctx,
  heightClass = "h-8",
  railColor = "var(--line-2)",
  beamTone,
  beamDelay = "0s",
  arrow = false,
  insertTarget,
}: {
  ctx: InternalFlowContext;
  heightClass?: string;
  railColor?: string;
  beamTone?: string;
  beamDelay?: string;
  arrow?: boolean;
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
        className="relative flex h-9 w-full max-w-[340px] items-center justify-center py-1"
      >
        <div
          className={cn(
            "flex h-6 w-full items-center justify-center rounded-full border border-dashed transition-all duration-150",
            activeDrop
              ? "border-brand-500 bg-sage-50 shadow-[0_0_0_3px_color-mix(in_srgb,var(--brand-400)_16%,transparent)]"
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
        heightClass,
        menuOpen && "z-30",
      )}
    >
      <span
        className="relative h-full w-[1.5px] overflow-hidden rounded-full"
        style={{ backgroundColor: railColor }}
        aria-hidden="true"
      >
        {ctx.live && !ctx.draggingId ? (
          <span
            className="flow-stem-beam"
            style={
              {
                "--stem-tone": beamTone ?? ctx.accentColor,
                animationDelay: beamDelay,
              } as React.CSSProperties
            }
          />
        ) : null}
      </span>

      {arrow ? (
        <svg
          width="9"
          height="6"
          viewBox="0 0 9 6"
          className="pointer-events-none absolute -bottom-[1px] left-1/2 -translate-x-1/2"
          style={{ color: railColor }}
          aria-hidden="true"
        >
          <path
            d="M1 1L4.5 4.8L8 1"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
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
                "absolute left-1/2 top-1/2 z-10 grid -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border transition-all duration-150 focus-visible:outline-none focus-visible:shadow-ring",
                menuOpen
                  ? "size-5.5 scale-100 border-brand-500 bg-brand-solid text-on-brand shadow-xs"
                  : "size-4.5 border-line-2 bg-surface text-ink-3 hover:size-5.5 hover:border-brand-400 hover:bg-brand-solid hover:text-on-brand hover:shadow-xs",
              )}
            >
              <Plus className="h-2.5 w-2.5" strokeWidth={2.5} aria-hidden="true" />
            </button>
          }
        />
      ) : null}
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
  railColor,
}: {
  ctx: InternalFlowContext;
  steps: WorkflowStep[];
  parentId: string | null;
  container: StepContainer;
  inLoop: boolean;
  depth: number;
  railColor?: string;
}) {
  const isRoot = depth === 0;
  const allowHandoffAt = (index: number) => !(isRoot && index === 0);

  return (
    <div className="flex w-full min-w-0 flex-col items-center">
      {steps.map((step, index) => (
        <Fragment key={step.id}>
          {index > 0 ? (
            <FlowStem
              ctx={ctx}
              heightClass={ctx.readOnly ? (isRoot ? "h-7" : "h-5") : isRoot ? "h-9" : "h-7"}
              railColor={railColor}
              arrow
              beamDelay={`${(index % 4) * 0.45}s`}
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
  const tone = STEP_TONES[step.kind];
  const Icon = tone.icon;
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
          : step.kind === "handoff"
            ? t("automation.step.handoff")
            : t("automation.step.break"),
  );

  const hoverToolbar = !ctx.readOnly ? (
    <div
      className={cn(
        "pointer-events-none absolute top-2 z-20 flex items-center gap-0.5 rounded-[8px] border border-line bg-surface/95 px-0.5 py-0.5 shadow-xs backdrop-blur-sm transition-opacity duration-150",
        "opacity-0 group-hover/node:pointer-events-auto group-hover/node:opacity-100 group-focus-within/node:pointer-events-auto group-focus-within/node:opacity-100",
        isContainer ? "right-9" : "right-2",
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

  /* ---- Break pill node ---- */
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
        style={{ "--node-tone": tone.color } as React.CSSProperties}
        className={cn(
          "flow-node-card group/node relative inline-flex max-w-full items-center gap-2 rounded-full px-3.5 py-1.5",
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
            className="absolute inset-0 rounded-full focus-visible:outline-none focus-visible:shadow-ring"
          />
        ) : null}
        <span
          className="grid size-5 flex-none place-items-center rounded-full"
          style={{
            color: tone.color,
            background: `color-mix(in srgb, ${tone.color} 14%, var(--surface))`,
          }}
          aria-hidden="true"
        >
          <CircleStop className="h-3 w-3" strokeWidth={2} />
        </span>
        <span className="text-small font-medium text-ink">{t("automation.step.break")}</span>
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
            className="relative z-10 -mr-1 grid size-5 place-items-center rounded-full text-ink-4 opacity-0 transition-all hover:bg-err-bg hover:text-err group-hover/node:opacity-100 group-focus-within/node:opacity-100 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <Trash2 className="h-2.5 w-2.5" aria-hidden="true" />
          </button>
        ) : null}
      </div>
    );
  }

  /* ---- Loop enclosure frame ---- */
  if (step.kind === "loop") {
    const bodySteps = step.body ?? [];
    const text = step.condition?.trim();
    const showBody = !collapsed && (!ctx.readOnly || bodySteps.length > 0);
    const loopRail = "color-mix(in srgb, var(--plum) 36%, var(--line-2))";

    return (
      <div
        data-step-id={step.id}
        data-selected={selected ? "true" : undefined}
        className={cn(
          "flow-loop-frame w-full min-w-0",
          isRoot ? "max-w-[468px]" : "max-w-full",
          isDragging && "opacity-40",
        )}
      >
        {/* Loop header */}
        <div
          draggable={!ctx.readOnly}
          onDragStart={!ctx.readOnly ? handleDragStart : undefined}
          onDragOver={!ctx.readOnly ? handleDragOver : undefined}
          onDrop={!ctx.readOnly ? handleDrop : undefined}
          className={cn(
            "group/node relative flex items-center gap-2.5 px-3.5 py-2.5",
            showBody && "border-b border-[color-mix(in_srgb,var(--plum)_18%,var(--line-soft))]",
          )}
        >
          {!ctx.readOnly ? (
            <span
              className="pointer-events-none absolute left-1 top-1/2 hidden -translate-y-1/2 text-ink-4 opacity-0 transition-opacity duration-150 group-hover/node:opacity-100 desk:block"
              aria-hidden="true"
            >
              <GripVertical className="h-3.5 w-3.5" />
            </span>
          ) : null}

          {!ctx.readOnly ? (
            <button
              type="button"
              aria-current={selected ? "true" : undefined}
              aria-label={ariaLabel}
              onClick={() => ctx.onSelect?.(step.id)}
              onKeyDown={handleKeyDown}
              className="absolute inset-0 rounded-t-[16px] focus-visible:outline-none focus-visible:shadow-ring"
            />
          ) : null}

          <span
            className="grid size-7 flex-none place-items-center rounded-[9px] border"
            style={{
              color: tone.color,
              borderColor: `color-mix(in srgb, ${tone.color} 28%, var(--line))`,
              background: `color-mix(in srgb, ${tone.color} 12%, var(--surface))`,
            }}
            aria-hidden="true"
          >
            <Repeat2 className="h-3.5 w-3.5" strokeWidth={2} />
          </span>

          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className={cn("min-w-0 truncate text-body font-semibold", text ? "text-ink" : "text-ink-2")}>
              {text || t("automation.step.loopFixed")}
            </span>
            <span
              className="flex-none rounded-pill border px-2 py-px text-micro font-medium tabular-nums"
              style={{
                color: tone.color,
                borderColor: `color-mix(in srgb, ${tone.color} 24%, var(--line))`,
                background: `color-mix(in srgb, ${tone.color} 8%, var(--surface))`,
              }}
            >
              {t("automation.step.iterations", { count: step.max_iterations ?? 5 })}
            </span>
          </div>

          {hoverToolbar}

          <div className="relative z-10 flex flex-none items-center gap-1">
            {errorKey ? (
              <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
            ) : null}
            {collapsed && childCount > 0 ? (
              <span className="rounded-pill bg-surface px-1.5 py-px text-micro tabular-nums text-ink-3 ring-1 ring-line">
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
                className="grid size-6 place-items-center rounded-[7px] text-ink-4 transition-colors hover:bg-surface hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <ChevronRight
                  className={cn("h-3.5 w-3.5 transition-transform duration-150", !collapsed && "rotate-90")}
                  aria-hidden="true"
                />
              </button>
            ) : null}
          </div>
        </div>

        {/* Loop inner body + return bracket */}
        {showBody ? (
          <div className="relative flex flex-col items-center pb-3.5 pl-3.5 pr-8 pt-0">
            {/* Subtle return loop bracket curving back up toward the loop start */}
            <div
              className="pointer-events-none absolute bottom-5 right-3 top-2.5 w-3.5"
              aria-hidden="true"
            >
              <span
                className="absolute inset-0 rounded-r-[10px] border-b-[1.5px] border-r-[1.5px] border-t-[1.5px] border-dashed"
                style={{ borderColor: "color-mix(in srgb, var(--plum) 46%, var(--line-2))" }}
              />
              <svg
                width="7"
                height="9"
                viewBox="0 0 7 9"
                className="absolute -left-[2px] -top-[3.75px]"
                style={{ color: "color-mix(in srgb, var(--plum) 68%, var(--line-2))" }}
              >
                <path
                  d="M5.5 1.2L1.5 4.5L5.5 7.8"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
            </div>

            <FlowStem
              ctx={ctx}
              heightClass={bodySteps.length > 0 ? "h-4" : "h-3.5"}
              railColor={loopRail}
              beamTone="var(--plum)"
              arrow={bodySteps.length > 0}
              insertTarget={
                !ctx.readOnly && ctx.draggingId
                  ? {
                      parentId: step.id,
                      container: "body",
                      index: 0,
                      allowBreak: true,
                      allowHandoff: true,
                    }
                  : undefined
              }
            />

            {bodySteps.length > 0 ? (
              <StepSequence
                ctx={ctx}
                steps={bodySteps}
                parentId={step.id}
                container="body"
                inLoop
                depth={depth + 1}
                railColor={loopRail}
              />
            ) : null}

            {!ctx.readOnly ? (
              <>
                {bodySteps.length > 0 ? (
                  <FlowStem
                    ctx={ctx}
                    heightClass="h-5"
                    railColor={loopRail}
                    beamTone="var(--plum)"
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

  /* ---- Condition decision node + side-by-side fork ---- */
  if (step.kind === "condition") {
    const trueSteps = step.true_steps ?? [];
    const falseSteps = step.false_steps ?? [];
    const text = step.condition?.trim();
    const showBranches = !collapsed && (!ctx.readOnly || trueSteps.length > 0 || falseSteps.length > 0);
    const trueRail = "color-mix(in srgb, var(--ok) 44%, var(--line-2))";
    const falseRail = "var(--line-2)";
    const singleBypassReadOnly = ctx.readOnly && falseSteps.length === 0 && trueSteps.length > 0;

    return (
      <div
        data-step-id={step.id}
        className={cn(
          "flex w-full min-w-0 flex-col items-center",
          isDragging && "opacity-40",
        )}
      >
        {/* Decision card */}
        <div
          draggable={!ctx.readOnly}
          onDragStart={!ctx.readOnly ? handleDragStart : undefined}
          onDragOver={!ctx.readOnly ? handleDragOver : undefined}
          onDrop={!ctx.readOnly ? handleDrop : undefined}
          data-interactive={!ctx.readOnly ? "true" : undefined}
          data-selected={selected ? "true" : undefined}
          data-error={errorKey ? "true" : undefined}
          style={{ "--node-tone": errorKey ? "var(--err)" : tone.color } as React.CSSProperties}
          className={cn(
            "flow-node-card flow-condition-card group/node relative flex w-full items-center gap-3 rounded-[14px] px-3.5 py-2.5",
            isRoot ? "max-w-[388px]" : "max-w-full",
          )}
        >
          {!ctx.readOnly ? (
            <span
              className="pointer-events-none absolute left-1 top-1/2 hidden -translate-y-1/2 text-ink-4 opacity-0 transition-opacity duration-150 group-hover/node:opacity-100 desk:block"
              aria-hidden="true"
            >
              <GripVertical className="h-3.5 w-3.5" />
            </span>
          ) : null}

          {!ctx.readOnly ? (
            <button
              type="button"
              aria-current={selected ? "true" : undefined}
              aria-label={ariaLabel}
              onClick={() => ctx.onSelect?.(step.id)}
              onKeyDown={handleKeyDown}
              className="absolute inset-0 rounded-[14px] focus-visible:outline-none focus-visible:shadow-ring"
            />
          ) : null}

          {/* Diamond-rotated decision badge */}
          <span className="grid size-8 flex-none place-items-center" aria-hidden="true">
            <span
              className="grid size-6 rotate-45 place-items-center rounded-[6px] border"
              style={{
                color: tone.color,
                borderColor: `color-mix(in srgb, ${tone.color} 32%, var(--line))`,
                background: `color-mix(in srgb, ${tone.color} 12%, var(--surface))`,
              }}
            >
              <GitBranch className="h-3.5 w-3.5 -rotate-45" strokeWidth={2} />
            </span>
          </span>

          <div className="min-w-0 flex-1 py-0.5">
            <p
              className={cn(
                "m-0 text-body leading-snug",
                text ? "font-medium text-ink" : "text-ink-4",
                ctx.readOnly ? "line-clamp-2" : "line-clamp-2",
              )}
            >
              {text || t("automation.step.condition")}
            </p>
          </div>

          {hoverToolbar}

          <div className="relative z-10 flex flex-none items-center gap-1">
            {errorKey ? (
              <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
            ) : null}
            {collapsed && childCount > 0 ? (
              <span className="rounded-pill bg-surface-3 px-1.5 py-px text-micro tabular-nums text-ink-3">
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
                className="grid size-6 place-items-center rounded-[7px] text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <ChevronRight
                  className={cn("h-3.5 w-3.5 transition-transform duration-150", !collapsed && "rotate-90")}
                  aria-hidden="true"
                />
              </button>
            ) : null}
          </div>
        </div>

        {/* Branches */}
        {showBranches ? (
          singleBypassReadOnly ? (
            /* Read-only with empty else: keep true steps centered with a dashed bypass arc from spine to spine */
            <div className="flex w-full flex-col items-center">
              <span className="h-3.5 w-[1.5px] bg-line-2" aria-hidden="true" />
              <div className={cn("relative flex w-full flex-col items-center", isRoot && "max-w-[484px]")}>
                <span
                  className="pointer-events-none absolute bottom-0 left-1/2 right-1.5 top-0 hidden rounded-r-[16px] border-b-[1.5px] border-r-[1.5px] border-t-[1.5px] border-dashed border-line-2 sm:block"
                  aria-hidden="true"
                />
                <span className="relative z-10 h-3 w-[1.5px]" style={{ backgroundColor: trueRail }} aria-hidden="true" />
                <span className="relative z-10 inline-flex items-center gap-1.5 rounded-full border border-ok-line bg-ok-bg px-2.5 py-0.5 text-micro font-medium text-ok">
                  <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                  {t("automation.step.then")}
                </span>
                <FlowStem ctx={ctx} heightClass="h-4" railColor={trueRail} beamTone="var(--ok)" arrow />
                <div className="relative z-10 w-full px-0 sm:px-10">
                  <StepSequence
                    ctx={ctx}
                    steps={trueSteps}
                    parentId={step.id}
                    container="true"
                    inLoop={inLoop}
                    depth={depth + 1}
                    railColor={trueRail}
                  />
                </div>
                <span className="relative z-10 h-3.5 w-[1.5px]" style={{ backgroundColor: trueRail }} aria-hidden="true" />
              </div>
            </div>
          ) : (
            <div className="flex w-full flex-col items-center">
              <span className="h-3.5 w-[1.5px] bg-line-2" aria-hidden="true" />

              <div className="flow-fork" data-compact={depth >= 1 ? "true" : undefined}>
                {/* True branch lane */}
                <div
                  className="flow-fork-lane"
                  style={{ "--lane-rail": trueRail } as React.CSSProperties}
                >
                  <div className="flow-fork-curve relative h-5 w-full" aria-hidden="true">
                    <span
                      className="absolute inset-y-0 right-0 rounded-tl-[12px] border-l-[1.5px] border-t-[1.5px]"
                      style={{ left: "calc(50% - 0.75px)", borderColor: trueRail }}
                    />
                  </div>

                  <div className="flow-fork-lane-body">
                    <div className="flow-fork-pill-wrap flex w-full items-center justify-center">
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-ok-line bg-ok-bg px-2.5 py-0.5 text-micro font-medium text-ok">
                        <span className="size-1.5 rounded-full bg-ok" aria-hidden="true" />
                        {t("automation.step.then")}
                      </span>
                    </div>

                    {trueSteps.length > 0 || !ctx.readOnly ? (
                      <FlowStem
                        ctx={ctx}
                        heightClass={trueSteps.length > 0 ? "h-4" : "h-3"}
                        railColor={trueRail}
                        beamTone="var(--ok)"
                        arrow={trueSteps.length > 0}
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
                        railColor={trueRail}
                      />
                    ) : null}

                    {!ctx.readOnly ? (
                      <>
                        {trueSteps.length > 0 ? (
                          <FlowStem
                            ctx={ctx}
                            heightClass="h-5"
                            railColor={trueRail}
                            beamTone="var(--ok)"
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

                    <span
                      className="flow-fork-tail min-h-[16px] w-[1.5px] flex-1"
                      style={{ backgroundColor: trueRail }}
                      aria-hidden="true"
                    />
                  </div>

                  <div className="flow-fork-curve relative h-5 w-full" aria-hidden="true">
                    <span
                      className="absolute inset-y-0 right-0 rounded-bl-[12px] border-b-[1.5px] border-l-[1.5px]"
                      style={{ left: "calc(50% - 0.75px)", borderColor: trueRail }}
                    />
                  </div>
                </div>

                {/* False branch lane */}
                <div
                  className="flow-fork-lane"
                  style={{ "--lane-rail": falseRail } as React.CSSProperties}
                >
                  <div className="flow-fork-curve relative h-5 w-full" aria-hidden="true">
                    <span
                      className={cn(
                        "absolute inset-y-0 left-0 rounded-tr-[12px] border-r-[1.5px] border-t-[1.5px]",
                        falseSteps.length === 0 && "border-dashed",
                      )}
                      style={{ right: "calc(50% - 0.75px)", borderColor: falseRail }}
                    />
                  </div>

                  <div className="flow-fork-lane-body">
                    {falseSteps.length > 0 ? (
                      <>
                        <div className="flow-fork-pill-wrap flex w-full items-center justify-center">
                          <span className="inline-flex items-center gap-1.5 rounded-full border border-line bg-surface-3 px-2.5 py-0.5 text-micro font-medium text-ink-3">
                            <span className="size-1.5 rounded-full bg-ink-4" aria-hidden="true" />
                            {t("automation.step.else")}
                          </span>
                        </div>
                        <FlowStem
                          ctx={ctx}
                          heightClass="h-4"
                          railColor={falseRail}
                          arrow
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
                        railColor={falseRail}
                      />
                    ) : null}

                    {!ctx.readOnly ? (
                      <>
                        {falseSteps.length > 0 ? (
                          <FlowStem
                            ctx={ctx}
                            heightClass="h-5"
                            railColor={falseRail}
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
                        "flow-fork-tail min-h-[16px] w-[1.5px] flex-1",
                        falseSteps.length === 0 ? "border-l-[1.5px] border-dashed border-line-2 bg-transparent" : "",
                      )}
                      style={falseSteps.length > 0 ? { backgroundColor: falseRail } : undefined}
                      aria-hidden="true"
                    />
                  </div>

                  <div className="flow-fork-curve relative h-5 w-full" aria-hidden="true">
                    <span
                      className={cn(
                        "absolute inset-y-0 left-0 rounded-br-[12px] border-b-[1.5px] border-r-[1.5px]",
                        falseSteps.length === 0 && "border-dashed",
                      )}
                      style={{ right: "calc(50% - 0.75px)", borderColor: falseRail }}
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
      <AgentMark
        agentId={agent.id}
        name={agent.name}
        size={isRoot ? 32 : 28}
        showTitle={false}
      />
    ) : (
      <span
        className={cn(
          "grid flex-none place-items-center rounded-[10px] border",
          isRoot ? "size-8" : "size-7",
        )}
        style={{
          color: tone.color,
          borderColor: `color-mix(in srgb, ${tone.color} 26%, var(--line))`,
          background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
        }}
        aria-hidden="true"
      >
        <Icon className={isRoot ? "h-4 w-4" : "h-3.5 w-3.5"} strokeWidth={1.9} />
      </span>
    );

  const renderCardBody = () => {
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
                  <span className="flex-none rounded-pill bg-surface-3 px-1.5 py-px text-micro text-ink-3">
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
                "m-0 mt-1 text-small leading-relaxed line-clamp-2",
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
            <span className="flex-none rounded-pill bg-surface-3 px-1.5 py-px text-micro text-ink-3">
              {step.outcome.trim()}
            </span>
          ) : null}
        </div>
        {!expanded && summary ? (
          <p className="m-0 mt-1 line-clamp-2 text-small leading-relaxed text-ink-2">{summary}</p>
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
      style={{ "--node-tone": errorKey ? "var(--err)" : tone.color } as React.CSSProperties}
      className={cn(
        "flow-node-card group/node relative w-full min-w-0 rounded-[14px] pl-4 pr-3.5 py-3",
        isRoot ? "max-w-[388px]" : "max-w-full",
        isDragging && "opacity-40",
      )}
    >
      {/* Left vertical accent bar */}
      <span
        className="pointer-events-none absolute bottom-2.5 left-1.5 top-2.5 w-[3px] rounded-full transition-opacity duration-150"
        style={{
          background: errorKey ? "var(--err)" : tone.color,
          opacity: selected || errorKey ? 1 : 0.45,
        }}
        aria-hidden="true"
      />

      {!ctx.readOnly ? (
        <span
          className="pointer-events-none absolute left-0.5 top-1/2 hidden -translate-y-1/2 text-ink-4 opacity-0 transition-opacity duration-150 group-hover/node:opacity-100 desk:block"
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
          className="absolute inset-0 rounded-[14px] focus-visible:outline-none focus-visible:shadow-ring"
        />
      ) : null}

      {!ctx.readOnly ? (
        <button
          type="button"
          aria-current={selected ? "true" : undefined}
          aria-label={ariaLabel}
          onClick={() => ctx.onSelect?.(step.id)}
          onKeyDown={handleKeyDown}
          className="absolute inset-0 rounded-[14px] focus-visible:outline-none focus-visible:shadow-ring"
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
        <div className="relative z-10 mt-2.5 border-t border-line-soft pt-2.5">
          <pre className="m-0 whitespace-pre-wrap break-words rounded-[10px] bg-surface-2 px-3 py-2.5 font-sans text-small leading-[1.68] text-ink-2">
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
          "flex w-full items-center justify-center rounded-[12px] border border-dashed px-3 py-2.5 text-micro font-medium transition-all duration-150",
          activeDrop
            ? "border-brand-500 bg-sage-50 text-brand-soft shadow-[0_0_0_3px_color-mix(in_srgb,var(--brand-400)_14%,transparent)]"
            : "border-line-2 bg-surface/70 text-ink-3",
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
            "inline-flex items-center justify-center gap-1.5 border border-dashed border-line-2 bg-surface/80 text-ink-3 transition-all duration-150 hover:border-brand-400 hover:bg-sage-50 hover:text-brand-soft focus-visible:outline-none focus-visible:shadow-ring",
            compact
              ? "h-7 rounded-full px-2.5 text-micro font-medium"
              : "w-full rounded-[12px] px-3 py-2.5 text-small font-medium",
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
