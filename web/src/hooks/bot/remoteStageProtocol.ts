import type { ClientConfig } from "@/lib/api";
import {
  isVirtualDesktopStageSession,
  type BotStageController,
  type BotStageFrame,
  type BotStageInput,
  type BotStageStreamState,
} from "@/lib/bot";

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

export interface StageMetaCache {
  hasFrame: boolean;
  streamState: BotStageStreamState;
  errorReason: string | null;
  url: string;
  title: string;
  width: number;
  height: number;
}

export const PREVIEW_STREAM_CFG = { max_fps: 4, max_width: 800, quality: 72 };
export const BACKGROUND_PREVIEW_STREAM_CFG = { max_fps: 1, max_width: 640, quality: 64 };
export const EXPANDED_STREAM_CFG = { max_fps: 10, max_width: 1280, quality: 82 };

export function createStageMetaCache(): StageMetaCache {
  return {
    hasFrame: false,
    streamState: "stopped",
    errorReason: null,
    url: "",
    title: "",
    width: 0,
    height: 0,
  };
}

export function sameStageController(a: BotStageController | null, b: BotStageController | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.user_id === b.user_id &&
    a.user_name === b.user_name &&
    a.takeover_id === b.takeover_id &&
    a.acquired_at === b.acquired_at
  );
}

/** Matches exact session names or generic virtual-desktop requests against pooled virtual-desktop sessions. */
export function stageSessionsMatch(requested: string | undefined, connected: string | null): boolean {
  if (!requested) return true;
  if (!connected) return false;
  return (
    requested === connected ||
    (isVirtualDesktopStageSession(requested) && isVirtualDesktopStageSession(connected))
  );
}

export function selectStageStreamConfig(expanded: boolean, youAreController: boolean, windowBlurred: boolean) {
  if (expanded || youAreController) return EXPANDED_STREAM_CFG;
  return windowBlurred ? BACKGROUND_PREVIEW_STREAM_CFG : PREVIEW_STREAM_CFG;
}

export function closeStageSocket(
  wsRef: React.MutableRefObject<WebSocket | null>,
  connectedSessionRef: React.MutableRefObject<string | null>,
): void {
  const ws = wsRef.current;
  if (!ws) return;
  try {
    ws.close();
  } catch {
    /* Already closed. */
  }
  wsRef.current = null;
  connectedSessionRef.current = null;
}

export function sendStageJson(ws: WebSocket | null, payload: unknown): boolean {
  if (!ws || ws.readyState !== WebSocket.OPEN) return false;
  try {
    ws.send(JSON.stringify(payload));
    return true;
  } catch {
    return false;
  }
}

export function sendStageControlAcquire(
  ws: WebSocket,
  takeoverId: string | undefined,
  setControlBusy: (busy: boolean) => void,
): void {
  setControlBusy(true);
  if (
    !sendStageJson(ws, {
      type: "control_acquire",
      ...(takeoverId ? { takeover_id: takeoverId } : {}),
    })
  ) {
    setControlBusy(false);
  }
}

export interface StageMessageDispatch {
  meta: StageMetaCache;
  publishFrame: (frame: BotStageFrame | null) => void;
  setHasFrame: (value: boolean) => void;
  setStreamState: (value: BotStageStreamState) => void;
  setMachineName: React.Dispatch<React.SetStateAction<string>>;
  setViewerCount: React.Dispatch<React.SetStateAction<number>>;
  setController: React.Dispatch<React.SetStateAction<BotStageController | null>>;
  setYouAreController: React.Dispatch<React.SetStateAction<boolean>>;
  setFrameUrl: (value: string) => void;
  setFrameTitle: (value: string) => void;
  setFrameWidth: (value: number) => void;
  setFrameHeight: (value: number) => void;
  setErrorReason: (value: string | null) => void;
  setControlBusy: (value: boolean) => void;
  onControlError?: (reason: string, controllerName?: string) => void;
  onControlChanged?: () => void;
  onStageError?: (reason: string) => void;
}

/** Parses and applies an inbound remote stage WebSocket frame or control message without redundant state writes. */
export function dispatchStageSocketMessage(raw: string, ctx: StageMessageDispatch): void {
  let msg: Record<string, unknown>;
  try {
    msg = JSON.parse(raw) as Record<string, unknown>;
  } catch {
    return;
  }

  const { meta } = ctx;

  if (msg.type === "state") {
    const nextState = typeof msg.stream_state === "string" ? (msg.stream_state as BotStageStreamState) : "stopped";
    if (meta.streamState !== nextState) {
      meta.streamState = nextState;
      ctx.setStreamState(nextState);
    }
    if (typeof msg.machine_name === "string" && msg.machine_name) {
      const nextMachine = msg.machine_name;
      ctx.setMachineName((prev) => (prev === nextMachine ? prev : nextMachine));
    }
    if (typeof msg.viewer_count === "number") {
      const nextCount = msg.viewer_count;
      ctx.setViewerCount((prev) => (prev === nextCount ? prev : nextCount));
    }
    const nextCtrl = (msg.controller as BotStageController | null) ?? null;
    ctx.setController((prev) => (sameStageController(prev, nextCtrl) ? prev : nextCtrl));
    const nextYouCtrl = Boolean(msg.you_are_controller);
    ctx.setYouAreController((prev) => (prev === nextYouCtrl ? prev : nextYouCtrl));
    if (typeof msg.url === "string" && msg.url && meta.url !== msg.url) {
      meta.url = msg.url;
      ctx.setFrameUrl(msg.url);
    }
    if (typeof msg.title === "string" && msg.title && meta.title !== msg.title) {
      meta.title = msg.title;
      ctx.setFrameTitle(msg.title);
    }
    if (typeof msg.width === "number" && msg.width > 0 && meta.width !== msg.width) {
      meta.width = msg.width;
      ctx.setFrameWidth(msg.width);
    }
    if (typeof msg.height === "number" && msg.height > 0 && meta.height !== msg.height) {
      meta.height = msg.height;
      ctx.setFrameHeight(msg.height);
    }
    if (typeof msg.error_code === "string" && msg.error_code) {
      if (meta.errorReason !== msg.error_code) {
        meta.errorReason = msg.error_code;
        ctx.setErrorReason(msg.error_code);
      }
      ctx.onStageError?.(msg.error_code);
    } else if ((nextState === "live" || nextState === "waiting_session") && meta.errorReason !== null) {
      meta.errorReason = null;
      ctx.setErrorReason(null);
    }
    return;
  }

  if (msg.type === "frame" && typeof msg.data === "string") {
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
    ctx.publishFrame(nextFrame);
    if (!meta.hasFrame) {
      meta.hasFrame = true;
      ctx.setHasFrame(true);
    }
    if (meta.streamState !== "live") {
      meta.streamState = "live";
      ctx.setStreamState("live");
    }
    if (meta.errorReason !== null) {
      meta.errorReason = null;
      ctx.setErrorReason(null);
    }
    if (nextFrame.url && meta.url !== nextFrame.url) {
      meta.url = nextFrame.url;
      ctx.setFrameUrl(nextFrame.url);
    }
    if (nextFrame.title && meta.title !== nextFrame.title) {
      meta.title = nextFrame.title;
      ctx.setFrameTitle(nextFrame.title);
    }
    if (nextFrame.width > 0 && meta.width !== nextFrame.width) {
      meta.width = nextFrame.width;
      ctx.setFrameWidth(nextFrame.width);
    }
    if (nextFrame.height > 0 && meta.height !== nextFrame.height) {
      meta.height = nextFrame.height;
      ctx.setFrameHeight(nextFrame.height);
    }
    return;
  }

  if (msg.type === "control_result") {
    ctx.setControlBusy(false);
    if (msg.ok === false) {
      const reason = typeof msg.reason === "string" ? msg.reason : "stage_control_occupied";
      const ctrl = msg.controller as { user_name?: string } | undefined;
      ctx.onControlError?.(reason, ctrl?.user_name);
    } else {
      ctx.onControlChanged?.();
    }
    return;
  }

  if (msg.type === "error") {
    const code = typeof msg.code === "string" ? msg.code : "unavailable";
    if (code !== "stage_control_required" && code !== "stage_input_invalid") {
      meta.errorReason = code;
      ctx.setErrorReason(code);
    }
  }
}
