import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from "react";

import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { useConversation } from "@/hooks/useConversation";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import { isActiveRun, type Message, type Topic } from "@/lib/conversation";
import type { Member } from "@/lib/identity";
import type { PresenceState } from "@/lib/presence";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import { isTerminalTopicStatus, type GridRect, type TopicCardSize } from "@/lib/topicLayout";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

const CARD_AGENT_LIMIT = 4;
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);

export interface UseTopicCardViewModelParams {
  listTopic: Topic;
  index: number;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  projectName: (id: string) => string | undefined;
  embedded: boolean;
  rect?: GridRect;
  fallbackMessages?: Message[];
  slotRef: RefObject<HTMLDivElement | null>;
}

/** Hydrates conversation data on viewport intersection and derives memoized TopicCard view-model selectors. */
export function useTopicCardViewModel({
  listTopic,
  index,
  config,
  stream,
  currentUserId,
  agents,
  members,
  machines,
  projectName,
  embedded,
  rect,
  fallbackMessages,
  slotRef,
}: UseTopicCardViewModelParams) {
  const { isUnread, markRead } = useUnread();
  const [hydrated, setHydrated] = useState(
    () => index < 12 || typeof IntersectionObserver === "undefined",
  );
  const [freshPulse, setFreshPulse] = useState(false);
  const seenMsgIdRef = useRef<string | null>(null);
  const freshTimerRef = useRef<number | null>(null);
  const syncedVersionRef = useRef(0);

  useEffect(() => {
    if (hydrated) return;
    const node = slotRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setHydrated(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setHydrated(true);
          observer.disconnect();
        }
      },
      { rootMargin: "320px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [hydrated, slotRef]);

  const conversation = useConversation(config, hydrated ? listTopic.id : null, stream);
  const topic = conversation.topic ?? listTopic;
  const runHistory = useTopicRunHistory(config, hydrated ? topic.id : null, conversation.runs);

  useEffect(() => {
    return () => {
      if (freshTimerRef.current !== null) window.clearTimeout(freshTimerRef.current);
    };
  }, []);

  useEffect(() => {
    const latest = conversation.messages[conversation.messages.length - 1];
    if (!latest) return;
    if (seenMsgIdRef.current === null) {
      seenMsgIdRef.current = latest.id;
      return;
    }
    if (seenMsgIdRef.current === latest.id) return;
    seenMsgIdRef.current = latest.id;
    if (latest.author_kind === "user" && latest.author_id === currentUserId) return;
    setFreshPulse(true);
    if (freshTimerRef.current !== null) window.clearTimeout(freshTimerRef.current);
    freshTimerRef.current = window.setTimeout(() => setFreshPulse(false), 1500);
  }, [conversation.messages, currentUserId]);

  useEffect(() => {
    if (!hydrated) return;
    const loadedVersion = conversation.topic?.version ?? 0;
    if (listTopic.version > loadedVersion && listTopic.version > syncedVersionRef.current) {
      syncedVersionRef.current = listTopic.version;
      void conversation.actions.sync("delta");
    }
  }, [hydrated, listTopic.version, conversation.topic?.version, conversation.actions]);

  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo<WorkProgress[]>(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(() => applyWorkStates(conversation.presence, workStates), [conversation.presence, workStates]);
  const activeRuns = useMemo(
    () => conversation.runs.filter((run) => isActiveRun(run.state)),
    [conversation.runs],
  );
  const latestRunByAgent = useMemo(() => {
    const map = new Map<string, string>();
    for (const run of runHistory.runs) {
      if (!map.has(run.agent_id)) map.set(run.agent_id, run.id);
    }
    return map;
  }, [runHistory.runs]);

  const runningSet = useMemo(() => {
    const set = new Set([...(topic.running_agents ?? []), ...(listTopic.running_agents ?? [])]);
    for (const [id, entry] of presence.entries()) {
      if (entry.state === "thinking" || entry.state === "working") set.add(id);
    }
    return set;
  }, [topic.running_agents, listTopic.running_agents, presence]);

  const agentParticipants = useMemo(
    () => topic.participants.filter((item) => item.kind === "agent"),
    [topic.participants],
  );
  const userParticipants = useMemo(
    () => topic.participants.filter((item) => item.kind === "user"),
    [topic.participants],
  );
  const visibleAgents = useMemo(() => agentParticipants.slice(0, CARD_AGENT_LIMIT), [agentParticipants]);
  const liveAgentId = useMemo(
    () => visibleAgents.find((p) => LIVE_PRESENCE.has(presence.get(p.id)?.state ?? "idle"))?.id,
    [visibleAgents, presence],
  );
  const pendingApprovalCount = useMemo(
    () => conversation.operations.filter((op) => op.state === "requested").length,
    [conversation.operations],
  );
  const currentSize = useMemo<TopicCardSize | null>(
    () => (rect ? { colSpan: rect.colSpan, rowSpan: rect.rowSpan } : null),
    [rect?.colSpan, rect?.rowSpan],
  );
  const effectiveMessages = useMemo(
    () => (conversation.messages.length > 0 ? conversation.messages : (fallbackMessages ?? [])),
    [conversation.messages, fallbackMessages],
  );
  const deliveries = useMemo(
    () =>
      deriveMessageDeliveries(
        effectiveMessages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [effectiveMessages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );
  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, conversation.runs, agents, machines, mentions).length > 0,
    [topic, conversation.runs, agents, machines],
  );

  const unread = isUnread(topic.id, topic.watermark);
  const acknowledge = useCallback(() => {
    if (unread) markRead(topic.id, topic.watermark);
  }, [unread, markRead, topic.id, topic.watermark]);

  const isSubtopicCard = Boolean(topic.parent_topic_id);
  const progress = topic.subtopic_progress ?? listTopic.subtopic_progress;
  const subtopics = topic.subtopics.length > 0 ? topic.subtopics : listTopic.subtopics;
  const totalSubtopics = progress?.total ?? subtopics.length;
  const doneSubtopics = progress?.done ?? subtopics.filter((sub) => sub.status === "done").length;

  return {
    hydrated,
    freshPulse,
    conversation,
    topic,
    directory,
    workStates,
    presence,
    activeRuns,
    latestRunByAgent,
    isRunning: runningSet.size > 0 || activeRuns.length > 0,
    isTerminal: isTerminalTopicStatus(topic.status),
    isCompactRow: !embedded && rect?.rowSpan === 1,
    isSubtopicCard,
    dormantSubtopic: isDormantSubtopic(topic),
    canStartDormant: canStartSubtopic(topic, currentUserId),
    unread,
    pinned: Boolean(topic.pinned_at),
    archived: Boolean(topic.archived_at),
    agentParticipants,
    userParticipants,
    visibleAgents,
    foldedAgentCount: Math.max(0, agentParticipants.length - visibleAgents.length),
    liveAgentId,
    projectLabel: topic.project_id ? projectName(topic.project_id) : undefined,
    progress,
    subtopics,
    totalSubtopics,
    doneSubtopics,
    anySubtopicRunning: subtopics.some((sub) => (sub.running_agents?.length ?? 0) > 0),
    showDeck: !embedded && !isSubtopicCard && totalSubtopics > 0,
    pendingApprovalCount,
    currentSize,
    effectiveMessages,
    deliveries,
    canInterruptComposer,
    acknowledge,
    hasCancelAll:
      topic.mode === "free" &&
      topic.participants.some((item) => item.kind === "user" && item.id === currentUserId) &&
      (topic.pending_work > 0 || activeRuns.length > 0),
  };
}
