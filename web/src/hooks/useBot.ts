import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import {
  botStageWebSocketUrl,
  createBotStageTicket,
  downloadBotStageScreenshot,
  getBot,
  getBotMemory,
  isVirtualDesktopStageSession,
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
  type BotStageController,
  type BotStageFrame,
  type BotStageInput,
  type BotStageStreamState,
  type BotTakeover,
  type BotTodo,
  type BotView,
  type BotWakeup,
  type BotWatcher,
  type BotWebhook,
} from "@/lib/bot";
import {
  desktopLiveStageBridge,
  type DesktopLiveStagePresentation,
  type DesktopLiveStageStatus,
} from "@/lib/desktop";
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

/** Loads structured long-term memory entries and refreshes on `bot.memory_entry.updated` SSE events. */
export function useBotMemoryEntries(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; status?: "active" | "archived" | "superseded" | "all" },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const status = options?.status ?? "all";
  const state = useLiveFetch<BotMemoryEntry[]>(
    baseScope(config, agentId, `memory-entries:${status}`),
    ready,
    (signal) => listBotMemoryEntries(config, workspaceId, agentId, { status, limit: 200 }, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => envelope.type === "bot.memory_entry.updated" && envelope.subject?.agent_id === agentId,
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

/** Loads human takeover cards for a Bot and refreshes on `bot.takeover.updated` SSE events. */
export function useBotTakeovers(
  config: ClientConfig,
  agentId: string,
  options?: { enabled?: boolean; stream?: BotStreamSource; limit?: number },
) {
  const ready = isReady(config, agentId) && (options?.enabled ?? true);
  const workspaceId = config.workspaceId ?? "";
  const limit = options?.limit ?? 50;
  const state = useLiveFetch<BotTakeover[]>(baseScope(config, agentId, `takeovers:${limit}`), ready, (signal) =>
    listBotTakeovers(config, workspaceId, agentId, { limit }, signal),
  );

  useEventRefresh(
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) => envelope.type === "bot.takeover.updated" && envelope.subject?.agent_id === agentId,
    state.reload,
  );

  return state;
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
    options?.stream?.events,
    options?.stream?.cursor,
    options?.stream?.resetReason,
    options?.stream?.resetCount,
    ready,
    (envelope) =>
      envelope.type === "bot.takeover.updated" &&
      (!envelope.subject?.topic_id || envelope.subject.topic_id === topicId),
    state.reload,
  );

  return state;
}

export interface RemoteStageController {
  supported: boolean;
  unsupportedReason: string | null;
  active: boolean;
  connectionState: "idle" | "connecting" | "open" | "error";
  streamState: BotStageStreamState;
  sessionName: string;
  machineName: string;
  viewerCount: number;
  controller: BotStageController | null;
  youAreController: boolean;
  frame: BotStageFrame | null;
  hasFrame?: boolean;
  getLatestFrame?: () => BotStageFrame | null;
  subscribeFrame?: (listener: (frame: BotStageFrame | null) => void) => () => void;
  frameUrl: string;
  frameTitle: string;
  frameWidth: number;
  frameHeight: number;
  errorReason: string | null;
  controlBusy: boolean;
  screenshotBusy: boolean;
  acquireControl: (takeoverId?: string, sessionName?: string) => void;
  releaseControl: () => void;
  sendInput: (input: BotStageInput) => void;
  requestScreenshot: () => void;
  saveScreenshot: (takeoverId?: string) => Promise<string>;
  reconnect: () => void;
}

export interface UseRemoteStageOptions {
  config: ClientConfig;
  agentId: string;
  sessionName: string;
  takeoverId?: string;
  /** True when the bot runs on a user machine capable of remote stage relay. */
  supported: boolean;
  unsupportedReason?: string | null;
  /** True only while a Desktop preview panel or expanded modal is actually open on screen. */
  active: boolean;
  /** True when rendered in the full-window expanded modal (upgrades FPS/width/quality in place). */
  expanded: boolean;
  onControlError?: (reason: string, controllerName?: string) => void;
  onControlChanged?: () => void;
  onStageError?: (reason: string) => void;
  onReconnect?: () => void;
}

const PREVIEW_STREAM_CFG = { max_fps: 4, max_width: 800, quality: 72 };
const BACKGROUND_PREVIEW_STREAM_CFG = { max_fps: 1, max_width: 640, quality: 64 };
const EXPANDED_STREAM_CFG = { max_fps: 10, max_width: 1280, quality: 82 };

function sameStageController(a: BotStageController | null, b: BotStageController | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.user_id === b.user_id &&
    a.user_name === b.user_name &&
    a.takeover_id === b.takeover_id &&
    a.acquired_at === b.acquired_at
  );
}

/**
 * Manages a single on-demand WebSocket connection to `/api/v1/bot/stage/web` shared across the
 * side-panel preview and full-window expanded modal. Closes immediately when hidden or closed
 * so the remote Daemon stops pulling browser frames.
 */
export function useRemoteStage({
  config,
  agentId,
  sessionName,
  takeoverId,
  supported,
  unsupportedReason = null,
  active,
  expanded,
  onControlError,
  onControlChanged,
  onStageError,
  onReconnect,
}: UseRemoteStageOptions): RemoteStageController {
  const workspaceId = config.workspaceId ?? "";
  const [pageHidden, setPageHidden] = useState(
    () => typeof document !== "undefined" && document.visibilityState === "hidden",
  );
  const [windowBlurred, setWindowBlurred] = useState(
    () => typeof document !== "undefined" && typeof document.hasFocus === "function" && !document.hasFocus(),
  );
  const [connectionState, setConnectionState] = useState<"idle" | "connecting" | "open" | "error">("idle");
  const [streamState, setStreamState] = useState<BotStageStreamState>("stopped");
  const [machineName, setMachineName] = useState("");
  const [viewerCount, setViewerCount] = useState(0);
  const [controller, setController] = useState<BotStageController | null>(null);
  const [youAreController, setYouAreController] = useState(false);
  const [hasFrame, setHasFrame] = useState(false);
  const [frameUrl, setFrameUrl] = useState("");
  const [frameTitle, setFrameTitle] = useState("");
  const [frameWidth, setFrameWidth] = useState(0);
  const [frameHeight, setFrameHeight] = useState(0);
  const [errorReason, setErrorReason] = useState<string | null>(null);
  const [controlBusy, setControlBusy] = useState(false);
  const [screenshotBusy, setScreenshotBusy] = useState(false);
  const [reconnectTick, setReconnectTick] = useState(0);

  const wsRef = useRef<WebSocket | null>(null);
  const connectedSessionRef = useRef<string | null>(null);
  const latestFrameRef = useRef<BotStageFrame | null>(null);
  const frameListenersRef = useRef(new Set<(frame: BotStageFrame | null) => void>());
  const metaCacheRef = useRef<{
    hasFrame: boolean;
    streamState: BotStageStreamState;
    errorReason: string | null;
    url: string;
    title: string;
    width: number;
    height: number;
  }>({
    hasFrame: false,
    streamState: "stopped",
    errorReason: null,
    url: "",
    title: "",
    width: 0,
    height: 0,
  });
  const pendingAcquireRef = useRef<{ requested: boolean; takeoverId?: string; sessionName?: string }>({
    requested: false,
  });
  const expandedRef = useRef(expanded);
  expandedRef.current = expanded;
  const windowBlurredRef = useRef(windowBlurred);
  windowBlurredRef.current = windowBlurred;
  const youControlRef = useRef(youAreController);
  youControlRef.current = youAreController;
  const takeoverIdRef = useRef(takeoverId);
  takeoverIdRef.current = takeoverId;
  const onControlErrorRef = useRef(onControlError);
  onControlErrorRef.current = onControlError;
  const onControlChangedRef = useRef(onControlChanged);
  onControlChangedRef.current = onControlChanged;
  const onStageErrorRef = useRef(onStageError);
  onStageErrorRef.current = onStageError;
  const onReconnectRef = useRef(onReconnect);
  onReconnectRef.current = onReconnect;

  const publishFrame = useCallback((next: BotStageFrame | null) => {
    latestFrameRef.current = next;
    for (const listener of frameListenersRef.current) {
      listener(next);
    }
  }, []);

  const getLatestFrame = useCallback(() => latestFrameRef.current, []);

  const subscribeFrame = useCallback((listener: (frame: BotStageFrame | null) => void) => {
    frameListenersRef.current.add(listener);
    return () => {
      frameListenersRef.current.delete(listener);
    };
  }, []);

  useEffect(() => {
    if (typeof document === "undefined") return;
    const handleVisibility = () => setPageHidden(document.visibilityState === "hidden");
    const handleBlur = () => setWindowBlurred(true);
    const handleFocus = () => setWindowBlurred(false);
    document.addEventListener("visibilitychange", handleVisibility);
    if (typeof window !== "undefined") {
      window.addEventListener("blur", handleBlur);
      window.addEventListener("focus", handleFocus);
    }
    return () => {
      document.removeEventListener("visibilitychange", handleVisibility);
      if (typeof window !== "undefined") {
        window.removeEventListener("blur", handleBlur);
        window.removeEventListener("focus", handleFocus);
      }
    };
  }, []);

  const shouldConnect = Boolean(
    active && supported && !pageHidden && workspaceId && config.token && agentId && sessionName,
  );

  useEffect(() => {
    if (!shouldConnect) {
      if (wsRef.current) {
        try {
          wsRef.current.close();
        } catch {
          /* Already closed. */
        }
        wsRef.current = null;
        connectedSessionRef.current = null;
      }
      pendingAcquireRef.current = { requested: false };
      publishFrame(null);
      metaCacheRef.current.hasFrame = false;
      metaCacheRef.current.streamState = "stopped";
      metaCacheRef.current.errorReason = null;
      setHasFrame(false);
      setConnectionState("idle");
      setStreamState("stopped");
      setViewerCount(0);
      setController(null);
      setYouAreController(false);
      setControlBusy(false);
      setErrorReason(null);
      return;
    }

    let cancelled = false;
    const abort = new AbortController();

    publishFrame(null);
    metaCacheRef.current.hasFrame = false;
    metaCacheRef.current.streamState = "waiting_daemon";
    metaCacheRef.current.errorReason = null;
    setHasFrame(false);
    setConnectionState("connecting");
    setStreamState("waiting_daemon");
    setErrorReason(null);

    const initialCfg = expandedRef.current
      ? EXPANDED_STREAM_CFG
      : windowBlurredRef.current
        ? BACKGROUND_PREVIEW_STREAM_CFG
        : PREVIEW_STREAM_CFG;
    void createBotStageTicket(
      config,
      workspaceId,
      agentId,
      {
        session_name: sessionName,
        ...(takeoverIdRef.current ? { takeover_id: takeoverIdRef.current } : {}),
        ...initialCfg,
      },
      abort.signal,
    )
      .then((ticket) => {
        if (cancelled) return;
        if (ticket.machine_name) setMachineName(ticket.machine_name);
        const wsUrl = botStageWebSocketUrl(config, ticket.websocket_path, ticket.ticket);
        const ws = new WebSocket(wsUrl);
        wsRef.current = ws;
        connectedSessionRef.current = sessionName;

        ws.addEventListener("open", () => {
          if (cancelled || wsRef.current !== ws) return;
          setConnectionState("open");
          setErrorReason(null);
          const pending = pendingAcquireRef.current;
          const pendingMatches =
            !pending.sessionName ||
            pending.sessionName === sessionName ||
            (isVirtualDesktopStageSession(pending.sessionName) && isVirtualDesktopStageSession(sessionName));
          if (pending.requested && pendingMatches) {
            const targetTakeover = pending.takeoverId ?? takeoverIdRef.current;
            pendingAcquireRef.current = { requested: false };
            setControlBusy(true);
            try {
              ws.send(
                JSON.stringify({
                  type: "control_acquire",
                  ...(targetTakeover ? { takeover_id: targetTakeover } : {}),
                }),
              );
            } catch {
              setControlBusy(false);
            }
          }
        });

        ws.addEventListener("message", (event) => {
          if (cancelled || wsRef.current !== ws || typeof event.data !== "string") return;
          let msg: Record<string, unknown>;
          try {
            msg = JSON.parse(event.data) as Record<string, unknown>;
          } catch {
            return;
          }
          if (msg.type === "state") {
            const meta = metaCacheRef.current;
            const nextState = typeof msg.stream_state === "string" ? (msg.stream_state as BotStageStreamState) : "stopped";
            if (meta.streamState !== nextState) {
              meta.streamState = nextState;
              setStreamState(nextState);
            }
            if (typeof msg.machine_name === "string" && msg.machine_name) {
              const nextMachine = msg.machine_name;
              setMachineName((prev) => (prev === nextMachine ? prev : nextMachine));
            }
            if (typeof msg.viewer_count === "number") {
              const nextCount = msg.viewer_count;
              setViewerCount((prev) => (prev === nextCount ? prev : nextCount));
            }
            const nextCtrl = (msg.controller as BotStageController | null) ?? null;
            setController((prev) => (sameStageController(prev, nextCtrl) ? prev : nextCtrl));
            const nextYouCtrl = Boolean(msg.you_are_controller);
            setYouAreController((prev) => (prev === nextYouCtrl ? prev : nextYouCtrl));
            if (typeof msg.url === "string" && msg.url && meta.url !== msg.url) {
              meta.url = msg.url;
              setFrameUrl(msg.url);
            }
            if (typeof msg.title === "string" && msg.title && meta.title !== msg.title) {
              meta.title = msg.title;
              setFrameTitle(msg.title);
            }
            if (typeof msg.width === "number" && msg.width > 0 && meta.width !== msg.width) {
              meta.width = msg.width;
              setFrameWidth(msg.width);
            }
            if (typeof msg.height === "number" && msg.height > 0 && meta.height !== msg.height) {
              meta.height = msg.height;
              setFrameHeight(msg.height);
            }
            if (typeof msg.error_code === "string" && msg.error_code) {
              if (meta.errorReason !== msg.error_code) {
                meta.errorReason = msg.error_code;
                setErrorReason(msg.error_code);
              }
              onStageErrorRef.current?.(msg.error_code);
            } else if ((nextState === "live" || nextState === "waiting_session") && meta.errorReason !== null) {
              meta.errorReason = null;
              setErrorReason(null);
            }
          } else if (msg.type === "frame" && typeof msg.data === "string") {
            const nextFrame: BotStageFrame = {
              seq: typeof msg.seq === "number" ? msg.seq : 0,
              data: msg.data,
              content_type: typeof msg.content_type === "string" ? msg.content_type : "image/jpeg",
              width: typeof msg.width === "number" ? msg.width : 1280,
              height: typeof msg.height === "number" ? msg.height : 720,
              url: typeof msg.url === "string" ? msg.url : undefined,
              title: typeof msg.title === "string" ? msg.title : undefined,
              source: msg.source === "screenshot" ? "screenshot" : "stream",
              captured_at: typeof msg.captured_at === "string" ? msg.captured_at : new Date().toISOString(),
            };
            // Push frames directly to subscribed viewports and skip React state updates when metadata is unchanged.
            publishFrame(nextFrame);
            const meta = metaCacheRef.current;
            if (!meta.hasFrame) {
              meta.hasFrame = true;
              setHasFrame(true);
            }
            if (meta.streamState !== "live") {
              meta.streamState = "live";
              setStreamState("live");
            }
            if (meta.errorReason !== null) {
              meta.errorReason = null;
              setErrorReason(null);
            }
            if (nextFrame.url && meta.url !== nextFrame.url) {
              meta.url = nextFrame.url;
              setFrameUrl(nextFrame.url);
            }
            if (nextFrame.title && meta.title !== nextFrame.title) {
              meta.title = nextFrame.title;
              setFrameTitle(nextFrame.title);
            }
            if (nextFrame.width > 0 && meta.width !== nextFrame.width) {
              meta.width = nextFrame.width;
              setFrameWidth(nextFrame.width);
            }
            if (nextFrame.height > 0 && meta.height !== nextFrame.height) {
              meta.height = nextFrame.height;
              setFrameHeight(nextFrame.height);
            }
          } else if (msg.type === "control_result") {
            setControlBusy(false);
            if (msg.ok === false) {
              const reason = typeof msg.reason === "string" ? msg.reason : "stage_control_occupied";
              const ctrl = msg.controller as { user_name?: string } | undefined;
              onControlErrorRef.current?.(reason, ctrl?.user_name);
            } else {
              onControlChangedRef.current?.();
            }
          } else if (msg.type === "error") {
            const code = typeof msg.code === "string" ? msg.code : "unavailable";
            if (code !== "stage_control_required" && code !== "stage_input_invalid") {
              metaCacheRef.current.errorReason = code;
              setErrorReason(code);
            }
          }
        });

        ws.addEventListener("close", () => {
          if (wsRef.current === ws) {
            wsRef.current = null;
            connectedSessionRef.current = null;
          }
          if (cancelled) return;
          setYouAreController(false);
          setControlBusy(false);
          setConnectionState("error");
          const nextStream = metaCacheRef.current.streamState === "error" ? "error" : "stopped";
          metaCacheRef.current.streamState = nextStream;
          setStreamState(nextStream);
        });

        ws.addEventListener("error", () => {
          if (cancelled || wsRef.current !== ws) return;
          setConnectionState("error");
        });
      })
      .catch((error: unknown) => {
        if (cancelled || abort.signal.aborted) return;
        const failure = error instanceof ApiFailure ? error : null;
        const reason = typeof failure?.details?.reason === "string" ? failure.details.reason : failure?.code ?? "unavailable";
        setConnectionState("error");
        metaCacheRef.current.streamState = "error";
        metaCacheRef.current.errorReason = reason;
        setStreamState("error");
        setErrorReason(reason);
        setControlBusy(false);
        pendingAcquireRef.current = { requested: false };
        onStageErrorRef.current?.(reason);
      });

    return () => {
      cancelled = true;
      abort.abort();
      if (wsRef.current) {
        try {
          wsRef.current.close();
        } catch {
          /* Already closed. */
        }
        wsRef.current = null;
        connectedSessionRef.current = null;
      }
      publishFrame(null);
    };
  }, [shouldConnect, config.baseUrl, config.token, workspaceId, agentId, sessionName, reconnectTick, publishFrame]);

  // Adjust FPS/resolution dynamically without reconnecting when toggling expanded view, takeover, or window focus.
  useEffect(() => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    const cfg =
      expanded || youAreController
        ? EXPANDED_STREAM_CFG
        : windowBlurred
          ? BACKGROUND_PREVIEW_STREAM_CFG
          : PREVIEW_STREAM_CFG;
    try {
      ws.send(JSON.stringify({ type: "config", ...cfg }));
    } catch {
      /* Ignore transient socket write failures. */
    }
  }, [expanded, youAreController, windowBlurred]);

  const acquireControl = useCallback((overrideTakeoverId?: string, overrideSessionName?: string) => {
    const targetTakeover = overrideTakeoverId ?? takeoverIdRef.current;
    const ws = wsRef.current;
    const sessionMatches =
      !overrideSessionName ||
      overrideSessionName === connectedSessionRef.current ||
      Boolean(
        connectedSessionRef.current &&
          isVirtualDesktopStageSession(overrideSessionName) &&
          isVirtualDesktopStageSession(connectedSessionRef.current),
      );
    if (ws && ws.readyState === WebSocket.OPEN && sessionMatches) {
      setControlBusy(true);
      try {
        ws.send(
          JSON.stringify({
            type: "control_acquire",
            ...(targetTakeover ? { takeover_id: targetTakeover } : {}),
          }),
        );
      } catch {
        setControlBusy(false);
      }
      return;
    }
    pendingAcquireRef.current = {
      requested: true,
      takeoverId: targetTakeover,
      sessionName: overrideSessionName,
    };
  }, []);

  const releaseControl = useCallback(() => {
    pendingAcquireRef.current = { requested: false };
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      setYouAreController(false);
      setControlBusy(false);
      return;
    }
    setControlBusy(true);
    try {
      ws.send(JSON.stringify({ type: "control_release" }));
    } catch {
      setControlBusy(false);
    }
  }, []);

  const sendInput = useCallback((input: BotStageInput) => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN || !youControlRef.current) return;
    try {
      ws.send(JSON.stringify(input));
    } catch {
      /* Ignore transient socket send failures. */
    }
  }, []);

  const requestScreenshot = useCallback(() => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    try {
      ws.send(JSON.stringify({ type: "screenshot_request" }));
    } catch {
      /* Ignore transient socket send failures. */
    }
  }, []);

  const saveScreenshot = useCallback(
    async (overrideTakeoverId?: string) => {
      if (!workspaceId) throw new Error("workspace is required");
      setScreenshotBusy(true);
      try {
        return await downloadBotStageScreenshot(config, workspaceId, agentId, {
          session_name: sessionName,
          ...(overrideTakeoverId ?? takeoverIdRef.current
            ? { takeover_id: overrideTakeoverId ?? takeoverIdRef.current }
            : {}),
        });
      } finally {
        setScreenshotBusy(false);
      }
    },
    [config, workspaceId, agentId, sessionName],
  );

  const reconnect = useCallback(() => {
    onReconnectRef.current?.();
    setReconnectTick((value) => value + 1);
  }, []);

  return useMemo(
    () => ({
      supported,
      unsupportedReason,
      active: shouldConnect,
      connectionState,
      streamState,
      sessionName,
      machineName,
      viewerCount,
      controller,
      youAreController,
      frame: null,
      hasFrame,
      getLatestFrame,
      subscribeFrame,
      frameUrl,
      frameTitle,
      frameWidth,
      frameHeight,
      errorReason,
      controlBusy,
      screenshotBusy,
      acquireControl,
      releaseControl,
      sendInput,
      requestScreenshot,
      saveScreenshot,
      reconnect,
    }),
    [
      supported,
      unsupportedReason,
      shouldConnect,
      connectionState,
      streamState,
      sessionName,
      machineName,
      viewerCount,
      controller,
      youAreController,
      hasFrame,
      getLatestFrame,
      subscribeFrame,
      frameUrl,
      frameTitle,
      frameWidth,
      frameHeight,
      errorReason,
      controlBusy,
      screenshotBusy,
      acquireControl,
      releaseControl,
      sendInput,
      requestScreenshot,
      saveScreenshot,
      reconnect,
    ],
  );
}

export interface LiveStageController {
  supported: boolean;
  status: DesktopLiveStageStatus | null;
  busy: boolean;
  open: (mode?: "mini" | "expanded") => Promise<void>;
  hide: () => Promise<void>;
  setEnabled: (enabled: boolean) => Promise<void>;
  setPresentation?: (presentation: DesktopLiveStagePresentation) => Promise<void>;
  setCursorOverlay: (enabled: boolean) => Promise<void>;
  setForegroundApprovalRequired?: (required: boolean) => Promise<void>;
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
  const setPresentation = useMemo(() => {
    const fn = bridge?.setPresentation;
    if (typeof fn !== "function") return undefined;
    return (presentation: DesktopLiveStagePresentation) => run(() => fn(presentation));
  }, [bridge, run]);
  const setCursorOverlay = useCallback(
    (enabled: boolean) => run(() => bridge!.setDesktopCursorOverlay(enabled)),
    [bridge, run],
  );
  const setForegroundApprovalRequired = useMemo(() => {
    const fn = bridge?.setForegroundApprovalRequired;
    if (typeof fn !== "function") return undefined;
    return (required: boolean) => run(() => fn(required));
  }, [bridge, run]);

  return {
    supported: Boolean(bridge),
    status,
    busy,
    open,
    hide,
    setEnabled,
    ...(setPresentation ? { setPresentation } : {}),
    setCursorOverlay,
    ...(setForegroundApprovalRequired ? { setForegroundApprovalRequired } : {}),
  };
}
