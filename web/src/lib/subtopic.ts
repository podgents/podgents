import type { Topic } from "./conversation";

export const isDormantSubtopic = (topic: Topic | null): boolean =>
  Boolean(topic?.parent_topic_id && !topic.started_at && topic.status !== "done" && topic.status !== "cancelled");

export function canStartSubtopic(topic: Topic | null, userId: string | null): boolean {
  if (!topic || !userId || !topic.parent_topic_id || topic.status === "done" || topic.status === "cancelled") return false;
  return (topic.creator?.kind === "user" && topic.creator.id === userId) ||
    (topic.owner.kind === "user" && topic.owner.id === userId) ||
    topic.participants.some((p) => p.kind === "user" && p.id === userId);
}
