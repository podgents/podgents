import { deleteJson, encodeSegment, getJson, patchJson, postJson, putJson, withQuery, workspacePath, type ClientConfig } from "./api";

export interface IntegrationProviderDescriptor { provider: string; category: string; name: Record<string, string>; available: boolean; supports_qr?: boolean; connection_modes?: string[]; capabilities?: string[] }
export interface AgentIntegrationSummary { id: string; provider: string; name: string; enabled: boolean; status: string; external_name?: string }
export interface AgentIntegration {
  id: string; workspace_id: string; agent_id: string; agent_name?: string; provider: string; name: string; enabled: boolean;
  connection_mode: "websocket" | "webhook" | "polling"; config: Record<string, unknown>; secret_configured: boolean; secret_version: number;
  secret_fields?: string[]; callback_path?: string; callback_url?: string; delegated_by?: string; external_id?: string; external_name?: string;
  external_avatar?: string; status: "disconnected" | "connecting" | "connected" | "error"; status_message?: string; last_connected_at?: string;
  last_event_at?: string; last_error_at?: string; inbound_count: number; outbound_count: number; thread_count: number;
  created_by?: string; version: number; created_at: string; updated_at: string;
}
export interface IntegrationCreateInput { provider: string; name: string; enabled?: boolean; connection_mode?: "websocket" | "webhook"; config?: Record<string, unknown>; secrets?: Record<string, string>; delegated_by?: string; skip_verify?: boolean }
export interface IntegrationUpdateInput { name?: string; enabled?: boolean; connection_mode?: "websocket" | "webhook"; config?: Record<string, unknown>; secrets?: Record<string, string>; clear_secrets?: string[]; secret_operation?: "keep" | "set" | "clear"; delegated_by?: string; skip_verify?: boolean }
export interface IntegrationTestResult { ok: boolean; external_id?: string; external_name?: string; external_avatar?: string; message_id?: string; detail?: string }
export interface IntegrationThreadBinding { id: string; integration_id: string; agent_id: string; external_chat_id: string; external_thread_key?: string; chat_type: string; chat_name?: string; topic_id: string; topic_title?: string; last_external_message_id?: string; last_activity_at: string; active: boolean; created_at: string }
export interface FeishuQRBeginResult { region: string; device_code: string; user_code?: string; verification_uri: string; verification_uri_complete: string; expires_in: number; interval: number }
export interface FeishuQRPollResult { status: "pending" | "approved" | "expired" | "denied"; error?: string; integration?: AgentIntegration }
export interface ExternalIdentity { id: string; workspace_id: string; user_id: string; provider: string; external_user_id: string; external_union_id?: string; external_tenant_key?: string; display_name?: string; avatar_url?: string; created_at: string; updated_at: string }
export interface BindTokenPreview { provider: string; workspace_id: string; workspace_name: string; agent_name?: string; external_user_id: string; display_name?: string; expires_at: string }
export interface IntegrationOption { id: string; agent_id: string; agent_name: string; name: string; external_name?: string; status: string }
export interface UserPushChannel { id?: string; workspace_id: string; user_id: string; provider: string; name: string; enabled: boolean; mode: "webhook" | "dm"; config: Record<string, unknown>; secret_configured: boolean; secret_fields?: string[]; last_delivered_at?: string; last_error?: string; bound_identity?: ExternalIdentity; available_integrations?: IntegrationOption[]; updated_at?: string }
export interface UserPushChannelInput { name?: string; enabled: boolean; mode: "webhook" | "dm"; config?: Record<string, unknown>; secrets?: Record<string, string>; clear_secrets?: string[]; secret_operation?: "keep" | "set" | "clear" }

const agentPath = (ws: string, aid: string, s = "") => workspacePath(ws, `/agents/${encodeSegment(aid)}/integrations${s}`);
const chanPath = (ws: string, p: string, s = "") => workspacePath(ws, `/notification-channels/${encodeSegment(p)}${s}`);

export const listIntegrationCatalog = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<{ providers: IntegrationProviderDescriptor[] }>(c, workspacePath(ws, "/integrations/catalog"), s);
export const listAgentIntegrations = (c: ClientConfig, ws: string, aid: string, s?: AbortSignal) => getJson<{ items: AgentIntegration[]; providers: IntegrationProviderDescriptor[] }>(c, agentPath(ws, aid), s);
export const createAgentIntegration = (c: ClientConfig, ws: string, aid: string, body: IntegrationCreateInput) => postJson<AgentIntegration>(c, agentPath(ws, aid), body);
export const updateAgentIntegration = (c: ClientConfig, ws: string, aid: string, id: string, body: IntegrationUpdateInput, ver?: number) => patchJson<AgentIntegration>(c, agentPath(ws, aid, `/${encodeSegment(id)}`), body, { ifMatch: ver });
export const deleteAgentIntegration = (c: ClientConfig, ws: string, aid: string, id: string) => deleteJson<void>(c, agentPath(ws, aid, `/${encodeSegment(id)}`));
export const testAgentIntegration = (c: ClientConfig, ws: string, aid: string, id: string, body?: { receive_id_type?: string; receive_id?: string; text?: string }) => postJson<IntegrationTestResult>(c, agentPath(ws, aid, `/${encodeSegment(id)}/test`), body ?? {});
export const reconnectAgentIntegration = (c: ClientConfig, ws: string, aid: string, id: string) => postJson<{ ok: boolean }>(c, agentPath(ws, aid, `/${encodeSegment(id)}/reconnect`));
export const listAgentIntegrationThreads = (c: ClientConfig, ws: string, aid: string, id: string, s?: AbortSignal) => getJson<{ items: IntegrationThreadBinding[] }>(c, agentPath(ws, aid, `/${encodeSegment(id)}/threads`), s);
export const unbindAgentIntegrationThread = (c: ClientConfig, ws: string, aid: string, id: string, tid: string) => deleteJson<void>(c, agentPath(ws, aid, `/${encodeSegment(id)}/threads/${encodeSegment(tid)}`));
export const beginFeishuQR = (c: ClientConfig, ws: string, aid: string, region: "feishu" | "lark", s?: AbortSignal) => postJson<FeishuQRBeginResult>(c, agentPath(ws, aid, "/feishu/qr/begin"), { region }, { signal: s });
export const pollFeishuQR = (c: ClientConfig, ws: string, aid: string, body: { region: "feishu" | "lark"; device_code: string; name?: string; session_mode?: string; group_policy?: string; reply_format?: string; reply_in_thread?: boolean; identity_mode?: string }, s?: AbortSignal) => postJson<FeishuQRPollResult>(c, agentPath(ws, aid, "/feishu/qr/poll"), body, { signal: s });
export const listMyExternalIdentities = (c: ClientConfig, ws: string, s?: AbortSignal) => getJson<{ items: ExternalIdentity[] }>(c, workspacePath(ws, "/external-identities"), s);
export const deleteMyExternalIdentity = (c: ClientConfig, ws: string, id: string) => deleteJson<void>(c, workspacePath(ws, `/external-identities/${encodeSegment(id)}`));
export const previewIntegrationBind = (c: ClientConfig, token: string, s?: AbortSignal) => getJson<BindTokenPreview>(c, withQuery("/api/v1/integrations/bind/preview", { token }), s);
export const completeIntegrationBind = (c: ClientConfig, token: string) => postJson<ExternalIdentity>(c, "/api/v1/integrations/bind/complete", { token });
export const getMyPushChannel = (c: ClientConfig, ws: string, p = "feishu", s?: AbortSignal) => getJson<UserPushChannel>(c, chanPath(ws, p), s);
export const saveMyPushChannel = (c: ClientConfig, ws: string, p: string, body: UserPushChannelInput) => putJson<UserPushChannel>(c, chanPath(ws, p), body);
export const deleteMyPushChannel = (c: ClientConfig, ws: string, p = "feishu") => deleteJson<void>(c, chanPath(ws, p));
export const testMyPushChannel = (c: ClientConfig, ws: string, p = "feishu") => postJson<{ ok: boolean }>(c, chanPath(ws, p, "/test"));
