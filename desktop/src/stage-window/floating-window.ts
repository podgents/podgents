import { app, BrowserWindow, screen, type Rectangle, type Session } from "electron";
import path from "node:path";

import type { StageBoundsState } from "../lib/store";
import {
  computeCollapsedBounds,
  computeExpandedBounds,
  computeMiniBounds,
  snapMiniBoundsToEdges,
  STAGE_COLLAPSED_SIZE,
  STAGE_EXPANDED_MIN,
  STAGE_MINI_SIZE,
} from "../stage-layout";
import { STAGE_SESSION_PARTITION, type StageMode, type StageRenderState } from "./types";

const MINI_SNAP_DEBOUNCE_MS = 180;

export interface FloatingStageWindowDeps {
  platform: NodeJS.Platform;
  locale: () => string;
  getMode: () => StageMode;
  onEnsureIpc: () => void;
  onConfigureSession: (session: Session) => void;
  onSaveBounds: (bounds: StageBoundsState) => void;
  onUserClose: () => void;
  onClosed: () => void;
  onDidFinishLoad: () => void;
}

/** Manages the floating Electron BrowserWindow, its geometry transitions, and edge snapping. */
export class FloatingStageWindowHost {
  private window: BrowserWindow | null = null;
  private savedBounds: StageBoundsState;
  private lastMiniBounds: Rectangle | null = null;
  private snapTimer: ReturnType<typeof setTimeout> | null = null;
  private snapping = false;
  private disposing = false;

  constructor(
    initialBounds: StageBoundsState | undefined,
    private readonly deps: FloatingStageWindowDeps,
  ) {
    this.savedBounds = { ...(initialBounds ?? {}) };
  }

  isSender(sender: Electron.WebContents): boolean {
    return Boolean(this.window && !this.window.isDestroyed() && sender === this.window.webContents);
  }

  webContentsId(): number {
    return this.window && !this.window.isDestroyed() ? this.window.webContents.id : -1;
  }

  mediaSourceId(): string | null {
    if (!this.window || this.window.isDestroyed()) return null;
    try {
      return this.window.getMediaSourceId() || null;
    } catch {
      return null;
    }
  }

  sendState(state: StageRenderState): void {
    if (this.window && !this.window.isDestroyed()) {
      this.window.webContents.send("podgents:stage:state", state);
    }
  }

  suspend(hiddenState: StageRenderState): void {
    this.clearSnapTimer();
    if (!this.window || this.window.isDestroyed()) return;
    this.window.webContents.send("podgents:stage:state", hiddenState);
    if (this.window.isVisible()) {
      this.window.hide();
    }
  }

  applyMode(prevMode: StageMode, nextMode: Exclude<StageMode, "hidden">, activate: boolean): void {
    const window = this.ensureWindow();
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
    }

    if (activate) {
      window.show();
      window.focus();
    } else if (!window.isVisible()) {
      window.showInactive();
    }
  }

  clearSnapTimer(): void {
    if (!this.snapTimer) return;
    clearTimeout(this.snapTimer);
    this.snapTimer = null;
  }

  dispose(): void {
    this.disposing = true;
    this.clearSnapTimer();
    if (this.window && !this.window.isDestroyed()) {
      this.window.destroy();
    }
    this.window = null;
    this.disposing = false;
  }

  private ensureWindow(): BrowserWindow {
    if (this.window && !this.window.isDestroyed()) return this.window;
    this.deps.onEnsureIpc();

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
        // Resolve sibling compiled preload under dist/stage-preload.js from dist/stage-window/.
        preload: path.join(__dirname, "..", "stage-preload.js"),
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
    this.deps.onConfigureSession(window.webContents.session);

    window.on("moved", () => {
      if (this.deps.getMode() !== "mini" || window.isDestroyed() || this.snapping) return;
      const bounds = window.getBounds();
      this.lastMiniBounds = bounds;
      this.savedBounds = { ...this.savedBounds, miniX: bounds.x, miniY: bounds.y };
      this.deps.onSaveBounds(this.savedBounds);
      this.scheduleMiniEdgeSnap(window);
    });

    window.on("resized", () => {
      if (this.deps.getMode() !== "expanded" || window.isDestroyed()) return;
      const bounds = window.getBounds();
      this.savedBounds = {
        ...this.savedBounds,
        expandedWidth: bounds.width,
        expandedHeight: bounds.height,
      };
      this.deps.onSaveBounds(this.savedBounds);
    });

    window.on("close", (event) => {
      if (!this.disposing && this.window === window) {
        event.preventDefault();
        this.deps.onUserClose();
      }
    });

    window.on("closed", () => {
      if (this.window === window) {
        this.window = null;
        this.deps.onClosed();
      }
    });

    window.webContents.on("did-finish-load", () => {
      this.deps.onDidFinishLoad();
    });

    void window.loadFile(path.join(app.getAppPath(), "stage", "stage.html"), {
      query: { locale: this.deps.locale() },
    });
    this.window = window;
    return window;
  }

  private scheduleMiniEdgeSnap(window: BrowserWindow): void {
    this.clearSnapTimer();
    this.snapTimer = setTimeout(() => {
      this.snapTimer = null;
      if (this.deps.getMode() !== "mini" || window.isDestroyed()) return;
      const current = window.getBounds();
      const workArea = this.currentWorkArea(window);
      const snapped = snapMiniBoundsToEdges(current, workArea);
      if (snapped.x === current.x && snapped.y === current.y) return;
      this.snapping = true;
      try {
        window.setBounds(snapped, true);
        this.lastMiniBounds = snapped;
        this.savedBounds = { ...this.savedBounds, miniX: snapped.x, miniY: snapped.y };
        this.deps.onSaveBounds(this.savedBounds);
      } finally {
        this.snapping = false;
      }
    }, MINI_SNAP_DEBOUNCE_MS);
    this.snapTimer.unref?.();
  }

  private applyWorkspaceVisibility(window: BrowserWindow, floating: boolean): void {
    if (this.deps.platform !== "darwin" && this.deps.platform !== "linux") return;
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
}
