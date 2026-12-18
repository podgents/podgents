import { getJson, workspacePath, type ClientConfig } from "./api";

export interface RepositoryCache { machine_id: string; machine_name: string; worktree_count: number; last_used_at?: string | null }
export interface WorkspaceRepository {
  id: string; url: string; name: string; default_branch?: string; worktree_count: number;
  last_used_at?: string | null; caches: RepositoryCache[]; machine_count: number; created_at: string; updated_at: string;
}

export const listRepositories = (config: ClientConfig, workspaceId: string, signal?: AbortSignal) =>
  getJson<WorkspaceRepository[]>(config, workspacePath(workspaceId, "/repos"), signal);
