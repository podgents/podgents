import type { BrowserWindow } from "electron";

import type { ForegroundStageState } from "../foreground-gate";
import type { StageBoundsState, StagePresentation } from "../lib/store";
import type { DesktopPermissionState } from "../permissions";
import type { DesktopCapturePlan } from "../stage-capture";
import type { StageSession, StageSessionKind } from "../stage-watcher";

export type StageMode = "hidden" | "collapsed" | "mini" | "expanded";

export interface StageSessionSummary {
  id: string;
  kind: StageSessionKind;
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
  updatedAt: number;
}

export interface DesktopLiveStageStatus {
  enabled: boolean;
  visible: boolean;
  mode: StageMode;
  presentation: StagePresentation;
  sessionCount: number;
  activeSessionTitle?: string;
  activeSessionKind?: StageSessionKind;
  activeSessionTopicId?: string;
  activeSessionTopicTitle?: string;
  activeSessionAgentId?: string;
  activeSessionAgentName?: string;
  foregroundPending: boolean;
  foregroundActive: boolean;
  foreground?: ForegroundStageState | null;
  sessions: StageSessionSummary[];
  desktopCursorOverlay: boolean;
  supportsDesktopCursorOverlay: boolean;
  foregroundApprovalRequired: boolean;
}

export interface StageRenderState {
  mode: StageMode;
  presentation: StagePresentation;
  platform: NodeJS.Platform;
  locale: string;
  sessions: StageSession[];
  selectedSessionId: string | null;
  capturePlan: DesktopCapturePlan | null;
  foreground: ForegroundStageState | null;
}

export interface StageWindowControllerOptions {
  platform?: NodeJS.Platform;
  locale: () => string;
  initialEnabled: boolean;
  initialPresentation?: StagePresentation;
  initialDesktopCursorOverlay: boolean;
  initialForegroundApprovalRequired?: boolean;
  initialBounds?: StageBoundsState;
  getHostWindow?: () => BrowserWindow | null;
  agentDesktopBinary: string;
  agentDesktopHome: string;
  /** Supplies the loopback bearer token for the isolated Linux virtual desktop stream. */
  getVirtualDesktopStreamAuth?: () => { port: number; token: string } | null;
  getScreenRecordingState: () => Promise<DesktopPermissionState>;
  requestScreenRecordingPermission: () => Promise<void>;
  onSavePreferences: (patch: {
    liveStageEnabled?: boolean;
    liveStagePresentation?: StagePresentation;
    desktopCursorOverlay?: boolean;
    foregroundApprovalRequired?: boolean;
    stageBounds?: StageBoundsState;
  }) => void;
  onDesktopCursorOverlayChange: (enabled: boolean) => void;
  onForegroundApprovalChange?: (required: boolean) => void;
  onApproveForeground?: (id?: string) => Promise<boolean>;
  onDenyForeground?: (id?: string) => boolean;
  onReclaimForeground?: () => Promise<boolean>;
  onForegroundPromptHover?: (hovered: boolean) => void;
  onOpenTopic?: (topicId: string) => void;
  extraExcludedMediaSourceIds?: () => Iterable<string>;
  onStatusChange: (status: DesktopLiveStageStatus) => void;
}

export const STAGE_SESSION_PARTITION = "podgents-live-stage";
