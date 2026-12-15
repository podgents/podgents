import { baseUrl, request, type ClientConfig } from "@/lib/api";
import type { BotStageTicket } from "@/lib/bot";
import type { StageDisplayMode } from "@/lib/desktop";
import { ApiFailure, parseApiFailure } from "@/lib/errors";

export const TOPIC_STAGE_MODE_STORAGE_KEY = "podgents.topicStageDisplayMode";
const TOPIC_STAGE_MODE_EVENT = "podgents:topic-stage-mode";

export interface TopicStageTicketInput {
  agent_id: string;
  session_name?: string;
  takeover_id?: string;
  max_fps?: number;
  max_width?: number;
  quality?: number;
}

export interface TopicStageTicket extends BotStageTicket {
  topic_id?: string;
  topic_title?: string;
  agent_id?: string;
  agent_name?: string;
}

function compactStageId(raw: string, maxLen: number): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]/g, "")
    .slice(0, maxLen);
}

/** Derives the deterministic persistent browser session name matching Go `v1.BotBrowserSessionName`. */
export function botBrowserSessionName(agentId: string): string {
  const shortAgent = compactStageId(agentId, 12);
  return shortAgent ? `bot-${shortAgent}` : "bot-default";
}

/** Derives the deterministic agent-browser session name matching Go `v1.TopicBrowserSessionName`. */
export function topicBrowserSessionName(topicId: string, agentId: string): string {
  const shortTopic = compactStageId(topicId, 8);
  const shortAgent = compactStageId(agentId, 8);
  if (shortTopic && shortAgent) return `topic-${shortTopic}-${shortAgent}`;
  if (shortTopic) return `topic-${shortTopic}`;
  if (shortAgent) return `agent-${shortAgent}`;
  return "default";
}

/** Reads the persisted topic stage display preference, defaulting to embedded mode. */
export function readTopicStageDisplayMode(): StageDisplayMode {
  if (typeof window === "undefined") return "embedded";
  try {
    return window.localStorage.getItem(TOPIC_STAGE_MODE_STORAGE_KEY) === "window" ? "window" : "embedded";
  } catch {
    return "embedded";
  }
}

/** Persists the topic stage display preference and notifies sibling topic panes. */
export function writeTopicStageDisplayMode(mode: StageDisplayMode): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(TOPIC_STAGE_MODE_STORAGE_KEY, mode);
  } catch {
    /* Ignore storage quota or sandbox restrictions. */
  }
  window.dispatchEvent(new CustomEvent<StageDisplayMode>(TOPIC_STAGE_MODE_EVENT, { detail: mode }));
}

/** Subscribes to in-tab display mode changes across mounted topic panes. */
export function subscribeTopicStageDisplayMode(listener: (mode: StageDisplayMode) => void): () => void {
  if (typeof window === "undefined") return () => undefined;
  const onCustom = (event: Event) => {
    const mode = (event as CustomEvent<StageDisplayMode>).detail;
    if (mode === "embedded" || mode === "window") listener(mode);
  };
  const onStorage = (event: StorageEvent) => {
    if (event.key !== TOPIC_STAGE_MODE_STORAGE_KEY) return;
    listener(event.newValue === "window" ? "window" : "embedded");
  };
  window.addEventListener(TOPIC_STAGE_MODE_EVENT, onCustom);
  window.addEventListener("storage", onStorage);
  return () => {
    window.removeEventListener(TOPIC_STAGE_MODE_EVENT, onCustom);
    window.removeEventListener("storage", onStorage);
  };
}

function topicStagePath(workspaceId: string, topicId: string, suffix: string): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/topics/${encodeURIComponent(topicId)}${suffix}`;
}

export function createTopicStageTicket(
  config: ClientConfig,
  workspaceId: string,
  topicId: string,
  body: TopicStageTicketInput,
  signal?: AbortSignal,
) {
  return request<TopicStageTicket>(config, topicStagePath(workspaceId, topicId, "/stage/tickets"), {
    method: "POST",
    body,
    signal,
  });
}

function parseFilenameFromDisposition(header: string | null, fallback: string): string {
  if (!header) return fallback;
  const star = /filename\*=UTF-8''([^;]+)/i.exec(header);
  if (star?.[1]) {
    try {
      return decodeURIComponent(star[1].trim());
    } catch {
      /* Fall back to quoted filename below. */
    }
  }
  const plain = /filename="([^"]+)"/i.exec(header);
  return plain?.[1]?.trim() || fallback;
}

/** Downloads one authorized JPEG screenshot from the active topic stage session. */
export async function downloadTopicStageScreenshot(
  config: ClientConfig,
  workspaceId: string,
  topicId: string,
  body: { agent_id: string; session_name?: string; takeover_id?: string; fresh?: boolean },
): Promise<string> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    Accept: "image/jpeg, image/png, application/json",
  };
  if (config.token) headers["Authorization"] = `Bearer ${config.token}`;
  const response = await fetch(`${baseUrl(config)}${topicStagePath(workspaceId, topicId, "/stage/screenshot")}`, {
    method: "POST",
    headers,
    body: JSON.stringify(body),
  });
  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    const parsed = parseApiFailure(payload);
    if (parsed) throw parsed;
    throw new ApiFailure({
      code: "unavailable",
      message_key: "error.unavailable",
      retryable: true,
      schema_version: "v1",
      details: { status: response.status },
    });
  }
  const blob = await response.blob();
  const fallback = `topic-stage-${body.session_name || "frame"}.jpg`;
  const filename = parseFilenameFromDisposition(response.headers.get("Content-Disposition"), fallback);
  if (typeof window !== "undefined" && typeof document !== "undefined") {
    const objectUrl = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = objectUrl;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
  }
  return filename;
}
