import {
  app,
  BrowserWindow,
  desktopCapturer,
  ipcMain,
  screen,
  shell,
  WebContentsView,
  type Rectangle,
  type Session,
} from "electron";
import path from "node:path";

import { supportsAgentCursor } from "./agent-cursor";
import type { ForegroundStageState } from "./foreground-gate";
import type { StageBoundsState, StagePresentation } from "./lib/store";
import type { DesktopPermissionState } from "./permissions";
import {
  focusDesktopTargetWindow,
  isInternalOverlayTitle,
  matchDesktopCaptureSource,
  matchDesktopScreenSource,
  resolveDesktopCapturePlan,
  type CaptureSourceScope,
  type DesktopCapturePlan,
} from "./stage-capture";
import {
  clampEmbeddedBounds,
  computeCollapsedBounds,
  computeExpandedBounds,
  computeMiniBounds,
  snapMiniBoundsToEdges,
  STAGE_COLLAPSED_SIZE,
  STAGE_EXPANDED_MIN,
  STAGE_MINI_SIZE,
} from "./stage-layout";
import type { StageSession, StageSessionKind, StageSnapshot } from "./stage-watcher";

/**
 * Manages the live stage lifecycle in both embedded (docked WebContentsView inside the main window)
 * and floating (frameless transparent BrowserWindow) presentations across macOS, Windows, and Linux.
 */

export type StageMode = "hidden" | "collapsed" | "mini" | "expanded";

export interface StageSessionSummary {
  id: string;
  kind: StageSessionKind;
  title: string;
  sessionName?: string;
  url?: string;
  appName?: string;
  windowTitle?: string;
  lastCommand?: string;
  status?: "running" | "idle" | "error";
  recentActions?: string[];
  topicId?: string;
  topicTitle?: string;
  agentId?: string;
  agentName?: string;
  active: boolean;
  updatedAt: number;
}

export interface DesktopFramePreview {
  data: string;
  contentType: string;
  width: number;
  height: number;
  title?: string;
  appName?: string;
}

export interface EmbeddedStageBounds {
  x: number;
  y: number;
  width: number;
  height: number;
  visible: boolean;
}

export interface DesktopLiveStageStatus {
  enabled: boolean;
  visible: boolean;
  mode: StageMode;
  presentation: StagePresentation;
  sessionCount: number;
  activeSessionTitle?: string;
  activeSessionKind?: StageSessionKind;
  activeSessionTopicId?: string;
  activeSessionTopicTitle?: string;
  activeSessionAgentId?: string;
  activeSessionAgentName?: string;
  foregroundPending: boolean;
  foregroundActive: boolean;
  sessions: StageSessionSummary[];
  desktopCursorOverlay: boolean;
  supportsDesktopCursorOverlay: boolean;
  foregroundApprovalRequired: boolean;
}

export interface StageRenderState {
  mode: StageMode;
  presentation: StagePresentation;
  platform: NodeJS.Platform;
  locale: string;
  sessions: StageSession[];
  selectedSessionId: string | null;
  capturePlan: DesktopCapturePlan | null;
  foreground: ForegroundStageState | null;
}

export interface StageWindowControllerOptions {
  platform?: NodeJS.Platform;
  locale: () => string;
  initialEnabled: boolean;
  initialPresentation?: StagePresentation;
  initialDesktopCursorOverlay: boolean;
  initialForegroundApprovalRequired?: boolean;
  initialBounds?: StageBoundsState;
  getHostWindow?: () => BrowserWindow | null;
  agentDesktopBinary: string;
  agentDesktopHome: string;
  /** Supplies the loopback bearer token for the isolated Linux virtual desktop stream. */
  getVirtualDesktopStreamAuth?: () => { port: number; token: string } | null;
  getScreenRecordingState: () => Promise<DesktopPermissionState>;
  requestScreenRecordingPermission: () => Promise<void>;
  onSavePreferences: (patch: {
    liveStageEnabled?: boolean;
    liveStagePresentation?: StagePresentation;
    desktopCursorOverlay?: boolean;
    foregroundApprovalRequired?: boolean;
    stageBounds?: StageBoundsState;
  }) => void;
  onDesktopCursorOverlayChange: (enabled: boolean) => void;
  onForegroundApprovalChange?: (required: boolean) => void;
  onApproveForeground?: (id?: string) => Promise<boolean>;
  onDenyForeground?: (id?: string) => boolean;
  onReclaimForeground?: () => Promise<boolean>;
  onForegroundPromptHover?: (hovered: boolean) => void;
  onOpenTopic?: (topicId: string) => void;
  extraExcludedMediaSourceIds?: () => Iterable<string>;
  onStatusChange: (status: DesktopLiveStageStatus) => void;
}

export const STAGE_SESSION_PARTITION = "podgents-live-stage";
const AUTO_HIDE_DELAY_MS = 25_000;
const CAPTURE_REFRESH_INTERVAL_MS = 3_000;
const MINI_SNAP_DEBOUNCE_MS = 180;
const EMBEDDED_BORDER_RADIUS = 16;

export class StageWindowController {
  private readonly platform: NodeJS.Platform;
  private readonly opts: StageWindowControllerOptions;

  private window: BrowserWindow | null = null;
  private embeddedView: WebContentsView | null = null;
  private attachedHostWindow: BrowserWindow | null = null;
  private embeddedSlot: EmbeddedStageBounds | null = null;
  private enabled: boolean;
  private presentation: StagePresentation;
  private temporaryFloatingForPrompt = false;
  private desktopCursorOverlay: boolean;
  private foregroundApprovalRequired: boolean;
  private savedBounds: StageBoundsState;
  private mode: StageMode = "hidden";
  private snapshot: StageSnapshot = { sessions: [], hasActiveSessions: false, lastActivityAt: 0 };
  private selectedSessionId: string | null = null;
  private capturePlan: DesktopCapturePlan | null = null;
  private foreground: ForegroundStageState | null = null;
  private openedForForeground = false;
  private interacting = false;
  private dismissedAt = 0;
  private disposing = false;
  private autoHideTimer: ReturnType<typeof setTimeout> | null = null;
  private captureTimer: ReturnType<typeof setInterval> | null = null;
  private captureRefreshInFlight: Promise<boolean> | null = null;
  private snapTimer: ReturnType<typeof setTimeout> | null = null;
  private snapping = false;
  private ipcRegistered = false;
  private displayMediaConfigured = false;
  private webRequestConfigured = false;
  private lastMiniBounds: Rectangle | null = null;
  private lastEmbeddedBoundsKey = "";
  private embeddedVisible = false;

  constructor(options: StageWindowControllerOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.enabled = options.initialEnabled;
    this.presentation = options.initialPresentation === "floating" ? "floating" : "embedded";
    this.desktopCursorOverlay = options.initialDesktopCursorOverlay;
    this.foregroundApprovalRequired = options.initialForegroundApprovalRequired !== false;
    this.savedBounds = { ...(options.initialBounds ?? {}) };
  }

  /** Registers stage-local IPC handlers once for the app lifetime. */
  registerIpc(): void {
    if (this.ipcRegistered) return;
    this.ipcRegistered = true;

    const isStageSender = (sender: Electron.WebContents): boolean => {
      if (this.window && !this.window.isDestroyed() && sender === this.window.webContents) return true;
      if (this.embeddedView && !this.embeddedView.webContents.isDestroyed() && sender === this.embeddedView.webContents) {
        return true;
      }
      return false;
    };

    ipcMain.handle("podgents:stage:get-state", async (event) => {
      if (!isStageSender(event.sender)) return null;
      await this.refreshCapturePlan();
      return this.renderStateForSender(event.sender);
    });

    ipcMain.handle("podgents:stage:set-mode", (event, nextMode: unknown) => {
      if (!isStageSender(event.sender)) return null;
      if (nextMode === "mini" || nextMode === "expanded" || nextMode === "collapsed") {
        this.applyMode(nextMode, true);
      } else if (nextMode === "hidden") {
        this.hide(true);
      }
      return this.renderStateForSender(event.sender);
    });

    ipcMain.handle("podgents:stage:set-presentation", (event, nextPresentation: unknown) => {
      if (!isStageSender(event.sender)) return null;
      if (nextPresentation === "embedded" || nextPresentation === "floating") {
        this.setPresentation(nextPresentation, true);
      }
      return this.renderStateForSender(event.sender);
    });

    ipcMain.handle("podgents:stage:select-session", async (event, sessionId: unknown) => {
      if (!isStageSender(event.sender) || typeof sessionId !== "string") return null;
      if (this.snapshot.sessions.some((item) => item.id === sessionId)) {
        this.selectedSessionId = sessionId;
        await this.refreshCapturePlan();
        this.pushRenderState();
        this.opts.onStatusChange(this.status());
      }
      return this.renderStateForSender(event.sender);
    });

    ipcMain.handle("podgents:stage:hide", (event) => {
      if (!isStageSender(event.sender)) return false;
      if (this.foreground?.kind === "pending") {
        this.opts.onDenyForeground?.(this.foreground.id);
      }
      this.hide(true);
      return true;
    });

    ipcMain.handle("podgents:stage:interacting", (event, active: unknown) => {
      if (!isStageSender(event.sender)) return false;
      this.interacting = active === true;
      this.opts.onForegroundPromptHover?.(this.interacting);
      if (this.interacting) this.clearAutoHide();
      else this.scheduleAutoHideIfIdle();
      return this.interacting;
    });

    ipcMain.handle("podgents:stage:approve-foreground", async (event, id: unknown) => {
      if (!isStageSender(event.sender)) return false;
      const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
      return (await this.opts.onApproveForeground?.(requestId)) ?? false;
    });

    ipcMain.handle("podgents:stage:deny-foreground", (event, id: unknown) => {
      if (!isStageSender(event.sender)) return false;
      const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
      return this.opts.onDenyForeground?.(requestId) ?? false;
    });

    ipcMain.handle("podgents:stage:reclaim-foreground", async (event) => {
      if (!isStageSender(event.sender)) return false;
      return (await this.opts.onReclaimForeground?.()) ?? false;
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
        windowId: selected.windowId,
        appName: selected.appName,
        windowTitle: selected.windowTitle,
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

    ipcMain.handle("podgents:stage:open-topic", (event, topicId: unknown) => {
      if (!isStageSender(event.sender) || typeof topicId !== "string") return false;
      const trimmed = topicId.trim();
      if (!trimmed) return false;
      this.opts.onOpenTopic?.(trimmed);
      return true;
    });
  }

  /** Returns the public status snapshot exposed to the main window shell and settings UI. */
  status(): DesktopLiveStageStatus {
    const selected = this.selectedSession();
    const sessions: StageSessionSummary[] = this.snapshot.sessions.map((item) => ({
      id: item.id,
      kind: item.kind,
      title: item.title,
      ...(item.kind === "browser" ? { sessionName: item.sessionName, url: item.url } : {}),
      ...(item.kind === "desktop"
        ? {
            appName: item.appName,
            windowTitle: item.windowTitle,
            lastCommand: item.lastCommand,
            status: item.status,
            recentActions: item.recentActions.map((entry) => entry.command),
          }
        : {}),
      ...(item.topicId ? { topicId: item.topicId } : {}),
      ...(item.topicTitle ? { topicTitle: item.topicTitle } : {}),
      ...(item.agentId ? { agentId: item.agentId } : {}),
      ...(item.agentName ? { agentName: item.agentName } : {}),
      active: item.active,
      updatedAt: item.updatedAt,
    }));
    const fgActive = this.foreground?.kind === "pending" || this.foreground?.kind === "active" ? this.foreground : null;
    const activeTitle = fgActive ? fgActive.appName : selected?.title;
    const activeKind: StageSessionKind | undefined = selected?.kind ?? (fgActive ? "desktop" : undefined);
    const activeTopicId = fgActive?.topicId || selected?.topicId;
    const activeTopicTitle = fgActive?.topicTitle || selected?.topicTitle;
    const activeAgentId = selected?.agentId;
    const activeAgentName = fgActive?.agentName || selected?.agentName;

    return {
      enabled: this.enabled,
      visible: this.mode !== "hidden",
      mode: this.mode,
      presentation: this.presentation,
      sessionCount: this.snapshot.sessions.length,
      ...(activeTitle ? { activeSessionTitle: activeTitle } : {}),
      ...(activeKind ? { activeSessionKind: activeKind } : {}),
      ...(activeTopicId ? { activeSessionTopicId: activeTopicId } : {}),
      ...(activeTopicTitle ? { activeSessionTopicTitle: activeTopicTitle } : {}),
      ...(activeAgentId ? { activeSessionAgentId: activeAgentId } : {}),
      ...(activeAgentName ? { activeSessionAgentName: activeAgentName } : {}),
      foregroundPending: this.foreground?.kind === "pending",
      foregroundActive: this.foreground?.kind === "active",
      sessions,
      desktopCursorOverlay: this.desktopCursorOverlay,
      supportsDesktopCursorOverlay: supportsAgentCursor(this.platform),
      foregroundApprovalRequired: this.foregroundApprovalRequired,
    };
  }

  /** Captures a JPEG preview frame of the active local desktop target window for embedded topic views. */
  async captureDesktopFrame(): Promise<DesktopFramePreview | null> {
    const desktopSession = this.snapshot.sessions.find((item) => item.kind === "desktop");
    if (!desktopSession || desktopSession.kind !== "desktop") return null;
    const permission = await this.opts.getScreenRecordingState();
    if (permission === "denied") return null;
    try {
      const sources = await desktopCapturer.getSources({
        types: ["window", "screen"],
        thumbnailSize: { width: 960, height: 600 },
        fetchWindowIcons: false,
      });
      const exclude = this.excludedMediaSourceIds();
      const matched =
        matchDesktopCaptureSource(desktopSession, sources, exclude) ??
        matchDesktopScreenSource(sources, exclude);
      const source = matched ? sources.find((item) => item.id === matched.id) : null;
      if (!source) return null;
      const image = source.thumbnail;
      if (!image || image.isEmpty()) return null;
      const size = image.getSize();
      const jpeg = image.toJPEG(74);
      if (jpeg.length === 0) return null;
      return {
        data: jpeg.toString("base64"),
        contentType: "image/jpeg",
        width: size.width,
        height: size.height,
        title: desktopSession.windowTitle || desktopSession.title,
        appName: desktopSession.appName,
      };
    } catch {
      return null;
    }
  }

  /** Brings the active local desktop automation target window to the foreground. */
  async focusDesktopApp(): Promise<boolean> {
    const desktopSession = this.snapshot.sessions.find((item) => item.kind === "desktop");
    if (!desktopSession || desktopSession.kind !== "desktop") return false;
    return focusDesktopTargetWindow({
      binary: this.opts.agentDesktopBinary,
      home: this.opts.agentDesktopHome,
      windowId: desktopSession.windowId,
      appName: desktopSession.appName,
      windowTitle: desktopSession.windowTitle,
    });
  }

  /** Returns the Electron media source ID of the floating stage window when instantiated. */
  mediaSourceId(): string | null {
    if (!this.window || this.window.isDestroyed()) return null;
    try {
      return this.window.getMediaSourceId() || null;
    } catch {
      return null;
    }
  }

  /** Switches between embedded (inside main window) and floating (independent OS window) presentation. */
  setPresentation(nextPresentation: StagePresentation, userInitiated = false): DesktopLiveStageStatus {
    const normalized: StagePresentation = nextPresentation === "floating" ? "floating" : "embedded";
    if (this.presentation === normalized && !this.temporaryFloatingForPrompt) {
      return this.status();
    }

    this.temporaryFloatingForPrompt = false;
    this.presentation = normalized;
    this.opts.onSavePreferences({ liveStagePresentation: normalized });

    if (normalized === "floating") {
      this.suspendEmbeddedView();
      if (this.mode !== "hidden") {
        const targetMode: Exclude<StageMode, "hidden"> = this.mode === "expanded" ? "expanded" : "mini";
        this.applyMode(targetMode, userInitiated);
        return this.status();
      }
    } else {
      this.suspendFloatingWindow();
      if (this.mode !== "hidden") {
        const targetMode: Exclude<StageMode, "hidden"> = this.mode === "expanded" ? "expanded" : "mini";
        const host = this.opts.getHostWindow?.() ?? null;
        if (userInitiated && host && !host.isDestroyed()) {
          if (host.isMinimized()) host.restore();
          host.show();
          host.focus();
        }
        this.applyMode(targetMode, userInitiated);
        return this.status();
      }
    }

    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Selects an active stage session from the main window shell. */
  async selectSession(sessionId: string): Promise<DesktopLiveStageStatus> {
    if (this.snapshot.sessions.some((item) => item.id === sessionId)) {
      this.selectedSessionId = sessionId;
      await this.refreshCapturePlan();
      this.pushRenderState();
    }
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Updates the embedded WebContentsView rectangle reported by the main window layout host. */
  setEmbeddedBounds(slot: EmbeddedStageBounds | null): void {
    this.embeddedSlot = slot;
    this.syncEmbeddedView();
  }

  /** Detaches any embedded WebContentsView cleanly when the host window closes. */
  detachHost(): void {
    this.embeddedSlot = null;
    if (this.effectivePresentation() === "embedded") {
      this.stopCaptureLoop();
    }
    if (this.embeddedView) {
      if (this.attachedHostWindow && !this.attachedHostWindow.isDestroyed()) {
        try {
          this.attachedHostWindow.contentView.removeChildView(this.embeddedView);
        } catch {
          /* Ignore removal failures during window teardown. */
        }
      }
      this.attachedHostWindow = null;
      this.embeddedVisible = false;
      this.lastEmbeddedBoundsKey = "";
      try {
        this.embeddedView.webContents.close();
      } catch {
        /* Already closed. */
      }
      this.embeddedView = null;
    }
  }

  /** Enables or disables requiring confirmation before agents focus native foreground apps. */
  setForegroundApprovalRequired(required: boolean): DesktopLiveStageStatus {
    this.foregroundApprovalRequired = required === true;
    this.opts.onSavePreferences({ foregroundApprovalRequired: this.foregroundApprovalRequired });
    this.opts.onForegroundApprovalChange?.(this.foregroundApprovalRequired);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Applies the latest foreground approval/lease state and surfaces pending requests without stealing focus. */
  updateForegroundState(next: ForegroundStageState | null): void {
    this.foreground = next;
    if (next?.kind === "pending") {
      this.clearAutoHide();
      const needsFloatingFallback = this.presentation === "embedded" && !this.isHostWindowVisible();
      if (needsFloatingFallback) {
        this.temporaryFloatingForPrompt = true;
        this.suspendEmbeddedView();
      }
      if (this.mode === "hidden") {
        this.openedForForeground = !this.enabled;
        this.applyMode("mini", false);
      } else if (this.mode === "collapsed") {
        this.applyMode("mini", false);
      } else if (needsFloatingFallback) {
        this.applyMode("mini", false);
      } else {
        void this.refreshCapturePlan().then(() => this.pushRenderState());
      }
      this.opts.onStatusChange(this.status());
      return;
    }

    if (this.temporaryFloatingForPrompt) {
      this.temporaryFloatingForPrompt = false;
      this.suspendFloatingWindow();
      if (this.mode !== "hidden") {
        this.syncEmbeddedView();
      }
    }

    if (next?.kind === "active") {
      this.clearAutoHide();
      if (this.mode === "hidden" && (this.enabled || this.openedForForeground)) {
        this.applyMode("mini", false);
      } else if (this.mode !== "hidden") {
        void this.refreshCapturePlan().then(() => this.pushRenderState());
      }
      this.opts.onStatusChange(this.status());
      return;
    }

    if (next?.kind === "notice") {
      if (this.mode !== "hidden") {
        this.pushRenderState();
      }
      this.opts.onStatusChange(this.status());
      return;
    }

    if (
      this.openedForForeground &&
      !this.enabled &&
      !this.snapshot.hasActiveSessions &&
      this.mode === "mini" &&
      !this.interacting
    ) {
      this.openedForForeground = false;
      this.hide(false);
      return;
    }
    this.openedForForeground = false;
    if (this.mode !== "hidden") {
      void this.refreshCapturePlan().then(() => this.pushRenderState());
      if (!this.snapshot.hasActiveSessions) {
        this.scheduleAutoHideIfIdle();
      }
    }
    this.opts.onStatusChange(this.status());
  }

  /** Enables or disables automatic stage display when agents automate the computer. */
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

  /** Toggles the OS-level desktop cursor overlay independently of the live stage. */
  setDesktopCursorOverlay(enabled: boolean): DesktopLiveStageStatus {
    const nextValue = supportsAgentCursor(this.platform) && enabled === true;
    this.desktopCursorOverlay = nextValue;
    this.opts.onSavePreferences({ desktopCursorOverlay: nextValue });
    this.opts.onDesktopCursorOverlayChange(nextValue);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Manually opens or switches the stage mode (e.g. from Settings, topbar pill, or View menu). */
  open(targetMode: "mini" | "expanded" = "mini", sessionId?: string): DesktopLiveStageStatus {
    this.dismissedAt = 0;
    this.openedForForeground = false;
    this.temporaryFloatingForPrompt = false;
    this.clearAutoHide();
    if (sessionId && this.snapshot.sessions.some((item) => item.id === sessionId)) {
      this.selectedSessionId = sessionId;
    }
    this.applyMode(targetMode, true);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Toggles stage visibility from the native menu shortcut or topbar trigger. */
  toggle(): DesktopLiveStageStatus {
    if (this.mode === "hidden" || this.mode === "collapsed") return this.open("mini");
    this.hide(true);
    return this.status();
  }

  /** Hides the live stage without stopping any running agent automation. */
  hide(userInitiated = false): DesktopLiveStageStatus {
    this.clearAutoHide();
    this.clearSnapTimer();
    this.stopCaptureLoop();
    this.openedForForeground = false;
    this.temporaryFloatingForPrompt = false;
    this.interacting = false;
    this.opts.onForegroundPromptHover?.(false);
    if (userInitiated) {
      this.dismissedAt = Math.max(Date.now(), this.snapshot.lastActivityAt);
    }
    this.mode = "hidden";
    this.suspendFloatingWindow();
    this.suspendEmbeddedView();
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Applies a fresh StageWatcher snapshot and updates stage visibility automatically. */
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

  /** Destroys both floating and embedded views cleanly when the application quits. */
  dispose(): void {
    this.disposing = true;
    this.clearAutoHide();
    this.clearSnapTimer();
    this.stopCaptureLoop();
    this.detachHost();
    if (this.window && !this.window.isDestroyed()) {
      this.window.destroy();
    }
    this.window = null;
    this.mode = "hidden";
    this.disposing = false;
  }

  private effectivePresentation(): StagePresentation {
    if (this.presentation === "floating" || this.temporaryFloatingForPrompt) {
      return "floating";
    }
    return "embedded";
  }

  private isHostWindowVisible(): boolean {
    const host = this.opts.getHostWindow?.() ?? null;
    return Boolean(host && !host.isDestroyed() && host.isVisible() && !host.isMinimized());
  }

  private selectedSession(): StageSession | null {
    if (!this.selectedSessionId) return this.snapshot.sessions[0] ?? null;
    return this.snapshot.sessions.find((item) => item.id === this.selectedSessionId) ?? this.snapshot.sessions[0] ?? null;
  }

  private renderState(overrideMode?: StageMode, overridePresentation?: StagePresentation): StageRenderState {
    return {
      mode: overrideMode ?? this.mode,
      presentation: overridePresentation ?? this.effectivePresentation(),
      platform: this.platform,
      locale: this.opts.locale(),
      sessions: this.snapshot.sessions,
      selectedSessionId: this.selectedSession()?.id ?? null,
      capturePlan: this.capturePlan,
      foreground: this.foreground,
    };
  }

  private renderStateForSender(sender: Electron.WebContents): StageRenderState {
    const isEmbeddedSender = Boolean(
      this.embeddedView && !this.embeddedView.webContents.isDestroyed() && sender === this.embeddedView.webContents,
    );
    const activePresentation = this.effectivePresentation();
    if (isEmbeddedSender) {
      const visible =
        activePresentation === "embedded" &&
        this.mode !== "hidden" &&
        this.mode !== "collapsed" &&
        Boolean(this.embeddedSlot?.visible && this.embeddedSlot.width >= 80 && this.embeddedSlot.height >= 80);
      return this.renderState(visible ? this.mode : "hidden", "embedded");
    }
    const floatingActive = activePresentation === "floating" && this.mode !== "hidden";
    return this.renderState(floatingActive ? this.mode : "hidden", "floating");
  }

  private applyMode(nextMode: Exclude<StageMode, "hidden">, activate: boolean): void {
    const prevMode = this.mode;
    this.mode = nextMode;

    if (this.effectivePresentation() === "embedded") {
      this.suspendFloatingWindow();
      if (nextMode === "collapsed") {
        this.suspendEmbeddedView();
        this.stopCaptureLoop();
        this.opts.onStatusChange(this.status());
        return;
      }
      if (nextMode === "expanded") {
        this.clearAutoHide();
      }
      this.syncEmbeddedView();
      if (this.embeddedVisible) {
        this.startCaptureLoop();
        void this.refreshCapturePlan().then(() => this.pushRenderState());
      }
      this.opts.onStatusChange(this.status());
      return;
    }

    this.suspendEmbeddedView();
    const window = this.ensureFloatingWindow();
    if (prevMode === "mini" && !window.isDestroyed()) {
      this.lastMiniBounds = window.getBounds();
    }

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

  private suspendFloatingWindow(): void {
    if (!this.window || this.window.isDestroyed()) return;
    this.window.webContents.send("podgents:stage:state", this.renderState("hidden", "floating"));
    if (this.window.isVisible()) {
      this.window.hide();
    }
  }

  private suspendEmbeddedView(): void {
    if (this.effectivePresentation() === "embedded") {
      this.stopCaptureLoop();
    }
    if (!this.embeddedView || this.embeddedView.webContents.isDestroyed()) {
      this.embeddedVisible = false;
      this.lastEmbeddedBoundsKey = "";
      return;
    }
    if (!this.embeddedVisible && this.lastEmbeddedBoundsKey === "") {
      return;
    }
    this.embeddedVisible = false;
    this.lastEmbeddedBoundsKey = "";
    this.embeddedView.webContents.send("podgents:stage:state", this.renderState("hidden", "embedded"));
    this.embeddedView.setVisible(false);
    this.embeddedView.setBounds({ x: 0, y: 0, width: 0, height: 0 });
  }

  private ensureEmbeddedView(hostWindow: BrowserWindow): WebContentsView {
    if (this.embeddedView && !this.embeddedView.webContents.isDestroyed()) {
      if (this.attachedHostWindow !== hostWindow) {
        if (this.attachedHostWindow && !this.attachedHostWindow.isDestroyed()) {
          try {
            this.attachedHostWindow.contentView.removeChildView(this.embeddedView);
          } catch {
            /* Ignore removal failures from previous host. */
          }
        }
        hostWindow.contentView.addChildView(this.embeddedView);
        this.attachedHostWindow = hostWindow;
      }
      return this.embeddedView;
    }

    this.registerIpc();
    const view = new WebContentsView({
      webPreferences: {
        preload: path.join(__dirname, "stage-preload.js"),
        // Dedicated partition keeps display-media handlers and loopback stream auth isolated from the web client.
        partition: STAGE_SESSION_PARTITION,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        spellcheck: false,
      },
    });
    view.setBackgroundColor("#00000000");
    try {
      view.setBorderRadius(EMBEDDED_BORDER_RADIUS);
    } catch {
      /* Ignore on platforms where native view border radius is unsupported. */
    }
    view.setVisible(false);
    view.setBounds({ x: 0, y: 0, width: 0, height: 0 });

    this.configureDisplayMedia(view.webContents.session);
    this.configureLoopbackStreamHeaders(view.webContents.session);

    view.webContents.on("did-finish-load", () => {
      this.pushRenderState();
    });

    hostWindow.contentView.addChildView(view);
    this.embeddedView = view;
    this.attachedHostWindow = hostWindow;

    void view.webContents.loadFile(path.join(app.getAppPath(), "stage", "stage.html"), {
      query: { locale: this.opts.locale() },
    });
    return view;
  }

  private syncEmbeddedView(): void {
    const hostWindow = this.opts.getHostWindow?.() ?? null;
    const slot = this.embeddedSlot;
    const shouldShow =
      this.effectivePresentation() === "embedded" &&
      this.mode !== "hidden" &&
      this.mode !== "collapsed" &&
      Boolean(hostWindow && !hostWindow.isDestroyed()) &&
      Boolean(slot && slot.visible && slot.width >= 80 && slot.height >= 80);

    if (!shouldShow || !hostWindow || !slot) {
      this.suspendEmbeddedView();
      return;
    }

    const view = this.ensureEmbeddedView(hostWindow);
    const [contentW = 0, contentH = 0] = hostWindow.getContentSize();
    const clamped = clampEmbeddedBounds(slot, { width: contentW, height: contentH });
    if (clamped.width < 80 || clamped.height < 80) {
      this.suspendEmbeddedView();
      return;
    }

    const boundsKey = `${clamped.x}:${clamped.y}:${clamped.width}:${clamped.height}`;
    const wasVisible = this.embeddedVisible;
    if (!wasVisible) {
      // Re-adding on reveal ensures the embedded view sits above the main webContents layer.
      hostWindow.contentView.addChildView(view);
      try {
        view.setBorderRadius(EMBEDDED_BORDER_RADIUS);
      } catch {
        /* Ignore when unsupported. */
      }
    }
    if (boundsKey !== this.lastEmbeddedBoundsKey) {
      view.setBounds(clamped);
      this.lastEmbeddedBoundsKey = boundsKey;
    }
    if (!wasVisible) {
      view.setVisible(true);
      this.embeddedVisible = true;
      this.startCaptureLoop();
      this.pushRenderState();
    }
  }

  private ensureFloatingWindow(): BrowserWindow {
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
      transparent: true,
      backgroundColor: "#00000000",
      resizable: false,
      maximizable: false,
      fullscreenable: false,
      skipTaskbar: true,
      alwaysOnTop: true,
      hasShadow: false,
      roundedCorners: false,
      title: "PodGents Live Stage",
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
    this.configureDisplayMedia(window.webContents.session);
    this.configureLoopbackStreamHeaders(window.webContents.session);

    window.on("moved", () => {
      if (this.mode !== "mini" || window.isDestroyed() || this.snapping) return;
      const bounds = window.getBounds();
      this.lastMiniBounds = bounds;
      this.savedBounds = { ...this.savedBounds, miniX: bounds.x, miniY: bounds.y };
      this.opts.onSavePreferences({ stageBounds: this.savedBounds });
      this.scheduleMiniEdgeSnap(window);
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
        if (this.foreground?.kind === "pending") {
          this.opts.onDenyForeground?.(this.foreground.id);
        }
        this.hide(true);
      }
    });

    window.on("closed", () => {
      if (this.window === window) {
        this.window = null;
        if (this.effectivePresentation() === "floating") {
          this.mode = "hidden";
        }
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

  private scheduleMiniEdgeSnap(window: BrowserWindow): void {
    this.clearSnapTimer();
    this.snapTimer = setTimeout(() => {
      this.snapTimer = null;
      if (this.mode !== "mini" || window.isDestroyed()) return;
      const current = window.getBounds();
      const workArea = this.currentWorkArea(window);
      const snapped = snapMiniBoundsToEdges(current, workArea);
      if (snapped.x === current.x && snapped.y === current.y) return;
      this.snapping = true;
      try {
        window.setBounds(snapped, true);
        this.lastMiniBounds = snapped;
        this.savedBounds = { ...this.savedBounds, miniX: snapped.x, miniY: snapped.y };
        this.opts.onSavePreferences({ stageBounds: this.savedBounds });
      } finally {
        this.snapping = false;
      }
    }, MINI_SNAP_DEBOUNCE_MS);
    this.snapTimer.unref?.();
  }

  private clearSnapTimer(): void {
    if (!this.snapTimer) return;
    clearTimeout(this.snapTimer);
    this.snapTimer = null;
  }

  private configureDisplayMedia(targetSession: Session): void {
    if (this.displayMediaConfigured) return;
    this.displayMediaConfigured = true;
    try {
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
            const exclude = this.excludedMediaSourceIds();
            const matched =
              selected && selected.kind === "desktop"
                ? matchDesktopCaptureSource(selected, sources, exclude)
                : null;
            const fallback =
              matched ?? sources.find((item) => !exclude.has(item.id) && !isInternalOverlayTitle(item.name));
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

  /**
   * Strips the opaque `Origin: null` header sent by `file://` pages on loopback WebSocket upgrades
   * so agent-browser and virtual desktop loopback streams accept connections from the isolated stage.
   */
  private configureLoopbackStreamHeaders(targetSession: Session): void {
    if (this.webRequestConfigured) return;
    this.webRequestConfigured = true;
    try {
      if (typeof targetSession.webRequest?.onBeforeSendHeaders !== "function") return;
      targetSession.webRequest.onBeforeSendHeaders(
        { urls: ["ws://127.0.0.1/*", "ws://localhost/*"] },
        (details, callback) => {
          const floatingId = this.window && !this.window.isDestroyed() ? this.window.webContents.id : -1;
          const embeddedId =
            this.embeddedView && !this.embeddedView.webContents.isDestroyed()
              ? this.embeddedView.webContents.id
              : -1;
          if (details.webContentsId !== floatingId && details.webContentsId !== embeddedId) {
            callback({ requestHeaders: details.requestHeaders });
            return;
          }
          const headers = { ...details.requestHeaders };
          for (const key of Object.keys(headers)) {
            if (key.toLowerCase() === "origin") {
              delete headers[key];
            }
          }
          const auth = this.opts.getVirtualDesktopStreamAuth?.();
          if (auth && details.url.startsWith(`ws://127.0.0.1:${auth.port}/`)) {
            headers.Authorization = `Bearer ${auth.token}`;
          }
          callback({ requestHeaders: headers });
        },
      );
    } catch {
      /* Ignore if webRequest interception is unavailable in the Electron runtime. */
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
      if (this.mode === "hidden" || this.mode === "collapsed") return;
      if (this.effectivePresentation() === "embedded" && !this.embeddedVisible) return;
      const selected = this.selectedSession();
      const hasForegroundTarget = this.foreground?.kind === "pending" || this.foreground?.kind === "active";
      if (selected?.kind !== "desktop" && !hasForegroundTarget) return;
      void this.refreshCapturePlan().then((changed) => {
        if (changed) this.pushRenderState();
      });
    }, CAPTURE_REFRESH_INTERVAL_MS);
    this.captureTimer.unref?.();
  }

  private stopCaptureLoop(): void {
    if (!this.captureTimer) return;
    clearInterval(this.captureTimer);
    this.captureTimer = null;
  }

  private refreshCapturePlan(): Promise<boolean> {
    if (this.captureRefreshInFlight) {
      return this.captureRefreshInFlight;
    }
    const pending = this.computeCapturePlan().finally(() => {
      if (this.captureRefreshInFlight === pending) {
        this.captureRefreshInFlight = null;
      }
    });
    this.captureRefreshInFlight = pending;
    return pending;
  }

  private async computeCapturePlan(): Promise<boolean> {
    const prevKey = this.capturePlan ? JSON.stringify(this.capturePlan) : "";
    const selected = this.selectedSession();
    const fgTarget =
      this.foreground && (this.foreground.kind === "pending" || this.foreground.kind === "active")
        ? {
            appName: this.foreground.appName,
            windowId: this.foreground.windowId,
            windowTitle: this.foreground.windowTitle,
          }
        : null;
    const desktopTarget =
      selected?.kind === "desktop"
        ? selected
        : fgTarget && !selected
          ? fgTarget
          : fgTarget && (fgTarget.windowId || (fgTarget.appName && fgTarget.appName.toLowerCase() !== "desktop"))
            ? fgTarget
            : null;
    if (!desktopTarget) {
      this.capturePlan = null;
      return prevKey !== "";
    }

    const screenRecordingState =
      this.platform === "darwin" ? await this.opts.getScreenRecordingState().catch(() => "prompt" as const) : "granted";

    let matchedSource = null;
    let sourceScope: CaptureSourceScope | undefined;
    if (this.platform !== "darwin" || screenRecordingState === "granted") {
      try {
        const sources = await desktopCapturer.getSources({
          types: ["window", "screen"],
          thumbnailSize: { width: 0, height: 0 },
          fetchWindowIcons: false,
        });
        const exclude = this.excludedMediaSourceIds();
        const windowMatch = matchDesktopCaptureSource(desktopTarget, sources, exclude);
        if (windowMatch) {
          matchedSource = windowMatch;
          sourceScope = "window";
        } else {
          const screenMatch = matchDesktopScreenSource(sources, exclude);
          if (screenMatch) {
            matchedSource = screenMatch;
            sourceScope = "screen";
          }
        }
      } catch {
        matchedSource = null;
      }
    }

    this.capturePlan = resolveDesktopCapturePlan({
      platform: this.platform,
      env: process.env,
      screenRecordingState,
      matchedSource,
      sourceScope,
    });
    const nextKey = this.capturePlan ? JSON.stringify(this.capturePlan) : "";
    return nextKey !== prevKey;
  }

  private excludedMediaSourceIds(): Set<string> {
    const exclude = new Set<string>();
    const ownId = this.window && !this.window.isDestroyed() ? this.window.getMediaSourceId() : "";
    if (ownId) exclude.add(ownId);
    for (const id of this.opts.extraExcludedMediaSourceIds?.() ?? []) {
      if (id) exclude.add(id);
    }
    return exclude;
  }

  private pushRenderState(): void {
    const activePresentation = this.effectivePresentation();
    if (this.window && !this.window.isDestroyed()) {
      const floatingState =
        activePresentation === "floating"
          ? this.renderState(this.mode, "floating")
          : this.renderState("hidden", "floating");
      this.window.webContents.send("podgents:stage:state", floatingState);
    }
    if (this.embeddedView && !this.embeddedView.webContents.isDestroyed()) {
      const embeddedVisible =
        activePresentation === "embedded" &&
        this.mode !== "hidden" &&
        this.mode !== "collapsed" &&
        Boolean(this.embeddedSlot?.visible && this.embeddedSlot.width >= 80 && this.embeddedSlot.height >= 80);
      const embeddedState = this.renderState(embeddedVisible ? this.mode : "hidden", "embedded");
      this.embeddedView.webContents.send("podgents:stage:state", embeddedState);
    }
  }

  private scheduleAutoHideIfIdle(): void {
    if (this.mode === "hidden" || this.mode === "expanded" || this.interacting) return;
    if (this.snapshot.hasActiveSessions) return;
    if (this.foreground?.kind === "pending" || this.foreground?.kind === "active") return;
    if (this.autoHideTimer) return;
    this.autoHideTimer = setTimeout(() => {
      this.autoHideTimer = null;
      if (
        !this.snapshot.hasActiveSessions &&
        this.foreground?.kind !== "pending" &&
        this.foreground?.kind !== "active" &&
        this.mode !== "expanded" &&
        !this.interacting
      ) {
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
