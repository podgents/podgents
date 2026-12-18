import { Crown } from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { EntityLink } from "@/components/ui/entity-link";
import type { Topic, TopicOwner, TopicStatus } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

export const TOPIC_STATUSES: { status: TopicStatus; color: string }[] = [
  { status: "todo", color: "var(--ink-4)" },
  { status: "in_progress", color: "var(--terra)" },
  { status: "awaiting_feedback", color: "var(--amber)" },
  { status: "done", color: "var(--ok)" },
  { status: "cancelled", color: "var(--ink-4)" },
];

export interface RunningAgent {
  id: string;
  name: string;
  avatar?: string;
}

/** Resolves deduplicated running agent descriptors from topic participant metadata. */
export function runningAgentsOf(topic: Topic, fallback: string): RunningAgent[] {
  const names = new Map<string, string>();
  const avatars = new Map<string, string>();
  for (const participant of topic.participants) {
    if (participant.kind !== "agent") continue;
    if (participant.name) names.set(participant.id, participant.name);
    if (participant.avatar) avatars.set(participant.id, participant.avatar);
  }
  if (topic.owner.kind === "agent") {
    if (topic.owner.name) names.set(topic.owner.id, topic.owner.name);
    if (topic.owner.avatar) avatars.set(topic.owner.id, topic.owner.avatar);
  }
  return Array.from(new Set(topic.running_agents ?? [])).map((id) => ({
    id,
    name: names.get(id) ?? fallback,
    avatar: avatars.get(id),
  }));
}

function joinNames(names: string[], locale: string): string {
  if (names.length <= 1) return names[0] ?? "";
  return names.join(locale === "zh-CN" ? "、" : ", ");
}

/** Compact topic owner avatar with a crown badge. */
export function OwnerMark({ owner, compact = false }: { owner: TopicOwner; compact?: boolean }) {
  const { t } = useI18n();
  const session = useSession();
  const name =
    owner.kind === "user" && owner.id === session.user?.id
      ? session.user?.display_name ?? owner.name ?? "—"
      : owner.name ?? (owner.kind === "agent" ? t("nav.agents") : "—");
  const size = compact ? 20 : 22;
  const current = owner.kind === "user" && owner.id === session.user?.id;
  const label = t("console.topics.owner", { name });

  if (owner.kind === "agent") {
    return (
      <EntityLink
        kind="agent"
        id={owner.id}
        name={name}
        title={label}
        variant="avatar"
        className="relative inline-flex flex-none"
      >
        <AgentMark agentId={owner.id} name={name} avatar={owner.avatar} size={size} />
        <span className="absolute -bottom-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-surface">
          <Crown className="h-2 w-2 text-amber" aria-hidden="true" />
        </span>
      </EntityLink>
    );
  }

  return (
    <span role="img" aria-label={label} title={label} className="relative inline-flex flex-none">
      <UserAvatar
        name={name}
        avatar={current ? session.user?.avatar : undefined}
        color={current ? session.user?.avatar_color : undefined}
        size={size}
      />
      <span className="absolute -bottom-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-surface">
        <Crown className="h-2 w-2 text-amber" aria-hidden="true" />
      </span>
    </span>
  );
}

/** Stacked avatars representing currently running agents on a topic. */
export function RunningMarks({ agents, compact = false }: { agents: RunningAgent[]; compact?: boolean }) {
  const { t, locale } = useI18n();
  const names = agents.map((agent) => agent.name).filter(Boolean);
  const label = joinNames(names, locale);
  const title = t("console.topics.runningAgents", { names: label || t("console.topics.running") });

  return (
    <span title={title} className="pointer-events-auto relative z-20 inline-flex flex-none items-center">
      <AgentAvatarStack interactive agents={agents.map((agent) => ({ ...agent, running: true }))} size={compact ? 20 : 22} />
    </span>
  );
}
