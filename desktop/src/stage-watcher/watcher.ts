import fs from "node:fs";
import path from "node:path";

import { DesktopTraceTracker } from "./desktop-trace";
import { defaultIsPidAlive, resolveAgentBrowserRunDir } from "./fs-utils";
import { StageRunScanner } from "./provenance";
import { scanBrowserSessions, scanVirtualDesktopSession, type SessionScanContext } from "./scanners";
import type { StageRunRecord, StageSession, StageSnapshot, StageWatcherOptions } from "./types";

const DEFAULT_POLL_MS = 1_000;
const WATCH_DEBOUNCE_MS = 80;
const DEFAULT_DESKTOP_TTL_MS = 45_000;
const DEFAULT_STALE_RUN_TTL_MS = 2 * 60 * 60 * 1_000;

/**
 * Watches local agent-browser, agent-desktop, and virtual desktop session state on disk
 * and emits unified snapshots for the live stage window.
 */
export class StageWatcher {
  private readonly scanCtx: SessionScanContext;
  private readonly agentDesktopHome: string | null;
  private readonly pollIntervalMs: number;
  private readonly onChange: (snapshot: StageSnapshot) => void;
  private readonly runScanner: StageRunScanner;
  private readonly desktopTrace: DesktopTraceTracker;

  private desktopSessionId: string | null;
  private pollTimer: ReturnType<typeof setInterval> | null = null;
  private watchDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  private browserWatcher: fs.FSWatcher | null = null;
  private desktopWatcher: fs.FSWatcher | null = null;
  private watchedTraceDir: string | null = null;
  private running = false;
  private disposed = false;

  private lastFingerprint = "";
  private currentSnapshot: StageSnapshot = {
    sessions: [],
    hasActiveSessions: false,
    lastActivityAt: 0,
  };

  constructor(options: StageWatcherOptions) {
    const namespace = options.browserNamespace?.trim() || "podgents";
    const browserRunDir = options.browserRunDir ?? resolveAgentBrowserRunDir(namespace);
    const desktopActiveTtlMs = options.desktopActiveTtlMs ?? DEFAULT_DESKTOP_TTL_MS;
    const staleRunTtlMs = options.staleRunTtlMs ?? DEFAULT_STALE_RUN_TTL_MS;
    const isPidAlive = options.isPidAlive ?? defaultIsPidAlive;
    const now = options.now ?? Date.now;

    this.agentDesktopHome = options.agentDesktopHome ?? null;
    this.desktopSessionId = options.agentDesktopSessionId ?? null;
    this.pollIntervalMs = options.pollIntervalMs ?? DEFAULT_POLL_MS;
    this.onChange = options.onChange;
    this.scanCtx = {
      browserRunDir,
      virtualDesktopStatePath: options.virtualDesktopStatePath ?? null,
      stageRunsDir: options.stageRunsDir ?? null,
      desktopActiveTtlMs,
      isPidAlive,
      now,
    };
    this.runScanner = new StageRunScanner(this.scanCtx.stageRunsDir, staleRunTtlMs, isPidAlive, now);
    this.desktopTrace = new DesktopTraceTracker({
      agentDesktopHome: this.agentDesktopHome,
      desktopActiveTtlMs,
      now,
      resolveDesktopMeta: options.resolveDesktopMeta,
      onMetadataUpdated: () => {
        if (!this.disposed) this.refresh();
      },
    });
  }

  /** Returns the latest observed snapshot without triggering disk I/O. */
  snapshot(): StageSnapshot {
    return this.currentSnapshot;
  }

  /** Updates the active agent-desktop session id monitored for trace activity. */
  setAgentDesktopSessionId(sessionId: string | null): void {
    const next = sessionId?.trim() || null;
    if (this.desktopSessionId === next) return;
    this.desktopSessionId = next;
    this.desktopTrace.reset();
    this.closeDesktopWatcher();
    if (this.running) this.refresh();
  }

  /** Begins watching browser and desktop automation session directories. */
  start(): void {
    if (this.running) return;
    this.disposed = false;
    this.running = true;
    this.refresh();
    this.pollTimer = setInterval(() => {
      this.refresh();
    }, this.pollIntervalMs);
    this.pollTimer.unref?.();
  }

  /** Stops all directory watchers and periodic polling. */
  stop(): void {
    this.running = false;
    this.disposed = true;
    if (this.pollTimer) {
      clearInterval(this.pollTimer);
      this.pollTimer = null;
    }
    if (this.watchDebounceTimer) {
      clearTimeout(this.watchDebounceTimer);
      this.watchDebounceTimer = null;
    }
    this.closeBrowserWatcher();
    this.closeDesktopWatcher();
    this.runScanner.clear();
  }

  /** Performs one synchronous scan of browser sessions and desktop trace segments. */
  refresh(): StageSnapshot {
    this.ensureBrowserWatcher();
    this.ensureDesktopWatcher();

    // Most polls have no stage. Only open run files when a live session needs attribution.
    let records: StageRunRecord[] | undefined;
    const runMetas = () => (records ??= this.runScanner.scan());
    const browserSessions = scanBrowserSessions(this.scanCtx, runMetas);
    this.desktopTrace.scan(this.desktopSessionId);
    const desktopSession = this.desktopTrace.buildSession(runMetas);
    const virtualSession = scanVirtualDesktopSession(this.scanCtx, runMetas);
    if (!records) this.runScanner.clear();

    const sessions: StageSession[] = [...browserSessions];
    if (desktopSession) sessions.push(desktopSession);
    if (virtualSession) sessions.push(virtualSession);
    sessions.sort((a, b) => Number(b.active) - Number(a.active) || b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));

    const lastActivityAt = sessions.reduce((max, item) => (item.active ? Math.max(max, item.updatedAt) : max), 0);
    const snapshot: StageSnapshot = {
      sessions,
      hasActiveSessions: sessions.some((item) => item.active),
      lastActivityAt,
    };

    const fingerprint = JSON.stringify(snapshot);
    this.currentSnapshot = snapshot;
    if (fingerprint !== this.lastFingerprint) {
      this.lastFingerprint = fingerprint;
      this.onChange(snapshot);
    }
    return snapshot;
  }

  private scheduleRefreshFromWatch(): void {
    if (!this.running || this.watchDebounceTimer) return;
    this.watchDebounceTimer = setTimeout(() => {
      this.watchDebounceTimer = null;
      if (this.running) this.refresh();
    }, WATCH_DEBOUNCE_MS);
    this.watchDebounceTimer.unref?.();
  }

  private ensureBrowserWatcher(): void {
    if (!this.running || this.browserWatcher) return;
    if (!fs.existsSync(this.scanCtx.browserRunDir)) return;
    try {
      this.browserWatcher = fs.watch(this.scanCtx.browserRunDir, () => {
        this.scheduleRefreshFromWatch();
      });
      this.browserWatcher.unref?.();
      this.browserWatcher.on("error", () => this.closeBrowserWatcher());
    } catch {
      /* Polling remains active if fs.watch is unavailable on this filesystem. */
    }
  }

  private closeBrowserWatcher(): void {
    if (!this.browserWatcher) return;
    try {
      this.browserWatcher.close();
    } catch {
      /* Already closed. */
    }
    this.browserWatcher = null;
  }

  private ensureDesktopWatcher(): void {
    if (!this.running || !this.agentDesktopHome || !this.desktopSessionId) return;
    const traceDir = path.join(this.agentDesktopHome, "sessions", this.desktopSessionId, "trace");
    if (this.desktopWatcher && this.watchedTraceDir === traceDir) return;
    this.closeDesktopWatcher();
    if (!fs.existsSync(traceDir)) return;
    try {
      this.watchedTraceDir = traceDir;
      this.desktopWatcher = fs.watch(traceDir, () => {
        this.scheduleRefreshFromWatch();
      });
      this.desktopWatcher.unref?.();
      this.desktopWatcher.on("error", () => this.closeDesktopWatcher());
    } catch {
      this.watchedTraceDir = null;
    }
  }

  private closeDesktopWatcher(): void {
    this.watchedTraceDir = null;
    if (!this.desktopWatcher) return;
    try {
      this.desktopWatcher.close();
    } catch {
      /* Already closed. */
    }
    this.desktopWatcher = null;
  }
}
