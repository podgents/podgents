import { baseUrl, getJson, parseResponseFailure, postJson, putJson, requireWorkspace, withQuery, workspacePath, type ClientConfig } from "./api";
import { ApiFailure } from "./errors";
import { SseDecoder } from "./sse";

export type NotificationSeverity = "info" | "success" | "warning" | "error";
export interface NotificationItem { sequence: number; id: string; category: string; type: string; severity: NotificationSeverity; title: string; body: string; link: string; metadata?: Record<string, unknown>; created_at: string; read_at?: string }
export interface NotificationPage { items: NotificationItem[]; unread: number; cursor: number; has_more: boolean }
export interface NotificationTypePreference { type: string; label: string; description: string; severity: NotificationSeverity; enabled: boolean }
export interface NotificationCategoryPreference { key: string; label: string; description: string; types: NotificationTypePreference[] }
export interface NotificationPreferences { categories: NotificationCategoryPreference[] }
export interface NotificationReadEvent { ids?: string[]; all: boolean; unread: number }
export interface NotificationPreferenceUpdate { type: string; enabled: boolean }
export type NotificationFrame = { kind: "notification"; item: NotificationItem } | { kind: "read"; read: NotificationReadEvent } | { kind: "reset"; reason: string; latestSequence: number } | { kind: "heartbeat"; latestSequence: number };
export interface NotificationStreamOptions { after: number; signal: AbortSignal; onFrame: (frame: NotificationFrame) => void; fetchImpl?: typeof fetch }
export const RUN_NOTIFICATION_TYPES = ["agent.run_succeeded", "agent.run_failed", "agent.run_result_unknown"];

const ws = (c: ClientConfig, s: string) => workspacePath(requireWorkspace(c), s);
export const listNotifications = (c: ClientConfig, q: { unread?: boolean; before?: number; limit?: number } = {}, s?: AbortSignal) => getJson<NotificationPage>(c, ws(c, withQuery("/notifications", { unread: q.unread ? "true" : undefined, before: q.before && q.before > 0 ? q.before : undefined, limit: q.limit || undefined })), s);
export const markNotificationsRead = (c: ClientConfig, ids: string[]) => postJson<{ unread: number }>(c, ws(c, "/notifications/read"), { ids });
export const markNotificationsForLink = (c: ClientConfig, link: string, types: readonly string[] = []) => postJson<{ unread: number }>(c, ws(c, "/notifications/read-by-link"), types.length ? { link, types } : { link });
export const getNotificationPreferences = (c: ClientConfig, locale: string, s?: AbortSignal) => getJson<NotificationPreferences>(c, ws(c, withQuery("/notification-preferences", { locale })), s);
export const saveNotificationPreferences = (c: ClientConfig, items: NotificationPreferenceUpdate[], locale: string) => putJson<NotificationPreferences>(c, ws(c, withQuery("/notification-preferences", { locale })), { items });

const seqOf = (v: unknown) => { const n = typeof v === "number" ? v : Number.parseInt(String(v ?? ""), 10); return Number.isFinite(n) && n >= 0 ? n : null; };
export function toNotificationFrame(raw: { event: string; id?: string; data: string }): NotificationFrame | null {
  let p: Record<string, unknown> | null = null;
  try { const v = JSON.parse(raw.data); p = typeof v === "object" && v !== null ? (v as Record<string, unknown>) : null; } catch { return null; }
  if (!p) return null;
  if (raw.event === "notification") { const seq = typeof p.id === "string" && typeof p.title === "string" ? (seqOf(raw.id) ?? seqOf(p.sequence)) : null; return seq === null ? null : { kind: "notification", item: { ...(p as unknown as NotificationItem), sequence: seq } }; }
  if (raw.event === "read") return typeof p.all === "boolean" && typeof p.unread === "number" ? { kind: "read", read: { ids: Array.isArray(p.ids) ? p.ids.filter((id): id is string => typeof id === "string") : undefined, all: p.all, unread: p.unread } } : null;
  if (raw.event === "stream.reset") return { kind: "reset", reason: typeof p.reason === "string" ? p.reason : "unknown", latestSequence: seqOf(p.latest_sequence) ?? 0 };
  return raw.event === "heartbeat" ? { kind: "heartbeat", latestSequence: seqOf(p.latest_sequence) ?? 0 } : null;
}

export async function streamNotifications(config: ClientConfig, options: NotificationStreamOptions): Promise<void> {
  const { workspaceId, token } = config;
  if (!workspaceId || !token) throw new Error("workspaceId and token are required");
  const res = await (options.fetchImpl ?? fetch)(`${baseUrl(config)}${workspacePath(workspaceId, `/notifications/stream?after=${Math.max(0, options.after)}`)}`, { method: "GET", headers: { Accept: "text/event-stream", Authorization: `Bearer ${token}` }, signal: options.signal });
  if (!res.ok) throw (await parseResponseFailure(res)) ?? new ApiFailure({ code: "internal_error", message_key: "error.internal_error", retryable: true, schema_version: "v1", details: { status: res.status } });
  if (!res.body) return;
  const decoder = new SseDecoder(), reader = res.body.getReader(), td = new TextDecoder();
  const emit = (evts: { event: string; id?: string; data: string }[]) => { for (const r of evts) { const f = toNotificationFrame(r); if (f) options.onFrame(f); } };
  try { for (;;) { const { value, done } = await reader.read(); if (done) break; emit(decoder.push(td.decode(value, { stream: true }))); } emit(decoder.flush()); }
  catch (e) { if (!options.signal.aborted) throw e; } finally { reader.releaseLock(); }
}
