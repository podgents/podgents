import { memo } from "react";
import { GitBranch, Square } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import type { Directory } from "@/components/topics/directory";
import { EntityLink } from "@/components/ui/entity-link";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { SubtopicSummary, Topic } from "@/lib/conversation";

type TopicParticipant = Topic["participants"][number];
import { useI18n } from "@/lib/i18n";
import { PRESENCE_RULES, type PresenceEntry } from "@/lib/presence";
import { projectColor } from "@/lib/projectColor";
import { useFormat } from "@/lib/useFormat";

export interface TopicCardPresenceRowProps {
  topic: Topic;
  embedded: boolean;
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  userParticipants: TopicParticipant[];
  agentParticipants: TopicParticipant[];
  visibleAgents: TopicParticipant[];
  foldedAgentCount: number;
  liveAgentId?: string;
  latestRunByAgent: Map<string, string>;
  hasCancelAll: boolean;
  cancellingAll: boolean;
  projectLabel?: string;
  progress?: { done: number; total: number };
  subtopics: readonly SubtopicSummary[];
  onCancelAll: () => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onOpenSubtopic: (topicId: string) => void;
  onMentionAgent: (agentName: string) => void;
}

/** Secondary metadata row inside TopicCard header: avatars, live presence, project chip, and timestamp. */
export const TopicCardPresenceRow = memo(function TopicCardPresenceRow({
  topic,
  embedded,
  directory,
  presence,
  userParticipants,
  agentParticipants,
  visibleAgents,
  foldedAgentCount,
  liveAgentId,
  latestRunByAgent,
  hasCancelAll,
  cancellingAll,
  projectLabel,
  progress,
  subtopics,
  onCancelAll,
  onOpenRun,
  onOpenSubtopic,
  onMentionAgent,
}: TopicCardPresenceRowProps) {
  const { t } = useI18n();
  const format = useFormat();

  return (
    <div className="tc-head-meta">
      <div className="tc-presence">
        {userParticipants.length > 0 ? (
          <div className="tc-avatar-stack">
            {userParticipants.slice(0, 2).map((participant) => {
              const entry = directory.get("user", participant.id);
              return (
                <UserAvatar
                  key={participant.id}
                  name={entry.name}
                  avatar={entry.avatar}
                  size={19}
                  className="tc-stack-item"
                />
              );
            })}
          </div>
        ) : null}
        {userParticipants.length > 0 && agentParticipants.length > 0 ? (
          <span className="tc-meta-sep" aria-hidden="true" />
        ) : null}
        {visibleAgents.map((participant) => {
          const entry = presence.get(participant.id);
          const state = entry?.state ?? "idle";
          const agentEntry = directory.get("agent", participant.id);
          const agentName = agentEntry.name;
          const runId = latestRunByAgent.get(participant.id);
          const isLeadLive = participant.id === liveAgentId;
          const rule = PRESENCE_RULES[state];

          if (isLeadLive) {
            const content = (
              <>
                <AgentAvatar
                  who={agentWho(participant.id)}
                  avatar={agentEntry.avatar}
                  directModelTool={agentEntry.directModelTool}
                  size={18}
                  state={state}
                  name={agentName}
                  showRing={false}
                />
                <span className="tc-live-agent-name">{agentName}</span>
                <span className="tc-live-agent-state">{t(rule.labelKey)}</span>
              </>
            );
            return runId ? (
              <button
                key={participant.id}
                type="button"
                className={cn("tc-live-agent is-link", `is-${state}`)}
                title={`${agentName} · ${t(rule.labelKey)} · ${t("chat.run.open")}`}
                aria-label={`${agentName} · ${t("chat.run.open")}`}
                onClick={() => onOpenRun(topic.id, runId)}
              >
                {content}
              </button>
            ) : agentEntry.isDirectModel ? (
              <span
                key={participant.id}
                title={`${agentName} · ${t(rule.labelKey)}`}
                className={cn("tc-live-agent", `is-${state}`)}
              >
                {content}
              </span>
            ) : (
              <EntityLink
                key={participant.id}
                kind="agent"
                id={participant.id}
                name={agentName}
                title={`${agentName} · ${t(rule.labelKey)}`}
                variant="plain"
                className={cn("tc-live-agent is-link", `is-${state}`)}
              >
                {content}
              </EntityLink>
            );
          }

          const avatar = (
            <AgentAvatar
              who={agentWho(participant.id)}
              avatar={agentEntry.avatar}
              directModelTool={agentEntry.directModelTool}
              size={20}
              state={state}
              name={agentName}
              showRing={false}
            />
          );
          return runId ? (
            <button
              key={participant.id}
              type="button"
              className="tc-agent-dot-btn"
              title={`${agentName} · ${t("chat.run.open")}`}
              aria-label={`${agentName} · ${t("chat.run.open")}`}
              onClick={() => onOpenRun(topic.id, runId)}
            >
              {avatar}
            </button>
          ) : (
            <button
              key={participant.id}
              type="button"
              className="tc-agent-dot-btn"
              title={t("topics.cards.mentionAgent", { name: agentName })}
              aria-label={t("topics.cards.mentionAgent", { name: agentName })}
              onClick={() => onMentionAgent(agentName)}
            >
              {avatar}
            </button>
          );
        })}
        {foldedAgentCount > 0 ? <span className="tc-more-count">+{foldedAgentCount}</span> : null}
        {hasCancelAll ? (
          <button
            type="button"
            className="tc-stop-inline"
            disabled={cancellingAll}
            title={t("chat.cancelAll")}
            aria-label={t("chat.cancelAll")}
            onClick={onCancelAll}
          >
            {cancellingAll ? (
              <MosaicSpinner size={11} />
            ) : (
              <Square className="size-2 fill-current" strokeWidth={0} aria-hidden="true" />
            )}
          </button>
        ) : null}
      </div>

      <div className="tc-meta-chips">
        {projectLabel && topic.project_id ? (
          <EntityLink
            kind="project"
            id={topic.project_id}
            name={projectLabel}
            variant="plain"
            className="tc-meta-project hover:border-brand-400/50 hover:text-ink"
          >
            <span
              className="tc-chip-dot"
              style={{ background: projectColor(topic.project_id) }}
              aria-hidden="true"
            />
            <span className="truncate max-w-[88px]">{projectLabel}</span>
          </EntityLink>
        ) : null}

        {embedded && progress && progress.total > 0 ? (
          <Popover>
            <PopoverTrigger asChild>
              <button
                type="button"
                className="tc-meta-sub"
                title={t("detail.subtopicsProgress", { done: progress.done, total: progress.total })}
              >
                <GitBranch className="h-3 w-3 text-ink-4" aria-hidden="true" />
                <span className="mono">{progress.done}/{progress.total}</span>
              </button>
            </PopoverTrigger>
            <PopoverContent align="end" className="w-[240px] p-2">
              <div className="mb-1.5 flex items-center justify-between px-1 text-tiny text-ink-3">
                <span>{t("detail.subtopics")}</span>
                <span className="mono">{progress.done}/{progress.total}</span>
              </div>
              <div className="flex flex-col gap-1">
                {subtopics.map((sub) => (
                  <button
                    key={sub.id}
                    type="button"
                    onClick={() => onOpenSubtopic(sub.id)}
                    className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-mini text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                  >
                    <TopicStatusIcon status={sub.status} />
                    <span className="min-w-0 flex-1 truncate">{sub.title}</span>
                  </button>
                ))}
              </div>
            </PopoverContent>
          </Popover>
        ) : null}

        <time className="tc-time" dateTime={topic.updated_at} title={format.dateTime(topic.updated_at)}>
          {format.relative(topic.updated_at)}
        </time>
      </div>
    </div>
  );
});
