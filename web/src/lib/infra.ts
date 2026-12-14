import { request, type ClientConfig } from "./api";
import type { Machine, MachineTool } from "./catalog";

/**
 * Infrastructure, ingress and certificate contract.
 *
 * Fields match Cluster, ClusterNode and related types in `contracts/api/v1/openapi.yaml`;
 * ClusterOperation / Environment / IngressRoute / Certificate / SupportMatrix
 * the UI consumes only these fields and copies no server rules:
 * supported scope, dependency blocks, connection classes and gateway states come from the server.
 */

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
  /** When the cluster API last reported these nodes; older numbers are history, not current readiness. */
  nodes_observed_at?: string;
  machine_count?: number;
  nodes?: ClusterNode[];
  version: number;
  created_at: string;
  updated_at: string;
  detached_at?: string;
  destroyed_at?: string;
}

/**
 * Whether the node counts describe the cluster as it is now: a cluster that is not reachable, whose
 * observation has gone stale, or whose last answer carried a cluster fault never listed its nodes in
 * that observation, so it only has historical counts left.
 */
export function nodeCountsCurrent(cluster: Cluster): boolean {
  if (cluster.state !== "ready" && cluster.state !== "degraded") return false;
  const connectivity = cluster.connectivity;
  if (connectivity?.state !== "reachable") return false;
  return connectivity.category !== "cluster_fault";
}

/** When the cluster's nodes were last observed, used to date historical counts. */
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

export interface EnvironmentCluster {
  cluster_id: string;
  cluster_name?: string;
  cluster_state?: string;
  namespace: string;
  state: "active" | "detached";
  created_at?: string;
}

export interface Environment {
  id: string;
  name: string;
  description?: string;
  clusters: EnvironmentCluster[];
  cluster_ids: string[];
  namespace?: string;
  app_scope_count?: number;
  version: number;
  created_at?: string;
  updated_at?: string;
}

export interface DNSProviderField {
  key: string;
  label: string;
  secret: boolean;
  required: boolean;
}

export interface DNSProviderSpec {
  id: "cloudflare" | "alidns" | "dnspod";
  name: string;
  fields: DNSProviderField[];
}

export interface DNSCredential {
  id: string;
  name: string;
  provider: "cloudflare" | "alidns" | "dnspod";
  configured: boolean;
  bound_certificate_count: number;
  created_at?: string;
  updated_at?: string;
}

export interface Certificate {
  id: string;
  name: string;
  source?: "imported" | "acme";
  challenge_type?: "" | "dns01";
  acme_directory?: string;
  acme_email?: string;
  dns_credential_id?: string | null;
  dns_credential_name?: string;
  dns_provider?: string;
  auto_renew?: boolean;
  renew_before_days?: number;
  renewal_status?: "" | "idle" | "issuing" | "renewing" | "succeeded" | "failed";
  renewal_error?: string;
  renewal_attempts?: number;
  last_renewed_at?: string | null;
  last_renewal_attempt_at?: string | null;
  next_renewal_at?: string | null;
  last_sync_status?: "" | "pending" | "synced" | "partial" | "failed";
  last_sync_error?: string;
  last_synced_at?: string | null;
  subject?: string;
  issuer?: string;
  domains: string[];
  not_before?: string | null;
  not_after?: string | null;
  state: "valid" | "expiring" | "expired" | "not_yet_valid" | "pending" | "failed";
  fingerprint_sha256?: string;
  private_key_configured: boolean;
  bound_route_count?: number;
  created_at?: string;
  updated_at?: string;
}

export interface IngressLayer {
  state: string;
  detail?: string;
  addresses?: string[];
  http_status?: number;
  checked_at?: string;
}

export interface GatewayTarget {
  cluster_id?: string;
  cluster?: string;
  namespace?: string;
  ingress_name?: string;
  state: "synced" | "pending" | "failed";
  detail?: string;
  addresses?: string[];
  checked_at?: string;
}

export interface IngressStatus {
  state: "pending" | "ready" | "not_ready" | "stale";
  detail?: string;
  dns: IngressLayer;
  certificate: IngressLayer;
  gateway: IngressLayer;
  gateway_targets?: GatewayTarget[];
  connectivity: IngressLayer;
  checked_at?: string;
}

export interface IngressRoute {
  id: string;
  app_id: string;
  environment_id: string;
  host: string;
  path: string;
  path_type: "prefix" | "exact";
  service_port: number;
  priority: number;
  tls: boolean;
  certificate_id?: string;
  certificate?: Certificate;
  backend?: Record<string, unknown>;
  address?: string;
  dns_guidance?: string;
  status: IngressStatus;
  created_at?: string;
  updated_at?: string;
  version: number;
}

export interface AppEnvironmentScope {
  id?: string;
  app_id: string;
  environment_id: string;
  mode: "all" | "selected";
  cluster_ids: string[];
  pending?: {
    mode: "all" | "selected";
    cluster_ids: string[];
    saved_at?: string;
    saved_by?: string;
    version?: number;
  } | null;
  effective?: {
    mode: "all" | "selected";
    cluster_ids: string[];
    saved_at?: string;
    version?: number;
    release_id?: string;
  } | null;
  deltas: { add: string[]; exit: string[]; detail?: string };
  version?: number;
  updated_at?: string;
}

export interface DeploymentTarget {
  id: string;
  app_id: string;
  environment_id: string;
  cluster_id: string;
  state: "pending" | "deploying" | "verifying" | "succeeded" | "failed" | "unknown" | "exited";
  workload?: Record<string, unknown>;
  last_release_id?: string;
  updated_at?: string;
  exited_at?: string;
}

export interface DependencyItem {
  kind: string;
  id: string;
  name: string;
  state: string;
  detail?: string;
}

export interface DependencyCheck {
  name: string;
  state: "ok" | "blocked" | "unavailable";
  detail?: string;
  items: DependencyItem[];
}

export interface ConnectToken {
  token: string;
  expires_at: string;
  /** Install session used to read the real connection result; never assume success when absent. */
  session_id?: string;
  install_command: string;
  /** Bootstrap script URL (no secrets), supplied by the server, never assembled client-side. */
  installer_url?: string;
  /** Installable `os/arch` set; no platform claim is shown when absent. */
  platforms?: string[];
  artifacts?: { version: string; manifest_url: string };
}

/**
 * Install session (`GET /api/v1/install/sessions/{session_id}`).
 *
 * `state`, `stage` and `failure` are server-derived enums the page only consumes.
 * `machine_state` reuses the server's `last_seen_at` plus `offline_after` decision.
 */
export type InstallSessionState = "pending" | "reused" | "enrolled" | "revoked" | "expired";

export type InstallStage =
  | "started"
  | "manifest_ok"
  | "downloaded"
  | "installed"
  | "service_started"
  | "reused_existing"
  | "failed";

export type InstallFailureStage = "download" | "verify" | "install" | "service" | "enroll";

export interface InstallSession {
  session_id: string;
  expires_at: string;
  state: InstallSessionState;
  machine_id: string | null;
  machine_state: "unknown" | "online" | "offline" | null;
  last_seen_at: string | null;
  stage: InstallStage | null;
  failure: { stage: InstallFailureStage | string; reason: string } | null;
  artifacts_version?: string | null;
}

interface PrecheckInput {
  machines: { machine_id: string; role: "control_plane" | "worker" }[];
  distribution?: string;
  kubernetes_version: string;
  pod_cidr?: string;
  service_cidr?: string;
  ingress_class?: string;
  ingress_mode?: "exclusive" | "shared" | "external";
  ingress_http_port?: number;
  ingress_https_port?: number;
  mirror?: string;
}

export interface PrecheckResult {
  operation: ClusterOperation;
  support?: SupportMatrix;
  plan?: Record<string, unknown>;
}

interface AdoptClusterInput {
  source: "adopted";
  name: string;
  api_server: string;
  ca_cert_pem?: string;
  credential?: string;
  ingress_class?: string;
}

interface CreateClusterInput {
  source: "created";
  name: string;
  precheck_id: string;
  api_server?: string;
}

interface IngressInput {
  app_id: string;
  environment_id: string;
  host: string;
  path?: string;
  path_type?: "prefix" | "exact";
  service_port: number;
  priority?: number;
  tls?: boolean;
  certificate_id?: string;
  backend?: { service_name?: string; service_port?: number };
}

function workspacePath(workspaceId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

// Machines

export function createConnectToken(config: ClientConfig, workspaceId: string) {
  return request<ConnectToken>(config, workspacePath(workspaceId, "/machines/connect-tokens"), { method: "POST" });
}

/** Summary of one desktop device owned by the caller in a workspace. */
export interface LocalRuntimeDevice {
  id: string;
  name: string;
  hostname?: string;
  os: string;
  arch: string;
  daemon_state: "online" | "offline" | "unknown" | string;
  revocation_reason?: string;
  last_seen_at?: string;
  revoked_at?: string;
}

/** Active standalone Daemon registered on the same physical computer in the current workspace. */
export interface StandaloneMachine {
  id: string;
  name: string;
  hostname?: string;
  daemon_version?: string;
  daemon_state: "online" | "offline" | "unknown" | string;
  last_seen_at?: string;
}

/** Control-plane enrollment/revocation state of the caller's desktop local runtime in one workspace. */
export interface ServerLocalRuntimeStatus {
  state: "active" | "none" | "disconnected" | "admin_revoked" | "restored";
  machine_id?: string;
  revoked_at?: string;
  devices?: LocalRuntimeDevice[];
  standalone_machine?: StandaloneMachine;
}

export interface LocalRuntimeTargetOptions {
  machineId?: string;
  deviceId?: string;
  signal?: AbortSignal;
}

function localRuntimeQuery(target?: { machineId?: string; deviceId?: string }): string {
  if (!target) return "";
  const params = new URLSearchParams();
  if (target.machineId) params.set("machine_id", target.machineId);
  if (target.deviceId) params.set("device_id", target.deviceId);
  const query = params.toString();
  return query ? `?${query}` : "";
}

export function getLocalRuntimeStatus(
  config: ClientConfig,
  workspaceId: string,
  options?: LocalRuntimeTargetOptions | AbortSignal,
) {
  const opts = options instanceof AbortSignal ? { signal: options } : options;
  return request<ServerLocalRuntimeStatus>(
    config,
    workspacePath(workspaceId, `/machines/local-runtime${localRuntimeQuery(opts)}`),
    { signal: opts?.signal },
  );
}

/** One-time token that lets the desktop app enroll its bundled Daemon as this user's local runtime. */
export interface LocalRuntimeToken {
  token: string;
  expires_at: string;
  session_id?: string;
}

export function createLocalRuntimeToken(
  config: ClientConfig,
  workspaceId: string,
  target?: { machineId?: string; deviceId?: string },
) {
  const body: Record<string, string> = {};
  if (target?.machineId) body.machine_id = target.machineId;
  if (target?.deviceId) body.device_id = target.deviceId;
  return request<LocalRuntimeToken>(config, workspacePath(workspaceId, "/machines/local-runtime/connect-tokens"), {
    method: "POST",
    ...(Object.keys(body).length > 0 ? { body } : {}),
  });
}

export function disconnectLocalRuntime(
  config: ClientConfig,
  workspaceId: string,
  target?: string | { machineId?: string; deviceId?: string },
) {
  const normalized = typeof target === "string" ? { machineId: target } : target;
  const query = localRuntimeQuery(normalized);
  return request<ServerLocalRuntimeStatus>(config, workspacePath(workspaceId, `/machines/local-runtime${query}`), {
    method: "DELETE",
  });
}

/** Real session state; only `machine_id` with `machine_state=online` means connected. */
export function getInstallSession(config: ClientConfig, sessionId: string, signal?: AbortSignal) {
  return request<InstallSession>(config, `/api/v1/install/sessions/${encodeURIComponent(sessionId)}`, { signal });
}

/** Changes the display name only; hostname, machine and cluster node stay unchanged. */
export function renameMachine(config: ClientConfig, workspaceId: string, machineId: string, name: string) {
  return request<{ machine_id: string; name: string; version: number }>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}`),
    { method: "PATCH", body: { name } },
  );
}

export function revokeMachine(config: ClientConfig, workspaceId: string, machineId: string) {
  return request<{ machine_id: string; state: "revoked"; detail: string }>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}`),
    { method: "DELETE" },
  );
}

export function restoreMachine(config: ClientConfig, workspaceId: string, machineId: string) {
  return request<{ machine_id: string; state: "restored"; detail: string }>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}/restore`),
    { method: "POST" },
  );
}

// Clusters

export function getSupportMatrix(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<SupportMatrix>(config, workspacePath(workspaceId, "/infra/support-matrix"), { signal });
}

export function listClusters(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Cluster[]>(config, workspacePath(workspaceId, "/clusters"), { signal });
}

export function precheckCluster(config: ClientConfig, workspaceId: string, body: PrecheckInput) {
  return request<PrecheckResult>(config, workspacePath(workspaceId, "/clusters/prechecks"), { method: "POST", body });
}

export function adoptCluster(config: ClientConfig, workspaceId: string, body: AdoptClusterInput) {
  return request<{ cluster: Cluster; operation: ClusterOperation }>(config, workspacePath(workspaceId, "/clusters"), {
    method: "POST",
    body,
  });
}

export function createCluster(config: ClientConfig, workspaceId: string, body: CreateClusterInput) {
  return request<{ cluster: Cluster; operation: ClusterOperation }>(config, workspacePath(workspaceId, "/clusters"), {
    method: "POST",
    body,
  });
}

export function reconnectCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return request<Cluster>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/connectivity-checks`),
    { method: "POST" },
  );
}

/**
 * Reconciling permissions is limited to platform-built clusters and returns a 202 operation;
 * poll `GET /infra-operations/{id}` because 202 is not success.
 */
export function reconcileCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return request<ClusterOperation>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/reconcile`),
    { method: "POST" },
  );
}

export function rotateClusterCredential(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  credential: string,
  caCertPem?: string,
) {
  return request<Cluster>(config, workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/credential`), {
    method: "PUT",
    body: {
      credential,
      ...(caCertPem ? { ca_cert_pem: caCertPem } : {}),
    },
  });
}

export function detachCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return request<{ cluster: Cluster; operation: ClusterOperation }>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/detach`),
    { method: "POST" },
  );
}

export function destroyCluster(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { confirm_name: string; acknowledge_downtime: boolean; target_node_ids: string[] },
) {
  return request<{ cluster: Cluster; operation: ClusterOperation }>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/destroy`),
    { method: "POST", body },
  );
}

// Nodes

export function listNodes(config: ClientConfig, workspaceId: string, clusterId: string, signal?: AbortSignal) {
  return request<ClusterNode[]>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/nodes`),
    { signal },
  );
}

export function joinNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { machine_id: string; role?: "control_plane" | "worker"; join_token?: string },
) {
  return request<{ node: ClusterNode; operation: ClusterOperation }>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/nodes`),
    { method: "POST", body },
  );
}

export function drainNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  nodeId: string,
  body: { acknowledge_workloads: boolean; timeout_seconds?: number },
) {
  return request<ClusterOperation>(
    config,
    workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/nodes/${encodeURIComponent(nodeId)}/drain`),
    { method: "POST", body },
  );
}

export function removeNode(config: ClientConfig, workspaceId: string, clusterId: string, nodeId: string) {
  return request<{
    node: ClusterNode;
    operation: ClusterOperation;
    external_removed: boolean;
    detail?: string;
  }>(config, workspacePath(workspaceId, `/clusters/${encodeURIComponent(clusterId)}/nodes/${encodeURIComponent(nodeId)}/remove`), {
    method: "POST",
  });
}

// Operations

export function listOperations(config: ClientConfig, workspaceId: string, clusterId?: string, signal?: AbortSignal) {
  const query = clusterId ? `?cluster_id=${encodeURIComponent(clusterId)}` : "";
  return request<ClusterOperation[]>(config, workspacePath(workspaceId, `/infra-operations${query}`), { signal });
}

export function getOperation(config: ClientConfig, workspaceId: string, operationId: string, signal?: AbortSignal) {
  return request<ClusterOperation>(
    config,
    workspacePath(workspaceId, `/infra-operations/${encodeURIComponent(operationId)}`),
    { signal },
  );
}

export function retryOperation(config: ClientConfig, workspaceId: string, operationId: string) {
  return request<ClusterOperation>(
    config,
    workspacePath(workspaceId, `/infra-operations/${encodeURIComponent(operationId)}/retry`),
    { method: "POST" },
  );
}

export function cancelOperation(config: ClientConfig, workspaceId: string, operationId: string) {
  return request<ClusterOperation>(
    config,
    workspacePath(workspaceId, `/infra-operations/${encodeURIComponent(operationId)}/cancel`),
    { method: "POST" },
  );
}

// Environments and scopes

export function listEnvironments(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Environment[]>(config, workspacePath(workspaceId, "/environments"), { signal });
}

export function createEnvironment(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; description?: string; clusters?: { cluster_id: string; namespace?: string }[] },
) {
  return request<Environment>(config, workspacePath(workspaceId, "/environments"), { method: "POST", body });
}

export function updateEnvironment(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  body: { name: string; description?: string },
) {
  return request<Environment>(config, workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}`), {
    method: "PATCH",
    body,
  });
}

export function deleteEnvironment(config: ClientConfig, workspaceId: string, environmentId: string) {
  return request<void>(config, workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}`), {
    method: "DELETE",
  });
}

export function addEnvironmentCluster(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  body: { cluster_id: string; namespace?: string },
) {
  return request<Environment>(
    config,
    workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}/clusters`),
    { method: "POST", body },
  );
}

export function removeEnvironmentCluster(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  clusterId: string,
) {
  return request<Environment>(
    config,
    workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}/clusters/${encodeURIComponent(clusterId)}`),
    { method: "DELETE" },
  );
}

export function listEnvironmentScopes(config: ClientConfig, workspaceId: string, environmentId: string, signal?: AbortSignal) {
  return request<AppEnvironmentScope[]>(
    config,
    workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}/scopes`),
    { signal },
  );
}

export function deleteAppEnvironmentScope(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
) {
  return request<void>(
    config,
    workspacePath(workspaceId, `/apps/${encodeURIComponent(appId)}/environments/${encodeURIComponent(environmentId)}/scope`),
    { method: "DELETE" },
  );
}

export function listDeploymentTargets(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return request<DeploymentTarget[]>(
    config,
    workspacePath(workspaceId, `/environments/${encodeURIComponent(environmentId)}/deployment-targets`),
    { signal },
  );
}

// Ingress

export function listIngresses(
  config: ClientConfig,
  workspaceId: string,
  filters: { appId?: string; environmentId?: string } = {},
  signal?: AbortSignal,
) {
  const query = new URLSearchParams();
  if (filters.appId) query.set("app_id", filters.appId);
  if (filters.environmentId) query.set("environment_id", filters.environmentId);
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return request<IngressRoute[]>(config, workspacePath(workspaceId, `/ingresses${suffix}`), { signal });
}

export function createIngress(config: ClientConfig, workspaceId: string, body: IngressInput) {
  return request<IngressRoute>(config, workspacePath(workspaceId, "/ingresses"), { method: "POST", body });
}

export function updateIngress(config: ClientConfig, workspaceId: string, ingressId: string, body: IngressInput) {
  return request<IngressRoute>(config, workspacePath(workspaceId, `/ingresses/${encodeURIComponent(ingressId)}`), {
    method: "PATCH",
    body,
  });
}

export function deleteIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return request<void>(config, workspacePath(workspaceId, `/ingresses/${encodeURIComponent(ingressId)}`), {
    method: "DELETE",
  });
}

export function verifyIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return request<IngressRoute>(
    config,
    workspacePath(workspaceId, `/ingresses/${encodeURIComponent(ingressId)}/verify`),
    { method: "POST" },
  );
}

export function applyIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return request<{ ingress: IngressRoute; operation: ClusterOperation }>(
    config,
    workspacePath(workspaceId, `/ingresses/${encodeURIComponent(ingressId)}/apply`),
    { method: "POST" },
  );
}

// DNS Providers & Credentials

export function listDNSProviders(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<DNSProviderSpec[]>(config, workspacePath(workspaceId, "/dns-providers"), { signal });
}

export function listDNSCredentials(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<DNSCredential[]>(config, workspacePath(workspaceId, "/dns-credentials"), { signal });
}

export function createDNSCredential(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; provider: string; credentials: Record<string, string> },
) {
  return request<DNSCredential>(config, workspacePath(workspaceId, "/dns-credentials"), { method: "POST", body });
}

export function updateDNSCredential(
  config: ClientConfig,
  workspaceId: string,
  credentialId: string,
  body: { name?: string; credentials?: Record<string, string> },
) {
  return request<DNSCredential>(
    config,
    workspacePath(workspaceId, `/dns-credentials/${encodeURIComponent(credentialId)}`),
    { method: "PATCH", body },
  );
}

export function deleteDNSCredential(config: ClientConfig, workspaceId: string, credentialId: string) {
  return request<void>(
    config,
    workspacePath(workspaceId, `/dns-credentials/${encodeURIComponent(credentialId)}`),
    { method: "DELETE" },
  );
}

// Certificates

export function listCertificates(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Certificate[]>(config, workspacePath(workspaceId, "/certificates"), { signal });
}

export function importCertificate(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; certificate_pem: string; private_key_pem: string },
) {
  return request<Certificate>(config, workspacePath(workspaceId, "/certificates"), { method: "POST", body });
}

export function issueCertificate(
  config: ClientConfig,
  workspaceId: string,
  body: {
    name: string;
    domains: string[];
    dns_credential_id: string;
    acme_directory?: string;
    acme_email?: string;
    auto_renew?: boolean;
    renew_before_days?: number;
  },
) {
  return request<Certificate>(config, workspacePath(workspaceId, "/certificates/issue"), { method: "POST", body });
}

export function updateCertificate(
  config: ClientConfig,
  workspaceId: string,
  certificateId: string,
  body: {
    dns_credential_id?: string;
    acme_email?: string;
    auto_renew?: boolean;
    renew_before_days?: number;
  },
) {
  return request<Certificate>(
    config,
    workspacePath(workspaceId, `/certificates/${encodeURIComponent(certificateId)}`),
    { method: "PATCH", body },
  );
}

export function renewCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return request<Certificate>(
    config,
    workspacePath(workspaceId, `/certificates/${encodeURIComponent(certificateId)}/renew`),
    { method: "POST" },
  );
}

export function syncCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return request<Certificate>(
    config,
    workspacePath(workspaceId, `/certificates/${encodeURIComponent(certificateId)}/sync`),
    { method: "POST" },
  );
}

export function deleteCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return request<void>(config, workspacePath(workspaceId, `/certificates/${encodeURIComponent(certificateId)}`), {
    method: "DELETE",
  });
}

// Display helpers (no business decisions)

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

export type { Machine, MachineTool };

// Daemon updates

export type MachineUpdateSkipReason =
  | "already_at_target"
  | "policy_off_requires_force"
  | "no_update_capability"
  | "update_in_flight"
  | "host_peer_selected"
  | "machine_revoked"
  | "target_not_newer"
  | "artifact_unavailable";

export interface MachineUpdateTarget {
  machine_id: string;
  name: string;
  accepted: boolean;
  skipped?: MachineUpdateSkipReason;
}

export interface MachineUpdateOperation {
  id: string;
  workspace_id: string;
  target_version: string;
  state: "running" | "succeeded" | "partial" | "failed" | "canceled";
  machine_total: number;
  forced: boolean;
  created_at: string;
  updated_at: string;
  machines?: {
    machine_id: string;
    name: string;
    daemon_version?: string;
    desired_daemon_version?: string;
    update_state: string;
    update_error_code?: string;
    update_attempts: number;
    update_requested_at?: string;
    update_completed_at?: string;
  }[];
}

interface MachineUpdateResponse {
  operation: MachineUpdateOperation;
  targets: MachineUpdateTarget[];
}

/**
 * Writes the desired version, for one machine or a batch.
 *
 * Declarative: offline machines converge when they return, so the page need not stay open;
 * `force` overrides a machine's auto-update policy and is marked as forced in the result.
 */
export function requestMachineUpdate(
  config: ClientConfig,
  workspaceId: string,
  body: { machine_ids?: string[]; all?: boolean; target_version?: string; force?: boolean },
) {
  return request<MachineUpdateResponse>(config, workspacePath(workspaceId, "/machines/updates"), {
    method: "POST",
    body,
  });
}

export function getMachineUpdate(config: ClientConfig, workspaceId: string, operationId: string, signal?: AbortSignal) {
  return request<MachineUpdateOperation>(
    config,
    workspacePath(workspaceId, `/machines/updates/${encodeURIComponent(operationId)}`),
    { signal },
  );
}
interface MachineUpdateTargetInfo {
  target_version: string;
  min_daemon_version?: string;
  artifact_available: boolean;
}

/** Daemon target for this workspace; `artifact_available=false` when no artifact source is configured. */
export function getMachineUpdateTarget(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<MachineUpdateTargetInfo>(config, workspacePath(workspaceId, "/machines/update-target"), { signal });
}
