import type { Topic } from "./conversation";

/** A subtopic is dormant until its explicit start, and never while it is terminal. */
export function isDormantSubtopic(topic: Topic | null): boolean {
  return Boolean(
    topic?.parent_topic_id &&
      !topic.started_at &&
      topic.status !== "done" &&
      topic.status !== "cancelled",
  );
}

/** The creator, owner, or an active child participant may start a non-terminal subtopic. */
export function canStartSubtopic(topic: Topic | null, userId: string | null): boolean {
  if (!topic || !userId || !topic.parent_topic_id) return false;
  if (topic.status === "done" || topic.status === "cancelled") return false;
  if (topic.creator?.kind === "user" && topic.creator.id === userId) return true;
  if (topic.owner.kind === "user" && topic.owner.id === userId) return true;
  return topic.participants.some((participant) => participant.kind === "user" && participant.id === userId);
}
