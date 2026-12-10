import { baseUrl, request, type ClientConfig } from "./api";

/**
 * Live Kubernetes workbench client bound to one cluster.
 * Every request goes through the control plane using the cluster's stored credentials.
 */

export type KubeResourceKind =
  | "namespaces"
  | "nodes"
  | "pods"
  | "deployments"
  | "statefulsets"
  | "daemonsets"
  | "jobs"
  | "cronjobs"
  | "services"
  | "ingresses"
  | "configmaps"
  | "secrets"
  | "pvcs"
  | "events";

export interface KubeResourceTotals {
  cpu_millicores: number;
  memory_bytes: number;
  pods?: number;
}

export interface KubeClusterCounts {
  namespaces: number;
  nodes_total: number;
  nodes_ready: number;
  pods_total: number;
  pods_running: number;
  pods_pending: number;
  pods_failed: number;
  pods_succeeded: number;
  deployments_total: number;
  deployments_ready: number;
  statefulsets_total: number;
  statefulsets_ready: number;
  daemonsets_total: number;
  daemonsets_ready: number;
  warning_events: number;
}

export interface KubeTopologyPod {
  name: string;
  namespace: string;
  phase: string;
  ready: boolean;
  restarts: number;
  waiting_reason?: string;
}

export interface KubeTopologyNode {
  name: string;
  role: "control_plane" | "worker" | string;
  ready: boolean;
  schedulable: boolean;
  internal_ip?: string;
  kubelet_version?: string;
  os_image?: string;
  container_runtime?: string;
  capacity_cpu_millicores: number;
  capacity_memory_bytes: number;
  capacity_pods: number;
  allocatable_cpu_millicores: number;
  allocatable_memory_bytes: number;
  usage_cpu_millicores?: number;
  usage_memory_bytes?: number;
  pod_count: number;
  pods: KubeTopologyPod[];
  conditions?: string[];
  taint_count: number;
  created_at?: string;
}

export interface KubeEventItem {
  name: string;
  namespace: string;
  type: "Normal" | "Warning" | string;
  reason: string;
  message: string;
  involved_kind: string;
  involved_name: string;
  involved_namespace?: string;
  count: number;
  source?: string;
  first_timestamp?: string;
  last_timestamp?: string;
}

export interface KubeClusterSummary {
  observed_at: string;
  metrics_available: boolean;
  counts: KubeClusterCounts;
  capacity: KubeResourceTotals;
  allocatable: KubeResourceTotals;
  usage?: KubeResourceTotals;
  namespaces: string[];
  nodes: KubeTopologyNode[];
  recent_warnings: KubeEventItem[];
  partial_errors?: Record<string, string>;
}

export interface KubePodContainer {
  name: string;
  image: string;
  ready: boolean;
  restarts: number;
  state: string;
  reason?: string;
}

export interface KubePodItem {
  name: string;
  namespace: string;
  phase: string;
  ready: boolean;
  deleting?: boolean;
  ready_containers: number;
  total_containers: number;
  restarts: number;
  waiting_reason?: string;
  node?: string;
  pod_ip?: string;
  qos_class?: string;
  owner_kind?: string;
  owner_name?: string;
  containers: KubePodContainer[];
  init_containers?: KubePodContainer[];
  cpu_millicores?: number;
  memory_bytes?: number;
  created_at?: string;
}

export interface KubeDeploymentItem {
  name: string;
  namespace: string;
  desired_replicas: number;
  ready_replicas: number;
  updated_replicas: number;
  available_replicas: number;
  strategy: string;
  images: string[];
  created_at?: string;
}

export interface KubeStatefulSetItem {
  name: string;
  namespace: string;
  desired_replicas: number;
  ready_replicas: number;
  current_replicas: number;
  service_name?: string;
  images: string[];
  created_at?: string;
}

export interface KubeDaemonSetItem {
  name: string;
  namespace: string;
  desired: number;
  current: number;
  ready: number;
  available: number;
  images: string[];
  created_at?: string;
}

export interface KubeJobItem {
  name: string;
  namespace: string;
  status: string;
  completions: number;
  succeeded: number;
  active: number;
  failed: number;
  started_at?: string;
  finished_at?: string;
  created_at?: string;
}

export interface KubeCronJobItem {
  name: string;
  namespace: string;
  schedule: string;
  suspend: boolean;
  active: number;
  last_schedule_time?: string;
  created_at?: string;
}

export interface KubeServiceItem {
  name: string;
  namespace: string;
  type: string;
  cluster_ip?: string;
  external_ips?: string[];
  ports: string[];
  selector?: Record<string, string>;
  created_at?: string;
}

export interface KubeIngressItem {
  name: string;
  namespace: string;
  ingress_class?: string;
  hosts: string[];
  backends: string[];
  addresses?: string[];
  tls: boolean;
  created_at?: string;
}

export interface KubeConfigMapItem {
  name: string;
  namespace: string;
  key_count: number;
  keys: string[];
  created_at?: string;
}

export interface KubeSecretItem {
  name: string;
  namespace: string;
  secret_type: string;
  key_count: number;
  keys: string[];
  created_at?: string;
}

export interface KubePVCItem {
  name: string;
  namespace: string;
  status: string;
  capacity?: string;
  access_modes: string[];
  storage_class?: string;
  volume_name?: string;
  created_at?: string;
}

export interface KubeNamespaceItem {
  name: string;
  status: string;
  labels?: Record<string, string>;
  created_at?: string;
}

export interface KubeNodeItem {
  name: string;
  role: string;
  ready: boolean;
  schedulable: boolean;
  internal_ip?: string;
  kubelet_version?: string;
  os_image?: string;
  kernel_version?: string;
  container_runtime?: string;
  architecture?: string;
  capacity_cpu_millicores: number;
  capacity_memory_bytes: number;
  capacity_pods: number;
  allocatable_cpu_millicores: number;
  allocatable_memory_bytes: number;
  usage_cpu_millicores?: number;
  usage_memory_bytes?: number;
  conditions?: string[];
  taint_count: number;
  labels?: Record<string, string>;
  created_at?: string;
}

export interface KubeResourceList<T = Record<string, unknown>> {
  kind: KubeResourceKind;
  namespace?: string;
  metrics_available?: boolean;
  items: T[];
}

export interface KubeResourceDetail {
  kind: KubeResourceKind;
  namespace?: string;
  name: string;
  yaml: string;
  object: Record<string, unknown>;
  events: KubeEventItem[];
  secret_redacted?: boolean;
}

export interface KubeApplyItemResult {
  api_version: string;
  kind: string;
  namespace?: string;
  name: string;
  action: "created" | "updated" | "error";
  dry_run?: boolean;
  error?: string;
}

export interface KubePodLogsResponse {
  lines: string[];
  truncated: boolean;
}

function k8sPath(workspaceId: string, clusterId: string, suffix: string): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/clusters/${encodeURIComponent(clusterId)}/k8s${suffix}`;
}

export function getKubeSummary(config: ClientConfig, workspaceId: string, clusterId: string, signal?: AbortSignal) {
  return request<KubeClusterSummary>(config, k8sPath(workspaceId, clusterId, "/summary"), { signal });
}

export function listKubeResources<T = Record<string, unknown>>(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  kind: KubeResourceKind,
  options?: { namespace?: string; labelSelector?: string; fieldSelector?: string; signal?: AbortSignal },
) {
  const params = new URLSearchParams();
  if (options?.namespace && options.namespace !== "_all") params.set("namespace", options.namespace);
  if (options?.labelSelector) params.set("label_selector", options.labelSelector);
  if (options?.fieldSelector) params.set("field_selector", options.fieldSelector);
  const qs = params.toString();
  return request<KubeResourceList<T>>(
    config,
    k8sPath(workspaceId, clusterId, `/resources/${encodeURIComponent(kind)}${qs ? `?${qs}` : ""}`),
    { signal: options?.signal },
  );
}

export function getKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: { kind: KubeResourceKind; namespace?: string; name: string },
  signal?: AbortSignal,
) {
  const params = new URLSearchParams({ kind: target.kind, name: target.name });
  if (target.namespace) params.set("namespace", target.namespace);
  return request<KubeResourceDetail>(config, k8sPath(workspaceId, clusterId, `/resource?${params.toString()}`), {
    signal,
  });
}

export function updateKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: KubeResourceKind; namespace?: string; name: string; yaml: string },
) {
  return request<KubeResourceDetail>(config, k8sPath(workspaceId, clusterId, "/resource"), {
    method: "PUT",
    body,
  });
}

export function deleteKubeResource(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  target: { kind: KubeResourceKind; namespace?: string; name: string },
) {
  const params = new URLSearchParams({ kind: target.kind, name: target.name });
  if (target.namespace) params.set("namespace", target.namespace);
  return request<void>(config, k8sPath(workspaceId, clusterId, `/resource?${params.toString()}`), {
    method: "DELETE",
  });
}

export function applyKubeYAML(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { yaml: string; default_namespace?: string; dry_run?: boolean },
) {
  return request<{ results: KubeApplyItemResult[] }>(config, k8sPath(workspaceId, clusterId, "/apply"), {
    method: "POST",
    body,
  });
}

export function scaleKubeWorkload(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: "deployments" | "statefulsets"; namespace: string; name: string; replicas: number },
) {
  return request<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/workloads/scale"), {
    method: "POST",
    body,
  });
}

export function restartKubeWorkload(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { kind: "deployments" | "statefulsets" | "daemonsets"; namespace: string; name: string },
) {
  return request<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/workloads/restart"), {
    method: "POST",
    body,
  });
}

export function cordonKubeNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { node_name: string; unschedulable: boolean },
) {
  return request<{ ok: boolean }>(config, k8sPath(workspaceId, clusterId, "/nodes/cordon"), {
    method: "POST",
    body,
  });
}

export function createKubeNamespace(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { name: string; labels?: Record<string, string> },
) {
  return request<KubeNamespaceItem>(config, k8sPath(workspaceId, clusterId, "/namespaces"), {
    method: "POST",
    body,
  });
}

export function triggerKubeCronJob(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { namespace: string; name: string },
) {
  return request<KubeJobItem>(config, k8sPath(workspaceId, clusterId, "/cronjobs/trigger"), {
    method: "POST",
    body,
  });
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
  const params = new URLSearchParams();
  if (target.container) params.set("container", target.container);
  if (target.tail) params.set("tail", String(target.tail));
  if (target.previous) params.set("previous", "true");
  if (target.timestamps === false) params.set("timestamps", "false");
  const qs = params.toString();
  return request<KubePodLogsResponse>(
    config,
    k8sPath(
      workspaceId,
      clusterId,
      `/pods/${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.pod)}/logs${qs ? `?${qs}` : ""}`,
    ),
    { signal },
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
  const params = new URLSearchParams({ follow: "true" });
  if (target.container) params.set("container", target.container);
  if (target.tail) params.set("tail", String(target.tail));
  if (target.timestamps === false) params.set("timestamps", "false");
  const path = k8sPath(
    workspaceId,
    clusterId,
    `/pods/${encodeURIComponent(target.namespace)}/${encodeURIComponent(target.pod)}/logs?${params.toString()}`,
  );
  const root = baseUrl(config);
  return root ? `${root}${path}` : path;
}

/** Maps a Kubernetes Event involvedObject.kind string to a navigable resource kind. */
export function mapEventKindToResource(kind: string): KubeResourceKind | null {
  switch (kind.toLowerCase()) {
    case "pod":
      return "pods";
    case "deployment":
      return "deployments";
    case "statefulset":
      return "statefulsets";
    case "daemonset":
      return "daemonsets";
    case "job":
      return "jobs";
    case "cronjob":
      return "cronjobs";
    case "service":
      return "services";
    case "ingress":
      return "ingresses";
    case "configmap":
      return "configmaps";
    case "secret":
      return "secrets";
    case "persistentvolumeclaim":
      return "pvcs";
    case "node":
      return "nodes";
    case "namespace":
      return "namespaces";
    default:
      return null;
  }
}

export function formatKubeCpu(millicores?: number | null): string {
  if (millicores == null || Number.isNaN(millicores)) return "—";
  if (millicores >= 1000) {
    const cores = millicores / 1000;
    return `${Number.isInteger(cores) ? cores : cores.toFixed(1)}C`;
  }
  return `${Math.round(millicores)}m`;
}

export function formatKubeMemory(bytes?: number | null): string {
  if (bytes == null || Number.isNaN(bytes) || bytes <= 0) return "—";
  const gib = bytes / (1024 * 1024 * 1024);
  if (gib >= 1) return `${gib >= 10 ? gib.toFixed(1) : gib.toFixed(2)} GiB`;
  const mib = bytes / (1024 * 1024);
  if (mib >= 1) return `${Math.round(mib)} MiB`;
  return `${Math.round(bytes / 1024)} KiB`;
}
