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

export interface StageRunRecord {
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

export interface DesktopTraceState {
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
}
