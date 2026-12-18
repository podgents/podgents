import {
  baseUrl,
  deleteJson,
  encodeSegment,
  getJson,
  postJson,
  putJson,
  withQuery,
  workspacePath,
  type ClientConfig,
  type QueryParamValue,
} from "../api";
import type {
  KubeApplyItemResult,
  KubeClusterSummary,
  KubeJobItem,
  KubeNamespaceItem,
  KubePodLogsResponse,
  KubeResourceDetail,
  KubeResourceKind,
  KubeResourceList,
} from "./types";

/** Live Kubernetes workbench API client bound to a cluster through the control plane. */

function k8sPath(
  workspaceId: string,
  clusterId: string,
  suffix: string,
  query?: Record<string, QueryParamValue>,
): string {
  return workspacePath(workspaceId, withQuery(`/clusters/${encodeSegment(clusterId)}/k8s${suffix}`, query));
}

export function getKubeSummary(config: ClientConfig, workspaceId: string, clusterId: string, signal?: AbortSignal) {
  return getJson<KubeClusterSummary>(config, k8sPath(workspaceId, clusterId, "/summary"), signal);
}

export function listKubeResources<T = Record<string, unknown>>(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  kind: KubeResourceKind,
  options?: { namespace?: string; labelSelector?: string; fieldSelector?: string; signal?: AbortSignal },
) {
  return getJson<KubeResourceList<T>>(
    config,
    k8sPath(workspaceId, clusterId, `/resources/${encodeSegment(kind)}`, {
      namespace: options?.namespace && options.namespace !== "_all" ? options.namespace : undefined,
      label_selector: options?.labelSelector,
      field_selector: options?.fieldSelector,
    }),
    options?.signal,
  );
}

export function getKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: { kind: KubeResourceKind; namespace?: string; name: string },
  signal?: AbortSignal,
) {
  return getJson<KubeResourceDetail>(
    config,
    k8sPath(workspaceId, clusterId, "/resource", {
      kind: target.kind,
      name: target.name,
      namespace: target.namespace,
    }),
    signal,
  );
}

export function updateKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: KubeResourceKind; namespace?: string; name: string; yaml: string },
) {
  return putJson<KubeResourceDetail>(config, k8sPath(workspaceId, clusterId, "/resource"), body);
}

export function deleteKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: { kind: KubeResourceKind; namespace?: string; name: string },
) {
  return deleteJson<void>(
    config,
    k8sPath(workspaceId, clusterId, "/resource", {
      kind: target.kind,
      name: target.name,
      namespace: target.namespace,
    }),
  );
}

export function applyKubeYAML(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { yaml: string; default_namespace?: string; dry_run?: boolean },
) {
  return postJson<{ results: KubeApplyItemResult[] }>(config, k8sPath(workspaceId, clusterId, "/apply"), body);
}

export function scaleKubeWorkload(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: "deployments" | "statefulsets"; namespace: string; name: string; replicas: number },
) {
  return postJson<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/workloads/scale"), body);
}

export function restartKubeWorkload(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: "deployments" | "statefulsets" | "daemonsets"; namespace: string; name: string },
) {
  return postJson<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/workloads/restart"), body);
}

export function cordonKubeNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { node_name: string; unschedulable: boolean },
) {
  return postJson<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/nodes/cordon"), body);
}

export function createKubeNamespace(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { name: string; labels?: Record<string, string> },
) {
  return postJson<KubeNamespaceItem>(config, k8sPath(workspaceId, clusterId, "/namespaces"), body);
}

export function triggerKubeCronJob(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { namespace: string; name: string },
) {
  return postJson<KubeJobItem>(config, k8sPath(workspaceId, clusterId, "/cronjobs/trigger"), body);
}

export function getKubePodLogs(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: {
    namespace: string;
    pod: string;
    container?: string;
    tail?: number;
    previous?: boolean;
    timestamps?: boolean;
  },
  signal?: AbortSignal,
) {
  return getJson<KubePodLogsResponse>(
    config,
    k8sPath(
      workspaceId,
      clusterId,
      `/pods/${encodeSegment(target.namespace)}/${encodeSegment(target.pod)}/logs`,
      {
        container: target.container,
        tail: target.tail || undefined,
        previous: target.previous ? true : undefined,
        timestamps: target.timestamps === false ? false : undefined,
      },
    ),
    signal,
  );
}

export function kubePodLogsStreamUrl(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: {
    namespace: string;
    pod: string;
    container?: string;
    tail?: number;
    timestamps?: boolean;
  },
): string {
  const path = k8sPath(
    workspaceId,
    clusterId,
    `/pods/${encodeSegment(target.namespace)}/${encodeSegment(target.pod)}/logs`,
    {
      follow: true,
      container: target.container,
      tail: target.tail || undefined,
      timestamps: target.timestamps === false ? false : undefined,
    },
  );
  const root = baseUrl(config);
  return root ? `${root}${path}` : path;
}
