import type { ClientConfig } from "@/lib/api";
import { listRepositories, type WorkspaceRepository } from "@/lib/repositories";
import { catalogKey, isCatalogReady, useResource } from "./useCatalog";

/** Workspace repository catalog: registered by Daemon heartbeat after Agent clone; read-only here. */
export function useRepositories(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<WorkspaceRepository[]>(
    catalogKey(config, "repositories"),
    (signal) => listRepositories(config, workspaceId, signal),
    isCatalogReady(config),
  );
}
