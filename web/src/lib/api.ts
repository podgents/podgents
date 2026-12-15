import type { InstanceMeta } from "@contracts/meta";

import { ApiFailure, parseApiFailure } from "./errors";
import type {
  Connection,
  DeletionImpact,
  FieldDefinition,
  Invitation,
  InvitationCreated,
  InvitationPreview,
  LoginProvider,
  LoginProviders,
  LoginRequest,
  LoginResult,
  Member,
  ProfilePatch,
  Session,
  User,
  UserRole,
  Workspace,
  WorkspaceDeletion,
  WorkspaceRole,
} from "./identity";
import { SseDecoder, streamUrl, toStreamFrame, type StreamFrame } from "./sse";

/**
 * Control-plane client.
 *
 * - `GET /api/v1/meta`: instance information readable before login (login methods, locale, release parameters).
 * - Identity and workspaces: `/auth/*`, `/me`, `/workspaces*` (`contracts/api/v1/openapi.yaml`, types in `identity.ts`).
 * - `GET /api/v1/workspaces/{id}/events/stream`: SSE, resumed by `id` (monotonic sequence within a workspace).
 *
 * Contract rules: every side-effecting POST/PUT/PATCH/DELETE carries `Idempotency-Key`;
 * mutable resources carry `If-Match` for the current version, and a stale version preserves input and shows `precondition_failed`.
 */

export type Meta = InstanceMeta;

export interface ClientConfig {
  /** Control-plane root URL (without /api/v1). Empty means same origin as the page (control plane serves the web build or a local dev proxy). */
  baseUrl: string;
  workspaceId?: string;
  token?: string;
}
const UNAVAILABLE_HTTP_STATUSES = new Set([404, 502, 503, 504]);

function unavailableFailure(reason: string, status?: number): ApiFailure {
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: { reason, ...(status !== undefined ? { status } : {}) },
  });
}

function parseJsonBody<T>(text: string, status: number): T {
  try {
    return JSON.parse(text) as T;
  } catch {
    throw unavailableFailure("server_unavailable", status);
  }
}

async function readFailure(response: Response): Promise<ApiFailure> {
  let body: unknown = null;
  try {
    body = await response.json();
  } catch {
    body = null;
  }
  const failure = parseApiFailure(body);
  if (failure) return failure;
  if (UNAVAILABLE_HTTP_STATUSES.has(response.status)) {
    return unavailableFailure("server_unavailable", response.status);
  }
  return new ApiFailure({
    code: "internal_error",
    message_key: "error.internal_error",
    retryable: true,
    schema_version: "v1",
    details: { status: response.status },
  });
}

export function baseUrl(config: ClientConfig): string {
  return config.baseUrl.replace(/\/+$/, "");
}

export async function fetchMeta(config: ClientConfig, signal?: AbortSignal): Promise<Meta> {
  const response = await fetch(`${baseUrl(config)}/api/v1/meta`, {
    headers: { Accept: "application/json" },
    signal: signal ?? null,
  });
  if (!response.ok) throw await readFailure(response);
  const text = await response.text();
  const data = parseJsonBody<unknown>(text, response.status);
  if (!data || typeof data !== "object" || Array.isArray(data) || !("api_version" in data)) {
    throw unavailableFailure("server_unavailable", response.status);
  }
  return data as Meta;
}

/** Idempotency key: the contract requires every side-effecting request to carry `Idempotency-Key`. */
export function idempotencyKey(): string {
  const crypto = globalThis.crypto;
  if (crypto && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `k-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** OAuth `state`: one-time random value compared against the value saved before the redirect. */
export function randomState(): string {
  return idempotencyKey();
}

interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "PUT" | "DELETE";
  body?: unknown;
  token?: string;
  signal?: AbortSignal;
  /** Idempotency key; auto-generated for side-effecting methods when omitted. Retries of the same logical operation must reuse the same key. */
  idempotencyKey?: string;
  /** Optimistic concurrency: resource version. */
  ifMatch?: string | number;
  /** Anonymous endpoints such as OAuth/login do not send a token. */
  anonymous?: boolean;
}

const MUTATING = new Set(["POST", "PATCH", "PUT", "DELETE"]);

/** Unified request entry: returns JSON on success (undefined for 204), throws `ApiFailure` on failure. */
export async function request<T>(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (!options.anonymous && config.token) headers.Authorization = `Bearer ${config.token}`;
  if (MUTATING.has(method)) headers["Idempotency-Key"] = options.idempotencyKey ?? idempotencyKey();
  if (options.ifMatch !== undefined && options.ifMatch !== "") headers["If-Match"] = String(options.ifMatch);

  const response = await fetch(`${baseUrl(config)}${path}`, {
    method,
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal ?? null,
  });

  if (!response.ok) throw await readFailure(response);
  if (response.status === 204) return undefined as T;
  const text = await response.text();
  if (!text) return undefined as T;
  return parseJsonBody<T>(text, response.status);
}

/** Generic read-only request (kept for existing callers). */
export async function getJson<T>(config: ClientConfig, path: string, signal?: AbortSignal): Promise<T> {
  return request<T>(config, path, { signal });
}

/**
 * Unified pagination headers: `X-PodGents-Has-More` is always present,
 * `X-PodGents-Next-Cursor` only when more results exist.
 *
 * The list decides whether another page exists solely from the server declaration
 * and never infers position itself. Without a declaration (legacy endpoints), treat
 * the response as the complete set so data is not hidden.
 */
export interface PageMeta {
  hasMore: boolean;
  nextCursor: string | null;
  /** Whether the server declared pagination headers; without them (legacy endpoints), the response is treated as the complete set. */
  declared: boolean;
  /** Collection totals declared by `X-PodGents-Count-<name>`; independent of the requested window. */
  counts?: Record<string, number>;
}

export interface PageResult<T> {
  data: T;
  page: PageMeta;
}
/** Unified request entry that parses pagination headers; otherwise identical to `request`. */
export async function requestPage<T>(
  config: ClientConfig,
  path: string,
  options: RequestOptions = {},
): Promise<PageResult<T>> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (!options.anonymous && config.token) headers.Authorization = `Bearer ${config.token}`;
  if (MUTATING.has(method)) headers["Idempotency-Key"] = options.idempotencyKey ?? idempotencyKey();
  if (options.ifMatch !== undefined && options.ifMatch !== "") headers["If-Match"] = String(options.ifMatch);

  const response = await fetch(`${baseUrl(config)}${path}`, {
    method,
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal ?? null,
  });

  if (!response.ok) throw await readFailure(response);
  const declared = response.headers.get("X-PodGents-Has-More");
  const counts: Record<string, number> = {};
  response.headers.forEach((value, key) => {
    const match = /^x-podgents-count-(.+)$/i.exec(key);
    if (!match) return;
    const total = Number(value);
    if (Number.isInteger(total) && total >= 0) counts[match[1] ?? ""] = total;
  });
  const page: PageMeta = {
    hasMore: declared === "true",
    nextCursor: response.headers.get("X-PodGents-Next-Cursor"),
    declared: declared !== null,
    ...(Object.keys(counts).length > 0 ? { counts } : {}),
  };
  if (response.status === 204) return { data: undefined as T, page };
  const text = await response.text();
  const data = text ? parseJsonBody<T>(text, response.status) : (undefined as T);
  return { data, page };
}

function workspacePath(workspaceId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

// —— Instance and login ——

export function listLoginProviders(config: ClientConfig, signal?: AbortSignal) {
  return request<LoginProviders>(config, "/api/v1/auth/login/providers", { anonymous: true, signal });
}

export function login(config: ClientConfig, body: LoginRequest, signal?: AbortSignal) {
  return request<LoginResult>(config, "/api/v1/auth/login", {
    method: "POST",
    body,
    anonymous: true,
    signal,
  });
}

export function requestEmailCode(config: ClientConfig, email: string, signal?: AbortSignal) {
  return request<{ accepted: boolean; expires_in_seconds?: number; resend_after_seconds?: number }>(
    config,
    "/api/v1/auth/email/code",
    { method: "POST", body: { email }, anonymous: true, signal },
  );
}

export function register(
  config: ClientConfig,
  body: { email: string; password: string; display_name: string; locale?: string; timezone?: string },
  signal?: AbortSignal,
) {
  return request<LoginResult>(config, "/api/v1/auth/register", {
    method: "POST",
    body,
    anonymous: true,
    signal,
  });
}

export function requestPasswordReset(config: ClientConfig, email: string, signal?: AbortSignal) {
  return request<{ accepted: boolean }>(config, "/api/v1/auth/password/forgot", {
    method: "POST",
    body: { email },
    anonymous: true,
    signal,
  });
}

export function resetPassword(config: ClientConfig, token: string, password: string) {
  return request<void>(config, "/api/v1/auth/password/reset", {
    method: "POST",
    body: { token, password },
    anonymous: true,
  });
}

export function previewInvitation(config: ClientConfig, token: string, signal?: AbortSignal) {
  return request<InvitationPreview>(
    config,
    `/api/v1/auth/invitations/preview?token=${encodeURIComponent(token)}`,
    { anonymous: true, signal },
  );
}

export function acceptInvitation(config: ClientConfig, token: string, signal?: AbortSignal) {
  return request<Member>(config, "/api/v1/auth/invitations/accept", {
    method: "POST",
    body: { token },
    signal,
  });
}

export function getSession(config: ClientConfig, signal?: AbortSignal) {
  return request<Session>(config, "/api/v1/auth/session", { signal });
}

export function logout(config: ClientConfig) {
  return request<void>(config, "/api/v1/auth/session", { method: "DELETE" });
}

// —— Personal preferences ——

/** Updates only the current user: language and timezone persist per user and survive workspace switches. */
export function updateMe(config: ClientConfig, patch: ProfilePatch, signal?: AbortSignal) {
  return request<User>(config, "/api/v1/me", { method: "PATCH", body: patch, signal });
}

// —— Workspaces ——

export function createWorkspace(config: ClientConfig, name: string, key?: string) {
  return request<Workspace>(config, "/api/v1/workspaces", {
    method: "POST",
    body: { name },
    idempotencyKey: key,
  });
}

export function getWorkspace(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Workspace>(config, workspacePath(workspaceId), { signal });
}

export function updateWorkspace(
  config: ClientConfig,
  workspaceId: string,
  body: { name?: string; settings?: Record<string, unknown> },
  ifMatch: number,
) {
  return request<Workspace>(config, workspacePath(workspaceId), { method: "PATCH", body, ifMatch });
}

export function deletionImpact(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<DeletionImpact>(config, workspacePath(workspaceId, "/deletion-impact"), { signal });
}

export function deleteWorkspace(config: ClientConfig, workspaceId: string, confirmName: string) {
  return request<WorkspaceDeletion>(config, workspacePath(workspaceId), {
    method: "DELETE",
    body: { confirm_name: confirmName },
  });
}

// —— Members ——

export function listMembers(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Member[]>(config, workspacePath(workspaceId, "/members"), { signal });
}

export function updateMember(
  config: ClientConfig,
  workspaceId: string,
  userId: string,
  appIds: string[],
  ifMatch?: number,
) {
  return request<Member>(config, workspacePath(workspaceId, `/members/${encodeURIComponent(userId)}`), {
    method: "PATCH",
    body: { app_ids: appIds },
    ifMatch,
  });
}

export function updateMemberRole(
  config: ClientConfig,
  workspaceId: string,
  userId: string,
  role: UserRole,
  roleId: string | null,
  ifMatch?: number,
) {
  return request<Member>(config, workspacePath(workspaceId, `/members/${encodeURIComponent(userId)}/role`), {
    method: "PUT",
    body: { role, role_id: roleId },
    ifMatch,
  });
}

export function removeMember(config: ClientConfig, workspaceId: string, userId: string) {
  return request<void>(config, workspacePath(workspaceId, `/members/${encodeURIComponent(userId)}`), {
    method: "DELETE",
  });
}

export function transferSuperAdmin(config: ClientConfig, workspaceId: string, userId: string) {
  return request<Member>(config, workspacePath(workspaceId, "/transfer-superadmin"), {
    method: "POST",
    body: { user_id: userId },
  });
}

// —— Invitations ——

export function listInvitations(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Invitation[]>(config, workspacePath(workspaceId, "/invitations"), { signal });
}

/** Without an email the server returns a share link that can be accepted by more than one person. */
export function createInvitation(config: ClientConfig, workspaceId: string, role: UserRole, roleId?: string | null) {
  return request<InvitationCreated>(config, workspacePath(workspaceId, "/invitations"), {
    method: "POST",
    body: roleId ? { role, role_id: roleId } : { role },
  });
}

// —— Roles ——

export function listRoles(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<WorkspaceRole[]>(config, workspacePath(workspaceId, "/roles"), { signal });
}

export interface RoleWrite {
  name: string;
  description: string;
  permission_points: string[];
}

export function createRole(config: ClientConfig, workspaceId: string, input: RoleWrite) {
  return request<WorkspaceRole>(config, workspacePath(workspaceId, "/roles"), {
    method: "POST",
    body: input,
  });
}

export function updateRole(config: ClientConfig, workspaceId: string, roleId: string, input: RoleWrite, ifMatch?: number) {
  return request<WorkspaceRole>(config, workspacePath(workspaceId, `/roles/${encodeURIComponent(roleId)}`), {
    method: "PUT",
    body: input,
    ifMatch,
  });
}

export function deleteRole(config: ClientConfig, workspaceId: string, roleId: string) {
  return request<void>(config, workspacePath(workspaceId, `/roles/${encodeURIComponent(roleId)}`), {
    method: "DELETE",
  });
}

export function revokeInvitation(config: ClientConfig, workspaceId: string, invitationId: string) {
  return request<void>(config, workspacePath(workspaceId, `/invitations/${encodeURIComponent(invitationId)}`), {
    method: "DELETE",
  });
}

// —— Shared connections (write-only secrets) ——

export function listConnections(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Connection[]>(config, workspacePath(workspaceId, "/connections"), { signal });
}

export function createConnection(
  config: ClientConfig,
  workspaceId: string,
  body: { kind: string; name: string; endpoint?: string; secret?: string },
) {
  return request<Connection>(config, workspacePath(workspaceId, "/connections"), { method: "POST", body });
}

export function updateConnection(
  config: ClientConfig,
  workspaceId: string,
  connectionId: string,
  body: { name?: string; endpoint?: string; secret_operation: "keep" | "set" | "clear"; secret?: string },
  ifMatch: number,
) {
  return request<Connection>(config, workspacePath(workspaceId, `/connections/${encodeURIComponent(connectionId)}`), {
    method: "PATCH",
    body,
    ifMatch,
  });
}

export function deleteConnection(config: ClientConfig, workspaceId: string, connectionId: string) {
  return request<void>(config, workspacePath(workspaceId, `/connections/${encodeURIComponent(connectionId)}`), {
    method: "DELETE",
  });
}

// —— Custom fields ——

export function listFields(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<FieldDefinition[]>(config, workspacePath(workspaceId, "/fields"), { signal });
}

export function createField(
  config: ClientConfig,
  workspaceId: string,
  body: { resource_kind: string; key: string; label: string; field_type: string; options?: string[]; required?: boolean },
) {
  return request<FieldDefinition>(config, workspacePath(workspaceId, "/fields"), { method: "POST", body });
}

export function updateField(
  config: ClientConfig,
  workspaceId: string,
  fieldId: string,
  body: { label?: string; field_type?: string; options?: string[]; required?: boolean },
  ifMatch: number,
) {
  return request<FieldDefinition>(config, workspacePath(workspaceId, `/fields/${encodeURIComponent(fieldId)}`), {
    method: "PATCH",
    body,
    ifMatch,
  });
}

export function deleteField(config: ClientConfig, workspaceId: string, fieldId: string) {
  return request<void>(config, workspacePath(workspaceId, `/fields/${encodeURIComponent(fieldId)}`), {
    method: "DELETE",
  });
}

/** Client-side stream status; `reconnecting` appears only during local backoff retries and is unrelated to the server contract. */
export type StreamStatus = "connecting" | "open" | "closed" | "error" | "reconnecting";

interface StreamHandlers {
  onFrame: (frame: StreamFrame) => void;
  onStatus?: (status: StreamStatus, failure?: ApiFailure) => void;
  onFailure?: (failure: ApiFailure) => void;
}

interface StreamOptions extends StreamHandlers {
  afterSequence?: number;
  signal: AbortSignal;
  fetchImpl?: typeof fetch;
}

/**
 * Opens the event stream and reads until it ends. `id` is issued by the server and
 * used only for resuming; on `stream.reset`, rebuild the whole page instead of
 * merging old state with new events.
 */
export async function streamWorkspaceEvents(
  config: ClientConfig,
  options: StreamOptions,
): Promise<void> {
  const { workspaceId, token } = config;
  if (!workspaceId || !token) throw new Error("workspaceId and token are required to stream events");

  const doFetch = options.fetchImpl ?? fetch;
  options.onStatus?.("connecting");

  const response = await doFetch(streamUrl(config.baseUrl, workspaceId, options.afterSequence ?? 0), {
    method: "GET",
    headers: {
      Accept: "text/event-stream",
      Authorization: `Bearer ${token}`,
    },
    signal: options.signal,
  });

  if (!response.ok) {
    const failure = await readFailure(response);
    options.onStatus?.("error", failure);
    options.onFailure?.(failure);
    return;
  }
  if (!response.body) {
    options.onStatus?.("closed");
    return;
  }

  options.onStatus?.("open");

  const decoder = new SseDecoder();
  const reader = response.body.getReader();
  const textDecoder = new TextDecoder();

  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      const chunk = textDecoder.decode(value, { stream: true });
      for (const raw of decoder.push(chunk)) {
        const frame = toStreamFrame(raw);
        if (frame) options.onFrame(frame);
      }
    }
    for (const raw of decoder.flush()) {
      const frame = toStreamFrame(raw);
      if (frame) options.onFrame(frame);
    }
    options.onStatus?.("closed");
  } catch (error) {
    if (options.signal.aborted) {
      options.onStatus?.("closed");
      return;
    }
    options.onStatus?.("error");
    throw error;
  } finally {
    reader.releaseLock();
  }
}

export type SearchResultKind =
  | "topic"
  | "agent"
  | "project"
  | "app"
  | "work_group"
  | "automation"
  | "machine"
  | "cluster"
  | "environment"
  | "ingress"
  | "certificate"
  | "dashboard"
  | "alert_rule"
  | "alert_event"
  | "ops_incident"
  | "monitoring_config"
  | "skill"
  | "repository"
  | "connection"
  | "member"
  | "role"
  | "field";

export interface SearchResultItem {
  id: string;
  kind: SearchResultKind;
  title: string;
  subtitle?: string;
  status?: string;
  path: string;
  avatar?: string;
  updated_at?: string;
}

export interface WorkspaceSearchResponse {
  query: string;
  items: SearchResultItem[];
}

export function searchWorkspace(
  config: ClientConfig,
  workspaceId: string,
  query: string,
  signal?: AbortSignal,
  limit?: number,
): Promise<WorkspaceSearchResponse> {
  const params = new URLSearchParams();
  if (query.trim()) params.set("q", query.trim());
  if (limit && limit > 0) params.set("limit", String(limit));
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<WorkspaceSearchResponse>(config, `/api/v1/workspaces/${workspaceId}/search${suffix}`, { signal });
}

export interface AuditLogRecord {
  id: number;
  workspace_id?: string;
  actor_kind: string;
  actor_id: string;
  actor_name?: string;
  action: string;
  target_kind: string;
  target_id: string;
  target_name?: string;
  request_id?: string;
  trace_id?: string;
  details: Record<string, unknown>;
  created_at: string;
}

export interface AuditLogPage {
  items: AuditLogRecord[];
  has_more: boolean;
  next_before_id?: number;
}

export interface AuditLogQuery {
  from?: string;
  to?: string;
  actor_kind?: string;
  actor_id?: string;
  action?: string;
  action_prefix?: string;
  target_kind?: string;
  target_id?: string;
  q?: string;
  before_id?: number;
  limit?: number;
}

export function listAuditLogs(
  config: ClientConfig,
  workspaceId: string,
  query: AuditLogQuery = {},
  signal?: AbortSignal,
): Promise<AuditLogPage> {
  const params = new URLSearchParams();
  if (query.from) params.set("from", query.from);
  if (query.to) params.set("to", query.to);
  if (query.actor_kind) params.set("actor_kind", query.actor_kind);
  if (query.actor_id) params.set("actor_id", query.actor_id);
  if (query.action) params.set("action", query.action);
  if (query.action_prefix) params.set("action_prefix", query.action_prefix);
  if (query.target_kind) params.set("target_kind", query.target_kind);
  if (query.target_id) params.set("target_id", query.target_id);
  if (query.q?.trim()) params.set("q", query.q.trim());
  if (query.before_id && query.before_id > 0) params.set("before_id", String(query.before_id));
  if (query.limit && query.limit > 0) params.set("limit", String(query.limit));
  const suffix = params.toString() ? `?${params.toString()}` : "";
  return request<AuditLogPage>(config, workspacePath(workspaceId, `/audit-logs${suffix}`), { signal });
}

export type { LoginProvider };
