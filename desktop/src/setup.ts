import { app, BrowserWindow, ipcMain, nativeTheme } from "electron";
import path from "node:path";

import { probeInstance, type ProbeResult } from "./instance";
import { normalizeServerUrl } from "./lib/url";
import {
  applyWindowChrome,
  resolveTitleBarOverlay,
  setupWindowChromeOptions,
  windowBackgroundColor,
} from "./window-chrome";

export interface SetupConnectResult {
  ok: boolean;
  error?: "invalid" | Extract<ProbeResult, "not_podgents" | "unreachable">;
}

interface SetupSession {
  window: BrowserWindow;
  onConnected: (url: string) => void;
  onClosed: () => void;
  connected: boolean;
}

let session: SetupSession | null = null;
let ipcRegistered = false;

function registerSetupIpc(): void {
  if (ipcRegistered) return;
  ipcRegistered = true;

  ipcMain.handle("podgents:setup:connect", async (event, input: unknown): Promise<SetupConnectResult> => {
    const current = session;
    if (!current || event.sender !== current.window.webContents) return { ok: false, error: "invalid" };
    const url = typeof input === "string" ? normalizeServerUrl(input) : null;
    if (!url) return { ok: false, error: "invalid" };

    const result = await probeInstance(url);
    if (result !== "ok") return { ok: false, error: result };
    // The window may have been closed while the probe was in flight.
    if (session !== current || current.window.isDestroyed()) return { ok: false, error: "unreachable" };

    current.connected = true;
    current.window.close();
    current.onConnected(url);
    return { ok: true };
  });

  ipcMain.handle("podgents:setup:close", () => {
    session?.window.close();
  });
}

/**
 * First-launch / change-instance window. It only collects an address and proves it is a PodGents
 * instance; all product UI stays in the web client loaded after connecting.
 */
export function openSetupWindow(options: {
  initial?: string;
  parent?: BrowserWindow | null;
  onConnected: (url: string) => void;
  onClosed: () => void;
}): BrowserWindow {
  if (session) {
    session.window.show();
    session.window.focus();
    return session.window;
  }
  registerSetupIpc();

  const window = new BrowserWindow({
    width: 480,
    height: 560,
    show: false,
    resizable: false,
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    title: "PodGents",
    ...setupWindowChromeOptions(process.platform, nativeTheme.shouldUseDarkColors),
    parent: options.parent ?? undefined,
    modal: Boolean(options.parent),
    webPreferences: {
      preload: path.join(__dirname, "setup-preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      spellcheck: false,
    },
  });
  window.removeMenu();
  window.setMenuBarVisibility(false);

  const current: SetupSession = {
    window,
    onConnected: options.onConnected,
    onClosed: options.onClosed,
    connected: false,
  };
  session = current;

  const syncTheme = () => {
    const dark = nativeTheme.shouldUseDarkColors;
    const overlay = resolveTitleBarOverlay({ dark, surface: "canvas" });
    applyWindowChrome(
      window,
      { ...overlay, backgroundColor: windowBackgroundColor(dark) },
      process.platform,
    );
  };
  nativeTheme.on("updated", syncTheme);

  void window.loadFile(path.join(app.getAppPath(), "setup", "setup.html"), {
    query: options.initial ? { initial: options.initial } : {},
  });
  window.once("ready-to-show", () => window.show());
  window.on("closed", () => {
    nativeTheme.removeListener("updated", syncTheme);
    if (session === current) session = null;
    if (!current.connected) current.onClosed();
  });
  return window;
}
