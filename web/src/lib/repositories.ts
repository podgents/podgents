import { request, type ClientConfig } from "./api";

/**
 * Workspace repository catalog.
 *
 * Repositories register when an agent clones them in a topic; the UI reads server summaries only.
 * One repository can be cached on several machines, with worktree counts summed per machine.
 */

export interface RepositoryCache {
  machine_id: string;
  machine_name: string;
  worktree_count: number;
  last_used_at?: string | null;
}

export interface WorkspaceRepository {
  id: string;
  url: string;
  name: string;
  default_branch?: string;
  worktree_count: number;
  last_used_at?: string | null;
  caches: RepositoryCache[];
  machine_count: number;
  created_at: string;
  updated_at: string;
}

function workspacePath(workspaceId: string): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/repos`;
}

export function listRepositories(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<WorkspaceRepository[]>(config, workspacePath(workspaceId), { signal });
}
