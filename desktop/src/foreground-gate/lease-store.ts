import crypto from "node:crypto";

import type { DesktopWindowTarget } from "../stage-capture";
import { bounded, matchesCheckedTarget, pushBoundedUnique } from "./matching";
import {
  MAX_REVOKED_HISTORY,
  type ActiveLease,
  type ForegroundAcquireResult,
  type ForegroundCheckInput,
  type ForegroundCheckResult,
} from "./types";

export interface LeaseCreateParams {
  target: DesktopWindowTarget;
  reason?: string;
  command?: string;
  ownerId?: string;
  agentId?: string;
  agentName?: string;
  topicId?: string;
  topicTitle?: string;
  ttlMs: number;
}

export function approvedLeaseResult(lease: ActiveLease, focused: boolean, reused: boolean): ForegroundAcquireResult {
  return {
    ok: true,
    status: "approved",
    lease_id: lease.leaseId,
    ...(reused ? { reused: true } : {}),
    target_app: lease.target.appName,
    ...(lease.target.windowId ? { window_id: lease.target.windowId } : {}),
    ...(lease.previousWindow?.appName ? { previous_app: lease.previousWindow.appName } : {}),
    focused,
    expires_at: lease.expiresAt,
  };
}

/** Tracks the active foreground lease, TTL expiration timer, and revocation history. */
export class ForegroundLeaseStore {
  active: ActiveLease | null = null;
  private readonly revokedLeases: string[] = [];
  private readonly revokedOwners: string[] = [];

  constructor(
    private readonly now: () => number,
    private readonly onStateChange: () => void,
    private readonly onLeaseExpired: (lease: ActiveLease) => void,
  ) {}

  isOwnerRevoked(ownerId: string | undefined): boolean {
    return Boolean(ownerId && this.revokedOwners.includes(ownerId));
  }

  clearRevokedOwner(ownerId: string): void {
    const idx = this.revokedOwners.indexOf(ownerId);
    if (idx >= 0) this.revokedOwners.splice(idx, 1);
  }

  markRevoked(lease: ActiveLease): void {
    pushBoundedUnique(this.revokedLeases, lease.leaseId, MAX_REVOKED_HISTORY);
    if (lease.ownerId) {
      pushBoundedUnique(this.revokedOwners, lease.ownerId, MAX_REVOKED_HISTORY);
    }
  }

  install(params: LeaseCreateParams, previousWindow: DesktopWindowTarget | null): ActiveLease {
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
    this.refreshTimer(lease, params.ttlMs);
    return lease;
  }

  clearActive(): ActiveLease | null {
    const lease = this.active;
    if (!lease) return null;
    this.active = null;
    if (lease.timer) clearTimeout(lease.timer);
    return lease;
  }

  refreshTimer(lease: ActiveLease, ttlMs: number): void {
    if (lease.timer) clearTimeout(lease.timer);
    lease.expiresAt = this.now() + ttlMs;
    lease.timer = setTimeout(() => {
      if (this.active !== lease) return;
      this.active = null;
      this.onLeaseExpired(lease);
    }, ttlMs);
    lease.timer.unref?.();
  }

  check(input: ForegroundCheckInput): ForegroundCheckResult {
    const leaseId = bounded(input.leaseId, 128);
    const ownerId = bounded(input.ownerId, 128);
    const app = bounded(input.app, 120);
    const windowId = bounded(input.windowId, 64);
    const windowTitle = bounded(input.windowTitle, 200);
    const command = bounded(input.command, 64);
    const reason = bounded(input.reason, 240);

    if ((leaseId && this.revokedLeases.includes(leaseId)) || this.isOwnerRevoked(ownerId)) {
      return { ok: false, active: false, revoked: true };
    }

    const current = this.active;
    if (!current) return { ok: true, active: false, revoked: false };

    const matchesLease = Boolean(leaseId && current.leaseId === leaseId);
    const matchesOwner = Boolean(!leaseId && ownerId && current.ownerId === ownerId);
    if (!matchesLease && !matchesOwner) {
      return { ok: true, active: false, revoked: false };
    }
    if (!matchesCheckedTarget(current.target, { app, windowId, windowTitle })) {
      return { ok: true, active: false, revoked: false };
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
      this.refreshTimer(current, current.ttlMs);
    }
    if (telemetryUpdated) {
      this.onStateChange();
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
}
