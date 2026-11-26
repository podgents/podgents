import { useCallback, useEffect, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { invalidateShared, peekShared, readShared } from "@/lib/resourceCache";
import {
  getModelService,
  listAgents,
  listAgentsPage,
  listAgentVersions,
  listMachines,
  listMcpConnections,
  listProjects,
  listSkills,
  listWorkspaceLinks,
  listRuntimeMCPServers,
  listRuntimeSkills,
  listWorkGroups,
  getAgent,
  type Agent,
  type AgentConfigVersion,
  type Machine,
  type Project,
  type Skill,
  type WorkspaceLink,
  type ModelService,
  type RuntimeMCPServer,
  type RuntimeSkill,
  type WorkGroup,
} from "@/lib/catalog";
import { usePagedList } from "./usePagedList";
import type { Connection } from "@/lib/identity";
import { ApiFailure } from "@/lib/errors";
import { useMinimumVisible } from "./useMinimumVisible";

/**
 * Read state for catalog resources (agents, skills, work groups, projects, machines, MCP connections).
 *
 * Loading, failure and empty list are presented separately: a failure is never shown as "no data".
 * Once a read is aborted, no state is written, so stale responses cannot overwrite newer data after a workspace switch.
 */

export interface ResourceState<T> {
  data: T | null;
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
}

function normalizeError(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

export function useResource<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
  enabled = true,
): ResourceState<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(enabled);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  /** The loader is rebound on every render; only `key` decides when to read again. */
  const loadRef = useRef(load);
  loadRef.current = load;

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    // A sibling component may already have read this key a moment ago: reuse it instead of
    // issuing a duplicate request (and instead of flashing a skeleton for a value we have).
    const cached = peekShared<T>(key);
    if (cached) {
      setData(cached.value);
      setFailure(null);
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    setFailure(null);

    const handle = readShared(key, (signal) => loadRef.current(signal));
    handle.promise
      .then((value) => {
        if (cancelled) return;
        setData(value);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (cancelled) return;
        setFailure(normalizeError(error));
        setLoading(false);
      });

    return () => {
      cancelled = true;
      handle.release();
    };
    // `key` covers every input that affects the request; load is rebound only when key changes, avoiding a refetch on every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, tick]);

  const reload = useCallback(() => {
    invalidateShared(key);
    setTick((value) => value + 1);
  }, [key]);
  // Minimum skeleton display time: fast requests don't flash, slow ones aren't dragged out.
  const loadingVisible = useMinimumVisible(loading);
  return { data, loading: loadingVisible, failure, reload };
}

export function catalogKey(config: ClientConfig, suffix = ""): string {
  return `${config.baseUrl}|${config.workspaceId ?? ""}|${config.token ? "t" : ""}|${suffix}`;
}

export function isCatalogReady(config: ClientConfig): config is ClientConfig & { workspaceId: string; token: string } {
  return Boolean(config.workspaceId && config.token);
}

export function useAgents(config: ClientConfig, enabled = true, archived = false) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Agent[]>(
    catalogKey(config, archived ? "agents:archived" : "agents"),
    (signal) => listAgents(config, workspaceId, signal, archived),
    isCatalogReady(config) && enabled,
  );
}

/** Agent cards page by cursor; other views keep the full list for lookups. */
export function useAgentsPaged(config: ClientConfig, archived = false) {
  const workspaceId = config.workspaceId ?? "";
  return usePagedList<Agent>(
    catalogKey(config, archived ? "agents:paged:archived" : "agents:paged"),
    (window, signal) => listAgentsPage(config, workspaceId, window, signal, archived),
    isCatalogReady(config),
  );
}

export function useAgent(config: ClientConfig, agentId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Agent>(
    catalogKey(config, `agent:${agentId}`),
    (signal) => getAgent(config, workspaceId, agentId, signal),
    isCatalogReady(config) && Boolean(agentId),
  );
}

/** Config versions are only needed on the versions page: read on entry, not refetched on every agent refresh. */
export function useAgentVersions(config: ClientConfig, agentId: string, enabled = true) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AgentConfigVersion[]>(
    catalogKey(config, `agent-versions:${agentId}`),
    (signal) => listAgentVersions(config, workspaceId, agentId, signal),
    isCatalogReady(config) && Boolean(agentId) && enabled,
  );
}

/** Workspace model endpoint used by the official runtime; re-read when the agent or settings page opens. */
export function useModelService(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ModelService>(
    catalogKey(config, "model-service"),
    (signal) => getModelService(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useSkills(config: ClientConfig, enabled = true) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Skill[]>(
    catalogKey(config, "skills"),
    (signal) => listSkills(config, workspaceId, signal),
    isCatalogReady(config) && enabled,
  );
}

/** Runtime MCP list on a machine: re-read when the selected machine changes (server probes on demand). */
export function useRuntimeMCPServers(config: ClientConfig, machineId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<RuntimeMCPServer[]>(
    catalogKey(config, `runtime-mcp:${machineId}`),
    (signal) => listRuntimeMCPServers(config, workspaceId, machineId, signal),
    isCatalogReady(config) && Boolean(machineId),
  );
}

/** Runtime skills reported by the machine: re-read when the selected machine changes. */
export function useRuntimeSkills(config: ClientConfig, machineId: string) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<RuntimeSkill[]>(
    catalogKey(config, `runtime-skills:${machineId}`),
    (signal) => listRuntimeSkills(config, workspaceId, machineId, signal),
    isCatalogReady(config) && Boolean(machineId),
  );
}

export function useWorkGroups(config: ClientConfig, archived = false) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<WorkGroup[]>(
    catalogKey(config, archived ? "groups:archived" : "groups"),
    (signal) => listWorkGroups(config, workspaceId, signal, archived),
    isCatalogReady(config),
  );
}

export function useProjects(config: ClientConfig, archived = false) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Project[]>(
    catalogKey(config, archived ? "projects:archived" : "projects"),
    (signal) => listProjects(config, workspaceId, signal, archived),
    isCatalogReady(config),
  );
}

/** Workspace-level shared link candidates: read once when the project form opens. */
export function useWorkspaceLinks(config: ClientConfig, enabled = true) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<WorkspaceLink[]>(
    catalogKey(config, "workspace-links"),
    (signal) => listWorkspaceLinks(config, workspaceId, signal),
    isCatalogReady(config) && enabled,
  );
}

export function useMachines(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Machine[]>(
    catalogKey(config, "machines"),
    (signal) => listMachines(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useMcpConnections(config: ClientConfig) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Connection[]>(
    catalogKey(config, "mcp"),
    (signal) => listMcpConnections(config, workspaceId, signal),
    isCatalogReady(config),
  );
}
