import { supportsAgentCursor } from "../agent-cursor";
import type { ForegroundStageState } from "../foreground-gate";
import type { StagePresentation } from "../lib/store";
import type { StageSession, StageSnapshot } from "../stage-watcher";
import { StageCaptureCoordinator } from "./capture";
import { FloatingStageWindowHost } from "./floating-window";
import { registerStageIpcHandlers } from "./ipc";
import {
  buildDesktopLiveStageStatus,
  decideForegroundStageAction,
  resolveSelectedSessionId,
} from "./status";
import type {
  DesktopLiveStageStatus,
  StageMode,
  StageRenderState,
  StageWindowControllerOptions,
} from "./types";

const AUTO_HIDE_DELAY_MS = 25_000;

/**
 * Manages the floating OS live stage window and exposes session/foreground state to the main shell.
 * In embedded presentation, each Agent/Topic sidebar hosts its own stage inline and this controller
 * never opens a global dock or floating window.
 */
export class StageWindowController {
  private readonly platform: NodeJS.Platform;
  private readonly opts: StageWindowControllerOptions;
  private readonly windowHost: FloatingStageWindowHost;
  private readonly capture: StageCaptureCoordinator;

  private enabled: boolean;
  private presentation: StagePresentation;
  private desktopCursorOverlay: boolean;
  private foregroundApprovalRequired: boolean;
  private mode: StageMode = "hidden";
  private snapshot: StageSnapshot = { sessions: [], hasActiveSessions: false, lastActivityAt: 0 };
  private selectedSessionId: string | null = null;
  private foreground: ForegroundStageState | null = null;
  private openedForForeground = false;
  private interacting = false;
  private dismissedAt = 0;
  private autoHideTimer: ReturnType<typeof setTimeout> | null = null;
  private ipcRegistered = false;

  constructor(options: StageWindowControllerOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.enabled = options.initialEnabled;
    this.presentation = options.initialPresentation === "floating" ? "floating" : "embedded";
    this.desktopCursorOverlay = options.initialDesktopCursorOverlay;
    this.foregroundApprovalRequired = options.initialForegroundApprovalRequired !== false;

    this.capture = new StageCaptureCoordinator({
      platform: this.platform,
      opts: this.opts,
      selectedSession: () => this.selectedSession(),
      getForeground: () => this.foreground,
      getOwnMediaSourceId: () => this.windowHost.mediaSourceId() ?? "",
      getFloatingWebContentsId: () => this.windowHost.webContentsId(),
      shouldPollCapture: () =>
        this.mode !== "hidden" && this.mode !== "collapsed" && this.effectivePresentation() === "floating",
      onCapturePlanChanged: () => this.pushRenderState(),
    });

    this.windowHost = new FloatingStageWindowHost(options.initialBounds, {
      platform: this.platform,
      locale: options.locale,
      getMode: () => this.mode,
      onEnsureIpc: () => this.registerIpc(),
      onConfigureSession: (session) => {
        this.capture.configureDisplayMedia(session);
        this.capture.configureLoopbackStreamHeaders(session);
      },
      onSaveBounds: (stageBounds) => this.opts.onSavePreferences({ stageBounds }),
      onUserClose: () => {
        if (this.foreground?.kind === "pending") {
          this.opts.onDenyForeground?.(this.foreground.id);
        }
        this.hide(true);
      },
      onClosed: () => {
        if (this.effectivePresentation() === "floating") {
          this.mode = "hidden";
        }
      },
      onDidFinishLoad: () => this.pushRenderState(),
    });
  }

  /** Registers stage-local IPC handlers once for the app lifetime. */
  registerIpc(): void {
    if (this.ipcRegistered) return;
    this.ipcRegistered = true;
    registerStageIpcHandlers({
      isStageSender: (sender) => this.windowHost.isSender(sender),
      renderStateForSender: () => {
        const floatingActive = this.effectivePresentation() === "floating" && this.mode !== "hidden";
        return this.renderState(floatingActive ? this.mode : "hidden", "floating");
      },
      refreshCapturePlan: () => this.capture.refreshPlan(),
      getCapturePlan: () => this.capture.currentPlan(),
      pushRenderState: () => this.pushRenderState(),
      applyMode: (mode, activate) => this.applyMode(mode, activate),
      hide: (userInitiated) => {
        this.hide(userInitiated);
      },
      setPresentation: (presentation, userInitiated) => {
        this.setPresentation(presentation, userInitiated);
      },
      selectSessionIfPresent: async (sessionId) => {
        if (this.snapshot.sessions.some((item) => item.id === sessionId)) {
          this.selectedSessionId = sessionId;
          await this.capture.refreshPlan();
          this.pushRenderState();
          this.opts.onStatusChange(this.status());
        }
      },
      getForeground: () => this.foreground,
      setInteracting: (active) => {
        this.interacting = active;
        this.opts.onForegroundPromptHover?.(this.interacting);
        if (this.interacting) this.clearAutoHide();
        else this.scheduleAutoHideIfIdle();
        return this.interacting;
      },
      selectedSession: () => this.selectedSession(),
      opts: this.opts,
    });
  }

  /** Returns the public status snapshot exposed to the main window shell and settings UI. */
  status(): DesktopLiveStageStatus {
    return buildDesktopLiveStageStatus({
      enabled: this.enabled,
      mode: this.mode,
      presentation: this.presentation,
      platform: this.platform,
      snapshot: this.snapshot,
      selectedSession: this.selectedSession(),
      foreground: this.foreground,
      desktopCursorOverlay: this.desktopCursorOverlay,
      foregroundApprovalRequired: this.foregroundApprovalRequired,
    });
  }

  /** Returns the Electron media source ID of the floating stage window when instantiated. */
  mediaSourceId(): string | null {
    return this.windowHost.mediaSourceId();
  }

  /** Switches between embedded (sidebar-owned) and floating (independent OS window) presentation. */
  setPresentation(nextPresentation: StagePresentation, userInitiated = false): DesktopLiveStageStatus {
    const normalized: StagePresentation = nextPresentation === "floating" ? "floating" : "embedded";
    if (this.presentation === normalized) {
      return this.status();
    }

    this.presentation = normalized;
    this.opts.onSavePreferences({ liveStagePresentation: normalized });

    if (normalized === "floating") {
      if (this.mode !== "hidden" || (userInitiated && this.enabled && this.snapshot.hasActiveSessions)) {
        const targetMode: Exclude<StageMode, "hidden"> = this.mode === "expanded" ? "expanded" : "mini";
        this.applyMode(targetMode, userInitiated);
        return this.status();
      }
    } else {
      this.clearAutoHide();
      this.capture.stopLoop();
      this.openedForForeground = false;
      this.interacting = false;
      this.mode = "hidden";
      this.windowHost.suspend(this.renderState("hidden", "floating"));
      if (userInitiated) {
        const host = this.opts.getHostWindow?.() ?? null;
        if (host && !host.isDestroyed()) {
          if (host.isMinimized()) host.restore();
          host.show();
          host.focus();
        }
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
      await this.capture.refreshPlan();
      this.pushRenderState();
    }
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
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

  /** Applies the latest foreground approval/lease state; floating mode opens on demand while embedded mode stays non-intrusive. */
  updateForegroundState(next: ForegroundStageState | null): void {
    this.foreground = next;
    const decision = decideForegroundStageAction({
      next,
      presentation: this.presentation,
      mode: this.mode,
      enabled: this.enabled,
      openedForForeground: this.openedForForeground,
      hasActiveSessions: this.snapshot.hasActiveSessions,
      interacting: this.interacting,
    });
    if (decision.clearAutoHide) this.clearAutoHide();
    this.openedForForeground = decision.nextOpenedForForeground;

    if (decision.action.kind === "hide") {
      this.hide(false);
      return;
    }
    if (decision.action.kind === "open_mini") {
      this.applyMode("mini", false);
    } else if (decision.action.kind === "refresh_render") {
      void this.capture.refreshPlan().then(() => this.pushRenderState());
      if (decision.action.scheduleAutoHide) this.scheduleAutoHideIfIdle();
    } else if (decision.action.kind === "push_render") {
      this.pushRenderState();
    }
    this.opts.onStatusChange(this.status());
  }

  /** Enables or disables automatic stage display when agents automate the computer. */
  setEnabled(enabled: boolean): DesktopLiveStageStatus {
    this.enabled = enabled === true;
    this.opts.onSavePreferences({ liveStageEnabled: this.enabled });
    if (!this.enabled && this.mode !== "hidden") {
      this.hide(false);
    } else if (
      this.enabled &&
      this.presentation === "floating" &&
      this.snapshot.hasActiveSessions &&
      this.mode === "hidden"
    ) {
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

  /** Opens or switches the floating stage window. Ignored in embedded presentation where sidebars own the stage. */
  open(targetMode: "mini" | "expanded" = "mini", sessionId?: string): DesktopLiveStageStatus {
    if (this.effectivePresentation() !== "floating") {
      return this.status();
    }
    this.dismissedAt = 0;
    this.openedForForeground = false;
    this.clearAutoHide();
    if (sessionId && this.snapshot.sessions.some((item) => item.id === sessionId)) {
      this.selectedSessionId = sessionId;
    }
    this.applyMode(targetMode, true);
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Toggles floating stage visibility from the native menu shortcut or topbar trigger. */
  toggle(): DesktopLiveStageStatus {
    if (this.effectivePresentation() !== "floating") {
      return this.status();
    }
    if (this.mode === "hidden" || this.mode === "collapsed") return this.open("mini");
    this.hide(true);
    return this.status();
  }

  /** Hides the live stage without stopping any running agent automation. */
  hide(userInitiated = false): DesktopLiveStageStatus {
    this.clearAutoHide();
    this.capture.stopLoop();
    this.openedForForeground = false;
    this.interacting = false;
    this.opts.onForegroundPromptHover?.(false);
    if (userInitiated) {
      this.dismissedAt = Math.max(Date.now(), this.snapshot.lastActivityAt);
    }
    this.mode = "hidden";
    this.windowHost.suspend(this.renderState("hidden", "floating"));
    const next = this.status();
    this.opts.onStatusChange(next);
    return next;
  }

  /** Applies a fresh StageWatcher snapshot and updates stage visibility automatically. */
  updateSnapshot(next: StageSnapshot): void {
    const hadSessions = this.snapshot.hasActiveSessions;
    this.snapshot = next;
    this.selectedSessionId = resolveSelectedSessionId(this.selectedSessionId, next);

    if (next.hasActiveSessions) {
      this.clearAutoHide();
      const hasFreshActivity = next.lastActivityAt > this.dismissedAt;
      if (this.enabled && this.presentation === "floating" && this.mode === "hidden" && hasFreshActivity) {
        this.applyMode("mini", false);
      }
    } else if (hadSessions || this.mode !== "hidden") {
      this.scheduleAutoHideIfIdle();
    }

    if (this.mode !== "hidden") {
      void this.capture.refreshPlan().then(() => this.pushRenderState());
    }
    this.opts.onStatusChange(this.status());
  }

  /** Destroys the floating stage window cleanly when the application quits. */
  dispose(): void {
    this.clearAutoHide();
    this.capture.stopLoop();
    this.windowHost.dispose();
    this.mode = "hidden";
  }

  private effectivePresentation(): StagePresentation {
    return this.presentation === "floating" ? "floating" : "embedded";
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
      capturePlan: this.capture.currentPlan(),
      foreground: this.foreground,
    };
  }

  private applyMode(nextMode: Exclude<StageMode, "hidden">, activate: boolean): void {
    if (this.effectivePresentation() !== "floating") {
      this.mode = "hidden";
      this.windowHost.suspend(this.renderState("hidden", "floating"));
      this.capture.stopLoop();
      this.opts.onStatusChange(this.status());
      return;
    }

    const prevMode = this.mode;
    this.mode = nextMode;
    this.windowHost.applyMode(prevMode, nextMode, activate);
    if (nextMode === "expanded") {
      this.clearAutoHide();
    }

    this.capture.startLoop();
    void this.capture.refreshPlan().then(() => this.pushRenderState());
    this.opts.onStatusChange(this.status());
  }

  private pushRenderState(): void {
    const activePresentation = this.effectivePresentation();
    const floatingState =
      activePresentation === "floating"
        ? this.renderState(this.mode, "floating")
        : this.renderState("hidden", "floating");
    this.windowHost.sendState(floatingState);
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
