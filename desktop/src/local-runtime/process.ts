import { spawn } from "node:child_process";
import fs from "node:fs";

import { daemonError, lastLine, messageOf } from "./helpers";
import type { LocalRuntimeError, LocalRuntimeOptions, RuntimeChild } from "./types";

const RESTART_INITIAL_DELAY_MS = 5_000;
const RESTART_MAX_DELAY_MS = 60_000;
const MAX_CONSECUTIVE_RESTARTS = 6;
/** If the Daemon stays up at least this long before exiting, its retry backoff resets. */
const HEALTHY_UPTIME_MS = 30_000;
/** Upper bound on the Daemon's own output kept for the failure message: it only prints a short JSON line. */
const MAX_DIAGNOSTIC_LENGTH = 8_192;
/** A Daemon that ignores SIGTERM still gets replaced, so new limits are not stuck behind it. */
const RESTART_FALLBACK_MS = 10_000;

export interface DaemonSupervisorCallbacks {
  daemonPath: () => string;
  configPath: () => string;
  dataDir: string;
  childEnv: () => NodeJS.ProcessEnv;
  hasRegistrations: () => boolean;
  onStatusChange: () => void;
  opts: LocalRuntimeOptions;
}

/** Manages the bundled Daemon child process, crash restarts, reload, and registration watching. */
export class DaemonSupervisor {
  private child: RuntimeChild | null = null;
  private stopping = false;
  private restartOnExit = false;
  private restartTimer: ReturnType<typeof setTimeout> | null = null;
  private restartFallbackTimer: ReturnType<typeof setTimeout> | null = null;
  private consecutiveRestarts = 0;
  private watcher: fs.FSWatcher | null = null;
  private watchDebounce: ReturnType<typeof setTimeout> | null = null;
  private lastError: LocalRuntimeError | null = null;

  constructor(private readonly ctx: DaemonSupervisorCallbacks) {}

  error(): LocalRuntimeError | null {
    return this.lastError;
  }

  isRunning(): boolean {
    return this.child !== null && !this.stopping;
  }

  start(): void {
    this.consecutiveRestarts = 0;
    this.clearRestartTimer();
    this.startInternal();
  }

  /** Starts the Daemon or replaces a running instance once the previous process exits. */
  restart(): void {
    this.stopping = false;
    this.consecutiveRestarts = 0;
    this.lastError = null;
    this.clearRestartTimer();
    if (!this.child) {
      this.startInternal();
      return;
    }
    this.replaceChild(this.child);
  }

  /** Replaces the running Daemon after its configuration changed, waiting for it to exit first. */
  reload(): void {
    if (this.stopping) return;
    this.consecutiveRestarts = 0;
    this.clearRestartTimer();
    const child = this.child;
    if (!child) {
      if (this.ctx.hasRegistrations()) this.startInternal();
      return;
    }
    this.replaceChild(child);
  }

  stopChild(): void {
    this.stopping = true;
    this.restartOnExit = false;
    this.consecutiveRestarts = 0;
    this.clearRestartTimer();
    this.clearRestartFallback();
    if (!this.child) return;
    // Keep this.child until its "exit" event fires so a rapid re-enable waits for the old process to release the lock.
    try {
      this.child.kill("SIGTERM");
    } catch {
      /* The process already exited. */
    }
  }

  watchRegistrations(): void {
    if (this.watcher || !this.ctx.opts.onStatus) return;
    const exists = this.ctx.opts.fsExists ?? fs.existsSync;
    if (!exists(this.ctx.dataDir)) return;
    try {
      this.watcher = fs.watch(this.ctx.dataDir, (_event, filename) => {
        if (filename && filename !== "registrations.json") return;
        if (this.watchDebounce) clearTimeout(this.watchDebounce);
        this.watchDebounce = setTimeout(() => {
          this.watchDebounce = null;
          if (!this.ctx.hasRegistrations() && this.child && !this.stopping) {
            this.stopChild();
          }
          this.ctx.onStatusChange();
        }, 150);
        this.watchDebounce.unref?.();
      });
      this.watcher.unref?.();
      this.watcher.on("error", () => {
        this.stopWatcher();
      });
    } catch {
      /* Watching is best-effort; callers can still poll status(). */
    }
  }

  stopWatcher(): void {
    if (this.watchDebounce) {
      clearTimeout(this.watchDebounce);
      this.watchDebounce = null;
    }
    if (this.watcher) {
      try {
        this.watcher.close();
      } catch {
        /* Already closed. */
      }
      this.watcher = null;
    }
  }

  private startInternal(): void {
    if (this.child) return;
    this.stopping = false;
    this.lastError = null;
    const run = this.ctx.opts.spawn ?? spawn;
    const startedAt = Date.now();
    let child: RuntimeChild;
    try {
      child = run(
        this.ctx.daemonPath(),
        ["daemon", "run", "--config", this.ctx.configPath(), "--data-dir", this.ctx.dataDir],
        { env: this.ctx.childEnv(), stdio: ["ignore", "pipe", "pipe"] },
      );
    } catch (failure) {
      this.lastError = { reason: "spawn_failed", detail: messageOf(failure) };
      this.ctx.onStatusChange();
      this.scheduleRestart();
      return;
    }
    let output = "";
    const capture = (chunk: Buffer | string) => {
      if (output.length >= MAX_DIAGNOSTIC_LENGTH) return;
      output += String(chunk);
    };
    child.stdout?.on("data", capture);
    child.stderr?.on("data", capture);
    this.child = child;
    let settled = false;
    const handleTermination = (error: LocalRuntimeError) => {
      if (settled) return;
      settled = true;
      if (this.child === child) {
        this.child = null;
        this.clearRestartFallback();
      }
      if (this.restartOnExit) {
        this.restartOnExit = false;
        this.consecutiveRestarts = 0;
        this.startInternal();
        return;
      }
      if (Date.now() - startedAt >= HEALTHY_UPTIME_MS) {
        this.consecutiveRestarts = 0;
      }
      this.lastError = error;
      this.ctx.onStatusChange();
      if (this.stopping) return;
      this.scheduleRestart();
    };
    child.on("error", (failure) => {
      // Only treat "error" as lifecycle termination when spawn itself failed (no OS pid assigned).
      // Errors emitted on a spawned child (such as a failed kill) mean the process may still be running.
      if (typeof child.pid === "number" && child.pid > 0) return;
      handleTermination({ reason: "spawn_failed", detail: messageOf(failure) });
    });
    child.on("exit", () => {
      handleTermination(daemonError(output) ?? { reason: "exited", detail: lastLine(output) });
    });
  }

  private replaceChild(child: RuntimeChild): void {
    this.restartOnExit = true;
    try {
      child.kill("SIGTERM");
    } catch {
      /* The process already exited. */
    }
    this.clearRestartFallback();
    this.restartFallbackTimer = setTimeout(() => {
      this.restartFallbackTimer = null;
      if (this.child !== child || !this.restartOnExit) return;
      try {
        child.kill("SIGKILL");
      } catch {
        /* The process already exited. */
      }
    }, RESTART_FALLBACK_MS);
    this.restartFallbackTimer.unref?.();
  }

  private clearRestartTimer(): void {
    if (this.restartTimer) {
      clearTimeout(this.restartTimer);
      this.restartTimer = null;
    }
  }

  private clearRestartFallback(): void {
    if (this.restartFallbackTimer) {
      clearTimeout(this.restartFallbackTimer);
      this.restartFallbackTimer = null;
    }
  }

  private scheduleRestart(): void {
    if (this.stopping || !this.ctx.hasRegistrations()) return;
    if (this.restartTimer) return;
    if (this.consecutiveRestarts >= MAX_CONSECUTIVE_RESTARTS) return;
    const delay = Math.min(RESTART_INITIAL_DELAY_MS * 2 ** this.consecutiveRestarts, RESTART_MAX_DELAY_MS);
    this.consecutiveRestarts += 1;
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null;
      if (!this.stopping && this.ctx.hasRegistrations()) this.startInternal();
    }, delay);
    this.restartTimer.unref?.();
  }
}
