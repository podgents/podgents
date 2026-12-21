import { memo, useState } from "react";
import { Plus } from "lucide-react";

import { AddStepMenu } from "@/components/automations/StepFlowChrome";
import {
  sameDropTarget,
  type DropTarget,
  type InsertSpec,
  type InternalFlowContext,
} from "@/components/automations/stepFlowHelpers";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { canRelocateStep, type StepContainer } from "@/lib/workflows";

/**
 * Directional vertical connector stem between sequential flowchart nodes.
 * Hosts an inline `+` insertion trigger in edit mode and serves as a drag-and-drop landing slot.
 */
export const FlowStem = memo(function FlowStem({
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
            activeDrop ? "border-brand-500 bg-sage-50" : "border-line-2 bg-surface/60",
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
});

/** Dashed inline button & drag-drop landing slot inside a branch or loop container. */
export const EmptyLaneSlot = memo(function EmptyLaneSlot({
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
});
