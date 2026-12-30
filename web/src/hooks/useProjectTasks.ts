import { useEffect, useMemo, useRef, type Dispatch, type SetStateAction } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import { listProjectTasks, type ProjectTask } from "@/lib/projects";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

const RUN_EVENTS = new Set([
  "run.started",
  "run.leased",
  "run.succeeded",
  "run.failed",
  "run.cancelled",
  "run.no_reply",
  "run.result_unknown",
]);

export interface ProjectEventStreamLike {
  events: readonly EventEnvelope[];
  cursor: number;
}

/**
 * Loads project tasks and keeps them live-synchronized on project.task.updated,
 * project.updated, and execution topic run lifecycle events.
 */
export function useProjectTasks(
  config: ClientConfig,
  projectId: string,
  options?: { enabled?: boolean; stream?: ProjectEventStreamLike },
): {
  tasks: ProjectTask[];
  loading: boolean;
  failure: ReturnType<typeof useScopedFetch<ProjectTask[]>>["failure"];
  reload: () => void;
  setTasks: Dispatch<SetStateAction<ProjectTask[] | null>>;
} {
  const enabled = Boolean(projectId) && isCatalogReady(config) && (options?.enabled ?? true);
  const ws = config.workspaceId ?? "";
  const resource = useScopedFetch<ProjectTask[]>(
    catalogKey(config, `project-tasks:${projectId}`),
    enabled,
    (sig) => listProjectTasks(config, ws, projectId, undefined, sig),
  );

  const tasks = resource.data ?? [];
  const topicIds = useMemo(() => new Set(tasks.map((t) => t.topic_id).filter(Boolean) as string[]), [tasks]);
  const seenCursorRef = useRef(0);
  const stream = options?.stream;

  useEffect(() => {
    seenCursorRef.current = 0;
  }, [projectId]);

  useEffect(() => {
    if (!enabled || !stream || stream.cursor <= seenCursorRef.current) return;
    const prev = seenCursorRef.current;
    seenCursorRef.current = stream.cursor;
    const relevant = stream.events.some((ev) => {
      if (ev.sequence <= prev) return false;
      if ((ev.type === "project.task.updated" || ev.type === "project.updated") && ev.subject?.project_id === projectId) {
        return true;
      }
      if (RUN_EVENTS.has(ev.type) && ev.subject?.topic_id && topicIds.has(ev.subject.topic_id)) {
        return true;
      }
      return false;
    });
    if (!relevant) return;
    const timer = window.setTimeout(() => resource.reload(), 250);
    return () => window.clearTimeout(timer);
  }, [enabled, projectId, resource.reload, stream?.cursor, stream?.events, topicIds]);

  return {
    tasks,
    loading: resource.loading,
    failure: resource.failure,
    reload: resource.reload,
    setTasks: resource.setData,
  };
}
