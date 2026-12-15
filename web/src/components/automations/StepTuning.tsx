import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  Minus,
  Plus,
  Search,
  Trash2,
  UserRound,
} from "lucide-react";

import { GateEditor } from "./GateEditor";
import { AgentMark } from "@/components/agents/AgentMark";
import { AddStepMenu, STEP_TONES, stepSummaryText } from "@/components/automations/StepFlow";
import { TriggerEditorBody, triggerIcon } from "@/components/automations/TriggerPopover";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import {
  countSteps,
  type StepLocation,
  type WorkflowColor,
  type WorkflowStep,
  type WorkflowStepKind,
  type WorkflowTrigger,
} from "@/lib/workflows";

/**
 * Inline trigger inspector rendered beside the flowchart when the trigger start node is selected.
 */
export function TriggerInspector({
  trigger,
  nextRunAt,
  groupScoped,
  errorKey,
  disabled,
  onChange,
  onBack,
}: {
  trigger: WorkflowTrigger;
  nextRunAt?: string;
  workflowColor?: WorkflowColor;
  groupScoped: boolean;
  errorKey?: string;
  disabled?: boolean;
  onChange: (next: WorkflowTrigger) => void;
  onBack?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const Icon = triggerIcon(trigger);

  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <div className="flex h-11 flex-none items-center gap-2 border-b border-line-soft px-3.5 desk:px-5">
        {onBack ? (
          <Button
            size="icon-xs"
            variant="ghost"
            onClick={onBack}
            aria-label={t("automation.step.backToList")}
            className="desk:hidden"
          >
            <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}

        <span
          className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
          aria-hidden="true"
        >
          <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
        </span>

        <span className="min-w-0 flex-1 truncate text-small font-semibold text-ink">
          {t("automation.trigger")}
        </span>

        {nextRunAt ? (
          <span className="flex-none truncate font-mono text-micro text-ink-4">
            {t("automation.trigger.next", { time: format.dateTime(nextRunAt) })}
          </span>
        ) : null}
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain px-4 py-4 desk:px-5 desk:py-5">
        {errorKey ? (
          <p className="m-0 rounded-[9px] border border-err-line bg-err-bg px-3 py-2 text-small text-err">
            {t(errorKey)}
          </p>
        ) : null}

        <TriggerEditorBody
          trigger={trigger}
          onChange={onChange}
          disabled={disabled}
          groupScoped={groupScoped}
        />
      </div>
    </div>
  );
}

/**
 * Dedicated step inspector rendered beside the outline on desktop and full-width on narrow screens.
 * Keeps long agent instructions spacious while letting users jump across ancestor branches and siblings.
 */
export function StepTuning({
  location,
  agents,
  groupMembers,
  groupScoped,
  autoFocusKey,
  errorKey,
  disabled,
  onChange,
  onSelectStep,
  onInsertChild,
  onDuplicate,
  onRemove,
  onMove,
  onBack,
}: {
  location: StepLocation;
  agents: Agent[];
  groupMembers: { id: string; name: string }[];
  groupScoped: boolean;
  autoFocusKey?: string | null;
  errorKey?: string;
  disabled?: boolean;
  onChange: (patch: Partial<WorkflowStep>) => void;
  onSelectStep: (id: string) => void;
  onInsertChild: (parentId: string, container: "true" | "false" | "body", kind: WorkflowStepKind) => void;
  onDuplicate: () => void;
  onRemove: () => void;
  onMove: (direction: -1 | 1) => void;
  onBack?: () => void;
}) {
  const { t } = useI18n();
  const { step, index, siblings, path, inLoop, parentId } = location;
  const firstStep = parentId === null && index === 0;
  const canMoveUp = index > 0;
  const canMoveDown = index < siblings.length - 1;
  const tone = STEP_TONES[step.kind];
  const Icon = tone.icon;

  const primaryFieldRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    if (autoFocusKey !== step.id) return;
    const node = primaryFieldRef.current;
    if (!node) return;
    node.focus();
    const end = node.value.length;
    node.setSelectionRange(end, end);
  }, [autoFocusKey, step.id]);

  const insertPreviousAtCaret = () => {
    const token = "{{previous}}";
    const current = step.instruction ?? "";
    const node = primaryFieldRef.current;
    if (!node) {
      onChange({ instruction: `${current}${current ? " " : ""}${token}` });
      return;
    }
    const start = node.selectionStart ?? current.length;
    const end = node.selectionEnd ?? start;
    const before = current.slice(0, start);
    const after = current.slice(end);
    const padBefore = before.length > 0 && !/\s$/.test(before) ? " " : "";
    const padAfter = after.length > 0 && !/^\s/.test(after) ? " " : "";
    const inserted = `${padBefore}${token}${padAfter}`;
    const next = `${before}${inserted}${after}`;
    const caret = start + inserted.length;
    onChange({ instruction: next });
    requestAnimationFrame(() => {
      node.focus();
      node.setSelectionRange(caret, caret);
    });
  };

  const stepKindLabel = t(`automation.step.${step.kind}`);
  const agentsById = useMemo(() => new Map(agents.map((agent) => [agent.id, agent])), [agents]);

  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <div className="flex h-11 flex-none items-center gap-2 border-b border-line-soft px-3.5 desk:px-5">
        {onBack ? (
          <Button
            size="icon-xs"
            variant="ghost"
            onClick={onBack}
            aria-label={t("automation.step.backToList")}
            className="desk:hidden"
          >
            <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}

        <span
          className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
          aria-hidden="true"
        >
          <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
        </span>

        <nav className="flex min-w-0 flex-1 items-center gap-1 overflow-hidden text-small" aria-label={stepKindLabel}>
          {path.map((segment) => {
            const label =
              segment.container === "true"
                ? t("automation.step.then")
                : segment.container === "false"
                  ? t("automation.step.else")
                  : t("automation.step.loop");
            return (
              <Fragment key={`${segment.step.id}-${segment.container}`}>
                <button
                  type="button"
                  onClick={() => onSelectStep(segment.step.id)}
                  className="hidden max-w-[96px] truncate rounded-[5px] px-1 py-0.5 text-micro text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink sm:inline-block"
                >
                  {label}
                </button>
                <ChevronRight className="hidden h-3 w-3 flex-none text-ink-4 sm:block" aria-hidden="true" />
              </Fragment>
            );
          })}
          <span className="truncate font-semibold text-ink">{stepKindLabel}</span>
        </nav>

        <div className="flex flex-none items-center gap-0.5">
          <Button
            size="icon-xs"
            variant="ghost"
            disabled={disabled || !canMoveUp}
            onClick={() => onMove(-1)}
            aria-label={t("automation.step.moveUp")}
            title={t("automation.step.moveUp")}
          >
            <ArrowUp className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
          <Button
            size="icon-xs"
            variant="ghost"
            disabled={disabled || !canMoveDown}
            onClick={() => onMove(1)}
            aria-label={t("automation.step.moveDown")}
            title={t("automation.step.moveDown")}
          >
            <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
          <Button
            size="icon-xs"
            variant="ghost"
            disabled={disabled}
            onClick={onDuplicate}
            aria-label={t("common.duplicate")}
            title={t("common.duplicate")}
          >
            <Copy className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
          <span className="mx-1 h-4 w-px bg-line-soft" aria-hidden="true" />
          <Button
            size="icon-xs"
            variant="ghost"
            disabled={disabled}
            onClick={onRemove}
            aria-label={t("automation.step.remove")}
            title={t("automation.step.remove")}
            className="text-ink-3 hover:bg-err-bg hover:text-err"
          >
            <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain px-4 py-4 desk:px-6 desk:py-5">
        {errorKey ? (
          <p className="m-0 rounded-[9px] border border-err-line bg-err-bg px-3 py-2 text-small text-err">
            {t(errorKey)}
          </p>
        ) : null}

        {step.kind === "agent" ? (
          <>
            {groupScoped ? (
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  value={step.target ?? "first"}
                  disabled={disabled}
                  onValueChange={(target) =>
                    onChange({
                      target: target as "first" | "fixed" | "rule",
                      ...(target === "fixed"
                        ? { agent_id: step.agent_id || groupMembers[0]?.id || "" }
                        : { agent_id: "" }),
                    })
                  }
                >
                  <SelectTrigger className="h-9 w-full min-w-0 sm:w-[168px]" aria-label={t("automation.step.target")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="min-w-[200px]">
                    <SelectGroup>
                      <SelectItem value="first">{t("automation.step.target.first")}</SelectItem>
                      <SelectItem value="fixed">{t("automation.step.target.fixed")}</SelectItem>
                      {firstStep && (step.target ?? "first") !== "rule" ? null : (
                        <SelectItem value="rule">{t("automation.step.target.rule")}</SelectItem>
                      )}
                    </SelectGroup>
                  </SelectContent>
                </Select>

                {(step.target ?? "first") === "fixed" ? (
                  <Select
                    value={step.agent_id || "__none__"}
                    disabled={disabled}
                    onValueChange={(agentID) => onChange({ agent_id: agentID })}
                  >
                    <SelectTrigger className="h-9 min-w-[160px] flex-1" aria-label={t("automation.step.targetMember")}>
                      <SelectValue placeholder={t("automation.step.targetMember")} />
                    </SelectTrigger>
                    <SelectContent className="min-w-[200px]">
                      <SelectGroup>
                        <SelectItem value="__none__" disabled>
                          {t("automation.step.targetMember")}
                        </SelectItem>
                        {groupMembers.map((member) => (
                          <SelectItem key={member.id} value={member.id}>
                            {member.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                ) : null}

                {(step.target ?? "first") === "rule" ? (
                  <>
                    <Input
                      className="h-9 min-w-[140px] flex-1"
                      value={step.outcome ?? ""}
                      maxLength={40}
                      disabled={disabled}
                      onChange={(event) => onChange({ outcome: event.target.value })}
                      placeholder={t("automation.step.outcomePlaceholder")}
                      aria-label={t("automation.step.outcome")}
                    />
                    <Select
                      value={step.agent_id || "__none__"}
                      disabled={disabled}
                      onValueChange={(agentID) => onChange({ agent_id: agentID === "__none__" ? "" : agentID })}
                    >
                      <SelectTrigger className="h-9 min-w-[150px] flex-1" aria-label={t("automation.step.chooseTarget")}>
                        <SelectValue placeholder={t("automation.step.chooseTarget")} />
                      </SelectTrigger>
                      <SelectContent className="min-w-[200px]">
                        <SelectGroup>
                          <SelectItem value="__none__">{t("automation.step.letRulesChoose")}</SelectItem>
                          {groupMembers.map((member) => (
                            <SelectItem key={member.id} value={member.id}>
                              {member.name}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </>
                ) : null}
              </div>
            ) : (
              <AgentPicker
                agents={agents}
                value={step.agent_id ?? ""}
                disabled={disabled}
                invalid={errorKey === "automation.error.agent"}
                onChange={(agentID) => onChange({ agent_id: agentID })}
              />
            )}

            <div className="flex min-h-[260px] flex-1 flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <label htmlFor={`step-instruction-${step.id}`} className="text-tiny font-medium text-ink-3">
                  {t("automation.step.instructionLabel")}
                </label>
                <button
                  type="button"
                  disabled={disabled}
                  onClick={insertPreviousAtCaret}
                  className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface-2 px-2 py-0.5 text-micro text-ink-2 transition-colors hover:border-line-2 hover:bg-surface-3 hover:text-ink disabled:pointer-events-none disabled:opacity-50"
                >
                  {t("automation.step.insertPrevious")}
                  <code className="font-mono text-[10px] text-ink-3">{"{{previous}}"}</code>
                </button>
              </div>
              <Textarea
                ref={primaryFieldRef}
                id={`step-instruction-${step.id}`}
                value={step.instruction ?? ""}
                disabled={disabled}
                aria-invalid={errorKey === "automation.error.instruction" || undefined}
                onChange={(event) => onChange({ instruction: event.target.value })}
                placeholder={t("automation.step.agentPlaceholder")}
                className="min-h-[240px] flex-1 resize-none rounded-[11px] border-line bg-surface-2 px-3.5 py-3 text-body leading-[1.68] transition-colors focus:bg-surface"
              />
              {step.instruction ? (
                <div className="text-right text-micro tabular-nums text-ink-4">
                  {t("automation.step.chars", { count: step.instruction.length })}
                </div>
              ) : null}
            </div>
          </>
        ) : null}

        {step.kind === "human_gate" && step.gate ? (
          <GateEditor gate={step.gate} disabled={disabled} onChange={(gate) => onChange({ gate })} />
        ) : null}

        {step.kind === "handoff" ? (
          <>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Input
                className="h-9 min-w-0"
                value={step.outcome ?? ""}
                maxLength={40}
                disabled={disabled}
                onChange={(event) => onChange({ outcome: event.target.value })}
                placeholder={t("automation.step.outcomePlaceholder")}
                aria-label={t("automation.step.outcome")}
              />
              <Select
                value={step.agent_id || "__none__"}
                disabled={disabled}
                onValueChange={(agentID) => onChange({ agent_id: agentID === "__none__" ? "" : agentID })}
              >
                <SelectTrigger className="h-9 min-w-0" aria-label={t("automation.step.chooseTarget")}>
                  <SelectValue placeholder={t("automation.step.chooseTarget")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="__none__">{t("automation.step.letRulesChoose")}</SelectItem>
                    {groupMembers.map((member) => (
                      <SelectItem key={member.id} value={member.id}>
                        {member.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <div className="flex min-h-[220px] flex-1 flex-col gap-1.5">
              <label htmlFor={`step-note-${step.id}`} className="text-tiny font-medium text-ink-3">
                {t("automation.step.note")}
              </label>
              <Textarea
                ref={primaryFieldRef}
                id={`step-note-${step.id}`}
                value={step.note ?? ""}
                maxLength={2000}
                disabled={disabled}
                onChange={(event) => onChange({ note: event.target.value })}
                placeholder={t("automation.step.notePlaceholder")}
                className="min-h-[200px] flex-1 resize-none rounded-[11px] border-line bg-surface-2 px-3.5 py-3 text-body leading-[1.68] transition-colors focus:bg-surface"
              />
            </div>
          </>
        ) : null}

        {step.kind === "condition" ? (
          <>
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between">
                <label htmlFor={`step-condition-${step.id}`} className="text-tiny font-medium text-ink-3">
                  {t("automation.step.conditionLabel")}
                </label>
                <button type="button" className="text-tiny text-brand-600 hover:underline" disabled={disabled}
                  onClick={() => onChange({ condition: "gate.approved" })}>
                  {t("automation.gate.approved")}
                </button>
              </div>
              <Textarea
                ref={primaryFieldRef}
                id={`step-condition-${step.id}`}
                value={step.condition ?? ""}
                disabled={disabled}
                aria-invalid={errorKey === "automation.error.condition" || undefined}
                onChange={(event) => onChange({ condition: event.target.value })}
                placeholder={t("automation.step.conditionPlaceholder")}
                rows={4}
                className="min-h-[112px] rounded-[11px] border-line bg-surface-2 px-3.5 py-3 text-body leading-[1.68] transition-colors focus:bg-surface"
              />
            </div>

            <div className="mt-1 divide-y divide-line-soft border-t border-line-soft">
              <BranchSummaryRow
                label={t("automation.step.then")}
                dotColor="var(--ok)"
                steps={step.true_steps ?? []}
                agentsById={agentsById}
                groupScoped={groupScoped}
                allowBreak={inLoop}
                disabled={disabled}
                onSelectStep={onSelectStep}
                onAdd={(kind) => onInsertChild(step.id, "true", kind)}
              />
              <BranchSummaryRow
                label={t("automation.step.else")}
                dotColor="var(--ink-4)"
                steps={step.false_steps ?? []}
                agentsById={agentsById}
                groupScoped={groupScoped}
                allowBreak={inLoop}
                disabled={disabled}
                onSelectStep={onSelectStep}
                onAdd={(kind) => onInsertChild(step.id, "false", kind)}
              />
            </div>
          </>
        ) : null}

        {step.kind === "loop" ? (
          <>
            <div className="flex items-center justify-between gap-3 border-b border-line-soft pb-3">
              <span className="text-small font-medium text-ink-2">{t("automation.step.rounds")}</span>
              <div className="flex items-center gap-1 rounded-[9px] border border-line bg-surface-2 p-0.5">
                <Button
                  size="icon-xs"
                  variant="ghost"
                  disabled={disabled || (step.max_iterations ?? 5) <= 1}
                  onClick={() => onChange({ max_iterations: Math.max(1, (step.max_iterations ?? 5) - 1) })}
                  aria-label="-"
                >
                  <Minus className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                <input
                  type="number"
                  min={1}
                  max={50}
                  disabled={disabled}
                  aria-label={t("automation.step.rounds")}
                  value={step.max_iterations ?? 5}
                  onChange={(event) => {
                    const parsed = Number.parseInt(event.target.value, 10);
                    if (Number.isNaN(parsed)) return;
                    onChange({ max_iterations: Math.max(1, Math.min(50, parsed)) });
                  }}
                  className="w-10 border-0 bg-transparent text-center text-small font-semibold tabular-nums text-ink outline-none [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
                />
                <Button
                  size="icon-xs"
                  variant="ghost"
                  disabled={disabled || (step.max_iterations ?? 5) >= 50}
                  onClick={() => onChange({ max_iterations: Math.min(50, (step.max_iterations ?? 5) + 1) })}
                  aria-label="+"
                >
                  <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <label htmlFor={`step-loop-${step.id}`} className="text-tiny font-medium text-ink-3">
                {t("automation.step.loopConditionLabel")}
              </label>
              <Textarea
                ref={primaryFieldRef}
                id={`step-loop-${step.id}`}
                value={step.condition ?? ""}
                disabled={disabled}
                onChange={(event) => onChange({ condition: event.target.value })}
                placeholder={`${t("automation.step.loopPlaceholder")} · ${t("automation.step.loopEmpty")}`}
                rows={4}
                className="min-h-[112px] rounded-[11px] border-line bg-surface-2 px-3.5 py-3 text-body leading-[1.68] transition-colors focus:bg-surface"
              />
            </div>

            <div className="mt-1 border-t border-line-soft">
              <BranchSummaryRow
                label={t("automation.step.body")}
                dotColor="var(--plum)"
                steps={step.body ?? []}
                agentsById={agentsById}
                groupScoped={groupScoped}
                allowBreak
                disabled={disabled}
                onSelectStep={onSelectStep}
                onAdd={(kind) => onInsertChild(step.id, "body", kind)}
              />
            </div>
          </>
        ) : null}

        {step.kind === "break" ? (
          <p className="m-0 text-body text-ink-3">{t("automation.step.breakNote")}</p>
        ) : null}
      </div>
    </div>
  );
}

/** Compact searchable popover picker for assigning a standalone workflow step's agent. */
function AgentPicker({
  agents,
  value,
  disabled,
  invalid,
  onChange,
}: {
  agents: Agent[];
  value: string;
  disabled?: boolean;
  invalid?: boolean;
  onChange: (agentId: string) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const available = useMemo(() => agents.filter((agent) => agent.enabled && agent.can_use), [agents]);
  const selected = useMemo(() => agents.find((agent) => agent.id === value), [agents, value]);

  const filtered = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    if (!keyword) return available;
    return available.filter((agent) =>
      [agent.name, agent.description, agent.tool].some((field) => field?.toLowerCase().includes(keyword)),
    );
  }, [available, query]);

  useEffect(() => {
    if (!open) setQuery("");
  }, [open]);

  if (available.length === 0 && !selected) {
    return (
      <p className="m-0 rounded-[9px] bg-surface-2 px-3 py-2 text-small text-ink-3">
        {t("automation.step.agentNeedsGroup")}
      </p>
    );
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          disabled={disabled}
          aria-label={t("automation.agentPicker")}
          aria-invalid={invalid || undefined}
          className={cn(
            "flex h-10 w-full max-w-[340px] items-center gap-2.5 rounded-[10px] border bg-surface-2 px-3 text-left transition-colors duration-150",
            "hover:border-line-2 hover:bg-surface focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-60",
            invalid ? "border-err" : "border-line",
          )}
        >
          {selected ? (
            <>
              <AgentMark agentId={selected.id} name={selected.name} size={22} showTitle={false} />
              <span className="min-w-0 flex-1 truncate text-body font-medium text-ink">{selected.name}</span>
              {selected.tool ? (
                <span className="flex-none text-micro text-ink-4">{selected.tool}</span>
              ) : null}
            </>
          ) : (
            <>
              <UserRound className="h-4 w-4 flex-none text-ink-4" aria-hidden="true" />
              <span className="min-w-0 flex-1 truncate text-body text-ink-4">{t("automation.step.agentEmpty")}</span>
            </>
          )}
          <ChevronDown className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[300px] p-1.5">
        {available.length > 5 ? (
          <div className="relative mb-1.5">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
            <input
              type="text"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("automation.step.searchAgent")}
              aria-label={t("automation.step.searchAgent")}
              className="h-8 w-full rounded-[7px] border border-line bg-surface-2 pl-8 pr-2.5 text-small text-ink outline-none placeholder:text-ink-4 focus:border-line-2 focus:bg-surface"
            />
          </div>
        ) : null}
        <div className="flex max-h-[240px] flex-col gap-0.5 overflow-y-auto">
          {filtered.map((agent) => {
            const active = agent.id === value;
            return (
              <button
                key={agent.id}
                type="button"
                onClick={() => {
                  onChange(agent.id);
                  setOpen(false);
                }}
                className={cn(
                  "flex w-full items-center gap-2.5 rounded-[8px] px-2 py-1.5 text-left transition-colors duration-150",
                  active ? "bg-surface-3 text-ink" : "hover:bg-surface-3",
                )}
              >
                <AgentMark agentId={agent.id} name={agent.name} size={22} showTitle={false} />
                <span className="min-w-0 flex-1">
                  <b className="block truncate text-small font-medium text-ink">{agent.name}</b>
                  {agent.description || agent.tool ? (
                    <span className="block truncate text-micro text-ink-3">{agent.description || agent.tool}</span>
                  ) : null}
                </span>
                {active ? <Check className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Flat summary row for jumping to child steps or adding one inside a condition or loop inspector. */
function BranchSummaryRow({
  label,
  dotColor,
  steps,
  agentsById,
  groupScoped,
  allowBreak,
  disabled,
  onSelectStep,
  onAdd,
}: {
  label: string;
  dotColor: string;
  steps: WorkflowStep[];
  agentsById: Map<string, Agent>;
  groupScoped: boolean;
  allowBreak: boolean;
  disabled?: boolean;
  onSelectStep: (id: string) => void;
  onAdd: (kind: WorkflowStepKind) => void;
}) {
  const { t } = useI18n();
  const total = countSteps(steps);
  return (
    <div className="flex flex-col gap-2 py-3">
      <div className="flex items-center gap-2">
        <span className="size-1.5 flex-none rounded-full" style={{ background: dotColor }} aria-hidden="true" />
        <span className="text-small font-medium text-ink">{label}</span>
        <span className="text-micro tabular-nums text-ink-4">
          {total > 0 ? t("automation.step.count", { count: total }) : t("automation.step.emptyBranch")}
        </span>
        {!disabled ? (
          <div className="ml-auto">
            <AddStepMenu
              align="end"
              allowBreak={allowBreak}
              allowHandoff
              groupScoped={groupScoped}
              onAdd={onAdd}
              trigger={
                <button
                  type="button"
                  className="inline-flex items-center gap-1 rounded-[7px] px-2 py-1 text-micro text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
                >
                  <Plus className="h-3 w-3" aria-hidden="true" />
                  {t("automation.step.addShort")}
                </button>
              }
            />
          </div>
        ) : null}
      </div>
      {steps.length > 0 ? (
        <div className="flex flex-wrap gap-1.5">
          {steps.map((child) => {
            const tone = STEP_TONES[child.kind];
            const ChildIcon = tone.icon;
            const agentName = child.agent_id ? agentsById.get(child.agent_id)?.name : undefined;
            const text =
              child.kind === "agent"
                ? agentName || stepSummaryText(child.instruction) || t("automation.step.agent")
                : child.kind === "condition"
                  ? stepSummaryText(child.condition) || t("automation.step.condition")
                  : child.kind === "loop"
                    ? stepSummaryText(child.condition) || t("automation.step.iterations", { count: child.max_iterations ?? 5 })
                    : t(`automation.step.${child.kind}`);
            return (
              <button
                key={child.id}
                type="button"
                onClick={() => onSelectStep(child.id)}
                className="inline-flex max-w-[240px] items-center gap-1.5 rounded-[8px] border border-line bg-surface-2 px-2.5 py-1 text-small text-ink-2 transition-colors hover:border-line-2 hover:bg-surface hover:text-ink"
              >
                <ChildIcon className="h-3 w-3 flex-none text-ink-3" aria-hidden="true" />
                <span className="truncate">{text}</span>
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
