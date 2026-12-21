import { app, BrowserWindow, dialog, nativeTheme, type MessageBoxOptions } from "electron";
import path from "node:path";

import { bakedServerUrl } from "../baked";
import type { CloseBehaviorController } from "../close-behavior";
import { probeInstance } from "../instance";
import { saveState, type PersistedState } from "../lib/store";
import { isAllowedMainNavigation, normalizeServerUrl } from "../lib/url";
import type { DesktopMessages } from "../messages";
import { openSetupWindow } from "../setup";
import type { NotificationInput } from "../system-notifications";
import { mainWindowChromeOptions } from "../window-chrome";
import { restoreBounds, trackWindowBounds } from "../window-state";
import { isWebUrl, openExternal } from "./system-helpers";

export interface MainWindowHostDeps {
  state: PersistedState;
  closeBehavior: CloseBehaviorController;
  getMessages: () => DesktopMessages;
  onFocusRefreshPermissions: () => void;
  onMainWindowClosed: () => void;
  onRequestQuit: () => void;
}

/** Owns the primary Electron BrowserWindow, server navigation, setup dialog, and load-failure recovery. */
export class MainWindowHost {
  private window: BrowserWindow | null = null;
  private activeServerUrl: string | null = null;
  private readonly probedOrigins = new Set<string>();
  private loadFailureOpen = false;
  private openSettingsOnLoad = false;

  constructor(private readonly deps: MainWindowHostDeps) {}

  current(): BrowserWindow | null {
    return this.window;
  }

  isMainSender(sender: Electron.WebContents): boolean {
    return Boolean(this.window && !this.window.isDestroyed() && sender === this.window.webContents);
  }

  isVisibleAndFocused(): boolean {
    return Boolean(
      this.window &&
        !this.window.isDestroyed() &&
        this.window.isVisible() &&
        !this.window.isMinimized() &&
        this.window.isFocused(),
    );
  }

  /** Renderer events are best-effort; the page asks for the current state when it mounts. */
  send(channel: string, payload?: unknown): void {
    if (!this.window || this.window.isDestroyed()) return;
    if (payload === undefined) this.window.webContents.send(channel);
    else this.window.webContents.send(channel, payload);
  }

  /** Instance the window currently shows: the remembered address first, then the loaded page. */
  currentInstanceBase(): string | null {
    const known = this.resolveInitialServer();
    if (known) return known;
    if (this.window && !this.window.isDestroyed()) return normalizeServerUrl(this.window.webContents.getURL());
    return null;
  }

  resolveInitialServer(): string | null {
    for (const value of [process.env.PODGENTS_DESKTOP_SERVER_URL, bakedServerUrl(), this.deps.state.serverUrl]) {
      if (!value) continue;
      const normalized = normalizeServerUrl(value);
      if (normalized) return normalized;
    }
    return null;
  }

  /** Restores and focuses the main window, or opens it if the shell has no active window yet. */
  showOrCreate(): void {
    if (this.window && !this.window.isDestroyed()) {
      if (this.window.isMinimized()) this.window.restore();
      this.window.show();
      if (process.platform === "darwin") app.focus({ steal: true });
      this.window.focus();
      return;
    }
    const base = this.resolveInitialServer();
    if (base) this.create(base);
    else this.openServerSetup(null);
  }

  /** Menu "Settings" opens the web client's own settings instead of a native preferences window. */
  openPlatformSettings(): void {
    const window = this.window;
    if (!window || window.isDestroyed()) {
      const base = this.resolveInitialServer();
      if (!base) return;
      this.openSettingsOnLoad = true;
      this.create(base);
      return;
    }
    if (window.isMinimized()) window.restore();
    window.show();
    if (process.platform === "darwin") app.focus({ steal: true });
    window.focus();
    if (window.webContents.isLoadingMainFrame()) this.openSettingsOnLoad = true;
    else window.webContents.send("podgents:open-settings");
  }

  /** Brings the main window forward and lets the web client open the notification target. */
  activateNotification(input: NotificationInput): void {
    const window = this.window;
    if (!window || window.isDestroyed()) return;
    if (window.isMinimized()) window.restore();
    window.show();
    if (process.platform === "darwin") app.focus({ steal: true });
    window.focus();
    window.webContents.send("podgents:notifications:open", input);
  }

  /** Brings the main window forward and asks the web client to navigate to a topic. */
  openTopic(topicId: string): void {
    const window = this.window;
    if (!window || window.isDestroyed()) return;
    if (window.isMinimized()) window.restore();
    window.show();
    if (process.platform === "darwin") app.focus({ steal: true });
    window.focus();
    window.webContents.send("podgents:live-stage:open-topic", topicId);
  }

  openServerSetup(parent: BrowserWindow | null = this.window): void {
    openSetupWindow({
      initial: this.deps.state.serverUrl,
      parent,
      onConnected: (url) => {
        if (this.window) void this.loadServer(url);
        else this.create(url);
      },
      onClosed: () => {
        if (!this.window) this.deps.onRequestQuit();
      },
    });
  }

  create(base: string): void {
    if (this.window) {
      this.window.show();
      void this.loadServer(base);
      return;
    }

    const bounds = restoreBounds(this.deps.state.window);
    const window = new BrowserWindow({
      width: bounds.width,
      height: bounds.height,
      ...(bounds.x !== undefined ? { x: bounds.x } : {}),
      ...(bounds.y !== undefined ? { y: bounds.y } : {}),
      minWidth: 960,
      minHeight: 640,
      show: false,
      title: "PodGents",
      // Integrate native window controls into the web client's top bar across macOS, Windows, and Linux.
      ...mainWindowChromeOptions(process.platform, nativeTheme.shouldUseDarkColors),
      icon: path.join(app.getAppPath(), "build", "icon.png"),
      webPreferences: {
        // Resolve sibling compiled preload under dist/preload.js from dist/main/.
        preload: path.join(__dirname, "..", "preload.js"),
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        webviewTag: false,
        spellcheck: true,
      },
    });
    this.window = window;
    if (process.platform !== "darwin") {
      window.setMenuBarVisibility(false);
    }

    if (bounds.maximized) window.maximize();
    trackWindowBounds(window, (next) => saveState({ window: next }));

    window.once("ready-to-show", () => {
      if (!window.isDestroyed()) window.show();
    });
    window.on("focus", () => {
      this.deps.onFocusRefreshPermissions();
    });
    window.on("session-end", () => {
      this.deps.closeBehavior.markQuitting();
    });
    window.on("close", (event) => {
      this.deps.closeBehavior.handleMainWindowClose(event, window);
    });
    window.on("closed", () => {
      if (this.window === window) this.window = null;
      this.deps.onMainWindowClosed();
    });

    window.webContents.setWindowOpenHandler(({ url }) => {
      void openExternal(url);
      return { action: "deny" };
    });
    const guardNavigation = (event: { preventDefault: () => void }, url: string) => {
      if (isAllowedMainNavigation(url, this.activeServerUrl ?? this.currentInstanceBase())) return;
      event.preventDefault();
      void openExternal(url);
    };
    window.webContents.on("will-navigate", guardNavigation);
    window.webContents.on("will-redirect", guardNavigation);
    window.webContents.on("did-navigate", (_event, url) => this.rememberNavigatedOrigin(url));
    window.webContents.on("did-finish-load", () => {
      if (!this.openSettingsOnLoad) return;
      this.openSettingsOnLoad = false;
      window.webContents.send("podgents:open-settings");
    });
    window.webContents.on("render-process-gone", (_event, details) => {
      console.error("desktop: main renderer process gone", {
        reason: details.reason,
        exitCode: details.exitCode,
      });
    });
    window.webContents.on("did-fail-load", (_event, errorCode, errorDescription, validatedURL, isMainFrame) => {
      // -3 is ERR_ABORTED: a newer navigation or a redirect cancelled this one.
      if (!isMainFrame || errorCode === -3) return;
      void this.showLoadFailure(errorCode, errorDescription, validatedURL);
    });

    void this.loadServer(base);
  }

  private rememberServer(base: string): void {
    if (this.deps.state.serverUrl === base) return;
    saveState({ serverUrl: base });
  }

  private async loadServer(base: string): Promise<void> {
    this.activeServerUrl = base;
    this.rememberServer(base);
    if (!this.window) return;
    try {
      // Desktop skips the public marketing root and enters the sign-in / workspace flow directly.
      await this.window.loadURL(`${base}/#/login`);
    } catch (error) {
      // did-fail-load owns the user-facing error; this only keeps the rejection out of the console.
      console.error("desktop: load failed", error);
    }
  }

  /**
   * Remembers instances reached through the web client's "connect instance" flow.
   * Other navigations (OAuth providers, external pages) are ignored because they do not expose PodGents meta.
   */
  private rememberNavigatedOrigin(url: string): void {
    let parsed: URL;
    try {
      parsed = new URL(url);
    } catch {
      return;
    }
    if (!isWebUrl(url) || parsed.origin === "null") return;
    if (this.deps.state.serverUrl) {
      try {
        if (new URL(this.deps.state.serverUrl).origin === parsed.origin) return;
      } catch {
        /* Fall through and probe the new origin. */
      }
    }
    if (this.probedOrigins.has(parsed.origin)) return;
    this.probedOrigins.add(parsed.origin);

    void probeInstance(parsed.origin).then((result) => {
      if (result !== "ok" || !this.window || this.window.isDestroyed()) return;
      try {
        if (new URL(this.window.webContents.getURL()).origin !== parsed.origin) return;
      } catch {
        return;
      }
      this.rememberServer(parsed.origin);
    });
  }

  private async showLoadFailure(code: number, description: string, url: string): Promise<void> {
    if (this.loadFailureOpen) return;
    this.loadFailureOpen = true;
    const window = this.window;
    if (window && !window.isDestroyed()) window.show();
    const messages = this.deps.getMessages();

    const options: MessageBoxOptions = {
      type: "error",
      title: messages.loadFailedTitle,
      message: messages.loadFailedBody,
      detail: `${url || window?.webContents.getURL() || ""}\n${description} (${code})`,
      buttons: [messages.retry, messages.changeServer, messages.quit],
      defaultId: 0,
      cancelId: 2,
      noLink: true,
    };
    const result =
      window && !window.isDestroyed()
        ? await dialog.showMessageBox(window, options)
        : await dialog.showMessageBox(options);
    this.loadFailureOpen = false;

    if (result.response === 0) window?.reload();
    else if (result.response === 1) this.openServerSetup(this.window);
    else this.deps.onRequestQuit();
  }
}
