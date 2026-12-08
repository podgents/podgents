import { app, BrowserWindow, ipcMain, screen, type Rectangle } from "electron";
import path from "node:path";

import type { ForegroundStageState } from "./foreground-gate";
import { STAGE_SESSION_PARTITION } from "./stage-window";

/**
 * Manages full-screen click-through visual shields and floating top-center stop pills across all
 * connected displays while an agent holds an active foreground desktop lease.
 */

export const SHIELD_BACKDROP_TITLE = "PodGents Foreground Shield";
export const SHIELD_BAR_TITLE = "PodGents Foreground Shield Bar";

export const SHIELD_BAR_HEIGHT = 56;
export const SHIELD_BAR_SHADOW_PAD_X = 18;
export const SHIELD_BAR_TOP_MARGIN = 8;
export const SHIELD_BAR_MIN_WIDTH = 176;
export const SHIELD_BAR_MAX_WIDTH = 440;

export interface ShieldRenderState {
  leaseId: string;
  appName: string;
  previousApp?: string;
  locale: string;
}

export interface ShieldDisplay {
  id: number;
  bounds: Rectangle;
  workArea: Rectangle;
}

export interface ShieldWindowLike {
  readonly webContentsId: number;
  isDestroyed(): boolean;
  getMediaSourceId(): string;
  setBounds(bounds: Rectangle): void;
  setIgnoreMouseEvents(ignore: boolean): void;
  setAlwaysOnTop(flag: boolean, level?: "screen-saver", relativeLevel?: number): void;
  setVisibleOnAllWorkspaces(visible: boolean, options?: { visibleOnFullScreen?: boolean }): void;
  setContentProtection(enable: boolean): void;
  showInactive(): void;
  send(channel: string, payload: unknown): void;
  onClosed(listener: () => void): void;
  onDidFinishLoad(listener: () => void): void;
  destroy(): void;
}

export interface ShieldScreenLike {
  getAllDisplays(): ShieldDisplay[];
  on(event: "display-added" | "display-removed" | "display-metrics-changed", listener: () => void): void;
  removeListener(
    event: "display-added" | "display-removed" | "display-metrics-changed",
    listener: () => void,
  ): void;
}

export interface ForegroundShieldControllerOptions {
  platform?: NodeJS.Platform;
  locale: () => string;
  onStop: () => Promise<boolean>;
  screenApi?: ShieldScreenLike;
  createBackdropWindow?: (bounds: Rectangle) => ShieldWindowLike;
  createBarWindow?: (bounds: Rectangle, state: ShieldRenderState) => ShieldWindowLike;
  registerIpcHandlers?: boolean;
}

interface DisplayShieldPair {
  displayId: number;
  backdropBounds: Rectangle;
  barBounds: Rectangle;
  workArea: Rectangle;
  measuredWidth?: number;
  backdrop: ShieldWindowLike | null;
  bar: ShieldWindowLike;
}

/** Projects ForegroundGate state into a shield payload only during active foreground control. */
export function shieldRenderStateFromForeground(
  state: ForegroundStageState | null,
  locale: string,
): ShieldRenderState | null {
  if (!state || state.kind !== "active") return null;
  const appName = state.appName.trim() || "Desktop";
  const previousApp = state.previousApp?.trim() || undefined;
  return {
    leaseId: state.leaseId,
    appName,
    ...(previousApp ? { previousApp } : {}),
    locale,
  };
}

/** Estimates an initial outer window width for the floating stop bar before DOM measurement. */
export function estimateShieldBarWidth(appName: string, locale: string): number {
  const isZh = locale.toLowerCase().startsWith("zh");
  const label = appName.trim() || (isZh ? "桌面" : "Desktop");
  let labelPx = 0;
  for (const ch of label) {
    const code = ch.codePointAt(0) ?? 0;
    labelPx += code > 0x2e7f ? 13 : 7.8;
  }
  const cappedLabelPx = Math.min(240, Math.ceil(labelPx));
  const stopBtnPx = isZh ? 58 : 62;
  const chromePx = 13 + 8 + 8 + 10 + 1 + 10 + 5 + 2;
  const total = cappedLabelPx + stopBtnPx + chromePx + SHIELD_BAR_SHADOW_PAD_X * 2;
  return Math.max(SHIELD_BAR_MIN_WIDTH, Math.min(SHIELD_BAR_MAX_WIDTH, Math.ceil(total)));
}

/** Computes top-center floating stop bar bounds inside a display's usable work area. */
export function computeShieldBarBounds(workArea: Rectangle, requestedWidth?: number): Rectangle {
  const maxAllowed = Math.max(120, Math.floor(workArea.width) - 24);
  const cappedMax = Math.min(SHIELD_BAR_MAX_WIDTH, maxAllowed);
  const minAllowed = Math.min(SHIELD_BAR_MIN_WIDTH, cappedMax);
  const rawWidth =
    typeof requestedWidth === "number" && Number.isFinite(requestedWidth) && requestedWidth > 0
      ? Math.ceil(requestedWidth)
      : 224;
  const width = Math.max(minAllowed, Math.min(cappedMax, rawWidth));
  const height = Math.min(SHIELD_BAR_HEIGHT, Math.max(36, Math.floor(workArea.height)));
  const x = Math.round(workArea.x + (workArea.width - width) / 2);
  const topOffset = Math.min(SHIELD_BAR_TOP_MARGIN, Math.max(0, Math.floor(workArea.height) - height));
  const y = Math.round(workArea.y + topOffset);
  return { x, y, width, height };
}

export class ForegroundShieldController {
  private readonly platform: NodeJS.Platform;
  private readonly opts: ForegroundShieldControllerOptions;
  private readonly screenApi: ShieldScreenLike;
  private readonly shouldRegisterIpc: boolean;

  private readonly entries = new Map<number, DisplayShieldPair>();
  private activeState: ShieldRenderState | null = null;
  private screenListening = false;
  private ipcRegistered = false;
  private stopping = false;
  private disposed = false;

  private readonly handleDisplayChange = (): void => {
    if (this.disposed || !this.activeState) return;
    this.syncDisplays();
  };

  constructor(options: ForegroundShieldControllerOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.screenApi = options.screenApi ?? screen;
    this.shouldRegisterIpc = options.registerIpcHandlers !== false;
  }

  /** Registers IPC handlers used exclusively by the floating stop bar windows. */
  registerIpc(): void {
    if (!this.shouldRegisterIpc || this.ipcRegistered) return;
    this.ipcRegistered = true;

    ipcMain.handle("podgents:shield:get-state", (event) => {
      if (!this.findEntryByWebContentsId(event.sender.id)) return null;
      return this.activeState;
    });

    ipcMain.handle("podgents:shield:stop", (event) => {
      if (!this.findEntryByWebContentsId(event.sender.id)) return false;
      return this.handleStop();
    });

    ipcMain.handle("podgents:shield:resize", (event, pillWidth: unknown) => {
      if (typeof pillWidth !== "number" || !Number.isFinite(pillWidth) || pillWidth <= 0) return;
      this.resizeBarForSender(event.sender.id, pillWidth);
    });
  }

  /** Updates screen shields to match the latest foreground approval/lease state. */
  updateForegroundState(next: ForegroundStageState | null): void {
    if (this.disposed) return;
    const renderState = shieldRenderStateFromForeground(next, this.opts.locale());
    if (!renderState) {
      this.hide();
      return;
    }
    const labelChanged =
      !this.activeState ||
      this.activeState.appName !== renderState.appName ||
      this.activeState.locale !== renderState.locale;
    this.activeState = renderState;
    if (labelChanged) {
      for (const entry of this.entries.values()) {
        entry.measuredWidth = undefined;
      }
    }
    this.registerIpc();
    this.attachScreenListeners();
    this.syncDisplays();
  }

  /** Immediately hides and destroys all active screen shield windows. */
  hide(): void {
    this.activeState = null;
    this.detachScreenListeners();
    this.destroyAllEntries();
  }

  /** Handles a stop action from a shield bar: hides immediately before reclaiming foreground focus. */
  async handleStop(): Promise<boolean> {
    if (this.stopping) return false;
    this.stopping = true;
    this.hide();
    try {
      return await this.opts.onStop();
    } catch {
      return false;
    } finally {
      this.stopping = false;
    }
  }

  /** Resizes the floating stop bar belonging to the given sender to hug its rendered pill width. */
  resizeBarForSender(webContentsId: number, pillWidth: number): void {
    if (!this.activeState || !Number.isFinite(pillWidth) || pillWidth <= 0) return;
    const entry = this.findEntryByWebContentsId(webContentsId);
    if (!entry || entry.bar.isDestroyed()) return;
    const outerWidth = Math.ceil(pillWidth) + SHIELD_BAR_SHADOW_PAD_X * 2;
    entry.measuredWidth = outerWidth;
    const nextBounds = computeShieldBarBounds(entry.workArea, outerWidth);
    if (!rectanglesEqual(entry.barBounds, nextBounds)) {
      entry.barBounds = nextBounds;
      entry.bar.setBounds(nextBounds);
    }
  }

  /** Returns live Electron media source IDs for all shield windows so capture probes skip them. */
  mediaSourceIds(): string[] {
    const ids: string[] = [];
    for (const entry of this.entries.values()) {
      for (const win of [entry.backdrop, entry.bar]) {
        if (!win || win.isDestroyed()) continue;
        try {
          const id = win.getMediaSourceId();
          if (id) ids.push(id);
        } catch {
          /* Ignore handles from windows that are tearing down. */
        }
      }
    }
    return ids;
  }

  /** Reports whether any foreground shield is currently active. */
  isActive(): boolean {
    return this.activeState !== null && this.entries.size > 0;
  }

  /** Tears down all windows, display listeners, and IPC handlers during app shutdown. */
  dispose(): void {
    this.disposed = true;
    this.hide();
    if (this.shouldRegisterIpc && this.ipcRegistered) {
      this.ipcRegistered = false;
      ipcMain.removeHandler("podgents:shield:get-state");
      ipcMain.removeHandler("podgents:shield:stop");
      ipcMain.removeHandler("podgents:shield:resize");
    }
  }

  private findEntryByWebContentsId(webContentsId: number): DisplayShieldPair | null {
    for (const entry of this.entries.values()) {
      if (!entry.bar.isDestroyed() && entry.bar.webContentsId === webContentsId) {
        return entry;
      }
    }
    return null;
  }

  private attachScreenListeners(): void {
    if (this.screenListening) return;
    this.screenListening = true;
    this.screenApi.on("display-added", this.handleDisplayChange);
    this.screenApi.on("display-removed", this.handleDisplayChange);
    this.screenApi.on("display-metrics-changed", this.handleDisplayChange);
  }

  private detachScreenListeners(): void {
    if (!this.screenListening) return;
    this.screenListening = false;
    this.screenApi.removeListener("display-added", this.handleDisplayChange);
    this.screenApi.removeListener("display-removed", this.handleDisplayChange);
    this.screenApi.removeListener("display-metrics-changed", this.handleDisplayChange);
  }

  private syncDisplays(): void {
    const state = this.activeState;
    if (!state) return;
    const displays = this.screenApi.getAllDisplays();
    const activeIds = new Set(displays.map((d) => d.id));

    for (const [displayId, entry] of this.entries) {
      if (!activeIds.has(displayId)) {
        this.destroyPair(entry);
        this.entries.delete(displayId);
      }
    }

    const estimatedWidth = estimateShieldBarWidth(state.appName, state.locale);
    for (const display of displays) {
      const existing = this.entries.get(display.id);
      if (existing && !existing.bar.isDestroyed() && (!existing.backdrop || !existing.backdrop.isDestroyed())) {
        existing.workArea = { ...display.workArea };
        if (existing.backdrop && !rectanglesEqual(existing.backdropBounds, display.bounds)) {
          existing.backdropBounds = { ...display.bounds };
          existing.backdrop.setBounds(display.bounds);
        }
        const nextBarBounds = computeShieldBarBounds(display.workArea, existing.measuredWidth ?? estimatedWidth);
        if (!rectanglesEqual(existing.barBounds, nextBarBounds)) {
          existing.barBounds = nextBarBounds;
          existing.bar.setBounds(nextBarBounds);
        }
        existing.bar.send("podgents:shield:state", state);
        continue;
      }

      if (existing) {
        this.destroyPair(existing);
        this.entries.delete(display.id);
      }

      const backdropBounds = { ...display.bounds };
      const barBounds = computeShieldBarBounds(display.workArea, estimatedWidth);
      const backdrop = this.spawnBackdrop(backdropBounds);
      let bar: ShieldWindowLike;
      try {
        bar = this.spawnBar(barBounds, state);
      } catch (error) {
        if (backdrop && !backdrop.isDestroyed()) backdrop.destroy();
        throw error;
      }

      const pair: DisplayShieldPair = {
        displayId: display.id,
        backdropBounds,
        barBounds,
        workArea: { ...display.workArea },
        backdrop,
        bar,
      };
      this.entries.set(display.id, pair);

      backdrop?.onClosed(() => {
        if (pair.backdrop === backdrop) pair.backdrop = null;
      });
      bar.onClosed(() => {
        if (this.entries.get(display.id) === pair) {
          this.entries.delete(display.id);
          if (pair.backdrop && !pair.backdrop.isDestroyed()) {
            pair.backdrop.destroy();
          }
          pair.backdrop = null;
        }
      });
      bar.onDidFinishLoad(() => {
        if (this.activeState && !bar.isDestroyed()) {
          bar.send("podgents:shield:state", this.activeState);
        }
      });

      backdrop?.showInactive();
      bar.showInactive();
    }
  }

  private spawnBackdrop(bounds: Rectangle): ShieldWindowLike | null {
    const win = this.opts.createBackdropWindow
      ? this.opts.createBackdropWindow(bounds)
      : this.createElectronBackdrop(bounds);
    try {
      // Never show a full-screen overlay unless click-through is confirmed active so agent input passes through.
      win.setIgnoreMouseEvents(true);
    } catch {
      if (!win.isDestroyed()) win.destroy();
      return null;
    }
    this.configureFloatingOverlay(win, 1);
    return win;
  }

  private spawnBar(bounds: Rectangle, state: ShieldRenderState): ShieldWindowLike {
    const win = this.opts.createBarWindow
      ? this.opts.createBarWindow(bounds, state)
      : this.createElectronBar(bounds, state);
    this.configureFloatingOverlay(win, 2);
    return win;
  }

  private configureFloatingOverlay(win: ShieldWindowLike, relativeLevel: number): void {
    try {
      win.setAlwaysOnTop(true, "screen-saver", relativeLevel);
    } catch {
      try {
        win.setAlwaysOnTop(true);
      } catch {
        /* Ignore on window managers without always-on-top support. */
      }
    }
    if (this.platform === "darwin" || this.platform === "linux") {
      try {
        win.setVisibleOnAllWorkspaces(true, { visibleOnFullScreen: true });
      } catch {
        /* Ignore on window managers that do not expose workspace pinning. */
      }
    }
    if (this.platform === "darwin" || this.platform === "win32") {
      try {
        // Keep the tint and stop pill out of OS screen captures and agent-desktop screenshots.
        win.setContentProtection(true);
      } catch {
        /* Best-effort; title and mediaSourceId exclusions still filter window capture lists. */
      }
    }
  }

  private createElectronBackdrop(bounds: Rectangle): ShieldWindowLike {
    const window = new BrowserWindow({
      x: bounds.x,
      y: bounds.y,
      width: bounds.width,
      height: bounds.height,
      show: false,
      frame: false,
      transparent: true,
      backgroundColor: "#00000000",
      focusable: false,
      resizable: false,
      movable: false,
      minimizable: false,
      maximizable: false,
      fullscreenable: false,
      skipTaskbar: true,
      alwaysOnTop: true,
      hasShadow: false,
      roundedCorners: false,
      enableLargerThanScreen: this.platform === "darwin",
      ...(this.platform === "darwin" ? { type: "panel" } : {}),
      title: SHIELD_BACKDROP_TITLE,
      webPreferences: {
        partition: STAGE_SESSION_PARTITION,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        spellcheck: false,
      },
    });
    window.removeMenu();
    window.setMenuBarVisibility(false);
    void window.loadFile(path.join(app.getAppPath(), "stage", "shield.html"));
    return wrapBrowserWindow(window);
  }

  private createElectronBar(bounds: Rectangle, state: ShieldRenderState): ShieldWindowLike {
    const window = new BrowserWindow({
      x: bounds.x,
      y: bounds.y,
      width: bounds.width,
      height: bounds.height,
      show: false,
      frame: false,
      transparent: true,
      backgroundColor: "#00000000",
      focusable: false,
      acceptFirstMouse: this.platform === "darwin",
      resizable: false,
      movable: false,
      minimizable: false,
      maximizable: false,
      fullscreenable: false,
      skipTaskbar: true,
      alwaysOnTop: true,
      hasShadow: false,
      roundedCorners: false,
      ...(this.platform === "darwin" ? { type: "panel" } : {}),
      title: SHIELD_BAR_TITLE,
      webPreferences: {
        preload: path.join(__dirname, "shield-preload.js"),
        partition: STAGE_SESSION_PARTITION,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        spellcheck: false,
      },
    });
    window.removeMenu();
    window.setMenuBarVisibility(false);
    void window.loadFile(path.join(app.getAppPath(), "stage", "shield-bar.html"), {
      query: {
        app: state.appName,
        ...(state.previousApp ? { prev: state.previousApp } : {}),
        locale: state.locale,
      },
    });
    return wrapBrowserWindow(window);
  }

  private destroyAllEntries(): void {
    const pairs = Array.from(this.entries.values());
    this.entries.clear();
    for (const pair of pairs) {
      this.destroyPair(pair);
    }
  }

  private destroyPair(pair: DisplayShieldPair): void {
    if (pair.bar && !pair.bar.isDestroyed()) {
      pair.bar.destroy();
    }
    if (pair.backdrop && !pair.backdrop.isDestroyed()) {
      pair.backdrop.destroy();
    }
    pair.backdrop = null;
  }
}

function wrapBrowserWindow(window: BrowserWindow): ShieldWindowLike {
  return {
    get webContentsId() {
      return window.isDestroyed() ? -1 : window.webContents.id;
    },
    isDestroyed: () => window.isDestroyed(),
    getMediaSourceId: () => window.getMediaSourceId(),
    setBounds: (bounds) => window.setBounds(bounds),
    setIgnoreMouseEvents: (ignore) => window.setIgnoreMouseEvents(ignore),
    setAlwaysOnTop: (flag, level, relativeLevel) => window.setAlwaysOnTop(flag, level, relativeLevel),
    setVisibleOnAllWorkspaces: (visible, options) => window.setVisibleOnAllWorkspaces(visible, options),
    setContentProtection: (enable) => window.setContentProtection(enable),
    showInactive: () => window.showInactive(),
    send: (channel, payload) => {
      if (!window.isDestroyed()) window.webContents.send(channel, payload);
    },
    onClosed: (listener) => {
      window.on("closed", listener);
    },
    onDidFinishLoad: (listener) => {
      window.webContents.on("did-finish-load", listener);
    },
    destroy: () => window.destroy(),
  };
}

function rectanglesEqual(a: Rectangle, b: Rectangle): boolean {
  return a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;
}
