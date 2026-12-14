import { ArrowRight, ChevronDown, ChevronUp, Plus, Trash2 } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import type { RoutingAction, RoutingRule, RoutingWhenKind } from "@/lib/catalog";

export interface RoutingMember {
  id: string;
  name: string;
}

function newId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `rule-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function blankRule(rules: RoutingRule[]): RoutingRule {
  if (!rules.some((rule) => rule.when.kind === "always")) {
    return { id: newId(), when: { kind: "always" }, then: { action: "choose", agent_ids: [] } };
  }
  return { id: newId(), when: { kind: "outcome", value: "" }, then: { action: "choose", agent_ids: [] } };
}

/** Local validation mirrors the server rules so an invalid row never leaves the sheet. */
function issueOf(
  rule: RoutingRule,
  rules: RoutingRule[],
  members: RoutingMember[],
  automations: { id: string; name: string }[],
): string | null {
  const defaults = rules.filter((item) => item.when.kind === "always");
  if (defaults.length > 1) return "groups.rule.error.multipleDefaults";
  if (rule.when.kind === "always" && rules[rules.length - 1]?.id !== rule.id) {
    return "groups.rule.error.defaultLast";
  }
  if (rule.when.kind === "outcome") {
    const value = rule.when.value?.trim().toLowerCase() ?? "";
    if (!value) return "groups.rule.error.outcome";
    if (rules.some((item) => item.id !== rule.id && item.when.kind === "outcome" && item.when.value?.trim().toLowerCase() === value)) {
      return "groups.rule.error.duplicate";
    }
  }
  if (rule.when.kind === "judge" && !rule.when.condition?.trim()) return "groups.rule.error.condition";
  if (rule.then.action === "handoff") {
    if (rule.then.agent_ids.length !== 1) return "groups.rule.error.target";
    if (!members.some((member) => member.id === rule.then.agent_ids[0])) return "groups.rule.error.targetNotMember";
  }
  if (rule.then.action === "automation") {
    if (!rule.then.automation_id) return "groups.rule.error.automation";
    if (automations.length > 0 && !automations.some((item) => item.id === rule.then.automation_id)) {
      return "groups.rule.error.automationUnavailable";
    }
  }
  return null;
}

/** True when every row is valid; the sheet uses it to gate saving. */
export function routingRulesValid(
  rules: RoutingRule[],
  members: RoutingMember[],
  automations: { id: string; name: string }[] = [],
): boolean {
  return rules.every((rule) => issueOf(rule, rules, members, automations) === null);
}

function withValidMembers(ids: string[], members: RoutingMember[]): string[] {
  return ids.filter((id) => members.some((member) => member.id === id));
}

/**
 * Ordered rule editor: condition on the left, action and target on the right.
 *
 * The default rule stays last, so the flow reads top to bottom. Outcomes are
 * typed once and suggested again; handoff fixes one member, choose keeps a set.
 */
export function RoutingRulesEditor({
  rules,
  members,
  automations,
  onChange,
  disabled,
}: {
  rules: RoutingRule[];
  members: RoutingMember[];
  automations: { id: string; name: string }[];
  onChange: (rules: RoutingRule[]) => void;
  disabled?: boolean;
}) {
  const { t } = useI18n();

  const update = (id: string, patch: Partial<RoutingRule>) => {
    let next = rules.map((rule) => {
      if (rule.id !== id) return rule;
      const merged: RoutingRule = {
        ...rule,
        ...patch,
        when: { ...rule.when, ...(patch.when ?? {}) },
        then: { ...rule.then, ...(patch.then ?? {}) },
      };
      if (merged.when.kind !== "outcome") merged.when.value = "";
      if (merged.when.kind !== "judge") merged.when.condition = "";
      merged.then.agent_ids = withValidMembers(merged.then.agent_ids, members);
      if (merged.then.action === "end" || merged.then.action === "automation") {
        merged.then.agent_ids = [];
      }
      if (merged.then.action === "automation" && !merged.then.automation_id && automations[0]) {
        merged.then.automation_id = automations[0].id;
      }
      if (merged.then.action !== "automation") merged.then.automation_id = "";
      if (merged.then.action === "handoff" && merged.then.agent_ids.length === 0 && members[0]) {
        merged.then.agent_ids = [members[0].id];
      }
      return merged;
    });
    // A default rule belongs at the end; moving it there keeps the list readable
    // and matches evaluation order.
    const defaultRule = next.find((rule) => rule.when.kind === "always");
    if (defaultRule && next[next.length - 1]?.id !== defaultRule.id) {
      next = [...next.filter((rule) => rule.id !== defaultRule.id), defaultRule];
    }
    onChange(next);
  };

  const add = () => onChange([...rules, blankRule(rules)]);

  const remove = (id: string) => {
    const next = rules.filter((rule) => rule.id !== id);
    onChange(next.length > 0 ? next : [blankRule([])]);
  };

  const move = (index: number, direction: -1 | 1) => {
    const target = index + direction;
    if (target < 0 || target >= rules.length) return;
    const next = [...rules];
    const current = next[index];
    const other = next[target];
    if (!current || !other) return;
    next[index] = other;
    next[target] = current;
    onChange(next);
  };

  const outcomes = rules
    .filter((rule) => rule.when.kind === "outcome" && rule.when.value?.trim())
    .map((rule) => rule.when.value!.trim());

  return (
    <div className="flex flex-col gap-2">
      {rules.map((rule, index) => {
        const issue = issueOf(rule, rules, members, automations);
        const target = rule.then.agent_ids[0] ?? "";
        const anotherDefault = rules.some((item) => item.id !== rule.id && item.when.kind === "always");
        const canMoveUp = index > 0 && rule.when.kind !== "always";
        const canMoveDown = index < rules.length - 1 && rules[index + 1]?.when.kind !== "always";
        return (
          <div
            key={rule.id}
            className={cn(
              "rounded-[10px] border bg-surface p-2.5 transition-colors duration-150",
              issue ? "border-err/40" : "border-line",
            )}
          >
            <div className="flex flex-col gap-2 desk:flex-row desk:items-start">
              <div className="grid min-w-0 flex-1 gap-2 desk:grid-cols-[minmax(0,1fr)_minmax(0,1.05fr)]">
                <div className="flex min-w-0 items-center gap-1.5">
                  <Select
                    value={rule.when.kind}
                    disabled={disabled}
                    onValueChange={(kind) => update(rule.id, { when: { kind: kind as RoutingWhenKind } })}
                  >
                    <SelectTrigger className="h-8 w-[92px] flex-none" aria-label={t("groups.rule.condition")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="outcome">{t("groups.rule.kind.outcome")}</SelectItem>
                        <SelectItem value="judge">{t("groups.rule.kind.judge")}</SelectItem>
                        {anotherDefault ? null : (
                          <SelectItem value="always">{t("groups.rule.kind.always")}</SelectItem>
                        )}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {rule.when.kind === "outcome" ? (
                    <Input
                      className="h-8 min-w-0 flex-1"
                      value={rule.when.value ?? ""}
                      maxLength={40}
                      disabled={disabled}
                      list={`routing-outcomes-${rule.id}`}
                      aria-label={t("groups.rule.outcome")}
                      placeholder={t("groups.rule.outcomePlaceholder")}
                      onChange={(event) => update(rule.id, { when: { kind: "outcome", value: event.target.value } })}
                    />
                  ) : rule.when.kind === "judge" ? (
                    <Input
                      className="h-8 min-w-0 flex-1"
                      value={rule.when.condition ?? ""}
                      maxLength={2000}
                      disabled={disabled}
                      aria-label={t("groups.rule.conditionText")}
                      placeholder={t("groups.rule.conditionPlaceholder")}
                      onChange={(event) => update(rule.id, { when: { kind: "judge", condition: event.target.value } })}
                    />
                  ) : (
                    <span className="min-w-0 truncate text-small text-ink-3">{t("groups.rule.otherwise")}</span>
                  )}
                  <datalist id={`routing-outcomes-${rule.id}`}>
                    {outcomes.map((value) => (
                      <option key={value} value={value} />
                    ))}
                  </datalist>
                </div>

                <div className="flex min-w-0 flex-wrap items-center gap-1.5 sm:flex-nowrap">
                  <ArrowRight className="ic hidden h-3.5 w-3.5 flex-none text-ink-4 sm:inline-block" aria-hidden="true" />
                  <Select
                    value={rule.then.action}
                    disabled={disabled}
                    onValueChange={(action) =>
                      update(rule.id, { then: { action: action as RoutingAction, agent_ids: rule.then.agent_ids } })
                    }
                  >
                    <SelectTrigger className="h-8 w-full min-w-0 sm:w-[164px] sm:flex-none" aria-label={t("groups.rule.action")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent className="min-w-[210px]">
                      <SelectGroup>
                        <SelectItem value="handoff">{t("groups.rule.action.handoff")}</SelectItem>
                        <SelectItem value="choose">{t("groups.rule.action.choose")}</SelectItem>
                        <SelectItem value="automation">{t("groups.rule.action.automation")}</SelectItem>
                        <SelectItem value="end">{t("groups.rule.action.end")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {rule.then.action === "handoff" ? (
                    <Select
                      value={target || "__none__"}
                      disabled={disabled}
                      onValueChange={(agentID) =>
                        update(rule.id, { then: { action: "handoff", agent_ids: [agentID] } })
                      }
                    >
                      <SelectTrigger className="h-8 min-w-0 flex-1" aria-label={t("groups.rule.target")}>
                        <SelectValue placeholder={t("groups.rule.targetPlaceholder")} />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="__none__" disabled>
                            {t("groups.rule.targetPlaceholder")}
                          </SelectItem>
                          {members.map((member) => (
                            <SelectItem key={member.id} value={member.id}>
                              <span className="flex items-center gap-1.5">
                                <AgentMark agentId={member.id} name={member.name} size={18} />
                                {member.name}
                              </span>
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  ) : rule.then.action === "automation" ? (
                    <Select
                      value={rule.then.automation_id || "__none__"}
                      disabled={disabled}
                      onValueChange={(automationID) =>
                        update(rule.id, { then: { action: "automation", agent_ids: [], automation_id: automationID } })
                      }
                    >
                      <SelectTrigger className="h-8 min-w-0 flex-1" aria-label={t("groups.rule.automation")}>
                        <SelectValue placeholder={t("groups.rule.automation")} />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="__none__" disabled>
                            {t("groups.rule.automation")}
                          </SelectItem>
                          {automations.map((item) => (
                            <SelectItem key={item.id} value={item.id}>
                              {item.name}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  ) : rule.then.action === "end" ? (
                    <span className="min-w-0 truncate text-small text-ink-3">{t("groups.rule.endHint")}</span>
                  ) : null}
                </div>
              </div>

              <div className="flex flex-none items-center justify-end gap-1 desk:items-start desk:gap-0.5">
                <button
                  type="button"
                  aria-label={t("groups.rule.moveUp")}
                  disabled={disabled || !canMoveUp}
                  onClick={() => move(index, -1)}
                  className="grid size-8 place-items-center rounded-[6px] text-ink-4 transition-colors duration-150 hover:bg-surface-2 hover:text-ink disabled:pointer-events-none disabled:opacity-30 desk:size-6"
                >
                  <ChevronUp className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label={t("groups.rule.moveDown")}
                  disabled={disabled || !canMoveDown}
                  onClick={() => move(index, 1)}
                  className="grid size-8 place-items-center rounded-[6px] text-ink-4 transition-colors duration-150 hover:bg-surface-2 hover:text-ink disabled:pointer-events-none disabled:opacity-30 desk:size-6"
                >
                  <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label={t("groups.rule.remove")}
                  disabled={disabled}
                  onClick={() => remove(rule.id)}
                  className="grid size-8 place-items-center rounded-[6px] text-ink-4 transition-colors duration-150 hover:bg-err-bg hover:text-err disabled:pointer-events-none disabled:opacity-30 desk:size-6"
                >
                  <Trash2 className="h-3 w-3" aria-hidden="true" />
                </button>
              </div>
            </div>

            {issue ? <p className="m-0 mt-1.5 text-mini text-err">{t(issue)}</p> : null}

            {rule.then.action === "choose" ? (
              <div className="mt-2 flex flex-wrap gap-1.5 border-t border-line-soft pt-2">
                <button
                  type="button"
                  aria-pressed={rule.then.agent_ids.length === 0}
                  disabled={disabled}
                  onClick={() => update(rule.id, { then: { action: "choose", agent_ids: [] } })}
                  className={cn(
                    "inline-flex h-7 items-center rounded-pill border px-2.5 text-mini transition-colors duration-150",
                    "focus-visible:outline-none focus-visible:shadow-ring",
                    rule.then.agent_ids.length === 0
                      ? "border-brand-solid bg-brand-solid text-on-brand"
                      : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                  )}
                >
                  {t("groups.rule.anyMember")}
                </button>
                {members.map((member) => {
                  const active = rule.then.agent_ids.includes(member.id);
                  return (
                    <button
                      key={member.id}
                      type="button"
                      aria-pressed={active}
                      disabled={disabled}
                      onClick={() => {
                        const ids = active
                          ? rule.then.agent_ids.filter((id) => id !== member.id)
                          : [...rule.then.agent_ids, member.id];
                        update(rule.id, { then: { action: "choose", agent_ids: ids } });
                      }}
                      className={cn(
                        "inline-flex h-7 items-center gap-1.5 rounded-pill border px-2.5 text-mini transition-colors duration-150",
                        "focus-visible:outline-none focus-visible:shadow-ring",
                        active
                          ? "border-brand-solid bg-brand-solid text-on-brand"
                          : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                      )}
                    >
                      <AgentMark agentId={member.id} name={member.name} size={18} />
                      {member.name}
                    </button>
                  );
                })}
              </div>
            ) : null}

          </div>
        );
      })}

      <Button type="button" size="sm" variant="ghost" className="self-start" disabled={disabled} onClick={add}>
        <Plus className="ic" aria-hidden="true" />
        {t("groups.rule.add")}
      </Button>
    </div>
  );
}
