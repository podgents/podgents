import { baseUrl, request, type ClientConfig } from "./api";
import { ApiFailure, parseApiFailure } from "./errors";
import { SseDecoder } from "./sse";

/**
 * Personal in-app notifications.
 *
 * The server returns already-localized title/body for the recipient; the UI only maps category,
 * severity and time. Preferences are grouped by category, mirroring the permission matrix.
 */

export type NotificationSeverity = "info" | "success" | "warning" | "error";

export interface NotificationItem {
  sequence: number;
  id: string;
  category: string;
  type: string;
  severity: NotificationSeverity;
  title: string;
  body: string;
  link: string;
  metadata?: Record<string, unknown>;
  created_at: string;
  read_at?: string;
}

export interface NotificationPage {
  items: NotificationItem[];
  unread: number;
  cursor: number;
  has_more: boolean;
}

export interface NotificationTypePreference {
  type: string;
  label: string;
  description: string;
  severity: NotificationSeverity;
  enabled: boolean;
}

export interface NotificationCategoryPreference {
  key: string;
  label: string;
  description: string;
  types: NotificationTypePreference[];
}

export interface NotificationPreferences {
  categories: NotificationCategoryPreference[];
}

export interface NotificationReadEvent {
  ids?: string[];
  all: boolean;
  unread: number;
}

export interface NotificationPreferenceUpdate {
  type: string;
  enabled: boolean;
}

export type NotificationFrame =
  | { kind: "notification"; item: NotificationItem }
  | { kind: "read"; read: NotificationReadEvent }
  | { kind: "reset"; reason: string; latestSequence: number }
  | { kind: "heartbeat"; latestSequence: number };

function workspacePath(config: ClientConfig, suffix: string): string {
  if (!config.workspaceId) throw new Error("workspaceId is required");
  return `/api/v1/workspaces/${encodeURIComponent(config.workspaceId)}${suffix}`;
}

export function listNotifications(
  config: ClientConfig,
  query: { unread?: boolean; before?: number; limit?: number } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams();
  if (query.unread) params.set("unread", "true");
  if (query.before && query.before > 0) params.set("before", String(query.before));
  if (query.limit) params.set("limit", String(query.limit));
  const suffix = params.toString() ? `/notifications?${params.toString()}` : "/notifications";
  return request<NotificationPage>(config, workspacePath(config, suffix), { signal });
}

export function markNotificationsRead(config: ClientConfig, ids: string[]) {
  return request<{ unread: number }>(config, workspacePath(config, "/notifications/read"), {
    method: "POST",
    body: { ids },
  });
}

/** Run outcome notifications; they stop being unread once the topic holding the run is read. */
export const RUN_NOTIFICATION_TYPES = ["agent.run_succeeded", "agent.run_failed", "agent.run_result_unknown"];

/** Marks every unread notification pointing at one destination, optionally limited to some types. */
export function markNotificationsForLink(config: ClientConfig, link: string, types: readonly string[] = []) {
  return request<{ unread: number }>(config, workspacePath(config, "/notifications/read-by-link"), {
    method: "POST",
    body: types.length > 0 ? { link, types } : { link },
  });
}

export function getNotificationPreferences(config: ClientConfig, locale: string, signal?: AbortSignal) {
  const params = new URLSearchParams({ locale });
  return request<NotificationPreferences>(
    config,
    workspacePath(config, `/notification-preferences?${params.toString()}`),
    { signal },
  );
}

export function saveNotificationPreferences(
  config: ClientConfig,
  items: NotificationPreferenceUpdate[],
  locale: string,
) {
  const params = new URLSearchParams({ locale });
  return request<NotificationPreferences>(
    config,
    workspacePath(config, `/notification-preferences?${params.toString()}`),
    { method: "PUT", body: { items } },
  );
}

interface RawSseEvent {
  event: string;
  id?: string;
  data: string;
}

function safeJson(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null ? (value as Record<string, unknown>) : null;
}

function sequenceOf(value: unknown): number | null {
  const parsed = typeof value === "number" ? value : Number.parseInt(String(value ?? ""), 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null;
}

/** Parses one SSE frame into a notification fact; unknown or malformed frames are ignored. */
export function toNotificationFrame(raw: RawSseEvent): NotificationFrame | null {
  const payload = asRecord(safeJson(raw.data));
  if (!payload) return null;
  switch (raw.event) {
    case "notification": {
      if (typeof payload.id !== "string" || typeof payload.title !== "string") return null;
      const sequence = sequenceOf(raw.id) ?? sequenceOf(payload.sequence);
      if (sequence === null) return null;
      return { kind: "notification", item: { ...(payload as unknown as NotificationItem), sequence } };
    }
    case "read": {
      if (typeof payload.all !== "boolean" || typeof payload.unread !== "number") return null;
      const ids = Array.isArray(payload.ids)
        ? payload.ids.filter((id): id is string => typeof id === "string")
        : undefined;
      return { kind: "read", read: { ids, all: payload.all, unread: payload.unread } };
    }
    case "stream.reset":
      return {
        kind: "reset",
        reason: typeof payload.reason === "string" ? payload.reason : "unknown",
        latestSequence: sequenceOf(payload.latest_sequence) ?? 0,
      };
    case "heartbeat":
      return { kind: "heartbeat", latestSequence: sequenceOf(payload.latest_sequence) ?? 0 };
    default:
      return null;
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
  return new ApiFailure({
    code: "internal_error",
    message_key: "error.internal_error",
    retryable: true,
    schema_version: "v1",
    details: { status: response.status },
  });
}

export interface NotificationStreamOptions {
  after: number;
  signal: AbortSignal;
  onFrame: (frame: NotificationFrame) => void;
  fetchImpl?: typeof fetch;
}

/**
 * Opens the caller's notification stream and reads until it ends. The caller owns reconnection;
 * the stream ends normally when the server closes it.
 */
export async function streamNotifications(config: ClientConfig, options: NotificationStreamOptions): Promise<void> {
  const { workspaceId, token } = config;
  if (!workspaceId || !token) throw new Error("workspaceId and token are required");
  const doFetch = options.fetchImpl ?? fetch;
  const url = `${baseUrl(config)}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/notifications/stream?after=${Math.max(0, options.after)}`;
  const response = await doFetch(url, {
    method: "GET",
    headers: { Accept: "text/event-stream", Authorization: `Bearer ${token}` },
    signal: options.signal,
  });
  if (!response.ok) throw await readFailure(response);
  if (!response.body) return;

  const decoder = new SseDecoder();
  const reader = response.body.getReader();
  const textDecoder = new TextDecoder();
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      for (const raw of decoder.push(textDecoder.decode(value, { stream: true }))) {
        const frame = toNotificationFrame(raw);
        if (frame) options.onFrame(frame);
      }
    }
    for (const raw of decoder.flush()) {
      const frame = toNotificationFrame(raw);
      if (frame) options.onFrame(frame);
    }
  } catch (error) {
    if (options.signal.aborted) return;
    throw error;
  } finally {
    reader.releaseLock();
  }
}
