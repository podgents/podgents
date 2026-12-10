import { useCallback, useEffect, useRef, useState } from "react";

import type { RemoteStageController } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import {
  botStageWebSocketUrl,
  isVirtualDesktopStageSession,
  type BotStageController,
  type BotStageFrame,
  type BotStageInput,
  type BotStageStreamState,
} from "@/lib/bot";
import {
  desktopLiveStageBridge,
  type DesktopFramePreview,
  type DesktopLiveStageStatus,
  type StageDisplayMode,
} from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import {
  createTopicStageTicket,
  downloadTopicStageScreenshot,
  readTopicStageDisplayMode,
  subscribeTopicStageDisplayMode,
  writeTopicStageDisplayMode,
} from "@/lib/topicStage";

const PREVIEW_STREAM_CFG = { max_fps: 4, max_width: 800, quality: 72 };
const EXPANDED_STREAM_CFG = { max_fps: 10, max_width: 1280, quality: 82 };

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
  const [frame, setFrame] = useState<BotStageFrame | null>(null);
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
  }>({
    requested: false,
  });
  const expandedRef = useRef(expanded);
  expandedRef.current = expanded;
  const youControlRef = useRef(youAreController);
  youControlRef.current = youAreController;
  const onControlErrorRef = useRef(onControlError);
  onControlErrorRef.current = onControlError;
  const onControlChangedRef = useRef(onControlChanged);
  onControlChangedRef.current = onControlChanged;

  useEffect(() => {
    if (typeof document === "undefined") return;
    const handleVisibility = () => setPageHidden(document.visibilityState === "hidden");
    document.addEventListener("visibilitychange", handleVisibility);
    return () => document.removeEventListener("visibilitychange", handleVisibility);
  }, []);

  // Reset cached frame when switching topic, agent, or surface session.
  useEffect(() => {
    setFrame(null);
    setFrameUrl("");
    setFrameTitle("");
    setFrameWidth(0);
    setFrameHeight(0);
  }, [topicId, agentId, sessionName]);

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
      setViewerCount(0);
      setController(null);
      setYouAreController(false);
      setControlBusy(false);
      setErrorReason(null);
      return;
    }

    let cancelled = false;
    const abort = new AbortController();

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
            const sessionMatches =
              !pending.sessionName ||
              pending.sessionName === connectedSessionRef.current ||
              pending.sessionName === sessionName ||
              Boolean(
                connectedSessionRef.current &&
                  isVirtualDesktopStageSession(pending.sessionName) &&
                  isVirtualDesktopStageSession(connectedSessionRef.current),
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
          let msg: Record<string, unknown>;
          try {
            msg = JSON.parse(event.data) as Record<string, unknown>;
          } catch {
            return;
          }
          if (msg.type === "state") {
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
            setFrame(nextFrame);
            setStreamState("live");
            setErrorReason(null);
            if (nextFrame.url) setFrameUrl(nextFrame.url);
            if (nextFrame.title) setFrameTitle(nextFrame.title);
            if (nextFrame.width > 0) setFrameWidth(nextFrame.width);
            if (nextFrame.height > 0) setFrameHeight(nextFrame.height);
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
    };
  }, [shouldConnect, config.baseUrl, config.token, workspaceId, topicId, agentId, sessionName, reconnectTick]);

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
      const sessionMatches =
        !overrideSessionName ||
        overrideSessionName === connectedSessionRef.current ||
        Boolean(
          connectedSessionRef.current &&
            isVirtualDesktopStageSession(overrideSessionName) &&
            isVirtualDesktopStageSession(connectedSessionRef.current),
        );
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
    frame,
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

function modeFromPresentation(presentation?: "embedded" | "floating"): StageDisplayMode | null {
  if (presentation === "floating") return "window";
  if (presentation === "embedded") return "embedded";
  return null;
}

/**
 * Synchronizes topic stage display mode ("embedded" default vs "window") with both localStorage
 * and Electron's liveStage presentation bridge when running inside the desktop shell.
 */
export function useStageDisplayMode() {
  const bridge = desktopLiveStageBridge();
  const [desktopStatus, setDesktopStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [webMode, setWebMode] = useState<StageDisplayMode>(() => readTopicStageDisplayMode());

  useEffect(() => {
    const unsubWeb = subscribeTopicStageDisplayMode(setWebMode);
    if (!bridge) return unsubWeb;
    let active = true;
    void bridge
      .status()
      .then((status) => {
        if (!active || !status) return;
        setDesktopStatus(status);
        const mapped = modeFromPresentation(status.presentation);
        if (mapped) setWebMode(mapped);
      })
      .catch(() => undefined);
    const unsubDesktop = bridge.onStatus?.((status) => {
      if (!active) return;
      setDesktopStatus(status);
      const mapped = modeFromPresentation(status.presentation);
      if (mapped) setWebMode(mapped);
    });
    return () => {
      active = false;
      unsubWeb();
      unsubDesktop?.();
    };
  }, [bridge]);

  const displayMode: StageDisplayMode = modeFromPresentation(desktopStatus?.presentation) ?? webMode;

  const setDisplayMode = useCallback(
    async (next: StageDisplayMode) => {
      setWebMode(next);
      writeTopicStageDisplayMode(next);
      if (bridge?.setPresentation) {
        try {
          const updated = await bridge.setPresentation(next === "window" ? "floating" : "embedded");
          setDesktopStatus(updated);
        } catch {
          /* Local web state already reflects the user's choice. */
        }
      }
    },
    [bridge],
  );

  return {
    displayMode,
    setDisplayMode,
    desktopBridge: bridge,
    desktopStatus,
  };
}

/**
 * Polls live JPEG thumbnails from Electron's desktopCapturer only while an embedded local desktop
 * session is visible inside the topic.
 */
export function useLocalDesktopPreview(active: boolean) {
  const bridge = desktopLiveStageBridge();
  const [preview, setPreview] = useState<DesktopFramePreview | null>(null);

  useEffect(() => {
    if (!active || !bridge?.captureDesktopFrame) {
      setPreview(null);
      return;
    }
    let cancelled = false;
    let inFlight = false;
    const capture = () => {
      if (cancelled || inFlight || !bridge.captureDesktopFrame) return;
      inFlight = true;
      void bridge
        .captureDesktopFrame()
        .then((frame) => {
          if (!cancelled && frame) setPreview(frame);
        })
        .catch(() => undefined)
        .finally(() => {
          inFlight = false;
        });
    };
    capture();
    const timer = window.setInterval(capture, 750);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [active, bridge]);

  const focusDesktopApp = useCallback(() => {
    void bridge?.focusDesktopApp?.();
  }, [bridge]);

  return { preview, focusDesktopApp };
}
