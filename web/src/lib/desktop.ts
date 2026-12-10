/**
 * Bridge exposed by the Electron shell. The web build stays identical; platform-specific actions
 * only appear when the app runs inside the desktop shell.
 */
export interface PodGentsDesktopBridge {
  version: string;
  platform: string;
  checkForUpdates: () => Promise<void>;
  localRuntime?: LocalRuntimeBridge;
  notifications?: DesktopNotificationBridge;
  permissions?: DesktopPermissionsBridge;
  updates?: DesktopUpdatesBridge;
  liveStage?: DesktopLiveStageBridge;
  virtualDesktop?: DesktopVirtualDesktopBridge;
  /** Native menu "Settings" asks the web client to open its own settings page. */
  onOpenSettings?: (listener: () => void) => () => void;
}

export type DesktopLiveStageMode = "hidden" | "collapsed" | "mini" | "expanded";
export type DesktopLiveStagePresentation = "embedded" | "floating";
export type DesktopLiveStageSessionKind = "browser" | "desktop" | "virtual";
export type StageDisplayMode = "embedded" | "window";

export interface DesktopLiveStageSessionSummary {
  id: string;
  kind: DesktopLiveStageSessionKind;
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

export type DesktopStageSessionSummary = DesktopLiveStageSessionSummary;

export interface DesktopLiveStageEmbeddedBounds {
  x: number;
  y: number;
  width: number;
  height: number;
  visible: boolean;
}

export interface DesktopFramePreview {
  data: string;
  contentType: string;
  width: number;
  height: number;
  title?: string;
  appName?: string;
}

export type DesktopForegroundState =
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

export interface DesktopLiveStageStatus {
  enabled: boolean;
  visible: boolean;
  mode: DesktopLiveStageMode;
  presentation?: DesktopLiveStagePresentation;
  sessionCount: number;
  activeSessionTitle?: string;
  activeSessionKind?: DesktopLiveStageSessionKind;
  activeSessionTopicId?: string;
  activeSessionTopicTitle?: string;
  activeSessionAgentId?: string;
  activeSessionAgentName?: string;
  foregroundPending?: boolean;
  foregroundActive?: boolean;
  foreground?: DesktopForegroundState | null;
  sessions?: DesktopLiveStageSessionSummary[];
  desktopCursorOverlay: boolean;
  supportsDesktopCursorOverlay: boolean;
  foregroundApprovalRequired?: boolean;
}

/** Live stage controls exposed by the desktop shell (embedded and floating presentations). */
export interface DesktopLiveStageBridge {
  status: () => Promise<DesktopLiveStageStatus>;
  setEnabled: (enabled: boolean) => Promise<DesktopLiveStageStatus>;
  setPresentation?: (presentation: DesktopLiveStagePresentation) => Promise<DesktopLiveStageStatus>;
  setEmbeddedBounds?: (bounds: DesktopLiveStageEmbeddedBounds | null) => Promise<boolean>;
  selectSession?: (sessionId: string) => Promise<DesktopLiveStageStatus>;
  setDesktopCursorOverlay: (enabled: boolean) => Promise<DesktopLiveStageStatus>;
  setForegroundApprovalRequired?: (required: boolean) => Promise<DesktopLiveStageStatus>;
  approveForeground?: (id?: string) => Promise<boolean>;
  denyForeground?: (id?: string) => Promise<boolean>;
  reclaimForeground?: () => Promise<boolean>;
  open: (mode?: "mini" | "expanded", sessionId?: string) => Promise<DesktopLiveStageStatus>;
  hide: () => Promise<DesktopLiveStageStatus>;
  captureDesktopFrame?: () => Promise<DesktopFramePreview | null>;
  focusDesktopApp?: () => Promise<boolean>;
  onStatus?: (listener: (status: DesktopLiveStageStatus) => void) => () => void;
  onOpenTopic?: (listener: (topicId: string) => void) => () => void;
}

export type VirtualDesktopState =
  | "off"
  | "preparing"
  | "starting"
  | "running"
  | "sleeping"
  | "error"
  | "unavailable";

export type VirtualDesktopBackend = "auto" | "xvfb" | "boxlite" | "docker";
export type VirtualDesktopProfile = "light" | "standard" | "plus";

export interface VirtualDesktopStatus {
  enabled: boolean;
  state: VirtualDesktopState;
  backend?: string;
  preferred_backend?: VirtualDesktopBackend;
  supported_backends?: string[];
  resolution?: string;
  profile?: VirtualDesktopProfile;
  idle_sleep_minutes?: number;
  mount_workspace?: boolean;
  image?: string;
  running_image?: string;
  image_digest?: string;
  progress?: number;
  progress_phase?: string;
  can_setup?: boolean;
  error_reason?: string;
}

export interface VirtualDesktopConfigPatch {
  enabled?: boolean;
  backend?: VirtualDesktopBackend;
  resolution?: string;
  profile?: VirtualDesktopProfile;
  idle_sleep_minutes?: number;
  mount_workspace?: boolean;
  image?: string;
}

export interface VirtualDesktopActionOptions {
  pull?: boolean;
}

/** Optional isolated Linux virtual desktop lifecycle and settings exposed by the desktop shell. */
export interface DesktopVirtualDesktopBridge {
  status: () => Promise<VirtualDesktopStatus>;
  updateConfig: (patch: VirtualDesktopConfigPatch) => Promise<VirtualDesktopStatus>;
  /** Automatically installs, upgrades, starts, or repairs local Docker prerequisites. */
  setup?: () => Promise<VirtualDesktopStatus>;
  /** Opens the official Docker Desktop download page in the system browser. */
  openDockerDownload?: () => Promise<boolean>;
  /** Pulls or refreshes the configured virtual desktop image without starting an idle desktop. */
  prepare?: (options?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>;
  start: (options?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>;
  stop: () => Promise<VirtualDesktopStatus>;
  restart: (options?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>;
  reset: () => Promise<VirtualDesktopStatus>;
  cancelPrepare: () => Promise<boolean>;
  openInStage: (mode?: "mini" | "expanded") => Promise<DesktopLiveStageStatus>;
  onStatus?: (listener: (status: VirtualDesktopStatus) => void) => () => void;
}

export interface DesktopNotificationPayload {
  id: string;
  title: string;
  body: string;
  link: string;
  workspaceId: string;
}

export interface DesktopNotificationShowResult {
  ok: boolean;
  error?: string;
}

/** System notification requests handled by the Electron main process. */
export interface DesktopNotificationBridge {
  show: (notification: DesktopNotificationPayload) => Promise<boolean>;
  test?: (notification?: Partial<DesktopNotificationPayload>) => Promise<DesktopNotificationShowResult>;
  onOpen: (handler: (notification: DesktopNotificationPayload) => void) => () => void;
}

export type DesktopPermissionId = "notifications" | "accessibility" | "screen_recording";
export type DesktopPermissionState = "granted" | "prompt" | "denied" | "unsupported";

export interface DesktopPermissionItem {
  id: DesktopPermissionId;
  state: DesktopPermissionState;
  canRequest: boolean;
  canOpenSettings: boolean;
  error?: string;
}

export interface DesktopPermissionsSnapshot {
  platform: string;
  onboardingCompleted: boolean;
  items: DesktopPermissionItem[];
}

export interface DesktopPermissionActionResult {
  snapshot: DesktopPermissionsSnapshot;
  needsSettings: boolean;
  error?: string;
}

/** Unified OS permission checks and System Settings links exposed by the desktop shell. */
export interface DesktopPermissionsBridge {
  status: () => Promise<DesktopPermissionsSnapshot>;
  request: (id: DesktopPermissionId) => Promise<DesktopPermissionActionResult>;
  openSettings: (id: DesktopPermissionId) => Promise<boolean>;
  completeOnboarding: () => Promise<DesktopPermissionsSnapshot>;
  onStatus?: (listener: (snapshot: DesktopPermissionsSnapshot) => void) => () => void;
}

export function desktopBridge(): PodGentsDesktopBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  return bridge && typeof bridge.version === "string" && typeof bridge.checkForUpdates === "function" ? bridge : null;
}

export type AppUpdatePhase =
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

/** Phases an unsigned build reports while it downloads or rebuilds itself. */
export type AppUpdateStep = "download" | "pull" | "deps" | "build" | "install" | "done";

export interface AppUpdateState {
  phase: AppUpdatePhase;
  currentVersion: string;
  version?: string;
  releaseNotes?: string;
  releaseDate?: string;
  percent?: number;
  transferred?: number;
  total?: number;
  bytesPerSecond?: number;
  /** Increments for each user-triggered check so the renderer can reopen on a new request. */
  requestId: number;
  /** True when the check came from the user rather than a background interval. */
  manual: boolean;
  message?: string;
  unsupportedReason?: "unpackaged" | "linux_non_appimage" | "unsigned_mac";
  /** How the newer version installs: through the feed, or by an unsigned macOS script flow. */
  install?: "in-app" | "script";
  /** Distinguishes release-feed installation from local checkout rebuilds. */
  scriptKind?: "install" | "rebuild";
  /** Copy-ready terminal command for manual installation when in-app script execution cannot run. */
  updateCommand?: string;
  /** True when the shell can run the scripted install or rebuild in the background. */
  canApply?: boolean;
  /** Phase of the background rebuild, reported while `install` is "script". */
  step?: AppUpdateStep;
  /** Trailing output of a failed rebuild. */
  log?: string;
}

export interface DesktopUpdatesBridge {
  state: () => Promise<AppUpdateState>;
  check: () => Promise<AppUpdateState>;
  download: () => Promise<AppUpdateState>;
  install: () => Promise<void>;
  /** Rebuilds an unsigned build from its checkout and restarts the app. */
  apply?: () => Promise<AppUpdateState>;
  cancel?: () => Promise<AppUpdateState>;
  getAutoUpdate: () => Promise<boolean>;
  setAutoUpdate: (enabled: boolean) => Promise<boolean>;
  onState: (listener: (state: AppUpdateState) => void) => () => void;
}

/** Failure reported by the shell when the bundled Daemon cannot run on this computer. */
export interface LocalRuntimeError {
  reason: string;
  detail?: string;
  /** Process holding the single-instance lock allowed for one computer. */
  holder?: { pid?: number; version?: string; dataDir?: string };
}

/** State of the Pi runtime shipped with the desktop app, as reported by the shell. */
export interface LocalRuntimeStatus {
  state: "unavailable" | "idle" | "enrolled";
  serverUrl?: string;
  machineId?: string;
  /** Hardware identity hash reported by the bundled Daemon for this computer. */
  deviceId?: string;
  /** Machine ID registered locally for each workspace. */
  machineIds?: Record<string, string>;
  /** Workspaces already enrolled on this computer; a second workspace enrolls on its own. */
  workspaces?: string[];
  /** Account that enrolled each workspace, so switching accounts enrolls the new one. */
  owners?: Record<string, string>;
  /** Workspaces where the user chose to keep using a standalone Daemon instead of enrolling. */
  standaloneWorkspaces?: string[];
  version?: string;
  /** Pinned Pi version bundled inside this desktop build. */
  piVersion?: string;
  /** Set while the Daemon cannot run, so the settings page explains why the device is offline. */
  error?: LocalRuntimeError;
}

/** Result of stopping or cleaning up a local standalone Daemon after switching a workspace to desktop. */
export interface StopStandaloneResult {
  outcome: "stopped" | "kept_for_other_workspaces" | "not_found" | "manual_required";
  otherWorkspaces?: number;
  command?: string;
  detail?: string;
}

/** Daemon limits the desktop shell stores in its own configuration file. */
export interface LocalRuntimeSettings {
  /** Agent runs this computer executes at the same time. */
  capacity: number;
  /** Hard limit for a single run in minutes; 0 means no limit. */
  runTimeoutMinutes: number;
  /** A run stops after this many minutes without output; 0 disables the fallback. */
  idleTimeoutMinutes: number;
}

/**
 * Local runtime controls. Present only when the page runs inside the desktop shell: a browser
 * cannot start a process on the user's computer, so the web build never shows the runtime.
 */
export interface LocalRuntimeBridge {
  status: () => Promise<LocalRuntimeStatus>;
  enable: (input: {
    serverUrl: string;
    token: string;
    workspaceId: string;
    userId: string;
  }) => Promise<LocalRuntimeStatus>;
  /** Disconnects a single workspace locally; absent in older shells. */
  disable?: (workspaceId: string) => Promise<LocalRuntimeStatus>;
  /** Records that a workspace should keep using an existing standalone Daemon; absent in older shells. */
  keepStandalone?: (workspaceId: string) => Promise<LocalRuntimeStatus>;
  /** Unenrolls and stops an unused standalone Daemon after switching a workspace to desktop; absent in older shells. */
  stopStandalone?: (workspaceId: string) => Promise<StopStandaloneResult>;
  /** Live updates when the shell enrolls, disconnects, or notices a revoked registration. */
  onStatus?: (listener: (status: LocalRuntimeStatus) => void) => () => void;
  /** Missing in shells that predate the settings page. */
  settings?: () => Promise<LocalRuntimeSettings>;
  saveSettings?: (input: LocalRuntimeSettings) => Promise<LocalRuntimeSettings>;
}

export function localRuntimeBridge(): LocalRuntimeBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  const runtime = bridge?.localRuntime;
  return runtime && typeof runtime.status === "function" && typeof runtime.enable === "function" ? runtime : null;
}

export function desktopNotificationBridge(): DesktopNotificationBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  const notifications = bridge?.notifications;
  return notifications && typeof notifications.show === "function" && typeof notifications.onOpen === "function"
    ? notifications
    : null;
}

export function desktopPermissionsBridge(): DesktopPermissionsBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  const permissions = bridge?.permissions;
  return permissions &&
    typeof permissions.status === "function" &&
    typeof permissions.request === "function" &&
    typeof permissions.openSettings === "function"
    ? permissions
    : null;
}

export function desktopLiveStageBridge(): DesktopLiveStageBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  const liveStage = bridge?.liveStage;
  return liveStage && typeof liveStage.status === "function" && typeof liveStage.setEnabled === "function"
    ? liveStage
    : null;
}

export function desktopVirtualDesktopBridge(): DesktopVirtualDesktopBridge | null {
  if (typeof window === "undefined") return null;
  const bridge = (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop;
  const vd = bridge?.virtualDesktop;
  return vd && typeof vd.status === "function" && typeof vd.updateConfig === "function" ? vd : null;
}
