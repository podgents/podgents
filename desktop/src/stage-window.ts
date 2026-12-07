import {
  app,
  BrowserWindow,
  desktopCapturer,
  ipcMain,
  nativeTheme,
  screen,
  shell,
  type Rectangle,
} from "electron";
import path from "node:path";

import { supportsAgentCursor } from "./agent-cursor";
import type { StageBoundsState } from "./lib/store";
import type { DesktopPermissionState } from "./permissions";
import {
  focusDesktopTargetWindow,
  matchDesktopCaptureSource,
  resolveDesktopCapturePlan,
  type DesktopCapturePlan,
} from "./stage-capture";
import {
  computeCollapsedBounds,
  computeExpandedBounds,
  computeMiniBounds,
  STAGE_COLLAPSED_SIZE,
  STAGE_EXPANDED_MIN,
  STAGE_MINI_SIZE,
} from "./stage-layout";
import type { StageSession, StageSnapshot } from "./stage-watcher";

/**
 * Manages the floating virtual stage window lifecycle, layout geometry, IPC, and cross-platform
 * capture resolution across macOS, Windows, and Linux.
 */

export type StageMode = "hidden" | "collapsed" | "mini" | "expanded";

export interface DesktopLiveStageStatus {
  enabled: boolean;
  visible: boolean;
  mode: StageMode;
  sessionCount: number;
  desktopCursorOverlay: boolean;
  supportsDesktopCursorOverlay: boolean;
}

export interface StageRenderState {
  mode: StageMode;
  platform: NodeJS.Platform;
  locale: string;
  sessions: StageSession[];
  selectedSessionId: string | null;
  capturePlan: DesktopCapturePlan | null;
}

export interface StageWindowControllerOptions {
  platform?: NodeJS.Platform;
  locale: () => string;
  initialEnabled: boolean;
  initialDesktopCursorOverlay: boolean;
  initialBounds?: StageBoundsState;
  agentDesktopBinary: string;
  agentDesktopHome: string;
  getScreenRecordingState: () => Promise<DesktopPermissionState>;
  requestScreenRecordingPermission: () => Promise<void>;
  onSavePreferences: (patch: {
    liveStageEnabled?: boolean;
    desktopCursorOverlay?: boolean;
    stageBounds?: StageBoundsState;
  }) => void;
  onDesktopCursorOverlayChange: (enabled: boolean) => void;
  onStatusChange: (status: DesktopLiveStageStatus) => void;
}

export const STAGE_SESSION_PARTITION = "podgents-live-stage";
const AUTO_HIDE_DELAY_MS = 25_000;
const CAPTURE_REFRESH_INTERVAL_MS = 3_000;

export class StageWindowController {
  private readonly platform: NodeJS.Platform;
  private readonly opts: StageWindowControllerOptions;

  private window: BrowserWindow | null = null;
  private enabled: boolean;
  private desktopCursorOverlay: boolean;
  private savedBounds: StageBoundsState;
  private mode: StageMode = "hidden";
  private snapshot: StageSnapshot = { sessions: [], hasActiveSessions: false, lastActivityAt: 0 };
  private selectedSessionId: string | null = null;
  private capturePlan: DesktopCapturePlan | null = null;
  private interacting = false;
  private dismissedAt = 0;
  private disposing = false;
  private autoHideTimer: ReturnType<typeof setTimeout> | null = null;
  private captureTimer: ReturnType<typeof setInterval> | null = null;
  private ipcRegistered = false;
  private displayMediaConfigured = false;
  private lastMiniBounds: Rectangle | null = null;

  constructor(options: StageWindowControllerOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.enabled = options.initialEnabled;
    this.desktopCursorOverlay = options.initialDesktopCursorOverlay;
    this.savedBounds = { ...(options.initialBounds ?? {}) };
  }

  /** Registers stage-local IPC handlers once for the app lifetime. */
  registerIpc(): void {
    if (this.ipcRegistered) return;
    this.ipcRegistered = true;

    const isStageSender = (sender: Electron.WebContents): boolean =>
      Boolean(this.window && !this.window.isDestroyed() && sender === this.window.webContents);

    ipcMain.handle("podgents:stage:get-state", async (event) => {
      if (!isStageSender(event.sender)) return null;
      await this.refreshCapturePlan();
      return this.renderState();
    });

    ipcMain.handle("podgents:stage:set-mode", (event, nextMode: unknown) => {
      if (!isStageSender(event.sender)) return null;
      if (nextMode === "mini" || nextMode === "expanded" || nextMode === "collapsed") {
        this.applyMode(nextMode, true);
      } else if (nextMode === "hidden") {
        this.hide(true);
      }
      return this.renderState();
    });

    ipcMain.handle("podgents:stage:select-session", async (event, sessionId: unknown) => {
      if (!isStageSender(event.sender) || typeof sessionId !== "string") return null;
      if (this.snapshot.sessions.some((item) => item.id === sessionId)) {
        this.selectedSessionId = sessionId;
        await this.refreshCapturePlan();
        this.pushRenderState();
      }
      return this.renderState();
    });

    ipcMain.handle("podgents:stage:hide", (event) => {
      if (!isStageSender(event.sender)) return false;
      this.hide(true);
      return true;
    });

    ipcMain.handle("podgents:stage:interacting", (event, active: unknown) => {
      if (!isStageSender(event.sender)) return false;
      this.interacting = active === true;
      if (this.interacting) this.clearAutoHide();
      else this.scheduleAutoHideIfIdle();
      return this.interacting;
    });

    ipcMain.handle("podgents:stage:refresh-capture", async (event) => {
      if (!isStageSender(event.sender)) return null;
      await this.refreshCapturePlan();
      this.pushRenderState();
      return this.capturePlan;
    });

    ipcMain.handle("podgents:stage:request-screen-recording", async (event) => {
      if (!isStageSender(event.sender)) return false;
      await this.opts.requestScreenRecordingPermission();
      await this.refreshCapturePlan();
      this.pushRenderState();
      return true;
    });

    ipcMain.handle("podgents:stage:focus-desktop-app", async (event) => {
      if (!isStageSender(event.sender)) return false;
      const selected = this.selectedSession();
      if (!selected || selected.kind !== "desktop") return false;
      return focusDesktopTargetWindow({
        binary: this.opts.agentDesktopBinary,
        home: this.opts.agentDesktopHome,
        sessionId: selected.sessionId,
        windowId: selected.windowId,
        appName: selected.appName,
      });
    });

    ipcMain.handle("podgents:stage:open-external", async (event, url: unknown) => {
      if (!isStageSender(event.sender) || typeof url !== "string") return false;
      if (!/^https?:\/\//i.test(url)) return false;
      try {
        await shell.openExternal(url);
        return true;
      } catch {
        return false;
      }
    });
  }

  /** Returns the public status snapshot exposed to the main window settings UI. */
  status(): DesktopLiveStageStatus {
    return {
      enabled: this.enabled,
      visible: this.mode !== "hidden",
      mode: this.mode,
      sessionCount: this.snapshot.sessions.length,
      desktopCursorOverlay: this.desktopCursorOverlay,
      supportsDesktopCursorOverlay: supportsAgentCursor(this.platform),
    };
  }

  /** Enables or disables automatic floating stage display when agents automate the computer. */
  setEnabled(enabled: boolean): DesktopLiveStageStatus {
    this.enabled = enabled === true;
    this.opts.onSavePreferences({ liveStageEnabled: this.enabled });
    if (!this.enabled && this.mode !== "hidden") {
      this.hide(false);
    } else if (this.enabled && this.snapshot.hasActiveSessions && this.mode === "hidden") {
      this.applyMode("mini", false);
    }
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Toggles the OS-level desktop cursor overlay independently of the floating live stage. */
  setDesktopCursorOverlay(enabled: boolean): DesktopLiveStageStatus {
    const nextValue = supportsAgentCursor(this.platform) && enabled === true;
    this.desktopCursorOverlay = nextValue;
    this.opts.onSavePreferences({ desktopCursorOverlay: nextValue });
    this.opts.onDesktopCursorOverlayChange(nextValue);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Manually opens or switches the stage window mode (e.g. from Settings or View menu). */
  open(targetMode: "mini" | "expanded" = "mini"): DesktopLiveStageStatus {
    this.dismissedAt = 0;
    this.clearAutoHide();
    this.applyMode(targetMode, true);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Toggles stage visibility from the native menu shortcut. */
  toggle(): DesktopLiveStageStatus {
    if (this.mode === "hidden") return this.open("mini");
    this.hide(true);
    return this.status();
  }

  /** Hides the floating stage without stopping any running agent automation. */
  hide(userInitiated = false): DesktopLiveStageStatus {
    this.clearAutoHide();
    this.stopCaptureLoop();
    if (userInitiated) {
      this.dismissedAt = Math.max(Date.now(), this.snapshot.lastActivityAt);
    }
    this.mode = "hidden";
    if (this.window && !this.window.isDestroyed()) {
      // Notify the renderer before hiding so active WebSocket and MediaStream feeds tear down immediately.
      this.pushRenderState();
      this.window.hide();
    }
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Applies a fresh StageWatcher snapshot and updates window visibility automatically. */
  updateSnapshot(next: StageSnapshot): void {
    const hadSessions = this.snapshot.hasActiveSessions;
    this.snapshot = next;

    if (
      !this.selectedSessionId ||
      !next.sessions.some((item) => item.id === this.selectedSessionId)
    ) {
      this.selectedSessionId = next.sessions[0]?.id ?? null;
    }

    if (next.hasActiveSessions) {
      this.clearAutoHide();
      const hasFreshActivity = next.lastActivityAt > this.dismissedAt;
      if (this.enabled && this.mode === "hidden" && hasFreshActivity) {
        this.applyMode("mini", false);
      }
    } else if (hadSessions || this.mode !== "hidden") {
      this.scheduleAutoHideIfIdle();
    }

    if (this.mode !== "hidden") {
      void this.refreshCapturePlan().then(() => this.pushRenderState());
    }
    this.opts.onStatusChange(this.status());
  }

  /** Destroys the stage window cleanly when the application quits or the main window closes. */
  dispose(): void {
    this.disposing = true;
    this.clearAutoHide();
    this.stopCaptureLoop();
    if (this.window && !this.window.isDestroyed()) {
      this.window.destroy();
    }
    this.window = null;
    this.mode = "hidden";
    this.disposing = false;
  }

  private selectedSession(): StageSession | null {
    if (!this.selectedSessionId) return this.snapshot.sessions[0] ?? null;
    return this.snapshot.sessions.find((item) => item.id === this.selectedSessionId) ?? this.snapshot.sessions[0] ?? null;
  }

  private renderState(): StageRenderState {
    return {
      mode: this.mode,
      platform: this.platform,
      locale: this.opts.locale(),
      sessions: this.snapshot.sessions,
      selectedSessionId: this.selectedSession()?.id ?? null,
      capturePlan: this.capturePlan,
    };
  }

  private applyMode(nextMode: Exclude<StageMode, "hidden">, activate: boolean): void {
    const window = this.ensureWindow();
    const prevMode = this.mode;
    if (prevMode === "mini" && !window.isDestroyed()) {
      this.lastMiniBounds = window.getBounds();
    }
    this.mode = nextMode;

    const workArea = this.currentWorkArea(window);
    if (nextMode === "mini") {
      window.setResizable(false);
      window.setMinimumSize(STAGE_MINI_SIZE.width, STAGE_MINI_SIZE.height);
      window.setSkipTaskbar(true);
      window.setAlwaysOnTop(true, "floating");
      this.applyWorkspaceVisibility(window, true);
      const bounds = computeMiniBounds(workArea, this.savedBounds);
      window.setBounds(bounds);
      this.lastMiniBounds = bounds;
    } else if (nextMode === "collapsed") {
      window.setResizable(false);
      window.setMinimumSize(STAGE_COLLAPSED_SIZE.width, STAGE_COLLAPSED_SIZE.height);
      window.setSkipTaskbar(true);
      window.setAlwaysOnTop(true, "floating");
      this.applyWorkspaceVisibility(window, true);
      window.setBounds(computeCollapsedBounds(workArea, this.lastMiniBounds));
    } else {
      window.setSkipTaskbar(false);
      window.setAlwaysOnTop(false);
      this.applyWorkspaceVisibility(window, false);
      window.setMinimumSize(STAGE_EXPANDED_MIN.width, STAGE_EXPANDED_MIN.height);
      window.setResizable(true);
      window.setBounds(computeExpandedBounds(workArea, this.savedBounds));
      this.clearAutoHide();
    }

    if (activate) {
      window.show();
      window.focus();
    } else if (!window.isVisible()) {
      window.showInactive();
    }

    this.startCaptureLoop();
    void this.refreshCapturePlan().then(() => this.pushRenderState());
    this.opts.onStatusChange(this.status());
  }

  private ensureWindow(): BrowserWindow {
    if (this.window && !this.window.isDestroyed()) return this.window;
    this.registerIpc();

    const workArea = screen.getPrimaryDisplay().workArea;
    const initial = computeMiniBounds(workArea, this.savedBounds);
    const window = new BrowserWindow({
      x: initial.x,
      y: initial.y,
      width: initial.width,
      height: initial.height,
      show: false,
      frame: false,
      resizable: false,
      maximizable: false,
      fullscreenable: false,
      skipTaskbar: true,
      alwaysOnTop: true,
      hasShadow: true,
      roundedCorners: true,
      title: "PodGents Live Stage",
      backgroundColor: nativeTheme.shouldUseDarkColors ? "#0c1714" : "#f6f8f5",
      webPreferences: {
        preload: path.join(__dirname, "stage-preload.js"),
        // Dedicated partition keeps display-media handlers isolated from the remote web client session.
        partition: STAGE_SESSION_PARTITION,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        spellcheck: false,
      },
    });
    window.removeMenu();
    window.setMenuBarVisibility(false);
    this.applyWorkspaceVisibility(window, true);
    this.configureDisplayMedia(window);

    window.on("moved", () => {
      if (this.mode !== "mini" || window.isDestroyed()) return;
      const bounds = window.getBounds();
      this.lastMiniBounds = bounds;
      this.savedBounds = { ...this.savedBounds, miniX: bounds.x, miniY: bounds.y };
      this.opts.onSavePreferences({ stageBounds: this.savedBounds });
    });

    window.on("resized", () => {
      if (this.mode !== "expanded" || window.isDestroyed()) return;
      const bounds = window.getBounds();
      this.savedBounds = {
        ...this.savedBounds,
        expandedWidth: bounds.width,
        expandedHeight: bounds.height,
      };
      this.opts.onSavePreferences({ stageBounds: this.savedBounds });
    });

    window.on("close", (event) => {
      if (!this.disposing && this.window === window) {
        event.preventDefault();
        this.hide(true);
      }
    });

    window.on("closed", () => {
      if (this.window === window) {
        this.window = null;
        this.mode = "hidden";
      }
    });

    window.webContents.on("did-finish-load", () => {
      this.pushRenderState();
    });

    void window.loadFile(path.join(app.getAppPath(), "stage", "stage.html"), {
      query: { locale: this.opts.locale() },
    });
    this.window = window;
    return window;
  }

  private configureDisplayMedia(window: BrowserWindow): void {
    if (this.displayMediaConfigured) return;
    this.displayMediaConfigured = true;
    try {
      const targetSession = window.webContents.session;
      if (typeof targetSession.setDisplayMediaRequestHandler !== "function") return;
      targetSession.setDisplayMediaRequestHandler(
        async (request, callback) => {
          const originUrl = request.frame?.url ?? "";
          if (!originUrl.startsWith("file://")) {
            callback({});
            return;
          }
          try {
            const sources = await desktopCapturer.getSources({
              types: ["window", "screen"],
              thumbnailSize: { width: 0, height: 0 },
              fetchWindowIcons: false,
            });
            const selected = this.selectedSession();
            const exclude = new Set<string>();
            const ownId = this.window && !this.window.isDestroyed() ? this.window.getMediaSourceId() : "";
            if (ownId) exclude.add(ownId);
            const matched =
              selected && selected.kind === "desktop"
                ? matchDesktopCaptureSource(selected, sources, exclude)
                : null;
            const fallback = matched ?? sources.find((item) => !exclude.has(item.id));
            if (fallback) {
              callback({ video: fallback });
              return;
            }
          } catch {
            /* Fall through and cancel the request cleanly. */
          }
          callback({});
        },
        this.platform === "linux" ? { useSystemPicker: true } : undefined,
      );
    } catch {
      /* Older Electron builds without system picker support fall back to getUserMedia sources. */
    }
  }

  private applyWorkspaceVisibility(window: BrowserWindow, floating: boolean): void {
    if (this.platform !== "darwin" && this.platform !== "linux") return;
    try {
      window.setVisibleOnAllWorkspaces(floating, { visibleOnFullScreen: floating });
    } catch {
      /* Ignore on window managers that do not expose workspace pinning. */
    }
  }

  private currentWorkArea(window: BrowserWindow): Rectangle {
    try {
      if (!window.isDestroyed() && window.isVisible()) {
        return screen.getDisplayMatching(window.getBounds()).workArea;
      }
    } catch {
      /* Fall back to the primary display. */
    }
    return screen.getPrimaryDisplay().workArea;
  }

  private startCaptureLoop(): void {
    if (this.captureTimer) return;
    this.captureTimer = setInterval(() => {
      if (this.mode === "hidden") return;
      const selected = this.selectedSession();
      if (selected?.kind !== "desktop") return;
      void this.refreshCapturePlan().then(() => this.pushRenderState());
    }, CAPTURE_REFRESH_INTERVAL_MS);
    this.captureTimer.unref?.();
  }

  private stopCaptureLoop(): void {
    if (!this.captureTimer) return;
    clearInterval(this.captureTimer);
    this.captureTimer = null;
  }

  private async refreshCapturePlan(): Promise<void> {
    const selected = this.selectedSession();
    if (!selected || selected.kind !== "desktop") {
      this.capturePlan = null;
      return;
    }

    const screenRecordingState =
      this.platform === "darwin" ? await this.opts.getScreenRecordingState().catch(() => "prompt" as const) : "granted";

    let matchedSource = null;
    if (this.platform !== "darwin" || screenRecordingState === "granted") {
      try {
        const sources = await desktopCapturer.getSources({
          types: ["window"],
          thumbnailSize: { width: 0, height: 0 },
          fetchWindowIcons: false,
        });
        const exclude = new Set<string>();
        const ownId = this.window && !this.window.isDestroyed() ? this.window.getMediaSourceId() : "";
        if (ownId) exclude.add(ownId);
        matchedSource = matchDesktopCaptureSource(selected, sources, exclude);
      } catch {
        matchedSource = null;
      }
    }

    this.capturePlan = resolveDesktopCapturePlan({
      platform: this.platform,
      env: process.env,
      screenRecordingState,
      matchedSource,
    });
  }

  private pushRenderState(): void {
    if (!this.window || this.window.isDestroyed()) return;
    this.window.webContents.send("podgents:stage:state", this.renderState());
  }

  private scheduleAutoHideIfIdle(): void {
    if (this.mode === "hidden" || this.mode === "expanded" || this.interacting) return;
    if (this.snapshot.hasActiveSessions) return;
    if (this.autoHideTimer) return;
    this.autoHideTimer = setTimeout(() => {
      this.autoHideTimer = null;
      if (!this.snapshot.hasActiveSessions && this.mode !== "expanded" && !this.interacting) {
        this.hide(false);
      }
    }, AUTO_HIDE_DELAY_MS);
    this.autoHideTimer.unref?.();
  }

  private clearAutoHide(): void {
    if (!this.autoHideTimer) return;
    clearTimeout(this.autoHideTimer);
    this.autoHideTimer = null;
  }
}
