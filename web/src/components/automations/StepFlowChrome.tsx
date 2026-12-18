import { memo, useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";

import { triggerIcon, triggerLabel, triggerMode } from "@/components/automations/TriggerPopover";
import { STEP_TONES } from "@/components/automations/stepFlowHelpers";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import type { WorkflowStepKind, WorkflowTrigger } from "@/lib/workflows";

/** Head trigger node anchored at the start of the flowchart. */
export const TriggerNode = memo(function TriggerNode({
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
            className={cn("size-1.5 flex-none rounded-full", enabled ? "bg-ok" : "bg-ink-4")}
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
});

/** Compact step-type picker popover shared by inline connectors and empty-state buttons. */
export const AddStepMenu = memo(function AddStepMenu({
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
});
