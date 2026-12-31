import { useCallback, useEffect, useMemo, useRef, type Dispatch, type SetStateAction } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import { listProjectTasks, type ProjectTask } from "@/lib/projects";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

const RUN_EVENTS = new Set([
  "run.queued",
  "run.started",
  "run.leased",
  "run.waiting",
  "run.succeeded",
  "run.failed",
  "run.cancelled",
  "run.no_reply",
  "run.result_unknown",
]);

export interface ProjectEventStreamLike {
  events: readonly EventEnvelope[];
  cursor: number;
  resetCount?: number;
}

/**
 * Loads project tasks and keeps them live-synchronized on project.task.updated,
 * project.updated, execution topic run lifecycle events, and SSE reconnect resets.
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
    { silentReload: true },
  );

  const tasks = resource.data ?? [];
  const topicIds = useMemo(() => new Set(tasks.map((t) => t.topic_id).filter(Boolean) as string[]), [tasks]);
  const topicIdsRef = useRef(topicIds);
  topicIdsRef.current = topicIds;
  const stream = options?.stream;
  const seenCursorRef = useRef(stream?.cursor ?? 0);
  const seenResetRef = useRef(stream?.resetCount ?? 0);
  const reloadTimerRef = useRef<number | null>(null);

  const clearReloadTimer = useCallback(() => {
    if (reloadTimerRef.current !== null) {
      window.clearTimeout(reloadTimerRef.current);
      reloadTimerRef.current = null;
    }
  }, []);

  const scheduleReload = useCallback(() => {
    clearReloadTimer();
    reloadTimerRef.current = window.setTimeout(() => {
      reloadTimerRef.current = null;
      resource.reload();
    }, 200);
  }, [clearReloadTimer, resource.reload]);

  useEffect(() => {
    seenCursorRef.current = stream?.cursor ?? 0;
    seenResetRef.current = stream?.resetCount ?? 0;
    clearReloadTimer();
    return clearReloadTimer;
  }, [clearReloadTimer, enabled, projectId]);

  useEffect(() => {
    if (!enabled || !stream) return;
    if (typeof stream.resetCount === "number" && stream.resetCount > seenResetRef.current) {
      seenResetRef.current = stream.resetCount;
      seenCursorRef.current = stream.cursor;
      scheduleReload();
      return;
    }
    if (stream.cursor <= seenCursorRef.current) return;
    const prev = seenCursorRef.current;
    seenCursorRef.current = stream.cursor;
    const relevant = stream.events.some((ev) => {
      if (ev.sequence <= prev) return false;
      if ((ev.type === "project.task.updated" || ev.type === "project.updated") && ev.subject?.project_id === projectId) {
        return true;
      }
      if (RUN_EVENTS.has(ev.type) && ev.subject?.topic_id && topicIdsRef.current.has(ev.subject.topic_id)) {
        return true;
      }
      return false;
    });
    if (!relevant) return;
    scheduleReload();
  }, [enabled, projectId, scheduleReload, stream?.cursor, stream?.events, stream?.resetCount]);

  return {
    tasks,
    loading: resource.loading,
    failure: resource.failure,
    reload: resource.reload,
    setTasks: resource.setData,
  };
}
