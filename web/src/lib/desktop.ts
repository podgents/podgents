/** Bridge types and capability guards exposed by the Electron desktop shell. */
export interface PodGentsDesktopBridge {
  version: string; platform: string; checkForUpdates: () => Promise<void>;
  localRuntime?: LocalRuntimeBridge; notifications?: DesktopNotificationBridge; permissions?: DesktopPermissionsBridge;
  updates?: DesktopUpdatesBridge; window?: DesktopWindowBridge; liveStage?: DesktopLiveStageBridge;
  virtualDesktop?: DesktopVirtualDesktopBridge; onOpenSettings?: (listener: () => void) => () => void;
}
export type DesktopLiveStageMode = "hidden" | "collapsed" | "mini" | "expanded";
export type DesktopLiveStagePresentation = "embedded" | "floating";
export type DesktopLiveStageSessionKind = "browser" | "desktop" | "virtual";
export type StageDisplayMode = "embedded" | "window";
export interface DesktopLiveStageSessionSummary { id: string; kind: DesktopLiveStageSessionKind; title: string; active: boolean; sessionName?: string; url?: string; appName?: string; windowTitle?: string; lastCommand?: string; status?: "running" | "idle" | "error"; recentActions?: string[]; topicId?: string; topicTitle?: string; agentId?: string; agentName?: string; updatedAt?: number }
export type DesktopStageSessionSummary = DesktopLiveStageSessionSummary;
interface DesktopForegroundCommon { appName: string; windowId?: string; windowTitle?: string; reason?: string; command?: string; agentId?: string; agentName?: string; topicId?: string; topicTitle?: string; previousApp?: string; expiresAt: number; queuedCount: number }
export type DesktopForegroundState =
  | (DesktopForegroundCommon & { kind: "pending"; id: string; requestedAt: number })
  | (DesktopForegroundCommon & { kind: "active"; leaseId: string; previousWindowTitle?: string; approvedAt: number; actionAt?: number })
  | { kind: "notice"; outcome: "restored" | "reclaimed" | "denied" | "expired"; appName: string; previousApp?: string; agentId?: string; agentName?: string; topicId?: string; at: number };
export interface DesktopLiveStageStatus { enabled: boolean; visible: boolean; mode: DesktopLiveStageMode; presentation?: DesktopLiveStagePresentation; sessionCount: number; activeSessionTitle?: string; activeSessionKind?: DesktopLiveStageSessionKind; activeSessionTopicId?: string; activeSessionTopicTitle?: string; activeSessionAgentId?: string; activeSessionAgentName?: string; foregroundPending?: boolean; foregroundActive?: boolean; foreground?: DesktopForegroundState | null; sessions?: DesktopLiveStageSessionSummary[]; desktopCursorOverlay: boolean; supportsDesktopCursorOverlay: boolean; foregroundApprovalRequired?: boolean }
export interface DesktopLiveStageBridge {
  status: () => Promise<DesktopLiveStageStatus>; setEnabled: (enabled: boolean) => Promise<DesktopLiveStageStatus>; setPresentation?: (p: DesktopLiveStagePresentation) => Promise<DesktopLiveStageStatus>;
  selectSession?: (id: string) => Promise<DesktopLiveStageStatus>; setDesktopCursorOverlay: (enabled: boolean) => Promise<DesktopLiveStageStatus>; setForegroundApprovalRequired?: (req: boolean) => Promise<DesktopLiveStageStatus>;
  approveForeground?: (id?: string) => Promise<boolean>; denyForeground?: (id?: string) => Promise<boolean>; reclaimForeground?: () => Promise<boolean>;
  open: (mode?: "mini" | "expanded", sessionId?: string) => Promise<DesktopLiveStageStatus>; hide: () => Promise<DesktopLiveStageStatus>;
  onStatus?: (l: (s: DesktopLiveStageStatus) => void) => () => void; onOpenTopic?: (l: (topicId: string) => void) => () => void;
}
export type VirtualDesktopState = "off" | "preparing" | "starting" | "running" | "sleeping" | "error" | "unavailable";
export type VirtualDesktopBackend = "auto" | "xvfb" | "boxlite" | "docker";
export type VirtualDesktopProfile = "light" | "standard" | "plus";
export interface VirtualDesktopStatus { enabled: boolean; state: VirtualDesktopState; backend?: string; preferred_backend?: VirtualDesktopBackend; supported_backends?: string[]; resolution?: string; profile?: VirtualDesktopProfile; idle_sleep_minutes?: number; mount_workspace?: boolean; image?: string; running_image?: string; image_digest?: string; progress?: number; progress_phase?: string; can_setup?: boolean; error_reason?: string }
export interface VirtualDesktopConfigPatch { enabled?: boolean; backend?: VirtualDesktopBackend; resolution?: string; profile?: VirtualDesktopProfile; idle_sleep_minutes?: number; mount_workspace?: boolean; image?: string }
export interface VirtualDesktopActionOptions { pull?: boolean }
export interface DesktopVirtualDesktopBridge {
  status: () => Promise<VirtualDesktopStatus>; updateConfig: (patch: VirtualDesktopConfigPatch) => Promise<VirtualDesktopStatus>; setup?: () => Promise<VirtualDesktopStatus>; openDockerDownload?: () => Promise<boolean>;
  prepare?: (o?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>; start: (o?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>; stop: () => Promise<VirtualDesktopStatus>;
  restart: (o?: VirtualDesktopActionOptions) => Promise<VirtualDesktopStatus>; reset: () => Promise<VirtualDesktopStatus>; cancelPrepare: () => Promise<boolean>;
  openInStage: (mode?: "mini" | "expanded") => Promise<DesktopLiveStageStatus>; onStatus?: (l: (s: VirtualDesktopStatus) => void) => () => void;
}
export interface DesktopNotificationPayload { id: string; title: string; body: string; link: string; workspaceId: string }
export interface DesktopNotificationShowResult { ok: boolean; error?: string }
export interface DesktopNotificationBridge { show: (n: DesktopNotificationPayload) => Promise<boolean>; test?: (n?: Partial<DesktopNotificationPayload>) => Promise<DesktopNotificationShowResult>; onOpen: (h: (n: DesktopNotificationPayload) => void) => () => void }
export type DesktopPermissionId = "notifications" | "accessibility" | "screen_recording";
export type DesktopPermissionState = "granted" | "prompt" | "denied" | "unsupported";
export interface DesktopPermissionItem { id: DesktopPermissionId; state: DesktopPermissionState; canRequest: boolean; canOpenSettings: boolean; error?: string }
export interface DesktopPermissionsSnapshot { platform: string; onboardingCompleted: boolean; items: DesktopPermissionItem[] }
export interface DesktopPermissionActionResult { snapshot: DesktopPermissionsSnapshot; needsSettings: boolean; error?: string }
export interface DesktopPermissionsBridge { status: () => Promise<DesktopPermissionsSnapshot>; request: (id: DesktopPermissionId) => Promise<DesktopPermissionActionResult>; openSettings: (id: DesktopPermissionId) => Promise<boolean>; completeOnboarding: () => Promise<DesktopPermissionsSnapshot>; onStatus?: (l: (s: DesktopPermissionsSnapshot) => void) => () => void }
export type AppUpdatePhase = "idle" | "checking" | "available" | "applying" | "applied" | "downloading" | "downloaded" | "not-available" | "unsupported" | "error";
export type AppUpdateStep = "download" | "pull" | "deps" | "build" | "install" | "done";
export interface AppUpdateState { phase: AppUpdatePhase; currentVersion: string; version?: string; releaseNotes?: string; releaseDate?: string; percent?: number; transferred?: number; total?: number; bytesPerSecond?: number; requestId: number; manual: boolean; message?: string; unsupportedReason?: "unpackaged" | "linux_non_appimage" | "unsigned_mac"; install?: "in-app" | "script"; scriptKind?: "install" | "rebuild"; updateCommand?: string; canApply?: boolean; step?: AppUpdateStep; log?: string }
export interface DesktopUpdatesBridge { state: () => Promise<AppUpdateState>; check: () => Promise<AppUpdateState>; download: () => Promise<AppUpdateState>; install: () => Promise<void>; apply?: () => Promise<AppUpdateState>; cancel?: () => Promise<AppUpdateState>; getAutoUpdate: () => Promise<boolean>; setAutoUpdate: (enabled: boolean) => Promise<boolean>; onState: (l: (s: AppUpdateState) => void) => () => void }
export interface DesktopWindowBridge { getCloseToBackground: () => Promise<boolean>; setCloseToBackground: (enabled: boolean) => Promise<boolean> }
export interface LocalRuntimeError { reason: string; detail?: string; holder?: { pid?: number; version?: string; dataDir?: string } }
export interface LocalRuntimeStatus { state: "unavailable" | "idle" | "enrolled"; serverUrl?: string; machineId?: string; deviceId?: string; machineIds?: Record<string, string>; workspaces?: string[]; owners?: Record<string, string>; standaloneWorkspaces?: string[]; version?: string; piVersion?: string; error?: LocalRuntimeError }
export interface StopStandaloneResult { outcome: "stopped" | "kept_for_other_workspaces" | "not_found" | "manual_required"; otherWorkspaces?: number; command?: string; detail?: string }
export interface LocalRuntimeSettings { capacity: number; runTimeoutMinutes: number; idleTimeoutMinutes: number }
export interface LocalRuntimeBridge { status: () => Promise<LocalRuntimeStatus>; enable: (input: { serverUrl: string; token: string; workspaceId: string; userId: string }) => Promise<LocalRuntimeStatus>; disable?: (wsId: string) => Promise<LocalRuntimeStatus>; keepStandalone?: (wsId: string) => Promise<LocalRuntimeStatus>; stopStandalone?: (wsId: string) => Promise<StopStandaloneResult>; onStatus?: (l: (s: LocalRuntimeStatus) => void) => () => void; settings?: () => Promise<LocalRuntimeSettings>; saveSettings?: (input: LocalRuntimeSettings) => Promise<LocalRuntimeSettings> }

const rawBridge = () => (typeof window !== "undefined" ? (window as Window & { podgentsDesktop?: PodGentsDesktopBridge }).podgentsDesktop : undefined);
function subBridge<K extends keyof PodGentsDesktopBridge>(key: K, methods: string[]): NonNullable<PodGentsDesktopBridge[K]> | null {
  const sub = rawBridge()?.[key] as Record<string, unknown> | undefined;
  return sub && methods.every((m) => typeof sub[m] === "function") ? (sub as unknown as NonNullable<PodGentsDesktopBridge[K]>) : null;
}
export function desktopBridge(): PodGentsDesktopBridge | null { const b = rawBridge(); return b && typeof b.version === "string" && typeof b.checkForUpdates === "function" ? b : null; }
export const localRuntimeBridge = (): LocalRuntimeBridge | null => subBridge("localRuntime", ["status", "enable"]);
export const desktopNotificationBridge = (): DesktopNotificationBridge | null => subBridge("notifications", ["show", "onOpen"]);
export const desktopPermissionsBridge = (): DesktopPermissionsBridge | null => subBridge("permissions", ["status", "request", "openSettings"]);
export const desktopLiveStageBridge = (): DesktopLiveStageBridge | null => subBridge("liveStage", ["status", "setEnabled"]);
export const desktopVirtualDesktopBridge = (): DesktopVirtualDesktopBridge | null => subBridge("virtualDesktop", ["status", "updateConfig"]);
