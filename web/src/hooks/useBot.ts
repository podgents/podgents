import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import {
  getBot,
  getBotMemory,
  listBotFollowups,
  listBotRoutines,
  listBotTodos,
  listBotWakeups,
  listBotWatchers,
  listBotWebhooks,
  type BotMemory,
  type BotTodo,
  type BotView,
  type BotWakeup,
  type BotWatcher,
  type BotWebhook,
} from "@/lib/bot";
import { desktopLiveStageBridge, type DesktopLiveStageStatus } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import type { Workflow } from "@/lib/workflows";

/**
 * Real-time hooks for Bot configuration, derived status, memory, Open Work todos,
 * delayed follow-ups, wakeup history, bound routines, and Desktop Live Stage controls.
 */

const BOT_STATUS_EVENT_TYPES = new Set([
  "bot.updated",
  "bot.wakeup.updated",
  "bot.watcher.updated",
  "bot.webhook.updated",
  "bot.todo.updated",
  "bot.memory.updated",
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

export interface LiveResourceState<T> {
  data: T | null;
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
  setData: React.Dispatch<React.SetStateAction<T | null>>;
}

function normalizeFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

function useLiveFetch<T>(
  scopeKey: string,
  enabled: boolean,
  loader: (signal: AbortSignal) => Promise<T>,
): LiveResourceState<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(enabled);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;
  const loadedScopeRef = useRef<string | null>(null);
  const requestGenRef = useRef(0);

  const setDataGuarded = useCallback<React.Dispatch<React.SetStateAction<T | null>>>((value) => {
    // Discard any older in-flight read so a fresh mutation response is never reverted.
    requestGenRef.current += 1;
    setData(value);
  }, []);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      if (loadedScopeRef.current !== scopeKey) {
        setData(null);
        setFailure(null);
      }
      return;
    }

    const scopeChanged = loadedScopeRef.current !== scopeKey;
    if (scopeChanged) {
      setData(null);
      setFailure(null);
      setLoading(true);
    }

    const controller = new AbortController();
    const gen = ++requestGenRef.current;
    let active = true;

    void loaderRef
      .current(controller.signal)
      .then((value) => {
        if (!active || controller.signal.aborted || gen !== requestGenRef.current) return;
        loadedScopeRef.current = scopeKey;
        setData(value);
        setFailure(null);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (!active || controller.signal.aborted || gen !== requestGenRef.current) return;
        setFailure(normalizeFailure(error));
        setLoading(false);
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [scopeKey, enabled, tick]);

  const reload = useCallback(() => {
    setTick((value) => value + 1);
  }, []);

  return { data, loading, failure, reload, setData: setDataGuarded };
}

/** Triggers `onMatch` when unseen workspace SSE events satisfy `predicate`, or on every stream reset. */
function useEventRefresh(
  events: EventEnvelope[] | undefined,
  cursor: number | undefined,
  resetReason: string | null | undefined,
  resetCount: number | undefined,
  enabled: boolean,
  predicate: (envelope: EventEnvelope) => boolean,
  onMatch: () => void,
) {
  const lastSeqRef = useRef(events && events.length > 0 ? events[events.length - 1]!.sequence : 0);
  const lastResetCountRef = useRef(resetCount ?? 0);
  const lastResetReasonRef = useRef<string | null>(resetReason ?? null);
  const predicateRef = useRef(predicate);
  predicateRef.current = predicate;
  const onMatchRef = useRef(onMatch);
  onMatchRef.current = onMatch;

  useEffect(() => {
    if (!enabled) return;
    if (resetCount !== undefined) {
      if (resetCount > lastResetCountRef.current) {
        lastResetCountRef.current = resetCount;
        lastResetReasonRef.current = resetReason ?? null;
        lastSeqRef.current = cursor ?? 0;
        onMatchRef.current();
      }
      return;
    }
    if (resetReason && resetReason !== lastResetReasonRef.current) {
      lastResetReasonRef.current = resetReason;
      lastSeqRef.current = cursor ?? 0;
      onMatchRef.current();
    }
  }, [resetCount, resetReason, cursor, enabled]);

  useEffect(() => {
    if (!enabled || !events || events.length === 0) return;
    let maxSeq = lastSeqRef.current;
    let matched = false;
    for (const envelope of events) {
      if (envelope.sequence <= lastSeqRef.current) continue;
      if (envelope.sequence > maxSeq) maxSeq = envelope.sequence;
      if (predicateRef.current(envelope)) matched = true;
    }
    if (maxSeq > lastSeqRef.current) {
      lastSeqRef.current = maxSeq;
    }
    if (matched) onMatchRef.current();
  }, [events, enabled]);
}

export interface BotStreamSource {
  events: EventEnvelope[];
  cursor?: number;
  resetReason?: string | null;
  resetCount?: number;
}

function isReady(config: ClientConfig, agentId: string): config is ClientConfig & { workspaceId: string; token: string } {
  return Boolean(config.workspaceId && config.token && agentId);
}

function baseScope(config: ClientConfig, agentId: string, resource: string): string {
  return `${config.baseUrl}|${config.workspaceId ?? ""}|${config.token ? "t" : ""}|${agentId}|${resource}`;
}

/** Loads the combined Bot configuration and live derived status, refreshing on relevant SSE events. */
export function useBot(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotView>(baseScope(config, agentId, "bot"), ready, (signal) =>
    getBot(config, workspaceId, agentId, signal),
  );
  const homeTopicId = state.data?.home_topic_id;

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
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
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotMemory>(baseScope(config, agentId, "memory"), ready, (signal) =>
    getBotMemory(config, workspaceId, agentId, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => envelope.type === "bot.memory.updated" && envelope.subject?.agent_id === agentId,
    state.reload,
  );

  return state;
}

/** Loads all Open Work todos for a Bot and refreshes on `bot.todo.updated` events. */
export function useBotTodos(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotTodo[]>(baseScope(config, agentId, "todos"), ready, (signal) =>
    listBotTodos(config, workspaceId, agentId, undefined, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => envelope.type === "bot.todo.updated" && envelope.subject?.agent_id === agentId,
    state.reload,
  );

  return state;
}

/** Loads scheduled one-time follow-ups and refreshes when follow-ups or linked todos change. */
export function useBotFollowups(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const limit = options?.limit ?? 50;
  const state = useLiveFetch<BotWakeup[]>(baseScope(config, agentId, `followups:${limit}`), ready, (signal) =>
    listBotFollowups(config, workspaceId, agentId, { status: "scheduled", limit }, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) =>
      (envelope.type === "bot.wakeup.updated" || envelope.type === "bot.todo.updated") &&
      envelope.subject?.agent_id === agentId,
    state.reload,
  );

  return state;
}

/** Loads recent wakeup records for a Bot and refreshes on `bot.wakeup.updated` events. */
export function useBotWakeups(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const limit = options?.limit ?? 40;
  const state = useLiveFetch<BotWakeup[]>(baseScope(config, agentId, `wakeups:${limit}`), ready, (signal) =>
    listBotWakeups(config, workspaceId, agentId, { limit }, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => envelope.type === "bot.wakeup.updated" && envelope.subject?.agent_id === agentId,
    state.reload,
  );

  return state;
}

/** Loads active automation routines bound to a Bot and refreshes when routine wakeups fire. */
export function useBotRoutines(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<Workflow[]>(baseScope(config, agentId, "routines"), ready, (signal) =>
    listBotRoutines(config, workspaceId, agentId, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "routine";
      }
      return false;
    },
    state.reload,
  );

  return state;
}

/** Loads zero-token change watchers configured for a Bot and refreshes on watcher/wakeup SSE events. */
export function useBotWatchers(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotWatcher[]>(baseScope(config, agentId, "watchers"), ready, (signal) =>
    listBotWatchers(config, workspaceId, agentId, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.watcher.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "watcher";
      }
      return false;
    },
    state.reload,
  );

  return state;
}

/** Loads signed inbound webhooks configured for a Bot and refreshes on webhook/wakeup SSE events. */
export function useBotWebhooks(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const state = useLiveFetch<BotWebhook[]>(baseScope(config, agentId, "webhooks"), ready, (signal) =>
    listBotWebhooks(config, workspaceId, agentId, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => {
      if (envelope.subject?.agent_id !== agentId) return false;
      if (envelope.type === "bot.webhook.updated") return true;
      if (envelope.type === "bot.wakeup.updated") {
        const payload = envelope.payload as { source?: string } | null;
        return payload?.source === "webhook";
      }
      return false;
    },
    state.reload,
  );

  return state;
}

export interface LiveStageController {
  supported: boolean;
  status: DesktopLiveStageStatus | null;
  busy: boolean;
  open: (mode?: "mini" | "expanded") => Promise<void>;
  hide: () => Promise<void>;
  setEnabled: (enabled: boolean) => Promise<void>;
  setCursorOverlay: (enabled: boolean) => Promise<void>;
}

/** Connects to the Electron desktop shell's floating Live Stage window when available. */
export function useLiveStage(): LiveStageController {
  const bridge = useMemo(() => desktopLiveStageBridge(), []);
  const [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!bridge) {
      setStatus(null);
      return;
    }
    let active = true;
    void bridge
      .status()
      .then((next) => {
        if (active && next) setStatus(next);
      })
      .catch(() => {
        /* Older or unavailable shell bridge. */
      });
    const unsubscribe = bridge.onStatus?.((next) => {
      if (active && next) setStatus(next);
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [bridge]);

  const run = useCallback(
    async (task: () => Promise<DesktopLiveStageStatus | null>) => {
      if (!bridge) return;
      setBusy(true);
      try {
        const next = await task();
        if (next) setStatus(next);
      } finally {
        setBusy(false);
      }
    },
    [bridge],
  );

  const open = useCallback(
    (mode: "mini" | "expanded" = "mini") => run(() => bridge!.open(mode)),
    [bridge, run],
  );
  const hide = useCallback(() => run(() => bridge!.hide()), [bridge, run]);
  const setEnabled = useCallback(
    (enabled: boolean) => run(() => bridge!.setEnabled(enabled)),
    [bridge, run],
  );
  const setCursorOverlay = useCallback(
    (enabled: boolean) => run(() => bridge!.setDesktopCursorOverlay(enabled)),
    [bridge, run],
  );

  return {
    supported: Boolean(bridge),
    status,
    busy,
    open,
    hide,
    setEnabled,
    setCursorOverlay,
  };
}
