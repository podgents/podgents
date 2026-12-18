import { useCallback, useEffect, useRef, useState } from "react";

import type { RemoteStageController } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import {
  botStageWebSocketUrl,
  type BotStageController,
  type BotStageFrame,
  type BotStageInput,
  type BotStageStreamState,
} from "@/lib/bot";
import { ApiFailure } from "@/lib/errors";
import { createTopicStageTicket, downloadTopicStageScreenshot } from "@/lib/topicStage";
import { createSseBatcher } from "./sseBatcher";
import {
  EXPANDED_STREAM_CFG,
  isMatchingStageSession,
  parseStageFrame,
  PREVIEW_STREAM_CFG,
} from "./topicStage/stageProtocol";

export { useStageDisplayMode } from "./topicStage/useStageDisplayMode";

export interface UseTopicRemoteStageOptions {
  config: ClientConfig;
  topicId: string | null;
  agentId: string | null;
  sessionName: string;
  takeoverId?: string;
  supported: boolean;
  unsupportedReason?: string | null;
  active: boolean;
  expanded: boolean;
  onControlError?: (reason: string, controllerName?: string) => void;
  onControlChanged?: () => void;
}

export interface TopicRemoteStageController extends Omit<RemoteStageController, "acquireControl"> {
  acquireControl: (takeoverId?: string, sessionName?: string, agentId?: string) => void;
}

/**
 * Manages an on-demand WebSocket stage stream scoped to one topic agent session,
 * sharing the RemoteStageController contract with BotRemoteStageViewport.
 */
export function useTopicRemoteStage({
  config,
  topicId,
  agentId,
  sessionName,
  takeoverId,
  supported,
  unsupportedReason = null,
  active,
  expanded,
  onControlError,
  onControlChanged,
}: UseTopicRemoteStageOptions): TopicRemoteStageController {
  const workspaceId = config.workspaceId ?? "";
  const [pageHidden, setPageHidden] = useState(
    () => typeof document !== "undefined" && document.visibilityState === "hidden",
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
  const supportedRef = useRef(supported);
  supportedRef.current = supported;
  const agentIdRef = useRef(agentId);
  agentIdRef.current = agentId;
  const takeoverIdRef = useRef<string | undefined>(takeoverId);
  takeoverIdRef.current = takeoverId;
  const pendingAcquireRef = useRef<{
    requested: boolean;
    takeoverId?: string;
    sessionName?: string;
    agentId?: string;
  }>({ requested: false });
  const expandedRef = useRef(expanded);
  expandedRef.current = expanded;
  const youControlRef = useRef(youAreController);
  youControlRef.current = youAreController;
  const onControlErrorRef = useRef(onControlError);
  onControlErrorRef.current = onControlError;
  const onControlChangedRef = useRef(onControlChanged);
  onControlChangedRef.current = onControlChanged;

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
    document.addEventListener("visibilitychange", handleVisibility);
    return () => document.removeEventListener("visibilitychange", handleVisibility);
  }, []);

  // Reset cached frame when switching topic, agent, or surface session.
  useEffect(() => {
    publishFrame(null);
    setHasFrame(false);
    setFrameUrl("");
    setFrameTitle("");
    setFrameWidth(0);
    setFrameHeight(0);
  }, [topicId, agentId, sessionName, publishFrame]);

  // Clear queued takeover control requests on topic changes or when switching away from the target agent.
  useEffect(() => {
    pendingAcquireRef.current = { requested: false };
  }, [topicId]);

  useEffect(() => {
    const pending = pendingAcquireRef.current;
    if (pending.requested && pending.agentId && pending.agentId !== agentId) {
      pendingAcquireRef.current = { requested: false };
    }
  }, [agentId]);

  const shouldConnect = Boolean(
    active && supported && !pageHidden && workspaceId && config.token && topicId && agentId && sessionName,
  );

  useEffect(() => {
    if (!shouldConnect || !topicId || !agentId) {
      pendingAcquireRef.current = { requested: false };
      if (wsRef.current) {
        try {
          wsRef.current.close();
        } catch {
          /* Already closed. */
        }
        wsRef.current = null;
        connectedSessionRef.current = null;
      }
      setConnectionState("idle");
      setStreamState("stopped");
      publishFrame(null);
      setHasFrame(false);
      setViewerCount(0);
      setController(null);
      setYouAreController(false);
      setControlBusy(false);
      setErrorReason(null);
      return;
    }

    let cancelled = false;
    const abort = new AbortController();

    // Coalesce burst WebSocket frames and state messages per microtask into one React commit,
    // flushing any buffered frame before state/error transitions so stale frames cannot overwrite them.
    const messageBatcher = createSseBatcher<Record<string, unknown>>((batch) => {
      if (cancelled) return;
      let latestFrame: BotStageFrame | null = null;
      const flushLatestFrame = () => {
        if (!latestFrame) return;
        const frame = latestFrame;
        latestFrame = null;
        publishFrame(frame);
        setHasFrame(true);
        setStreamState("live");
        setErrorReason(null);
        if (frame.url) setFrameUrl(frame.url);
        if (frame.title) setFrameTitle(frame.title);
        if (frame.width > 0) setFrameWidth(frame.width);
        if (frame.height > 0) setFrameHeight(frame.height);
      };

      for (let i = 0; i < batch.length; i += 1) {
        const msg = batch[i]!;
        if (msg.type === "state") {
          flushLatestFrame();
          const nextState = typeof msg.stream_state === "string" ? (msg.stream_state as BotStageStreamState) : "stopped";
          setStreamState(nextState);
          if (typeof msg.machine_name === "string" && msg.machine_name) setMachineName(msg.machine_name);
          if (typeof msg.viewer_count === "number") setViewerCount(msg.viewer_count);
          setController((msg.controller as BotStageController | null) ?? null);
          setYouAreController(Boolean(msg.you_are_controller));
          if (typeof msg.url === "string" && msg.url) setFrameUrl(msg.url);
          if (typeof msg.title === "string" && msg.title) setFrameTitle(msg.title);
          if (typeof msg.width === "number" && msg.width > 0) setFrameWidth(msg.width);
          if (typeof msg.height === "number" && msg.height > 0) setFrameHeight(msg.height);
          if (typeof msg.error_code === "string" && msg.error_code) {
            setErrorReason(msg.error_code);
          } else if (nextState === "live" || nextState === "waiting_session") {
            setErrorReason(null);
          }
        } else if (msg.type === "frame") {
          const parsed = parseStageFrame(msg);
          if (parsed) latestFrame = parsed;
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
          flushLatestFrame();
          const code = typeof msg.code === "string" ? msg.code : "unavailable";
          if (code !== "stage_control_required" && code !== "stage_input_invalid") {
            setErrorReason(code);
          }
        }
      }
      flushLatestFrame();
    });

    publishFrame(null);
    setHasFrame(false);
    setConnectionState("connecting");
    setStreamState("waiting_daemon");
    setErrorReason(null);

    const initialCfg = expandedRef.current ? EXPANDED_STREAM_CFG : PREVIEW_STREAM_CFG;
    void createTopicStageTicket(
      config,
      workspaceId,
      topicId,
      {
        agent_id: agentId,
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
        connectedSessionRef.current = ticket.session_name || sessionName;

        ws.addEventListener("open", () => {
          if (cancelled || wsRef.current !== ws) return;
          setConnectionState("open");
          setErrorReason(null);
          if (pendingAcquireRef.current.requested) {
            const pending = pendingAcquireRef.current;
            const agentMatches = !pending.agentId || pending.agentId === agentId;
            const sessionMatches = isMatchingStageSession(
              pending.sessionName,
              connectedSessionRef.current,
              sessionName,
            );
            if (agentMatches && sessionMatches) {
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
          }
        });

        ws.addEventListener("message", (event) => {
          if (cancelled || wsRef.current !== ws || typeof event.data !== "string") return;
          try {
            const parsed: unknown = JSON.parse(event.data);
            if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
              messageBatcher.push(parsed as Record<string, unknown>);
            }
          } catch {
            /* Ignore malformed stage frames. */
          }
        });

        ws.addEventListener("close", () => {
          messageBatcher.flush();
          if (wsRef.current === ws) {
            wsRef.current = null;
            connectedSessionRef.current = null;
          }
          if (cancelled) return;
          setYouAreController(false);
          setControlBusy(false);
          setConnectionState("error");
          setStreamState((prev) => (prev === "error" ? prev : "stopped"));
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
        setStreamState("error");
        setErrorReason(reason);
        setControlBusy(false);
        pendingAcquireRef.current = { requested: false };
      });

    return () => {
      cancelled = true;
      messageBatcher.cancel();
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
  }, [shouldConnect, config.baseUrl, config.token, workspaceId, topicId, agentId, sessionName, reconnectTick, publishFrame]);

  useEffect(() => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    const cfg = expanded || youAreController ? EXPANDED_STREAM_CFG : PREVIEW_STREAM_CFG;
    try {
      ws.send(JSON.stringify({ type: "config", ...cfg }));
    } catch {
      /* Ignore transient write errors. */
    }
  }, [expanded, youAreController]);

  const acquireControl = useCallback(
    (overrideTakeoverId?: string, overrideSessionName?: string, overrideAgentId?: string) => {
      const targetAgentId = overrideAgentId ?? agentIdRef.current ?? undefined;
      if ((!overrideAgentId || overrideAgentId === agentIdRef.current) && !supportedRef.current) {
        return;
      }
      const targetTakeover = overrideTakeoverId ?? takeoverIdRef.current;
      const ws = wsRef.current;
      const agentMatches = !targetAgentId || targetAgentId === agentIdRef.current;
      const sessionMatches = isMatchingStageSession(overrideSessionName, connectedSessionRef.current);
      if (ws && ws.readyState === WebSocket.OPEN && agentMatches && sessionMatches) {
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
        agentId: targetAgentId,
      };
    },
    [],
  );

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
      /* Ignore transient send errors. */
    }
  }, []);

  const requestScreenshot = useCallback(() => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    try {
      ws.send(JSON.stringify({ type: "screenshot_request" }));
    } catch {
      /* Ignore transient send errors. */
    }
  }, []);

  const saveScreenshot = useCallback(
    async (overrideTakeoverId?: string) => {
      if (!workspaceId || !topicId || !agentId) return "";
      setScreenshotBusy(true);
      try {
        const targetTakeover = overrideTakeoverId ?? takeoverIdRef.current;
        return await downloadTopicStageScreenshot(config, workspaceId, topicId, {
          agent_id: agentId,
          session_name: sessionName,
          ...(targetTakeover ? { takeover_id: targetTakeover } : {}),
          fresh: false,
        });
      } finally {
        setScreenshotBusy(false);
      }
    },
    [config, workspaceId, topicId, agentId, sessionName],
  );

  const reconnect = useCallback(() => {
    setReconnectTick((value) => value + 1);
  }, []);

  return {
    supported,
    unsupportedReason,
    active,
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
  };
}
