import type { ClientConfig } from "@/lib/api";
import * as catalog from "@/lib/catalog";
import { catalogKey, isCatalogReady, useResource, useWsPaged, useWsResource, type ResourceState } from "./useAsyncResource";

export { catalogKey, isCatalogReady, useResource, type ResourceState };

export const useAgents = (c: ClientConfig, enabled = true, archived = false) => useWsResource(c, archived ? "agents:archived" : "agents", (ws, s) => catalog.listAgents(c, ws, s, archived), enabled);
export const useAgentsPaged = (c: ClientConfig, archived = false) => useWsPaged(c, archived ? "agents:paged:archived" : "agents:paged", (ws, w, s) => catalog.listAgentsPage(c, ws, w, s, archived));
export const useAgent = (c: ClientConfig, id: string) => useWsResource(c, `agent:${id}`, (ws, s) => catalog.getAgent(c, ws, id, s), Boolean(id));
export const useAgentVersions = (c: ClientConfig, id: string, enabled = true) => useWsResource(c, `agent-versions:${id}`, (ws, s) => catalog.listAgentVersions(c, ws, id, s), Boolean(id) && enabled);
export const useModelService = (c: ClientConfig, enabled = true) => useWsResource(c, "model-service", (ws, s) => catalog.getModelService(c, ws, s), enabled);
export const useDirectModels = (c: ClientConfig, enabled = true) => useWsResource(c, "direct-models", (ws, s) => catalog.getDirectModels(c, ws, s), enabled);
export const useSkills = (c: ClientConfig, enabled = true) => useWsResource(c, "skills", (ws, s) => catalog.listSkills(c, ws, s), enabled);
export const useRuntimeMCPServers = (c: ClientConfig, id: string) => useWsResource(c, `runtime-mcp:${id}`, (ws, s) => catalog.listRuntimeMCPServers(c, ws, id, s), Boolean(id));
export const useRuntimeSkills = (c: ClientConfig, id: string) => useWsResource(c, `runtime-skills:${id}`, (ws, s) => catalog.listRuntimeSkills(c, ws, id, s), Boolean(id));
export const useWorkGroups = (c: ClientConfig, archived = false) => useWsResource(c, archived ? "groups:archived" : "groups", (ws, s) => catalog.listWorkGroups(c, ws, s, archived));
export const useProjects = (c: ClientConfig, archived = false) => useWsResource(c, archived ? "projects:archived" : "projects", (ws, s) => catalog.listProjects(c, ws, s, archived));
export const useWorkspaceLinks = (c: ClientConfig, enabled = true) => useWsResource(c, "workspace-links", (ws, s) => catalog.listWorkspaceLinks(c, ws, s), enabled);
export const useMachines = (c: ClientConfig) => useWsResource(c, "machines", (ws, s) => catalog.listMachines(c, ws, s));
export const useMcpConnections = (c: ClientConfig) => useWsResource(c, "mcp", (ws, s) => catalog.listMcpConnections(c, ws, s));
