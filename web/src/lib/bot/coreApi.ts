import {
  deleteJson,
  encodeSegment,
  getJson,
  patchJson,
  postJson,
  putJson,
  type ClientConfig,
} from "../api";
import { listBotWorkflows, type Workflow } from "../workflows";
import { botPath, ifMatchOf } from "./helpers";
import type {
  BotFollowupCreateInput,
  BotMemory,
  BotMemoryConsolidateResult,
  BotMemoryEntry,
  BotMemoryEntryCreateInput,
  BotMemoryEntryFilter,
  BotMemoryEntryUpdateInput,
  BotMemoryRecallInput,
  BotMemoryRecallResult,
  BotTodo,
  BotTodoCreateInput,
  BotTodoStatus,
  BotTodoUpdateInput,
  BotUpdateInput,
  BotView,
  BotWakeInput,
  BotWakeup,
  BotWakeupFilter,
  BotWakeupStatus,
} from "./types";

/** Bot lifecycle, memory, structured memory entries, todos, followups, wakeups, and routines APIs. */

export function getBot(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return getJson<BotView>(config, botPath(workspaceId, agentId), signal);
}

export function updateBot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotUpdateInput,
  version?: number,
) {
  return patchJson<BotView>(config, botPath(workspaceId, agentId), body, { ifMatch: ifMatchOf(version) });
}

export function enableBot(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: BotUpdateInput,
  version?: number,
) {
  return postJson<BotView>(config, botPath(workspaceId, agentId, "/enable"), body, { ifMatch: ifMatchOf(version) });
}

export function disableBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return postJson<BotView>(config, botPath(workspaceId, agentId, "/disable"), undefined, {
    ifMatch: ifMatchOf(version),
  });
}

export function pauseBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return postJson<BotView>(config, botPath(workspaceId, agentId, "/pause"), undefined, {
    ifMatch: ifMatchOf(version),
  });
}

export function resumeBot(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return postJson<BotView>(config, botPath(workspaceId, agentId, "/resume"), undefined, {
    ifMatch: ifMatchOf(version),
  });
}

export function wakeBot(config: ClientConfig, workspaceId: string, agentId: string, body?: BotWakeInput) {
  return postJson<BotWakeup>(config, botPath(workspaceId, agentId, "/wake"), body);
}

export function getBotMemory(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return getJson<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), signal);
}

export function setBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  content: string,
  version?: number,
) {
  return putJson<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), { content }, {
    ifMatch: ifMatchOf(version),
  });
}

export function appendBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  content: string,
  version?: number,
) {
  return postJson<BotMemory>(config, botPath(workspaceId, agentId, "/memory/append"), { content }, {
    ifMatch: ifMatchOf(version),
  });
}

export function clearBotMemory(config: ClientConfig, workspaceId: string, agentId: string, version?: number) {
  return deleteJson<BotMemory>(config, botPath(workspaceId, agentId, "/memory"), { ifMatch: ifMatchOf(version) });
}

export function listBotMemoryEntries(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotMemoryEntryFilter,
  signal?: AbortSignal,
) {
  return getJson<BotMemoryEntry[]>(
    config,
    botPath(workspaceId, agentId, "/memory/entries", {
      kind: filter?.kind,
      status: filter?.status,
      tag: filter?.tag,
      pinned: filter?.pinned,
      q: filter?.q,
      limit: filter?.limit && filter.limit > 0 ? filter.limit : undefined,
    }),
    signal,
  );
}

export function createBotMemoryEntry(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotMemoryEntryCreateInput,
) {
  return postJson<BotMemoryEntry>(config, botPath(workspaceId, agentId, "/memory/entries"), body);
}

export function updateBotMemoryEntry(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  entryId: string,
  body: BotMemoryEntryUpdateInput,
  version?: number,
) {
  return patchJson<BotMemoryEntry>(
    config,
    botPath(workspaceId, agentId, `/memory/entries/${encodeSegment(entryId)}`),
    body,
    { ifMatch: ifMatchOf(version) },
  );
}

export function deleteBotMemoryEntry(config: ClientConfig, workspaceId: string, agentId: string, entryId: string) {
  return deleteJson<void>(config, botPath(workspaceId, agentId, `/memory/entries/${encodeSegment(entryId)}`));
}

export function recallBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotMemoryRecallInput,
  signal?: AbortSignal,
) {
  return postJson<BotMemoryRecallResult>(config, botPath(workspaceId, agentId, "/memory/recall"), body, { signal });
}

export function consolidateBotMemory(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body?: { distill?: boolean },
) {
  return postJson<BotMemoryConsolidateResult>(config, botPath(workspaceId, agentId, "/memory/consolidate"), body ?? {});
}

export function listBotTodos(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  status?: BotTodoStatus,
  signal?: AbortSignal,
) {
  return getJson<BotTodo[]>(config, botPath(workspaceId, agentId, "/todos", { status }), signal);
}

export function createBotTodo(config: ClientConfig, workspaceId: string, agentId: string, body: BotTodoCreateInput) {
  return postJson<BotTodo>(config, botPath(workspaceId, agentId, "/todos"), body);
}

export function updateBotTodo(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  todoId: string,
  body: BotTodoUpdateInput,
  version?: number,
) {
  return patchJson<BotTodo>(config, botPath(workspaceId, agentId, `/todos/${encodeSegment(todoId)}`), body, {
    ifMatch: ifMatchOf(version),
  });
}

export function deleteBotTodo(config: ClientConfig, workspaceId: string, agentId: string, todoId: string) {
  return deleteJson<void>(config, botPath(workspaceId, agentId, `/todos/${encodeSegment(todoId)}`));
}

export function listBotFollowups(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  options?: { status?: BotWakeupStatus; limit?: number },
  signal?: AbortSignal,
) {
  return getJson<BotWakeup[]>(
    config,
    botPath(workspaceId, agentId, "/followups", {
      status: options?.status,
      limit: options?.limit && options.limit > 0 ? options.limit : undefined,
    }),
    signal,
  );
}

export function createBotFollowup(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: BotFollowupCreateInput,
) {
  return postJson<BotWakeup>(config, botPath(workspaceId, agentId, "/followups"), body);
}

export function cancelBotFollowup(config: ClientConfig, workspaceId: string, agentId: string, wakeupId: string) {
  return deleteJson<BotWakeup>(config, botPath(workspaceId, agentId, `/followups/${encodeSegment(wakeupId)}`));
}

export function listBotWakeups(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  filter?: BotWakeupFilter,
  signal?: AbortSignal,
) {
  return getJson<BotWakeup[]>(
    config,
    botPath(workspaceId, agentId, "/wakeups", {
      source: filter?.source,
      status: filter?.status,
      limit: filter?.limit && filter.limit > 0 ? filter.limit : undefined,
    }),
    signal,
  );
}

export function listBotRoutines(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
): Promise<Workflow[]> {
  return listBotWorkflows(config, workspaceId, agentId, signal);
}
