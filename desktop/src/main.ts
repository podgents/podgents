import { app, autoUpdater as electronAutoUpdater } from "electron";

import { bakedRepoPath } from "./baked";
import { CloseBehaviorController } from "./close-behavior";
import { loadState, saveState } from "./lib/store";
import { registerMainIpcHandlers } from "./main/ipc";
import { MainWindowHost } from "./main/main-window";
import { createDesktopServices, type DesktopServices } from "./main/services";
import { configureStartupCommandLine } from "./main/startup";
import { installApplicationMenu } from "./menu";
import { messagesForLocale, type DesktopMessages } from "./messages";
import { warmUserShellPath } from "./shell-path";
import { clearLeftoverBundles } from "./update-runner";

app.setName("PodGents");
app.setAppUserModelId("ai.podgents.desktop");
configureStartupCommandLine(process.platform, app.commandLine);

const state = loadState();
const closeBehavior = new CloseBehaviorController({
  platform: process.platform,
  initialCloseToBackground: state.closeToBackground !== false,
  onPersist: (enabled) => saveState({ closeToBackground: enabled }),
});

let messages: DesktopMessages;
let services: DesktopServices | null = null;

/** Marks the shell as intentionally exiting so window close interception lets all windows close. */
function requestQuit(): void {
  closeBehavior.markQuitting();
  app.quit();
}

const windowHost = new MainWindowHost({
  state,
  closeBehavior,
  getMessages: () => messages,
  onFocusRefreshPermissions: () => {
    void services?.permissionsService
      .snapshot()
      .then((snapshot) => windowHost.send("podgents:permissions:status", snapshot))
      .catch(() => undefined);
  },
  onMainWindowClosed: () => {
    // On Windows and Linux, a hidden floating stage must not keep the app alive after the main window closes.
    if (process.platform !== "darwin") {
      services?.stageWindow.dispose();
    }
    if (closeBehavior.shouldQuitOnMainWindowClosed()) {
      requestQuit();
    }
  },
  onRequestQuit: requestQuit,
});

const singleInstance = app.requestSingleInstanceLock();
if (!singleInstance) {
  app.quit();
} else {
  app.on("second-instance", () => {
    windowHost.showOrCreate();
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

  services = createDesktopServices({
    state,
    messages,
    closeBehavior,
    windowHost,
    onRequestQuit: requestQuit,
  });

  registerMainIpcHandlers({
    state,
    closeBehavior,
    windowHost,
    services,
  });

  services.startBackgroundServices();

  // An update that ran inside the checkout packaged there; its unpacked bundle would be listed
  // by macOS as a second PodGents.
  clearLeftoverBundles(bakedRepoPath());

  installApplicationMenu({
    messages,
    checkForUpdates: () => void services?.updater.check(true),
    openSettings: () => windowHost.openPlatformSettings(),
    changeServer: () => windowHost.openServerSetup(windowHost.current()),
    toggleLiveStage: () => void services?.stageWindow.toggle(),
  });

  app.on("activate", () => {
    windowHost.showOrCreate();
  });

  const initial = windowHost.resolveInitialServer();
  if (initial) windowHost.create(initial);
  else windowHost.openServerSetup(null);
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
  services?.dispose();
});
