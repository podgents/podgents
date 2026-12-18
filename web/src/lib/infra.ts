import { createWorkspaceResourceClient, deleteJson, encodeSegment, getJson, postJson, putJson, wsDel, wsGet, type ClientConfig } from "./api";
import type { Machine, MachineTool } from "./catalog";

export type { Machine, MachineTool };

/** Machines, clusters, nodes, operations, environments, ingresses, DNS credentials, and certificates. */

export interface SupportRange { min?: string; max?: string; os?: string; arch?: string; status: "supported" | "unsupported"; detail?: string; }
export interface DistributionSupport { id: string; name: string; versions: string[]; default_version: string; ingress_classes: string[]; default_ingress_class: string; supports_multi_control_plane: boolean; status: "supported" | "unsupported"; detail?: string; }
export interface SupportMatrix { kubernetes: SupportRange; machines: SupportRange; distributions?: DistributionSupport[]; note: string; }
export const isNodeJoinSupported = (d?: string): boolean => { const n = (d ?? "").trim().toLowerCase(); return n === "k3s" || n === "rke2"; };

export type ClusterState = "pending" | "installing" | "ready" | "degraded" | "unreachable" | "failed" | "detaching" | "detached" | "destroying" | "destroyed";
export interface ClusterConnectivity { state: "reachable" | "unreachable" | "stale" | "unknown"; category?: "connect_failed" | "auth_failed" | "credentials_missing" | "cluster_fault" | "capability_missing" | "version_unsupported" | "health_unknown"; detail?: string; http_status?: number; checked_at?: string; }
export interface ClusterCapability { name: string; required: boolean; state: "granted" | "denied" | "unknown"; detail?: string; }
export interface ClusterFailure { stage?: string; code?: string; message?: string; category?: string; at?: string; }
export interface ClusterNode {
  id: string; cluster_id: string; name: string; role: "control_plane" | "worker";
  state: "joining" | "ready" | "not_ready" | "draining" | "drained" | "drain_failed" | "removing" | "removed";
  machine_id?: string | null; machine_daemon_state: "online" | "offline" | "unknown" | "revoked" | "not_registered";
  ready: boolean; schedulable: boolean; kubelet_version?: string; cpu_millicores?: number | null; memory_bytes?: number | null;
  pods?: number | null; last_observed_at?: string; observation?: Record<string, unknown>; version: number;
  created_at: string; updated_at: string; joined_at?: string; drained_at?: string; removed_at?: string;
}
export interface Cluster {
  id: string; name: string; origin: "adopted" | "created"; state: ClusterState; api_server?: string; ca_cert_pem?: string;
  credential_configured?: boolean; credential_expires_at?: string; credential_state?: "valid" | "expiring" | "expired" | "unknown" | "missing";
  join_token_configured?: boolean; kubernetes_version?: string; distribution?: string; ingress_class?: string;
  ingress_mode?: "exclusive" | "shared" | "external"; ingress_http_port?: number; ingress_https_port?: number; ingress_upstreams?: string[];
  support?: { state: "supported" | "unsupported" | "unknown"; detail?: string }; capabilities?: Record<string, ClusterCapability>;
  connectivity?: ClusterConnectivity; last_error?: ClusterFailure; environment_ids?: string[]; node_count?: number;
  ready_node_count?: number; nodes_observed_at?: string; machine_count?: number; nodes?: ClusterNode[]; version: number;
  created_at: string; updated_at: string; detached_at?: string; destroyed_at?: string;
}
export const nodeCountsCurrent = (c: Cluster): boolean => (c.state === "ready" || c.state === "degraded") && c.connectivity?.state === "reachable" && c.connectivity.category !== "cluster_fault";
export const nodeObservationAt = (c: Cluster): string | undefined => c.nodes_observed_at ?? c.connectivity?.checked_at;

export type OperationState = "queued" | "running" | "succeeded" | "failed" | "blocked" | "cancelled" | "unknown";
export type OperationKind = "cluster.adopt" | "cluster.precheck" | "cluster.create" | "cluster.reconcile" | "cluster.detach" | "cluster.destroy" | "node.join" | "node.drain" | "node.remove" | "ingress.apply";
export interface OperationStep { id: string; name: string; seq: number; machine_id?: string | null; state: "queued" | "running" | "succeeded" | "failed" | "skipped" | "blocked"; params?: Record<string, unknown>; result?: Record<string, unknown>; error?: Record<string, unknown>; attempt: number; lease_expires_at?: string; started_at?: string; finished_at?: string; }
export interface OperationLog { seq: number; at: string; level: "info" | "warn" | "error"; stage?: string; message: string; attributes?: Record<string, unknown>; }
export interface ClusterOperation { id: string; kind: OperationKind; state: OperationState; cluster_id?: string; node_id?: string; environment_id?: string; target?: Record<string, unknown>; plan?: Record<string, unknown>; result?: Record<string, unknown>; error?: ClusterFailure; stage?: string; progress: number; attempt: number; steps?: OperationStep[]; logs?: OperationLog[]; created_at?: string; started_at?: string; finished_at?: string; updated_at?: string; }
export interface PrecheckResult { operation: ClusterOperation; support?: SupportMatrix; plan?: Record<string, unknown>; }
export const OPERATION_LABEL_KEY: Record<OperationKind, string> = {
  "cluster.adopt": "infra.op.adopt", "cluster.precheck": "infra.op.precheck", "cluster.create": "infra.op.create", "cluster.reconcile": "infra.op.reconcile",
  "cluster.detach": "infra.op.detach", "cluster.destroy": "infra.op.destroy", "node.join": "infra.op.nodeJoin", "node.drain": "infra.op.nodeDrain", "node.remove": "infra.op.nodeRemove", "ingress.apply": "infra.op.ingressApply",
};
export const isOperationTerminal = (s: OperationState): boolean => s !== "queued" && s !== "running";
export const isOperationRetryable = (k: OperationKind): boolean => k !== "cluster.adopt" && k !== "cluster.detach";
export const isOperationCancellable = (s: OperationState): boolean => s === "queued" || s === "running" || s === "blocked" || s === "unknown";

export interface EnvironmentCluster { cluster_id: string; cluster_name?: string; cluster_state?: string; namespace: string; state: "active" | "detached"; created_at?: string; }
export interface Environment { id: string; name: string; description?: string; clusters: EnvironmentCluster[]; cluster_ids: string[]; namespace?: string; app_scope_count?: number; version: number; created_at?: string; updated_at?: string; }
export interface DNSProviderField { key: string; label: string; secret: boolean; required: boolean; }
export interface DNSProviderSpec { id: "cloudflare" | "alidns" | "dnspod"; name: string; fields: DNSProviderField[]; }
export interface DNSCredential { id: string; name: string; provider: "cloudflare" | "alidns" | "dnspod"; configured: boolean; bound_certificate_count: number; created_at?: string; updated_at?: string; }
export interface Certificate {
  id: string; name: string; source?: "imported" | "acme"; challenge_type?: "" | "dns01"; acme_directory?: string; acme_email?: string;
  dns_credential_id?: string | null; dns_credential_name?: string; dns_provider?: string; auto_renew?: boolean; renew_before_days?: number;
  renewal_status?: "" | "idle" | "issuing" | "renewing" | "succeeded" | "failed"; renewal_error?: string; renewal_attempts?: number;
  last_renewed_at?: string | null; last_renewal_attempt_at?: string | null; next_renewal_at?: string | null;
  last_sync_status?: "" | "pending" | "synced" | "partial" | "failed"; last_sync_error?: string; last_synced_at?: string | null;
  subject?: string; issuer?: string; domains: string[]; not_before?: string | null; not_after?: string | null;
  state: "valid" | "expiring" | "expired" | "not_yet_valid" | "pending" | "failed"; fingerprint_sha256?: string;
  private_key_configured: boolean; bound_route_count?: number; created_at?: string; updated_at?: string;
}
export interface IngressLayer { state: string; detail?: string; addresses?: string[]; http_status?: number; checked_at?: string; }
export interface GatewayTarget { cluster_id?: string; cluster?: string; namespace?: string; ingress_name?: string; state: "synced" | "pending" | "failed"; detail?: string; addresses?: string[]; checked_at?: string; }
export interface IngressStatus { state: "pending" | "ready" | "not_ready" | "stale"; detail?: string; dns: IngressLayer; certificate: IngressLayer; gateway: IngressLayer; gateway_targets?: GatewayTarget[]; connectivity: IngressLayer; checked_at?: string; }
export interface IngressRoute { id: string; app_id: string; environment_id: string; host: string; path: string; path_type: "prefix" | "exact"; service_port: number; priority: number; tls: boolean; certificate_id?: string; certificate?: Certificate; backend?: Record<string, unknown>; address?: string; dns_guidance?: string; status: IngressStatus; created_at?: string; updated_at?: string; version: number; }
type ScopeSelection = { mode: "all" | "selected"; cluster_ids: string[]; saved_at?: string; version?: number };
export interface AppEnvironmentScope { id?: string; app_id: string; environment_id: string; mode: "all" | "selected"; cluster_ids: string[]; pending?: (ScopeSelection & { saved_by?: string }) | null; effective?: (ScopeSelection & { release_id?: string }) | null; deltas: { add: string[]; exit: string[]; detail?: string }; version?: number; updated_at?: string; }
export interface DeploymentTarget { id: string; app_id: string; environment_id: string; cluster_id: string; state: "pending" | "deploying" | "verifying" | "succeeded" | "failed" | "unknown" | "exited"; workload?: Record<string, unknown>; last_release_id?: string; updated_at?: string; exited_at?: string; }
export interface DependencyItem { kind: string; id: string; name: string; state: string; detail?: string; }
export interface DependencyCheck { name: string; state: "ok" | "blocked" | "unavailable"; detail?: string; items: DependencyItem[]; }

export interface ConnectToken { token: string; expires_at: string; session_id?: string; install_command: string; installer_url?: string; platforms?: string[]; artifacts?: { version: string; manifest_url: string }; }
export type InstallSessionState = "pending" | "reused" | "enrolled" | "revoked" | "expired";
export type InstallStage = "started" | "manifest_ok" | "downloaded" | "installed" | "service_started" | "reused_existing" | "failed";
export type InstallFailureStage = "download" | "verify" | "install" | "service" | "enroll";
export interface InstallSession { session_id: string; expires_at: string; state: InstallSessionState; machine_id: string | null; machine_state: "unknown" | "online" | "offline" | null; last_seen_at: string | null; stage: InstallStage | null; failure: { stage: InstallFailureStage | string; reason: string } | null; artifacts_version?: string | null; }
export interface LocalRuntimeDevice { id: string; name: string; hostname?: string; os: string; arch: string; daemon_state: "online" | "offline" | "unknown" | string; revocation_reason?: string; last_seen_at?: string; revoked_at?: string; }
export interface StandaloneMachine { id: string; name: string; hostname?: string; daemon_version?: string; daemon_state: "online" | "offline" | "unknown" | string; last_seen_at?: string; }
export interface ServerLocalRuntimeStatus { state: "active" | "none" | "disconnected" | "admin_revoked" | "restored"; machine_id?: string; revoked_at?: string; devices?: LocalRuntimeDevice[]; standalone_machine?: StandaloneMachine; }
export interface LocalRuntimeTargetOptions { machineId?: string; deviceId?: string; signal?: AbortSignal; }
export interface LocalRuntimeToken { token: string; expires_at: string; session_id?: string; }
export type MachineUpdateSkipReason = "already_at_target" | "policy_off_requires_force" | "no_update_capability" | "update_in_flight" | "host_peer_selected" | "machine_revoked" | "target_not_newer" | "artifact_unavailable";
export interface MachineUpdateTarget { machine_id: string; name: string; accepted: boolean; skipped?: MachineUpdateSkipReason; }
export interface MachineUpdateOperation {
  id: string; workspace_id: string; target_version: string; state: "running" | "succeeded" | "partial" | "failed" | "canceled";
  machine_total: number; forced: boolean; created_at: string; updated_at: string;
  machines?: { machine_id: string; name: string; daemon_version?: string; desired_daemon_version?: string; update_state: string; update_error_code?: string; update_attempts: number; update_requested_at?: string; update_completed_at?: string }[];
}

const machines = createWorkspaceResourceClient("/machines");
const clusters = createWorkspaceResourceClient("/clusters");
const operations = createWorkspaceResourceClient("/infra-operations");
const environments = createWorkspaceResourceClient("/environments");
const ingresses = createWorkspaceResourceClient("/ingresses");
const dnsCredentials = createWorkspaceResourceClient("/dns-credentials");
const certificates = createWorkspaceResourceClient("/certificates");

const localRuntimePath = (ws: string, t?: { machineId?: string; deviceId?: string }) => machines.base(ws, "/local-runtime", { machine_id: t?.machineId, device_id: t?.deviceId });
export const createConnectToken = (c: ClientConfig, ws: string) => postJson<ConnectToken>(c, machines.base(ws, "/connect-tokens"));
export const getLocalRuntimeStatus = (c: ClientConfig, ws: string, options?: LocalRuntimeTargetOptions | AbortSignal) => {
  const opts = options instanceof AbortSignal ? { signal: options } : options;
  return getJson<ServerLocalRuntimeStatus>(c, localRuntimePath(ws, opts), opts?.signal);
};
export const createLocalRuntimeToken = (c: ClientConfig, ws: string, t?: { machineId?: string; deviceId?: string }) => {
  const body = { ...(t?.machineId ? { machine_id: t.machineId } : {}), ...(t?.deviceId ? { device_id: t.deviceId } : {}) };
  return postJson<LocalRuntimeToken>(c, machines.base(ws, "/local-runtime/connect-tokens"), Object.keys(body).length ? body : undefined);
};
export const disconnectLocalRuntime = (c: ClientConfig, ws: string, t?: string | { machineId?: string; deviceId?: string }) =>
  deleteJson<ServerLocalRuntimeStatus>(c, localRuntimePath(ws, typeof t === "string" ? { machineId: t } : t));
export const getInstallSession = (c: ClientConfig, sessionId: string, s?: AbortSignal) => getJson<InstallSession>(c, `/api/v1/install/sessions/${encodeSegment(sessionId)}`, s);
export const renameMachine = (c: ClientConfig, ws: string, id: string, name: string) => machines.patch<{ machine_id: string; name: string; version: number }>(c, ws, id, { name });
export const revokeMachine = (c: ClientConfig, ws: string, id: string) => machines.remove<{ machine_id: string; state: "revoked"; detail: string }>(c, ws, id);
export const restoreMachine = (c: ClientConfig, ws: string, id: string) => postJson<{ machine_id: string; state: "restored"; detail: string }>(c, machines.item(ws, id, "/restore"));
export const requestMachineUpdate = (c: ClientConfig, ws: string, body: { machine_ids?: string[]; all?: boolean; target_version?: string; force?: boolean }) => postJson<{ operation: MachineUpdateOperation; targets: MachineUpdateTarget[] }>(c, machines.base(ws, "/updates"), body);
export const getMachineUpdate = (c: ClientConfig, ws: string, opId: string, s?: AbortSignal) => getJson<MachineUpdateOperation>(c, machines.base(ws, `/updates/${encodeSegment(opId)}`), s);
export const getMachineUpdateTarget = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<{ target_version: string; min_daemon_version?: string; artifact_available: boolean }>(c, machines.base(ws, "/update-target"), s);

type ClusterResult = { cluster: Cluster; operation: ClusterOperation };
type PrecheckInput = { machines: { machine_id: string; role: "control_plane" | "worker" }[]; distribution?: string; kubernetes_version: string; pod_cidr?: string; service_cidr?: string; ingress_class?: string; ingress_mode?: "exclusive" | "shared" | "external"; ingress_http_port?: number; ingress_https_port?: number; mirror?: string };
export const getSupportMatrix = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<SupportMatrix>(c, ws, "/infra/support-matrix", undefined, s);
export const listClusters = (c: ClientConfig, ws: string, s?: AbortSignal) => clusters.list<Cluster[]>(c, ws, undefined, s);
export const precheckCluster = (c: ClientConfig, ws: string, body: PrecheckInput) => postJson<PrecheckResult>(c, clusters.base(ws, "/prechecks"), body);
export const adoptCluster = (c: ClientConfig, ws: string, body: { source: "adopted"; name: string; api_server: string; ca_cert_pem?: string; credential?: string; ingress_class?: string }) => clusters.create<ClusterResult>(c, ws, body);
export const createCluster = (c: ClientConfig, ws: string, body: { source: "created"; name: string; precheck_id: string; api_server?: string }) => clusters.create<ClusterResult>(c, ws, body);
export const reconnectCluster = (c: ClientConfig, ws: string, id: string) => postJson<Cluster>(c, clusters.item(ws, id, "/connectivity-checks"));
export const reconcileCluster = (c: ClientConfig, ws: string, id: string) => postJson<ClusterOperation>(c, clusters.item(ws, id, "/reconcile"));
export const rotateClusterCredential = (c: ClientConfig, ws: string, id: string, credential: string, caCertPem?: string) => putJson<Cluster>(c, clusters.item(ws, id, "/credential"), { credential, ...(caCertPem ? { ca_cert_pem: caCertPem } : {}) });
export const detachCluster = (c: ClientConfig, ws: string, id: string) => postJson<ClusterResult>(c, clusters.item(ws, id, "/detach"));
export const destroyCluster = (c: ClientConfig, ws: string, id: string, body: { confirm_name: string; acknowledge_downtime: boolean; target_node_ids: string[] }) => postJson<ClusterResult>(c, clusters.item(ws, id, "/destroy"), body);
export const listNodes = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<ClusterNode[]>(c, clusters.item(ws, id, "/nodes"), s);
export const joinNode = (c: ClientConfig, ws: string, id: string, body: { machine_id: string; role?: "control_plane" | "worker"; join_token?: string }) => postJson<{ node: ClusterNode; operation: ClusterOperation }>(c, clusters.item(ws, id, "/nodes"), body);
export const drainNode = (c: ClientConfig, ws: string, id: string, nodeId: string, body: { acknowledge_workloads: boolean; timeout_seconds?: number }) => postJson<ClusterOperation>(c, clusters.item(ws, id, `/nodes/${encodeSegment(nodeId)}/drain`), body);
export const removeNode = (c: ClientConfig, ws: string, id: string, nodeId: string) => postJson<{ node: ClusterNode; operation: ClusterOperation; external_removed: boolean; detail?: string }>(c, clusters.item(ws, id, `/nodes/${encodeSegment(nodeId)}/remove`));
export const listOperations = (c: ClientConfig, ws: string, clusterId?: string, s?: AbortSignal) => operations.list<ClusterOperation[]>(c, ws, { cluster_id: clusterId }, s);
export const getOperation = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => operations.get<ClusterOperation>(c, ws, id, s);
export const retryOperation = (c: ClientConfig, ws: string, id: string) => postJson<ClusterOperation>(c, operations.item(ws, id, "/retry"));
export const cancelOperation = (c: ClientConfig, ws: string, id: string) => postJson<ClusterOperation>(c, operations.item(ws, id, "/cancel"));

type IngressInput = { app_id: string; environment_id: string; host: string; path?: string; path_type?: "prefix" | "exact"; service_port: number; priority?: number; tls?: boolean; certificate_id?: string; backend?: { service_name?: string; service_port?: number } };
export const listEnvironments = (c: ClientConfig, ws: string, s?: AbortSignal) => environments.list<Environment[]>(c, ws, undefined, s);
export const createEnvironment = (c: ClientConfig, ws: string, body: { name: string; description?: string; clusters?: { cluster_id: string; namespace?: string }[] }) => environments.create<Environment>(c, ws, body);
export const updateEnvironment = (c: ClientConfig, ws: string, id: string, body: { name: string; description?: string }) => environments.patch<Environment>(c, ws, id, body);
export const deleteEnvironment = (c: ClientConfig, ws: string, id: string) => environments.remove(c, ws, id);
export const addEnvironmentCluster = (c: ClientConfig, ws: string, id: string, body: { cluster_id: string; namespace?: string }) => postJson<Environment>(c, environments.item(ws, id, "/clusters"), body);
export const removeEnvironmentCluster = (c: ClientConfig, ws: string, id: string, clusterId: string) => deleteJson<Environment>(c, environments.item(ws, id, `/clusters/${encodeSegment(clusterId)}`));
export const listEnvironmentScopes = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<AppEnvironmentScope[]>(c, environments.item(ws, id, "/scopes"), s);
export const deleteAppEnvironmentScope = (c: ClientConfig, ws: string, appId: string, envId: string) => wsDel<void>(c, ws, `/apps/${encodeSegment(appId)}/environments/${encodeSegment(envId)}/scope`);
export const listDeploymentTargets = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<DeploymentTarget[]>(c, environments.item(ws, id, "/deployment-targets"), s);
export const listIngresses = (c: ClientConfig, ws: string, f: { appId?: string; environmentId?: string } = {}, s?: AbortSignal) => ingresses.list<IngressRoute[]>(c, ws, { app_id: f.appId, environment_id: f.environmentId }, s);
export const createIngress = (c: ClientConfig, ws: string, body: IngressInput) => ingresses.create<IngressRoute>(c, ws, body);
export const updateIngress = (c: ClientConfig, ws: string, id: string, body: IngressInput) => ingresses.patch<IngressRoute>(c, ws, id, body);
export const deleteIngress = (c: ClientConfig, ws: string, id: string) => ingresses.remove(c, ws, id);
export const verifyIngress = (c: ClientConfig, ws: string, id: string) => postJson<IngressRoute>(c, ingresses.item(ws, id, "/verify"));
export const applyIngress = (c: ClientConfig, ws: string, id: string) => postJson<{ ingress: IngressRoute; operation: ClusterOperation }>(c, ingresses.item(ws, id, "/apply"));
export const listDNSProviders = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<DNSProviderSpec[]>(c, ws, "/dns-providers", undefined, s);
export const listDNSCredentials = (c: ClientConfig, ws: string, s?: AbortSignal) => dnsCredentials.list<DNSCredential[]>(c, ws, undefined, s);
export const createDNSCredential = (c: ClientConfig, ws: string, body: { name: string; provider: string; credentials: Record<string, string> }) => dnsCredentials.create<DNSCredential>(c, ws, body);
export const updateDNSCredential = (c: ClientConfig, ws: string, id: string, body: { name?: string; credentials?: Record<string, string> }) => dnsCredentials.patch<DNSCredential>(c, ws, id, body);
export const deleteDNSCredential = (c: ClientConfig, ws: string, id: string) => dnsCredentials.remove(c, ws, id);
export const listCertificates = (c: ClientConfig, ws: string, s?: AbortSignal) => certificates.list<Certificate[]>(c, ws, undefined, s);
export const importCertificate = (c: ClientConfig, ws: string, body: { name: string; certificate_pem: string; private_key_pem: string }) => certificates.create<Certificate>(c, ws, body);
export const issueCertificate = (c: ClientConfig, ws: string, body: { name: string; domains: string[]; dns_credential_id: string; acme_directory?: string; acme_email?: string; auto_renew?: boolean; renew_before_days?: number }) => postJson<Certificate>(c, certificates.base(ws, "/issue"), body);
export const updateCertificate = (c: ClientConfig, ws: string, id: string, body: { dns_credential_id?: string; acme_email?: string; auto_renew?: boolean; renew_before_days?: number }) => certificates.patch<Certificate>(c, ws, id, body);
export const renewCertificate = (c: ClientConfig, ws: string, id: string) => postJson<Certificate>(c, certificates.item(ws, id, "/renew"));
export const syncCertificate = (c: ClientConfig, ws: string, id: string) => postJson<Certificate>(c, certificates.item(ws, id, "/sync"));
export const deleteCertificate = (c: ClientConfig, ws: string, id: string) => certificates.remove(c, ws, id);
