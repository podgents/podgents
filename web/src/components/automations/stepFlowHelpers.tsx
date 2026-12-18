import { Fragment, memo, type DragEvent, type KeyboardEvent, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowRightLeft,
  ArrowUp,
  ChevronRight,
  CircleStop,
  GitBranch,
  Repeat2,
  Sparkles,
  Trash2,
  UserCheck,
  type LucideIcon,
} from "lucide-react";

import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { StepContainer, WorkflowStep, WorkflowStepKind } from "@/lib/workflows";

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

export interface DropTarget {
  parentId: string | null;
  container: StepContainer;
  index: number;
}

export interface InsertSpec {
  parentId: string | null;
  container: StepContainer;
  index: number;
  allowBreak: boolean;
  allowHandoff: boolean;
}

export interface InternalFlowContext {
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

export interface StepInteractionHandlers {
  handleDragStart: (event: DragEvent<HTMLDivElement>) => void;
  handleDragOver: (event: DragEvent<HTMLDivElement>) => void;
  handleDrop: (event: DragEvent<HTMLDivElement>) => void;
  handleKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void;
}

export type SequenceRenderer = (props: {
  steps: WorkflowStep[];
  parentId: string | null;
  container: StepContainer;
  inLoop: boolean;
  depth: number;
}) => ReactNode;

export function sameDropTarget(left: DropTarget | null, right: DropTarget): boolean {
  return Boolean(
    left &&
      left.parentId === right.parentId &&
      left.container === right.container &&
      left.index === right.index,
  );
}

export function shortAria(text: string): string {
  return text.length > 80 ? `${text.slice(0, 80)}…` : text;
}

/** Renders text with `{{previous}}` data-flow tokens highlighted as compact monospace chips. */
export const TokenizedText = memo(function TokenizedText({ text }: { text: string }) {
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
});

/** Hover/focus action toolbar for moving or deleting a flowchart step. */
export const StepHoverToolbar = memo(function StepHoverToolbar({
  stepId,
  isContainer,
  canMoveUp,
  canMoveDown,
  onMove,
  onRemove,
}: {
  stepId: string;
  isContainer: boolean;
  canMoveUp: boolean;
  canMoveDown: boolean;
  onMove?: (id: string, direction: -1 | 1) => void;
  onRemove?: (id: string) => void;
}) {
  const { t } = useI18n();

  return (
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
            onMove?.(stepId, -1);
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
            onMove?.(stepId, 1);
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
          onRemove?.(stepId);
        }}
        aria-label={t("automation.step.remove")}
        title={t("automation.step.remove")}
        className="grid size-6 place-items-center rounded-[5px] text-ink-3 transition-colors hover:bg-err-bg hover:text-err focus-visible:outline-none focus-visible:shadow-ring"
      >
        <Trash2 className="h-3 w-3" aria-hidden="true" />
      </button>
    </div>
  );
});

/** Right-side status dot, collapsed step count, and collapse toggle shared by loop and condition headers. */
export const ContainerCollapseControls = memo(function ContainerCollapseControls({
  stepId,
  readOnly,
  collapsed,
  childCount,
  errorKey,
  onToggleCollapse,
}: {
  stepId: string;
  readOnly: boolean;
  collapsed: boolean;
  childCount: number;
  errorKey?: string;
  onToggleCollapse: (id: string) => void;
}) {
  const { t } = useI18n();

  return (
    <div className="relative z-10 flex flex-none items-center gap-1">
      {errorKey ? (
        <span className="size-2 rounded-full bg-err" title={t(errorKey)} aria-label={t(errorKey)} />
      ) : null}
      {collapsed && childCount > 0 ? (
        <span className="rounded-[5px] border border-line bg-surface-2 px-1.5 py-px font-mono text-micro tabular-nums text-ink-3">
          {t("automation.step.count", { count: childCount })}
        </span>
      ) : null}
      {!readOnly || childCount > 0 ? (
        <button
          type="button"
          aria-expanded={!collapsed}
          aria-label={t(collapsed ? "automation.step.expand" : "automation.step.collapse")}
          onClick={(event) => {
            event.stopPropagation();
            onToggleCollapse(stepId);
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
  );
});
