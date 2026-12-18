import crypto from "node:crypto";

import type { DesktopWindowTarget } from "../stage-capture";
import {
  ForegroundNoticeController,
  focusTargetWindowIfSpecific,
  projectForegroundStageState,
  restorePreviousTargetWindow,
  safeCaptureFocusedWindow,
} from "./helpers";
import { ForegroundHttpBridge } from "./http-bridge";
import { ForegroundLeaseStore, approvedLeaseResult, type LeaseCreateParams } from "./lease-store";
import { bounded, clampMs, isSameTargetApp, normalizeForegroundTarget } from "./matching";
import { PendingApprovalQueue, cancelledResult } from "./pending-queue";
import {
  DEFAULT_APPROVAL_TIMEOUT_MS,
  DEFAULT_LEASE_TTL_MS,
  DEFAULT_NOTICE_DURATION_MS,
  DEFAULT_PENDING_POLL_MS,
  MAX_APPROVAL_TIMEOUT_MS,
  MAX_LEASE_TTL_MS,
  MIN_APPROVAL_TIMEOUT_MS,
  MIN_LEASE_TTL_MS,
  type ForegroundAcquireInput,
  type ForegroundAcquireResult,
  type ForegroundBridgeCredentials,
  type ForegroundCheckInput,
  type ForegroundCheckResult,
  type ForegroundGateOptions,
  type ForegroundReleaseResult,
  type ForegroundStageState,
} from "./types";

/**
 * Local loopback approval gate for foreground desktop operations.
 * Coordinates user consent before an agent focuses or sends input to a native window,
 * remembers the user's previous active window, and restores focus on release, timeout, or reclaim.
 */
export class ForegroundGate {
  private readonly opts: ForegroundGateOptions;
  private readonly now: () => number;
  private readonly bridge: ForegroundHttpBridge;
  private readonly notices: ForegroundNoticeController;
  private readonly pending: PendingApprovalQueue;
  private readonly leases: ForegroundLeaseStore;

  private requireApproval: boolean;
  private disposed = false;

  constructor(options: ForegroundGateOptions) {
    this.opts = options;
    this.now = options.now ?? Date.now;
    this.requireApproval = options.initialRequireApproval !== false;
    this.notices = new ForegroundNoticeController(
      this.now,
      options.noticeDurationMs ?? DEFAULT_NOTICE_DURATION_MS,
      () => this.emitState(),
    );
    this.pending = new PendingApprovalQueue({
      now: this.now,
      pendingPollMs: options.pendingPollMs ?? DEFAULT_PENDING_POLL_MS,
      captureFocusedWindow: options.captureFocusedWindow,
      onStateChange: () => this.emitState(),
      onPendingExpired: (entry) => {
        this.notices.show("expired", entry.target.appName, entry.previousWindow?.appName, {
          agentId: entry.agentId,
          agentName: entry.agentName,
          topicId: entry.topicId,
        });
        this.pumpQueue();
      },
    });
    this.leases = new ForegroundLeaseStore(
      this.now,
      () => this.emitState(),
      (lease) => {
        void restorePreviousTargetWindow(this.opts.focusWindow, lease.previousWindow, lease.target).then((restored) => {
          if (this.disposed) return;
          this.notices.show("restored", lease.target.appName, restored ? lease.previousWindow?.appName : undefined, {
            agentId: lease.agentId,
            agentName: lease.agentName,
            topicId: lease.topicId,
          });
          this.pumpQueue();
        });
      },
    );
    this.bridge = new ForegroundHttpBridge(crypto.randomBytes(32).toString("hex"), {
      isApprovalRequired: () => this.requireApproval,
      stageState: () => this.stageState(),
      acquire: (input, signal) => this.acquire(input, signal),
      check: (input) => this.check(input),
      release: (input) => this.release(input),
    });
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
    this.pending.setPromptHovered(hovered === true);
  }

  /** Returns the current loopback URL and bearer token once started. */
  credentials(): ForegroundBridgeCredentials | null {
    return this.bridge.credentials();
  }

  /** Returns the current foreground state projected into the live stage, shield, and conversation stream. */
  stageState(): ForegroundStageState | null {
    return projectForegroundStageState(
      this.pending.current,
      this.leases.active,
      this.notices.value(),
      this.pending.queued.length,
    );
  }

  /** Starts the loopback-only HTTP server on an ephemeral port. */
  async start(): Promise<ForegroundBridgeCredentials> {
    this.disposed = false;
    return this.bridge.start();
  }

  /** Cancels pending requests, restores focus if active, and stops the loopback server. */
  async dispose(): Promise<void> {
    this.disposed = true;
    this.notices.clear(false);
    this.pending.cancelAll("Desktop shell is shutting down.");

    const lease = this.leases.clearActive();
    if (lease) {
      await restorePreviousTargetWindow(this.opts.focusWindow, lease.previousWindow, lease.target);
    }

    await this.bridge.close();
  }

  /** Requests a foreground lease, reusing an active matching lease owned by the same run. */
  acquire(input: ForegroundAcquireInput, signal?: AbortSignal): Promise<ForegroundAcquireResult> {
    if (this.disposed || signal?.aborted) {
      return Promise.resolve(cancelledResult("Foreground request was cancelled."));
    }

    const target = normalizeForegroundTarget(input, this.opts.resolveFallbackTarget?.() ?? null);
    const ownerId = bounded(input.ownerId, 128);
    const timeoutMs = clampMs(input.timeoutMs, DEFAULT_APPROVAL_TIMEOUT_MS, MIN_APPROVAL_TIMEOUT_MS, MAX_APPROVAL_TIMEOUT_MS);
    const ttlMs = clampMs(input.ttlMs, DEFAULT_LEASE_TTL_MS, MIN_LEASE_TTL_MS, MAX_LEASE_TTL_MS);

    const active = this.leases.active;
    if (active && ownerId && active.ownerId === ownerId && isSameTargetApp(active.target, target)) {
      const nextCommand = bounded(input.command, 64);
      const nextReason = bounded(input.reason, 240);
      if (nextCommand) {
        active.command = nextCommand;
        active.actionAt = this.now();
      }
      if (nextReason) {
        active.reason = nextReason;
        active.actionAt = this.now();
      }
      this.leases.refreshTimer(active, ttlMs);
      this.emitState();
      return Promise.resolve(approvedLeaseResult(active, true, true));
    }

    const inheritedPrevious = active && ownerId && active.ownerId === ownerId ? active.previousWindow : null;
    const baseParams: LeaseCreateParams = {
      target,
      reason: bounded(input.reason, 240),
      command: bounded(input.command, 64),
      ownerId,
      agentId: bounded(input.agentId, 64),
      agentName: bounded(input.agentName, 80),
      topicId: bounded(input.topicId, 64),
      topicTitle: bounded(input.topicTitle, 160),
      ttlMs,
    };

    if (
      !this.requireApproval &&
      !this.leases.isOwnerRevoked(ownerId) &&
      !this.pending.current &&
      (!active || inheritedPrevious !== null)
    ) {
      return this.activateImmediately(baseParams, inheritedPrevious);
    }

    const promise = this.pending.enqueue(
      {
        ...baseParams,
        timeoutMs,
        previousWindow: inheritedPrevious,
        inheritedPrevious,
      },
      signal,
    );
    if (signal) {
      const onAbort = () => this.pumpQueue();
      signal.addEventListener("abort", onAbort, { once: true });
      void promise.finally(() => signal.removeEventListener("abort", onAbort));
    }
    this.pumpQueue();
    return promise;
  }

  /** Approves the active pending foreground request, focuses the target window, and starts its lease. */
  async approve(id?: string): Promise<boolean> {
    const pending = this.pending.takeCurrent(id);
    if (!pending) return false;
    this.notices.clear(false);

    let previousWindow = pending.previousWindow ?? pending.inheritedPrevious;
    if (!previousWindow) {
      previousWindow = await safeCaptureFocusedWindow(this.opts.captureFocusedWindow);
    }

    if (this.leases.active && pending.ownerId && this.leases.active.ownerId === pending.ownerId) {
      const prior = this.leases.clearActive();
      previousWindow = prior?.previousWindow ?? previousWindow;
    }

    const focused = await focusTargetWindowIfSpecific(this.opts.focusWindow, pending.target);
    if (pending.ownerId) this.leases.clearRevokedOwner(pending.ownerId);
    const lease = this.leases.install(pending, previousWindow);
    this.emitState();

    this.pending.settle(pending, approvedLeaseResult(lease, focused, false));
    return true;
  }

  /** Rejects the active pending foreground request without touching window focus. */
  deny(id?: string): boolean {
    const pending = this.pending.takeCurrent(id);
    if (!pending) return false;

    this.pending.settle(pending, {
      ok: false,
      status: "denied",
      code: "FOREGROUND_DENIED",
      message: "User declined switching to the foreground app.",
    });
    this.notices.show("denied", pending.target.appName, pending.previousWindow?.appName, {
      agentId: pending.agentId,
      agentName: pending.agentName,
      topicId: pending.topicId,
    });
    this.pumpQueue();
    return true;
  }

  /** Revokes the active foreground lease and immediately restores the user's previous window. */
  async reclaim(): Promise<boolean> {
    const lease = this.leases.clearActive();
    if (!lease) return false;
    this.leases.markRevoked(lease);

    await restorePreviousTargetWindow(this.opts.focusWindow, lease.previousWindow, lease.target);
    this.notices.show("reclaimed", lease.target.appName, lease.previousWindow?.appName, {
      agentId: lease.agentId,
      agentName: lease.agentName,
      topicId: lease.topicId,
    });
    this.pumpQueue();
    return true;
  }

  /** Checks whether a lease or owner currently holds foreground authorization and extends its TTL. */
  check(input: ForegroundCheckInput): ForegroundCheckResult {
    return this.leases.check(input);
  }

  /** Releases an active lease (or all leases/pending requests owned by a run) and restores focus. */
  async release(input: { leaseId?: string; ownerId?: string; restore?: boolean }): Promise<ForegroundReleaseResult> {
    const leaseId = bounded(input.leaseId, 128);
    const ownerId = bounded(input.ownerId, 128);
    const shouldRestore = input.restore !== false;

    if (ownerId) {
      this.pending.cancelOwner(ownerId, "Run ended before foreground request was approved.");
      this.leases.clearRevokedOwner(ownerId);
    }

    const lease = this.leases.active;
    const match =
      lease &&
      ((leaseId && lease.leaseId === leaseId) ||
        (ownerId && lease.ownerId === ownerId) ||
        (!leaseId && !ownerId));
    if (!match || !lease) {
      this.emitState();
      this.pumpQueue();
      return { ok: true, status: "not_found", restored: false };
    }

    this.leases.clearActive();
    const restored = shouldRestore
      ? await restorePreviousTargetWindow(this.opts.focusWindow, lease.previousWindow, lease.target)
      : false;
    this.notices.show("restored", lease.target.appName, restored ? lease.previousWindow?.appName : undefined, {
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

  private async activateImmediately(
    params: LeaseCreateParams,
    inheritedPrevious: DesktopWindowTarget | null,
  ): Promise<ForegroundAcquireResult> {
    this.notices.clear(false);
    const previousWindow =
      inheritedPrevious ?? (await safeCaptureFocusedWindow(this.opts.captureFocusedWindow));
    if (this.leases.active && params.ownerId && this.leases.active.ownerId === params.ownerId) {
      this.leases.clearActive();
    }
    const focused = await focusTargetWindowIfSpecific(this.opts.focusWindow, params.target);
    const lease = this.leases.install(params, previousWindow);
    this.emitState();
    return approvedLeaseResult(lease, focused, false);
  }

  private pumpQueue(): void {
    if (this.disposed || this.pending.current || this.pending.queued.length === 0) return;

    const next = this.pending.queued[0]!;
    if (this.leases.active && (!next.ownerId || this.leases.active.ownerId !== next.ownerId)) {
      return;
    }
    this.pending.queued.shift();

    if (!this.requireApproval && !this.leases.isOwnerRevoked(next.ownerId)) {
      void this.activateImmediately(next, next.inheritedPrevious).then((res) => this.pending.settle(next, res));
      return;
    }

    this.notices.clear(false);
    this.pending.activateNext(next);
  }

  private emitState(): void {
    if (this.disposed) return;
    this.opts.onStateChange?.(this.stageState());
  }
}
