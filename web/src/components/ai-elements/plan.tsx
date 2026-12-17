import { useState, type ReactNode } from "react"
import { Check, ChevronRight, Circle, CircleDot, ListChecks, Minus, TriangleAlert } from "lucide-react"

import { MosaicSpinner } from "@/components/gent/MosaicSpinner"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { cn } from "@/lib/cn"
import { useI18nOptional } from "@/lib/i18n"
import { planProgress, type PlanStep, type RunPlan } from "@/components/topics/runLogSteps"

/**
 * Runtime execution checklist (plan / todo).
 *
 * Renders the latest normalized checklist reported by an agent runtime (Antigravity `update_steps`,
 * ACP `plan`, Codex `turn/plan/updated`, Claude `TodoWrite`, OpenCode `todowrite`, etc.).
 * Visual state carries the meaning without redundant per-row status text.
 */
export function RunPlanView({
  plan,
  active = false,
  defaultOpen = true,
  variant = "embedded",
  leading,
  label,
  action,
  listClassName,
  className,
}: {
  plan: RunPlan
  /** Whether the parent run is currently executing; disables spinner animation once settled. */
  active?: boolean
  defaultOpen?: boolean
  /** `embedded` sits inside the run card or panel header; `row` aligns with collapsible transcript rows. */
  variant?: "embedded" | "row"
  /** Optional leading glyph/avatar replacing the default checklist icon in embedded mode. */
  leading?: ReactNode
  /** Optional header label replacing the default "Plan" label in embedded mode. */
  label?: ReactNode
  /** Optional trailing control rendered alongside the collapse trigger (never nested inside it). */
  action?: ReactNode
  /** Optional classes on the scrollable checklist container. */
  listClassName?: string
  className?: string
}) {
  const i18n = useI18nOptional()
  const t = (key: string) => i18n?.t(key) ?? key
  const [open, setOpen] = useState(defaultOpen)
  const { completed, total, activeStep } = planProgress(plan)
  const allDone = total > 0 && completed === total
  const percent = total > 0 ? Math.round((completed / total) * 100) : 0
  const collapsedSummary = activeStep
    ? activeStep.activeForm || activeStep.title
    : plan.steps.find((step) => step.status === "failed")?.title ??
      plan.steps.find((step) => step.status === "pending")?.title ??
      plan.steps[plan.steps.length - 1]?.title

  if (variant === "row") {
    return (
      <Collapsible
        open={open}
        onOpenChange={setOpen}
        data-slot="ai-plan"
        data-variant="row"
        className={cn("group/plan flex min-w-0 flex-col", className)}
      >
        <CollapsibleTrigger
          data-slot="ai-plan-trigger"
          className="-mx-1.5 flex w-full max-w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-tiny text-ink-3 outline-none transition-colors duration-150 hover:bg-surface-2 hover:text-ink focus-visible:shadow-ring"
        >
          <ListChecks className="size-3 shrink-0 text-ink-4" aria-hidden="true" />
          <span className="shrink-0 font-medium text-ink-2">{t("chat.process.plan")}</span>
          {collapsedSummary ? (
            <span className="min-w-0 flex-1 truncate text-ink-3" title={collapsedSummary}>
              {collapsedSummary}
            </span>
          ) : (
            <span className="min-w-0 flex-1" aria-hidden="true" />
          )}
          <span className={cn("flex-none tabular-nums", allDone ? "text-ok" : "text-ink-3")}>
            {completed}/{total}
          </span>
          <ChevronRight
            data-slot="process-chevron"
            className="size-3 shrink-0 text-ink-4 transition-transform duration-200 group-data-[state=open]/plan:rotate-90"
            aria-hidden="true"
          />
        </CollapsibleTrigger>
        <CollapsibleContent data-slot="ai-plan-content" className="min-w-0 overflow-hidden outline-none">
          <div className="my-1 ms-5 animate-rise">
            <PlanStepList steps={plan.steps} active={active} />
          </div>
        </CollapsibleContent>
      </Collapsible>
    )
  }

  const trigger = (
    <CollapsibleTrigger
      data-slot="run-plan-trigger"
      className={cn(
        "flex min-w-0 cursor-pointer items-center gap-2 text-left text-tiny text-ink-3 outline-none transition-colors duration-150 hover:text-ink focus-visible:shadow-ring",
        action ? "flex-1" : "w-full",
      )}
    >
      {leading ?? <ListChecks className="size-3 shrink-0 text-ink-4" aria-hidden="true" />}
      {!open && collapsedSummary ? (
        label ? (
          <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
            <span className="max-w-28 shrink-0 truncate font-medium text-ink-2">{label}</span>
            <span className="min-w-0 flex-1 truncate text-ink-3" title={collapsedSummary}>
              {collapsedSummary}
            </span>
          </span>
        ) : (
          <span className="min-w-0 flex-1 truncate text-ink-2" title={collapsedSummary}>
            {collapsedSummary}
          </span>
        )
      ) : (
        <span className="min-w-0 flex-1 truncate font-medium text-ink-2">{label ?? t("chat.process.plan")}</span>
      )}
      <span
        className="hidden h-1 w-10 flex-none overflow-hidden rounded-full bg-line-soft sm:block"
        aria-hidden="true"
      >
        <span
          className={cn("block h-full rounded-full transition-[width] duration-300", allDone ? "bg-ok" : "bg-brand-500")}
          style={{ width: `${percent}%` }}
        />
      </span>
      <span
        data-slot="run-plan-count"
        className={cn("flex-none text-micro font-medium tabular-nums", allDone ? "text-ok" : "text-ink-3")}
      >
        {completed}/{total}
      </span>
      <ChevronRight
        data-slot="process-chevron"
        className="size-3 shrink-0 text-ink-4 transition-transform duration-200 group-data-[state=open]/plan:rotate-90"
        aria-hidden="true"
      />
    </CollapsibleTrigger>
  )

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      data-slot="run-plan"
      data-variant="embedded"
      className={cn("group/plan flex min-w-0 flex-col", className)}
    >
      {action ? (
        <div className="flex min-w-0 items-center gap-1">
          {trigger}
          {action}
        </div>
      ) : (
        trigger
      )}
      <CollapsibleContent data-slot="run-plan-content" className="min-w-0 overflow-hidden outline-none">
        <div className={cn("max-h-[188px] overflow-y-auto pt-1.5", listClassName)}>
          <PlanStepList steps={plan.steps} active={active} />
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}

function PlanStepList({ steps, active }: { steps: readonly PlanStep[]; active: boolean }) {
  const i18n = useI18nOptional()
  const t = (key: string) => i18n?.t(key) ?? key

  return (
    <ol className="m-0 flex list-none flex-col gap-1 p-0" data-slot="run-plan-list">
      {steps.map((step, index) => {
        const displayTitle =
          step.status === "in_progress" && active && step.activeForm ? step.activeForm : step.title
        return (
          <li
            key={`${index}-${step.title}`}
            data-slot="run-plan-step"
            data-status={step.status}
            className="flex min-w-0 items-start gap-2 text-tiny leading-snug"
          >
            <span
              className="mt-[2px] flex size-3 shrink-0 items-center justify-center [&_svg]:size-3"
              aria-hidden="true"
            >
              <PlanStatusIcon status={step.status} active={active} />
            </span>
            <span
              className={cn(
                "min-w-0 flex-1 break-words",
                step.status === "in_progress" && (active ? "font-medium text-ink" : "text-ink-2"),
                step.status === "completed" && "text-ink-3",
                step.status === "pending" && "text-ink-2",
                step.status === "skipped" && "text-ink-4 line-through",
                step.status === "failed" && "text-err",
              )}
            >
              {displayTitle}
            </span>
            <span className="sr-only">{planStatusLabel(step.status, t)}</span>
          </li>
        )
      })}
    </ol>
  )
}

function PlanStatusIcon({ status, active }: { status: PlanStep["status"]; active: boolean }) {
  switch (status) {
    case "completed":
      return <Check className="text-ok" />
    case "in_progress":
      return active ? <MosaicSpinner size={11} className="text-brand-500" /> : <CircleDot className="text-warn" />
    case "failed":
      return <TriangleAlert className="text-err" />
    case "skipped":
      return <Minus className="text-ink-4" />
    default:
      return <Circle className="text-ink-4 opacity-55" strokeWidth={1.75} />
  }
}

function planStatusLabel(status: PlanStep["status"], t: (key: string) => string): string {
  switch (status) {
    case "completed":
      return t("chat.process.completed")
    case "in_progress":
      return t("chat.process.running")
    case "failed":
      return t("chat.process.failed")
    case "skipped":
      return t("chat.process.planSkipped")
    default:
      return t("chat.process.planPending")
  }
}
