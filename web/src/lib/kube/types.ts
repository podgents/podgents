/** Live Kubernetes workbench resource, topology, and log contract types. */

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
