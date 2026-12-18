import { spawn } from "node:child_process";
import fs from "node:fs";

import { daemonError, lastLine, messageOf } from "./helpers";
import type { LocalRuntimeError, LocalRuntimeOptions, RuntimeChild } from "./types";

const RESTART_DELAY_MS = 5_000;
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
  private watcher: fs.FSWatcher | null = null;
  private watchDebounce: ReturnType<typeof setTimeout> | null = null;
  private lastError: LocalRuntimeError | null = null;

  constructor(private readonly ctx: DaemonSupervisorCallbacks) {}

  error(): LocalRuntimeError | null {
    return this.lastError;
  }

  isRunning(): boolean {
    return this.child !== null;
  }

  start(): void {
    if (this.child) return;
    this.stopping = false;
    this.lastError = null;
    const run = this.ctx.opts.spawn ?? spawn;
    let child: RuntimeChild;
    try {
      child = run(
        this.ctx.daemonPath(),
        ["daemon", "run", "--config", this.ctx.configPath(), "--data-dir", this.ctx.dataDir],
        { env: this.ctx.childEnv(), stdio: ["ignore", "pipe", "pipe"] },
      );
    } catch (failure) {
      this.lastError = { reason: "spawn_failed", detail: messageOf(failure) };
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
    child.on("exit", () => {
      if (this.child === child) this.child = null;
      if (this.restartOnExit) {
        this.restartOnExit = false;
        this.start();
        return;
      }
      this.lastError = daemonError(output) ?? { reason: "exited", detail: lastLine(output) };
      this.ctx.onStatusChange();
      if (this.stopping) return;
      this.scheduleRestart();
    });
  }

  /** Replaces the running Daemon after its configuration changed, waiting for it to exit first. */
  reload(): void {
    if (this.stopping) return;
    const child = this.child;
    if (!child) {
      if (this.ctx.hasRegistrations()) this.start();
      return;
    }
    this.restartOnExit = true;
    try {
      child.kill("SIGTERM");
    } catch {
      /* The process already exited. */
    }
    const fallback = setTimeout(() => {
      if (this.child !== child || !this.restartOnExit) return;
      try {
        child.kill("SIGKILL");
      } catch {
        /* The process already exited. */
      }
    }, RESTART_FALLBACK_MS);
    fallback.unref?.();
  }

  stopChild(): void {
    this.stopping = true;
    this.restartOnExit = false;
    if (this.restartTimer) {
      clearTimeout(this.restartTimer);
      this.restartTimer = null;
    }
    if (!this.child) return;
    try {
      this.child.kill("SIGTERM");
    } catch {
      /* The process already exited. */
    }
    this.child = null;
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

  private scheduleRestart(): void {
    if (this.stopping || !this.ctx.hasRegistrations()) return;
    if (this.restartTimer) return;
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null;
      if (!this.stopping && this.ctx.hasRegistrations()) this.start();
    }, RESTART_DELAY_MS);
    this.restartTimer.unref?.();
  }
}
