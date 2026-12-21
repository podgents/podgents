import type { DesktopWindowTarget } from "../stage-capture";
import { isGenericDesktop, isSameWindow } from "./matching";
import type { ActiveLease, ForegroundNoticeOutcome, ForegroundStageState, PendingEntry } from "./types";

type NoticeState = Extract<ForegroundStageState, { kind: "notice" }>;

/** Projects internal gate state into the public stage/shield representation. */
export function projectForegroundStageState(
  pending: PendingEntry | null,
  active: ActiveLease | null,
  notice: NoticeState | null,
  queuedCount: number,
): ForegroundStageState | null {
  if (pending) {
    return {
      kind: "pending",
      id: pending.id,
      appName: pending.target.appName,
      ...(pending.target.windowId ? { windowId: pending.target.windowId } : {}),
      ...(pending.target.windowTitle ? { windowTitle: pending.target.windowTitle } : {}),
      ...(pending.reason ? { reason: pending.reason } : {}),
      ...(pending.command ? { command: pending.command } : {}),
      ...(pending.agentId ? { agentId: pending.agentId } : {}),
      ...(pending.agentName ? { agentName: pending.agentName } : {}),
      ...(pending.topicId ? { topicId: pending.topicId } : {}),
      ...(pending.topicTitle ? { topicTitle: pending.topicTitle } : {}),
      ...(pending.previousWindow?.appName ? { previousApp: pending.previousWindow.appName } : {}),
      requestedAt: pending.requestedAt,
      expiresAt: pending.expiresAt,
      queuedCount,
    };
  }
  if (active) {
    return {
      kind: "active",
      leaseId: active.leaseId,
      appName: active.target.appName,
      ...(active.target.windowId ? { windowId: active.target.windowId } : {}),
      ...(active.target.windowTitle ? { windowTitle: active.target.windowTitle } : {}),
      ...(active.reason ? { reason: active.reason } : {}),
      ...(active.command ? { command: active.command } : {}),
      ...(active.agentId ? { agentId: active.agentId } : {}),
      ...(active.agentName ? { agentName: active.agentName } : {}),
      ...(active.topicId ? { topicId: active.topicId } : {}),
      ...(active.topicTitle ? { topicTitle: active.topicTitle } : {}),
      ...(active.previousWindow?.appName ? { previousApp: active.previousWindow.appName } : {}),
      ...(active.previousWindow?.windowTitle ? { previousWindowTitle: active.previousWindow.windowTitle } : {}),
      approvedAt: active.approvedAt,
      actionAt: active.actionAt,
      expiresAt: active.expiresAt,
      queuedCount,
    };
  }
  return notice;
}

/** Manages transient outcome notices (restored, reclaimed, denied, expired). */
export class ForegroundNoticeController {
  private current: NoticeState | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly now: () => number,
    private readonly durationMs: number,
    private readonly emitState: () => void,
  ) {}

  value(): NoticeState | null {
    return this.current;
  }

  show(
    outcome: ForegroundNoticeOutcome,
    appName: string,
    previousApp?: string,
    meta?: { agentId?: string; agentName?: string; topicId?: string },
  ): void {
    this.clear(false);
    this.current = {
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
    if (this.durationMs > 0) {
      this.timer = setTimeout(() => {
        this.timer = null;
        this.current = null;
        this.emitState();
      }, this.durationMs);
      this.timer.unref?.();
    }
  }

  clear(emit: boolean): void {
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    if (this.current) {
      this.current = null;
      if (emit) this.emitState();
    }
  }
}

export async function safeCaptureFocusedWindow(
  capture: () => Promise<DesktopWindowTarget | null>,
): Promise<DesktopWindowTarget | null> {
  try {
    return await capture();
  } catch {
    return null;
  }
}

export async function focusTargetWindowIfSpecific(
  focus: (target: DesktopWindowTarget) => Promise<boolean>,
  target: DesktopWindowTarget,
): Promise<boolean> {
  if (!target.windowId && !target.windowTitle && isGenericDesktop(target.appName)) {
    return false;
  }
  try {
    return await focus(target);
  } catch {
    return false;
  }
}

export async function restorePreviousTargetWindow(
  focus: (target: DesktopWindowTarget) => Promise<boolean>,
  previous: DesktopWindowTarget | null,
  target: DesktopWindowTarget,
): Promise<boolean> {
  if (!previous) return false;
  if (isSameWindow(previous, target)) return false;
  try {
    return await focus(previous);
  } catch {
    return false;
  }
}
