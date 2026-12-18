/** Environment, DNS credential, TLS certificate, ingress route, and deployment target contracts. */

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
