import {
  app,
  autoUpdater as electronAutoUpdater,
  BrowserWindow,
  desktopCapturer,
  dialog,
  ipcMain,
  nativeTheme,
  Notification,
  shell,
  systemPreferences,
  type MessageBoxOptions,
} from "electron";
import { execFile } from "node:child_process";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

import { foregroundCursorStyleForAgent, startAgentCursorSession } from "./agent-cursor";
import { bakedRepoPath, bakedServerUrl } from "./baked";
import { CloseBehaviorController } from "./close-behavior";
import { probeInstance } from "./instance";
import { loadState, saveState } from "./lib/store";
import { isAllowedMainNavigation, normalizeServerUrl } from "./lib/url";
import { LocalRuntime, resolveDesktopNodePath, type LocalRuntimeSettings } from "./local-runtime";
import { installApplicationMenu } from "./menu";
import { messagesForLocale, type DesktopMessages } from "./messages";
import {
  DesktopPermissionsService,
  probeAgentDesktopPermissions,
  type DesktopPermissionId,
} from "./permissions";

const execFileAsync = promisify(execFile);
import { openSetupWindow } from "./setup";
import { ForegroundGate } from "./foreground-gate";
import { ForegroundShieldController } from "./foreground-shield";
import {
  captureFocusedDesktopWindow,
  focusDesktopTargetWindow,
  probeAgentDesktopTargetMeta,
} from "./stage-capture";
import { StageWatcher } from "./stage-watcher";
import { StageWindowController } from "./stage-window";
import { SystemNotifications, type NotificationInput } from "./system-notifications";
import { AppTrayController } from "./tray";
import { clearLeftoverBundles } from "./update-runner";
import { warmUserShellPath } from "./shell-path";
import { UpdateService } from "./updater";
import {
  DOCKER_DESKTOP_DOWNLOAD_URL,
  VIRTUAL_DESKTOP_SESSION_ID,
  VirtualDesktopController,
  type VirtualDesktopConfigPatch,
} from "./virtual-desktop";
import { applyWindowChrome, mainWindowChromeOptions, parseWindowChromeUpdate } from "./window-chrome";
import { restoreBounds, trackWindowBounds } from "./window-state";

app.setName("PodGents");
app.setAppUserModelId("ai.podgents.desktop");

const state = loadState();
const probedOrigins = new Set<string>();
const closeBehavior = new CloseBehaviorController({
  platform: process.platform,
  initialCloseToBackground: state.closeToBackground !== false,
  onPersist: (enabled) => saveState({ closeToBackground: enabled }),
});

let mainWindow: BrowserWindow | null = null;
let activeServerUrl: string | null = null;
let updater: UpdateService | null = null;
let appTray: AppTrayController | null = null;
let localRuntime: LocalRuntime | null = null;
let permissionsService: DesktopPermissionsService | null = null;
let stageWatcher: StageWatcher | null = null;
let stageWindow: StageWindowController | null = null;
let foregroundShield: ForegroundShieldController | null = null;
let foregroundGate: ForegroundGate | null = null;
let virtualDesktop: VirtualDesktopController | null = null;
let messages: DesktopMessages;
let loadFailureOpen = false;
let openSettingsOnLoad = false;
let lastNotifiedForegroundId = "";

const singleInstance = app.requestSingleInstanceLock();
if (!singleInstance) {
  app.quit();
} else {
  app.on("second-instance", () => {
    showMainWindow();
  });
  electronAutoUpdater.on("before-quit-for-update", () => {
    closeBehavior.markQuitting();
  });
  void app.whenReady().then(boot);
}

function boot(): void {
  void warmUserShellPath();
  messages = messagesForLocale(app.getLocale());

  app.setAboutPanelOptions({
    applicationName: "PodGents",
    applicationVersion: app.getVersion(),
    version: `${process.platform} ${process.arch}`,
    copyright: `© ${new Date().getFullYear()} PodGents`,
  });

  ipcMain.on("podgents:info", (event) => {
    event.returnValue = { version: app.getVersion(), platform: process.platform };
  });
  ipcMain.on("podgents:window:chrome", (event, input: unknown) => {
    if (!mainWindow || mainWindow.isDestroyed() || event.sender !== mainWindow.webContents) return;
    const update = parseWindowChromeUpdate(input);
    if (!update) return;
    applyWindowChrome(mainWindow, update, process.platform);
  });
  ipcMain.handle("podgents:update:state", () => updater?.state());
  ipcMain.handle("podgents:update:check", () => updater?.check(true));
  ipcMain.handle("podgents:update:download", () => updater?.download());
  ipcMain.handle("podgents:update:install", () => updater?.install());
  ipcMain.handle("podgents:update:apply", () => updater?.apply());
  ipcMain.handle("podgents:update:cancel", () => updater?.cancel());
  ipcMain.handle("podgents:update:auto:get", () => state.autoUpdate !== false);
  ipcMain.handle("podgents:update:auto:set", (_event, enabled: unknown) => {
    const value = enabled === true;
    saveState({ autoUpdate: value });
    updater?.applyAutoUpdate();
    return value;
  });
  ipcMain.handle("podgents:window:close-to-background:get", () => closeBehavior.isCloseToBackground());
  ipcMain.handle("podgents:window:close-to-background:set", (event, enabled: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return closeBehavior.isCloseToBackground();
    return closeBehavior.setCloseToBackground(enabled === true);
  });

  const systemNotifications = new SystemNotifications(
    {
      isSupported: () => Notification.isSupported(),
      create: (options) => new Notification(options),
    },
    activateNotification,
  );
  const testDesktopNotification = (input?: unknown) => {
    const raw = typeof input === "object" && input !== null ? (input as Record<string, unknown>) : {};
    const title = typeof raw.title === "string" && raw.title.trim() ? raw.title : messages.testNotificationTitle;
    const body = typeof raw.body === "string" && raw.body.trim() ? raw.body : messages.testNotificationBody;
    return systemNotifications.showAndVerify({
      id: `test-${Date.now()}`,
      title,
      body,
      link: typeof raw.link === "string" ? raw.link : "settings/notifications",
      workspaceId: typeof raw.workspaceId === "string" ? raw.workspaceId : "",
    });
  };
  ipcMain.handle("podgents:notifications:show", (event, input: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    return systemNotifications.show(input);
  });
  ipcMain.handle("podgents:notifications:test", (event, input: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return { ok: false, error: "unauthorized" };
    return testDesktopNotification(input);
  });

  const runtimeDataDir = path.join(app.getPath("userData"), "runtime");
  const agentDesktopBinaryName = process.platform === "win32" ? "agent-desktop.exe" : "agent-desktop";
  const agentDesktopPath = path.join(process.resourcesPath, "runtime", "bin", agentDesktopBinaryName);
  const agentDesktopHome = path.join(runtimeDataDir, "agent-desktop");
  const helperNodePath = resolveDesktopNodePath(process.execPath, process.platform);

  permissionsService = new DesktopPermissionsService({
    platform: process.platform,
    bundleId: "ai.podgents.desktop",
    darwinRelease: os.release(),
    isNotificationSupported: () => systemNotifications.isSupported(),
    hasNotificationShown: () => systemNotifications.hasShown(),
    lastNotificationError: () => systemNotifications.lastError(),
    sendTestNotification: () => testDesktopNotification(),
    isAccessibilityTrusted: (prompt) =>
      process.platform === "darwin" ? systemPreferences.isTrustedAccessibilityClient(prompt) : true,
    isScreenRecordingGranted: () =>
      process.platform === "darwin" ? systemPreferences.getMediaAccessStatus("screen") === "granted" : true,
    requestScreenRecording: () => triggerMacScreenRecordingPrompt(),
    readMacAgentDesktopPermissions: () =>
      probeAgentDesktopPermissions(agentDesktopPath, agentDesktopHome, helperNodePath),
    openExternal: (url) => openSystemSettingsUrl(url),
    isOnboardingCompleted: () => state.permissionsOnboardingCompleted === true,
    setOnboardingCompleted: (completed) => {
      saveState({ permissionsOnboardingCompleted: completed });
    },
  });
  ipcMain.handle("podgents:permissions:status", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return permissionsService?.snapshot();
  });
  ipcMain.handle("podgents:permissions:request", async (event, id: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents || !isPermissionId(id)) {
      return null;
    }
    const result = await permissionsService!.request(id);
    sendToWindow("podgents:permissions:status", result.snapshot);
    return result;
  });
  ipcMain.handle("podgents:permissions:open-settings", (event, id: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents || !isPermissionId(id)) {
      return false;
    }
    return permissionsService?.openSettings(id) ?? false;
  });
  ipcMain.handle("podgents:permissions:complete-onboarding", async (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    const snapshot = await permissionsService!.completeOnboarding();
    sendToWindow("podgents:permissions:status", snapshot);
    return snapshot;
  });

  let lastForegroundCursorKey = "";
  foregroundGate = new ForegroundGate({
    initialRequireApproval: state.foregroundApprovalRequired !== false,
    captureFocusedWindow: () => {
      const excludeWindowIds = new Set<string>();
      const stageId = stageWindow?.mediaSourceId();
      if (stageId) excludeWindowIds.add(stageId);
      for (const shieldId of foregroundShield?.mediaSourceIds() ?? []) {
        excludeWindowIds.add(shieldId);
      }
      return captureFocusedDesktopWindow({
        binary: agentDesktopPath,
        home: agentDesktopHome,
        excludeWindowIds,
      });
    },
    focusWindow: (target) =>
      focusDesktopTargetWindow({
        binary: agentDesktopPath,
        home: agentDesktopHome,
        windowId: target.windowId,
        appName: target.appName,
        windowTitle: target.windowTitle,
      }),
    resolveFallbackTarget: () => {
      const desktop = stageWatcher?.snapshot().sessions.find((item) => item.kind === "desktop");
      if (!desktop || desktop.kind !== "desktop") return null;
      return {
        appName: desktop.appName,
        ...(desktop.windowId ? { windowId: desktop.windowId } : {}),
        ...(desktop.windowTitle ? { windowTitle: desktop.windowTitle } : {}),
      };
    },
    onStateChange: (fgState) => {
      foregroundShield?.updateForegroundState(fgState);
      stageWindow?.updateForegroundState(fgState);
      if (fgState?.kind === "active") {
        const cursorKey = fgState.leaseId;
        if (cursorKey !== lastForegroundCursorKey) {
          lastForegroundCursorKey = cursorKey;
          localRuntime?.setForegroundCursorOverride(foregroundCursorStyleForAgent());
        }
      } else if (lastForegroundCursorKey !== "") {
        lastForegroundCursorKey = "";
        localRuntime?.setForegroundCursorOverride(null);
      }
      if (fgState?.kind === "pending" && fgState.id !== lastNotifiedForegroundId) {
        const hostVisibleAndFocused = Boolean(
          mainWindow && !mainWindow.isDestroyed() && mainWindow.isVisible() && !mainWindow.isMinimized() && mainWindow.isFocused(),
        );
        if (!hostVisibleAndFocused && stageWindow?.status().presentation !== "floating") {
          lastNotifiedForegroundId = fgState.id;
          const isZh = app.getLocale().toLowerCase().startsWith("zh");
          const actor = fgState.agentName?.trim() || "PodGents";
          const target = fgState.appName?.trim() || (isZh ? "桌面" : "Desktop");
          systemNotifications.show({
            id: `fg-${fgState.id}`,
            title: isZh ? `${actor} 请求切到 ${target}` : `${actor} wants to switch to ${target}`,
            body: fgState.reason?.trim() || fgState.windowTitle?.trim() || (isZh ? "点击前往消息中确认" : "Click to review in messages"),
            link: fgState.topicId ? `topics/${fgState.topicId}` : "",
            workspaceId: "",
          });
        }
      } else if (fgState?.kind !== "pending") {
        lastNotifiedForegroundId = "";
      }
    },
  });

  foregroundShield = new ForegroundShieldController({
    platform: process.platform,
    locale: () => app.getLocale(),
    onStop: () => foregroundGate?.reclaim() ?? Promise.resolve(false),
  });
  foregroundShield.registerIpc();

  localRuntime = new LocalRuntime({
    resourcesPath: process.resourcesPath,
    execPath: process.execPath,
    dataDir: app.getPath("userData"),
    version: app.getVersion(),
    desktopCursorOverlay: state.desktopCursorOverlay === true,
    foregroundBridge: () => foregroundGate?.credentials() ?? null,
    // Start a traced desktop session so the floating live stage observes agent actions across all OSes.
    agentCursor: () =>
      startAgentCursorSession({
        binary: agentDesktopPath,
        home: agentDesktopHome,
        platform: process.platform,
        resourcesPath: process.resourcesPath,
      }),
    onAgentDesktopSession: (sessionId) => stageWatcher?.setAgentDesktopSessionId(sessionId),
    onStatus: (next) => sendToWindow("podgents:local-runtime:status", next),
  });

  const daemonBinaryName = process.platform === "win32" ? "podgents.exe" : "podgents";
  const daemonBinaryPath = path.join(process.resourcesPath, "runtime", "bin", daemonBinaryName);
  virtualDesktop = new VirtualDesktopController({
    daemonBinary: daemonBinaryPath,
    runtimeDataDir,
    platform: process.platform,
    onStatus: (next) => {
      sendToWindow("podgents:vdesktop:status", next);
      stageWatcher?.refresh();
    },
  });

  stageWindow = new StageWindowController({
    platform: process.platform,
    locale: () => app.getLocale(),
    initialEnabled: state.liveStageEnabled !== false,
    initialPresentation: state.liveStagePresentation === "floating" ? "floating" : "embedded",
    initialDesktopCursorOverlay: state.desktopCursorOverlay === true,
    initialForegroundApprovalRequired: state.foregroundApprovalRequired !== false,
    initialBounds: state.stageBounds,
    getHostWindow: () => mainWindow,
    agentDesktopBinary: agentDesktopPath,
    agentDesktopHome,
    getVirtualDesktopStreamAuth: () => virtualDesktop?.streamAuth() ?? null,
    getScreenRecordingState: async () => permissionsService?.screenRecordingState() ?? "granted",
    requestScreenRecordingPermission: async () => {
      const result = await permissionsService?.request("screen_recording");
      if (result?.snapshot) sendToWindow("podgents:permissions:status", result.snapshot);
    },
    onSavePreferences: (patch) => saveState(patch),
    onDesktopCursorOverlayChange: (enabled) => localRuntime?.setDesktopCursorOverlay(enabled),
    onForegroundApprovalChange: (required) => {
      foregroundGate?.setApprovalRequired(required);
    },
    onApproveForeground: (id) => foregroundGate?.approve(id) ?? Promise.resolve(false),
    onDenyForeground: (id) => foregroundGate?.deny(id) ?? false,
    onReclaimForeground: () => {
      foregroundShield?.hide();
      return foregroundGate?.reclaim() ?? Promise.resolve(false);
    },
    onForegroundPromptHover: (hovered) => foregroundGate?.setPromptHovered(hovered),
    onOpenTopic: (topicId) => openTopicInMainWindow(topicId),
    extraExcludedMediaSourceIds: () => foregroundShield?.mediaSourceIds() ?? [],
    onStatusChange: (next) => sendToWindow("podgents:live-stage:status", next),
  });
  stageWindow.registerIpc();

  stageWatcher = new StageWatcher({
    browserNamespace: localRuntime.agentBrowserNamespace(),
    agentDesktopHome,
    agentDesktopSessionId: localRuntime.agentDesktopSessionId(),
    virtualDesktopStatePath: virtualDesktop.stateFilePath(),
    stageRunsDir: path.join(runtimeDataDir, "stage-runs"),
    resolveDesktopMeta: (sessionId, hint) =>
      probeAgentDesktopTargetMeta({
        binary: agentDesktopPath,
        home: agentDesktopHome,
        sessionId,
        hint,
      }),
    onChange: (snapshot) => {
      stageWindow?.updateSnapshot(snapshot);
      foregroundShield?.updateDesktopActivity(snapshot);
    },
  });
  stageWatcher.start();

  ipcMain.handle("podgents:live-stage:status", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return stageWindow?.status() ?? null;
  });
  ipcMain.handle("podgents:live-stage:set-enabled", (event, enabled: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return stageWindow?.setEnabled(enabled === true) ?? null;
  });
  ipcMain.handle("podgents:live-stage:set-presentation", (event, presentation: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    const next = presentation === "floating" ? "floating" : "embedded";
    return stageWindow?.setPresentation(next, true) ?? null;
  });
  ipcMain.handle("podgents:live-stage:select-session", (event, sessionId: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents || typeof sessionId !== "string") return null;
    return stageWindow?.selectSession(sessionId) ?? null;
  });
  ipcMain.handle("podgents:live-stage:set-cursor-overlay", (event, enabled: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return stageWindow?.setDesktopCursorOverlay(enabled === true) ?? null;
  });
  ipcMain.handle("podgents:live-stage:set-foreground-approval", (event, required: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return stageWindow?.setForegroundApprovalRequired(required === true) ?? null;
  });
  ipcMain.handle("podgents:live-stage:open", (event, mode: unknown, sessionId?: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    const targetSession = typeof sessionId === "string" && sessionId.trim() ? sessionId.trim() : undefined;
    return stageWindow?.open(mode === "expanded" ? "expanded" : "mini", targetSession) ?? null;
  });
  ipcMain.handle("podgents:live-stage:hide", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return stageWindow?.hide(true) ?? null;
  });
  ipcMain.handle("podgents:live-stage:approve-foreground", async (event, id: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return (await foregroundGate?.approve(requestId)) ?? false;
  });
  ipcMain.handle("podgents:live-stage:deny-foreground", (event, id: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return foregroundGate?.deny(requestId) ?? false;
  });
  ipcMain.handle("podgents:live-stage:reclaim-foreground", async (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    foregroundShield?.hide();
    return (await foregroundGate?.reclaim()) ?? false;
  });
  ipcMain.handle("podgents:vdesktop:status", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    return virtualDesktop?.status() ?? null;
  });
  ipcMain.handle("podgents:vdesktop:config", (event, patch: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    if (!patch || typeof patch !== "object") throw new Error("Invalid virtual desktop config");
    return virtualDesktop?.updateConfig(patch as VirtualDesktopConfigPatch) ?? null;
  });
  ipcMain.handle("podgents:vdesktop:setup", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    return virtualDesktop?.setup() ?? null;
  });
  ipcMain.handle("podgents:vdesktop:open-docker-download", async (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    await openExternal(DOCKER_DESKTOP_DOWNLOAD_URL);
    return true;
  });
  ipcMain.handle("podgents:vdesktop:prepare", (event, opts: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return virtualDesktop?.prepare(pull ? { pull: true } : undefined) ?? null;
  });
  ipcMain.handle("podgents:vdesktop:start", (event, opts: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return virtualDesktop?.start(pull ? { pull: true } : undefined) ?? null;
  });
  ipcMain.handle("podgents:vdesktop:stop", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    return virtualDesktop?.stop() ?? null;
  });
  ipcMain.handle("podgents:vdesktop:restart", (event, opts: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    const pull = Boolean(opts && typeof opts === "object" && (opts as { pull?: unknown }).pull === true);
    return virtualDesktop?.restart(pull ? { pull: true } : undefined) ?? null;
  });
  ipcMain.handle("podgents:vdesktop:reset", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    return virtualDesktop?.reset() ?? null;
  });
  ipcMain.handle("podgents:vdesktop:cancel-prepare", (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return false;
    return virtualDesktop?.cancelPrepare() ?? false;
  });
  ipcMain.handle("podgents:vdesktop:open-stage", (event, mode: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return null;
    stageWatcher?.refresh();
    return stageWindow?.open(mode === "expanded" ? "expanded" : "mini", VIRTUAL_DESKTOP_SESSION_ID) ?? null;
  });
  ipcMain.handle("podgents:local-runtime:status", () => localRuntime?.statusWithDeviceId());
  ipcMain.handle("podgents:local-runtime:settings:get", () => localRuntime?.settings() ?? null);
  ipcMain.handle("podgents:local-runtime:settings:set", (_event, input: unknown) => {
    if (!input || typeof input !== "object") throw new Error("Invalid local runtime settings");
    return localRuntime?.saveSettings(input as Partial<LocalRuntimeSettings>) ?? null;
  });
  ipcMain.handle("podgents:local-runtime:enable", async (_event, input: unknown) => {
    const request = input as
      | { serverUrl?: unknown; token?: unknown; workspaceId?: unknown; userId?: unknown }
      | null;
    const serverUrl = typeof request?.serverUrl === "string" ? normalizeServerUrl(request.serverUrl) : null;
    const token = typeof request?.token === "string" ? request.token.trim().slice(0, 512) : "";
    const workspaceId = typeof request?.workspaceId === "string" ? request.workspaceId.trim().slice(0, 64) : "";
    const userId = typeof request?.userId === "string" ? request.userId.trim().slice(0, 64) : "";
    if (!serverUrl || !token || !workspaceId || !userId) throw new Error("Invalid local runtime request");
    return localRuntime?.enable({ serverUrl, token, workspaceId, userId });
  });
  ipcMain.handle("podgents:local-runtime:disable", (_event, workspaceId: unknown) => {
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return localRuntime?.disable(id);
  });
  ipcMain.handle("podgents:local-runtime:keep-standalone", (event, workspaceId: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return localRuntime?.keepStandalone(id);
  });
  ipcMain.handle("podgents:local-runtime:stop-standalone", async (event, workspaceId: unknown) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) throw new Error("Unauthorized");
    const id = typeof workspaceId === "string" ? workspaceId.trim().slice(0, 64) : "";
    if (!id) throw new Error("Invalid workspace id");
    return localRuntime?.stopStandaloneDaemon(id) ?? { outcome: "not_found" };
  });
  // Start the loopback foreground approval bridge before spawning the daemon so agent runs inherit it.
  void foregroundGate
    .start()
    .catch((error) => {
      console.error("desktop: foreground gate failed to start", error);
    })
    .finally(() => {
      // The runtime starts with the app: the desktop is meant to be a local execution host by default.
      // A failed start must not keep the shell from opening; the Agent page reports the missing runtime.
      void localRuntime?.start().catch(() => {
        /* The runtime stays offline until the next launch or a new enrollment. */
      });
    });

  // An update that ran inside the checkout packaged there; its unpacked bundle would be listed
  // by macOS as a second PodGents.
  clearLeftoverBundles(bakedRepoPath());

  updater = new UpdateService({
    autoUpdate: () => state.autoUpdate !== false,
    onState: (next) => sendToWindow("podgents:update:state", next),
    // Unsigned macOS builds read the newest desktop version from the instance they show.
    instanceBase: currentInstanceBase,
    // The checkout this build came from runs its update script; packaged releases use the bundled installer.
    repoDir: bakedRepoPath,
    installDir: currentInstallDir,
    buildLogPath: () => path.join(app.getPath("userData"), "update-build.log"),
    restart: () => {
      closeBehavior.markQuitting();
      app.relaunch();
      app.quit();
    },
  });
  updater.start();

  appTray = new AppTrayController({
    platform: process.platform,
    appPath: app.getAppPath(),
    messages,
    onShowWindow: () => showMainWindow(),
    onOpenSettings: () => openPlatformSettings(),
    onCheckForUpdates: () => void updater?.check(true),
    onQuit: () => requestQuit(),
  });
  appTray.start();

  installApplicationMenu({
    messages,
    checkForUpdates: () => void updater?.check(true),
    openSettings: () => openPlatformSettings(),
    changeServer: () => openServerSetup(mainWindow),
    toggleLiveStage: () => void stageWindow?.toggle(),
  });

  app.on("activate", () => {
    showMainWindow();
  });

  const initial = resolveInitialServer();
  if (initial) createMainWindow(initial);
  else openServerSetup(null);
}

app.on("window-all-closed", () => {
  if (closeBehavior.shouldQuitOnAllWindowsClosed()) {
    requestQuit();
  }
});

app.on("child-process-gone", (_event, details) => {
  console.error("desktop: child process gone", {
    type: details.type,
    reason: details.reason,
    exitCode: details.exitCode,
    serviceName: details.serviceName,
  });
});

app.on("before-quit", () => {
  closeBehavior.markQuitting();
  appTray?.dispose();
  stageWatcher?.stop();
  foregroundShield?.dispose();
  void foregroundGate?.dispose();
  stageWindow?.dispose();
  virtualDesktop?.cancelPrepare();
  updater?.stop();
  localRuntime?.stop();
});

/** Marks the shell as intentionally exiting so window close interception lets all windows close. */
function requestQuit(): void {
  closeBehavior.markQuitting();
  app.quit();
}

/** Restores and focuses the main window, or opens it if the shell has no active window yet. */
function showMainWindow(): void {
  if (mainWindow && !mainWindow.isDestroyed()) {
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    if (process.platform === "darwin") app.focus({ steal: true });
    mainWindow.focus();
    return;
  }
  const base = resolveInitialServer();
  if (base) createMainWindow(base);
  else openServerSetup(null);
}

/** Renderer events are best-effort; the page asks for the current state when it mounts. */
function sendToWindow(channel: string, payload: unknown): void {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  mainWindow.webContents.send(channel, payload);
}

/** Menu "Settings" opens the web client's own settings instead of a native preferences window. */
function openPlatformSettings(): void {
  const window = mainWindow;
  if (!window || window.isDestroyed()) {
    const base = resolveInitialServer();
    if (!base) return;
    openSettingsOnLoad = true;
    createMainWindow(base);
    return;
  }
  if (window.isMinimized()) window.restore();
  window.show();
  if (process.platform === "darwin") app.focus({ steal: true });
  window.focus();
  if (window.webContents.isLoadingMainFrame()) openSettingsOnLoad = true;
  else window.webContents.send("podgents:open-settings");
}

/** Returns the parent directory of the running PodGents.app bundle so upgrades replace it in place. */
function currentInstallDir(): string {
  const resourcesPath = typeof process.resourcesPath === "string" ? process.resourcesPath : "";
  if (resourcesPath) {
    const appBundle = path.resolve(resourcesPath, "..", "..");
    if (appBundle.endsWith(".app")) return path.dirname(appBundle);
  }
  return "/Applications";
}

/** Instance the window currently shows: the remembered address first, then the loaded page. */
function currentInstanceBase(): string | null {
  const known = resolveInitialServer();
  if (known) return known;
  if (mainWindow && !mainWindow.isDestroyed()) return normalizeServerUrl(mainWindow.webContents.getURL());
  return null;
}

function resolveInitialServer(): string | null {
  for (const value of [process.env.PODGENTS_DESKTOP_SERVER_URL, bakedServerUrl(), state.serverUrl]) {
    if (!value) continue;
    const normalized = normalizeServerUrl(value);
    if (normalized) return normalized;
  }
  return null;
}

function rememberServer(base: string): void {
  if (state.serverUrl === base) return;
  saveState({ serverUrl: base });
}

function openServerSetup(parent: BrowserWindow | null): void {
  openSetupWindow({
    initial: state.serverUrl,
    parent,
    onConnected: (url) => {
      if (mainWindow) void loadServer(url);
      else createMainWindow(url);
    },
    onClosed: () => {
      if (!mainWindow) requestQuit();
    },
  });
}

function createMainWindow(base: string): void {
  if (mainWindow) {
    mainWindow.show();
    void loadServer(base);
    return;
  }

  const bounds = restoreBounds(state.window);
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
      preload: path.join(__dirname, "preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      webviewTag: false,
      spellcheck: true,
    },
  });
  mainWindow = window;
  if (process.platform !== "darwin") {
    window.setMenuBarVisibility(false);
  }

  if (bounds.maximized) window.maximize();
  trackWindowBounds(window, (next) => saveState({ window: next }));

  window.once("ready-to-show", () => {
    if (!window.isDestroyed()) window.show();
  });
  window.on("focus", () => {
    void permissionsService
      ?.snapshot()
      .then((snapshot) => sendToWindow("podgents:permissions:status", snapshot))
      .catch(() => undefined);
  });
  window.on("session-end", () => {
    closeBehavior.markQuitting();
  });
  window.on("close", (event) => {
    closeBehavior.handleMainWindowClose(event, window);
  });
  window.on("closed", () => {
    if (mainWindow === window) mainWindow = null;
    // On Windows and Linux, a hidden floating stage must not keep the app alive after the main window closes.
    if (process.platform !== "darwin") {
      stageWindow?.dispose();
    }
    if (closeBehavior.shouldQuitOnMainWindowClosed()) {
      requestQuit();
    }
  });

  window.webContents.setWindowOpenHandler(({ url }) => {
    void openExternal(url);
    return { action: "deny" };
  });
  const guardNavigation = (event: { preventDefault: () => void }, url: string) => {
    if (isAllowedMainNavigation(url, activeServerUrl ?? currentInstanceBase())) return;
    event.preventDefault();
    void openExternal(url);
  };
  window.webContents.on("will-navigate", guardNavigation);
  window.webContents.on("will-redirect", guardNavigation);
  window.webContents.on("did-navigate", (_event, url) => rememberNavigatedOrigin(url));
  window.webContents.on("did-finish-load", () => {
    if (!openSettingsOnLoad) return;
    openSettingsOnLoad = false;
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
    void showLoadFailure(errorCode, errorDescription, validatedURL);
  });

  void loadServer(base);
}

async function loadServer(base: string): Promise<void> {
  activeServerUrl = base;
  rememberServer(base);
  if (!mainWindow) return;
  try {
    // Desktop skips the public marketing root and enters the sign-in / workspace flow directly.
    await mainWindow.loadURL(`${base}/#/login`);
  } catch (error) {
    // did-fail-load owns the user-facing error; this only keeps the rejection out of the console as an unhandled error.
    console.error("desktop: load failed", error);
  }
}

/**
 * Remembers instances reached through the web client's "connect instance" flow.
 * Other navigations (OAuth providers, external pages) are ignored because they do not expose PodGents meta.
 */
function rememberNavigatedOrigin(url: string): void {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return;
  }
  if (!isWebUrl(url) || parsed.origin === "null") return;
  if (state.serverUrl) {
    try {
      if (new URL(state.serverUrl).origin === parsed.origin) return;
    } catch {
      /* Fall through and probe the new origin. */
    }
  }
  if (probedOrigins.has(parsed.origin)) return;
  probedOrigins.add(parsed.origin);

  void probeInstance(parsed.origin).then((result) => {
    if (result !== "ok" || !mainWindow || mainWindow.isDestroyed()) return;
    try {
      if (new URL(mainWindow.webContents.getURL()).origin !== parsed.origin) return;
    } catch {
      return;
    }
    rememberServer(parsed.origin);
  });
}

async function showLoadFailure(code: number, description: string, url: string): Promise<void> {
  if (loadFailureOpen) return;
  loadFailureOpen = true;
  const window = mainWindow;
  if (window && !window.isDestroyed()) window.show();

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
  loadFailureOpen = false;

  if (result.response === 0) window?.reload();
  else if (result.response === 1) openServerSetup(mainWindow);
  else requestQuit();
}

function isWebUrl(url: string): boolean {
  return /^https?:\/\//i.test(url);
}

/** Brings the main window forward and lets the web client open the notification target. */
function activateNotification(input: NotificationInput): void {
  const window = mainWindow;
  if (!window || window.isDestroyed()) return;
  if (window.isMinimized()) window.restore();
  window.show();
  if (process.platform === "darwin") app.focus({ steal: true });
  window.focus();
  window.webContents.send("podgents:notifications:open", input);
}

/** Brings the main window forward and asks the web client to navigate to a topic. */
function openTopicInMainWindow(topicId: string): void {
  const window = mainWindow;
  if (!window || window.isDestroyed()) return;
  if (window.isMinimized()) window.restore();
  window.show();
  if (process.platform === "darwin") app.focus({ steal: true });
  window.focus();
  window.webContents.send("podgents:live-stage:open-topic", topicId);
}

async function openExternal(url: string): Promise<void> {
  if (!/^(https?|mailto):/i.test(url)) return;
  try {
    await shell.openExternal(url);
  } catch (error) {
    console.error("desktop: cannot open external url", error);
  }
}

function isPermissionId(value: unknown): value is DesktopPermissionId {
  return value === "notifications" || value === "accessibility" || value === "screen_recording";
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    timer.unref?.();
  });
}

/** Triggers a lightweight macOS screen capture query so PodGents appears in Screen Recording settings. */
async function triggerMacScreenRecordingPrompt(): Promise<void> {
  if (process.platform !== "darwin") return;
  try {
    await Promise.race([
      desktopCapturer
        .getSources({ types: ["screen"], thumbnailSize: { width: 1, height: 1 } })
        .catch(() => []),
      delay(400),
    ]);
  } catch {
    // Ignore probe errors; System Settings opens right after so the user can toggle access.
  }
}

async function openSystemSettingsUrl(url: string): Promise<void> {
  if (!/^(x-apple\.systempreferences|ms-settings):/i.test(url)) return;
  if (process.platform === "darwin" && /^x-apple\.systempreferences:/i.test(url)) {
    try {
      // Raise System Settings first so the window is visible and switches between Privacy panes reliably.
      await execFileAsync("/usr/bin/open", ["-b", "com.apple.systempreferences"], { timeout: 2_000 }).catch(
        () => undefined,
      );
      await delay(150);
      await execFileAsync("/usr/bin/open", [url], { timeout: 2_000 });
      return;
    } catch (error) {
      console.error("desktop: open failed for system settings url, falling back to shell", error);
    }
  }
  try {
    await shell.openExternal(url, { activate: true });
  } catch (error) {
    console.error("desktop: cannot open system settings url", error);
  }
}
