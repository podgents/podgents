import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import {
  botStageWebSocketUrl,
  createBotStageTicket,
  downloadBotStageScreenshot,
  type BotStageController,
  type BotStageFrame,
  type BotStageInput,
  type BotStageStreamState,
} from "@/lib/bot";
import { ApiFailure } from "@/lib/errors";

import {
  closeStageSocket,
  createStageMetaCache,
  dispatchStageSocketMessage,
  selectStageStreamConfig,
  sendStageControlAcquire,
  sendStageJson,
  stageSessionsMatch,
  type RemoteStageController,
  type UseRemoteStageOptions,
} from "./remoteStageProtocol";

export type { RemoteStageController, UseRemoteStageOptions };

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
  const metaCacheRef = useRef(createStageMetaCache());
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
      closeStageSocket(wsRef, connectedSessionRef);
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

    const initialCfg = selectStageStreamConfig(expandedRef.current, false, windowBlurredRef.current);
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
          if (pending.requested && stageSessionsMatch(pending.sessionName, sessionName)) {
            const targetTakeover = pending.takeoverId ?? takeoverIdRef.current;
            pendingAcquireRef.current = { requested: false };
            sendStageControlAcquire(ws, targetTakeover, setControlBusy);
          }
        });

        ws.addEventListener("message", (event) => {
          if (cancelled || wsRef.current !== ws || typeof event.data !== "string") return;
          dispatchStageSocketMessage(event.data, {
            meta: metaCacheRef.current,
            publishFrame,
            setHasFrame,
            setStreamState,
            setMachineName,
            setViewerCount,
            setController,
            setYouAreController,
            setFrameUrl,
            setFrameTitle,
            setFrameWidth,
            setFrameHeight,
            setErrorReason,
            setControlBusy,
            onControlError: onControlErrorRef.current,
            onControlChanged: onControlChangedRef.current,
            onStageError: onStageErrorRef.current,
          });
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
      closeStageSocket(wsRef, connectedSessionRef);
      publishFrame(null);
    };
  }, [shouldConnect, config.baseUrl, config.token, workspaceId, agentId, sessionName, reconnectTick, publishFrame]);

  // Adjust FPS/resolution dynamically without reconnecting when toggling expanded view, takeover, or window focus.
  useEffect(() => {
    const cfg = selectStageStreamConfig(expanded, youAreController, windowBlurred);
    sendStageJson(wsRef.current, { type: "config", ...cfg });
  }, [expanded, youAreController, windowBlurred]);

  const acquireControl = useCallback((overrideTakeoverId?: string, overrideSessionName?: string) => {
    const targetTakeover = overrideTakeoverId ?? takeoverIdRef.current;
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN && stageSessionsMatch(overrideSessionName, connectedSessionRef.current)) {
      sendStageControlAcquire(ws, targetTakeover, setControlBusy);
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
    if (!sendStageJson(ws, { type: "control_release" })) {
      setControlBusy(false);
    }
  }, []);

  const sendInput = useCallback((input: BotStageInput) => {
    if (!youControlRef.current) return;
    sendStageJson(wsRef.current, input);
  }, []);

  const requestScreenshot = useCallback(() => {
    sendStageJson(wsRef.current, { type: "screenshot_request" });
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
