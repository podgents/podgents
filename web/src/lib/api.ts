import type { InstanceMeta } from "@contracts/meta";
import { ApiFailure, parseApiFailure } from "./errors";
import type { InvitationPreview, LoginProvider, LoginProviders, LoginRequest, LoginResult, Member, ProfilePatch, Session, User } from "./identity";
import { SseDecoder, streamUrl, toStreamFrame, type StreamFrame } from "./sse";

export type { LoginProvider };
export type Meta = InstanceMeta;
export type QueryParamValue = string | number | boolean | null | undefined;
export type QueryParams = Record<string, QueryParamValue>;
export type MutateOptions = Omit<RequestOptions, "method" | "body">;

export interface ClientConfig { baseUrl: string; workspaceId?: string; token?: string; }
export interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "PUT" | "DELETE"; body?: unknown; token?: string;
  signal?: AbortSignal; idempotencyKey?: string; ifMatch?: string | number; anonymous?: boolean;
}
export interface PageMeta { hasMore: boolean; nextCursor: string | null; declared: boolean; counts?: Record<string, number>; }
export interface PageResult<T> { data: T; page: PageMeta; }

const UNAVAILABLE_STATUSES = new Set([404, 502, 503, 504]);
const MUTATING_METHODS = new Set(["POST", "PATCH", "PUT", "DELETE"]);

const makeFailure = (code: "unavailable" | "internal_error", details: Record<string, unknown>) =>
  new ApiFailure({ code, message_key: `error.${code}`, retryable: true, schema_version: "v1", details });

function parseJsonBody<T>(text: string, status: number): T {
  try { return JSON.parse(text) as T; }
  catch { throw makeFailure("unavailable", { reason: "server_unavailable", status }); }
}

/** Parses a structured ApiFailure from an error response body, returning null if absent. */
export async function parseResponseFailure(response: Response): Promise<ApiFailure | null> {
  try { return parseApiFailure(await response.json()); } catch { return null; }
}

/** Reads an error response into an ApiFailure with HTTP-status fallbacks. */
export async function readFailure(response: Response): Promise<ApiFailure> {
  const failure = await parseResponseFailure(response);
  if (failure) return failure;
  return UNAVAILABLE_STATUSES.has(response.status)
    ? makeFailure("unavailable", { reason: "server_unavailable", status: response.status })
    : makeFailure("internal_error", { status: response.status });
}

export const baseUrl = (c: ClientConfig): string => c.baseUrl.replace(/\/+$/, "");
export const encodeSegment = (v: string | number): string => encodeURIComponent(String(v));
export const workspacePath = (ws: string, suffix = ""): string => `/api/v1/workspaces/${encodeURIComponent(ws)}${suffix}`;
export const workspaceUrl = (c: ClientConfig, ws: string, suffix = ""): string => `${baseUrl(c)}${workspacePath(ws, suffix)}`;
export const positiveInt = (v?: number): number | undefined => (v && v > 0 ? v : undefined);
export const requireWorkspace = (c: ClientConfig): string => {
  if (!c.workspaceId) throw new Error("workspaceId is required");
  return c.workspaceId;
};
export const authHeaders = (token?: string, extra?: Record<string, string>): Record<string, string> =>
  ({ ...(extra ?? {}), ...(token ? { Authorization: `Bearer ${token}` } : {}) });

export function buildQuery(params?: QueryParams): string {
  if (!params) return "";
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") search.set(k, String(v));
  }
  return search.toString();
}
export const withQuery = (path: string, params?: QueryParams): string => {
  const qs = buildQuery(params);
  return qs ? `${path}${path.includes("?") ? "&" : "?"}${qs}` : path;
};

/** Fetches instance metadata readable before login. */
export async function fetchMeta(config: ClientConfig, signal?: AbortSignal): Promise<Meta> {
  const res = await fetch(`${baseUrl(config)}/api/v1/meta`, { headers: { Accept: "application/json" }, signal: signal ?? null });
  if (!res.ok) throw await readFailure(res);
  const data = parseJsonBody<unknown>(await res.text(), res.status);
  if (!data || typeof data !== "object" || Array.isArray(data) || !("api_version" in data)) {
    throw makeFailure("unavailable", { reason: "server_unavailable", status: res.status });
  }
  return data as Meta;
}

export function idempotencyKey(): string {
  const crypto = globalThis.crypto;
  if (crypto && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `k-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}
export const randomState = (): string => idempotencyKey();

async function sendRequest(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<Response> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  const authToken = options.token ?? config.token;
  if (!options.anonymous && authToken) headers.Authorization = `Bearer ${authToken}`;
  if (MUTATING_METHODS.has(method)) headers["Idempotency-Key"] = options.idempotencyKey ?? idempotencyKey();
  if (options.ifMatch !== undefined && options.ifMatch !== "") headers["If-Match"] = String(options.ifMatch);
  const res = await fetch(`${baseUrl(config)}${path}`, {
    method, headers, body: options.body === undefined ? undefined : JSON.stringify(options.body), signal: options.signal ?? null,
  });
  if (!res.ok) throw await readFailure(res);
  return res;
}

async function decodeResponse<T>(res: Response): Promise<T> {
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return text ? parseJsonBody<T>(text, res.status) : (undefined as T);
}

/** Unified JSON request entry returning parsed data (undefined for 204) or throwing ApiFailure. */
export async function request<T>(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<T> {
  return decodeResponse<T>(await sendRequest(config, path, options));
}

/** Paginated request entry that also extracts `X-PodGents-*` pagination headers. */
export async function requestPage<T>(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<PageResult<T>> {
  const res = await sendRequest(config, path, options);
  const declared = res.headers.get("X-PodGents-Has-More");
  const counts: Record<string, number> = {};
  res.headers.forEach((value, key) => {
    const match = /^x-podgents-count-(.+)$/i.exec(key);
    const total = match ? Number(value) : NaN;
    if (match && Number.isInteger(total) && total >= 0) counts[match[1] ?? ""] = total;
  });
  const page: PageMeta = {
    hasMore: declared === "true", nextCursor: res.headers.get("X-PodGents-Next-Cursor"),
    declared: declared !== null, ...(Object.keys(counts).length ? { counts } : {}),
  };
  return { data: await decodeResponse<T>(res), page };
}

export const getJson = <T>(c: ClientConfig, p: string, signal?: AbortSignal) => request<T>(c, p, { signal });
export const postJson = <T>(c: ClientConfig, p: string, body?: unknown, opts?: MutateOptions) => request<T>(c, p, { ...opts, method: "POST", body });
export const patchJson = <T>(c: ClientConfig, p: string, body?: unknown, opts?: MutateOptions) => request<T>(c, p, { ...opts, method: "PATCH", body });
export const putJson = <T>(c: ClientConfig, p: string, body?: unknown, opts?: MutateOptions) => request<T>(c, p, { ...opts, method: "PUT", body });
export const deleteJson = <T = void>(c: ClientConfig, p: string, opts?: Omit<RequestOptions, "method">) => request<T>(c, p, { ...opts, method: "DELETE" });

export const wsGet = <T>(c: ClientConfig, ws: string, p: string, q?: QueryParams, s?: AbortSignal) => getJson<T>(c, workspacePath(ws, withQuery(p, q)), s);
export const wsPage = <T>(c: ClientConfig, ws: string, p: string, q?: QueryParams, s?: AbortSignal) => requestPage<T>(c, workspacePath(ws, withQuery(p, q)), { signal: s });
export const wsPost = <T>(c: ClientConfig, ws: string, p: string, b?: unknown, o?: MutateOptions) => postJson<T>(c, workspacePath(ws, p), b, o);
export const wsPatch = <T>(c: ClientConfig, ws: string, p: string, b?: unknown, o?: MutateOptions) => patchJson<T>(c, workspacePath(ws, p), b, o);
export const wsPut = <T>(c: ClientConfig, ws: string, p: string, b?: unknown, o?: MutateOptions) => putJson<T>(c, workspacePath(ws, p), b, o);
export const wsDel = <T = void>(c: ClientConfig, ws: string, p: string, o?: Omit<RequestOptions, "method">) => deleteJson<T>(c, workspacePath(ws, p), o);

/** Creates a CRUD helper bound to a workspace-scoped collection path (e.g. `/roles`). */
export function createWorkspaceResourceClient(resourcePath: string) {
  const base = (ws: string, suffix = "", q?: QueryParams) => workspacePath(ws, withQuery(`${resourcePath}${suffix}`, q));
  const item = (ws: string, id: string, suffix = "", q?: QueryParams) => base(ws, `/${encodeSegment(id)}${suffix}`, q);
  return {
    base, item,
    list: <T>(c: ClientConfig, ws: string, q?: QueryParams, s?: AbortSignal) => getJson<T>(c, base(ws, "", q), s),
    listPage: <T>(c: ClientConfig, ws: string, q?: QueryParams, s?: AbortSignal) => requestPage<T>(c, base(ws, "", q), { signal: s }),
    get: <T>(c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<T>(c, item(ws, id), s),
    create: <T>(c: ClientConfig, ws: string, b?: unknown, o?: MutateOptions) => postJson<T>(c, base(ws), b, o),
    patch: <T>(c: ClientConfig, ws: string, id: string, b?: unknown, o?: MutateOptions) => patchJson<T>(c, item(ws, id), b, o),
    put: <T>(c: ClientConfig, ws: string, id: string, b?: unknown, o?: MutateOptions) => putJson<T>(c, item(ws, id), b, o),
    remove: <T = void>(c: ClientConfig, ws: string, id: string, o?: Omit<RequestOptions, "method">) => deleteJson<T>(c, item(ws, id), o),
  };
}
export type WorkspaceResourceClient = ReturnType<typeof createWorkspaceResourceClient>;

/** Triggers a browser file download from a Blob and revokes the object URL. */
export function triggerBlobDownload(blob: Blob, filename: string, revokeDelayMs?: number): void {
  if (typeof window === "undefined" || typeof document === "undefined") return;
  const url = URL.createObjectURL(blob);
  const a = Object.assign(document.createElement("a"), { href: url, download: filename, rel: "noopener" });
  document.body.appendChild(a);
  a.click();
  a.remove();
  if (revokeDelayMs !== undefined) window.setTimeout(() => URL.revokeObjectURL(url), revokeDelayMs);
  else URL.revokeObjectURL(url);
}

/** Reads an SSE ReadableStream into decoded raw events and releases the reader lock. */
export async function readSseBody(body: ReadableStream<Uint8Array>, onEvents: (events: ReturnType<SseDecoder["push"]>) => void): Promise<void> {
  const decoder = new SseDecoder(), reader = body.getReader(), td = new TextDecoder();
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      onEvents(decoder.push(td.decode(value, { stream: true })));
    }
    onEvents(decoder.flush());
  } finally { reader.releaseLock(); }
}

// Auth and profile endpoints
export const listLoginProviders = (c: ClientConfig, signal?: AbortSignal) => request<LoginProviders>(c, "/api/v1/auth/login/providers", { anonymous: true, signal });
export const login = (c: ClientConfig, body: LoginRequest, signal?: AbortSignal) => postJson<LoginResult>(c, "/api/v1/auth/login", body, { anonymous: true, signal });
export const requestEmailCode = (c: ClientConfig, email: string, signal?: AbortSignal) =>
  postJson<{ accepted: boolean; expires_in_seconds?: number; resend_after_seconds?: number }>(c, "/api/v1/auth/email/code", { email }, { anonymous: true, signal });
export const register = (c: ClientConfig, body: { email: string; password: string; display_name: string; locale?: string; timezone?: string }, signal?: AbortSignal) =>
  postJson<LoginResult>(c, "/api/v1/auth/register", body, { anonymous: true, signal });
export const requestPasswordReset = (c: ClientConfig, email: string, signal?: AbortSignal) =>
  postJson<{ accepted: boolean }>(c, "/api/v1/auth/password/forgot", { email }, { anonymous: true, signal });
export const resetPassword = (c: ClientConfig, token: string, password: string) =>
  postJson<void>(c, "/api/v1/auth/password/reset", { token, password }, { anonymous: true });
export const previewInvitation = (c: ClientConfig, token: string, signal?: AbortSignal) =>
  request<InvitationPreview>(c, withQuery("/api/v1/auth/invitations/preview", { token }), { anonymous: true, signal });
export const acceptInvitation = (c: ClientConfig, token: string, signal?: AbortSignal) => postJson<Member>(c, "/api/v1/auth/invitations/accept", { token }, { signal });
export const getSession = (c: ClientConfig, signal?: AbortSignal) => getJson<Session>(c, "/api/v1/auth/session", signal);
export const logout = (c: ClientConfig) => deleteJson<void>(c, "/api/v1/auth/session");
export const updateMe = (c: ClientConfig, patch: ProfilePatch, signal?: AbortSignal) => patchJson<User>(c, "/api/v1/me", patch, { signal });

// Workspace lifecycle, members, invitations, roles, connections, fields, search, and audit logs
export * from "./api/workspace";

// Workspace SSE event stream
export type StreamStatus = "connecting" | "open" | "closed" | "error" | "reconnecting";
interface StreamOptions {
  onFrame: (frame: StreamFrame) => void; onStatus?: (status: StreamStatus, failure?: ApiFailure) => void;
  onFailure?: (failure: ApiFailure) => void; afterSequence?: number; signal: AbortSignal; fetchImpl?: typeof fetch;
}

/** Opens the workspace event SSE stream and emits decoded frames until closed or aborted. */
export async function streamWorkspaceEvents(config: ClientConfig, options: StreamOptions): Promise<void> {
  const { workspaceId, token } = config;
  if (!workspaceId || !token) throw new Error("workspaceId and token are required to stream events");
  options.onStatus?.("connecting");
  const res = await (options.fetchImpl ?? fetch)(streamUrl(config.baseUrl, workspaceId, options.afterSequence ?? 0), {
    method: "GET", headers: { Accept: "text/event-stream", Authorization: `Bearer ${token}` }, signal: options.signal,
  });
  if (!res.ok) {
    const failure = await readFailure(res);
    options.onStatus?.("error", failure);
    options.onFailure?.(failure);
    return;
  }
  if (!res.body) { options.onStatus?.("closed"); return; }
  options.onStatus?.("open");
  try {
    await readSseBody(res.body, (events) => { for (const raw of events) { const f = toStreamFrame(raw); if (f) options.onFrame(f); } });
    options.onStatus?.("closed");
  } catch (error) {
    if (options.signal.aborted) { options.onStatus?.("closed"); return; }
    options.onStatus?.("error");
    throw error;
  }
}
