import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Flag, MessageSquare, Sparkles } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { useI18n } from "@/lib/i18n";
import type { RoutingRule, WorkGroup } from "@/lib/catalog";

interface Edge {
  d: string;
  hot: boolean;
}

/** Width at which the four columns hold their labels without wrapping. */
const WIDE_MIN = 780;

function conditionLabel(rule: RoutingRule, t: (key: string, values?: Record<string, string | number>) => string): string {
  switch (rule.when.kind) {
    case "outcome":
      return t("groups.flow.conditionOutcome", { value: rule.when.value ?? "" });
    case "judge":
      return t("groups.flow.conditionJudge", { value: rule.when.condition ?? "" });
    default:
      return t("groups.flow.otherwise");
  }
}

/**
 * Work group routing flow.
 *
 * Only configured routes are drawn: a fixed handoff, a choose set, an
 * automation, or the end. Conditions sit on the target cards, so the animated
 * links show the actual shape of the collaboration instead of a loose roster.
 */
export function GroupFlow({ group }: { group: WorkGroup }) {
  const { t } = useI18n();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const nodeRefs = useRef(new Map<string, HTMLElement>());
  const [edges, setEdges] = useState<Edge[]>([]);
  const [wide, setWide] = useState(false);

  const first = group.first_handler_agent_id
    ? group.members.find((member) => member.id === group.first_handler_agent_id)
    : undefined;

  const targets = useMemo(() => {
    const map = new Map<string, string[]>();
    const add = (id: string, label: string) => {
      const existing = map.get(id) ?? [];
      if (!existing.includes(label)) existing.push(label);
      map.set(id, existing);
    };
    const rules = group.routing_rules ?? [];
    // A full-roster choose never hands work to the agent that already has it.
    // Explicit handoff/choose lists may still name the first handler.
    const openTargets = group.members.filter((member) => member.id !== first?.id);
    if (rules.length === 0) {
      for (const member of openTargets) add(member.id, t("groups.flow.otherwise"));
      return map;
    }
    for (const rule of rules) {
      const label = conditionLabel(rule, t);
      if (rule.then.action === "end") {
        add("end", label);
        continue;
      }
      if (rule.then.action === "automation") {
        add("automation", label);
        continue;
      }
      const ids = rule.then.action === "choose" && rule.then.agent_ids.length === 0
        ? openTargets.map((member) => member.id)
        : rule.then.agent_ids;
      for (const id of ids) add(id, label);
    }
    return map;
  }, [first?.id, group.routing_rules, group.members, t]);

  const targetMembers = useMemo(
    () => group.members.filter((member) => targets.has(member.id)),
    [group.members, targets],
  );
  const hasAutomation = targets.has("automation");
  const endLabels = targets.get("end") ?? [];

  const draw = useCallback(() => {
    const root = containerRef.current;
    if (!root) return;
    const nextWide = root.clientWidth >= WIDE_MIN;
    setWide(nextWide);
    if (!nextWide) {
      setEdges([]);
      return;
    }
    const frame = root.getBoundingClientRect();
    const point = (id: string, side: "left" | "right"): [number, number] | null => {
      const node = nodeRefs.current.get(id);
      if (!node) return null;
      const rect = node.getBoundingClientRect();
      return [side === "right" ? rect.right - frame.left : rect.left - frame.left, rect.top - frame.top + rect.height / 2];
    };
    const link = (from: string, to: string, hot: boolean): Edge | null => {
      const start = point(from, "right");
      const end = point(to, "left");
      if (!start || !end) return null;
      const mid = (start[0] + end[0]) / 2;
      return { d: `M${start[0]} ${start[1]}C${mid} ${start[1]} ${mid} ${end[1]} ${end[0]} ${end[1]}`, hot };
    };

    const next: Edge[] = [];
    const targets = targetMembers.map((member) => `member-${member.id}`);
    if (hasAutomation) targets.push("automation");
    if (first) {
      const startLink = link("start", "first", true);
      if (startLink) next.push(startLink);
      for (const target of targets) {
        const edge = link("first", target, true);
        if (edge) next.push(edge);
      }
      if (endLabels.length > 0) {
        const edge = link("first", "end", false);
        if (edge) next.push(edge);
      }
      for (const target of targets) {
        const edge = link(target, "end", false);
        if (edge) next.push(edge);
      }
      if (targets.length === 0 && endLabels.length === 0) {
        const edge = link("first", "end", false);
        if (edge) next.push(edge);
      }
    } else {
      for (const target of targets) {
        const edge = link("start", target, true);
        if (edge) next.push(edge);
        const endEdge = link(target, "end", false);
        if (endEdge) next.push(endEdge);
      }
      if (targets.length === 0) {
        const edge = link("start", "end", false);
        if (edge) next.push(edge);
      }
    }
    setEdges(next);
  }, [endLabels.length, first, hasAutomation, targetMembers]);

  useEffect(() => {
    const root = containerRef.current;
    if (!root) return;
    const observer = new ResizeObserver(() => draw());
    observer.observe(root);
    window.addEventListener("resize", draw);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", draw);
    };
  }, [draw]);

  useEffect(() => {
    if (!wide) return;
    const frame = window.requestAnimationFrame(draw);
    return () => window.cancelAnimationFrame(frame);
  }, [wide, draw]);

  const register = (id: string) => (node: HTMLElement | null) => {
    if (node) nodeRefs.current.set(id, node);
    else nodeRefs.current.delete(id);
  };

  return (
    <div ref={containerRef} className="flow-canvas">
      <svg className={wide ? "flow-links block" : "flow-links hidden"} aria-hidden="true">
        {edges.map((edge, index) => (
          <path key={index} d={edge.d} className={edge.hot ? "hot" : undefined} />
        ))}
      </svg>

      <div
        className={
          wide
            ? "relative grid grid-cols-[1fr_1fr_1.1fr_0.9fr] items-center gap-10"
            : "relative grid grid-cols-1 items-stretch gap-3.5"
        }
      >
        <div className="flex flex-col gap-3.5">
          <div
            ref={register("start")}
            className="flex items-center gap-2.5 rounded-[10px] border border-brand-solid bg-brand-solid px-3 py-2.5 text-on-brand"
          >
            <span className="grid h-[34px] w-[34px] flex-none place-items-center rounded-full bg-white/10">
              <MessageSquare className="ic" aria-hidden="true" />
            </span>
            <span className="min-w-0">
              <b className="block text-body font-semibold">{t("groups.flow.start")}</b>
              <small className="block text-tiny text-sage-300">{t("groups.flow.startHint")}</small>
            </span>
          </div>
        </div>

        <div className="flex flex-col gap-3.5">
          {first ? (
            <div
              ref={register("first")}
              className="relative flex items-center gap-2.5 rounded-[10px] border border-terra bg-surface px-3 py-2.5 transition-colors hover:bg-surface-2"
            >
              <span className="absolute -top-2.5 left-3 rounded-pill bg-terra-solid px-2 py-px text-[10.5px] font-semibold text-white">
                {t("groups.flow.first")}
              </span>
              <EntityLink kind="agent" id={first.id} name={first.name} variant="avatar">
                <AgentMark agentId={first.id} name={first.name} size={34} />
              </EntityLink>
              <span className="min-w-0">
                <EntityLink kind="agent" id={first.id} name={first.name} className="block truncate text-body font-semibold text-ink">
                  <b className="block truncate font-semibold">{first.name}</b>
                </EntityLink>
                <small className="block text-tiny text-ink-3">{t("groups.flow.firstHint")}</small>
              </span>
            </div>
          ) : (
            <EmptyHint className="rounded-[10px] border border-dashed border-line-2 bg-surface py-4" title={t("groups.flow.noFirst")} />
          )}
        </div>

        <div className="flex flex-col gap-3.5">
          {targetMembers.map((member) => (
            <div
              key={member.id}
              ref={register(`member-${member.id}`)}
              className="flex items-center gap-2.5 rounded-[10px] border border-line bg-surface px-3 py-2.5 transition-colors hover:border-line-2 hover:bg-surface-2"
            >
              <EntityLink kind="agent" id={member.id} name={member.name} variant="avatar">
                <AgentMark agentId={member.id} name={member.name} size={34} />
              </EntityLink>
              <span className="min-w-0">
                <EntityLink kind="agent" id={member.id} name={member.name} className="block truncate text-body font-semibold text-ink">
                  <b className="block truncate font-semibold">{member.name}</b>
                </EntityLink>
                <span className="mt-0.5 flex flex-wrap gap-1">
                  {(targets.get(member.id) ?? []).map((label) => (
                    <small key={label} className="rounded-pill bg-surface-3 px-1.5 py-px text-[10.5px] text-ink-3">
                      {label}
                    </small>
                  ))}
                </span>
              </span>
            </div>
          ))}
          {hasAutomation ? (
            <div
              ref={register("automation")}
              className="flex items-center gap-2.5 rounded-[10px] border border-line bg-surface px-3 py-2.5"
            >
              <span className="grid h-[34px] w-[34px] flex-none place-items-center rounded-full bg-surface-3 text-brand-500">
                <Sparkles className="ic" aria-hidden="true" />
              </span>
              <span className="min-w-0">
                <b className="block truncate text-body font-semibold text-ink">{t("groups.flow.automation")}</b>
                <span className="mt-0.5 flex flex-wrap gap-1">
                  {(targets.get("automation") ?? []).map((label) => (
                    <small key={label} className="rounded-pill bg-surface-3 px-1.5 py-px text-[10.5px] text-ink-3">
                      {label}
                    </small>
                  ))}
                </span>
              </span>
            </div>
          ) : null}
          {targetMembers.length === 0 && !hasAutomation ? (
            <EmptyHint className="rounded-[10px] border border-dashed border-line-2 bg-surface py-4" title={t("groups.flow.noTargets")} />
          ) : null}
        </div>

        <div className="flex flex-col gap-3.5">
          <div
            ref={register("end")}
            className="flex items-center gap-2.5 rounded-[10px] border border-dashed border-line-2 bg-surface-3 px-3 py-2.5"
          >
            <span className="grid h-[34px] w-[34px] flex-none place-items-center rounded-full text-ink-3">
              <Flag className="ic" aria-hidden="true" />
            </span>
            <span className="min-w-0">
              <b className="block text-body font-semibold text-ink">{t("groups.flow.end")}</b>
              <span className="mt-0.5 flex flex-wrap gap-1">
                {(endLabels.length > 0 ? endLabels : [t("groups.flow.endHint")]).map((label) => (
                  <small key={label} className="rounded-pill bg-surface-3 px-1.5 py-px text-[10.5px] text-ink-3">
                    {label}
                  </small>
                ))}
              </span>
            </span>
          </div>
        </div>
      </div>
    </div>
  );
}
