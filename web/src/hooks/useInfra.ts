import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import * as infra from "@/lib/infra";
import { useWsResource, type ResourceState } from "./useAsyncResource";

export const useSupportMatrix = (c: ClientConfig) => useWsResource(c, "infra:support", (ws, s) => infra.getSupportMatrix(c, ws, s));
export const useClusters = (c: ClientConfig) => useWsResource(c, "infra:clusters", (ws, s) => infra.listClusters(c, ws, s));
export const useEnvironments = (c: ClientConfig) => useWsResource(c, "infra:environments", (ws, s) => infra.listEnvironments(c, ws, s));
export const useCertificates = (c: ClientConfig) => useWsResource(c, "infra:certificates", (ws, s) => infra.listCertificates(c, ws, s));
export const useDNSCredentials = (c: ClientConfig, en = true) => useWsResource(c, "infra:dns-credentials", (ws, s) => infra.listDNSCredentials(c, ws, s), en);
export const useDNSProviders = (c: ClientConfig, en = true) => useWsResource(c, "infra:dns-providers", (ws, s) => infra.listDNSProviders(c, ws, s), en);
export const useEnvironmentScopes = (c: ClientConfig, id: string | null) => useWsResource(c, `infra:scopes:${id ?? ""}`, (ws, s) => infra.listEnvironmentScopes(c, ws, id ?? "", s), Boolean(id));
export const useEnvironmentTargets = (c: ClientConfig, id: string | null) => useWsResource(c, `infra:targets:${id ?? ""}`, (ws, s) => infra.listDeploymentTargets(c, ws, id ?? "", s), Boolean(id));
export const useEnvironmentIngresses = (c: ClientConfig, id: string | null) => useWsResource(c, `infra:ingresses:${id ?? ""}`, (ws, s) => infra.listIngresses(c, ws, { environmentId: id ?? undefined }, s), Boolean(id));

export function useAllNodes(c: ClientConfig, clusters: infra.Cluster[]): ResourceState<{ nodes: infra.ClusterNode[]; byCluster: Map<string, infra.ClusterNode[]> }> {
  const ids = useMemo(() => clusters.filter((x) => x.state !== "detached" && x.state !== "destroyed").map((x) => x.id).sort(), [clusters]);
  return useWsResource(c, `infra:nodes:${ids.join(",")}`, async (ws, s) => {
    const lists = await Promise.all(ids.map((id) => infra.listNodes(c, ws, id, s)));
    return { nodes: lists.flat(), byCluster: new Map(ids.map((id, i) => [id, lists[i] ?? []])) };
  }, ids.length > 0);
}

export function useOperationTracker(config: ClientConfig, initial: infra.ClusterOperation | null, onSettled?: (op: infra.ClusterOperation) => void) {
  const [operation, setOperation] = useState<infra.ClusterOperation | null>(initial);
  const settledRef = useRef<string | null>(null), cbRef = useRef(onSettled); cbRef.current = onSettled;
  useEffect(() => { setOperation(initial); settledRef.current = initial && infra.isOperationTerminal(initial.state) ? initial.id : null; }, [initial?.id]);
  useEffect(() => { setOperation((cur) => (cur?.id === initial?.id ? cur : initial)); }, [initial]);
  const opId = operation?.id, state = operation?.state;
  useEffect(() => {
    if (!opId || !state || infra.isOperationTerminal(state) || !config.workspaceId || !config.token) return;
    let off = false, timer: number | undefined;
    const poll = async () => {
      try {
        const next = await infra.getOperation(config, config.workspaceId ?? "", opId);
        if (off) return;
        setOperation(next);
        if (infra.isOperationTerminal(next.state)) { if (settledRef.current !== next.id) { settledRef.current = next.id; cbRef.current?.(next); } return; }
      } catch { /* Retry */ }
      if (!off) timer = window.setTimeout(poll, 2000);
    };
    timer = window.setTimeout(poll, 1200);
    return () => { off = true; if (timer) window.clearTimeout(timer); };
  }, [config.baseUrl, config.token, config.workspaceId, opId, state]);
  return { operation, replace: useCallback((next: infra.ClusterOperation | null) => { setOperation(next); settledRef.current = next && infra.isOperationTerminal(next.state) ? next.id : null; }, []) };
}
