import { memo, type ReactNode } from "react";
import { ArrowRight, Boxes, ChevronRight, GripVertical, UserRound } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import {
  STEP_TONES,
  TokenizedText,
  type InternalFlowContext,
  type StepInteractionHandlers,
} from "@/components/automations/stepFlowHelpers";
import { EntityLink } from "@/components/ui/entity-link";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { WorkflowStep } from "@/lib/workflows";

/** Renders leaf flowchart cards for agent tasks, human gates, and handoffs. */
export const CardStepNode = memo(function CardStepNode({
  ctx,
  step,
  agent,
  fullBody,
  summary,
  index,
  isRoot,
  selected,
  expandable,
  expanded,
  isDragging,
  errorKey,
  ariaLabel,
  hoverToolbar,
  handlers,
}: {
  ctx: InternalFlowContext;
  step: WorkflowStep;
  agent?: Agent;
  fullBody: string;
  summary: string;
  index: number;
  isRoot: boolean;
  selected: boolean;
  expandable: boolean;
  expanded: boolean;
  isDragging: boolean;
  errorKey?: string;
  ariaLabel: string;
  hoverToolbar: ReactNode;
  handlers: StepInteractionHandlers;
}) {
  const { t } = useI18n();
  const Icon = STEP_TONES[step.kind].icon;
  const usesAgentAvatar =
    step.kind === "agent" && Boolean(agent) && (!ctx.groupScoped || step.target === "fixed");

  const iconTile =
    usesAgentAvatar && agent ? (
      <AgentMark agentId={agent.id} name={agent.name} size={24} showTitle={false} />
    ) : (
      <span
        className="grid size-6 flex-none place-items-center rounded-[6px] border border-line bg-surface-2 text-ink-2"
        aria-hidden="true"
      >
        <Icon className="h-3.5 w-3.5" strokeWidth={1.8} />
      </span>
    );

  const renderCardBody = () => {
    if (step.kind === "human_gate") {
      return (
        <div className="min-w-0 flex-1">
          <b className="block text-body font-semibold text-ink">{t("automation.step.human_gate")}</b>
          <p className="m-0 mt-0.5 line-clamp-2 break-words text-small text-ink-2">
            {step.gate?.title || t("automation.gate.question")}
          </p>
        </div>
      );
    }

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
                  <span className="flex-none rounded-[5px] border border-line bg-surface-2 px-1.5 py-px text-micro text-ink-3">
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
                "m-0 mt-0.5 line-clamp-2 text-small leading-[1.48]",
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
            <span className="flex-none rounded-[5px] border border-line bg-surface-2 px-1.5 py-px text-micro text-ink-3">
              {step.outcome.trim()}
            </span>
          ) : null}
        </div>
        {!expanded && summary ? (
          <p className="m-0 mt-0.5 line-clamp-2 text-small leading-[1.48] text-ink-2">{summary}</p>
        ) : null}
      </div>
    );
  };

  return (
    <div
      data-step-id={step.id}
      draggable={!ctx.readOnly}
      onDragStart={!ctx.readOnly ? handlers.handleDragStart : undefined}
      onDragOver={!ctx.readOnly ? handlers.handleDragOver : undefined}
      onDrop={!ctx.readOnly ? handlers.handleDrop : undefined}
      data-interactive={!ctx.readOnly || expandable ? "true" : undefined}
      data-selected={selected ? "true" : undefined}
      data-error={errorKey ? "true" : undefined}
      className={cn(
        "flow-node-card group/node relative w-full min-w-0 rounded-[8px] px-3 py-2",
        isRoot ? "max-w-[460px]" : "max-w-full",
        isDragging && "opacity-40",
      )}
    >
      {!ctx.readOnly ? (
        <span
          className="pointer-events-none absolute left-1 top-1/2 hidden -translate-y-1/2 text-ink-4 opacity-0 transition-opacity duration-150 group-hover/node:opacity-100 desk:block"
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
          className="absolute inset-0 rounded-[8px] focus-visible:outline-none focus-visible:shadow-ring"
        />
      ) : null}

      {!ctx.readOnly ? (
        <button
          type="button"
          aria-current={selected ? "true" : undefined}
          aria-label={ariaLabel}
          onClick={() => ctx.onSelect?.(step.id)}
          onKeyDown={handlers.handleKeyDown}
          className="absolute inset-0 rounded-[8px] focus-visible:outline-none focus-visible:shadow-ring"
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
        <div className="relative z-10 mt-2 border-t border-line-soft pt-2">
          <pre className="m-0 whitespace-pre-wrap break-words rounded-[6px] border border-line-soft bg-surface-2 px-2.5 py-2 font-sans text-small leading-[1.6] text-ink-2">
            <TokenizedText text={fullBody.trim()} />
          </pre>
        </div>
      ) : null}
    </div>
  );
});
