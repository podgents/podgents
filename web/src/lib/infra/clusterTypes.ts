/** Cluster, node, support-matrix, and infrastructure operation contract types and helpers. */

export interface SupportRange {
  min?: string;
  max?: string;
  os?: string;
  arch?: string;
  status: "supported" | "unsupported";
  detail?: string;
}

export interface DistributionSupport {
  id: string;
  name: string;
  versions: string[];
  default_version: string;
  ingress_classes: string[];
  default_ingress_class: string;
  supports_multi_control_plane: boolean;
  status: "supported" | "unsupported";
  detail?: string;
}

export interface SupportMatrix {
  kubernetes: SupportRange;
  machines: SupportRange;
  distributions?: DistributionSupport[];
  note: string;
}

export function isNodeJoinSupported(distribution?: string): boolean {
  const normalized = (distribution ?? "").trim().toLowerCase();
  return normalized === "k3s" || normalized === "rke2";
}

export type ClusterState =
  | "pending"
  | "installing"
  | "ready"
  | "degraded"
  | "unreachable"
  | "failed"
  | "detaching"
  | "detached"
  | "destroying"
  | "destroyed";

export interface ClusterConnectivity {
  state: "reachable" | "unreachable" | "stale" | "unknown";
  category?:
    | "connect_failed"
    | "auth_failed"
    | "credentials_missing"
    | "cluster_fault"
    | "capability_missing"
    | "version_unsupported"
    | "health_unknown";
  detail?: string;
  http_status?: number;
  checked_at?: string;
}

export interface ClusterCapability {
  name: string;
  required: boolean;
  state: "granted" | "denied" | "unknown";
  detail?: string;
}

export interface ClusterFailure {
  stage?: string;
  code?: string;
  message?: string;
  category?: string;
  at?: string;
}

export interface ClusterNode {
  id: string;
  cluster_id: string;
  name: string;
  role: "control_plane" | "worker";
  state: "joining" | "ready" | "not_ready" | "draining" | "drained" | "drain_failed" | "removing" | "removed";
  machine_id?: string | null;
  machine_daemon_state: "online" | "offline" | "unknown" | "revoked" | "not_registered";
  ready: boolean;
  schedulable: boolean;
  kubelet_version?: string;
  cpu_millicores?: number | null;
  memory_bytes?: number | null;
  pods?: number | null;
  last_observed_at?: string;
  observation?: Record<string, unknown>;
  version: number;
  created_at: string;
  updated_at: string;
  joined_at?: string;
  drained_at?: string;
  removed_at?: string;
}

export interface Cluster {
  id: string;
  name: string;
  origin: "adopted" | "created";
  state: ClusterState;
  api_server?: string;
  ca_cert_pem?: string;
  credential_configured?: boolean;
  credential_expires_at?: string;
  credential_state?: "valid" | "expiring" | "expired" | "unknown" | "missing";
  join_token_configured?: boolean;
  kubernetes_version?: string;
  distribution?: string;
  ingress_class?: string;
  ingress_mode?: "exclusive" | "shared" | "external";
  ingress_http_port?: number;
  ingress_https_port?: number;
  ingress_upstreams?: string[];
  support?: { state: "supported" | "unsupported" | "unknown"; detail?: string };
  capabilities?: Record<string, ClusterCapability>;
  connectivity?: ClusterConnectivity;
  last_error?: ClusterFailure;
  environment_ids?: string[];
  node_count?: number;
  ready_node_count?: number;
  nodes_observed_at?: string;
  machine_count?: number;
  nodes?: ClusterNode[];
  version: number;
  created_at: string;
  updated_at: string;
  detached_at?: string;
  destroyed_at?: string;
}

/** Reports whether the cluster's node counts reflect a live reachable observation. */
export function nodeCountsCurrent(cluster: Cluster): boolean {
  if (cluster.state !== "ready" && cluster.state !== "degraded") return false;
  const connectivity = cluster.connectivity;
  if (connectivity?.state !== "reachable") return false;
  return connectivity.category !== "cluster_fault";
}

/** Returns the last timestamp when the cluster's nodes were observed. */
export function nodeObservationAt(cluster: Cluster): string | undefined {
  return cluster.nodes_observed_at ?? cluster.connectivity?.checked_at;
}

export type OperationState = "queued" | "running" | "succeeded" | "failed" | "blocked" | "cancelled" | "unknown";

export type OperationKind =
  | "cluster.adopt"
  | "cluster.precheck"
  | "cluster.create"
  | "cluster.reconcile"
  | "cluster.detach"
  | "cluster.destroy"
  | "node.join"
  | "node.drain"
  | "node.remove"
  | "ingress.apply";

export interface OperationStep {
  id: string;
  name: string;
  seq: number;
  machine_id?: string | null;
  state: "queued" | "running" | "succeeded" | "failed" | "skipped" | "blocked";
  params?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: Record<string, unknown>;
  attempt: number;
  lease_expires_at?: string;
  started_at?: string;
  finished_at?: string;
}

export interface OperationLog {
  seq: number;
  at: string;
  level: "info" | "warn" | "error";
  stage?: string;
  message: string;
  attributes?: Record<string, unknown>;
}

export interface ClusterOperation {
  id: string;
  kind: OperationKind;
  state: OperationState;
  cluster_id?: string;
  node_id?: string;
  environment_id?: string;
  target?: Record<string, unknown>;
  plan?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: ClusterFailure;
  stage?: string;
  progress: number;
  attempt: number;
  steps?: OperationStep[];
  logs?: OperationLog[];
  created_at?: string;
  started_at?: string;
  finished_at?: string;
  updated_at?: string;
}

export interface PrecheckResult {
  operation: ClusterOperation;
  support?: SupportMatrix;
  plan?: Record<string, unknown>;
}

export const OPERATION_LABEL_KEY: Record<OperationKind, string> = {
  "cluster.adopt": "infra.op.adopt",
  "cluster.precheck": "infra.op.precheck",
  "cluster.create": "infra.op.create",
  "cluster.reconcile": "infra.op.reconcile",
  "cluster.detach": "infra.op.detach",
  "cluster.destroy": "infra.op.destroy",
  "node.join": "infra.op.nodeJoin",
  "node.drain": "infra.op.nodeDrain",
  "node.remove": "infra.op.nodeRemove",
  "ingress.apply": "infra.op.ingressApply",
};

export function isOperationTerminal(state: OperationState): boolean {
  return state === "succeeded" || state === "failed" || state === "blocked" || state === "cancelled" || state === "unknown";
}

export function isOperationRetryable(kind: OperationKind): boolean {
  return kind !== "cluster.adopt" && kind !== "cluster.detach";
}

export function isOperationCancellable(state: OperationState): boolean {
  return state === "queued" || state === "running" || state === "blocked" || state === "unknown";
}
