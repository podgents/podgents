import { useCallback, useEffect, useRef } from "react";
import type { ClientConfig } from "@/lib/api";
import { getProject, listProjects } from "@/lib/catalog";
import type { ProjectEventStreamLike } from "./useProjectTasks";
import { useWsResource } from "./useAsyncResource";

const PROJECT_DETAIL_EVENTS = new Set([
  "project.updated",
  "project.task.updated",
  "topic.created",
  "topic.updated",
]);

export function useProjectDetails(c: ClientConfig, projectId: string, stream?: ProjectEventStreamLike) {
  const s = useWsResource(
    c,
    `project:${projectId}`,
    async (ws, sig) => {
      const [project, all] = await Promise.all([getProject(c, ws, projectId, sig), listProjects(c, ws, sig)]);
      return { project, all };
    },
    Boolean(projectId),
  );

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
      s.reload();
    }, 250);
  }, [clearReloadTimer, s.reload]);

  useEffect(() => {
    seenCursorRef.current = stream?.cursor ?? 0;
    seenResetRef.current = stream?.resetCount ?? 0;
    clearReloadTimer();
    return clearReloadTimer;
  }, [clearReloadTimer, projectId]);

  useEffect(() => {
    if (!projectId || !stream) return;
    if (typeof stream.resetCount === "number" && stream.resetCount > seenResetRef.current) {
      seenResetRef.current = stream.resetCount;
      seenCursorRef.current = stream.cursor;
      scheduleReload();
      return;
    }
    if (stream.cursor <= seenCursorRef.current) return;
    const prev = seenCursorRef.current;
    seenCursorRef.current = stream.cursor;
    const relevant = stream.events.some(
      (ev) =>
        ev.sequence > prev &&
        PROJECT_DETAIL_EVENTS.has(ev.type) &&
        ev.subject?.project_id === projectId,
    );
    if (!relevant) return;
    scheduleReload();
  }, [projectId, scheduleReload, stream?.cursor, stream?.events, stream?.resetCount]);

  return {
    project: s.data?.project ?? null,
    allProjects: s.data?.all ?? [],
    loading: s.loading,
    failure: s.failure,
    reload: s.reload,
  };
}
