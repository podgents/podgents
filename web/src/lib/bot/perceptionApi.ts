import {
  baseUrl,
  deleteJson,
  encodeSegment,
  getJson,
  parseResponseFailure,
  patchJson,
  postJson,
  triggerBlobDownload,
  withQuery,
  workspacePath,
  type ClientConfig,
} from "../api";
import { ApiFailure } from "../errors";
import { botPath, ifMatchOf } from "./helpers";
import type {
  BotStageStatus,
  BotStageTicket,
  BotStageTicketInput,
  BotTakeover,
  BotTakeoverCreateInput,
  BotTakeoverFilter,
  BotTakeoverResolveInput,
  BotWatcher,
  BotWatcherCreateInput,
  BotWatcherRunResult,
  BotWatcherUpdateInput,
  BotWebhook,
  BotWebhookCreateInput,
  BotWebhookDeliveryResult,
  BotWebhookTestInput,
  BotWebhookUpdateInput,
  BotWebhookWithSecret,
} from "./perceptionTypes";

/** Bot watchers, inbound webhooks, human takeover workflow, and remote stage APIs. */

export function listBotWatchers(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return getJson<BotWatcher[]>(config, botPath(workspaceId, agentId, "/watchers"), signal);
}

export function createBotWatcher(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotWatcherCreateInput,
) {
  return postJson<BotWatcher>(config, botPath(workspaceId, agentId, "/watchers"), body);
}

export function updateBotWatcher(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  watcherId: string,
  body: BotWatcherUpdateInput,
  version?: number,
) {
  return patchJson<BotWatcher>(config, botPath(workspaceId, agentId, `/watchers/${encodeSegment(watcherId)}`), body, {
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotWatcher(config: ClientConfig, workspaceId: string, agentId: string, watcherId: string) {
  return deleteJson<void>(config, botPath(workspaceId, agentId, `/watchers/${encodeSegment(watcherId)}`));
}

export function runBotWatcher(config: ClientConfig, workspaceId: string, agentId: string, watcherId: string) {
  return postJson<BotWatcherRunResult>(config, botPath(workspaceId, agentId, `/watchers/${encodeSegment(watcherId)}/run`));
}

export function listBotWebhooks(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return getJson<BotWebhook[]>(config, botPath(workspaceId, agentId, "/webhooks"), signal);
}

export function createBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotWebhookCreateInput,
) {
  return postJson<BotWebhookWithSecret>(config, botPath(workspaceId, agentId, "/webhooks"), body);
}

export function updateBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  webhookId: string,
  body: BotWebhookUpdateInput,
  version?: number,
) {
  return patchJson<BotWebhook>(config, botPath(workspaceId, agentId, `/webhooks/${encodeSegment(webhookId)}`), body, {
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotWebhook(config: ClientConfig, workspaceId: string, agentId: string, webhookId: string) {
  return deleteJson<void>(config, botPath(workspaceId, agentId, `/webhooks/${encodeSegment(webhookId)}`));
}

export function rotateBotWebhookSecret(config: ClientConfig, workspaceId: string, agentId: string, webhookId: string) {
  return postJson<BotWebhookWithSecret>(
    config,
    botPath(workspaceId, agentId, `/webhooks/${encodeSegment(webhookId)}/rotate-secret`),
  );
}

export function testBotWebhook(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  webhookId: string,
  body?: BotWebhookTestInput,
) {
  return postJson<BotWebhookDeliveryResult>(
    config,
    botPath(workspaceId, agentId, `/webhooks/${encodeSegment(webhookId)}/test`),
    body,
  );
}

export function listBotTakeovers(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotTakeoverFilter,
  signal?: AbortSignal,
) {
  return getJson<BotTakeover[]>(
    config,
    botPath(workspaceId, agentId, "/takeovers", {
      status: filter?.status,
      topic_id: filter?.topic_id,
      limit: filter?.limit && filter.limit > 0 ? filter.limit : undefined,
    }),
    signal,
  );
}

export function listTopicTakeovers(
  config: ClientConfig,
  workspaceId: string,
  topicId: string,
  filter?: Omit<BotTakeoverFilter, "topic_id">,
  signal?: AbortSignal,
) {
  return getJson<BotTakeover[]>(
    config,
    workspacePath(
      workspaceId,
      withQuery(`/topics/${encodeSegment(topicId)}/takeovers`, {
        status: filter?.status,
        limit: filter?.limit && filter.limit > 0 ? filter.limit : undefined,
      }),
    ),
    signal,
  );
}

export function requestBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotTakeoverCreateInput,
) {
  return postJson<BotTakeover>(config, botPath(workspaceId, agentId, "/takeovers"), body);
}

export function startBotTakeover(config: ClientConfig, workspaceId: string, agentId: string, takeoverId: string) {
  return postJson<BotTakeover>(config, botPath(workspaceId, agentId, `/takeovers/${encodeSegment(takeoverId)}/start`));
}

export function releaseBotTakeover(config: ClientConfig, workspaceId: string, agentId: string, takeoverId: string) {
  return postJson<BotTakeover>(config, botPath(workspaceId, agentId, `/takeovers/${encodeSegment(takeoverId)}/release`));
}

export function completeBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return postJson<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeSegment(takeoverId)}/complete`),
    body,
  );
}

export function skipBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return postJson<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeSegment(takeoverId)}/skip`),
    body,
  );
}

export function cancelBotTakeover(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  takeoverId: string,
  body?: BotTakeoverResolveInput,
) {
  return postJson<BotTakeover>(
    config,
    botPath(workspaceId, agentId, `/takeovers/${encodeSegment(takeoverId)}/cancel`),
    body,
  );
}

export function getBotStageStatus(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  params?: { session_name?: string; takeover_id?: string },
  signal?: AbortSignal,
) {
  return getJson<BotStageStatus>(
    config,
    botPath(workspaceId, agentId, "/stage", {
      session_name: params?.session_name,
      takeover_id: params?.takeover_id,
    }),
    signal,
  );
}

export function createBotStageTicket(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: BotStageTicketInput,
  signal?: AbortSignal,
) {
  return postJson<BotStageTicket>(config, botPath(workspaceId, agentId, "/stage/tickets"), body ?? {}, { signal });
}

/** Builds the WebSocket URL for the remote stage relay with its short-lived signed ticket. */
export function botStageWebSocketUrl(config: ClientConfig, path: string, ticket: string): string {
  const root = baseUrl(config) || (typeof window !== "undefined" ? window.location.origin : "");
  const parsed = new URL(root);
  const scheme = parsed.protocol === "https:" ? "wss" : "ws";
  const prefix = parsed.pathname.replace(/\/+$/, "");
  return `${scheme}://${parsed.host}${prefix}${path}?ticket=${encodeURIComponent(ticket)}`;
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

/** Requests the current authorized remote stage frame as a binary JPEG download and triggers saving. */
export async function downloadBotStageScreenshot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: { session_name?: string; takeover_id?: string; fresh?: boolean },
): Promise<string> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    Accept: "image/jpeg, image/png, application/json",
  };
  if (config.token) headers["Authorization"] = `Bearer ${config.token}`;
  const response = await fetch(`${baseUrl(config)}${botPath(workspaceId, agentId, "/stage/screenshot")}`, {
    method: "POST",
    headers,
    body: JSON.stringify(body ?? {}),
  });
  if (!response.ok) {
    const parsed = await parseResponseFailure(response);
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
  const fallback = `bot-stage-${body?.session_name || "frame"}.jpg`;
  const filename = parseFilenameFromDisposition(response.headers.get("Content-Disposition"), fallback);
  triggerBlobDownload(blob, filename, 1000);
  return filename;
}
