import { useEffect, useRef } from "react";
import type { ClientConfig } from "@/lib/api";
import { getProject, listProjects } from "@/lib/catalog";
import type { ProjectEventStreamLike } from "./useProjectTasks";
import { useWsResource } from "./useAsyncResource";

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

  const seenCursorRef = useRef(0);
  useEffect(() => {
    seenCursorRef.current = 0;
  }, [projectId]);

  useEffect(() => {
    if (!stream || stream.cursor <= seenCursorRef.current) return;
    const prev = seenCursorRef.current;
    seenCursorRef.current = stream.cursor;
    const relevant = stream.events.some(
      (ev) =>
        ev.sequence > prev &&
        (ev.type === "project.updated" || ev.type === "project.task.updated") &&
        ev.subject?.project_id === projectId,
    );
    if (!relevant) return;
    const timer = window.setTimeout(() => s.reload(), 300);
    return () => window.clearTimeout(timer);
  }, [projectId, s.reload, stream?.cursor, stream?.events]);

  return {
    project: s.data?.project ?? null,
    allProjects: s.data?.all ?? [],
    loading: s.loading,
    failure: s.failure,
    reload: s.reload,
  };
}
