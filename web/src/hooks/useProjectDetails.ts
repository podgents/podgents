import { catalogKey, isCatalogReady, useResource } from "@/hooks/useCatalog";
import type { ClientConfig } from "@/lib/api";
import { getProject, listProjects, type Project } from "@/lib/catalog";

/**
 * Project details need two kinds of data:
 * - the details themselves (description, visible topics);
 * - app identifiers of all projects in the workspace, to mark "this app also exists in other projects".
 * Links are identifier references only; app config and release history are not copied.
 */
export function useProjectDetails(config: ClientConfig, projectId: string) {
  const workspaceId = config.workspaceId ?? "";
  const state = useResource<{ project: Project; all: Project[] }>(
    catalogKey(config, `project:${projectId}`),
    async (signal) => {
      const [project, all] = await Promise.all([
        getProject(config, workspaceId, projectId, signal),
        listProjects(config, workspaceId, signal),
      ]);
      return { project, all };
    },
    isCatalogReady(config) && Boolean(projectId),
  );

  return {
    project: state.data?.project ?? null,
    allProjects: state.data?.all ?? [],
    loading: state.loading,
    failure: state.failure,
    reload: state.reload,
  };
}

