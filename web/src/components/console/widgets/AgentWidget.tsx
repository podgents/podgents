import { ArchiveRestore, Bot, Copy, Lock, MessageSquarePlus, SlidersHorizontal } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { agentRuntimeLabel } from "@/components/agents/runtime";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { ModuleCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { botStateTone } from "@/lib/bot";
import { agentUsable, type Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import type { Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { StatsBreakdownRow } from "@/lib/stats";

/**
 * Shared tactile topic-launch button for an agent card or widget.
 */
export function AgentChatTrigger({
  agentName,
  compact = false,
  onStartTopic,
}: {
  agentName: string;
  compact?: boolean;
  onStartTopic: () => void;
}) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className={cn(
        "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "size-7" : "h-7 px-2.5 text-micro",
      )}
      aria-label={t("console.agent.startTopic", { name: agentName })}
      title={t("console.agent.startTopic", { name: agentName })}
      onClick={(event) => {
        event.stopPropagation();
        onStartTopic();
      }}
    >
      <MessageSquarePlus className="h-3.5 w-3.5" aria-hidden="true" />
      {compact ? null : <span>{t("console.action.chat")}</span>}
    </button>
  );
}

/**
 * Clickable pulsing topic chips for an agent that is currently executing work.
 */
export function AgentRunningTopicPills({ topics, limit = 2 }: { topics: Topic[]; limit?: number }) {
  if (topics.length === 0) return null;
  return (
    <div className="pointer-events-auto relative z-20 flex flex-wrap gap-1.5">
      {topics.slice(0, limit).map((topic) => (
        <a
          key={topic.id}
          href={`#/topics/${topic.id}`}
          className="inline-flex max-w-full items-center gap-1.5 rounded-pill bg-terra-100 px-2 py-0.5 text-micro text-ink transition-colors duration-150 hover:bg-terra-200"
        >
          <span className="size-1.5 flex-none rounded-full bg-run animate-pulse-dot" />
          <span className="truncate">{topic.title}</span>
        </a>
      ))}
    </div>
  );
}

/**
 * Canonical unified Agent card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Agents module list page (Card and List modes).
 */
export function AgentCard({
  agent,
  creator,
  machineName,
  machineState,
  week,
  runningTopics = [],
  restoring = false,
  duplicating = false,
  canRestore = false,
  embedded = false,
  wide = false,
  onRestore,
  onDuplicate,
  onStartTopic,
}: {
  agent: Agent;
  creator?: string;
  machineName?: string;
  machineState?: string;
  week?: StatsBreakdownRow;
  runningTopics?: Topic[];
  restoring?: boolean;
  duplicating?: boolean;
  canRestore?: boolean;
  embedded?: boolean;
  wide?: boolean;
  onRestore?: () => void;
  onDuplicate?: () => void;
  onStartTopic: () => void;
}) {
  const { t } = useI18n();
  const archived = Boolean(agent.archived_at);
  const botSummary = !archived && agent.bot?.enabled ? agent.bot : null;
  const activeIntegrations = !archived ? (agent.integrations ?? []).filter((item) => item.enabled) : [];
  const runtimeState = machineState ?? agent.runtime?.machine_state;
  const runtimeLabel = agentRuntimeLabel(agent, machineName, t);
  const inFlight = (week?.in_flight ?? 0) || runningTopics.length;
  const running = inFlight > 0 || botSummary?.state === "working";
  const showRunning = running && !archived && !botSummary;
  const hasBlockers = (agent.runtime?.blockers?.length ?? 0) > 0;
  const statusTone = botSummary
    ? botStateTone(botSummary.state)
    : running
      ? "run"
      : !agent.enabled
        ? "off"
        : hasBlockers
          ? "warn"
          : runtimeState === "offline"
            ? "off"
            : "ok";
  const botStateLabel = botSummary ? t(`bot.state.${botSummary.state}`) : undefined;

  const usable = agentUsable(agent);

  return (
    <ModuleCard
      href={botSummary && usable ? `#/agents/${agent.id}/bot` : `#/agents/${agent.id}`}
      label={agent.name}
      overlay
      embedded={embedded}
      actions={
        !archived && ((botSummary && usable) || onDuplicate) ? (
          <>
            {botSummary && usable ? (
              <a
                href={`#/agents/${agent.id}`}
                aria-label={t("bot.openAgentDetail")}
                title={t("bot.openAgentDetail")}
                onClick={(event) => event.stopPropagation()}
                className="console-icon-pill pointer-events-auto relative z-20 inline-grid size-7 place-items-center rounded-full text-ink-3 transition-colors hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
              </a>
            ) : null}
            {onDuplicate ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full"
                aria-label={t("common.duplicate")}
                title={t("common.duplicate")}
                onClick={onDuplicate}
                disabled={duplicating}
              >
                <Copy className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
          </>
        ) : undefined
      }
      media={
        <EntityAvatar
          value={agent.avatar}
          name={agent.name}
          size={42}
          fallback={
            <AgentMark
              agentId={agent.id}
              name={agent.name}
              size={42}
              expression={running ? "working" : agent.enabled ? "idle" : "sleepy"}
            />
          }
        />
      }
      title={agent.name}
      badges={
        <>
          <StatusDot tone={statusTone} title={botStateLabel} aria-label={botStateLabel} />
          {botSummary ? (
            <Pill tone="brand" size="sm" className="gap-1">
              <Bot className="h-2.5 w-2.5" aria-hidden="true" />
              {t("bot.badge")}
            </Pill>
          ) : null}
          {activeIntegrations.slice(0, 3).map((item) => (
            <span key={item.id} title={item.name} className="inline-flex">
              <ProviderMark provider={item.provider} size="sm" className="size-4 rounded-[4px]" />
            </span>
          ))}
          {!agent.public ? (
            <span title={t("agents.private")} aria-label={t("agents.private")} className="inline-flex text-ink-4">
              <Lock className="h-3 w-3" aria-hidden="true" />
            </span>
          ) : null}
          {archived ? (
            <Pill tone="neutral" size="sm">
              {t("agent.status.archived")}
            </Pill>
          ) : null}
        </>
      }
      subtitle={agent.description || (creator ? t("agents.card.creator", { name: creator }) : runtimeLabel)}
      meta={
        <>
          <RuntimeLogo tool={agent.tool} className="h-3.5 w-3.5 flex-none" />
          <span className="mono min-w-0 flex-1 truncate text-ink-3">{agent.model || t("agent.meta.defaultModel")}</span>
          {agent.runtime_kind !== "official" && agent.machine_id ? (
            <EntityLink
              kind="machine"
              id={agent.machine_id}
              name={runtimeLabel}
              variant="inline"
              className="ml-auto gap-1.5 text-ink-2"
              icon={<StatusDot tone={runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn"} />}
            />
          ) : (
            <span className="ml-auto inline-flex min-w-0 items-center gap-1.5">
              <StatusDot tone={runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn"} />
              <span className="truncate">{runtimeLabel}</span>
            </span>
          )}
          {agent.runtime_pool && agent.runtime_pool.slots.length > 1 ? (
            <span className="rounded-pill bg-surface px-1.5 py-0.5 text-[11px] text-ink-3">
              {t("agent.pool.backupBadge", { count: agent.runtime_pool.slots.length - 1 })}
            </span>
          ) : null}
        </>
      }
      footer={
        botSummary ? (
          <BotStateBadge state={botSummary.state} nextWakeAt={botSummary.next_wake_at} compact />
        ) : showRunning ? (
          <span className="inline-flex flex-none items-center gap-1.5 rounded-pill bg-terra-100 px-2 py-0.5 text-micro font-medium tabular-nums text-terra-600">
            <span className="size-1.5 rounded-full bg-run animate-pulse-dot" />
            {t("agents.card.running", { count: inFlight })}
          </span>
        ) : undefined
      }
      footerActions={
        archived ? (
          canRestore && onRestore ? (
            <button
              type="button"
              onClick={onRestore}
              disabled={restoring}
              className="console-action-pill inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-60"
            >
              <ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" />
              {t("agent.action.restore")}
            </button>
          ) : undefined
        ) : botSummary && agentUsable(agent) ? (
          <a
            href={`#/agents/${agent.id}/bot`}
            onClick={(event) => event.stopPropagation()}
            className="console-action-pill pointer-events-auto relative z-20 inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium focus-visible:outline-none focus-visible:shadow-ring"
          >
            <Bot className="h-3.5 w-3.5" aria-hidden="true" />
            <span>{t("bot.openWorkbench")}</span>
          </a>
        ) : agentUsable(agent) ? (
          <AgentChatTrigger agentName={agent.name} onStartTopic={onStartTopic} />
        ) : undefined
      }
    >
      {runningTopics.length > 0 ? <AgentRunningTopicPills topics={runningTopics} limit={wide ? 3 : 2} /> : null}
    </ModuleCard>
  );
}

/**
 * Single-agent desktop widget across 1x1, 2x1, 2x2, 3x2 and 4x2 proportions.
 * Combines Gent identity, live running state and one-click topic launch.
 */
export function AgentWidget({ agent, size }: { agent: Agent; size: WidgetSize }) {
  const { t } = useI18n();
  const { machinesById, agentRunsById, runningTopicsByAgentId, openNewTopic } = useConsoleData();
  const runningTopics = runningTopicsByAgentId.get(agent.id) ?? [];
  const isRunning = runningTopics.length > 0;
  const runStats = agentRunsById.get(agent.id);
  const machine = machinesById.get(agent.machine_id);
  const hostLabel = agentRuntimeLabel(agent, machine?.name, t);
  const statusTone = isRunning ? "run" : !agent.enabled ? "off" : agent.runtime?.blockers?.length ? "warn" : "ok";
  // An unusable agent cannot be added to a topic, so its card offers no launch action.
  const canStartTopic = agentUsable(agent);

  const avatar = (px: number) => (
    <EntityAvatar
      value={agent.avatar}
      name={agent.name}
      size={px}
      fallback={<AgentMark agentId={agent.id} name={agent.name} size={px} expression={isRunning ? "working" : "idle"} />}
    />
  );

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/agents/${agent.id}`}
          aria-label={t("console.agent.open", { name: agent.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-start justify-between">
          {avatar(40)}
          <div className="flex items-center gap-1">
            <RuntimeLogo tool={agent.tool} className="h-3.5 w-3.5 opacity-80" />
            <StatusDot tone={statusTone} />
          </div>
        </div>
        <div className="pointer-events-none relative z-10 min-w-0">
          <b className="block truncate text-tiny font-semibold text-ink">{agent.name}</b>
          {agent.model ? <span className="block truncate font-mono text-[10px] text-ink-4">{agent.model}</span> : null}
        </div>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/agents/${agent.id}`}
          aria-label={t("console.agent.open", { name: agent.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="pointer-events-none relative z-10">{avatar(38)}</span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-1.5">
            <b className="min-w-0 truncate text-body font-semibold text-ink">{agent.name}</b>
            <StatusDot tone={statusTone} />
          </div>
          <div className="mt-0.5 flex min-w-0 items-center gap-1 text-micro text-ink-3">
            <RuntimeLogo tool={agent.tool} className="h-3 w-3 flex-none" />
            <span className="truncate">{agent.model || hostLabel}</span>
          </div>
        </div>
        {canStartTopic ? (
          <AgentChatTrigger
            agentName={agent.name}
            compact
            onStartTopic={() => openNewTopic({ agentId: agent.id })}
          />
        ) : null}
      </div>
    );
  }

  return (
    <AgentCard
      agent={agent}
      machineName={machine?.name}
      machineState={machine?.daemon_state}
      week={runStats}
      runningTopics={runningTopics}
      embedded
      wide={size === "3x2" || size === "4x2"}
      onStartTopic={() => openNewTopic({ agentId: agent.id })}
    />
  );
}
