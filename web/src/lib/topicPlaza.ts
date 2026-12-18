import type { Topic, TopicStatus } from "@/lib/conversation";

export const PLAZA_PRIMARY_LANES: readonly TopicStatus[] = ["todo", "in_progress", "awaiting_feedback", "done"];
export const PLAZA_ALL_LANES: readonly TopicStatus[] = ["todo", "in_progress", "awaiting_feedback", "done", "cancelled"];
export type PlazaScope = "public" | "mine" | "all";
export interface PlazaFilterState { scope: PlazaScope; query: string; projectId: string | null; runningOnly: boolean }
export const DEFAULT_PLAZA_FILTERS: PlazaFilterState = { scope: "public", query: "", projectId: null, runningOnly: false };

export const isUserParticipant = (t: Topic, uid: string | null) =>
  Boolean(uid) && (t.created_by === uid || t.participants.some((p) => p.kind === "user" && p.id === uid));
export const canManagePlazaTopic = (t: Topic, uid: string | null, agents: readonly { id: string; created_by?: string }[]) =>
  Boolean(uid) && (t.participants.some((p) => p.kind === "user" && p.id === uid) || (t.owner.kind === "agent" && agents.some((a) => a.id === t.owner.id && a.created_by === uid)));

export function filterPlazaTopics(topics: readonly Topic[], f: PlazaFilterState, uid: string | null, projectName: (id: string) => string | undefined): Topic[] {
  const term = f.query.trim().toLowerCase();
  const has = (v?: string) => Boolean(v?.toLowerCase().includes(term));
  return topics.filter((t) =>
    !t.archived_at && (f.scope !== "public" || t.visibility === "public") && (f.scope !== "mine" || isUserParticipant(t, uid)) &&
    (!f.projectId || t.project_id === f.projectId) && (!f.runningOnly || Boolean(t.running_agents?.length)) &&
    (!term || has(t.title) || has(t.last_message?.excerpt) || has(t.owner.name) || t.participants.some((p) => has(p.name)) || Boolean(t.project_id && has(projectName(t.project_id)))),
  );
}

export function groupPlazaTopics(topics: readonly Topic[]): Record<TopicStatus, Topic[]> {
  const grouped: Record<TopicStatus, Topic[]> = { todo: [], in_progress: [], awaiting_feedback: [], done: [], cancelled: [] };
  for (const t of topics) grouped[t.status].push(t);
  const cmp = (a: Topic, b: Topic) => (Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at))) || (Number((b.running_agents?.length ?? 0) > 0) - Number((a.running_agents?.length ?? 0) > 0)) || (Date.parse(b.updated_at) - Date.parse(a.updated_at));
  for (const status of PLAZA_ALL_LANES) grouped[status].sort(cmp);
  return grouped;
}
