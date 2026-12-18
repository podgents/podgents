import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import {
  getBot,
  getBotMemory,
  listBotFollowups,
  listBotMemoryEntries,
  listBotRoutines,
  listBotTakeovers,
  listBotTodos,
  listBotWakeups,
  listBotWatchers,
  listBotWebhooks,
  listTopicTakeovers,
  type BotMemory,
  type BotMemoryEntry,
  type BotTakeover,
  type BotTodo,
  type BotView,
  type BotWakeup,
  type BotWatcher,
  type BotWebhook,
} from "@/lib/bot";
import type { Workflow } from "@/lib/workflows";

import {
  botResourceScope,
  isBotClientReady,
  useEventRefresh,
  useLiveFetch,
  type BotStreamSource,
  type LiveResourceState,
} from "./liveResource";

const BOT_STATUS_EVENT_TYPES = new Set([
  "bot.updated",
  "bot.wakeup.updated",
  "bot.watcher.updated",
  "bot.webhook.updated",
  "bot.takeover.updated",
  "bot.todo.updated",
  "bot.memory.updated",
  "bot.memory_entry.updated",
  "run.queued",
  "run.started",
  "run.succeeded",
  "run.failed",
  "run.cancelled",
  "run.no_reply",
  "run.waiting",
  "operation.requested",
  "operation.decided",
  "operation.expired",
  "operation.voided",
]);

function useBotResource<T>(
  config: ClientConfig,
  agentId: string,
  resourceKey: string,
  options: { enabled?: boolean; stream?: BotStreamSource } | undefined,
  loader: (workspaceId: string, signal: AbortSignal) => Promise<T>,
  predicate: (envelope: EventEnvelope) => boolean,
): LiveResourceState<T> {
  const ready = isBotClientReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<T>(botResourceScope(config, agentId, resourceKey), ready, (signal) =>
    loader(workspaceId, signal),
  );
  useEventRefresh(options?.stream, ready, predicate, state.reload);
  return state;
}

/** Loads the combined Bot configuration and live derived status, refreshing on relevant SSE events. */
export function useBot(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isBotClientReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotView>(botResourceScope(config, agentId, "bot"), ready, (signal) =>
    getBot(config, workspaceId, agentId, signal),
  );
  const homeTopicId = state.data?.home_topic_id;

  useEventRefresh(
    options?.stream,
    ready,
    (envelope) => {
      if (!BOT_STATUS_EVENT_TYPES.has(envelope.type)) return false;
      if (envelope.subject?.agent_id === agentId) return true;
      if (homeTopicId && envelope.subject?.topic_id === homeTopicId) return true;
      return false;
    },
    state.reload,
  );

  return state;
}

/** Loads the persistent MEMORY.md document and stays updated on `bot.memory.updated` events. */
export function useBotMemory(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  return useBotResource<BotMemory>(
    config,
    agentId,
    "memory",
    options,
    (workspaceId, signal) => getBotMemory(config, workspaceId, agentId, signal),
    (envelope) => envelope.type === "bot.memory.updated" && envelope.subject?.agent_id === agentId,
  );
}

/** Loads structured long-term memory entries and refreshes on `bot.memory_entry.updated` SSE events. */
export function useBotMemoryEntries(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; status?: "active" | "archived" | "superseded" | "all" },
) {
  const status = options?.status ?? "all";
  return useBotResource<BotMemoryEntry[]>(
    config,
    agentId,
    `memory-entries:${status}`,
    options,
    (workspaceId, signal) => listBotMemoryEntries(config, workspaceId, agentId, { status, limit: 200 }, signal),
    (envelope) => envelope.type === "bot.memory_entry.updated" && envelope.subject?.agent_id === agentId,
  );
}

/** Loads all Open Work todos for a Bot and refreshes on `bot.todo.updated` events. */
export function useBotTodos(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  return useBotResource<BotTodo[]>(
    config,
    agentId,
    "todos",
    options,
    (workspaceId, signal) => listBotTodos(config, workspaceId, agentId, undefined, signal),
    (envelope) => envelope.type === "bot.todo.updated" && envelope.subject?.agent_id === agentId,
  );
}

/** Loads scheduled one-time follow-ups and refreshes when follow-ups or linked todos change. */
export function useBotFollowups(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const limit = options?.limit ?? 50;
  return useBotResource<BotWakeup[]>(
    config,
    agentId,
    `followups:${limit}`,
    options,
    (workspaceId, signal) => listBotFollowups(config, workspaceId, agentId, { status: "scheduled", limit }, signal),
    (envelope) =>
      (envelope.type === "bot.wakeup.updated" || envelope.type === "bot.todo.updated") &&
      envelope.subject?.agent_id === agentId,
  );
}

/** Loads recent wakeup records for a Bot and refreshes on `bot.wakeup.updated` events. */
export function useBotWakeups(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const limit = options?.limit ?? 40;
  return useBotResource<BotWakeup[]>(
    config,
    agentId,
    `wakeups:${limit}`,
    options,
    (workspaceId, signal) => listBotWakeups(config, workspaceId, agentId, { limit }, signal),
    (envelope) => envelope.type === "bot.wakeup.updated" && envelope.subject?.agent_id === agentId,
  );
}

/** Loads active automation routines bound to a Bot and refreshes when routine wakeups fire. */
export function useBotRoutines(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  return useBotResource<Workflow[]>(
    config,
    agentId,
    "routines",
    options,
    (workspaceId, signal) => listBotRoutines(config, workspaceId, agentId, signal),
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "routine";
      }
      return false;
    },
  );
}

/** Loads zero-token change watchers configured for a Bot and refreshes on watcher/wakeup SSE events. */
export function useBotWatchers(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  return useBotResource<BotWatcher[]>(
    config,
    agentId,
    "watchers",
    options,
    (workspaceId, signal) => listBotWatchers(config, workspaceId, agentId, signal),
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.watcher.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "watcher";
      }
      return false;
    },
  );
}

/** Loads signed inbound webhooks configured for a Bot and refreshes on webhook/wakeup SSE events. */
export function useBotWebhooks(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  return useBotResource<BotWebhook[]>(
    config,
    agentId,
    "webhooks",
    options,
    (workspaceId, signal) => listBotWebhooks(config, workspaceId, agentId, signal),
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.webhook.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "webhook";
      }
      return false;
    },
  );
}

/** Loads human takeover cards for a Bot and refreshes on `bot.takeover.updated` SSE events. */
export function useBotTakeovers(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const limit = options?.limit ?? 50;
  return useBotResource<BotTakeover[]>(
    config,
    agentId,
    `takeovers:${limit}`,
    options,
    (workspaceId, signal) => listBotTakeovers(config, workspaceId, agentId, { limit }, signal),
    (envelope) => envelope.type === "bot.takeover.updated" && envelope.subject?.agent_id === agentId,
  );
}

/** Loads human takeover cards requested inside a topic and refreshes on `bot.takeover.updated` SSE events. */
export function useTopicTakeovers(
  config: ClientConfig,
  topicId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const workspaceId = config.workspaceId ?? "";
  const ready = Boolean(config.token && workspaceId && topicId) && (options?.enabled ?? true);
  const limit = options?.limit ?? 50;
  const scope = `${config.baseUrl}|${workspaceId}|topic:${topicId}|takeovers:${limit}`;
  const state = useLiveFetch<BotTakeover[]>(scope, ready, (signal) =>
    listTopicTakeovers(config, workspaceId, topicId, { limit }, signal),
  );

  useEventRefresh(
    options?.stream,
    ready,
    (envelope) =>
      envelope.type === "bot.takeover.updated" &&
      (!envelope.subject?.topic_id || envelope.subject.topic_id === topicId),
    state.reload,
  );

  return state;
}
