import { agentWho } from "@/lib/agentIdentity";
import type { GentWho } from "@/components/gent/geometry";
import type { Member } from "@/lib/identity";
import type { Agent, AgentTool } from "@/lib/catalog";
import type { Topic, TopicParticipant } from "@/lib/conversation";

export interface DirectoryEntry {
  kind: "user" | "agent" | "system";
  id: string;
  name: string;
  /** Configured avatar value for humans and agents. */
  avatar?: string | null;
  /** Agent avatar (null for humans). */
  who: GentWho | null;
  /** Topic role: initiator / member; null for agents. */
  role: TopicParticipant["role"] | null;
  /** True when this agent has Bot mode enabled. */
  isBot?: boolean;
  /** True when this participant is a topic-scoped direct-model entity. */
  isDirectModel?: boolean;
  /** Execution tool for direct-model branding. */
  directModelTool?: AgentTool;
  agent?: Agent;
}

export interface Directory {
  get: (kind: "user" | "agent" | "system", id: string) => DirectoryEntry;
  /** Resolve a mention token (name or id) to an entry for the @ list and mention highlighting. */
  resolveMention: (token: string) => DirectoryEntry | null;
  participants: DirectoryEntry[];
}

function userName(member: Member | undefined, id: string): string {
  return member?.display_name || member?.email || id.slice(0, 8);
}

/**
 * Messages carry only author_kind / author_id: name and avatar are filled in from topic
 * participants, members, and the Agent directory, falling back to a stable short id
 * rather than inventing a nickname.
 */
export function buildDirectory(topic: Topic | null, members: Member[], agents: Agent[]): Directory {
  const memberById = new Map(members.map((item) => [item.user_id, item]));
  const agentById = new Map(agents.map((item) => [item.id, item]));
  const participants = new Map<string, DirectoryEntry>();

  for (const participant of topic?.participants ?? []) {
    const key = `${participant.kind}:${participant.id}`;
    if (participant.kind === "agent") {
      const agent = agentById.get(participant.id);
      const isDirectModel = Boolean(
        participant.is_direct_model || (topic?.direct_model && topic.direct_model.agent_id === participant.id),
      );
      participants.set(key, {
        kind: "agent",
        id: participant.id,
        name: participant.name || (isDirectModel ? topic?.direct_model?.label : undefined) || agent?.name || participant.id.slice(0, 8),
        avatar: participant.avatar || agent?.avatar || null,
        who: agentWho(participant.id),
        role: participant.role,
        isBot: Boolean(participant.is_bot || agent?.bot?.enabled),
        isDirectModel,
        directModelTool: isDirectModel ? topic?.direct_model?.tool : undefined,
        agent,
      });
    } else {
      participants.set(key, {
        kind: "user",
        id: participant.id,
        name: participant.name || userName(memberById.get(participant.id), participant.id),
        avatar: memberById.get(participant.id)?.avatar || participant.avatar || null,
        who: null,
        role: participant.role,
      });
    }
  }

  const get = (kind: "user" | "agent" | "system", id: string): DirectoryEntry => {
    if (kind === "system") return { kind, id, name: id, who: null, role: null };
    const key = `${kind}:${id}`;
    const known = participants.get(key);
    if (known) return known;
    if (kind === "agent") {
      const agent = agentById.get(id);
      const isDirectModel = Boolean(topic?.direct_model && topic.direct_model.agent_id === id);
      return {
        kind,
        id,
        name: (isDirectModel ? topic?.direct_model?.label : undefined) ?? agent?.name ?? id.slice(0, 8),
        avatar: agent?.avatar || null,
        who: agentWho(id),
        role: null,
        isBot: Boolean(agent?.bot?.enabled),
        isDirectModel,
        directModelTool: isDirectModel ? topic?.direct_model?.tool : undefined,
        agent,
      };
    }
    return { kind, id, name: userName(memberById.get(id), id), avatar: memberById.get(id)?.avatar ?? null, who: null, role: null };
  };

  const byName = new Map<string, DirectoryEntry>();
  for (const entry of participants.values()) byName.set(entry.name, entry);

  return {
    get,
    resolveMention: (token: string) => byName.get(token) ?? null,
    participants: [...participants.values()],
  };
}
