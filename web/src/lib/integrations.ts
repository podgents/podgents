import { request, type ClientConfig } from "./api";

export interface IntegrationProviderDescriptor {
  provider: string;
  category: string;
  name: Record<string, string>;
  available: boolean;
  supports_qr?: boolean;
  connection_modes?: string[];
  capabilities?: string[];
}

export interface AgentIntegrationSummary {
  id: string;
  provider: string;
  name: string;
  enabled: boolean;
  status: string;
  external_name?: string;
}

export interface AgentIntegration {
  id: string;
  workspace_id: string;
  agent_id: string;
  agent_name?: string;
  provider: string;
  name: string;
  enabled: boolean;
  connection_mode: "websocket" | "webhook" | "polling";
  config: Record<string, unknown>;
  secret_configured: boolean;
  secret_version: number;
  secret_fields?: string[];
  callback_path?: string;
  callback_url?: string;
  delegated_by?: string;
  external_id?: string;
  external_name?: string;
  external_avatar?: string;
  status: "disconnected" | "connecting" | "connected" | "error";
  status_message?: string;
  last_connected_at?: string;
  last_event_at?: string;
  last_error_at?: string;
  inbound_count: number;
  outbound_count: number;
  thread_count: number;
  created_by?: string;
  version: number;
  created_at: string;
  updated_at: string;
}

export interface IntegrationCreateInput {
  provider: string;
  name: string;
  enabled?: boolean;
  connection_mode?: "websocket" | "webhook";
  config?: Record<string, unknown>;
  secrets?: Record<string, string>;
  delegated_by?: string;
  skip_verify?: boolean;
}

export interface IntegrationUpdateInput {
  name?: string;
  enabled?: boolean;
  connection_mode?: "websocket" | "webhook";
  config?: Record<string, unknown>;
  secrets?: Record<string, string>;
  clear_secrets?: string[];
  secret_operation?: "keep" | "set" | "clear";
  delegated_by?: string;
  skip_verify?: boolean;
}

export interface IntegrationTestResult {
  ok: boolean;
  external_id?: string;
  external_name?: string;
  external_avatar?: string;
  message_id?: string;
  detail?: string;
}

export interface IntegrationThreadBinding {
  id: string;
  integration_id: string;
  agent_id: string;
  external_chat_id: string;
  external_thread_key?: string;
  chat_type: string;
  chat_name?: string;
  topic_id: string;
  topic_title?: string;
  last_external_message_id?: string;
  last_activity_at: string;
  active: boolean;
  created_at: string;
}

export interface FeishuQRBeginResult {
  region: string;
  device_code: string;
  user_code?: string;
  verification_uri: string;
  verification_uri_complete: string;
  expires_in: number;
  interval: number;
}

export interface FeishuQRPollResult {
  status: "pending" | "approved" | "expired" | "denied";
  error?: string;
  integration?: AgentIntegration;
}

export interface ExternalIdentity {
  id: string;
  workspace_id: string;
  user_id: string;
  provider: string;
  external_user_id: string;
  external_union_id?: string;
  external_tenant_key?: string;
  display_name?: string;
  avatar_url?: string;
  created_at: string;
  updated_at: string;
}

export interface BindTokenPreview {
  provider: string;
  workspace_id: string;
  workspace_name: string;
  agent_name?: string;
  external_user_id: string;
  display_name?: string;
  expires_at: string;
}

export interface IntegrationOption {
  id: string;
  agent_id: string;
  agent_name: string;
  name: string;
  external_name?: string;
  status: string;
}

export interface UserPushChannel {
  id?: string;
  workspace_id: string;
  user_id: string;
  provider: string;
  name: string;
  enabled: boolean;
  mode: "webhook" | "dm";
  config: Record<string, unknown>;
  secret_configured: boolean;
  secret_fields?: string[];
  last_delivered_at?: string;
  last_error?: string;
  bound_identity?: ExternalIdentity;
  available_integrations?: IntegrationOption[];
  updated_at?: string;
}

export interface UserPushChannelInput {
  name?: string;
  enabled: boolean;
  mode: "webhook" | "dm";
  config?: Record<string, unknown>;
  secrets?: Record<string, string>;
  clear_secrets?: string[];
  secret_operation?: "keep" | "set" | "clear";
}

function agentIntegrationsPath(workspaceId: string, agentId: string, suffix = "") {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/agents/${encodeURIComponent(agentId)}/integrations${suffix}`;
}

export function listIntegrationCatalog(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<{ providers: IntegrationProviderDescriptor[] }>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/integrations/catalog`,
    { signal },
  );
}

export function listAgentIntegrations(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return request<{ items: AgentIntegration[]; providers: IntegrationProviderDescriptor[] }>(
    config,
    agentIntegrationsPath(workspaceId, agentId),
    { signal },
  );
}

export function createAgentIntegration(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: IntegrationCreateInput,
) {
  return request<AgentIntegration>(config, agentIntegrationsPath(workspaceId, agentId), {
    method: "POST",
    body,
  });
}

export function updateAgentIntegration(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
  body: IntegrationUpdateInput,
  version?: number,
) {
  return request<AgentIntegration>(
    config,
    agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}`),
    {
      method: "PATCH",
      body,
      ifMatch: version,
    },
  );
}

export function deleteAgentIntegration(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
) {
  return request<void>(config, agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}`), {
    method: "DELETE",
  });
}

export function testAgentIntegration(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
  body?: { receive_id_type?: string; receive_id?: string; text?: string },
) {
  return request<IntegrationTestResult>(
    config,
    agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}/test`),
    { method: "POST", body: body ?? {} },
  );
}

export function reconnectAgentIntegration(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
) {
  return request<{ ok: boolean }>(
    config,
    agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}/reconnect`),
    { method: "POST" },
  );
}

export function listAgentIntegrationThreads(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
  signal?: AbortSignal,
) {
  return request<{ items: IntegrationThreadBinding[] }>(
    config,
    agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}/threads`),
    { signal },
  );
}

export function unbindAgentIntegrationThread(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  integrationId: string,
  threadId: string,
) {
  return request<void>(
    config,
    agentIntegrationsPath(workspaceId, agentId, `/${encodeURIComponent(integrationId)}/threads/${encodeURIComponent(threadId)}`),
    { method: "DELETE" },
  );
}

export function beginFeishuQR(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  region: "feishu" | "lark",
  signal?: AbortSignal,
) {
  return request<FeishuQRBeginResult>(config, agentIntegrationsPath(workspaceId, agentId, "/feishu/qr/begin"), {
    method: "POST",
    body: { region },
    signal,
  });
}

export function pollFeishuQR(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: {
    region: "feishu" | "lark";
    device_code: string;
    name?: string;
    session_mode?: string;
    group_policy?: string;
    reply_format?: string;
    reply_in_thread?: boolean;
    identity_mode?: string;
  },
  signal?: AbortSignal,
) {
  return request<FeishuQRPollResult>(config, agentIntegrationsPath(workspaceId, agentId, "/feishu/qr/poll"), {
    method: "POST",
    body,
    signal,
  });
}

export function listMyExternalIdentities(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<{ items: ExternalIdentity[] }>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/external-identities`,
    { signal },
  );
}

export function deleteMyExternalIdentity(config: ClientConfig, workspaceId: string, identityId: string) {
  return request<void>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/external-identities/${encodeURIComponent(identityId)}`,
    { method: "DELETE" },
  );
}

export function previewIntegrationBind(config: ClientConfig, token: string, signal?: AbortSignal) {
  return request<BindTokenPreview>(
    config,
    `/api/v1/integrations/bind/preview?token=${encodeURIComponent(token)}`,
    { signal },
  );
}

export function completeIntegrationBind(config: ClientConfig, token: string) {
  return request<ExternalIdentity>(config, "/api/v1/integrations/bind/complete", {
    method: "POST",
    body: { token },
  });
}

export function getMyPushChannel(
  config: ClientConfig,
  workspaceId: string,
  provider = "feishu",
  signal?: AbortSignal,
) {
  return request<UserPushChannel>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/notification-channels/${encodeURIComponent(provider)}`,
    { signal },
  );
}

export function saveMyPushChannel(
  config: ClientConfig,
  workspaceId: string,
  provider: string,
  body: UserPushChannelInput,
) {
  return request<UserPushChannel>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/notification-channels/${encodeURIComponent(provider)}`,
    { method: "PUT", body },
  );
}

export function deleteMyPushChannel(config: ClientConfig, workspaceId: string, provider = "feishu") {
  return request<void>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/notification-channels/${encodeURIComponent(provider)}`,
    { method: "DELETE" },
  );
}

export function testMyPushChannel(config: ClientConfig, workspaceId: string, provider = "feishu") {
  return request<{ ok: boolean }>(
    config,
    `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/notification-channels/${encodeURIComponent(provider)}/test`,
    { method: "POST" },
  );
}
