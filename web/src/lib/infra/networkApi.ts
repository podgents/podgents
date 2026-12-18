import {
  createWorkspaceResourceClient,
  deleteJson,
  encodeSegment,
  getJson,
  postJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type { ClusterOperation } from "./clusterTypes";
import type {
  AppEnvironmentScope,
  Certificate,
  DNSCredential,
  DNSProviderSpec,
  DeploymentTarget,
  Environment,
  IngressRoute,
} from "./networkTypes";

/** Environments, app scopes, ingress routes, DNS credentials, and TLS certificate endpoints. */

const environments = createWorkspaceResourceClient("/environments");
const ingresses = createWorkspaceResourceClient("/ingresses");
const dnsCredentials = createWorkspaceResourceClient("/dns-credentials");
const certificates = createWorkspaceResourceClient("/certificates");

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

export function listEnvironments(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return environments.list<Environment[]>(config, workspaceId, undefined, signal);
}

export function createEnvironment(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; description?: string; clusters?: { cluster_id: string; namespace?: string }[] },
) {
  return environments.create<Environment>(config, workspaceId, body);
}

export function updateEnvironment(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  body: { name: string; description?: string },
) {
  return environments.patch<Environment>(config, workspaceId, environmentId, body);
}

export function deleteEnvironment(config: ClientConfig, workspaceId: string, environmentId: string) {
  return environments.remove(config, workspaceId, environmentId);
}

export function addEnvironmentCluster(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  body: { cluster_id: string; namespace?: string },
) {
  return postJson<Environment>(config, environments.item(workspaceId, environmentId, "/clusters"), body);
}

export function removeEnvironmentCluster(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  clusterId: string,
) {
  return deleteJson<Environment>(
    config,
    environments.item(workspaceId, environmentId, `/clusters/${encodeSegment(clusterId)}`),
  );
}

export function listEnvironmentScopes(config: ClientConfig, workspaceId: string, environmentId: string, signal?: AbortSignal) {
  return getJson<AppEnvironmentScope[]>(config, environments.item(workspaceId, environmentId, "/scopes"), signal);
}

export function deleteAppEnvironmentScope(
  config: ClientConfig,
  workspaceId: string,
  appId: string,
  environmentId: string,
) {
  return deleteJson<void>(
    config,
    workspacePath(workspaceId, `/apps/${encodeSegment(appId)}/environments/${encodeSegment(environmentId)}/scope`),
  );
}

export function listDeploymentTargets(
  config: ClientConfig,
  workspaceId: string,
  environmentId: string,
  signal?: AbortSignal,
) {
  return getJson<DeploymentTarget[]>(
    config,
    environments.item(workspaceId, environmentId, "/deployment-targets"),
    signal,
  );
}

export function listIngresses(
  config: ClientConfig,
  workspaceId: string,
  filters: { appId?: string; environmentId?: string } = {},
  signal?: AbortSignal,
) {
  return ingresses.list<IngressRoute[]>(
    config,
    workspaceId,
    { app_id: filters.appId, environment_id: filters.environmentId },
    signal,
  );
}

export function createIngress(config: ClientConfig, workspaceId: string, body: IngressInput) {
  return ingresses.create<IngressRoute>(config, workspaceId, body);
}

export function updateIngress(config: ClientConfig, workspaceId: string, ingressId: string, body: IngressInput) {
  return ingresses.patch<IngressRoute>(config, workspaceId, ingressId, body);
}

export function deleteIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return ingresses.remove(config, workspaceId, ingressId);
}

export function verifyIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return postJson<IngressRoute>(config, ingresses.item(workspaceId, ingressId, "/verify"));
}

export function applyIngress(config: ClientConfig, workspaceId: string, ingressId: string) {
  return postJson<{ ingress: IngressRoute; operation: ClusterOperation }>(
    config,
    ingresses.item(workspaceId, ingressId, "/apply"),
  );
}

export function listDNSProviders(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<DNSProviderSpec[]>(config, workspacePath(workspaceId, "/dns-providers"), signal);
}

export function listDNSCredentials(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return dnsCredentials.list<DNSCredential[]>(config, workspaceId, undefined, signal);
}

export function createDNSCredential(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; provider: string; credentials: Record<string, string> },
) {
  return dnsCredentials.create<DNSCredential>(config, workspaceId, body);
}

export function updateDNSCredential(
  config: ClientConfig,
  workspaceId: string,
  credentialId: string,
  body: { name?: string; credentials?: Record<string, string> },
) {
  return dnsCredentials.patch<DNSCredential>(config, workspaceId, credentialId, body);
}

export function deleteDNSCredential(config: ClientConfig, workspaceId: string, credentialId: string) {
  return dnsCredentials.remove(config, workspaceId, credentialId);
}

export function listCertificates(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return certificates.list<Certificate[]>(config, workspaceId, undefined, signal);
}

export function importCertificate(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; certificate_pem: string; private_key_pem: string },
) {
  return certificates.create<Certificate>(config, workspaceId, body);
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
  return postJson<Certificate>(config, certificates.base(workspaceId, "/issue"), body);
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
  return certificates.patch<Certificate>(config, workspaceId, certificateId, body);
}

export function renewCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return postJson<Certificate>(config, certificates.item(workspaceId, certificateId, "/renew"));
}

export function syncCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return postJson<Certificate>(config, certificates.item(workspaceId, certificateId, "/sync"));
}

export function deleteCertificate(config: ClientConfig, workspaceId: string, certificateId: string) {
  return certificates.remove(config, workspaceId, certificateId);
}
