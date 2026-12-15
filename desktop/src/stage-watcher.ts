import fs from "node:fs";
import os from "node:os";
import path from "node:path";

/**
 * Watches local agent-browser and agent-desktop session state on disk and produces a unified
 * snapshot for the floating live stage window across macOS, Windows, and Linux.
 */

export type StageSessionKind = "browser" | "desktop" | "virtual";

export interface StageActionEntry {
  command: string;
  ts: number;
  ok?: boolean;
  durationMs?: number;
  appName?: string;
  windowId?: string;
  windowTitle?: string;
}

export interface StageVirtualCursor {
  /** Normalized horizontal position inside the target viewport (0..1). */
  x: number;
  /** Normalized vertical position inside the target viewport (0..1). */
  y: number;
  action: string;
  ts: number;
}

export interface StageSessionProvenance {
  topicId?: string;
  topicTitle?: string;
  agentId?: string;
  agentName?: string;
}

export interface BrowserStageSession extends StageSessionProvenance {
  id: string;
  kind: "browser";
  sessionName: string;
  title: string;
  url: string;
  streamPort: number;
  engine?: string;
  pid?: number;
  updatedAt: number;
  active: boolean;
}

export interface DesktopStageSession extends StageSessionProvenance {
  id: string;
  kind: "desktop";
  sessionId: string;
  title: string;
  appName: string;
  windowId?: string;
  windowTitle?: string;
  lastCommand: string;
  status: "running" | "idle" | "error";
  cursor?: StageVirtualCursor;
  recentActions: StageActionEntry[];
  updatedAt: number;
  active: boolean;
}

export interface VirtualDesktopStageSession extends StageSessionProvenance {
  id: string;
  kind: "virtual";
  title: string;
  backend: string;
  resolution: string;
  streamPort: number;
  updatedAt: number;
  active: boolean;
}

export type StageSession = BrowserStageSession | DesktopStageSession | VirtualDesktopStageSession;

export interface StageSnapshot {
  sessions: StageSession[];
  hasActiveSessions: boolean;
  lastActivityAt: number;
}

export interface DesktopMetadataHint {
  appName?: string;
  windowId?: string;
  windowTitle?: string;
  pid?: number;
  windowBounds?: { x: number; y: number; width: number; height: number };
}

export interface StageWatcherOptions {
  /** Directory containing agent-browser session `.stream`/`.pid`/`.target` files. */
  browserRunDir?: string;
  /** agent-browser namespace used when `browserRunDir` is omitted. */
  browserNamespace?: string;
  /** Root directory passed as `AGENT_DESKTOP_HOME`. */
  agentDesktopHome?: string;
  /** Initial active agent-desktop session id. */
  agentDesktopSessionId?: string | null;
  /** Path to `<runtimeDataDir>/vdesktop/state.json` for optional isolated Linux desktop discovery. */
  virtualDesktopStatePath?: string | null;
  /** Directory containing `<runtimeDataDir>/stage-runs/*.json` run provenance metadata. */
  stageRunsDir?: string | null;
  /** Polling interval used alongside fs.watch to catch newly created directories. */
  pollIntervalMs?: number;
  /** Duration a desktop session remains visible after its last observed automation command. */
  desktopActiveTtlMs?: number;
  /** Maximum age for an active stage-run record lacking a live daemon PID before it is treated as stale. */
  staleRunTtlMs?: number;
  /** Injectable process liveness probe for unit tests. */
  isPidAlive?: (pid: number) => boolean;
  /** Optional hook to enrich redacted trace events with current target window metadata. */
  resolveDesktopMeta?: (sessionId: string, hint?: DesktopMetadataHint) => Promise<DesktopMetadataHint | null>;
  /** Clock provider for deterministic testing. */
  now?: () => number;
  /** Emitted whenever the observable stage snapshot changes. */
  onChange: (snapshot: StageSnapshot) => void;
}

const DEFAULT_POLL_MS = 1_000;
const WATCH_DEBOUNCE_MS = 80;
const DEFAULT_DESKTOP_TTL_MS = 45_000;
const DEFAULT_STALE_RUN_TTL_MS = 2 * 60 * 60 * 1_000;
const MAX_TRACE_LINE_BYTES = 256 * 1024;
const MAX_REFMAP_BYTES = 4 * 1024 * 1024;
const MAX_REFMAP_CACHE_ENTRIES = 16;
const MAX_RECENT_ACTIONS = 8;
const MAX_RUN_CACHE_ENTRIES = 512;
const META_PROBE_MIN_INTERVAL_MS = 2_000;
const SNAPSHOT_ID_PATTERN = /^[a-zA-Z0-9._-]+$/;
const NON_WINDOW_SURFACES = new Set(["dock", "menubar", "menu-bar-extras"]);

const refmapMetaCache = new Map<string, { mtimeMs: number; size: number; meta: DesktopMetadataHint | null }>();

/** Commands that represent passive shell/health probes rather than active agent automation. */
const PASSIVE_DESKTOP_COMMANDS = new Set([
  "status",
  "permissions",
  "version",
  "skills",
  "session",
  "cursor-overlay",
  "trace",
  "help",
]);

/** Resolves the default agent-browser run directory for a namespace across macOS, Windows, and Linux. */
export function resolveAgentBrowserRunDir(namespace: string, homeDir: string = os.homedir()): string {
  return path.join(homeDir, ".agent-browser", "namespaces", namespace, "run");
}

/** Derives a compact user-facing title from a browser URL or session identifier. */
export function formatBrowserTitle(url: string, sessionName: string): string {
  const trimmed = url.trim();
  if (trimmed && trimmed !== "about:blank") {
    try {
      const parsed = new URL(trimmed);
      if (parsed.hostname) return parsed.hostname.replace(/^www\./i, "");
    } catch {
      /* Fall back to session name below. */
    }
  }
  return sessionName;
}

/** Checks whether an OS process is currently running without terminating it. */
export function defaultIsPidAlive(pid: number): boolean {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    const code = (error as NodeJS.ErrnoException | null)?.code;
    return code === "EPERM";
  }
}

/**
 * Reads target app, window title, and PID from an agent-desktop session snapshot refmap on disk.
 * Falls back to `latest_snapshot_id` when no explicit snapshot identifier is supplied.
 */
export function readSnapshotRefmapMeta(
  agentDesktopHome: string,
  sessionId: string,
  snapshotId?: string,
): DesktopMetadataHint | null {
  if (!agentDesktopHome || !sessionId || !SNAPSHOT_ID_PATTERN.test(sessionId)) return null;
  const sessionDir = path.join(agentDesktopHome, "sessions", sessionId);
  const resolvedId = snapshotId?.trim() || readTrimmed(path.join(sessionDir, "latest_snapshot_id"));
  if (!resolvedId || !SNAPSHOT_ID_PATTERN.test(resolvedId)) return null;

  const refmapPath = path.join(sessionDir, "snapshots", resolvedId, "refmap.json");
  let stat: fs.Stats;
  try {
    stat = fs.statSync(refmapPath);
  } catch {
    return null;
  }
  if (!stat.isFile() || stat.size <= 0 || stat.size > MAX_REFMAP_BYTES) return null;

  const cached = refmapMetaCache.get(refmapPath);
  if (cached && cached.mtimeMs === stat.mtimeMs && cached.size === stat.size) {
    return cached.meta;
  }

  const parsed = readJson(refmapPath);
  const inner = parsed?.inner;
  if (!inner || typeof inner !== "object" || Array.isArray(inner)) {
    cacheRefmapMeta(refmapPath, stat.mtimeMs, stat.size, null);
    return null;
  }

  let appName: string | undefined;
  let windowTitle: string | undefined;
  let pid: number | undefined;
  let fallbackApp: string | undefined;
  let fallbackPid: number | undefined;
  for (const rawEntry of Object.values(inner as Record<string, unknown>)) {
    if (!rawEntry || typeof rawEntry !== "object" || Array.isArray(rawEntry)) continue;
    const entry = rawEntry as Record<string, unknown>;
    const surface = nonRedactedString(entry.source_surface)?.toLowerCase() ?? "";
    const entryApp = nonRedactedString(entry.source_app);
    const entryTitle = nonRedactedString(entry.source_window_title);
    const entryPid = typeof entry.pid === "number" && Number.isInteger(entry.pid) && entry.pid > 0 ? entry.pid : undefined;

    if (!NON_WINDOW_SURFACES.has(surface)) {
      const promoteTitled = Boolean(entryTitle && !windowTitle);
      if (entryApp && (!appName || promoteTitled)) appName = entryApp;
      if (promoteTitled) windowTitle = entryTitle;
      if (entryPid && (!pid || promoteTitled)) pid = entryPid;
      if (appName && windowTitle && pid) break;
    } else if (!fallbackApp && entryApp) {
      fallbackApp = entryApp;
      if (entryPid) fallbackPid = entryPid;
    }
  }

  const finalApp = appName ?? fallbackApp;
  const finalPid = pid ?? (appName ? undefined : fallbackPid);
  const result: DesktopMetadataHint | null =
    !finalApp && !windowTitle && !finalPid
      ? null
      : {
          ...(finalApp ? { appName: finalApp } : {}),
          ...(windowTitle ? { windowTitle } : {}),
          ...(finalPid ? { pid: finalPid } : {}),
        };
  cacheRefmapMeta(refmapPath, stat.mtimeMs, stat.size, result);
  return result;
}

function cacheRefmapMeta(
  refmapPath: string,
  mtimeMs: number,
  size: number,
  meta: DesktopMetadataHint | null,
): void {
  if (refmapMetaCache.size >= MAX_REFMAP_CACHE_ENTRIES && !refmapMetaCache.has(refmapPath)) {
    const oldest = refmapMetaCache.keys().next().value;
    if (oldest) refmapMetaCache.delete(oldest);
  }
  refmapMetaCache.set(refmapPath, { mtimeMs, size, meta });
}

export class StageWatcher {
  private readonly browserRunDir: string;
  private readonly agentDesktopHome: string | null;
  private readonly virtualDesktopStatePath: string | null;
  private readonly stageRunsDir: string | null;
  private readonly pollIntervalMs: number;
  private readonly desktopActiveTtlMs: number;
  private readonly staleRunTtlMs: number;
  private readonly isPidAlive: (pid: number) => boolean;
  private readonly resolveDesktopMeta?: (sessionId: string, hint?: DesktopMetadataHint) => Promise<DesktopMetadataHint | null>;
  private readonly now: () => number;
  private readonly onChange: (snapshot: StageSnapshot) => void;

  private desktopSessionId: string | null;
  private pollTimer: ReturnType<typeof setInterval> | null = null;
  private watchDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  private browserWatcher: fs.FSWatcher | null = null;
  private desktopWatcher: fs.FSWatcher | null = null;
  private watchedTraceDir: string | null = null;
  private running = false;
  private disposed = false;

  private readonly traceOffsets = new Map<string, number>();
  private readonly runCache = new Map<string, { stamp: string; record: StageRunRecord }>();
  private desktopState: {
    sessionId: string;
    snapshotId?: string;
    appName: string;
    windowId?: string;
    windowTitle?: string;
    pid?: number;
    windowBounds?: { x: number; y: number; width: number; height: number };
    lastCommand: string;
    status: "running" | "idle" | "error";
    cursor?: StageVirtualCursor;
    recentActions: StageActionEntry[];
    updatedAt: number;
  } | null = null;
  private lastMetaProbeAt = 0;
  private metaProbeInFlight = false;
  private lastFingerprint = "";
  private currentSnapshot: StageSnapshot = {
    sessions: [],
    hasActiveSessions: false,
    lastActivityAt: 0,
  };

  constructor(options: StageWatcherOptions) {
    const namespace = options.browserNamespace?.trim() || "podgents";
    this.browserRunDir = options.browserRunDir ?? resolveAgentBrowserRunDir(namespace);
    this.agentDesktopHome = options.agentDesktopHome ?? null;
    this.virtualDesktopStatePath = options.virtualDesktopStatePath ?? null;
    this.stageRunsDir = options.stageRunsDir ?? null;
    this.desktopSessionId = options.agentDesktopSessionId ?? null;
    this.pollIntervalMs = options.pollIntervalMs ?? DEFAULT_POLL_MS;
    this.desktopActiveTtlMs = options.desktopActiveTtlMs ?? DEFAULT_DESKTOP_TTL_MS;
    this.staleRunTtlMs = options.staleRunTtlMs ?? DEFAULT_STALE_RUN_TTL_MS;
    this.isPidAlive = options.isPidAlive ?? defaultIsPidAlive;
    this.resolveDesktopMeta = options.resolveDesktopMeta;
    this.now = options.now ?? Date.now;
    this.onChange = options.onChange;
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
    this.traceOffsets.clear();
    this.desktopState = null;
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
    this.runCache.clear();
  }

  private scheduleRefreshFromWatch(): void {
    if (!this.running || this.watchDebounceTimer) return;
    this.watchDebounceTimer = setTimeout(() => {
      this.watchDebounceTimer = null;
      if (this.running) this.refresh();
    }, WATCH_DEBOUNCE_MS);
    this.watchDebounceTimer.unref?.();
  }

  /** Performs one synchronous scan of browser sessions and desktop trace segments. */
  refresh(): StageSnapshot {
    this.ensureBrowserWatcher();
    this.ensureDesktopWatcher();

    // Most polls have no stage. Only open run files when a live session needs attribution.
    let records: StageRunRecord[] | undefined;
    const runMetas = () => (records ??= this.scanStageRuns());
    const browserSessions = this.scanBrowserSessions(runMetas);
    this.scanDesktopTrace();
    const desktopSession = this.buildDesktopSession(runMetas);
    const virtualSession = this.scanVirtualDesktopSession(runMetas);
    if (!records) this.runCache.clear();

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

  private scanStageRuns(): StageRunRecord[] {
    if (!this.stageRunsDir) return [];
    let entries: Set<string>;
    try {
      entries = new Set(fs.readdirSync(this.stageRunsDir));
    } catch {
      this.runCache.clear();
      return [];
    }
    for (const file of this.runCache.keys()) {
      if (!entries.has(file)) this.runCache.delete(file);
    }
    const records: StageRunRecord[] = [];
    for (const file of entries) {
      if (!file.endsWith(".json")) continue;
      const fullPath = path.join(this.stageRunsDir, file);
      let stat: fs.Stats;
      try {
        stat = fs.statSync(fullPath);
      } catch {
        continue;
      }
      // The daemon replaces files atomically; include identity as well as modification time.
      const stamp = `${stat.ino}:${stat.mtimeMs}:${stat.ctimeMs}:${stat.size}`;
      const cached = this.runCache.get(file);
      if (cached?.stamp === stamp) {
        records.push(cached.record);
        continue;
      }
      const parsed = readJson(fullPath);
      if (!parsed) continue;
      const topicId = nonEmptyString(parsed.topic_id);
      const agentId = nonEmptyString(parsed.agent_id);
      if (!topicId && !agentId) continue;
      const updatedRaw = nonEmptyString(parsed.updated_at) ?? nonEmptyString(parsed.started_at);
      const updatedMs = updatedRaw ? Date.parse(updatedRaw) : NaN;
      const rawPid = parsed.daemon_pid;
      const daemonPid =
        typeof rawPid === "number" && Number.isInteger(rawPid) && rawPid > 0 ? rawPid : undefined;
      const record: StageRunRecord = {
        topicId,
        topicTitle: nonEmptyString(parsed.topic_title),
        agentId,
        agentName: nonEmptyString(parsed.agent_name),
        browserSession: nonEmptyString(parsed.browser_session),
        desktopSession: nonEmptyString(parsed.desktop_session),
        ...(daemonPid !== undefined ? { daemonPid } : {}),
        active: parsed.active === true,
        updatedAt: Number.isFinite(updatedMs) ? updatedMs : Math.round(stat.mtimeMs),
      };
      records.push(record);
      if (cached || this.runCache.size < MAX_RUN_CACHE_ENTRIES) this.runCache.set(file, { stamp, record });
    }
    const evaluated = records.map((item) =>
      item.active && !this.isRunRecordAlive(item) ? { ...item, active: false } : item,
    );
    evaluated.sort((a, b) => Number(b.active) - Number(a.active) || b.updatedAt - a.updatedAt);
    return evaluated;
  }

  private isRunRecordAlive(record: StageRunRecord): boolean {
    if (!record.active) return false;
    if (record.daemonPid !== undefined) {
      return this.isPidAlive(record.daemonPid);
    }
    return this.now() - record.updatedAt <= this.staleRunTtlMs;
  }

  private scanVirtualDesktopSession(runMetas: () => StageRunRecord[]): VirtualDesktopStageSession | null {
    if (!this.virtualDesktopStatePath) return null;
    try {
      const raw = fs.readFileSync(this.virtualDesktopStatePath, "utf8");
      const parsed = JSON.parse(raw) as {
        enabled?: unknown;
        state?: unknown;
        backend?: unknown;
        resolution?: unknown;
        stream_port?: unknown;
        pid?: unknown;
        last_activity_at?: unknown;
        last_topic_id?: unknown;
        last_topic_title?: unknown;
        last_agent_id?: unknown;
        last_agent_name?: unknown;
        updated_at?: unknown;
      };
      if (parsed.enabled !== true || parsed.state !== "running") return null;
      const port = typeof parsed.stream_port === "number" ? parsed.stream_port : 0;
      if (!Number.isInteger(port) || port <= 0 || port > 65535) return null;
      if (typeof parsed.pid === "number" && parsed.pid > 0 && !this.isPidAlive(parsed.pid)) {
        return null;
      }
      const tsSource =
        typeof parsed.last_activity_at === "string"
          ? parsed.last_activity_at
          : typeof parsed.updated_at === "string"
            ? parsed.updated_at
            : "";
      const parsedTs = tsSource ? Date.parse(tsSource) : NaN;
      const updatedAt = Number.isFinite(parsedTs) ? parsedTs : statMtime(this.virtualDesktopStatePath);
      const stateProvenance: StageSessionProvenance = {
        ...(nonEmptyString(parsed.last_topic_id) ? { topicId: nonEmptyString(parsed.last_topic_id) } : {}),
        ...(nonEmptyString(parsed.last_topic_title) ? { topicTitle: nonEmptyString(parsed.last_topic_title) } : {}),
        ...(nonEmptyString(parsed.last_agent_id) ? { agentId: nonEmptyString(parsed.last_agent_id) } : {}),
        ...(nonEmptyString(parsed.last_agent_name) ? { agentName: nonEmptyString(parsed.last_agent_name) } : {}),
      };
      const records = this.stageRunsDir ? runMetas() : [];
      const fallback = stateProvenance.topicId || stateProvenance.agentId ? null : singleActiveProvenance(records);
      const provenance = fallback ?? stateProvenance;
      const active = this.isVirtualDesktopActive(provenance, updatedAt, records);
      return {
        id: "virtual:vdesktop",
        kind: "virtual",
        title: "Linux",
        backend: typeof parsed.backend === "string" ? parsed.backend : "",
        resolution: typeof parsed.resolution === "string" ? parsed.resolution : "",
        streamPort: port,
        ...provenance,
        updatedAt,
        active,
      };
    } catch {
      return null;
    }
  }

  private ensureBrowserWatcher(): void {
    if (!this.running || this.browserWatcher) return;
    if (!fs.existsSync(this.browserRunDir)) return;
    try {
      this.browserWatcher = fs.watch(this.browserRunDir, () => {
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

  private scanBrowserSessions(runMetas: () => StageRunRecord[]): BrowserStageSession[] {
    if (!fs.existsSync(this.browserRunDir)) return [];
    let entries: string[];
    try {
      entries = fs.readdirSync(this.browserRunDir);
    } catch {
      return [];
    }

    const sessions: BrowserStageSession[] = [];
    for (const file of entries) {
      if (!file.endsWith(".stream")) continue;
      const sessionName = file.slice(0, -".stream".length);
      if (!sessionName) continue;

      const streamPath = path.join(this.browserRunDir, file);
      const portText = readTrimmed(streamPath);
      const streamPort = Number(portText);
      if (!Number.isInteger(streamPort) || streamPort < 1 || streamPort > 65535) continue;

      const pidPath = path.join(this.browserRunDir, `${sessionName}.pid`);
      let pid: number | undefined;
      if (fs.existsSync(pidPath)) {
        const parsedPid = Number(readTrimmed(pidPath));
        if (Number.isInteger(parsedPid) && parsedPid > 0) {
          if (!this.isPidAlive(parsedPid)) continue;
          pid = parsedPid;
        }
      }

      const targetPath = path.join(this.browserRunDir, `${sessionName}.target`);
      let url = "";
      let updatedAt = statMtime(streamPath);
      if (fs.existsSync(targetPath)) {
        updatedAt = Math.max(updatedAt, statMtime(targetPath));
        const target = readJson(targetPath);
        if (typeof target?.url === "string") url = target.url;
      }

      const enginePath = path.join(this.browserRunDir, `${sessionName}.engine`);
      const engine = fs.existsSync(enginePath) ? readTrimmed(enginePath) || undefined : undefined;

      const matched = matchBrowserRunRecord(sessionName, runMetas());
      const provenance = toProvenance(matched);
      const active = this.isBrowserSessionActive(matched, updatedAt);

      sessions.push({
        id: `browser:${sessionName}`,
        kind: "browser",
        sessionName,
        title: formatBrowserTitle(url, sessionName),
        url: url || "about:blank",
        streamPort,
        ...(engine ? { engine } : {}),
        ...(pid !== undefined ? { pid } : {}),
        ...provenance,
        updatedAt,
        active,
      });
    }
    return sessions;
  }

  private scanDesktopTrace(): void {
    if (!this.agentDesktopHome || !this.desktopSessionId) return;
    const sessionDir = path.join(this.agentDesktopHome, "sessions", this.desktopSessionId);
    const traceDir = path.join(sessionDir, "trace");
    if (!fs.existsSync(traceDir)) return;

    let files: string[];
    try {
      files = fs.readdirSync(traceDir).filter((file) => file.endsWith(".jsonl")).sort();
    } catch {
      return;
    }

    const activePaths = new Set<string>();
    let observedAutomation = false;
    let forceMetaProbe = false;
    for (const file of files) {
      const fullPath = path.join(traceDir, file);
      activePaths.add(fullPath);
      let stat: fs.Stats;
      try {
        stat = fs.statSync(fullPath);
      } catch {
        continue;
      }
      if (!stat.isFile()) continue;

      const previousOffset = this.traceOffsets.get(fullPath) ?? 0;
      if (stat.size <= previousOffset) continue;

      const chunk = readRange(fullPath, previousOffset, stat.size);
      if (!chunk) continue;
      this.traceOffsets.set(fullPath, previousOffset + chunk.bytesRead);

      for (const line of chunk.text.split(/\r?\n/)) {
        if (!line.trim() || Buffer.byteLength(line, "utf8") > MAX_TRACE_LINE_BYTES) continue;
        const result = this.ingestTraceLine(line, this.desktopSessionId);
        if (result.observed) observedAutomation = true;
        if (result.targetChanged) forceMetaProbe = true;
      }
    }

    for (const tracked of this.traceOffsets.keys()) {
      if (!activePaths.has(tracked)) {
        this.traceOffsets.delete(tracked);
      }
    }

    if (observedAutomation) {
      this.maybeProbeDesktopMeta(this.desktopSessionId, forceMetaProbe);
    }
  }

  private ingestTraceLine(line: string, sessionId: string): { observed: boolean; targetChanged: boolean } {
    let record: Record<string, unknown>;
    try {
      const parsed = JSON.parse(line) as unknown;
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        return { observed: false, targetChanged: false };
      }
      record = parsed as Record<string, unknown>;
    } catch {
      return { observed: false, targetChanged: false };
    }

    const event = typeof record.event === "string" ? record.event : "";
    if (event !== "command.start" && event !== "command.end" && event !== "snapshot.saved") {
      return { observed: false, targetChanged: false };
    }

    const ts = typeof record.ts_ms === "number" && Number.isFinite(record.ts_ms) ? record.ts_ms : this.now();

    if (event === "snapshot.saved") {
      const snapshotId = nonRedactedString(record.snapshot_id);
      const traceApp = nonRedactedString(record.app) ?? nonRedactedString(nested(record, "target", "app"));
      const refMeta = this.agentDesktopHome
        ? readSnapshotRefmapMeta(this.agentDesktopHome, sessionId, snapshotId)
        : null;
      const appName = refMeta?.appName ?? traceApp;
      const windowId = nonRedactedString(record.window_id) ?? nonRedactedString(nested(record, "window", "id"));
      const windowTitle =
        refMeta?.windowTitle ??
        nonRedactedString(record.window_title) ??
        nonRedactedString(nested(record, "window", "title"));
      const pid = refMeta?.pid;
      if (!appName && !windowId && !windowTitle && !snapshotId) {
        return { observed: false, targetChanged: false };
      }

      let targetChanged = false;
      if (!this.desktopState || this.desktopState.sessionId !== sessionId) {
        this.desktopState = {
          sessionId,
          ...(snapshotId ? { snapshotId } : {}),
          appName: appName || "Desktop",
          ...(windowId ? { windowId } : {}),
          ...(windowTitle ? { windowTitle } : {}),
          ...(pid ? { pid } : {}),
          lastCommand: "snapshot",
          status: "running",
          recentActions: [],
          updatedAt: ts,
        };
        targetChanged = true;
      } else {
        const state = this.desktopState;
        if (snapshotId && snapshotId !== state.snapshotId) {
          state.snapshotId = snapshotId;
          targetChanged = true;
        }
        if (appName && appName.toLowerCase() !== state.appName.toLowerCase()) {
          state.appName = appName;
          state.windowId = undefined;
          state.windowTitle = undefined;
          state.windowBounds = undefined;
          state.pid = undefined;
          targetChanged = true;
        } else if (appName) {
          state.appName = appName;
        }
        if (windowId && windowId !== state.windowId) {
          state.windowId = windowId;
          state.windowBounds = undefined;
          targetChanged = true;
        }
        if (windowTitle && windowTitle !== state.windowTitle) {
          state.windowTitle = windowTitle;
          targetChanged = true;
        }
        if (pid && pid !== state.pid) {
          state.pid = pid;
          targetChanged = true;
        }
        state.updatedAt = Math.max(state.updatedAt, ts);
      }

      return { observed: true, targetChanged };
    }

    const command = typeof record.command === "string" ? record.command.trim() : "";
    if (!command || PASSIVE_DESKTOP_COMMANDS.has(command)) {
      return { observed: false, targetChanged: false };
    }

    const appName = nonRedactedString(record.app) ?? nonRedactedString(nested(record, "target", "app"));
    const windowId = nonRedactedString(record.window_id) ?? nonRedactedString(nested(record, "window", "id"));
    const windowTitle =
      nonRedactedString(record.window_title) ??
      nonRedactedString(nested(record, "window", "title"));
    const bounds = readBounds(record.bounds) ?? readBounds(nested(record, "target", "bounds"));

    let targetChanged = false;
    if (!this.desktopState || this.desktopState.sessionId !== sessionId) {
      this.desktopState = {
        sessionId,
        appName: appName || "Desktop",
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
        lastCommand: command,
        status: "running",
        recentActions: [],
        updatedAt: ts,
      };
      targetChanged = true;
    }

    const state = this.desktopState;
    if (appName && appName.toLowerCase() !== state.appName.toLowerCase()) {
      state.appName = appName;
      state.windowId = undefined;
      state.windowTitle = undefined;
      state.windowBounds = undefined;
      state.pid = undefined;
      targetChanged = true;
    } else if (appName) {
      state.appName = appName;
    }
    if (windowId && windowId !== state.windowId) {
      state.windowId = windowId;
      // Clear cached geometry from the previous window so virtual cursor coordinates do not skew.
      state.windowBounds = undefined;
      targetChanged = true;
    }
    if (windowTitle && windowTitle !== state.windowTitle) {
      state.windowTitle = windowTitle;
      targetChanged = true;
    }
    if (this.agentDesktopHome && state.appName === "Desktop" && !state.windowTitle) {
      const refMeta = readSnapshotRefmapMeta(this.agentDesktopHome, sessionId);
      if (refMeta?.appName) {
        state.appName = refMeta.appName;
        targetChanged = true;
      }
      if (refMeta?.windowTitle) {
        state.windowTitle = refMeta.windowTitle;
        targetChanged = true;
      }
      if (refMeta?.pid) state.pid = refMeta.pid;
    }
    state.lastCommand = command;
    state.updatedAt = Math.max(state.updatedAt, ts);

    if (event === "command.start") {
      state.status = "running";
      state.recentActions = pushAction(state.recentActions, {
        command,
        ts,
        ...(appName ? { appName } : {}),
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
      });
    } else if (event === "command.end") {
      const ok = record.ok !== false;
      const durationMs = typeof record.duration_ms === "number" ? record.duration_ms : undefined;
      state.status = ok ? "idle" : "error";
      state.recentActions = updateOrPushAction(state.recentActions, {
        command,
        ts,
        ok,
        ...(durationMs !== undefined ? { durationMs } : {}),
        ...(appName ? { appName } : {}),
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
      });
    }

    const cursor = buildVirtualCursor(command, ts, bounds, state.windowBounds);
    if (cursor) state.cursor = cursor;

    return { observed: true, targetChanged };
  }

  private maybeProbeDesktopMeta(sessionId: string, force = false): void {
    if (!this.resolveDesktopMeta || this.metaProbeInFlight) return;
    const now = this.now();
    if (!force && now - this.lastMetaProbeAt < META_PROBE_MIN_INTERVAL_MS) return;
    this.lastMetaProbeAt = now;
    this.metaProbeInFlight = true;
    const current = this.desktopState && this.desktopState.sessionId === sessionId ? this.desktopState : null;
    const probeHint: DesktopMetadataHint | undefined = current
      ? {
          ...(current.appName && current.appName !== "Desktop" ? { appName: current.appName } : {}),
          ...(current.windowId ? { windowId: current.windowId } : {}),
          ...(current.windowTitle ? { windowTitle: current.windowTitle } : {}),
          ...(current.pid ? { pid: current.pid } : {}),
        }
      : undefined;
    void this.resolveDesktopMeta(sessionId, probeHint)
      .then((hint) => {
        if (!hint || !this.desktopState || this.desktopState.sessionId !== sessionId) return;
        let changed = false;
        if (hint.appName && hint.appName !== this.desktopState.appName) {
          this.desktopState.appName = hint.appName;
          changed = true;
        }
        if (hint.windowId && hint.windowId !== this.desktopState.windowId) {
          this.desktopState.windowId = hint.windowId;
          this.desktopState.windowBounds = undefined;
          changed = true;
        }
        if (hint.windowTitle && hint.windowTitle !== this.desktopState.windowTitle) {
          this.desktopState.windowTitle = hint.windowTitle;
          changed = true;
        }
        if (hint.pid && hint.pid !== this.desktopState.pid) {
          this.desktopState.pid = hint.pid;
        }
        if (hint.windowBounds) {
          this.desktopState.windowBounds = hint.windowBounds;
        }
        if (changed && !this.disposed) this.refresh();
      })
      .catch(() => undefined)
      .finally(() => {
        this.metaProbeInFlight = false;
      });
  }

  private isBrowserSessionActive(matched: StageRunRecord | undefined, updatedAt: number): boolean {
    if (!this.stageRunsDir) return true;
    if (matched) return matched.active;
    return this.now() - updatedAt <= this.desktopActiveTtlMs;
  }

  private isVirtualDesktopActive(
    provenance: StageSessionProvenance,
    updatedAt: number,
    records: StageRunRecord[],
  ): boolean {
    if (!this.stageRunsDir) return true;
    const matched = matchVirtualDesktopRunRecord(provenance, records);
    if (matched?.active) return true;
    if (matched && !matched.active && matched.updatedAt >= updatedAt) return false;
    return this.now() - updatedAt <= this.desktopActiveTtlMs;
  }

  private buildDesktopSession(runMetas: () => StageRunRecord[]): DesktopStageSession | null {
    const state = this.desktopState;
    if (!state) return null;
    const age = this.now() - state.updatedAt;
    if (age > this.desktopActiveTtlMs && state.status !== "running") return null;
    const title = state.windowTitle || state.appName || "Desktop";
    const provenance = matchDesktopProvenance(state.sessionId, runMetas());
    return {
      id: `desktop:${state.sessionId}`,
      kind: "desktop",
      sessionId: state.sessionId,
      title,
      appName: state.appName,
      ...(state.windowId ? { windowId: state.windowId } : {}),
      ...(state.windowTitle ? { windowTitle: state.windowTitle } : {}),
      lastCommand: state.lastCommand,
      status: state.status,
      ...(state.cursor ? { cursor: state.cursor } : {}),
      recentActions: [...state.recentActions],
      ...provenance,
      updatedAt: state.updatedAt,
      active: state.status === "running" || age <= this.desktopActiveTtlMs,
    };
  }
}

function readTrimmed(filePath: string): string {
  try {
    return fs.readFileSync(filePath, "utf8").trim();
  } catch {
    return "";
  }
}

function statMtime(filePath: string): number {
  try {
    return Math.round(fs.statSync(filePath).mtimeMs);
  } catch {
    return 0;
  }
}

function readJson(filePath: string): Record<string, unknown> | null {
  try {
    const parsed = JSON.parse(fs.readFileSync(filePath, "utf8")) as unknown;
    return parsed && typeof parsed === "object" && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null;
  } catch {
    return null;
  }
}

function readRange(filePath: string, offset: number, end: number): { text: string; bytesRead: number } | null {
  const length = Math.min(end - offset, 1024 * 1024);
  if (length <= 0) return null;
  let fd: number | null = null;
  try {
    fd = fs.openSync(filePath, "r");
    const buffer = Buffer.alloc(length);
    const bytesRead = fs.readSync(fd, buffer, 0, length, offset);
    if (bytesRead <= 0) return null;
    const raw = buffer.subarray(0, bytesRead);
    const lastNewline = raw.lastIndexOf(0x0a);
    // Avoid parsing a half-written JSON line while a CLI process is still flushing.
    const completeBytes = lastNewline >= 0 ? lastNewline + 1 : bytesRead;
    return { text: raw.subarray(0, completeBytes).toString("utf8"), bytesRead: completeBytes };
  } catch {
    return null;
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {
        /* Ignore close failures. */
      }
    }
  }
}

function nonRedactedString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed ? trimmed : undefined;
}

function nested(record: Record<string, unknown>, key: string, child: string): unknown {
  const branch = record[key];
  if (!branch || typeof branch !== "object" || Array.isArray(branch)) return undefined;
  return (branch as Record<string, unknown>)[child];
}

function readBounds(value: unknown): { x: number; y: number; width: number; height: number } | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const x = raw.x;
  const y = raw.y;
  const width = raw.width;
  const height = raw.height;
  if (
    typeof x === "number" &&
    typeof y === "number" &&
    typeof width === "number" &&
    typeof height === "number" &&
    [x, y, width, height].every(Number.isFinite) &&
    width > 0 &&
    height > 0
  ) {
    return { x, y, width, height };
  }
  return null;
}

function buildVirtualCursor(
  command: string,
  ts: number,
  bounds: { x: number; y: number; width: number; height: number } | null,
  windowBounds?: { x: number; y: number; width: number; height: number },
): StageVirtualCursor | undefined {
  if (bounds && windowBounds && windowBounds.width > 0 && windowBounds.height > 0) {
    const cx = bounds.x + bounds.width / 2;
    const cy = bounds.y + bounds.height / 2;
    const nx = clampUnit((cx - windowBounds.x) / windowBounds.width);
    const ny = clampUnit((cy - windowBounds.y) / windowBounds.height);
    return { x: nx, y: ny, action: command, ts };
  }
  // When trace redacts geometry, compute a deterministic non-jittery point inside the stage canvas
  // so interactive actions still render a clear visual cue inside the virtual viewport.
  if (isInteractiveCommand(command)) {
    const hash = Math.abs(Math.imul(ts ^ command.length, 2654435761)) >>> 0;
    const x = 0.22 + ((hash % 560) / 1000);
    const y = 0.24 + (((hash >>> 10) % 520) / 1000);
    return { x, y, action: command, ts };
  }
  return undefined;
}

function isInteractiveCommand(command: string): boolean {
  return (
    command === "click" ||
    command === "double-click" ||
    command === "triple-click" ||
    command === "right-click" ||
    command === "type" ||
    command === "set-value" ||
    command === "select" ||
    command === "toggle" ||
    command === "check" ||
    command === "uncheck" ||
    command === "hover" ||
    command === "drag" ||
    command === "mouse-click" ||
    command === "scroll"
  );
}

function clampUnit(value: number): number {
  return Math.min(0.95, Math.max(0.05, value));
}

function pushAction(list: StageActionEntry[], entry: StageActionEntry): StageActionEntry[] {
  return [...list, entry].slice(-MAX_RECENT_ACTIONS);
}

function updateOrPushAction(list: StageActionEntry[], entry: StageActionEntry): StageActionEntry[] {
  const next = [...list];
  const last = next.at(-1);
  if (last && last.command === entry.command && last.ok === undefined) {
    next[next.length - 1] = { ...last, ...entry };
    return next;
  }
  return [...next, entry].slice(-MAX_RECENT_ACTIONS);
}

interface StageRunRecord {
  topicId?: string;
  topicTitle?: string;
  agentId?: string;
  agentName?: string;
  browserSession?: string;
  desktopSession?: string;
  daemonPid?: number;
  active: boolean;
  updatedAt: number;
}

function nonEmptyString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed || undefined;
}

function toProvenance(record: StageRunRecord | undefined): StageSessionProvenance {
  if (!record) return {};
  return {
    ...(record.topicId ? { topicId: record.topicId } : {}),
    ...(record.topicTitle ? { topicTitle: record.topicTitle } : {}),
    ...(record.agentId ? { agentId: record.agentId } : {}),
    ...(record.agentName ? { agentName: record.agentName } : {}),
  };
}

function compactIdPrefix(raw: string | undefined, length: number): string {
  if (!raw) return "";
  return raw.toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, length);
}

function singleActiveProvenance(records: StageRunRecord[]): StageSessionProvenance | null {
  const active = records.filter((item) => item.active);
  if (active.length === 1) return toProvenance(active[0]);
  return null;
}

function matchBrowserRunRecord(sessionName: string, records: StageRunRecord[]): StageRunRecord | undefined {
  if (records.length === 0) return undefined;
  const exact = records.find((item) => item.browserSession === sessionName);
  if (exact) return exact;

  const topicMatch = /^topic-([a-z0-9]+)-([a-z0-9]+)$/i.exec(sessionName);
  if (topicMatch) {
    const [, topicPrefix, agentPrefix] = topicMatch;
    return records.find(
      (item) =>
        compactIdPrefix(item.topicId, topicPrefix!.length) === topicPrefix!.toLowerCase() &&
        compactIdPrefix(item.agentId, agentPrefix!.length) === agentPrefix!.toLowerCase(),
    );
  }

  const botMatch = /^bot-([a-z0-9]+)$/i.exec(sessionName);
  if (botMatch) {
    const [, agentPrefix] = botMatch;
    return records.find(
      (item) => compactIdPrefix(item.agentId, agentPrefix!.length) === agentPrefix!.toLowerCase(),
    );
  }

  const active = records.filter((item) => item.active);
  return active.length === 1 ? active[0] : undefined;
}

function matchVirtualDesktopRunRecord(
  provenance: StageSessionProvenance,
  records: StageRunRecord[],
): StageRunRecord | undefined {
  if (records.length === 0) return undefined;
  if (provenance.topicId || provenance.agentId) {
    return records.find(
      (item) =>
        (!provenance.topicId || item.topicId === provenance.topicId) &&
        (!provenance.agentId || item.agentId === provenance.agentId),
    );
  }
  const active = records.filter((item) => item.active);
  return active.length === 1 ? active[0] : undefined;
}

function matchDesktopProvenance(sessionId: string, records: StageRunRecord[]): StageSessionProvenance {
  if (records.length === 0) return {};
  const activeMatch = records.find((item) => item.active && (!item.desktopSession || item.desktopSession === sessionId));
  if (activeMatch) return toProvenance(activeMatch);
  const recentMatch = records.find((item) => item.desktopSession === sessionId);
  if (recentMatch) return toProvenance(recentMatch);
  return toProvenance(records[0]);
}
