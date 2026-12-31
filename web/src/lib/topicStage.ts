import { baseUrl, encodeSegment, parseResponseFailure, postJson, triggerBlobDownload, workspacePath, type ClientConfig } from "@/lib/api";
import type { BotStageTicket } from "@/lib/bot";
import type { StageDisplayMode } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { readStorage, writeStorage } from "./storage";

export const TOPIC_STAGE_MODE_STORAGE_KEY = "podgents.topicStageDisplayMode";
const MODE_EVENT = "podgents:topic-stage-mode";
export interface TopicStageTicketInput { agent_id: string; session_name?: string; takeover_id?: string; max_fps?: number; max_width?: number; quality?: number }
export interface TopicStageTicket extends BotStageTicket { topic_id?: string; topic_title?: string; agent_id?: string; agent_name?: string }

const compact = (raw: string, n: number) => raw.trim().toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, n);
export const botBrowserSessionName = (agentId: string) => { const s = compact(agentId, 12); return s ? `bot-${s}` : "bot-default"; };
export function topicBrowserSessionName(topicId: string, agentId: string): string {
  const [t, a] = [compact(topicId, 8), compact(agentId, 8)];
  return t && a ? `topic-${t}-${a}` : t ? `topic-${t}` : a ? `agent-${a}` : "default";
}
export const isProjectTopicKind = (kind?: string | null): boolean =>
  kind === "project_lead" || kind === "project_task";
/** Returns the default browser session name for an agent in a topic, isolating project lead and task topics per topic. */
export function defaultTopicBrowserSessionName(
  topic: { id: string; kind?: string | null } | null | undefined,
  agentId: string,
  isBot: boolean,
): string {
  if (!topic) return isBot ? botBrowserSessionName(agentId) : topicBrowserSessionName("", agentId);
  if (isProjectTopicKind(topic.kind)) return topicBrowserSessionName(topic.id, agentId);
  if (topic.kind === "bot_home" || isBot) return botBrowserSessionName(agentId);
  return topicBrowserSessionName(topic.id, agentId);
}
export const readTopicStageDisplayMode = (): StageDisplayMode => (readStorage(TOPIC_STAGE_MODE_STORAGE_KEY) === "window" ? "window" : "embedded");
export function writeTopicStageDisplayMode(mode: StageDisplayMode): void {
  if (typeof window === "undefined") return;
  writeStorage(TOPIC_STAGE_MODE_STORAGE_KEY, mode);
  window.dispatchEvent(new CustomEvent<StageDisplayMode>(MODE_EVENT, { detail: mode }));
}
export function subscribeTopicStageDisplayMode(listener: (mode: StageDisplayMode) => void): () => void {
  if (typeof window === "undefined") return () => undefined;
  const onCustom = (e: Event) => { const m = (e as CustomEvent<StageDisplayMode>).detail; if (m === "embedded" || m === "window") listener(m); };
  const onStorage = (e: StorageEvent) => { if (e.key === TOPIC_STAGE_MODE_STORAGE_KEY) listener(e.newValue === "window" ? "window" : "embedded"); };
  window.addEventListener(MODE_EVENT, onCustom); window.addEventListener("storage", onStorage);
  return () => { window.removeEventListener(MODE_EVENT, onCustom); window.removeEventListener("storage", onStorage); };
}

const stagePath = (ws: string, topicId: string, s: string) => workspacePath(ws, `/topics/${encodeSegment(topicId)}${s}`);
export const createTopicStageTicket = (c: ClientConfig, ws: string, topicId: string, body: TopicStageTicketInput, s?: AbortSignal) =>
  postJson<TopicStageTicket>(c, stagePath(ws, topicId, "/stage/tickets"), body, { signal: s });

export async function downloadTopicStageScreenshot(
  config: ClientConfig, workspaceId: string, topicId: string, body: { agent_id: string; session_name?: string; takeover_id?: string; fresh?: boolean },
): Promise<string> {
  const headers: Record<string, string> = { "Content-Type": "application/json", Accept: "image/jpeg, image/png, application/json", ...(config.token ? { Authorization: `Bearer ${config.token}` } : {}) };
  const res = await fetch(`${baseUrl(config)}${stagePath(workspaceId, topicId, "/stage/screenshot")}`, { method: "POST", headers, body: JSON.stringify(body) });
  if (!res.ok) throw (await parseResponseFailure(res)) ?? new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { status: res.status } });
  const hdr = res.headers.get("Content-Disposition") ?? "";
  let filename = `topic-stage-${body.session_name || "frame"}.jpg`;
  const star = /filename\*=UTF-8''([^;]+)/i.exec(hdr)?.[1];
  if (star) { try { filename = decodeURIComponent(star.trim()); } catch { /* fallback */ } }
  else filename = /filename="([^"]+)"/i.exec(hdr)?.[1]?.trim() || filename;
  triggerBlobDownload(await res.blob(), filename, 1000);
  return filename;
}
