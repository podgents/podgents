import { app, Notification, systemPreferences } from "electron";
import os from "node:os";
import path from "node:path";

import { foregroundCursorStyleForAgent, startAgentCursorSession } from "../agent-cursor";
import { bakedRepoPath } from "../baked";
import type { CloseBehaviorController } from "../close-behavior";
import { ForegroundGate } from "../foreground-gate";
import { ForegroundShieldController } from "../foreground-shield";
import { saveState, type PersistedState } from "../lib/store";
import { LocalRuntime, resolveDesktopNodePath } from "../local-runtime";
import type { DesktopMessages } from "../messages";
import { DesktopPermissionsService, probeAgentDesktopPermissions } from "../permissions";
import {
  captureFocusedDesktopWindow,
  focusDesktopTargetWindow,
  probeAgentDesktopTargetMeta,
} from "../stage-capture";
import { StageWatcher } from "../stage-watcher";
import { StageWindowController } from "../stage-window";
import { SystemNotifications } from "../system-notifications";
import { AppTrayController } from "../tray";
import { UpdateService } from "../updater";
import { VirtualDesktopController } from "../virtual-desktop";
import type { MainWindowHost } from "./main-window";
import { currentInstallDir, openSystemSettingsUrl, triggerMacScreenRecordingPrompt } from "./system-helpers";

export interface DesktopServices {
  systemNotifications: SystemNotifications;
  testDesktopNotification: (input?: unknown) => Promise<{ ok: boolean; error?: string }>;
  permissionsService: DesktopPermissionsService;
  foregroundGate: ForegroundGate;
  foregroundShield: ForegroundShieldController;
  localRuntime: LocalRuntime;
  virtualDesktop: VirtualDesktopController;
  stageWindow: StageWindowController;
  stageWatcher: StageWatcher;
  updater: UpdateService;
  appTray: AppTrayController;
  startBackgroundServices: () => void;
  dispose: () => void;
}

export interface CreateDesktopServicesDeps {
  state: PersistedState;
  messages: DesktopMessages;
  closeBehavior: CloseBehaviorController;
  windowHost: MainWindowHost;
  onRequestQuit: () => void;
}

/** Instantiates and wires all desktop shell services (runtime, stage, foreground gate, tray, updater). */
export function createDesktopServices(deps: CreateDesktopServicesDeps): DesktopServices {
  const { state, messages, closeBehavior, windowHost, onRequestQuit } = deps;

  const systemNotifications = new SystemNotifications(
    {
      isSupported: () => Notification.isSupported(),
      create: (options) => new Notification(options),
    },
    (input) => windowHost.activateNotification(input),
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

  const runtimeDataDir = path.join(app.getPath("userData"), "runtime");
  const agentDesktopBinaryName = process.platform === "win32" ? "agent-desktop.exe" : "agent-desktop";
  const agentDesktopPath = path.join(process.resourcesPath, "runtime", "bin", agentDesktopBinaryName);
  const agentDesktopHome = path.join(runtimeDataDir, "agent-desktop");
  const helperNodePath = resolveDesktopNodePath(process.execPath, process.platform);

  const permissionsService = new DesktopPermissionsService({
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

  let stageWindow: StageWindowController;
  let stageWatcher: StageWatcher;
  let foregroundShield: ForegroundShieldController;
  let localRuntime: LocalRuntime;
  let lastForegroundCursorKey = "";
  let lastNotifiedForegroundId = "";

  const foregroundGate = new ForegroundGate({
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
        if (!windowHost.isVisibleAndFocused() && stageWindow?.status().presentation !== "floating") {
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
    onStop: () => foregroundGate.reclaim(),
  });
  foregroundShield.registerIpc();

  localRuntime = new LocalRuntime({
    resourcesPath: process.resourcesPath,
    execPath: process.execPath,
    dataDir: app.getPath("userData"),
    version: app.getVersion(),
    desktopCursorOverlay: state.desktopCursorOverlay === true,
    foregroundBridge: () => foregroundGate.credentials(),
    agentCursor: () =>
      startAgentCursorSession({
        binary: agentDesktopPath,
        home: agentDesktopHome,
        platform: process.platform,
        resourcesPath: process.resourcesPath,
      }),
    onAgentDesktopSession: (sessionId) => stageWatcher?.setAgentDesktopSessionId(sessionId),
    onStatus: (next) => windowHost.send("podgents:local-runtime:status", next),
  });

  const daemonBinaryName = process.platform === "win32" ? "podgents.exe" : "podgents";
  const daemonBinaryPath = path.join(process.resourcesPath, "runtime", "bin", daemonBinaryName);
  const virtualDesktop = new VirtualDesktopController({
    daemonBinary: daemonBinaryPath,
    runtimeDataDir,
    platform: process.platform,
    onStatus: (next) => {
      windowHost.send("podgents:vdesktop:status", next);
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
    getHostWindow: () => windowHost.current(),
    agentDesktopBinary: agentDesktopPath,
    agentDesktopHome,
    getVirtualDesktopStreamAuth: () => virtualDesktop.streamAuth(),
    getScreenRecordingState: async () => permissionsService.screenRecordingState(),
    requestScreenRecordingPermission: async () => {
      const result = await permissionsService.request("screen_recording");
      if (result?.snapshot) windowHost.send("podgents:permissions:status", result.snapshot);
    },
    onSavePreferences: (patch) => saveState(patch),
    onDesktopCursorOverlayChange: (enabled) => localRuntime.setDesktopCursorOverlay(enabled),
    onForegroundApprovalChange: (required) => {
      foregroundGate.setApprovalRequired(required);
    },
    onApproveForeground: (id) => foregroundGate.approve(id),
    onDenyForeground: (id) => foregroundGate.deny(id),
    onReclaimForeground: () => {
      foregroundShield.hide();
      return foregroundGate.reclaim();
    },
    onForegroundPromptHover: (hovered) => foregroundGate.setPromptHovered(hovered),
    onOpenTopic: (topicId) => windowHost.openTopic(topicId),
    extraExcludedMediaSourceIds: () => foregroundShield.mediaSourceIds(),
    onStatusChange: (next) => windowHost.send("podgents:live-stage:status", next),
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
      stageWindow.updateSnapshot(snapshot);
      foregroundShield.updateDesktopActivity(snapshot);
    },
  });

  const updater = new UpdateService({
    autoUpdate: () => state.autoUpdate !== false,
    onState: (next) => windowHost.send("podgents:update:state", next),
    instanceBase: () => windowHost.currentInstanceBase(),
    repoDir: bakedRepoPath,
    installDir: currentInstallDir,
    buildLogPath: () => path.join(app.getPath("userData"), "update-build.log"),
    restart: () => {
      closeBehavior.markQuitting();
      app.relaunch();
      app.quit();
    },
  });

  const appTray = new AppTrayController({
    platform: process.platform,
    appPath: app.getAppPath(),
    messages,
    onShowWindow: () => windowHost.showOrCreate(),
    onOpenSettings: () => windowHost.openPlatformSettings(),
    onCheckForUpdates: () => void updater.check(true),
    onQuit: onRequestQuit,
  });

  return {
    systemNotifications,
    testDesktopNotification,
    permissionsService,
    foregroundGate,
    foregroundShield,
    localRuntime,
    virtualDesktop,
    stageWindow,
    stageWatcher,
    updater,
    appTray,
    startBackgroundServices() {
      stageWatcher.start();
      // Start the loopback foreground approval bridge before spawning the daemon so agent runs inherit it.
      void foregroundGate
        .start()
        .catch((error) => {
          console.error("desktop: foreground gate failed to start", error);
        })
        .finally(() => {
          void localRuntime.start().catch(() => {
            /* The runtime stays offline until the next launch or a new enrollment. */
          });
        });
      updater.start();
      if (!appTray.start()) {
        // Fall back to quitting on window close for this session so the app cannot vanish without a tray icon.
        closeBehavior.setTrayAvailable(false);
      }
    },
    dispose() {
      appTray.dispose();
      stageWatcher.stop();
      foregroundShield.dispose();
      void foregroundGate.dispose();
      stageWindow.dispose();
      virtualDesktop.cancelPrepare();
      updater.stop();
      localRuntime.stop();
    },
  };
}
