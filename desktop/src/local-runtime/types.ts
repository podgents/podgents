import type { AgentCursorSession } from "../agent-cursor";

export type LocalRuntimeState = "unavailable" | "idle" | "enrolled";

/** Why the bundled Daemon is not running, in the words of the Daemon that refused to start. */
export interface LocalRuntimeError {
  reason: string;
  detail?: string;
  /** Process already holding the host lock, reported when another Daemon owns this machine. */
  holder?: { pid?: number; version?: string; dataDir?: string };
}

export interface LocalRuntimeStatus {
  state: LocalRuntimeState;
  /** Instance of the first enrollment; a second workspace on the same instance reuses it. */
  serverUrl?: string;
  machineId?: string;
  /** Hardware identity hash reported by the bundled Daemon for this computer. */
  deviceId?: string;
  /** Machine ID registered for each workspace on this computer. */
  machineIds?: Record<string, string>;
  /** Workspaces this computer is enrolled in; each workspace gets its own device row. */
  workspaces?: string[];
  /** Which account enrolled each workspace locally, so switching accounts enrolls again. */
  owners?: Record<string, string>;
  /** Workspaces where the user chose to keep an existing standalone Daemon instead of enrolling. */
  standaloneWorkspaces?: string[];
  version?: string;
  /** Pinned Pi version bundled inside this desktop build. */
  piVersion?: string;
  /** Set while the last Daemon start failed, so the shell can explain an offline runtime. */
  error?: LocalRuntimeError;
}

/** Result of attempting to unenroll and stop a standalone Daemon after switching a workspace to desktop. */
export interface StopStandaloneResult {
  outcome: "stopped" | "kept_for_other_workspaces" | "not_found" | "manual_required";
  otherWorkspaces?: number;
  command?: string;
  detail?: string;
}

export interface LocalRuntimeEnableInput {
  serverUrl: string;
  token: string;
  workspaceId: string;
  userId: string;
}

/** Limits a desktop user can set for the Daemon running on this computer. */
export interface LocalRuntimeSettings {
  /** Agent runs this computer executes at the same time. */
  capacity: number;
  /** Hard limit for a single run in minutes; 0 means no limit. */
  runTimeoutMinutes: number;
  /** A run stops after this many minutes without output; 0 disables the fallback. */
  idleTimeoutMinutes: number;
}

/** A fresh install executes one run at a time and only stops runs that went silent. */
export const DEFAULT_LOCAL_RUNTIME_SETTINGS: LocalRuntimeSettings = {
  capacity: 1,
  runTimeoutMinutes: 0,
  idleTimeoutMinutes: 120,
};

export const DEFAULT_AGENT_BROWSER_NAMESPACE = "podgents";

export interface Registration {
  workspace_id?: string;
  machine_id?: string;
  control_plane_url?: string;
}

export interface RuntimeChild {
  readonly pid?: number;
  on(event: "exit", listener: () => void): unknown;
  on(event: "error", listener: (error: Error) => void): unknown;
  stdout?: { on(event: "data", listener: (chunk: Buffer | string) => void): unknown } | null;
  stderr?: { on(event: "data", listener: (chunk: Buffer | string) => void): unknown } | null;
  kill(signal?: NodeJS.Signals): boolean;
}

export type SpawnLike = (
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; stdio: ["ignore", "pipe", "pipe"] },
) => RuntimeChild;

export type EnrollRunner = (
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
) => Promise<void>;

export type CommandRunner = (
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
) => Promise<{ stdout: string; stderr: string }>;

export interface LocalRuntimeOptions {
  /** Electron's resources directory; the runtime lives under `<resources>/runtime`. */
  resourcesPath: string;
  /** Electron's own executable, reused as the Node runtime for the bundled Pi. */
  execPath: string;
  /** App data directory; the runtime keeps everything under `<dataDir>/runtime`. */
  dataDir: string;
  version: string;
  platform?: NodeJS.Platform;
  fsExists?: (target: string) => boolean;
  mkdir?: (target: string, options: { recursive: boolean; mode?: number }) => void;
  readFile?: (target: string, encoding: "utf8") => string;
  writeFile?: (target: string, content: string, options: { mode?: number }) => void;
  spawn?: SpawnLike;
  enroll?: EnrollRunner;
  /** Executes bundled Daemon CLI subcommands (status, unenroll, service); injectable for tests. */
  exec?: CommandRunner;
  /** Sends a signal to an external process PID; injectable for tests. */
  killProcess?: (pid: number, signal?: NodeJS.Signals) => void;
  /** Default standalone Daemon data directories to check in addition to running host instances. */
  defaultStandaloneDataDirs?: () => string[];
  /** Starts the session the bundled desktop tools write traces and overlays to. */
  agentCursor?: () => Promise<AgentCursorSession | null>;
  /** Isolated agent-browser namespace so the live stage only observes PodGents browser sessions. */
  agentBrowserNamespace?: string;
  /** Whether the OS-level desktop cursor overlay should draw over the user's primary desktop. */
  desktopCursorOverlay?: boolean;
  /** Returns local loopback credentials for the desktop foreground approval bridge when running. */
  foregroundBridge?: () => { url: string; token: string } | null;
  /** Invoked whenever the bundled agent-desktop session id changes. */
  onAgentDesktopSession?: (sessionId: string | null) => void;
  /** Invoked whenever local runtime state changes (enrollment, disconnect, daemon revocation, exit). */
  onStatus?: (status: LocalRuntimeStatus) => void;
  /** Resolves the user's login shell PATH; injectable for unit tests. */
  resolveUserShellPath?: () => string;
}
