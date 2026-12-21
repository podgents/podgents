import crypto from "node:crypto";

import type { DesktopWindowTarget } from "../stage-capture";
import { safeCaptureFocusedWindow } from "./helpers";
import type { ForegroundAcquireResult, PendingEntry } from "./types";

export interface PendingQueueCallbacks {
  now: () => number;
  pendingPollMs: number;
  captureFocusedWindow: () => Promise<DesktopWindowTarget | null>;
  onStateChange: () => void;
  onPendingExpired: (entry: PendingEntry) => void;
}

export function cancelledResult(message: string): ForegroundAcquireResult {
  return {
    ok: false,
    status: "cancelled",
    code: "FOREGROUND_CANCELLED",
    message,
  };
}

/** Manages queued and active pending foreground approval requests and previous-window sampling. */
export class PendingApprovalQueue {
  current: PendingEntry | null = null;
  readonly queued: PendingEntry[] = [];
  private pollTimer: ReturnType<typeof setInterval> | null = null;
  private pollInFlight = false;
  private promptHovered = false;

  constructor(private readonly ctx: PendingQueueCallbacks) {}

  setPromptHovered(hovered: boolean): void {
    this.promptHovered = hovered;
  }

  enqueue(
    params: Omit<PendingEntry, "id" | "requestedAt" | "expiresAt" | "timer" | "resolve" | "settled">,
    signal?: AbortSignal,
  ): Promise<ForegroundAcquireResult> {
    return new Promise<ForegroundAcquireResult>((resolve) => {
      const now = this.ctx.now();
      const entry: PendingEntry = {
        ...params,
        id: `fg-${crypto.randomBytes(8).toString("hex")}`,
        requestedAt: now,
        expiresAt: now + params.timeoutMs,
        timer: null,
        resolve,
        settled: false,
      };
      const onAbort = () => {
        this.cancelById(entry.id);
      };
      if (signal) {
        signal.addEventListener("abort", onAbort, { once: true });
        const origResolve = entry.resolve;
        entry.resolve = (res) => {
          signal.removeEventListener("abort", onAbort);
          origResolve(res);
        };
      }
      this.queued.push(entry);
    });
  }

  takeCurrent(id?: string): PendingEntry | null {
    const pending = this.current;
    if (!pending || pending.settled) return null;
    if (id && pending.id !== id) return null;
    this.current = null;
    this.stopPoll();
    if (pending.timer) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    return pending;
  }

  activateNext(entry: PendingEntry): void {
    const now = this.ctx.now();
    entry.requestedAt = now;
    entry.expiresAt = now + entry.timeoutMs;
    this.current = entry;

    entry.timer = setTimeout(() => {
      if (this.current !== entry) return;
      this.current = null;
      this.stopPoll();
      this.settle(entry, {
        ok: false,
        status: "timeout",
        code: "FOREGROUND_TIMEOUT",
        message: "Foreground approval request timed out.",
      });
      this.ctx.onPendingExpired(entry);
    }, entry.timeoutMs);
    entry.timer.unref?.();

    this.ctx.onStateChange();
    if (!entry.inheritedPrevious) {
      void this.samplePreviousWindow(entry);
      this.startPoll(entry);
    }
  }

  cancelById(id: string): boolean {
    if (this.current?.id === id) {
      const pending = this.current;
      this.current = null;
      this.stopPoll();
      this.settle(pending, cancelledResult("Foreground request was cancelled."));
      this.ctx.onStateChange();
      return true;
    }
    const index = this.queued.findIndex((item) => item.id === id);
    if (index >= 0) {
      const [removed] = this.queued.splice(index, 1);
      if (removed) {
        this.settle(removed, cancelledResult("Foreground request was cancelled."));
      }
      this.ctx.onStateChange();
    }
    return false;
  }

  cancelOwner(ownerId: string, message: string): void {
    for (let i = this.queued.length - 1; i >= 0; i -= 1) {
      if (this.queued[i]?.ownerId === ownerId) {
        const [removed] = this.queued.splice(i, 1);
        if (removed) this.settle(removed, cancelledResult(message));
      }
    }
    if (this.current?.ownerId === ownerId) {
      this.cancelById(this.current.id);
    }
  }

  cancelAll(message: string): void {
    this.stopPoll();
    if (this.current) {
      const pending = this.current;
      this.current = null;
      this.settle(pending, cancelledResult(message));
    }
    while (this.queued.length > 0) {
      const queued = this.queued.shift()!;
      this.settle(queued, cancelledResult(message));
    }
  }

  settle(entry: PendingEntry, result: ForegroundAcquireResult): void {
    if (entry.settled) return;
    entry.settled = true;
    if (entry.timer) {
      clearTimeout(entry.timer);
      entry.timer = null;
    }
    entry.resolve(result);
  }

  stopPoll(): void {
    if (!this.pollTimer) return;
    clearInterval(this.pollTimer);
    this.pollTimer = null;
  }

  private startPoll(entry: PendingEntry): void {
    this.stopPoll();
    if (this.ctx.pendingPollMs <= 0) return;
    this.pollTimer = setInterval(() => {
      if (this.current !== entry || this.promptHovered) return;
      void this.samplePreviousWindow(entry);
    }, this.ctx.pendingPollMs);
    this.pollTimer.unref?.();
  }

  private async samplePreviousWindow(entry: PendingEntry): Promise<void> {
    if (this.pollInFlight) return;
    this.pollInFlight = true;
    try {
      const focused = await safeCaptureFocusedWindow(this.ctx.captureFocusedWindow);
      if (!focused || this.current !== entry || entry.settled || this.promptHovered) return;
      const prev = entry.previousWindow;
      const changed =
        prev?.appName !== focused.appName ||
        prev?.windowId !== focused.windowId ||
        prev?.windowTitle !== focused.windowTitle;
      if (changed) {
        entry.previousWindow = focused;
        this.ctx.onStateChange();
      }
    } finally {
      this.pollInFlight = false;
    }
  }
}
