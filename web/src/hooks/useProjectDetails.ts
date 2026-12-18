import type { ClientConfig } from "@/lib/api";
import { getProject, listProjects } from "@/lib/catalog";
import { useWsResource } from "./useAsyncResource";

export function useProjectDetails(c: ClientConfig, projectId: string) {
  const s = useWsResource(c, `project:${projectId}`, async (ws, sig) => {
    const [project, all] = await Promise.all([getProject(c, ws, projectId, sig), listProjects(c, ws, sig)]);
    return { project, all };
  }, Boolean(projectId));
  return { project: s.data?.project ?? null, allProjects: s.data?.all ?? [], loading: s.loading, failure: s.failure, reload: s.reload };
}
