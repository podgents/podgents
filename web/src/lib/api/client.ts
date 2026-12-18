import type { InstanceMeta } from "@contracts/meta";

import { ApiFailure, parseApiFailure } from "../errors";

export type Meta = InstanceMeta;

export interface ClientConfig {
  /** Control-plane root URL (without /api/v1). Empty means same origin as the page. */
  baseUrl: string;
  workspaceId?: string;
  token?: string;
}

export type QueryParamValue = string | number | boolean | null | undefined;

export interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "PUT" | "DELETE";
  body?: unknown;
  token?: string;
  signal?: AbortSignal;
  /** Idempotency key; auto-generated for side-effecting methods when omitted. */
  idempotencyKey?: string;
  /** Optimistic concurrency: resource version. */
  ifMatch?: string | number;
  /** Anonymous endpoints such as OAuth/login do not send a token. */
  anonymous?: boolean;
}

export interface PageMeta {
  hasMore: boolean;
  nextCursor: string | null;
  /** Whether the server declared pagination headers; without them, treat the response as the complete set. */
  declared: boolean;
  /** Collection totals declared by `X-PodGents-Count-<name>`; independent of the requested window. */
  counts?: Record<string, number>;
}

export interface PageResult<T> {
  data: T;
  page: PageMeta;
}

const UNAVAILABLE_HTTP_STATUSES = new Set([404, 502, 503, 504]);
const MUTATING_METHODS = new Set(["POST", "PATCH", "PUT", "DELETE"]);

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

/** Parses a structured ApiFailure from an error response body, returning null if absent. */
export async function parseResponseFailure(response: Response): Promise<ApiFailure | null> {
  let body: unknown = null;
  try {
    body = await response.json();
  } catch {
    body = null;
  }
  return parseApiFailure(body);
}

/** Reads an error response into an ApiFailure with HTTP-status fallbacks. */
export async function readFailure(response: Response): Promise<ApiFailure> {
  const failure = await parseResponseFailure(response);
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

/** Strips trailing slashes from the configured control-plane base URL. */
export function baseUrl(config: ClientConfig): string {
  return config.baseUrl.replace(/\/+$/, "");
}

/** Encodes a single URL path segment. */
export function encodeSegment(value: string | number): string {
  return encodeURIComponent(String(value));
}

/** Builds a workspace-scoped API path under `/api/v1/workspaces/{workspaceId}`. */
export function workspacePath(workspaceId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

/** Returns the configured workspace ID or throws when missing. */
export function requireWorkspace(config: ClientConfig): string {
  if (!config.workspaceId) throw new Error("workspaceId is required");
  return config.workspaceId;
}

/** Builds a full workspace-scoped API URL prefixed with `baseUrl(config)`. */
export function workspaceUrl(config: ClientConfig, workspaceId: string, suffix = ""): string {
  return `${baseUrl(config)}${workspacePath(workspaceId, suffix)}`;
}

/** Serializes defined, non-empty query parameters into a URL query string without a leading `?`. */
export function buildQuery(params?: Record<string, QueryParamValue>): string {
  if (!params) return "";
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    search.set(key, String(value));
  }
  return search.toString();
}

/** Appends serialized query parameters to a path when at least one parameter is present. */
export function withQuery(path: string, params?: Record<string, QueryParamValue>): string {
  const qs = buildQuery(params);
  if (!qs) return path;
  return `${path}${path.includes("?") ? "&" : "?"}${qs}`;
}

/** Fetches instance metadata readable before login. */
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

/** Generates a per-operation Idempotency-Key header value for side-effecting requests. */
export function idempotencyKey(): string {
  const crypto = globalThis.crypto;
  if (crypto && typeof crypto.randomUUID === "function") return crypto.randomUUID();
  return `k-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** Generates a one-time OAuth state value. */
export function randomState(): string {
  return idempotencyKey();
}

async function sendRequest(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<Response> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  const authToken = options.token ?? config.token;
  if (!options.anonymous && authToken) headers.Authorization = `Bearer ${authToken}`;
  if (MUTATING_METHODS.has(method)) headers["Idempotency-Key"] = options.idempotencyKey ?? idempotencyKey();
  if (options.ifMatch !== undefined && options.ifMatch !== "") headers["If-Match"] = String(options.ifMatch);

  const response = await fetch(`${baseUrl(config)}${path}`, {
    method,
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal ?? null,
  });

  if (!response.ok) throw await readFailure(response);
  return response;
}

/** Unified request entry: returns JSON on success (undefined for 204), throws `ApiFailure` on failure. */
export async function request<T>(config: ClientConfig, path: string, options: RequestOptions = {}): Promise<T> {
  const response = await sendRequest(config, path, options);
  if (response.status === 204) return undefined as T;
  const text = await response.text();
  if (!text) return undefined as T;
  return parseJsonBody<T>(text, response.status);
}

/** Unified request entry that parses pagination headers; otherwise identical to `request`. */
export async function requestPage<T>(
  config: ClientConfig,
  path: string,
  options: RequestOptions = {},
): Promise<PageResult<T>> {
  const response = await sendRequest(config, path, options);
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

/** Sends a GET request expecting a JSON payload. */
export function getJson<T>(config: ClientConfig, path: string, signal?: AbortSignal): Promise<T> {
  return request<T>(config, path, { signal });
}

/** Sends a POST request with an optional JSON body. */
export function postJson<T>(
  config: ClientConfig,
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, "method" | "body">,
): Promise<T> {
  return request<T>(config, path, { ...options, method: "POST", body });
}

/** Sends a PATCH request with an optional JSON body. */
export function patchJson<T>(
  config: ClientConfig,
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, "method" | "body">,
): Promise<T> {
  return request<T>(config, path, { ...options, method: "PATCH", body });
}

/** Sends a PUT request with an optional JSON body. */
export function putJson<T>(
  config: ClientConfig,
  path: string,
  body?: unknown,
  options?: Omit<RequestOptions, "method" | "body">,
): Promise<T> {
  return request<T>(config, path, { ...options, method: "PUT", body });
}

/** Sends a DELETE request. */
export function deleteJson<T = void>(
  config: ClientConfig,
  path: string,
  options?: Omit<RequestOptions, "method">,
): Promise<T> {
  return request<T>(config, path, { ...options, method: "DELETE" });
}

export interface WorkspaceResourceClient {
  base: (workspaceId: string, suffix?: string, query?: Record<string, QueryParamValue>) => string;
  item: (workspaceId: string, id: string, suffix?: string, query?: Record<string, QueryParamValue>) => string;
  list: <T>(
    config: ClientConfig,
    workspaceId: string,
    query?: Record<string, QueryParamValue>,
    signal?: AbortSignal,
  ) => Promise<T>;
  listPage: <T>(
    config: ClientConfig,
    workspaceId: string,
    query?: Record<string, QueryParamValue>,
    signal?: AbortSignal,
  ) => Promise<PageResult<T>>;
  get: <T>(config: ClientConfig, workspaceId: string, id: string, signal?: AbortSignal) => Promise<T>;
  create: <T>(
    config: ClientConfig,
    workspaceId: string,
    body?: unknown,
    options?: Omit<RequestOptions, "method" | "body">,
  ) => Promise<T>;
  patch: <T>(
    config: ClientConfig,
    workspaceId: string,
    id: string,
    body?: unknown,
    options?: Omit<RequestOptions, "method" | "body">,
  ) => Promise<T>;
  put: <T>(
    config: ClientConfig,
    workspaceId: string,
    id: string,
    body?: unknown,
    options?: Omit<RequestOptions, "method" | "body">,
  ) => Promise<T>;
  remove: <T = void>(
    config: ClientConfig,
    workspaceId: string,
    id: string,
    options?: Omit<RequestOptions, "method">,
  ) => Promise<T>;
}

/** Creates a lightweight CRUD helper bound to a workspace-scoped collection path (e.g. `/roles`). */
export function createWorkspaceResourceClient(resourcePath: string): WorkspaceResourceClient {
  const base = (workspaceId: string, suffix = "", query?: Record<string, QueryParamValue>) =>
    workspacePath(workspaceId, withQuery(`${resourcePath}${suffix}`, query));
  const item = (workspaceId: string, id: string, suffix = "", query?: Record<string, QueryParamValue>) =>
    base(workspaceId, `/${encodeSegment(id)}${suffix}`, query);
  return {
    base,
    item,
    list: <T>(
      config: ClientConfig,
      workspaceId: string,
      query?: Record<string, QueryParamValue>,
      signal?: AbortSignal,
    ) => getJson<T>(config, base(workspaceId, "", query), signal),
    listPage: <T>(
      config: ClientConfig,
      workspaceId: string,
      query?: Record<string, QueryParamValue>,
      signal?: AbortSignal,
    ) => requestPage<T>(config, base(workspaceId, "", query), { signal }),
    get: <T>(config: ClientConfig, workspaceId: string, id: string, signal?: AbortSignal) =>
      getJson<T>(config, item(workspaceId, id), signal),
    create: <T>(
      config: ClientConfig,
      workspaceId: string,
      body?: unknown,
      options?: Omit<RequestOptions, "method" | "body">,
    ) => postJson<T>(config, base(workspaceId), body, options),
    patch: <T>(
      config: ClientConfig,
      workspaceId: string,
      id: string,
      body?: unknown,
      options?: Omit<RequestOptions, "method" | "body">,
    ) => patchJson<T>(config, item(workspaceId, id), body, options),
    put: <T>(
      config: ClientConfig,
      workspaceId: string,
      id: string,
      body?: unknown,
      options?: Omit<RequestOptions, "method" | "body">,
    ) => putJson<T>(config, item(workspaceId, id), body, options),
    remove: <T = void>(
      config: ClientConfig,
      workspaceId: string,
      id: string,
      options?: Omit<RequestOptions, "method">,
    ) => deleteJson<T>(config, item(workspaceId, id), options),
  };
}

/** Triggers a browser file download from a Blob and revokes the object URL. */
export function triggerBlobDownload(blob: Blob, filename: string, revokeDelayMs?: number): void {
  if (typeof window === "undefined" || typeof document === "undefined") return;
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.rel = "noopener";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  if (revokeDelayMs !== undefined) {
    window.setTimeout(() => URL.revokeObjectURL(url), revokeDelayMs);
  } else {
    URL.revokeObjectURL(url);
  }
}
