import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron";

interface DesktopInfo {
  version: string;
  platform: string;
}

interface NotificationPayload {
  id: string;
  title: string;
  body: string;
  link: string;
  workspaceId: string;
}

interface AppUpdateState {
  phase:
    | "idle"
    | "checking"
    | "available"
    | "applying"
    | "applied"
    | "downloading"
    | "downloaded"
    | "not-available"
    | "unsupported"
    | "error";
  currentVersion: string;
  version?: string;
  releaseNotes?: string;
  releaseDate?: string;
  percent?: number;
  transferred?: number;
  total?: number;
  bytesPerSecond?: number;
  requestId: number;
  manual: boolean;
  message?: string;
  unsupportedReason?: "unpackaged" | "linux_non_appimage" | "unsigned_mac";
  install?: "in-app" | "script";
  scriptKind?: "install" | "rebuild";
  updateCommand?: string;
  canApply?: boolean;
  step?: "download" | "pull" | "deps" | "build" | "install" | "done";
  log?: string;
}

interface LocalRuntimeSettings {
  capacity: number;
  runTimeoutMinutes: number;
  idleTimeoutMinutes: number;
}

type DesktopPermissionId = "notifications" | "accessibility" | "screen_recording";
type DesktopPermissionState = "granted" | "prompt" | "denied" | "unsupported";

interface DesktopPermissionItem {
  id: DesktopPermissionId;
  state: DesktopPermissionState;
  canRequest: boolean;
  canOpenSettings: boolean;
  error?: string;
}

interface DesktopPermissionsSnapshot {
  platform: string;
  onboardingCompleted: boolean;
  items: DesktopPermissionItem[];
}

interface DesktopPermissionActionResult {
  snapshot: DesktopPermissionsSnapshot;
  needsSettings: boolean;
  error?: string;
}

interface NotificationShowResult {
  ok: boolean;
  error?: string;
}

let info: DesktopInfo = { version: "", platform: process.platform };
try {
  const received = ipcRenderer.sendSync("podgents:info") as DesktopInfo | undefined;
  if (received && typeof received.version === "string") info = received;
} catch {
  /* Keep the fallback; the web client only uses this for the version label. */
}

function subscribe<T>(channel: string, callback: (value: T) => void): () => void {
  const listener = (_event: IpcRendererEvent, value: T) => callback(value);
  ipcRenderer.on(channel, listener);
  return () => {
    ipcRenderer.removeListener(channel, listener);
  };
}

const settingsListeners = new Set<() => void>();
let settingsPending = false;
ipcRenderer.on("podgents:open-settings", () => {
  if (settingsListeners.size === 0) {
    settingsPending = true;
    return;
  }
  for (const listener of settingsListeners) listener();
});

contextBridge.exposeInMainWorld("podgentsDesktop", {
  version: info.version,
  platform: info.platform,
  checkForUpdates: () => ipcRenderer.invoke("podgents:update:check").then(() => undefined) as Promise<void>,
  // System banners belong to the main process: it can bring the window forward on click.
  notifications: {
    show: (input: NotificationPayload) =>
      ipcRenderer.invoke("podgents:notifications:show", input) as Promise<boolean>,
    test: (input?: Partial<NotificationPayload>) =>
      ipcRenderer.invoke("podgents:notifications:test", input) as Promise<NotificationShowResult>,
    onOpen: (handler: (payload: NotificationPayload) => void) => {
      const listener = (_event: unknown, payload: NotificationPayload) => handler(payload);
      ipcRenderer.on("podgents:notifications:open", listener);
      return () => {
        ipcRenderer.removeListener("podgents:notifications:open", listener);
      };
    },
  },
  permissions: {
    status: () => ipcRenderer.invoke("podgents:permissions:status") as Promise<DesktopPermissionsSnapshot>,
    request: (id: DesktopPermissionId) =>
      ipcRenderer.invoke("podgents:permissions:request", id) as Promise<DesktopPermissionActionResult>,
    openSettings: (id: DesktopPermissionId) =>
      ipcRenderer.invoke("podgents:permissions:open-settings", id) as Promise<boolean>,
    completeOnboarding: () =>
      ipcRenderer.invoke("podgents:permissions:complete-onboarding") as Promise<DesktopPermissionsSnapshot>,
    onStatus: (callback: (snapshot: DesktopPermissionsSnapshot) => void) =>
      subscribe("podgents:permissions:status", callback),
  },
  updates: {
    state: () => ipcRenderer.invoke("podgents:update:state") as Promise<AppUpdateState>,
    check: () => ipcRenderer.invoke("podgents:update:check") as Promise<AppUpdateState>,
    download: () => ipcRenderer.invoke("podgents:update:download") as Promise<AppUpdateState>,
    install: () => ipcRenderer.invoke("podgents:update:install") as Promise<void>,
    apply: () => ipcRenderer.invoke("podgents:update:apply") as Promise<AppUpdateState>,
    cancel: () => ipcRenderer.invoke("podgents:update:cancel") as Promise<AppUpdateState>,
    getAutoUpdate: () => ipcRenderer.invoke("podgents:update:auto:get") as Promise<boolean>,
    setAutoUpdate: (enabled: boolean) => ipcRenderer.invoke("podgents:update:auto:set", enabled) as Promise<boolean>,
    onState: (callback: (state: AppUpdateState) => void) => subscribe("podgents:update:state", callback),
  },
  onOpenSettings: (callback: () => void) => {
    settingsListeners.add(callback);
    if (settingsPending) {
      settingsPending = false;
      queueMicrotask(callback);
    }
    return () => {
      settingsListeners.delete(callback);
    };
  },
  // The runtime lives in the main process; the page sees status, can enroll or disconnect a workspace,
  // and edits the Daemon limits the shell keeps in its own configuration file.
  localRuntime: {
    status: () => ipcRenderer.invoke("podgents:local-runtime:status"),
    enable: (input: { serverUrl: string; token: string; workspaceId: string; userId: string }) =>
      ipcRenderer.invoke("podgents:local-runtime:enable", input),
    disable: (workspaceId: string) => ipcRenderer.invoke("podgents:local-runtime:disable", workspaceId),
    onStatus: (callback: (status: unknown) => void) => subscribe("podgents:local-runtime:status", callback),
    settings: () => ipcRenderer.invoke("podgents:local-runtime:settings:get") as Promise<LocalRuntimeSettings>,
    saveSettings: (input: LocalRuntimeSettings) =>
      ipcRenderer.invoke("podgents:local-runtime:settings:set", input) as Promise<LocalRuntimeSettings>,
  },
});

/**
 * On macOS the window has no system title bar; the web client supplies the drag region.
 * The strip is only used on pages without the app sidebar (login, invite, reset).
 */
function installDesktopChrome(): void {
  if (info.platform !== "darwin") return;

  const style = document.createElement("style");
  style.textContent = `
    @media (min-width: 760px) {
      html.podgents-desktop [data-sidebar="header"] { padding-top: 30px; -webkit-app-region: drag; }
      html.podgents-desktop [data-sidebar="header"] :is(button, a, [role="button"]) { -webkit-app-region: no-drag; }
    }
    html.podgents-desktop [data-slot="sidebar-inset"] > header { -webkit-app-region: drag; }
    html.podgents-desktop [data-slot="sidebar-inset"] > header :is(button, a, input, [role="button"]) { -webkit-app-region: no-drag; }
    html.podgents-desktop .podgents-drag-strip {
      position: fixed;
      inset: 0 0 auto 0;
      height: 22px;
      z-index: 2147483647;
      -webkit-app-region: drag;
    }
  `;
  document.head.appendChild(style);
  document.documentElement.classList.add("podgents-desktop");

  const strip = document.createElement("div");
  strip.className = "podgents-drag-strip";
  document.body.appendChild(strip);
  const sync = () => {
    strip.hidden = Boolean(document.querySelector('[data-slot="sidebar"]'));
  };
  new MutationObserver(sync).observe(document.body, { childList: true, subtree: true });
  sync();
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", installDesktopChrome, { once: true });
} else {
  installDesktopChrome();
}
