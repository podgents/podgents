import { ArrowDown, ArrowUp, CornerDownRight, Minus, Plus, Trash2, X } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import type { Agent } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import type { WorkflowStep } from "@/lib/workflows";
import { cn } from "@/lib/cn";

/**
 * Inline tuning tray. It opens under the selected step instead of in a modal, so the recipe
 * stays visible while the sentence is being written. Agent steps pick a face; branch and loop
 * steps only need the natural-language condition.
 */
export function StepTuning({
  step,
  agents,
  groupMembers,
  groupScoped,
  firstStep,
  onChange,
  onClose,
  onRemove,
  onMove,
  canMoveUp,
  canMoveDown,
}: {
  step: WorkflowStep;
  agents: Agent[];
  groupMembers: { id: string; name: string }[];
  groupScoped: boolean;
  firstStep?: boolean;
  onChange: (patch: Partial<WorkflowStep>) => void;
  onClose: () => void;
  onRemove: () => void;
  onMove: (direction: -1 | 1) => void;
  canMoveUp: boolean;
  canMoveDown: boolean;
}) {
  const { t } = useI18n();
  const available = agents.filter((agent) => agent.enabled && agent.can_use);

  return (
    <div className="animate-rise rounded-[14px] border border-line bg-surface p-2.5 shadow-sm">
      <div className="mb-1.5 flex justify-end">
        <Button size="icon-xs" variant="ghost" onClick={onClose} aria-label={t("automation.close")}>
          <X className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      </div>

      {step.kind === "agent" ? (
        <div className="flex flex-col gap-3">
          {groupScoped ? (
            <div className="flex flex-wrap items-center gap-1.5">
              <CornerDownRight className="ic flex-none text-ink-3" aria-hidden="true" />
              <Select
                value={step.target ?? "first"}
                onValueChange={(target) =>
                  onChange({
                    target: target as "first" | "fixed" | "rule",
                    ...(target === "fixed"
                      ? { agent_id: step.agent_id || groupMembers[0]?.id || "" }
                      : { agent_id: "" }),
                  })
                }
              >
                <SelectTrigger className="h-8 w-full min-w-0 sm:w-[168px]" aria-label={t("automation.step.target")}>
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
                <Select value={step.agent_id || "__none__"} onValueChange={(agentID) => onChange({ agent_id: agentID })}>
                  <SelectTrigger className="h-8 min-w-0 flex-1" aria-label={t("automation.step.targetMember")}>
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
                    className="h-8 w-full min-w-0 flex-1 sm:min-w-[140px]"
                    value={step.outcome ?? ""}
                    maxLength={40}
                    onChange={(event) => onChange({ outcome: event.target.value })}
                    placeholder={t("automation.step.outcomePlaceholder")}
                    aria-label={t("automation.step.outcome")}
                  />
                  <Select
                    value={step.agent_id || "__none__"}
                    onValueChange={(agentID) => onChange({ agent_id: agentID === "__none__" ? "" : agentID })}
                  >
                    <SelectTrigger className="h-8 min-w-0 flex-1" aria-label={t("automation.step.chooseTarget")}>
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
            <div className="flex flex-col gap-1.5">
              <span className="text-tiny text-ink-3">{t("automation.agentPicker")}</span>
              {available.length === 0 ? (
                <p className="m-0 rounded-[9px] bg-surface-2 px-2.5 py-2 text-small text-ink-3">
                  {t("automation.step.agentNeedsGroup")}
                </p>
              ) : (
                <div className="grid max-h-[148px] grid-cols-1 gap-1.5 overflow-y-auto pr-0.5 sm:grid-cols-2">
                  {available.map((agent) => {
                    const active = step.agent_id === agent.id;
                    return (
                      <button
                        key={agent.id}
                        type="button"
                        onClick={() => onChange({ agent_id: agent.id })}
                        className={cn(
                          "flex items-center gap-2 rounded-[10px] border px-2 py-1.5 text-left transition-all duration-200",
                          active
                            ? "border-terra bg-terra-50 shadow-sm"
                            : "border-line bg-surface hover:border-line-2 hover:bg-surface-2",
                        )}
                      >
                        <AgentMark agentId={agent.id} name={agent.name} size={24} />
                        <span className="min-w-0">
                          <b className="block truncate text-small font-semibold text-ink">{agent.name}</b>
                          <span className="block truncate text-[10.5px] text-ink-3">{agent.description || agent.tool}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}
          <label className="flex flex-col gap-1.5">
            <span className="text-tiny text-ink-3">{t("automation.step.instructionLabel")}</span>
            <Textarea
              value={step.instruction ?? ""}
              onChange={(event) => onChange({ instruction: event.target.value })}
              placeholder={t("automation.step.agentPlaceholder")}
              rows={3}
              className="min-h-[84px] text-body-lg"
            />
          </label>
          <div className="flex flex-wrap gap-1.5">
            <button
              type="button"
              onClick={() => onChange({ instruction: `${step.instruction ?? ""}${step.instruction ? " " : ""}{{previous}}` })}
              className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2 py-0.5 text-[10.5px] text-ink-2 transition-colors hover:border-line-2"
            >
              {t("automation.step.insertPrevious")}
              <code className="font-mono text-[10px] text-ink-3">{"{{previous}}"}</code>
            </button>
          </div>
        </div>
      ) : null}

      {step.kind === "handoff" ? (
        <div className="flex flex-col gap-3">
          <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
            <Input
              className="h-8 min-w-0"
              value={step.outcome ?? ""}
              maxLength={40}
              onChange={(event) => onChange({ outcome: event.target.value })}
              placeholder={t("automation.step.outcomePlaceholder")}
              aria-label={t("automation.step.outcome")}
            />
            <Select
              value={step.agent_id || "__none__"}
              onValueChange={(agentID) => onChange({ agent_id: agentID === "__none__" ? "" : agentID })}
            >
              <SelectTrigger className="h-8 min-w-0" aria-label={t("automation.step.chooseTarget")}>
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
          <label className="flex flex-col gap-1.5">
            <span className="text-tiny text-ink-3">{t("automation.step.note")}</span>
            <Textarea
              value={step.note ?? ""}
              maxLength={2000}
              onChange={(event) => onChange({ note: event.target.value })}
              placeholder={t("automation.step.notePlaceholder")}
              rows={3}
              className="min-h-[84px] text-body-lg"
            />
          </label>
        </div>
      ) : null}

      {step.kind === "condition" ? (
        <label className="flex flex-col gap-1.5">
          <span className="text-tiny text-ink-3">{t("automation.step.conditionLabel")}</span>
          <Textarea
            value={step.condition ?? ""}
            onChange={(event) => onChange({ condition: event.target.value })}
            placeholder={t("automation.step.conditionPlaceholder")}
            rows={3}
            className="min-h-[84px] text-body-lg"
          />
        </label>
      ) : null}

      {step.kind === "loop" ? (
        <div className="flex flex-col gap-3">
          <label className="flex flex-col gap-1.5">
            <span className="text-tiny text-ink-3">{t("automation.step.loopConditionLabel")}</span>
            <Textarea
              value={step.condition ?? ""}
              onChange={(event) => onChange({ condition: event.target.value })}
              placeholder={t("automation.step.loopPlaceholder")}
              rows={3}
              className="min-h-[84px] text-body-lg"
            />
          </label>
          <div className="flex items-center gap-2">
            <span className="text-tiny text-ink-3">{t("automation.step.iterations", { count: step.max_iterations ?? 5 })}</span>
            <span className="flex-1" />
            <div className="flex items-center gap-1 rounded-[9px] border border-line bg-surface-2 p-0.5">
              <Button
                size="icon-xs"
                variant="ghost"
                onClick={() => onChange({ max_iterations: Math.max(1, (step.max_iterations ?? 5) - 1) })}
                aria-label="-"
              >
                <Minus className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
              <b className="w-6 text-center text-small text-ink">{step.max_iterations ?? 5}</b>
              <Button
                size="icon-xs"
                variant="ghost"
                onClick={() => onChange({ max_iterations: Math.min(50, (step.max_iterations ?? 5) + 1) })}
                aria-label="+"
              >
                <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
          </div>
          <p className="m-0 text-tiny text-ink-3">{t("automation.step.loopEmpty")}</p>
        </div>
      ) : null}

      {step.kind === "break" ? (
        <p className="m-0 rounded-[10px] bg-surface-2 px-2.5 py-2 text-small text-ink-3">
          {t("automation.step.breakNote")}
        </p>
      ) : null}

      <div className="mt-3 flex items-center gap-1 border-t border-line-soft pt-2">
        {canMoveUp || canMoveDown ? (
          <>
            <Button
              size="icon-xs"
              variant="ghost"
              disabled={!canMoveUp}
              onClick={() => onMove(-1)}
              aria-label={t("automation.step.moveUp")}
            >
              <ArrowUp className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
            <Button
              size="icon-xs"
              variant="ghost"
              disabled={!canMoveDown}
              onClick={() => onMove(1)}
              aria-label={t("automation.step.moveDown")}
            >
              <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </>
        ) : null}
        <span className="flex-1" />
        <Button size="sm" variant="ghost" className="text-err hover:bg-err-bg" onClick={onRemove}>
          <Trash2 className="ic" aria-hidden="true" />
          {t("automation.step.remove")}
        </Button>
      </div>
    </div>
  );
}
