import {
  baseUrl, deleteJson, encodeSegment, getJson, positiveInt, postJson, putJson, withQuery, workspacePath,
  type ClientConfig, type QueryParams,
} from "./api";

/** Live Kubernetes workbench resource types, formatting helpers, and API client. */

export type KubeResourceKind =
  | "namespaces" | "nodes" | "pods" | "deployments" | "statefulsets" | "daemonsets"
  | "jobs" | "cronjobs" | "services" | "ingresses" | "configmaps" | "secrets" | "pvcs" | "events";

export interface KubeResourceTotals { cpu_millicores: number; memory_bytes: number; pods?: number; }
export interface KubeClusterCounts {
  namespaces: number; nodes_total: number; nodes_ready: number; pods_total: number; pods_running: number;
  pods_pending: number; pods_failed: number; pods_succeeded: number; deployments_total: number; deployments_ready: number;
  statefulsets_total: number; statefulsets_ready: number; daemonsets_total: number; daemonsets_ready: number; warning_events: number;
}
interface KubeNamespacedItem { name: string; namespace: string; created_at?: string; }
interface KubeNodeBase {
  name: string; role: "control_plane" | "worker" | string; ready: boolean; schedulable: boolean;
  internal_ip?: string; kubelet_version?: string; os_image?: string; container_runtime?: string;
  capacity_cpu_millicores: number; capacity_memory_bytes: number; capacity_pods: number;
  allocatable_cpu_millicores: number; allocatable_memory_bytes: number;
  usage_cpu_millicores?: number; usage_memory_bytes?: number; conditions?: string[]; taint_count: number; created_at?: string;
}

export interface KubeTopologyPod { name: string; namespace: string; phase: string; ready: boolean; restarts: number; waiting_reason?: string; }
export interface KubeTopologyNode extends KubeNodeBase { pod_count: number; pods: KubeTopologyPod[]; }
export interface KubeNodeItem extends KubeNodeBase { role: string; kernel_version?: string; architecture?: string; labels?: Record<string, string>; }
export interface KubeEventItem {
  name: string; namespace: string; type: "Normal" | "Warning" | string; reason: string; message: string;
  involved_kind: string; involved_name: string; involved_namespace?: string; count: number;
  source?: string; first_timestamp?: string; last_timestamp?: string;
}
export interface KubeClusterSummary {
  observed_at: string; metrics_available: boolean; counts: KubeClusterCounts; capacity: KubeResourceTotals;
  allocatable: KubeResourceTotals; usage?: KubeResourceTotals; namespaces: string[]; nodes: KubeTopologyNode[];
  recent_warnings: KubeEventItem[]; partial_errors?: Record<string, string>;
}
export interface KubePodContainer { name: string; image: string; ready: boolean; restarts: number; state: string; reason?: string; }
export interface KubePodItem extends KubeTopologyPod {
  deleting?: boolean; ready_containers: number; total_containers: number; node?: string; pod_ip?: string;
  qos_class?: string; owner_kind?: string; owner_name?: string; containers: KubePodContainer[];
  init_containers?: KubePodContainer[]; cpu_millicores?: number; memory_bytes?: number; created_at?: string;
}
export interface KubeDeploymentItem extends KubeNamespacedItem { desired_replicas: number; ready_replicas: number; updated_replicas: number; available_replicas: number; strategy: string; images: string[]; }
export interface KubeStatefulSetItem extends KubeNamespacedItem { desired_replicas: number; ready_replicas: number; current_replicas: number; service_name?: string; images: string[]; }
export interface KubeDaemonSetItem extends KubeNamespacedItem { desired: number; current: number; ready: number; available: number; images: string[]; }
export interface KubeJobItem extends KubeNamespacedItem { status: string; completions: number; succeeded: number; active: number; failed: number; started_at?: string; finished_at?: string; }
export interface KubeCronJobItem extends KubeNamespacedItem { schedule: string; suspend: boolean; active: number; last_schedule_time?: string; }
export interface KubeServiceItem extends KubeNamespacedItem { type: string; cluster_ip?: string; external_ips?: string[]; ports: string[]; selector?: Record<string, string>; }
export interface KubeIngressItem extends KubeNamespacedItem { ingress_class?: string; hosts: string[]; backends: string[]; addresses?: string[]; tls: boolean; }
export interface KubeConfigMapItem extends KubeNamespacedItem { key_count: number; keys: string[]; }
export interface KubeSecretItem extends KubeConfigMapItem { secret_type: string; }
export interface KubePVCItem extends KubeNamespacedItem { status: string; capacity?: string; access_modes: string[]; storage_class?: string; volume_name?: string; }
export interface KubeNamespaceItem { name: string; status: string; labels?: Record<string, string>; created_at?: string; }
export interface KubeResourceList<T = Record<string, unknown>> { kind: KubeResourceKind; namespace?: string; metrics_available?: boolean; items: T[]; }
export interface KubeResourceDetail { kind: KubeResourceKind; namespace?: string; name: string; yaml: string; object: Record<string, unknown>; events: KubeEventItem[]; secret_redacted?: boolean; }
export interface KubeApplyItemResult { api_version: string; kind: string; namespace?: string; name: string; action: "created" | "updated" | "error"; dry_run?: boolean; error?: string; }
export interface KubePodLogsResponse { lines: string[]; truncated: boolean; }

const k8sPath = (ws: string, cid: string, suffix: string, q?: QueryParams) =>
  workspacePath(ws, withQuery(`/clusters/${encodeSegment(cid)}/k8s${suffix}`, q));
type KubeTarget = { kind: KubeResourceKind; namespace?: string; name: string };
type KubePodLogsTarget = { namespace: string; pod: string; container?: string; tail?: number; previous?: boolean; timestamps?: boolean };

export const getKubeSummary = (c: ClientConfig, ws: string, cid: string, s?: AbortSignal) => getJson<KubeClusterSummary>(c, k8sPath(ws, cid, "/summary"), s);
export const listKubeResources = <T = Record<string, unknown>>(
  c: ClientConfig, ws: string, cid: string, kind: KubeResourceKind,
  o?: { namespace?: string; labelSelector?: string; fieldSelector?: string; signal?: AbortSignal },
) => getJson<KubeResourceList<T>>(c, k8sPath(ws, cid, `/resources/${encodeSegment(kind)}`, {
  namespace: o?.namespace && o.namespace !== "_all" ? o.namespace : undefined, label_selector: o?.labelSelector, field_selector: o?.fieldSelector,
}), o?.signal);
export const getKubeResource = (c: ClientConfig, ws: string, cid: string, target: KubeTarget, s?: AbortSignal) => getJson<KubeResourceDetail>(c, k8sPath(ws, cid, "/resource", target), s);
export const updateKubeResource = (c: ClientConfig, ws: string, cid: string, body: KubeTarget & { yaml: string }) => putJson<KubeResourceDetail>(c, k8sPath(ws, cid, "/resource"), body);
export const deleteKubeResource = (c: ClientConfig, ws: string, cid: string, target: KubeTarget) => deleteJson<void>(c, k8sPath(ws, cid, "/resource", target));
export const applyKubeYAML = (c: ClientConfig, ws: string, cid: string, body: { yaml: string; default_namespace?: string; dry_run?: boolean }) =>
  postJson<{ results: KubeApplyItemResult[] }>(c, k8sPath(ws, cid, "/apply"), body);
export const scaleKubeWorkload = (c: ClientConfig, ws: string, cid: string, body: { kind: "deployments" | "statefulsets"; namespace: string; name: string; replicas: number }) =>
  postJson<{ ok: boolean }>(c, k8sPath(ws, cid, "/workloads/scale"), body);
export const restartKubeWorkload = (c: ClientConfig, ws: string, cid: string, body: { kind: "deployments" | "statefulsets" | "daemonsets"; namespace: string; name: string }) =>
  postJson<{ ok: boolean }>(c, k8sPath(ws, cid, "/workloads/restart"), body);
export const cordonKubeNode = (c: ClientConfig, ws: string, cid: string, body: { node_name: string; unschedulable: boolean }) =>
  postJson<{ ok: boolean }>(c, k8sPath(ws, cid, "/nodes/cordon"), body);
export const createKubeNamespace = (c: ClientConfig, ws: string, cid: string, body: { name: string; labels?: Record<string, string> }) =>
  postJson<KubeNamespaceItem>(c, k8sPath(ws, cid, "/namespaces"), body);
export const triggerKubeCronJob = (c: ClientConfig, ws: string, cid: string, body: { namespace: string; name: string }) =>
  postJson<KubeJobItem>(c, k8sPath(ws, cid, "/cronjobs/trigger"), body);

const podLogsPath = (ws: string, cid: string, t: KubePodLogsTarget, follow?: boolean) =>
  k8sPath(ws, cid, `/pods/${encodeSegment(t.namespace)}/${encodeSegment(t.pod)}/logs`, {
    follow: follow || undefined, container: t.container, tail: positiveInt(t.tail),
    previous: t.previous ? true : undefined, timestamps: t.timestamps === false ? false : undefined,
  });
export const getKubePodLogs = (c: ClientConfig, ws: string, cid: string, t: KubePodLogsTarget, s?: AbortSignal) => getJson<KubePodLogsResponse>(c, podLogsPath(ws, cid, t), s);
export const kubePodLogsStreamUrl = (c: ClientConfig, ws: string, cid: string, t: Omit<KubePodLogsTarget, "previous">): string => {
  const path = podLogsPath(ws, cid, t, true), root = baseUrl(c);
  return root ? `${root}${path}` : path;
};

const EVENT_KIND_TO_RESOURCE = new Map<string, KubeResourceKind>([
  ["pod", "pods"], ["deployment", "deployments"], ["statefulset", "statefulsets"], ["daemonset", "daemonsets"],
  ["job", "jobs"], ["cronjob", "cronjobs"], ["service", "services"], ["ingress", "ingresses"],
  ["configmap", "configmaps"], ["secret", "secrets"], ["persistentvolumeclaim", "pvcs"], ["node", "nodes"], ["namespace", "namespaces"],
]);
export const mapEventKindToResource = (kind: string): KubeResourceKind | null => EVENT_KIND_TO_RESOURCE.get(kind.toLowerCase()) ?? null;
export const formatKubeCpu = (mc?: number | null): string =>
  mc == null || Number.isNaN(mc) ? "—" : mc >= 1000 ? `${Number.isInteger(mc / 1000) ? mc / 1000 : (mc / 1000).toFixed(1)}C` : `${Math.round(mc)}m`;
export function formatKubeMemory(bytes?: number | null): string {
  if (bytes == null || Number.isNaN(bytes) || bytes <= 0) return "—";
  const gib = bytes / 1024 ** 3;
  if (gib >= 1) return `${gib >= 10 ? gib.toFixed(1) : gib.toFixed(2)} GiB`;
  const mib = bytes / 1024 ** 2;
  return mib >= 1 ? `${Math.round(mib)} MiB` : `${Math.round(bytes / 1024)} KiB`;
}
