import { Fragment, useState, type ReactNode } from "react";
import {
  ArrowRightLeft,
  Boxes,
  CircleStop,
  GitBranch,
  Plus,
  Repeat2,
  Sparkles,
  UserRound,
  type LucideIcon,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import type { Agent } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import type { WorkflowStep, WorkflowStepKind } from "@/lib/workflows";
import { countSteps } from "@/lib/workflows";
import { cn } from "@/lib/cn";

interface StepFlowProps {
  steps: WorkflowStep[];
  agents: Agent[];
  groupName: string;
  groupScoped: boolean;
  selectedId: string | null;
  onSelect: (id: string | null) => void;
  onAppend: (parentId: string | null, container: "root" | "true" | "false" | "body", kind: WorkflowStepKind) => void;
  onPatch: (id: string, patch: Partial<WorkflowStep>) => void;
  onRemove: (id: string) => void;
  onMove: (id: string, direction: -1 | 1) => void;
  renderTuning: (step: WorkflowStep) => ReactNode;
  /** Break is only valid inside a loop; this context is carried through branches. */
  inLoop?: boolean;
  /** Display-only: no add, tune, move or remove affordances. */
  readOnly?: boolean;
}

const STEP_TONES = {
  agent: { color: "var(--terra)", icon: Sparkles },
  condition: { color: "var(--sky)", icon: GitBranch },
  loop: { color: "var(--plum)", icon: Repeat2 },
  break: { color: "var(--amber)", icon: CircleStop },
  handoff: { color: "var(--jade)", icon: ArrowRightLeft },
} as const;

/**
 * The recipe canvas: a vertical stream of soft step cards connected by animated dashes.
 * Conditions split into two labeled lanes and loops wrap their body in a rounded capsule,
 * so the tree shape is readable without turning it into a form. Read-only mode keeps the same
 * shape for the detail page and drops every editing affordance.
 */
export function StepFlow(props: StepFlowProps) {
  const { t } = useI18n();
  if (props.steps.length === 0) {
    if (props.readOnly) {
      return (
        <EmptyHint className="rounded-[16px] border border-dashed border-line-2 bg-surface-2/50 py-8" title={t("automation.step.none")} />
      );
    }
    return (
      <div className="relative flex flex-col items-center gap-3 rounded-[18px] border border-dashed border-line-2 bg-surface-2/50 px-5 py-10 text-center">
        <span className="grid size-12 place-items-center rounded-full border border-line bg-surface text-ink-3 shadow-sm">
          <Plus className="h-5 w-5" aria-hidden="true" />
        </span>
        <div>
          <b className="block text-body-lg font-semibold text-ink">{t("automation.step.none")}</b>
          <span className="mt-0.5 block text-small text-ink-3">{t("automation.step.pickHint")}</span>
        </div>
        <AddStepButton
          allowBreak={false}
          allowHandoff={false}
          groupScoped={props.groupScoped}
          onAdd={(kind) => props.onAppend(null, "root", kind)}
          trigger={
            <Button size="sm" variant="primary">
              <Plus className="ic" aria-hidden="true" />
              {t("automation.step.add")}
            </Button>
          }
        />
      </div>
    );
  }
  return (
    <div className="step-flow flex flex-col">
      {props.steps.map((step, index) => (
        <Fragment key={step.id}>
          {index > 0 ? <Connector /> : null}
          <StepNode step={step} depth={0} index={index} inLoop={false} {...props} />
        </Fragment>
      ))}
      {props.readOnly ? null : (
        <>
          <Connector />
          <div className="flex justify-center pb-2">
            <AddStepButton
              allowBreak={false}
              allowHandoff
              groupScoped={props.groupScoped}
              onAdd={(kind) => props.onAppend(null, "root", kind)}
              trigger={
                <Button
                  variant="default"
                  className="group h-9 rounded-pill border-line bg-surface px-3 text-small shadow-sm transition-transform duration-200 hover:-translate-y-0.5 hover:border-ink-4"
                >
                  <Plus className="ic transition-transform duration-200 group-hover:rotate-90" aria-hidden="true" />
                  {t("automation.step.add")}
                </Button>
              }
            />
          </div>
        </>
      )}
    </div>
  );
}

function Connector() {
  return (
    <div className="flex h-5 items-center justify-center" aria-hidden="true">
      <span className="h-full border-l border-dashed border-line-2" />
    </div>
  );
}

function StepNode({
  step,
  depth,
  index,
  ...props
}: StepFlowProps & { step: WorkflowStep; depth: number; index: number }) {
  const { t } = useI18n();
  const selected = props.selectedId === step.id;
  const tone = STEP_TONES[step.kind];
  const Icon = tone.icon;
  const agent = step.agent_id ? props.agents.find((item) => item.id === step.agent_id) : undefined;

  return (
    <div className="animate-rise" style={{ animationDelay: `${Math.min(index, 6) * 35}ms` }}>
      <div
        className={cn(
          "group/step relative rounded-[15px] border bg-surface transition-all duration-250",
          selected ? "border-ink-4 shadow-md" : "border-line hover:-translate-y-0.5 hover:border-line-2 hover:shadow-sm",
          step.kind === "break" && "bg-surface-2/70",
        )}
        style={{ marginLeft: depth > 0 ? 6 : 0 }}
      >
        {(() => {
          const row = (
            <>
              <span
                className="mt-0.5 grid size-9 flex-none place-items-center rounded-[11px] border"
                style={{
                  color: tone.color,
                  borderColor: `color-mix(in srgb, ${tone.color} 22%, var(--line))`,
                  background: `color-mix(in srgb, ${tone.color} 11%, var(--surface))`,
                }}
                aria-hidden="true"
              >
                <Icon className="h-4 w-4" strokeWidth={1.9} />
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2">
                  <b className="truncate text-body font-semibold text-ink">
                    {step.kind === "agent"
                      ? t("automation.step.agent")
                      : step.kind === "condition"
                        ? t("automation.step.condition")
                        : step.kind === "loop"
                          ? t("automation.step.loop")
                          : step.kind === "handoff"
                            ? t("automation.step.handoff")
                            : t("automation.step.break")}
                  </b>
                  {step.kind === "handoff" ? (
                    <span className="inline-flex min-w-0 items-center gap-1 text-tiny text-ink-3">
                      <Boxes className="h-3 w-3 flex-none" aria-hidden="true" />
                      {props.readOnly && step.agent_id ? (
                        <EntityLink
                          kind="agent"
                          id={step.agent_id}
                          name={props.agents.find((item) => item.id === step.agent_id)?.name || t("automation.group")}
                        />
                      ) : (
                        <span className="truncate">
                          {step.agent_id
                            ? props.agents.find((item) => item.id === step.agent_id)?.name || t("automation.group")
                            : t("automation.step.byRules")}
                        </span>
                      )}
                    </span>
                  ) : step.kind === "agent" ? (
                    <span className="inline-flex min-w-0 items-center gap-1 text-tiny text-ink-3">
                      {props.groupScoped ? (
                        <>
                          <Boxes className="h-3 w-3 flex-none" aria-hidden="true" />
                          {props.readOnly && step.target === "fixed" && step.agent_id ? (
                            <EntityLink
                              kind="agent"
                              id={step.agent_id}
                              name={props.agents.find((item) => item.id === step.agent_id)?.name || t("automation.group")}
                            />
                          ) : (
                            <span className="truncate">
                              {step.target === "fixed"
                                ? props.agents.find((item) => item.id === step.agent_id)?.name || t("automation.group")
                                : step.target === "rule"
                                  ? t("automation.step.byRules")
                                  : props.groupName || t("automation.group")}
                            </span>
                          )}
                        </>
                      ) : agent ? (
                        props.readOnly ? (
                          <EntityLink kind="agent" id={agent.id} name={agent.name} className="gap-1">
                            <AgentMark agentId={agent.id} name={agent.name} size={16} showTitle={false} />
                            <span className="truncate">{agent.name}</span>
                          </EntityLink>
                        ) : (
                          <>
                            <AgentMark agentId={agent.id} name={agent.name} size={16} showTitle={false} />
                            <span className="truncate">{agent.name}</span>
                          </>
                        )
                      ) : (
                        <>
                          <UserRound className="h-3 w-3 flex-none" aria-hidden="true" />
                          <span className="truncate text-ink-4">{t("automation.step.agentEmpty")}</span>
                        </>
                      )}
                    </span>
                  ) : null}
                </span>
                <span className="mt-0.5 block line-clamp-2 text-small leading-relaxed text-ink-2">
                  {step.kind === "agent"
                    ? step.instruction || t("automation.step.untitled")
                    : step.kind === "handoff"
                      ? step.note || step.outcome || t("automation.step.handoffHint")
                      : step.kind === "condition"
                        ? step.condition || t("automation.step.untitled")
                        : step.kind === "loop"
                          ? step.condition || t("automation.step.loopEmpty")
                          : t("automation.step.breakNote")}
                </span>
              </span>
              {step.kind === "condition" || step.kind === "loop" ? (
                <span className="mt-1 flex-none rounded-pill bg-surface-3 px-1.5 py-0.5 text-[10px] text-ink-3">
                  {t("automation.step.count", {
                    count: countSteps(
                      step.kind === "loop" ? step.body : [...(step.true_steps ?? []), ...(step.false_steps ?? [])],
                    ),
                  })}
                </span>
              ) : null}
            </>
          );

          if (props.readOnly) {
            return <div className="flex w-full items-start gap-3 px-3 py-2.5 text-left">{row}</div>;
          }
          return (
            <button
              type="button"
              onClick={() => props.onSelect(selected ? null : step.id)}
              className="flex w-full items-start gap-3 rounded-[15px] px-3 py-2.5 text-left focus-visible:outline-none focus-visible:shadow-ring"
              aria-expanded={selected}
            >
              {row}
            </button>
          );
        })()}

        {!props.readOnly && selected ? <div className="px-2 pb-2">{props.renderTuning(step)}</div> : null}

        {step.kind === "condition" ? (
          <div className="flow-branches grid items-start gap-2 border-t border-line-soft px-3 pb-3 pt-2.5">
            <Branch
              {...props}
              inLoop={props.inLoop ?? false}
              label={t("automation.step.then")}
              tone="var(--ok)"
              steps={step.true_steps ?? []}
              parentId={step.id}
              container="true"
            />
            <Branch
              {...props}
              inLoop={props.inLoop ?? false}
              label={t("automation.step.else")}
              tone="var(--ink-4)"
              steps={step.false_steps ?? []}
              parentId={step.id}
              container="false"
            />
          </div>
        ) : null}

        {step.kind === "loop" ? (
          <div className="border-t border-line-soft px-3 pb-3 pt-2.5">
            <div className="rounded-[12px] border border-dashed border-line-2 bg-surface-2/60 p-2">
              <div className="mb-1.5 flex items-center gap-1.5 px-1 text-[10.5px] font-semibold uppercase tracking-[0.08em] text-ink-3">
                <Repeat2 className="h-3 w-3" aria-hidden="true" />
                {t("automation.step.body")}
              </div>
              <NestedSteps
                {...props}
                inLoop
                steps={step.body ?? []}
                parentId={step.id}
                container="body"
                allowBreak
              />
            </div>
          </div>
        ) : null}
      </div>
    </div>
  );
}

function Branch({
  label,
  tone,
  steps,
  parentId,
  container,
  inLoop,
  ...props
}: StepFlowProps & {
  label: string;
  tone: string;
  steps: WorkflowStep[];
  parentId: string;
  container: "true" | "false";
  inLoop: boolean;
}) {
  return (
    <div className="flex flex-col rounded-[12px] border border-line-soft bg-surface-2/70 p-2">
      <div className="mb-1.5 flex items-center gap-1.5 px-1">
        <span className="size-1.5 rounded-full" style={{ background: tone }} aria-hidden="true" />
        <span className="text-[10.5px] font-semibold uppercase tracking-[0.08em] text-ink-3">{label}</span>
      </div>
      <NestedSteps
        {...props}
        steps={steps}
        parentId={parentId}
        container={container}
        allowBreak={inLoop}
        inLoop={inLoop}
      />
    </div>
  );
}

function NestedSteps({
  steps,
  parentId,
  container,
  allowBreak,
  ...props
}: StepFlowProps & {
  steps: WorkflowStep[];
  parentId: string;
  container: "true" | "false" | "body";
  allowBreak: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-1.5">
      {steps.map((step) => (
        <StepNode
          key={step.id}
          step={step}
          depth={1}
          index={0}
          steps={[]}
          {...props}
        />
      ))}
      {props.readOnly ? null : (
        <div className="mt-auto flex justify-center pt-1">
          <AddStepButton
            allowBreak={allowBreak}
            allowHandoff
            groupScoped={props.groupScoped}
            onAdd={(kind) => props.onAppend(parentId, container, kind)}
            trigger={
              <button
                type="button"
                className="inline-flex items-center gap-1 rounded-pill border border-dashed border-line-2 px-2 py-0.5 text-[10.5px] text-ink-3 transition-colors hover:border-ink-4 hover:text-ink-2"
              >
                <Plus className="h-3 w-3" aria-hidden="true" />
                {container === "body"
                  ? t("automation.step.addToBody")
                  : container === "true"
                    ? t("automation.step.addToThen")
                    : t("automation.step.addToElse")}
              </button>
            }
          />
        </div>
      )}
    </div>
  );
}

function AddStepButton({
  onAdd,
  allowBreak,
  allowHandoff,
  groupScoped,
  trigger,
}: {
  onAdd: (kind: WorkflowStepKind) => void;
  allowBreak: boolean;
  allowHandoff: boolean;
  groupScoped: boolean;
  trigger: ReactNode;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const options: { kind: WorkflowStepKind; icon: LucideIcon; title: string; hint: string; disabled?: boolean }[] = [
    { kind: "agent", icon: Sparkles, title: t("automation.step.agent"), hint: t("automation.step.agentHint") },
    {
      kind: "handoff", icon: ArrowRightLeft, title: t("automation.step.handoff"),
      hint: groupScoped ? t("automation.step.handoffHint") : t("automation.step.handoffOnly"),
      disabled: !groupScoped || !allowHandoff,
    },
    { kind: "condition", icon: GitBranch, title: t("automation.step.condition"), hint: t("automation.step.conditionHint") },
    { kind: "loop", icon: Repeat2, title: t("automation.step.loop"), hint: t("automation.step.loopHint") },
    {
      kind: "break",
      icon: CircleStop,
      title: t("automation.step.break"),
      hint: allowBreak ? t("automation.step.breakHint") : t("automation.step.breakOnly"),
      disabled: !allowBreak,
    },
  ];
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent className="w-[292px] p-2" align="center">
        <div className="grid grid-cols-2 gap-1.5">
          {options.filter((option) => !option.disabled).map((option) => {
            const Icon = option.icon;
            return (
              <button
                key={option.kind}
                type="button"
                onClick={() => {
                  onAdd(option.kind);
                  setOpen(false);
                }}
                className={cn(
                  "flex flex-col items-start gap-1 rounded-[11px] border border-line bg-surface p-2.5 text-left transition-all duration-200",
                  "hover:-translate-y-0.5 hover:border-line-2 hover:bg-surface-2 hover:shadow-sm",
                )}
              >
                <span className="grid size-7 place-items-center rounded-[8px] bg-surface-3 text-ink-2">
                  <Icon className="h-3.5 w-3.5" aria-hidden="true" />
                </span>
                <b className="text-small font-semibold text-ink">{option.title}</b>
                <span className="text-[10.5px] leading-snug text-ink-3">{option.hint}</span>
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}
