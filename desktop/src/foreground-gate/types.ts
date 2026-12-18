import type { DesktopWindowTarget } from "../stage-capture";

export type ForegroundNoticeOutcome = "restored" | "reclaimed" | "denied" | "expired";

export type ForegroundStageState =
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
      outcome: ForegroundNoticeOutcome;
      appName: string;
      previousApp?: string;
      agentId?: string;
      agentName?: string;
      topicId?: string;
      at: number;
    };

export interface ForegroundAcquireInput {
  app?: string;
  windowId?: string;
  windowTitle?: string;
  reason?: string;
  command?: string;
  ownerId?: string;
  agentId?: string;
  agentName?: string;
  topicId?: string;
  topicTitle?: string;
  timeoutMs?: number;
  ttlMs?: number;
}

export type ForegroundAcquireResult =
  | {
      ok: true;
      status: "approved";
      lease_id: string;
      reused?: boolean;
      target_app: string;
      window_id?: string;
      previous_app?: string;
      focused: boolean;
      expires_at: number;
    }
  | {
      ok: false;
      status: "denied" | "timeout" | "cancelled";
      code: "FOREGROUND_DENIED" | "FOREGROUND_TIMEOUT" | "FOREGROUND_CANCELLED";
      message: string;
    };

export interface ForegroundReleaseResult {
  ok: true;
  status: "released" | "not_found";
  restored: boolean;
  previous_app?: string;
}

export interface ForegroundCheckResult {
  ok: boolean;
  active: boolean;
  revoked: boolean;
  lease_id?: string;
  target_app?: string;
  expires_at?: number;
}

export interface ForegroundCheckInput {
  leaseId?: string;
  ownerId?: string;
  app?: string;
  windowId?: string;
  windowTitle?: string;
  command?: string;
  reason?: string;
  heartbeat?: boolean;
}

export interface ForegroundBridgeCredentials {
  url: string;
  token: string;
}

export interface ForegroundGateOptions {
  initialRequireApproval?: boolean;
  captureFocusedWindow: () => Promise<DesktopWindowTarget | null>;
  focusWindow: (target: DesktopWindowTarget) => Promise<boolean>;
  resolveFallbackTarget?: () => DesktopWindowTarget | null;
  onStateChange?: (state: ForegroundStageState | null) => void;
  now?: () => number;
  pendingPollMs?: number;
  noticeDurationMs?: number;
}

export interface PendingEntry {
  id: string;
  target: DesktopWindowTarget;
  reason?: string;
  command?: string;
  ownerId?: string;
  agentId?: string;
  agentName?: string;
  topicId?: string;
  topicTitle?: string;
  ttlMs: number;
  timeoutMs: number;
  requestedAt: number;
  expiresAt: number;
  previousWindow: DesktopWindowTarget | null;
  inheritedPrevious: DesktopWindowTarget | null;
  timer: ReturnType<typeof setTimeout> | null;
  resolve: (result: ForegroundAcquireResult) => void;
  settled: boolean;
}

export interface ActiveLease {
  leaseId: string;
  target: DesktopWindowTarget;
  reason?: string;
  command?: string;
  ownerId?: string;
  agentId?: string;
  agentName?: string;
  topicId?: string;
  topicTitle?: string;
  previousWindow: DesktopWindowTarget | null;
  approvedAt: number;
  actionAt: number;
  expiresAt: number;
  ttlMs: number;
  timer: ReturnType<typeof setTimeout> | null;
}

export const DEFAULT_APPROVAL_TIMEOUT_MS = 120_000;
export const MIN_APPROVAL_TIMEOUT_MS = 5_000;
export const MAX_APPROVAL_TIMEOUT_MS = 300_000;
export const DEFAULT_LEASE_TTL_MS = 90_000;
export const MIN_LEASE_TTL_MS = 10_000;
export const MAX_LEASE_TTL_MS = 300_000;
export const DEFAULT_PENDING_POLL_MS = 1_200;
export const DEFAULT_NOTICE_DURATION_MS = 2_800;
export const MAX_REQUEST_BODY_BYTES = 32 * 1024;
export const MAX_REVOKED_HISTORY = 128;
