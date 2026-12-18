import { useCallback, useMemo } from "react";

import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import type { Agent, Machine } from "@/lib/catalog";
import { isActiveRun, type Message, type ParticipantKind, type Run, type Topic, type WorkItem } from "@/lib/conversation";
import type { Member } from "@/lib/identity";
import type { PresenceEntry } from "@/lib/presence";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";

export interface UseTopicPaneViewModelParams {
  topic: Topic | null;
  messages: Message[];
  workItems: WorkItem[];
  runs: Run[];
  runHistoryRuns: Run[];
  rawPresence: Map<string, PresenceEntry>;
  agents: Agent[];
  members: Member[];
  machines: Machine[];
  currentUserId: string | null;
  searching: boolean;
  query: string;
}

/** Derives memoized directory, presence, work queues, deliveries, participants, and filtered messages for TopicConversationPane. */
export function useTopicPaneViewModel({
  topic,
  messages,
  workItems,
  runs,
  runHistoryRuns,
  rawPresence,
  agents,
  members,
  machines,
  currentUserId,
  searching,
  query,
}: UseTopicPaneViewModelParams) {
  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo<WorkProgress[]>(
    () => describeWorkItems(workItems, runs, agents, machines),
    [workItems, runs, agents, machines],
  );
  const presence = useMemo(() => applyWorkStates(rawPresence, workStates), [rawPresence, workStates]);
  const activeRuns = useMemo(() => runs.filter((run) => isActiveRun(run.state)), [runs]);

  const agentParticipants = useMemo(
    () => (topic ? topic.participants.filter((item) => item.kind === "agent") : []),
    [topic],
  );
  const userParticipants = useMemo(
    () => (topic ? topic.participants.filter((item) => item.kind === "user") : []),
    [topic],
  );

  const canConclude = useMemo(
    () => (topic && currentUserId ? topic.participants.some((p) => p.kind === "user" && p.id === currentUserId) : undefined),
    [topic, currentUserId],
  );

  const people = useMemo<Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }>>(() => {
    const list: Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }> = agents.map((agent) => ({
      kind: "agent" as const,
      id: agent.id,
      name: agent.name,
      avatar: agent.avatar,
    }));
    for (const member of members) {
      list.push({
        kind: "user",
        id: member.user_id,
        name: member.display_name || member.email || member.user_id.slice(0, 8),
        avatar: member.avatar,
      });
    }
    return list;
  }, [agents, members]);

  const filteredMessages = useMemo(() => {
    const term = query.trim().toLowerCase();
    if (!searching || !term) return messages;
    return messages.filter((message) => (message.body ?? "").toLowerCase().includes(term));
  }, [messages, searching, query]);

  const deliveries = useMemo(
    () => deriveMessageDeliveries(messages, workItems, runs, agents, machines, currentUserId),
    [messages, workItems, runs, agents, machines, currentUserId],
  );

  const canInterruptComposer = useCallback(
    (mentions: string[]) => interruptibleActiveRuns(topic, runs, agents, machines, mentions).length > 0,
    [topic, runs, agents, machines],
  );

  const latestRunByAgent = useMemo(() => {
    const map = new Map<string, string>();
    for (const run of runHistoryRuns) if (!map.has(run.agent_id)) map.set(run.agent_id, run.id);
    return map;
  }, [runHistoryRuns]);

  return {
    directory,
    workStates,
    presence,
    activeRuns,
    agentParticipants,
    userParticipants,
    canConclude,
    people,
    filteredMessages,
    deliveries,
    canInterruptComposer,
    latestRunByAgent,
  };
}
