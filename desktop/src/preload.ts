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

interface DesktopLiveStageSessionSummary {
  id: string;
  kind: "browser" | "desktop" | "virtual";
  title: string;
  sessionName?: string;
  url?: string;
  appName?: string;
  windowTitle?: string;
  lastCommand?: string;
  status?: "running" | "idle" | "error";
  recentActions?: string[];
  topicId?: string;
  topicTitle?: string;
  agentId?: string;
  agentName?: string;
  active: boolean;
  updatedAt?: number;
}

interface DesktopLiveStageEmbeddedBounds {
  x: number;
  y: number;
  width: number;
  height: number;
  visible: boolean;
}

interface DesktopFramePreview {
  data: string;
  contentType: string;
  width: number;
  height: number;
  title?: string;
  appName?: string;
}

type DesktopForegroundState =
  | {
      kind: "pending";
      id: string;
      appName: string;
      windowId?: string;
      windowTitle?: string;
      reason?: string;
      command?: string;
      agentId?: string;
      agentName?: string;
      topicId?: string;
      topicTitle?: string;
      previousApp?: string;
      requestedAt: number;
      expiresAt: number;
      queuedCount: number;
    }
  | {
      kind: "active";
      leaseId: string;
      appName: string;
      windowId?: string;
      windowTitle?: string;
      reason?: string;
      command?: string;
      agentId?: string;
      agentName?: string;
      topicId?: string;
      topicTitle?: string;
      previousApp?: string;
      previousWindowTitle?: string;
      approvedAt: number;
      actionAt?: number;
      expiresAt: number;
      queuedCount: number;
    }
  | {
      kind: "notice";
      outcome: "restored" | "reclaimed" | "denied" | "expired";
      appName: string;
      previousApp?: string;
      agentId?: string;
      agentName?: string;
      topicId?: string;
      at: number;
    };

interface DesktopLiveStageStatus {
  enabled: boolean;
  visible: boolean;
  mode: "hidden" | "collapsed" | "mini" | "expanded";
  presentation: "embedded" | "floating";
  sessionCount: number;
  activeSessionTitle?: string;
  activeSessionKind?: "browser" | "desktop" | "virtual";
  activeSessionTopicId?: string;
  activeSessionTopicTitle?: string;
  activeSessionAgentId?: string;
  activeSessionAgentName?: string;
  foregroundPending: boolean;
  foregroundActive: boolean;
  foreground?: DesktopForegroundState | null;
  sessions: DesktopLiveStageSessionSummary[];
  desktopCursorOverlay: boolean;
  supportsDesktopCursorOverlay: boolean;
  foregroundApprovalRequired: boolean;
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
    keepStandalone: (workspaceId: string) => ipcRenderer.invoke("podgents:local-runtime:keep-standalone", workspaceId),
    stopStandalone: (workspaceId: string) => ipcRenderer.invoke("podgents:local-runtime:stop-standalone", workspaceId),
    onStatus: (callback: (status: unknown) => void) => subscribe("podgents:local-runtime:status", callback),
    settings: () => ipcRenderer.invoke("podgents:local-runtime:settings:get") as Promise<LocalRuntimeSettings>,
    saveSettings: (input: LocalRuntimeSettings) =>
      ipcRenderer.invoke("podgents:local-runtime:settings:set", input) as Promise<LocalRuntimeSettings>,
  },
  liveStage: {
    status: () => ipcRenderer.invoke("podgents:live-stage:status") as Promise<DesktopLiveStageStatus>,
    setEnabled: (enabled: boolean) =>
      ipcRenderer.invoke("podgents:live-stage:set-enabled", enabled) as Promise<DesktopLiveStageStatus>,
    setPresentation: (presentation: "embedded" | "floating") =>
      ipcRenderer.invoke("podgents:live-stage:set-presentation", presentation) as Promise<DesktopLiveStageStatus>,
    setEmbeddedBounds: (bounds: DesktopLiveStageEmbeddedBounds | null) =>
      ipcRenderer.invoke("podgents:live-stage:set-embedded-bounds", bounds) as Promise<boolean>,
    selectSession: (sessionId: string) =>
      ipcRenderer.invoke("podgents:live-stage:select-session", sessionId) as Promise<DesktopLiveStageStatus>,
    setDesktopCursorOverlay: (enabled: boolean) =>
      ipcRenderer.invoke("podgents:live-stage:set-cursor-overlay", enabled) as Promise<DesktopLiveStageStatus>,
    setForegroundApprovalRequired: (required: boolean) =>
      ipcRenderer.invoke("podgents:live-stage:set-foreground-approval", required) as Promise<DesktopLiveStageStatus>,
    open: (mode?: "mini" | "expanded", sessionId?: string) =>
      ipcRenderer.invoke("podgents:live-stage:open", mode, sessionId) as Promise<DesktopLiveStageStatus>,
    hide: () => ipcRenderer.invoke("podgents:live-stage:hide") as Promise<DesktopLiveStageStatus>,
    captureDesktopFrame: () =>
      ipcRenderer.invoke("podgents:live-stage:capture-desktop") as Promise<DesktopFramePreview | null>,
    focusDesktopApp: () => ipcRenderer.invoke("podgents:live-stage:focus-desktop") as Promise<boolean>,
    approveForeground: (id?: string) =>
      ipcRenderer.invoke("podgents:live-stage:approve-foreground", id) as Promise<boolean>,
    denyForeground: (id?: string) =>
      ipcRenderer.invoke("podgents:live-stage:deny-foreground", id) as Promise<boolean>,
    reclaimForeground: () => ipcRenderer.invoke("podgents:live-stage:reclaim-foreground") as Promise<boolean>,
    onStatus: (callback: (status: DesktopLiveStageStatus) => void) => subscribe("podgents:live-stage:status", callback),
    onOpenTopic: (callback: (topicId: string) => void) => subscribe("podgents:live-stage:open-topic", callback),
  },
  virtualDesktop: {
    status: () => ipcRenderer.invoke("podgents:vdesktop:status"),
    updateConfig: (patch: Record<string, unknown>) => ipcRenderer.invoke("podgents:vdesktop:config", patch),
    setup: () => ipcRenderer.invoke("podgents:vdesktop:setup"),
    openDockerDownload: () => ipcRenderer.invoke("podgents:vdesktop:open-docker-download") as Promise<boolean>,
    prepare: (opts?: { pull?: boolean }) => ipcRenderer.invoke("podgents:vdesktop:prepare", opts),
    start: (opts?: { pull?: boolean }) => ipcRenderer.invoke("podgents:vdesktop:start", opts),
    stop: () => ipcRenderer.invoke("podgents:vdesktop:stop"),
    restart: (opts?: { pull?: boolean }) => ipcRenderer.invoke("podgents:vdesktop:restart", opts),
    reset: () => ipcRenderer.invoke("podgents:vdesktop:reset"),
    cancelPrepare: () => ipcRenderer.invoke("podgents:vdesktop:cancel-prepare") as Promise<boolean>,
    openInStage: (mode?: "mini" | "expanded") =>
      ipcRenderer.invoke("podgents:vdesktop:open-stage", mode) as Promise<DesktopLiveStageStatus>,
    onStatus: (callback: (status: unknown) => void) => subscribe("podgents:vdesktop:status", callback),
  },
});

interface WindowControlsOverlayRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

interface WindowControlsOverlayLike {
  visible?: boolean;
  getTitlebarAreaRect?: () => WindowControlsOverlayRect;
  addEventListener?: (type: string, listener: () => void) => void;
}

const CHROME_FALLBACK = {
  light: { bg: "#f6f8f5", surface: "#ffffff", symbol: "#4a5650" },
  dark: { bg: "#0c1714", surface: "#121f1b", symbol: "#b4c2bb" },
} as const;

const COMPACT_OVERLAY_HEIGHT = 36;
const DEFAULT_WIN_OVERLAY_WIDTH = 138;

function toHexColor(value: string, fallback: string): string {
  const trimmed = value.trim();
  if (/^#[0-9a-f]{6}$/i.test(trimmed)) return trimmed.toLowerCase();
  const shortHex = /^#([0-9a-f]{3})$/i.exec(trimmed);
  if (shortHex?.[1]) {
    const [r, g, b] = shortHex[1].split("");
    return `#${r}${r}${g}${g}${b}${b}`.toLowerCase();
  }
  const rgb = /^rgba?\(\s*(\d{1,3})\s*[,\s]\s*(\d{1,3})\s*[,\s]\s*(\d{1,3})/i.exec(trimmed);
  if (rgb) {
    const hex = [rgb[1], rgb[2], rgb[3]]
      .map((channel) => Math.max(0, Math.min(255, Number(channel))).toString(16).padStart(2, "0"))
      .join("");
    return `#${hex}`;
  }
  return fallback;
}

function isDarkDocument(): boolean {
  const attr = document.documentElement.getAttribute("data-theme");
  if (attr === "dark") return true;
  if (attr === "light") return false;
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function readChromePalette(): { bg: string; surface: string; symbol: string } {
  const fallback = isDarkDocument() ? CHROME_FALLBACK.dark : CHROME_FALLBACK.light;
  const styles = window.getComputedStyle(document.documentElement);
  return {
    bg: toHexColor(styles.getPropertyValue("--bg"), fallback.bg),
    surface: toHexColor(styles.getPropertyValue("--surface"), fallback.surface),
    symbol: toHexColor(styles.getPropertyValue("--ink-2"), fallback.symbol),
  };
}

function findVisibleWorkspaceHeader(): HTMLElement | null {
  const headers = Array.from(document.querySelectorAll<HTMLElement>('[data-slot="sidebar-inset"] > header'));
  for (const header of headers) {
    const rect = header.getBoundingClientRect();
    if (rect.height > 0 && window.getComputedStyle(header).display !== "none") {
      return header;
    }
  }
  return null;
}

function readWindowControlsOverlay(
  platform: string,
  targetHeight: number,
): { active: boolean; left: number; right: number; height: number } {
  const wco = (navigator as Navigator & { windowControlsOverlay?: WindowControlsOverlayLike }).windowControlsOverlay;
  if (wco) {
    if (!wco.visible) {
      return { active: false, left: 0, right: 0, height: 0 };
    }
    const rect = typeof wco.getTitlebarAreaRect === "function" ? wco.getTitlebarAreaRect() : null;
    if (rect && rect.width > 0 && rect.height > 0 && window.innerWidth > 0) {
      const left = Math.max(0, Math.round(rect.x));
      let right = Math.max(0, Math.round(window.innerWidth - (rect.x + rect.width)));
      const height = Math.max(28, Math.min(64, Math.round(rect.height)));
      if (platform === "win32" && left === 0 && right === 0) {
        right = DEFAULT_WIN_OVERLAY_WIDTH;
      }
      return { active: left > 0 || right > 0, left, right, height };
    }
    if (platform === "win32") {
      return { active: true, left: 0, right: DEFAULT_WIN_OVERLAY_WIDTH, height: targetHeight };
    }
    return { active: false, left: 0, right: 0, height: 0 };
  }
  if (platform === "win32") {
    return { active: true, left: 0, right: DEFAULT_WIN_OVERLAY_WIDTH, height: targetHeight };
  }
  return { active: false, left: 0, right: 0, height: 0 };
}

const HEADER_INTERACTIVE_SELECTOR =
  ':is(button, a, input, select, textarea, [role="button"], [role="tab"], [role="combobox"], [role="menuitem"], [data-bot-dock])';

const OVERLAY_NO_DRAG_SELECTORS = [
  '[data-slot="sheet-overlay"]',
  '[data-slot="sheet-content"]',
  '[data-slot="dialog-overlay"]',
  '[data-slot="dialog-content"]',
  '[data-slot="command-dialog-content"]',
  '[data-slot="popover-content"]',
  '[data-slot="dropdown-menu-content"]',
  '[data-slot="dropdown-menu-sub-content"]',
  '[data-slot="select-content"]',
  '[data-guide-overlay="true"]',
  '[data-sonner-toaster]',
  '[role="dialog"]',
  '[role="alertdialog"]',
  ".yarl__portal",
] as const;

/** Excludes floating overlays from underlying titlebar drag regions so their controls stay clickable. */
function buildOverlayNoDragCss(scope: string): string {
  return `${OVERLAY_NO_DRAG_SELECTORS.map((selector) => `${scope} ${selector}`).join(",\n")} {\n  -webkit-app-region: no-drag;\n}`;
}

/**
 * Integrates native window chrome into the web client across macOS, Windows, and Linux.
 * - macOS: hiddenInset traffic lights sit above the sidebar header; web headers supply drag regions.
 * - Windows/Linux: Window Controls Overlay integrates native caption buttons into the top bar,
 *   reserving clearance for controls, console canvas, auth headers, and right-side sheets.
 */
function installDesktopChrome(): void {
  const platform = info.platform;
  if (platform === "darwin") {
    const style = document.createElement("style");
    style.textContent = `
      @media (min-width: 760px) {
        html.podgents-desktop [data-slot="sidebar"] [data-sidebar="header"] { padding-top: 30px; -webkit-app-region: drag; }
        html.podgents-desktop [data-slot="sidebar"] [data-sidebar="header"] ${HEADER_INTERACTIVE_SELECTOR} { -webkit-app-region: no-drag; }
      }
      html.podgents-desktop [data-slot="sidebar-inset"] > header { -webkit-app-region: drag; }
      html.podgents-desktop [data-slot="sidebar-inset"] > header ${HEADER_INTERACTIVE_SELECTOR} { -webkit-app-region: no-drag; }
      ${buildOverlayNoDragCss("html.podgents-desktop")}
      html.podgents-desktop .podgents-drag-strip {
        position: fixed;
        inset: 0 0 auto 0;
        height: 22px;
        z-index: 35;
        -webkit-app-region: drag;
      }
    `;
    document.head.appendChild(style);
    document.documentElement.classList.add("podgents-desktop", "podgents-desktop-mac");

    const strip = document.createElement("div");
    strip.className = "podgents-drag-strip";
    document.body.appendChild(strip);

    let lastBg = "";
    let macStripScheduled = false;
    let macStripRaf: number | null = null;
    const syncMacStrip = () => {
      const nextHidden = Boolean(document.querySelector('[data-slot="sidebar"]') || findVisibleWorkspaceHeader());
      if (strip.hidden !== nextHidden) {
        strip.hidden = nextHidden;
      }
    };
    const scheduleMacStrip = () => {
      if (macStripScheduled) return;
      macStripScheduled = true;
      macStripRaf = window.requestAnimationFrame(() => {
        macStripScheduled = false;
        macStripRaf = null;
        syncMacStrip();
      });
    };
    const syncMacTheme = () => {
      const palette = readChromePalette();
      if (palette.bg !== lastBg) {
        lastBg = palette.bg;
        ipcRenderer.send("podgents:window:chrome", {
          color: palette.bg,
          symbolColor: palette.symbol,
          height: COMPACT_OVERLAY_HEIGHT,
          backgroundColor: palette.bg,
        });
      }
    };
    const macBodyObserver = new MutationObserver(scheduleMacStrip);
    macBodyObserver.observe(document.body, { childList: true, subtree: true });
    const macThemeObserver = new MutationObserver(syncMacTheme);
    macThemeObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    window.addEventListener("resize", scheduleMacStrip);
    window.addEventListener("load", syncMacTheme);
    window.matchMedia?.("(prefers-color-scheme: dark)").addEventListener?.("change", syncMacTheme);
    window.addEventListener("beforeunload", () => {
      if (macStripScheduled && macStripRaf !== null) {
        window.cancelAnimationFrame?.(macStripRaf);
      }
      macStripScheduled = false;
      macStripRaf = null;
      macBodyObserver.disconnect();
      macThemeObserver.disconnect();
    });
    syncMacStrip();
    syncMacTheme();
    return;
  }

  if (platform !== "win32" && platform !== "linux") return;

  const style = document.createElement("style");
  style.textContent = `
    html.podgents-desktop-wco [data-slot="sidebar"] [data-sidebar="header"] {
      -webkit-app-region: drag;
    }
    html.podgents-desktop-wco [data-slot="sidebar"] [data-sidebar="header"] ${HEADER_INTERACTIVE_SELECTOR} {
      -webkit-app-region: no-drag;
    }
    html.podgents-desktop-wco [data-slot="sidebar-inset"] > header {
      -webkit-app-region: drag;
    }
    html.podgents-desktop-wco [data-slot="sidebar-inset"] > header ${HEADER_INTERACTIVE_SELECTOR} {
      -webkit-app-region: no-drag;
    }
    ${buildOverlayNoDragCss("html.podgents-desktop-wco")}
    html.podgents-desktop-wco-right [data-slot="sidebar-inset"] > header {
      padding-right: calc(var(--podgents-wco-right, 138px) + 16px);
    }
    html.podgents-desktop-wco [data-slot="sidebar-inset"] > header [data-guide="topbar-search"] {
      width: clamp(180px, 24vw, 300px);
    }
    html.podgents-desktop-wco [data-slot="sidebar-inset"] > header [data-slot="breadcrumb-list"] {
      flex-wrap: nowrap;
      overflow: hidden;
    }
    @media (min-width: 761px) {
      html.podgents-desktop-wco-left [data-slot="sidebar"] [data-sidebar="header"] {
        padding-top: calc(var(--podgents-wco-height, 36px) + 8px);
      }
      html.podgents-desktop-wco-left [data-slot="sidebar-inset"] > header {
        padding-left: max(20px, calc(var(--podgents-wco-left, 0px) - 68px + 16px));
      }
    }
    html.podgents-desktop-wco.podgents-desktop-no-header [data-guide="console-canvas"] {
      padding-top: var(--podgents-wco-height, 36px);
    }
    html.podgents-desktop-wco [data-auth-topbar],
    html.podgents-desktop-wco:not(.podgents-desktop-has-sidebar) #root > div > header {
      padding-top: calc(var(--podgents-wco-height, 36px) + 10px);
    }
    html.podgents-desktop-wco-right:not(.podgents-desktop-no-header) [data-slot="sheet-overlay"],
    html.podgents-desktop-wco-right:not(.podgents-desktop-no-header) [data-slot="sheet-content"][data-side="right"] {
      top: max(var(--podgents-header-height, 56px), var(--podgents-wco-height, 55px));
    }
    html.podgents-desktop-wco-right:not(.podgents-desktop-no-header) [data-slot="sheet-content"][data-side="right"] {
      height: calc(100% - max(var(--podgents-header-height, 56px), var(--podgents-wco-height, 55px)));
    }
    html.podgents-desktop-wco-right.podgents-desktop-no-header [data-slot="sheet-overlay"],
    html.podgents-desktop-wco-right.podgents-desktop-no-header [data-slot="sheet-content"][data-side="right"] {
      top: var(--podgents-wco-height, 36px);
    }
    html.podgents-desktop-wco-right.podgents-desktop-no-header [data-slot="sheet-content"][data-side="right"] {
      height: calc(100% - var(--podgents-wco-height, 36px));
      border-top: 1px solid var(--line);
    }
    html.podgents-desktop-wco .podgents-drag-strip {
      position: fixed;
      top: 0;
      left: var(--podgents-wco-left, 0px);
      right: var(--podgents-wco-right, 0px);
      height: var(--podgents-wco-height, 36px);
      z-index: 35;
      -webkit-app-region: drag;
    }
    html.podgents-desktop-wco.podgents-desktop-has-sidebar .podgents-drag-strip {
      left: max(68px, var(--podgents-wco-left, 0px));
      z-index: 25;
    }
  `;
  document.head.appendChild(style);
  document.documentElement.classList.add(
    "podgents-desktop",
    platform === "win32" ? "podgents-desktop-win" : "podgents-desktop-linux",
  );

  const strip = document.createElement("div");
  strip.className = "podgents-drag-strip";
  document.body.appendChild(strip);

  let syncScheduled = false;
  let lastChromeKey = "";
  let lastVarsKey = "";

  const sync = () => {
    const root = document.documentElement;
    const hasSidebar = Boolean(document.querySelector('[data-slot="sidebar"]'));
    const visibleHeader = findVisibleWorkspaceHeader();
    const headerHeight = visibleHeader ? Math.round(visibleHeader.getBoundingClientRect().height) : 0;
    const targetHeight = headerHeight > 0
      ? Math.max(32, Math.min(64, headerHeight - 1))
      : COMPACT_OVERLAY_HEIGHT;
    const wco = readWindowControlsOverlay(platform, targetHeight);
    const effectiveHeight = wco.active ? wco.height || targetHeight : 0;

    root.classList.toggle("podgents-desktop-wco", wco.active);
    root.classList.toggle("podgents-desktop-wco-right", wco.active && wco.right > 0);
    root.classList.toggle("podgents-desktop-wco-left", wco.active && wco.left > 0);
    root.classList.toggle("podgents-desktop-has-sidebar", hasSidebar);
    root.classList.toggle("podgents-desktop-no-header", !visibleHeader);

    const varsKey = `${wco.left}|${wco.right}|${effectiveHeight}|${headerHeight}`;
    if (varsKey !== lastVarsKey) {
      lastVarsKey = varsKey;
      root.style.setProperty("--podgents-wco-left", `${wco.left}px`);
      root.style.setProperty("--podgents-wco-right", `${wco.right}px`);
      root.style.setProperty("--podgents-wco-height", `${effectiveHeight}px`);
      root.style.setProperty("--podgents-header-height", `${headerHeight}px`);
    }

    strip.hidden = !wco.active || Boolean(visibleHeader);

    const palette = readChromePalette();
    const color = visibleHeader ? palette.surface : palette.bg;
    const chromeKey = `${color}|${palette.symbol}|${targetHeight}|${palette.bg}`;
    if (chromeKey !== lastChromeKey) {
      lastChromeKey = chromeKey;
      ipcRenderer.send("podgents:window:chrome", {
        color,
        symbolColor: palette.symbol,
        height: targetHeight,
        backgroundColor: palette.bg,
      });
    }
  };

  const scheduleSync = () => {
    if (syncScheduled) return;
    syncScheduled = true;
    window.requestAnimationFrame(() => {
      syncScheduled = false;
      sync();
    });
  };

  new MutationObserver(scheduleSync).observe(document.body, { childList: true, subtree: true });
  new MutationObserver(scheduleSync).observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"],
  });
  window.addEventListener("resize", scheduleSync);
  window.addEventListener("hashchange", scheduleSync);
  window.addEventListener("load", scheduleSync);
  window.matchMedia?.("(prefers-color-scheme: dark)").addEventListener?.("change", scheduleSync);
  const wco = (navigator as Navigator & { windowControlsOverlay?: WindowControlsOverlayLike }).windowControlsOverlay;
  wco?.addEventListener?.("geometrychange", scheduleSync);
  sync();
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", installDesktopChrome, { once: true });
} else {
  installDesktopChrome();
}
