import type { Topic, TopicStatus } from "@/lib/conversation";

/** Primary Kanban columns rendered side-by-side on the Topic Plaza board. */
export const PLAZA_PRIMARY_LANES: readonly TopicStatus[] = [
  "todo",
  "in_progress",
  "awaiting_feedback",
  "done",
];

/** All topic workflow statuses in canonical order. */
export const PLAZA_ALL_LANES: readonly TopicStatus[] = [
  "todo",
  "in_progress",
  "awaiting_feedback",
  "done",
  "cancelled",
];

/** Scope filter for the Topic Plaza board. */
export type PlazaScope = "public" | "mine" | "all";

export interface PlazaFilterState {
  scope: PlazaScope;
  query: string;
  projectId: string | null;
  runningOnly: boolean;
}

export const DEFAULT_PLAZA_FILTERS: PlazaFilterState = {
  scope: "public",
  query: "",
  projectId: null,
  runningOnly: false,
};

/** Reports whether the given user created or participates in the topic. */
export function isUserParticipant(topic: Topic, userId: string | null): boolean {
  if (!userId) return false;
  if (topic.created_by === userId) return true;
  return topic.participants.some((item) => item.kind === "user" && item.id === userId);
}

/** Reports whether the current user can mutate topic status and metadata. */
export function canManagePlazaTopic(
  topic: Topic,
  userId: string | null,
  agents: readonly { id: string; created_by?: string }[],
): boolean {
  if (!userId) return false;
  if (topic.participants.some((item) => item.kind === "user" && item.id === userId)) {
    return true;
  }
  if (topic.owner.kind !== "agent") return false;
  return agents.some((agent) => agent.id === topic.owner.id && agent.created_by === userId);
}

/** Filters active topics for the Topic Plaza board across scope, search, project, and execution state. */
export function filterPlazaTopics(
  topics: readonly Topic[],
  filters: PlazaFilterState,
  userId: string | null,
  projectName: (id: string) => string | undefined,
): Topic[] {
  const term = filters.query.trim().toLowerCase();
  return topics.filter((topic) => {
    if (topic.archived_at) return false;
    if (filters.scope === "public" && topic.visibility !== "public") return false;
    if (filters.scope === "mine" && !isUserParticipant(topic, userId)) return false;
    if (filters.projectId && topic.project_id !== filters.projectId) return false;
    if (filters.runningOnly && (topic.running_agents?.length ?? 0) === 0) return false;
    if (!term) return true;
    if (topic.title.toLowerCase().includes(term)) return true;
    if (topic.last_message?.excerpt?.toLowerCase().includes(term)) return true;
    if (topic.participants.some((item) => item.name?.toLowerCase().includes(term))) return true;
    if (topic.owner.name?.toLowerCase().includes(term)) return true;
    if (topic.project_id) {
      const name = projectName(topic.project_id);
      if (name?.toLowerCase().includes(term)) return true;
    }
    return false;
  });
}

/** Sorts topics within a Kanban column: pinned first, then running agents, then latest activity. */
function comparePlazaTopic(a: Topic, b: Topic): number {
  const pinnedDiff = Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at));
  if (pinnedDiff !== 0) return pinnedDiff;
  const runningDiff = Number((b.running_agents?.length ?? 0) > 0) - Number((a.running_agents?.length ?? 0) > 0);
  if (runningDiff !== 0) return runningDiff;
  return Date.parse(b.updated_at) - Date.parse(a.updated_at);
}

/** Groups filtered topics into Kanban lanes by status. */
export function groupPlazaTopics(topics: readonly Topic[]): Record<TopicStatus, Topic[]> {
  const grouped: Record<TopicStatus, Topic[]> = {
    todo: [],
    in_progress: [],
    awaiting_feedback: [],
    done: [],
    cancelled: [],
  };
  for (const topic of topics) {
    grouped[topic.status].push(topic);
  }
  for (const status of PLAZA_ALL_LANES) {
    grouped[status].sort(comparePlazaTopic);
  }
  return grouped;
}
