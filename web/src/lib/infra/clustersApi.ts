import {
  createWorkspaceResourceClient,
  encodeSegment,
  getJson,
  postJson,
  putJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type {
  Cluster,
  ClusterNode,
  ClusterOperation,
  PrecheckResult,
  SupportMatrix,
} from "./clusterTypes";

/** Cluster lifecycle, node management, support matrix, and infra operation API endpoints. */

const clusters = createWorkspaceResourceClient("/clusters");
const operations = createWorkspaceResourceClient("/infra-operations");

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

export function getSupportMatrix(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<SupportMatrix>(config, workspacePath(workspaceId, "/infra/support-matrix"), signal);
}

export function listClusters(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return clusters.list<Cluster[]>(config, workspaceId, undefined, signal);
}

export function precheckCluster(config: ClientConfig, workspaceId: string, body: PrecheckInput) {
  return postJson<PrecheckResult>(config, clusters.base(workspaceId, "/prechecks"), body);
}

export function adoptCluster(config: ClientConfig, workspaceId: string, body: AdoptClusterInput) {
  return clusters.create<{ cluster: Cluster; operation: ClusterOperation }>(config, workspaceId, body);
}

export function createCluster(config: ClientConfig, workspaceId: string, body: CreateClusterInput) {
  return clusters.create<{ cluster: Cluster; operation: ClusterOperation }>(config, workspaceId, body);
}

export function reconnectCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return postJson<Cluster>(config, clusters.item(workspaceId, clusterId, "/connectivity-checks"));
}

export function reconcileCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return postJson<ClusterOperation>(config, clusters.item(workspaceId, clusterId, "/reconcile"));
}

export function rotateClusterCredential(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  credential: string,
  caCertPem?: string,
) {
  return putJson<Cluster>(config, clusters.item(workspaceId, clusterId, "/credential"), {
    credential,
    ...(caCertPem ? { ca_cert_pem: caCertPem } : {}),
  });
}

export function detachCluster(config: ClientConfig, workspaceId: string, clusterId: string) {
  return postJson<{ cluster: Cluster; operation: ClusterOperation }>(
    config,
    clusters.item(workspaceId, clusterId, "/detach"),
  );
}

export function destroyCluster(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { confirm_name: string; acknowledge_downtime: boolean; target_node_ids: string[] },
) {
  return postJson<{ cluster: Cluster; operation: ClusterOperation }>(
    config,
    clusters.item(workspaceId, clusterId, "/destroy"),
    body,
  );
}

export function listNodes(config: ClientConfig, workspaceId: string, clusterId: string, signal?: AbortSignal) {
  return getJson<ClusterNode[]>(config, clusters.item(workspaceId, clusterId, "/nodes"), signal);
}

export function joinNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  body: { machine_id: string; role?: "control_plane" | "worker"; join_token?: string },
) {
  return postJson<{ node: ClusterNode; operation: ClusterOperation }>(
    config,
    clusters.item(workspaceId, clusterId, "/nodes"),
    body,
  );
}

export function drainNode(
  config: ClientConfig,
  workspaceId: string,
  clusterId: string,
  nodeId: string,
  body: { acknowledge_workloads: boolean; timeout_seconds?: number },
) {
  return postJson<ClusterOperation>(
    config,
    clusters.item(workspaceId, clusterId, `/nodes/${encodeSegment(nodeId)}/drain`),
    body,
  );
}

export function removeNode(config: ClientConfig, workspaceId: string, clusterId: string, nodeId: string) {
  return postJson<{
    node: ClusterNode;
    operation: ClusterOperation;
    external_removed: boolean;
    detail?: string;
  }>(config, clusters.item(workspaceId, clusterId, `/nodes/${encodeSegment(nodeId)}/remove`));
}

export function listOperations(config: ClientConfig, workspaceId: string, clusterId?: string, signal?: AbortSignal) {
  return operations.list<ClusterOperation[]>(config, workspaceId, { cluster_id: clusterId }, signal);
}

export function getOperation(config: ClientConfig, workspaceId: string, operationId: string, signal?: AbortSignal) {
  return operations.get<ClusterOperation>(config, workspaceId, operationId, signal);
}

export function retryOperation(config: ClientConfig, workspaceId: string, operationId: string) {
  return postJson<ClusterOperation>(config, operations.item(workspaceId, operationId, "/retry"));
}

export function cancelOperation(config: ClientConfig, workspaceId: string, operationId: string) {
  return postJson<ClusterOperation>(config, operations.item(workspaceId, operationId, "/cancel"));
}
