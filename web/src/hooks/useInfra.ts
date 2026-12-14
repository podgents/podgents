import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  getOperation,
  getSupportMatrix,
  isOperationTerminal,
  listCertificates,
  listClusters,
  listDNSCredentials,
  listDNSProviders,
  listDeploymentTargets,
  listEnvironmentScopes,
  listEnvironments,
  listIngresses,
  listNodes,
  type Certificate,
  type Cluster,
  type ClusterNode,
  type ClusterOperation,
  type DNSCredential,
  type DNSProviderSpec,
  type DeploymentTarget,
  type Environment,
  type IngressRoute,
  type AppEnvironmentScope,
  type SupportMatrix,
} from "@/lib/infra";
import { catalogKey, isCatalogReady, useResource, type ResourceState } from "./useCatalog";

/**
 * Infrastructure read state.
 *
 * Shares `useResource` with the catalog page: loading, failure, and empty lists
 * render separately, and switching workspaces aborts stale requests.
 * Operation progress comes only from `GET /infra-operations/{id}`; the frontend
 * never infers stages or fabricates percentages.
 */

export function useSupportMatrix(config: ClientConfig): ResourceState<SupportMatrix> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<SupportMatrix>(
    catalogKey(config, "infra:support"),
    (signal) => getSupportMatrix(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useClusters(config: ClientConfig): ResourceState<Cluster[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Cluster[]>(
    catalogKey(config, "infra:clusters"),
    (signal) => listClusters(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useEnvironments(config: ClientConfig): ResourceState<Environment[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Environment[]>(
    catalogKey(config, "infra:environments"),
    (signal) => listEnvironments(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useCertificates(config: ClientConfig): ResourceState<Certificate[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Certificate[]>(
    catalogKey(config, "infra:certificates"),
    (signal) => listCertificates(config, workspaceId, signal),
    isCatalogReady(config),
  );
}

export function useDNSCredentials(config: ClientConfig, enabled = true): ResourceState<DNSCredential[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<DNSCredential[]>(
    catalogKey(config, "infra:dns-credentials"),
    (signal) => listDNSCredentials(config, workspaceId, signal),
    isCatalogReady(config) && enabled,
  );
}

export function useDNSProviders(config: ClientConfig, enabled = true): ResourceState<DNSProviderSpec[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<DNSProviderSpec[]>(
    catalogKey(config, "infra:dns-providers"),
    (signal) => listDNSProviders(config, workspaceId, signal),
    isCatalogReady(config) && enabled,
  );
}

export function useEnvironmentScopes(config: ClientConfig, environmentId: string | null): ResourceState<AppEnvironmentScope[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvironmentScope[]>(
    catalogKey(config, `infra:scopes:${environmentId ?? ""}`),
    (signal) => listEnvironmentScopes(config, workspaceId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(environmentId),
  );
}

export function useEnvironmentTargets(
  config: ClientConfig,
  environmentId: string | null,
): ResourceState<DeploymentTarget[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<DeploymentTarget[]>(
    catalogKey(config, `infra:targets:${environmentId ?? ""}`),
    (signal) => listDeploymentTargets(config, workspaceId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(environmentId),
  );
}

export function useEnvironmentIngresses(
  config: ClientConfig,
  environmentId: string | null,
): ResourceState<IngressRoute[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<IngressRoute[]>(
    catalogKey(config, `infra:ingresses:${environmentId ?? ""}`),
    (signal) => listIngresses(config, workspaceId, { environmentId: environmentId ?? undefined }, signal),
    isCatalogReady(config) && Boolean(environmentId),
  );
}

interface NodeCollection {
  nodes: ClusterNode[];
  byCluster: Map<string, ClusterNode[]>;
}

/** Nodes have no workspace-level list endpoint: fetch per cluster and merge, refetching when the cluster set changes. */
export function useAllNodes(config: ClientConfig, clusters: Cluster[]): ResourceState<NodeCollection> {
  const workspaceId = config.workspaceId ?? "";
  const ids = useMemo(
    () =>
      clusters
        .filter((cluster) => cluster.state !== "detached" && cluster.state !== "destroyed")
        .map((cluster) => cluster.id)
        .sort(),
    [clusters],
  );
  const key = ids.join(",");
  return useResource<NodeCollection>(
    catalogKey(config, `infra:nodes:${key}`),
    async (signal) => {
      const lists = await Promise.all(ids.map((id) => listNodes(config, workspaceId, id, signal)));
      const byCluster = new Map<string, ClusterNode[]>();
      const nodes: ClusterNode[] = [];
      ids.forEach((id, index) => {
        const items = lists[index] ?? [];
        byCluster.set(id, items);
        nodes.push(...items);
      });
      return { nodes, byCluster };
    },
    isCatalogReady(config) && ids.length > 0,
  );
}

/**
 * Tracks one infrastructure operation: polls every 2s until it reaches a terminal state.
 *
 * - Only updates progress / stage / steps / logs returned by the server;
 * - Stops on unmount or operationId change, leaving no background polling;
 * - Stops requesting after a terminal state, so a "waiting loop" cannot masquerade as progress.
 */
export function useOperationTracker(config: ClientConfig, initial: ClusterOperation | null, onSettled?: (operation: ClusterOperation) => void) {
  const [operation, setOperation] = useState<ClusterOperation | null>(initial);
  const settledRef = useRef<string | null>(null);
  const callbackRef = useRef(onSettled);
  callbackRef.current = onSettled;

  useEffect(() => {
    setOperation(initial);
    settledRef.current = initial && isOperationTerminal(initial.state) ? initial.id : null;
  }, [initial?.id]);

  useEffect(() => {
    setOperation((current) => (current?.id === initial?.id ? current : initial));
  }, [initial]);

  const operationId = operation?.id;
  const state = operation?.state;

  useEffect(() => {
    if (!operationId || !state || isOperationTerminal(state)) return;
    if (!config.workspaceId || !config.token) return;
    let cancelled = false;
    let timer: number | undefined;

    const poll = async () => {
      try {
        const next = await getOperation(config, config.workspaceId ?? "", operationId);
        if (cancelled) return;
        setOperation(next);
        if (isOperationTerminal(next.state)) {
          if (settledRef.current !== next.id) {
            settledRef.current = next.id;
            callbackRef.current?.(next);
          }
          return;
        }
      } catch {
        // A failed read leaves the operation state unchanged; the next poll retries, and the server stays authoritative for the terminal state.
      }
      if (!cancelled) timer = window.setTimeout(poll, 2000);
    };

    timer = window.setTimeout(poll, 1200);
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [config.baseUrl, config.token, config.workspaceId, operationId, state]);

  const replace = useCallback((next: ClusterOperation | null) => {
    setOperation(next);
    settledRef.current = next && isOperationTerminal(next.state) ? next.id : null;
  }, []);

  return { operation, replace };
}

