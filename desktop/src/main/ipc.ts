import { app, ipcMain } from "electron";

import type { CloseBehaviorController } from "../close-behavior";
import { saveState, type PersistedState } from "../lib/store";
import { normalizeServerUrl } from "../lib/url";
import type { LocalRuntimeSettings } from "../local-runtime";
import {
  DOCKER_DESKTOP_DOWNLOAD_URL,
  VIRTUAL_DESKTOP_SESSION_ID,
  type VirtualDesktopConfigPatch,
} from "../virtual-desktop";
import { applyWindowChrome, parseWindowChromeUpdate } from "../window-chrome";
import type { MainWindowHost } from "./main-window";
import type { DesktopServices } from "./services";
import { isPermissionId, openExternal } from "./system-helpers";

export interface MainIpcDeps {
  state: PersistedState;
  closeBehavior: CloseBehaviorController;
  windowHost: MainWindowHost;
  services: DesktopServices;
}

/** Registers all IPC channels exposed to the main desktop renderer window. */
export function registerMainIpcHandlers(deps: MainIpcDeps): void {
  const { state, closeBehavior, windowHost, services } = deps;
  const isMain = (sender: Electron.WebContents) => windowHost.isMainSender(sender);

  ipcMain.on("podgents:info", (event) => {
    event.returnValue = { version: app.getVersion(), platform: process.platform };
  });
  ipcMain.on("podgents:window:chrome", (event, input: unknown) => {
    const win = windowHost.current();
    if (!win || win.isDestroyed() || event.sender !== win.webContents) return;
    const update = parseWindowChromeUpdate(input);
    if (!update) return;
    applyWindowChrome(win, update, process.platform);
  });

  ipcMain.handle("podgents:update:state", (event) => {
    if (!isMain(event.sender)) return null;
    return services.updater.state();
  });
  ipcMain.handle("podgents:update:check", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.updater.check(true);
  });
  ipcMain.handle("podgents:update:download", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.updater.download();
  });
  ipcMain.handle("podgents:update:install", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.updater.install();
  });
  ipcMain.handle("podgents:update:apply", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.updater.apply();
  });
  ipcMain.handle("podgents:update:cancel", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.updater.cancel();
  });
  ipcMain.handle("podgents:update:auto:get", (event) => {
    if (!isMain(event.sender)) return false;
    return state.autoUpdate !== false;
  });
  ipcMain.handle("podgents:update:auto:set", (event, enabled: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const value = enabled === true;
    saveState({ autoUpdate: value });
    services.updater.applyAutoUpdate();
    return value;
  });

  ipcMain.handle("podgents:window:close-to-background:get", () => closeBehavior.isCloseToBackground());
  ipcMain.handle("podgents:window:close-to-background:set", (event, enabled: unknown) => {
    if (!isMain(event.sender)) return closeBehavior.isCloseToBackground();
    return closeBehavior.setCloseToBackground(enabled === true);
  });

  ipcMain.handle("podgents:notifications:show", (event, input: unknown) => {
    if (!isMain(event.sender)) return false;
    return services.systemNotifications.show(input);
  });
  ipcMain.handle("podgents:notifications:test", (event, input: unknown) => {
    if (!isMain(event.sender)) return { ok: false, error: "unauthorized" };
    return services.testDesktopNotification(input);
  });

  ipcMain.handle("podgents:permissions:status", (event) => {
    if (!isMain(event.sender)) return null;
    return services.permissionsService.snapshot();
  });
  ipcMain.handle("podgents:permissions:request", async (event, id: unknown) => {
    if (!isMain(event.sender) || !isPermissionId(id)) return null;
    const result = await services.permissionsService.request(id);
    windowHost.send("podgents:permissions:status", result.snapshot);
    return result;
  });
  ipcMain.handle("podgents:permissions:open-settings", (event, id: unknown) => {
    if (!isMain(event.sender) || !isPermissionId(id)) return false;
    return services.permissionsService.openSettings(id);
  });
  ipcMain.handle("podgents:permissions:complete-onboarding", async (event) => {
    if (!isMain(event.sender)) return null;
    const snapshot = await services.permissionsService.completeOnboarding();
    windowHost.send("podgents:permissions:status", snapshot);
    return snapshot;
  });

  ipcMain.handle("podgents:live-stage:status", (event) => {
    if (!isMain(event.sender)) return null;
    return services.stageWindow.status();
  });
  ipcMain.handle("podgents:live-stage:set-enabled", (event, enabled: unknown) => {
    if (!isMain(event.sender)) return null;
    return services.stageWindow.setEnabled(enabled === true);
  });
  ipcMain.handle("podgents:live-stage:set-presentation", (event, presentation: unknown) => {
    if (!isMain(event.sender)) return null;
    const next = presentation === "floating" ? "floating" : "embedded";
    return services.stageWindow.setPresentation(next, true);
  });
  ipcMain.handle("podgents:live-stage:select-session", (event, sessionId: unknown) => {
    if (!isMain(event.sender) || typeof sessionId !== "string") return null;
    return services.stageWindow.selectSession(sessionId);
  });
  ipcMain.handle("podgents:live-stage:set-cursor-overlay", (event, enabled: unknown) => {
    if (!isMain(event.sender)) return null;
    return services.stageWindow.setDesktopCursorOverlay(enabled === true);
  });
  ipcMain.handle("podgents:live-stage:set-foreground-approval", (event, required: unknown) => {
    if (!isMain(event.sender)) return null;
    return services.stageWindow.setForegroundApprovalRequired(required === true);
  });
  ipcMain.handle("podgents:live-stage:open", (event, mode: unknown, sessionId?: unknown) => {
    if (!isMain(event.sender)) return null;
    const targetSession = typeof sessionId === "string" && sessionId.trim() ? sessionId.trim() : undefined;
    return services.stageWindow.open(mode === "expanded" ? "expanded" : "mini", targetSession);
  });
  ipcMain.handle("podgents:live-stage:hide", (event) => {
    if (!isMain(event.sender)) return null;
    return services.stageWindow.hide(true);
  });
  ipcMain.handle("podgents:live-stage:approve-foreground", async (event, id: unknown) => {
    if (!isMain(event.sender)) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return services.foregroundGate.approve(requestId);
  });
  ipcMain.handle("podgents:live-stage:deny-foreground", (event, id: unknown) => {
    if (!isMain(event.sender)) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return services.foregroundGate.deny(requestId);
  });
  ipcMain.handle("podgents:live-stage:reclaim-foreground", async (event) => {
    if (!isMain(event.sender)) return false;
    services.foregroundShield.hide();
    return services.foregroundGate.reclaim();
  });

  ipcMain.handle("podgents:vdesktop:status", (event) => {
    if (!isMain(event.sender)) return null;
    return services.virtualDesktop.status();
  });
  ipcMain.handle("podgents:vdesktop:config", (event, patch: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    if (!patch || typeof patch !== "object") throw new Error("Invalid virtual desktop config");
    return services.virtualDesktop.updateConfig(patch as VirtualDesktopConfigPatch);
  });
  ipcMain.handle("podgents:vdesktop:setup", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.virtualDesktop.setup();
  });
  ipcMain.handle("podgents:vdesktop:open-docker-download", async (event) => {
    if (!isMain(event.sender)) return false;
    await openExternal(DOCKER_DESKTOP_DOWNLOAD_URL);
    return true;
  });
  ipcMain.handle("podgents:vdesktop:prepare", (event, opts: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return services.virtualDesktop.prepare(pull ? { pull: true } : undefined);
  });
  ipcMain.handle("podgents:vdesktop:start", (event, opts: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return services.virtualDesktop.start(pull ? { pull: true } : undefined);
  });
  ipcMain.handle("podgents:vdesktop:stop", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.virtualDesktop.stop();
  });
  ipcMain.handle("podgents:vdesktop:restart", (event, opts: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return services.virtualDesktop.restart(pull ? { pull: true } : undefined);
  });
  ipcMain.handle("podgents:vdesktop:reset", (event) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    return services.virtualDesktop.reset();
  });
  ipcMain.handle("podgents:vdesktop:cancel-prepare", (event) => {
    if (!isMain(event.sender)) return false;
    return services.virtualDesktop.cancelPrepare();
  });
  ipcMain.handle("podgents:vdesktop:open-stage", (event, mode: unknown) => {
    if (!isMain(event.sender)) return null;
    services.stageWatcher.refresh();
    return services.stageWindow.open(mode === "expanded" ? "expanded" : "mini", VIRTUAL_DESKTOP_SESSION_ID);
  });

  ipcMain.handle("podgents:local-runtime:status", (event) => {
    if (!isMain(event.sender)) return null;
    return services.localRuntime.statusWithDeviceId();
  });
  ipcMain.handle("podgents:local-runtime:settings:get", (event) => {
    if (!isMain(event.sender)) return null;
    return services.localRuntime.settings();
  });
  ipcMain.handle("podgents:local-runtime:settings:set", (event, input: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    if (!input || typeof input !== "object") throw new Error("Invalid local runtime settings");
    return services.localRuntime.saveSettings(input as Partial<LocalRuntimeSettings>);
  });
  ipcMain.handle("podgents:local-runtime:enable", async (event, input: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const request = input as
      | { serverUrl?: unknown; token?: unknown; workspaceId?: unknown; userId?: unknown }
      | null;
    const serverUrl = typeof request?.serverUrl === "string" ? normalizeServerUrl(request.serverUrl) : null;
    const token = typeof request?.token === "string" ? request.token.trim().slice(0, 512) : "";
    const workspaceId = typeof request?.workspaceId === "string" ? request.workspaceId.trim().slice(0, 64) : "";
    const userId = typeof request?.userId === "string" ? request.userId.trim().slice(0, 64) : "";
    if (!serverUrl || !token || !workspaceId || !userId) throw new Error("Invalid local runtime request");
    return services.localRuntime.enable({ serverUrl, token, workspaceId, userId });
  });
  ipcMain.handle("podgents:local-runtime:disable", (event, workspaceId: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return services.localRuntime.disable(id);
  });
  ipcMain.handle("podgents:local-runtime:keep-standalone", (event, workspaceId: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return services.localRuntime.keepStandalone(id);
  });
  ipcMain.handle("podgents:local-runtime:stop-standalone", async (event, workspaceId: unknown) => {
    if (!isMain(event.sender)) throw new Error("Unauthorized");
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return services.localRuntime.stopStandaloneDaemon(id);
  });
}
