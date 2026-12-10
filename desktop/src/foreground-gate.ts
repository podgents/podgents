import crypto from "node:crypto";
import http from "node:http";

import { extractNumericWindowId, type DesktopWindowTarget } from "./stage-capture";

/**
 * Local loopback approval gate for foreground desktop operations.
 * Coordinates non-intrusive user consent before an agent focuses or sends physical input to a
 * native application window, remembers the user's previous active window, and restores focus when
 * the operation finishes, expires, or is reclaimed by the user.
 */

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

interface PendingEntry {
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

interface ActiveLease {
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

const DEFAULT_APPROVAL_TIMEOUT_MS = 120_000;
const MIN_APPROVAL_TIMEOUT_MS = 5_000;
const MAX_APPROVAL_TIMEOUT_MS = 300_000;
const DEFAULT_LEASE_TTL_MS = 90_000;
const MIN_LEASE_TTL_MS = 10_000;
const MAX_LEASE_TTL_MS = 300_000;
const DEFAULT_PENDING_POLL_MS = 1_200;
const DEFAULT_NOTICE_DURATION_MS = 2_800;
const MAX_REQUEST_BODY_BYTES = 32 * 1024;
const MAX_REVOKED_HISTORY = 128;

export class ForegroundGate {
  private readonly opts: ForegroundGateOptions;
  private readonly now: () => number;
  private readonly pendingPollMs: number;
  private readonly noticeDurationMs: number;
  private readonly token: string;

  private requireApproval: boolean;
  private server: http.Server | null = null;
  private baseUrl: string | null = null;
  private active: ActiveLease | null = null;
  private currentPending: PendingEntry | null = null;
  private readonly queue: PendingEntry[] = [];
  private readonly revokedLeases: string[] = [];
  private readonly revokedOwners: string[] = [];
  private notice: Extract<ForegroundStageState, { kind: "notice" }> | null = null;
  private noticeTimer: ReturnType<typeof setTimeout> | null = null;
  private pendingPollTimer: ReturnType<typeof setInterval> | null = null;
  private pendingPollInFlight = false;
  private promptHovered = false;
  private disposed = false;

  constructor(options: ForegroundGateOptions) {
    this.opts = options;
    this.now = options.now ?? Date.now;
    this.pendingPollMs = options.pendingPollMs ?? DEFAULT_PENDING_POLL_MS;
    this.noticeDurationMs = options.noticeDurationMs ?? DEFAULT_NOTICE_DURATION_MS;
    this.requireApproval = options.initialRequireApproval !== false;
    this.token = crypto.randomBytes(32).toString("hex");
  }

  /** Reports whether user approval is required before switching foreground focus. */
  isApprovalRequired(): boolean {
    return this.requireApproval;
  }

  /** Updates whether foreground requests prompt the user or switch immediately with auto-restore. */
  setApprovalRequired(required: boolean): boolean {
    this.requireApproval = required === true;
    return this.requireApproval;
  }

  /** Pauses background window sampling while the pointer hovers the approval prompt. */
  setPromptHovered(hovered: boolean): void {
    this.promptHovered = hovered === true;
  }

  /** Returns the current loopback URL and bearer token once started. */
  credentials(): ForegroundBridgeCredentials | null {
    if (!this.baseUrl) return null;
    return { url: this.baseUrl, token: this.token };
  }

  /** Returns the current foreground state projected into the live stage, shield, and conversation stream. */
  stageState(): ForegroundStageState | null {
    if (this.currentPending) {
      const p = this.currentPending;
      return {
        kind: "pending",
        id: p.id,
        appName: p.target.appName,
        ...(p.target.windowId ? { windowId: p.target.windowId } : {}),
        ...(p.target.windowTitle ? { windowTitle: p.target.windowTitle } : {}),
        ...(p.reason ? { reason: p.reason } : {}),
        ...(p.command ? { command: p.command } : {}),
        ...(p.agentId ? { agentId: p.agentId } : {}),
        ...(p.agentName ? { agentName: p.agentName } : {}),
        ...(p.topicId ? { topicId: p.topicId } : {}),
        ...(p.topicTitle ? { topicTitle: p.topicTitle } : {}),
        ...(p.previousWindow?.appName ? { previousApp: p.previousWindow.appName } : {}),
        requestedAt: p.requestedAt,
        expiresAt: p.expiresAt,
        queuedCount: this.queue.length,
      };
    }
    if (this.active) {
      const a = this.active;
      return {
        kind: "active",
        leaseId: a.leaseId,
        appName: a.target.appName,
        ...(a.target.windowId ? { windowId: a.target.windowId } : {}),
        ...(a.target.windowTitle ? { windowTitle: a.target.windowTitle } : {}),
        ...(a.reason ? { reason: a.reason } : {}),
        ...(a.command ? { command: a.command } : {}),
        ...(a.agentId ? { agentId: a.agentId } : {}),
        ...(a.agentName ? { agentName: a.agentName } : {}),
        ...(a.topicId ? { topicId: a.topicId } : {}),
        ...(a.topicTitle ? { topicTitle: a.topicTitle } : {}),
        ...(a.previousWindow?.appName ? { previousApp: a.previousWindow.appName } : {}),
        ...(a.previousWindow?.windowTitle ? { previousWindowTitle: a.previousWindow.windowTitle } : {}),
        approvedAt: a.approvedAt,
        actionAt: a.actionAt,
        expiresAt: a.expiresAt,
        queuedCount: this.queue.length,
      };
    }
    return this.notice;
  }

  /** Starts the loopback-only HTTP server on an ephemeral port. */
  async start(): Promise<ForegroundBridgeCredentials> {
    if (this.server && this.baseUrl) {
      return { url: this.baseUrl, token: this.token };
    }
    this.disposed = false;
    const server = http.createServer((req, res) => {
      void this.handleRequest(req, res);
    });
    await new Promise<void>((resolve, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", () => {
        server.off("error", reject);
        resolve();
      });
    });
    const addr = server.address();
    if (!addr || typeof addr === "string") {
      server.close();
      throw new Error("foreground gate failed to bind loopback TCP port");
    }
    this.server = server;
    this.baseUrl = `http://127.0.0.1:${addr.port}`;
    return { url: this.baseUrl, token: this.token };
  }

  /** Cancels pending requests, restores focus if active, and stops the loopback server. */
  async dispose(): Promise<void> {
    this.disposed = true;
    this.stopPendingPoll();
    this.clearNotice(false);

    if (this.currentPending) {
      const pending = this.currentPending;
      this.currentPending = null;
      this.settlePending(pending, {
        ok: false,
        status: "cancelled",
        code: "FOREGROUND_CANCELLED",
        message: "Desktop shell is shutting down.",
      });
    }
    while (this.queue.length > 0) {
      const queued = this.queue.shift()!;
      this.settlePending(queued, {
        ok: false,
        status: "cancelled",
        code: "FOREGROUND_CANCELLED",
        message: "Desktop shell is shutting down.",
      });
    }

    if (this.active) {
      const lease = this.active;
      this.active = null;
      if (lease.timer) clearTimeout(lease.timer);
      await this.restorePreviousWindow(lease.previousWindow, lease.target);
    }

    const server = this.server;
    this.server = null;
    this.baseUrl = null;
    if (server) {
      await new Promise<void>((resolve) => {
        server.close(() => resolve());
      });
    }
  }

  /** Requests a foreground lease, reusing an active matching lease owned by the same run. */
  acquire(input: ForegroundAcquireInput, signal?: AbortSignal): Promise<ForegroundAcquireResult> {
    if (this.disposed || signal?.aborted) {
      return Promise.resolve({
        ok: false,
        status: "cancelled",
        code: "FOREGROUND_CANCELLED",
        message: "Foreground request was cancelled.",
      });
    }

    const target = this.normalizeTarget(input);
    const ownerId = bounded(input.ownerId, 128);
    const timeoutMs = clampMs(input.timeoutMs, DEFAULT_APPROVAL_TIMEOUT_MS, MIN_APPROVAL_TIMEOUT_MS, MAX_APPROVAL_TIMEOUT_MS);
    const ttlMs = clampMs(input.ttlMs, DEFAULT_LEASE_TTL_MS, MIN_LEASE_TTL_MS, MAX_LEASE_TTL_MS);

    if (this.active && ownerId && this.active.ownerId === ownerId && isSameTargetApp(this.active.target, target)) {
      const nextCommand = bounded(input.command, 64);
      const nextReason = bounded(input.reason, 240);
      if (nextCommand) {
        this.active.command = nextCommand;
        this.active.actionAt = this.now();
      }
      if (nextReason) {
        this.active.reason = nextReason;
        this.active.actionAt = this.now();
      }
      this.refreshLeaseTimer(this.active, ttlMs);
      this.emitState();
      return Promise.resolve({
        ok: true,
        status: "approved",
        lease_id: this.active.leaseId,
        reused: true,
        target_app: this.active.target.appName,
        ...(this.active.target.windowId ? { window_id: this.active.target.windowId } : {}),
        ...(this.active.previousWindow?.appName ? { previous_app: this.active.previousWindow.appName } : {}),
        focused: true,
        expires_at: this.active.expiresAt,
      });
    }

    const inheritedPrevious =
      this.active && ownerId && this.active.ownerId === ownerId ? this.active.previousWindow : null;

    if (
      !this.requireApproval &&
      !(ownerId && this.revokedOwners.includes(ownerId)) &&
      !this.currentPending &&
      (!this.active || inheritedPrevious !== null)
    ) {
      return this.activateImmediately({
        target,
        reason: bounded(input.reason, 240),
        command: bounded(input.command, 64),
        ownerId,
        agentId: bounded(input.agentId, 64),
        agentName: bounded(input.agentName, 80),
        topicId: bounded(input.topicId, 64),
        topicTitle: bounded(input.topicTitle, 160),
        ttlMs,
        inheritedPrevious,
      });
    }

    return new Promise<ForegroundAcquireResult>((resolve) => {
      const now = this.now();
      const entry: PendingEntry = {
        id: `fg-${crypto.randomBytes(8).toString("hex")}`,
        target,
        reason: bounded(input.reason, 240),
        command: bounded(input.command, 64),
        ownerId,
        agentId: bounded(input.agentId, 64),
        agentName: bounded(input.agentName, 80),
        topicId: bounded(input.topicId, 64),
        topicTitle: bounded(input.topicTitle, 160),
        ttlMs,
        timeoutMs,
        requestedAt: now,
        expiresAt: now + timeoutMs,
        previousWindow: inheritedPrevious,
        inheritedPrevious,
        timer: null,
        resolve,
        settled: false,
      };

      const onAbort = () => {
        this.cancelPending(entry.id);
      };
      if (signal) {
        signal.addEventListener("abort", onAbort, { once: true });
        const origResolve = entry.resolve;
        entry.resolve = (res) => {
          signal.removeEventListener("abort", onAbort);
          origResolve(res);
        };
      }

      this.queue.push(entry);
      this.pumpQueue();
    });
  }

  /** Approves the active pending foreground request, focuses the target window, and starts its lease. */
  async approve(id?: string): Promise<boolean> {
    const pending = this.currentPending;
    if (!pending || pending.settled) return false;
    if (id && pending.id !== id) return false;

    this.currentPending = null;
    this.stopPendingPoll();
    if (pending.timer) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    this.clearNotice(false);

    let previousWindow = pending.previousWindow ?? pending.inheritedPrevious;
    if (!previousWindow) {
      previousWindow = await this.safeCaptureFocused();
    }

    if (this.active && pending.ownerId && this.active.ownerId === pending.ownerId) {
      if (this.active.timer) clearTimeout(this.active.timer);
      previousWindow = this.active.previousWindow ?? previousWindow;
      this.active = null;
    }

    const focused = await this.focusTargetIfSpecific(pending.target);
    const now = this.now();
    const lease: ActiveLease = {
      leaseId: `fgl-${crypto.randomBytes(10).toString("hex")}`,
      target: pending.target,
      reason: pending.reason,
      command: pending.command,
      ownerId: pending.ownerId,
      agentId: pending.agentId,
      agentName: pending.agentName,
      topicId: pending.topicId,
      topicTitle: pending.topicTitle,
      previousWindow,
      approvedAt: now,
      actionAt: now,
      expiresAt: now + pending.ttlMs,
      ttlMs: pending.ttlMs,
      timer: null,
    };
    if (pending.ownerId) {
      this.clearRevokedOwner(pending.ownerId);
    }
    this.active = lease;
    this.refreshLeaseTimer(lease, pending.ttlMs);
    this.emitState();

    this.settlePending(pending, {
      ok: true,
      status: "approved",
      lease_id: lease.leaseId,
      target_app: lease.target.appName,
      ...(lease.target.windowId ? { window_id: lease.target.windowId } : {}),
      ...(lease.previousWindow?.appName ? { previous_app: lease.previousWindow.appName } : {}),
      focused,
      expires_at: lease.expiresAt,
    });
    return true;
  }

  /** Rejects the active pending foreground request without touching window focus. */
  deny(id?: string): boolean {
    const pending = this.currentPending;
    if (!pending || pending.settled) return false;
    if (id && pending.id !== id) return false;

    this.currentPending = null;
    this.stopPendingPoll();
    this.settlePending(pending, {
      ok: false,
      status: "denied",
      code: "FOREGROUND_DENIED",
      message: "User declined switching to the foreground app.",
    });
    this.showNotice("denied", pending.target.appName, pending.previousWindow?.appName, {
      agentId: pending.agentId,
      agentName: pending.agentName,
      topicId: pending.topicId,
    });
    this.pumpQueue();
    return true;
  }

  /** Revokes the active foreground lease and immediately restores the user's previous window. */
  async reclaim(): Promise<boolean> {
    const lease = this.active;
    if (!lease) return false;
    this.active = null;
    if (lease.timer) clearTimeout(lease.timer);
    this.rememberRevoked(lease.leaseId);
    if (lease.ownerId) {
      this.rememberRevokedOwner(lease.ownerId);
    }

    await this.restorePreviousWindow(lease.previousWindow, lease.target);
    this.showNotice("reclaimed", lease.target.appName, lease.previousWindow?.appName, {
      agentId: lease.agentId,
      agentName: lease.agentName,
      topicId: lease.topicId,
    });
    this.pumpQueue();
    return true;
  }

  /** Checks whether a lease or owner currently holds foreground authorization and extends its TTL. */
  check(input: {
    leaseId?: string;
    ownerId?: string;
    app?: string;
    windowId?: string;
    windowTitle?: string;
    command?: string;
    reason?: string;
    heartbeat?: boolean;
  }): ForegroundCheckResult {
    const leaseId = bounded(input.leaseId, 128);
    const ownerId = bounded(input.ownerId, 128);
    const app = bounded(input.app, 120);
    const windowId = bounded(input.windowId, 64);
    const windowTitle = bounded(input.windowTitle, 200);
    const command = bounded(input.command, 64);
    const reason = bounded(input.reason, 240);

    if (
      (leaseId && this.revokedLeases.includes(leaseId)) ||
      (ownerId && this.revokedOwners.includes(ownerId))
    ) {
      return { ok: false, active: false, revoked: true };
    }

    const current = this.active;
    if (!current) {
      return { ok: true, active: false, revoked: false };
    }

    const matchesLease = Boolean(leaseId && current.leaseId === leaseId);
    const matchesOwner = Boolean(!leaseId && ownerId && current.ownerId === ownerId);
    if (!matchesLease && !matchesOwner) {
      return { ok: true, active: false, revoked: false };
    }
    if (windowId) {
      if (current.target.windowId) {
        const reqNum = extractNumericWindowId(windowId);
        const curNum = extractNumericWindowId(current.target.windowId);
        const sameWindow = reqNum && curNum ? reqNum === curNum : normalizeLabel(windowId) === normalizeLabel(current.target.windowId);
        if (!sameWindow) {
          return { ok: true, active: false, revoked: false };
        }
      } else if (isGenericDesktop(current.target.appName)) {
        return { ok: true, active: false, revoked: false };
      }
    }
    if (app && !isGenericDesktop(app)) {
      if (isGenericDesktop(current.target.appName) || normalizeLabel(app) !== normalizeLabel(current.target.appName)) {
        return { ok: true, active: false, revoked: false };
      }
    } else if ((!app || isGenericDesktop(app)) && windowTitle && current.target.windowTitle) {
      if (normalizeLabel(windowTitle) !== normalizeLabel(current.target.windowTitle)) {
        return { ok: true, active: false, revoked: false };
      }
    }

    let telemetryUpdated = false;
    if (command && command !== current.command) {
      current.command = command;
      current.actionAt = this.now();
      telemetryUpdated = true;
    }
    if (reason && reason !== current.reason) {
      current.reason = reason;
      current.actionAt = this.now();
      telemetryUpdated = true;
    }

    if (input.heartbeat !== false) {
      this.refreshLeaseTimer(current, current.ttlMs);
    }
    if (telemetryUpdated) {
      this.emitState();
    }
    return {
      ok: true,
      active: true,
      revoked: false,
      lease_id: current.leaseId,
      target_app: current.target.appName,
      expires_at: current.expiresAt,
    };
  }

  /** Releases an active lease (or all leases/pending requests owned by a run) and restores focus. */
  async release(input: { leaseId?: string; ownerId?: string; restore?: boolean }): Promise<ForegroundReleaseResult> {
    const leaseId = bounded(input.leaseId, 128);
    const ownerId = bounded(input.ownerId, 128);
    const shouldRestore = input.restore !== false;

    if (ownerId) {
      for (let i = this.queue.length - 1; i >= 0; i -= 1) {
        if (this.queue[i]?.ownerId === ownerId) {
          const [removed] = this.queue.splice(i, 1);
          if (removed) {
            this.settlePending(removed, {
              ok: false,
              status: "cancelled",
              code: "FOREGROUND_CANCELLED",
              message: "Run ended before foreground request was approved.",
            });
          }
        }
      }
      if (this.currentPending?.ownerId === ownerId) {
        this.cancelPending(this.currentPending.id);
      }
      this.clearRevokedOwner(ownerId);
    }

    const lease = this.active;
    const match =
      lease &&
      ((leaseId && lease.leaseId === leaseId) ||
        (ownerId && lease.ownerId === ownerId) ||
        (!leaseId && !ownerId));
    if (!match || !lease) {
      this.emitState();
      return { ok: true, status: "not_found", restored: false };
    }

    this.active = null;
    if (lease.timer) clearTimeout(lease.timer);

    const restored = shouldRestore
      ? await this.restorePreviousWindow(lease.previousWindow, lease.target)
      : false;
    this.showNotice("restored", lease.target.appName, restored ? lease.previousWindow?.appName : undefined, {
      agentId: lease.agentId,
      agentName: lease.agentName,
      topicId: lease.topicId,
    });
    this.pumpQueue();

    return {
      ok: true,
      status: "released",
      restored,
      ...(lease.previousWindow?.appName ? { previous_app: lease.previousWindow.appName } : {}),
    };
  }

  private async activateImmediately(params: {
    target: DesktopWindowTarget;
    reason?: string;
    command?: string;
    ownerId?: string;
    agentId?: string;
    agentName?: string;
    topicId?: string;
    topicTitle?: string;
    ttlMs: number;
    inheritedPrevious: DesktopWindowTarget | null;
  }): Promise<ForegroundAcquireResult> {
    this.clearNotice(false);
    const previousWindow = params.inheritedPrevious ?? (await this.safeCaptureFocused());
    if (this.active && params.ownerId && this.active.ownerId === params.ownerId) {
      if (this.active.timer) clearTimeout(this.active.timer);
      this.active = null;
    }
    const focused = await this.focusTargetIfSpecific(params.target);
    const now = this.now();
    const lease: ActiveLease = {
      leaseId: `fgl-${crypto.randomBytes(10).toString("hex")}`,
      target: params.target,
      reason: params.reason,
      command: params.command,
      ownerId: params.ownerId,
      agentId: params.agentId,
      agentName: params.agentName,
      topicId: params.topicId,
      topicTitle: params.topicTitle,
      previousWindow,
      approvedAt: now,
      actionAt: now,
      expiresAt: now + params.ttlMs,
      ttlMs: params.ttlMs,
      timer: null,
    };
    this.active = lease;
    this.refreshLeaseTimer(lease, params.ttlMs);
    this.emitState();

    return {
      ok: true,
      status: "approved",
      lease_id: lease.leaseId,
      target_app: lease.target.appName,
      ...(lease.target.windowId ? { window_id: lease.target.windowId } : {}),
      ...(lease.previousWindow?.appName ? { previous_app: lease.previousWindow.appName } : {}),
      focused,
      expires_at: lease.expiresAt,
    };
  }

  private pumpQueue(): void {
    if (this.disposed || this.currentPending) return;
    if (this.queue.length === 0) return;

    const next = this.queue[0]!;
    if (this.active && (!next.ownerId || this.active.ownerId !== next.ownerId)) {
      return;
    }
    this.queue.shift();

    if (!this.requireApproval && !(next.ownerId && this.revokedOwners.includes(next.ownerId))) {
      void this.activateImmediately({
        target: next.target,
        reason: next.reason,
        command: next.command,
        ownerId: next.ownerId,
        agentId: next.agentId,
        agentName: next.agentName,
        topicId: next.topicId,
        topicTitle: next.topicTitle,
        ttlMs: next.ttlMs,
        inheritedPrevious: next.inheritedPrevious,
      }).then((res) => this.settlePending(next, res));
      return;
    }

    const now = this.now();
    next.requestedAt = now;
    next.expiresAt = now + next.timeoutMs;
    this.clearNotice(false);
    this.currentPending = next;

    next.timer = setTimeout(() => {
      if (this.currentPending !== next) return;
      this.currentPending = null;
      this.stopPendingPoll();
      this.settlePending(next, {
        ok: false,
        status: "timeout",
        code: "FOREGROUND_TIMEOUT",
        message: "Foreground approval request timed out.",
      });
      this.showNotice("expired", next.target.appName, next.previousWindow?.appName, {
        agentId: next.agentId,
        agentName: next.agentName,
        topicId: next.topicId,
      });
      this.pumpQueue();
    }, next.timeoutMs);
    next.timer.unref?.();

    this.emitState();
    if (!next.inheritedPrevious) {
      void this.samplePreviousWindow(next);
      this.startPendingPoll(next);
    }
  }

  private cancelPending(id: string): void {
    if (this.currentPending?.id === id) {
      const pending = this.currentPending;
      this.currentPending = null;
      this.stopPendingPoll();
      this.settlePending(pending, {
        ok: false,
        status: "cancelled",
        code: "FOREGROUND_CANCELLED",
        message: "Foreground request was cancelled.",
      });
      this.emitState();
      this.pumpQueue();
      return;
    }
    const index = this.queue.findIndex((item) => item.id === id);
    if (index >= 0) {
      const [removed] = this.queue.splice(index, 1);
      if (removed) {
        this.settlePending(removed, {
          ok: false,
          status: "cancelled",
          code: "FOREGROUND_CANCELLED",
          message: "Foreground request was cancelled.",
        });
      }
      this.emitState();
    }
  }

  private settlePending(entry: PendingEntry, result: ForegroundAcquireResult): void {
    if (entry.settled) return;
    entry.settled = true;
    if (entry.timer) {
      clearTimeout(entry.timer);
      entry.timer = null;
    }
    entry.resolve(result);
  }

  private refreshLeaseTimer(lease: ActiveLease, ttlMs: number): void {
    if (lease.timer) clearTimeout(lease.timer);
    lease.expiresAt = this.now() + ttlMs;
    lease.timer = setTimeout(() => {
      if (this.active !== lease) return;
      this.active = null;
      void this.restorePreviousWindow(lease.previousWindow, lease.target).then((restored) => {
        if (this.disposed) return;
        this.showNotice("restored", lease.target.appName, restored ? lease.previousWindow?.appName : undefined, {
          agentId: lease.agentId,
          agentName: lease.agentName,
          topicId: lease.topicId,
        });
        this.pumpQueue();
      });
    }, ttlMs);
    lease.timer.unref?.();
  }

  private startPendingPoll(entry: PendingEntry): void {
    this.stopPendingPoll();
    if (this.pendingPollMs <= 0) return;
    this.pendingPollTimer = setInterval(() => {
      if (this.currentPending !== entry || this.promptHovered) return;
      void this.samplePreviousWindow(entry);
    }, this.pendingPollMs);
    this.pendingPollTimer.unref?.();
  }

  private stopPendingPoll(): void {
    if (!this.pendingPollTimer) return;
    clearInterval(this.pendingPollTimer);
    this.pendingPollTimer = null;
  }

  private async samplePreviousWindow(entry: PendingEntry): Promise<void> {
    if (this.pendingPollInFlight) return;
    this.pendingPollInFlight = true;
    try {
      const focused = await this.safeCaptureFocused();
      if (!focused || this.currentPending !== entry || entry.settled || this.promptHovered) return;
      const prev = entry.previousWindow;
      const changed =
        prev?.appName !== focused.appName ||
        prev?.windowId !== focused.windowId ||
        prev?.windowTitle !== focused.windowTitle;
      if (changed) {
        entry.previousWindow = focused;
        this.emitState();
      }
    } finally {
      this.pendingPollInFlight = false;
    }
  }

  private async safeCaptureFocused(): Promise<DesktopWindowTarget | null> {
    try {
      return await this.opts.captureFocusedWindow();
    } catch {
      return null;
    }
  }

  private async focusTargetIfSpecific(target: DesktopWindowTarget): Promise<boolean> {
    if (!target.windowId && !target.windowTitle && isGenericDesktop(target.appName)) {
      return false;
    }
    try {
      return await this.opts.focusWindow(target);
    } catch {
      return false;
    }
  }

  private async restorePreviousWindow(
    previous: DesktopWindowTarget | null,
    target: DesktopWindowTarget,
  ): Promise<boolean> {
    if (!previous) return false;
    if (isSameWindow(previous, target)) return false;
    try {
      return await this.opts.focusWindow(previous);
    } catch {
      return false;
    }
  }

  private normalizeTarget(input: ForegroundAcquireInput): DesktopWindowTarget {
    const fallback = this.opts.resolveFallbackTarget?.() ?? null;
    const app = bounded(input.app, 120);
    const windowId = bounded(input.windowId, 64);
    const windowTitle = bounded(input.windowTitle, 200);
    const appName =
      app && !isGenericDesktop(app)
        ? app
        : fallback?.appName && !isGenericDesktop(fallback.appName)
          ? fallback.appName
          : app || "Desktop";
    const resolvedWindowId = windowId || (sameOrMissingApp(app, fallback?.appName) ? fallback?.windowId : undefined);
    const resolvedTitle = windowTitle || (sameOrMissingApp(app, fallback?.appName) ? fallback?.windowTitle : undefined);
    return {
      appName,
      ...(resolvedWindowId ? { windowId: resolvedWindowId } : {}),
      ...(resolvedTitle ? { windowTitle: resolvedTitle } : {}),
    };
  }

  private rememberRevoked(leaseId: string): void {
    pushBoundedUnique(this.revokedLeases, leaseId, MAX_REVOKED_HISTORY);
  }

  private rememberRevokedOwner(ownerId: string): void {
    pushBoundedUnique(this.revokedOwners, ownerId, MAX_REVOKED_HISTORY);
  }

  private clearRevokedOwner(ownerId: string): void {
    const idx = this.revokedOwners.indexOf(ownerId);
    if (idx >= 0) {
      this.revokedOwners.splice(idx, 1);
    }
  }

  private showNotice(
    outcome: ForegroundNoticeOutcome,
    appName: string,
    previousApp?: string,
    meta?: { agentId?: string; agentName?: string; topicId?: string },
  ): void {
    this.clearNotice(false);
    this.notice = {
      kind: "notice",
      outcome,
      appName,
      ...(previousApp ? { previousApp } : {}),
      ...(meta?.agentId ? { agentId: meta.agentId } : {}),
      ...(meta?.agentName ? { agentName: meta.agentName } : {}),
      ...(meta?.topicId ? { topicId: meta.topicId } : {}),
      at: this.now(),
    };
    this.emitState();
    if (this.noticeDurationMs > 0) {
      this.noticeTimer = setTimeout(() => {
        this.noticeTimer = null;
        this.notice = null;
        this.emitState();
      }, this.noticeDurationMs);
      this.noticeTimer.unref?.();
    }
  }

  private clearNotice(emit: boolean): void {
    if (this.noticeTimer) {
      clearTimeout(this.noticeTimer);
      this.noticeTimer = null;
    }
    if (this.notice) {
      this.notice = null;
      if (emit) this.emitState();
    }
  }

  private emitState(): void {
    if (this.disposed) return;
    this.opts.onStateChange?.(this.stageState());
  }

  private isAuthorized(req: http.IncomingMessage): boolean {
    const header = req.headers.authorization;
    if (typeof header !== "string" || !header.startsWith("Bearer ")) return false;
    const provided = Buffer.from(header.slice("Bearer ".length).trim(), "utf8");
    const expected = Buffer.from(this.token, "utf8");
    if (provided.length !== expected.length) return false;
    return crypto.timingSafeEqual(provided, expected);
  }

  private async handleRequest(req: http.IncomingMessage, res: http.ServerResponse): Promise<void> {
    if (!this.isAuthorized(req)) {
      writeJson(res, 401, { ok: false, error: "unauthorized" });
      return;
    }

    const urlPath = (req.url ?? "").split("?")[0] ?? "";
    const method = (req.method ?? "GET").toUpperCase();

    if (method === "GET" && urlPath === "/v1/foreground/status") {
      writeJson(res, 200, {
        ok: true,
        require_approval: this.requireApproval,
        state: this.stageState(),
      });
      return;
    }

    if (method !== "POST") {
      writeJson(res, 405, { ok: false, error: "method_not_allowed" });
      return;
    }

    const body = await readJsonBody(req);
    if (body === null) {
      writeJson(res, 400, { ok: false, error: "invalid_json" });
      return;
    }

    if (urlPath === "/v1/foreground/acquire") {
      const controller = new AbortController();
      const onClose = () => {
        if (!res.writableEnded) controller.abort();
      };
      req.once("aborted", onClose);
      res.once("close", onClose);
      try {
        const result = await this.acquire(
          {
            app: strField(body, "app"),
            windowId: strField(body, "window_id"),
            windowTitle: strField(body, "window_title"),
            reason: strField(body, "reason"),
            command: strField(body, "command"),
            ownerId: strField(body, "owner_id"),
            agentId: strField(body, "agent_id"),
            agentName: strField(body, "agent_name"),
            topicId: strField(body, "topic_id"),
            topicTitle: strField(body, "topic_title"),
            timeoutMs: numField(body, "timeout_ms"),
            ttlMs: numField(body, "ttl_ms"),
          },
          controller.signal,
        );
        if (!res.writableEnded) {
          const status = result.ok ? 200 : result.status === "denied" ? 403 : result.status === "timeout" ? 408 : 499;
          writeJson(res, status, result);
        }
      } finally {
        req.off("aborted", onClose);
        res.off("close", onClose);
      }
      return;
    }

    if (urlPath === "/v1/foreground/check" || urlPath === "/v1/foreground/heartbeat") {
      const result = this.check({
        leaseId: strField(body, "lease_id"),
        ownerId: strField(body, "owner_id"),
        app: strField(body, "app"),
        windowId: strField(body, "window_id"),
        windowTitle: strField(body, "window_title"),
        command: strField(body, "command"),
        reason: strField(body, "reason"),
        heartbeat: body.heartbeat !== false,
      });
      writeJson(res, result.revoked ? 403 : 200, result);
      return;
    }

    if (urlPath === "/v1/foreground/release") {
      const result = await this.release({
        leaseId: strField(body, "lease_id"),
        ownerId: strField(body, "owner_id"),
        restore: body.restore !== false,
      });
      writeJson(res, 200, result);
      return;
    }

    writeJson(res, 404, { ok: false, error: "not_found" });
  }
}

function readJsonBody(req: http.IncomingMessage): Promise<Record<string, unknown> | null> {
  return new Promise((resolve) => {
    const chunks: Buffer[] = [];
    let total = 0;
    let failed = false;
    req.on("data", (chunk: Buffer) => {
      total += chunk.length;
      if (total > MAX_REQUEST_BODY_BYTES) {
        failed = true;
        resolve(null);
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on("end", () => {
      if (failed) return;
      if (chunks.length === 0) {
        resolve({});
        return;
      }
      try {
        const parsed = JSON.parse(Buffer.concat(chunks).toString("utf8")) as unknown;
        resolve(parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : null);
      } catch {
        resolve(null);
      }
    });
    req.on("error", () => {
      if (!failed) resolve(null);
    });
  });
}

function writeJson(res: http.ServerResponse, statusCode: number, payload: unknown): void {
  if (res.writableEnded) return;
  const data = Buffer.from(JSON.stringify(payload), "utf8");
  res.writeHead(statusCode, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Length": data.length,
    "Cache-Control": "no-store",
  });
  res.end(data);
}

function strField(obj: Record<string, unknown>, key: string): string | undefined {
  const val = obj[key];
  return typeof val === "string" && val.trim() ? val.trim() : undefined;
}

function numField(obj: Record<string, unknown>, key: string): number | undefined {
  const val = obj[key];
  return typeof val === "number" && Number.isFinite(val) ? val : undefined;
}

function bounded(value: string | undefined, max: number): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed ? trimmed.slice(0, max) : undefined;
}

function pushBoundedUnique(list: string[], value: string, max: number): void {
  const existing = list.indexOf(value);
  if (existing >= 0) {
    list.splice(existing, 1);
  }
  list.push(value);
  while (list.length > max) {
    list.shift();
  }
}

function clampMs(value: number | undefined, fallback: number, min: number, max: number): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) return fallback;
  return Math.round(Math.min(max, Math.max(min, value)));
}

function normalizeLabel(value: string | undefined): string {
  return (value ?? "").trim().toLowerCase();
}

function isGenericDesktop(value: string | undefined): boolean {
  const normalized = normalizeLabel(value);
  return !normalized || normalized === "desktop";
}

function sameOrMissingApp(requested: string | undefined, fallback: string | undefined): boolean {
  if (isGenericDesktop(requested)) return true;
  if (isGenericDesktop(fallback)) return false;
  return normalizeLabel(requested) === normalizeLabel(fallback);
}

function isSameTargetApp(a: DesktopWindowTarget, b: DesktopWindowTarget): boolean {
  const idA = extractNumericWindowId(a.windowId);
  const idB = extractNumericWindowId(b.windowId);
  if (idA && idB) return idA === idB;
  if (a.windowId && b.windowId && normalizeLabel(a.windowId) !== normalizeLabel(b.windowId)) {
    return false;
  }
  if (isGenericDesktop(b.appName)) {
    if (b.windowId && !a.windowId) return false;
    if (b.windowTitle && a.windowTitle && normalizeLabel(b.windowTitle) !== normalizeLabel(a.windowTitle)) {
      return false;
    }
    return true;
  }
  return normalizeLabel(a.appName) === normalizeLabel(b.appName);
}

function isSameWindow(a: DesktopWindowTarget, b: DesktopWindowTarget): boolean {
  const idA = extractNumericWindowId(a.windowId);
  const idB = extractNumericWindowId(b.windowId);
  if (idA && idB) return idA === idB;
  if (isGenericDesktop(a.appName) || isGenericDesktop(b.appName)) return false;
  if (normalizeLabel(a.appName) !== normalizeLabel(b.appName)) return false;
  if (a.windowTitle && b.windowTitle) {
    return normalizeLabel(a.windowTitle) === normalizeLabel(b.windowTitle);
  }
  return true;
}
