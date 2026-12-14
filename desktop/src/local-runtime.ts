import { execFile, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

import { resolveAgentCursorAssets, type AgentCursorSession, type AgentCursorStyle } from "./agent-cursor";
import { bundledPiDir, piScript, readPiVersion } from "./lib/pi-versions";
import { getCachedUserShellPath, mergeEnvPath, warmUserShellPath } from "./shell-path";

/**
 * Runtime bundled with the desktop app: a Daemon plus the Pi client, both shipped inside the
 * package so the user never installs either. It enrolls as the current user's own machine and
 * keeps every file (configuration, sessions, work directories, Pi state) inside the app's data
 * directory, separate from any Pi the user installed themselves.
 *
 * The shell starts it after sign-in and stops it on quit; the app update replaces the binaries,
 * so the runtime follows the app version instead of updating itself.
 */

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

interface Registration {
  workspace_id?: string;
  machine_id?: string;
  control_plane_url?: string;
}

interface RuntimeChild {
  on(event: "exit", listener: () => void): unknown;
  stdout?: { on(event: "data", listener: (chunk: Buffer | string) => void): unknown } | null;
  stderr?: { on(event: "data", listener: (chunk: Buffer | string) => void): unknown } | null;
  kill(signal?: NodeJS.Signals): boolean;
}

type SpawnLike = (
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; stdio: ["ignore", "pipe", "pipe"] },
) => RuntimeChild;

type EnrollRunner = (
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
) => Promise<void>;

type CommandRunner = (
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

const RESTART_DELAY_MS = 5_000;
/** Upper bound on the Daemon's own output kept for the failure message: it only prints a short JSON line. */
const MAX_DIAGNOSTIC_LENGTH = 8_192;
/** A Daemon that ignores SIGTERM still gets replaced, so new limits are not stuck behind it. */
const RESTART_FALLBACK_MS = 10_000;
const MIN_CAPACITY = 1;
const MAX_CAPACITY = 8;
const MAX_TIMEOUT_MINUTES = 24 * 60;
const execFileAsync = promisify(execFile);

export const DEFAULT_AGENT_BROWSER_NAMESPACE = "podgents";

export class LocalRuntime {
  private readonly runtimeRoot: string;
  private readonly binDir: string;
  private readonly dataDir: string;
  private readonly platform: NodeJS.Platform;
  private readonly opts: LocalRuntimeOptions;
  private child: RuntimeChild | null = null;
  private stopping = false;
  private restartOnExit = false;
  private restartTimer: ReturnType<typeof setTimeout> | null = null;
  private watcher: fs.FSWatcher | null = null;
  private watchDebounce: ReturnType<typeof setTimeout> | null = null;
  private agentCursor: AgentCursorSession | null = null;
  private desktopCursorOverlay: boolean;
  private foregroundCursorStyle: AgentCursorStyle | null = null;
  private error: LocalRuntimeError | null = null;
  private cachedDeviceId: string | undefined = undefined;
  private deviceIdResolved = false;

  constructor(options: LocalRuntimeOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.runtimeRoot = path.join(options.resourcesPath, "runtime");
    this.binDir = path.join(this.runtimeRoot, "bin");
    this.dataDir = path.join(options.dataDir, "runtime");
    this.desktopCursorOverlay = options.desktopCursorOverlay === true;
  }

  /** True when this package actually contains the bundled Daemon and Pi. */
  available(): boolean {
    const exists = this.opts.fsExists ?? fs.existsSync;
    return exists(this.daemonPath()) && exists(this.piPath());
  }

  status(): LocalRuntimeStatus {
    if (!this.available()) return { state: "unavailable" };
    const piVersion = this.bundledPiVersion();
    const standaloneWorkspaces = this.standaloneWorkspaces();
    const registrations = this.registrations();
    const registration = registrations[0];
    if (!registration) {
      return {
        state: "idle",
        version: this.opts.version,
        ...(this.cachedDeviceId ? { deviceId: this.cachedDeviceId } : {}),
        ...(standaloneWorkspaces.length > 0 ? { standaloneWorkspaces } : {}),
        ...(piVersion ? { piVersion } : {}),
      };
    }
    const workspaces = registrations.map((item) => item.workspace_id).filter(Boolean) as string[];
    const workspaceSet = new Set(workspaces);
    const machineIds: Record<string, string> = {};
    for (const item of registrations) {
      if (item.workspace_id && item.machine_id) {
        machineIds[item.workspace_id] = item.machine_id;
      }
    }
    const storedOwners = this.owners();
    const owners: Record<string, string> = {};
    for (const workspaceId of workspaceSet) {
      if (storedOwners[workspaceId]) owners[workspaceId] = storedOwners[workspaceId];
    }
    const status: LocalRuntimeStatus = {
      state: "enrolled",
      serverUrl: normalizeUrl(registration.control_plane_url),
      machineId: registration.machine_id,
      ...(this.cachedDeviceId ? { deviceId: this.cachedDeviceId } : {}),
      machineIds,
      workspaces,
      owners,
      ...(standaloneWorkspaces.length > 0 ? { standaloneWorkspaces } : {}),
      version: this.opts.version,
      ...(piVersion ? { piVersion } : {}),
    };
    if (this.error) status.error = this.error;
    return status;
  }

  /** Resolves the hardware device identity once from the bundled Daemon and returns full status. */
  async statusWithDeviceId(): Promise<LocalRuntimeStatus> {
    if (this.available() && !this.deviceIdResolved) {
      this.deviceIdResolved = true;
      await this.prepareShellPath();
      this.cachedDeviceId = await readDaemonDeviceId(this.daemonPath(), this.childEnv());
    }
    return this.status();
  }

  /** Starts the runtime for an existing enrollment; called once when the shell boots. */
  async start(): Promise<void> {
    if (!this.available()) return;
    await this.prepareShellPath();
    if (!this.deviceIdResolved) {
      this.deviceIdResolved = true;
      this.cachedDeviceId = await readDaemonDeviceId(this.daemonPath(), this.childEnv());
    }
    if (this.registrations().length === 0) return;
    await this.prepareShellPath();
    await this.prepareAgentCursor();
    this.prepare();
    this.startDaemon();
    this.watchRegistrations();
  }

  /** Version of the client shipped inside this package. */
  bundledPiVersion(): string | undefined {
    return readPiVersion(bundledPiDir(this.opts.resourcesPath));
  }

  /** Daemon limits currently stored for this computer. */
  settings(): LocalRuntimeSettings {
    const config = this.readConfig();
    return {
      capacity: clampInteger(config.capacity, MIN_CAPACITY, MAX_CAPACITY, DEFAULT_LOCAL_RUNTIME_SETTINGS.capacity),
      runTimeoutMinutes: clampInteger(
        durationMinutes(config.run_timeout),
        0,
        MAX_TIMEOUT_MINUTES,
        DEFAULT_LOCAL_RUNTIME_SETTINGS.runTimeoutMinutes,
      ),
      idleTimeoutMinutes: clampInteger(
        durationMinutes(config.run_idle_timeout),
        0,
        MAX_TIMEOUT_MINUTES,
        DEFAULT_LOCAL_RUNTIME_SETTINGS.idleTimeoutMinutes,
      ),
    };
  }

  /**
   * Stores new limits and restarts the Daemon, which reads its configuration once at startup.
   * A run in progress on this computer is interrupted by the restart.
   */
  saveSettings(input: Partial<LocalRuntimeSettings>): LocalRuntimeSettings {
    const current = this.settings();
    const next: LocalRuntimeSettings = {
      capacity: clampInteger(input.capacity ?? current.capacity, MIN_CAPACITY, MAX_CAPACITY, current.capacity),
      runTimeoutMinutes: clampInteger(
        input.runTimeoutMinutes ?? current.runTimeoutMinutes,
        0,
        MAX_TIMEOUT_MINUTES,
        current.runTimeoutMinutes,
      ),
      idleTimeoutMinutes: clampInteger(
        input.idleTimeoutMinutes ?? current.idleTimeoutMinutes,
        0,
        MAX_TIMEOUT_MINUTES,
        current.idleTimeoutMinutes,
      ),
    };
    this.writeConfig({
      ...this.readConfig(),
      capacity: next.capacity,
      run_timeout: formatDuration(next.runTimeoutMinutes),
      run_idle_timeout: formatDuration(next.idleTimeoutMinutes),
    });
    this.reload();
    return next;
  }

/** Enrolls this computer and starts the runtime without replacing the user's other devices. */
  async enable(input: LocalRuntimeEnableInput): Promise<LocalRuntimeStatus> {
    if (!this.available()) throw new Error("The bundled runtime is not available in this build");
    const serverUrl = normalizeUrl(input.serverUrl);
    const token = input.token.trim();
    const workspaceId = input.workspaceId.trim();
    const userId = input.userId.trim();
    if (!serverUrl || !token || !workspaceId || !userId) {
      throw new Error("A server address, connect token, workspace and account are required");
    }
    await this.prepareShellPath();
    await this.prepareAgentCursor();
    this.prepare();
    // The one-time token goes through the environment, not argv, so it is not visible in `ps`.
    const env = { ...this.childEnv(), PODGENTS_DAEMON_CONNECT_TOKEN: token };
    const enroll = this.opts.enroll ?? defaultEnroll;
    await enroll(
      this.daemonPath(),
      [
        "daemon",
        "enroll",
        "--server",
        serverUrl,
        "--config",
        this.configPath(),
        "--data-dir",
        this.dataDir,
      ],
      { env, timeout: 30_000 },
    );
    this.recordOwner(workspaceId, userId);
    this.removeStandalonePreference(workspaceId);
    // The running Daemon still holds the credential that enrollment just replaced, so restart it
    // to pick up the new registration file.
    if (this.child) {
      this.stopChild();
    }
    this.startDaemon();
    this.watchRegistrations();
    const next = this.status();
    this.emitStatus(next);
    return next;
  }

  /**
   * Disconnects this computer's bundled Daemon from a single workspace locally.
   * Registrations for other workspaces stay intact; if none remain, the Daemon process stops.
   */
  disable(workspaceId: string): LocalRuntimeStatus {
    const trimmed = workspaceId.trim();
    if (trimmed) {
      this.removeRegistration(trimmed);
      this.removeOwner(trimmed);
    }
    const remaining = this.registrations();
    if (remaining.length === 0) {
      this.stopChild();
      this.stopAgentCursor();
    } else if (this.child) {
      this.reload();
    }
    const next = this.status();
    this.emitStatus(next);
    return next;
  }

  /**
   * Records that this workspace should keep using an existing standalone Daemon instead of
   * enrolling the bundled desktop runtime, and clears any local bundled registration for it.
   */
  keepStandalone(workspaceId: string): LocalRuntimeStatus {
    const trimmed = workspaceId.trim();
    if (trimmed) {
      this.addStandalonePreference(trimmed);
      this.removeRegistration(trimmed);
      this.removeOwner(trimmed);
    }
    const remaining = this.registrations();
    if (remaining.length === 0) {
      this.stopChild();
      this.stopAgentCursor();
    } else if (this.child) {
      this.reload();
    }
    const next = this.status();
    this.emitStatus(next);
    return next;
  }

  /**
   * Unenrolls the given workspace from a local standalone Daemon on this host and stops/uninstalls
   * the standalone Daemon service only when no other workspaces remain registered on it.
   */
  async stopStandaloneDaemon(workspaceId: string): Promise<StopStandaloneResult> {
    const trimmed = workspaceId.trim();
    if (!trimmed || !this.available()) return { outcome: "not_found" };

    await this.prepareShellPath();
    const exec = this.opts.exec ?? defaultCommand;
    const env = this.childEnv();
    const candidates = new Map<string, number>();

    // Discover running Daemon instances from the host registry via `daemon status`.
    try {
      const { stdout } = await exec(this.daemonPath(), ["daemon", "status", "--data-dir", this.dataDir], {
        env,
        timeout: 10_000,
      });
      const parsed = parseJsonObject<{
        host_lock?: { instances?: Array<{ pid?: number; data_dir?: string }> };
      }>(stdout);
      for (const instance of parsed?.host_lock?.instances ?? []) {
        const dir = typeof instance.data_dir === "string" ? instance.data_dir.trim() : "";
        if (!dir || samePath(dir, this.dataDir)) continue;
        candidates.set(path.resolve(dir), typeof instance.pid === "number" ? instance.pid : 0);
      }
    } catch {
      /* Fall back to default standalone data directories below. */
    }

    const exists = this.opts.fsExists ?? fs.existsSync;
    const defaultDirs = this.opts.defaultStandaloneDataDirs
      ? this.opts.defaultStandaloneDataDirs()
      : defaultStandaloneDaemonDirs(this.platform);
    for (const dir of defaultDirs) {
      const resolved = path.resolve(dir);
      if (!resolved || samePath(resolved, this.dataDir) || candidates.has(resolved)) continue;
      if (exists(path.join(resolved, "registrations.json"))) {
        candidates.set(resolved, 0);
      }
    }

    for (const [candidateDir, pid] of candidates) {
      const inspected = await this.inspectStandaloneDataDir(candidateDir, trimmed, exec, env);
      if (!inspected.matched) continue;

      if (inspected.stillRegistered) {
        try {
          await exec(
            this.daemonPath(),
            ["daemon", "unenroll", "--data-dir", candidateDir, "--workspace", trimmed],
            { env, timeout: 10_000 },
          );
        } catch {
          /* Best-effort cleanup; the control plane already revoked the old credential. */
        }
      }

      if (inspected.otherWorkspaces > 0) {
        return { outcome: "kept_for_other_workspaces", otherWorkspaces: inspected.otherWorkspaces };
      }

      // No other workspaces rely on this standalone Daemon: uninstall its service if installed and stop the process.
      let serviceInstalled = false;
      let serviceScope = "";
      try {
        const { stdout } = await exec(
          this.daemonPath(),
          ["daemon", "service", "status", "--data-dir", candidateDir],
          { env, timeout: 10_000 },
        );
        const status = parseJsonObject<{ installed?: boolean; active?: boolean; scope?: string }>(stdout);
        serviceInstalled = Boolean(status?.installed || status?.active);
        serviceScope = typeof status?.scope === "string" ? status.scope.trim() : "";
      } catch {
        /* Service status unavailable; proceed to signal the running process directly if present. */
      }

      if (serviceInstalled) {
        const uninstallArgs = ["daemon", "service", "uninstall", "--data-dir", candidateDir];
        if (this.platform === "linux" && (serviceScope === "user" || serviceScope === "system")) {
          uninstallArgs.push("--scope", serviceScope);
        }
        try {
          await exec(this.daemonPath(), uninstallArgs, { env, timeout: 15_000 });
        } catch (error) {
          const command =
            this.platform === "linux" && serviceScope === "system"
              ? "sudo podgents daemon service uninstall"
              : "podgents daemon service uninstall";
          return {
            outcome: "manual_required",
            command,
            detail: messageOf(error),
          };
        }
      }

      if (pid > 0 && pid !== process.pid) {
        const sendSignal = this.opts.killProcess ?? ((targetPid, signal) => process.kill(targetPid, signal));
        try {
          sendSignal(pid, "SIGTERM");
        } catch (error) {
          const code = (error as NodeJS.ErrnoException | null)?.code;
          if (code === "EPERM") {
            return {
              outcome: "manual_required",
              command:
                this.platform === "linux"
                  ? "sudo podgents daemon service uninstall"
                  : "podgents daemon service uninstall",
              detail: messageOf(error),
            };
          }
          /* ESRCH means the process already exited when the service unloaded. */
        }
      }

      return { outcome: "stopped" };
    }

    return { outcome: "not_found" };
  }

  /** Returns the active agent-desktop session id when one is running. */
  agentDesktopSessionId(): string | null {
    return this.agentCursor?.id ?? null;
  }

  /** Returns the namespace passed to agent-browser for isolated live stage discovery. */
  agentBrowserNamespace(): string {
    return this.opts.agentBrowserNamespace?.trim() || DEFAULT_AGENT_BROWSER_NAMESPACE;
  }

  /** Updates whether the OS-level desktop cursor overlay runs without interrupting active runs. */
  setDesktopCursorOverlay(enabled: boolean): void {
    const next = enabled === true;
    if (this.desktopCursorOverlay === next) return;
    this.desktopCursorOverlay = next;
    this.writeCursorOverlayFlag(next);
    if (!this.foregroundCursorStyle) {
      this.agentCursor?.setOverlayEnabled?.(next);
    }
  }

  /** Temporarily displays a themed Agent cursor while a foreground lease is active, then restores the user setting. */
  setForegroundCursorOverride(style: AgentCursorStyle | null): void {
    if (style === null && this.foregroundCursorStyle === null) return;
    this.foregroundCursorStyle = style;
    if (style) {
      this.agentCursor?.setOverlayEnabled?.(true, style);
    } else {
      this.agentCursor?.setOverlayEnabled?.(this.desktopCursorOverlay);
    }
  }

  /** Stops the runtime; the shell calls this before quitting so no orphan process keeps claiming. */
  stop(): void {
    this.stopWatcher();
    this.stopChild();
    this.stopAgentCursor();
  }

  /** Starts the desktop automation session once per runtime; a failure leaves the runtime running. */
  private async prepareAgentCursor(): Promise<void> {
    if (this.agentCursor || !this.opts.agentCursor) return;
    try {
      this.agentCursor = await this.opts.agentCursor();
      this.opts.onAgentDesktopSession?.(this.agentCursor?.id ?? null);
      if (this.foregroundCursorStyle) {
        this.agentCursor?.setOverlayEnabled?.(true, this.foregroundCursorStyle);
      }
    } catch {
      this.agentCursor = null;
      this.opts.onAgentDesktopSession?.(null);
    }
  }

  private stopAgentCursor(): void {
    if (!this.agentCursor) return;
    this.agentCursor.close();
    this.agentCursor = null;
    this.opts.onAgentDesktopSession?.(null);
  }

  private stopChild(): void {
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

  private startDaemon(): void {
    if (this.child) return;
    this.stopping = false;
    this.error = null;
    const run = this.opts.spawn ?? spawn;
    let child: RuntimeChild;
    try {
      child = run(
        this.daemonPath(),
        ["daemon", "run", "--config", this.configPath(), "--data-dir", this.dataDir],
        { env: this.childEnv(), stdio: ["ignore", "pipe", "pipe"] },
      );
    } catch (failure) {
      this.error = { reason: "spawn_failed", detail: messageOf(failure) };
      this.scheduleRestart();
      return;
    }
    // The Daemon reports why it refused to start on its own streams; keep that line so the runtime
    // can explain itself instead of only retrying in the background.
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
        // The exit was requested to apply new settings, so it is not a failure.
        this.restartOnExit = false;
        this.startDaemon();
        return;
      }
      this.error = daemonError(output) ?? { reason: "exited", detail: lastLine(output) };
      this.emitStatus();
      if (this.stopping) return;
      // A crashed Daemon should not leave the local runtime silently offline.
      this.scheduleRestart();
    });
  }

  /** Replaces the running Daemon after its configuration changed, waiting for it to exit first. */
  private reload(): void {
    // The app is quitting: the runtime must not come back after its last stop.
    if (this.stopping) return;
    const child = this.child;
    if (!child) {
      if (this.registrations().length > 0) this.startDaemon();
      return;
    }
    this.restartOnExit = true;
    try {
      child.kill("SIGTERM");
    } catch {
      /* The process already exited. */
    }
    // A Daemon that ignores SIGTERM is killed, so no second one runs beside the old settings.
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

  private scheduleRestart(): void {
    if (this.stopping || this.registrations().length === 0) return;
    if (this.restartTimer) return;
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null;
      if (!this.stopping && this.registrations().length > 0) this.startDaemon();
    }, RESTART_DELAY_MS);
    this.restartTimer.unref?.();
  }

  /** Writes the Daemon configuration: private directories, the shipped Pi, and no self-update. */
  private prepare(): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    // Tool detection runs the shipped Pi before any Agent home exists; this directory keeps that
    // probe from writing auth or model cache files into the user's ~/.pi.
    mkdir(this.piDir(), { recursive: true, mode: 0o700 });
    this.writeCursorOverlayFlag(this.desktopCursorOverlay);
    // Limits the user changed stay, while paths and the bundled Pi follow this installation.
    const current = this.readConfig();
    const tools = typeof current.tools === "object" && current.tools !== null ? current.tools : {};
    this.writeConfig({
      ...current,
      data_dir: this.dataDir,
      workspace_root: path.join(this.dataDir, "workspaces"),
      log_file: path.join(this.dataDir, "daemon.log"),
      log_level: "info",
      capacity: this.settings().capacity,
      run_timeout: current.run_timeout ?? formatDuration(DEFAULT_LOCAL_RUNTIME_SETTINGS.runTimeoutMinutes),
      run_idle_timeout:
        current.run_idle_timeout ?? formatDuration(DEFAULT_LOCAL_RUNTIME_SETTINGS.idleTimeoutMinutes),
      tools: { ...tools, pi: this.piPath() },
    });
  }

  /** Reads the configuration file; a missing or broken file falls back to the defaults. */
  private readConfig(): Record<string, unknown> {
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = this.configPath();
    if (!exists(file)) return {};
    try {
      const parsed = JSON.parse(readFile(file, "utf8")) as unknown;
      return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
    } catch {
      return {};
    }
  }

  /** Writes through a temporary file so a crash never leaves a half-written configuration. */
  private writeConfig(config: Record<string, unknown>): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    const target = this.configPath();
    const temporary = `${target}.tmp`;
    writeFile(temporary, `${JSON.stringify(config, null, 2)}\n`, { mode: 0o600 });
    fs.renameSync(temporary, target);
  }

  private registrations(): Registration[] {
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = path.join(this.dataDir, "registrations.json");
    if (!exists(file)) return [];
    try {
      const parsed = JSON.parse(readFile(file, "utf8")) as { registrations?: Registration[] };
      const items = Array.isArray(parsed.registrations) ? parsed.registrations : [];
      return items.filter(
        (item) => typeof item.control_plane_url === "string" && typeof item.workspace_id === "string",
      );
    } catch {
      return [];
    }
  }

  private owners(): Record<string, string> {
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = path.join(this.dataDir, "owners.json");
    if (!exists(file)) return {};
    try {
      const parsed = JSON.parse(readFile(file, "utf8")) as { workspaces?: Record<string, string> };
      return parsed.workspaces && typeof parsed.workspaces === "object" ? parsed.workspaces : {};
    } catch {
      return {};
    }
  }

  private recordOwner(workspaceId: string, userId: string): void {
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    const workspaces = { ...this.owners(), [workspaceId]: userId };
    writeFile(path.join(this.dataDir, "owners.json"), `${JSON.stringify({ workspaces }, null, 2)}\n`, {
      mode: 0o600,
    });
  }

  private removeOwner(workspaceId: string): void {
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = path.join(this.dataDir, "owners.json");
    if (!exists(file)) return;
    const workspaces = { ...this.owners() };
    if (!(workspaceId in workspaces)) return;
    delete workspaces[workspaceId];
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    writeFile(file, `${JSON.stringify({ workspaces }, null, 2)}\n`, { mode: 0o600 });
  }

  private standaloneWorkspaces(): string[] {
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = path.join(this.dataDir, "preferences.json");
    if (!exists(file)) return [];
    try {
      const parsed = JSON.parse(readFile(file, "utf8")) as { standaloneWorkspaces?: unknown };
      if (!Array.isArray(parsed.standaloneWorkspaces)) return [];
      const unique = new Set<string>();
      for (const entry of parsed.standaloneWorkspaces) {
        if (typeof entry === "string" && entry.trim()) unique.add(entry.trim());
      }
      return Array.from(unique);
    } catch {
      return [];
    }
  }

  private writeStandaloneWorkspaces(workspaces: string[]): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    const target = path.join(this.dataDir, "preferences.json");
    const temporary = `${target}.tmp`;
    writeFile(temporary, `${JSON.stringify({ standaloneWorkspaces: workspaces }, null, 2)}\n`, { mode: 0o600 });
    fs.renameSync(temporary, target);
  }

  private addStandalonePreference(workspaceId: string): void {
    const current = this.standaloneWorkspaces();
    if (current.includes(workspaceId)) return;
    this.writeStandaloneWorkspaces([...current, workspaceId]);
  }

  private removeStandalonePreference(workspaceId: string): void {
    const current = this.standaloneWorkspaces();
    if (!current.includes(workspaceId)) return;
    this.writeStandaloneWorkspaces(current.filter((item) => item !== workspaceId));
  }

  /**
   * Checks whether a standalone Daemon data directory owns (or just dropped via credential
   * revocation) the target workspace, and counts any other workspaces still registered there.
   */
  private async inspectStandaloneDataDir(
    candidateDir: string,
    workspaceId: string,
    exec: CommandRunner,
    env: NodeJS.ProcessEnv,
  ): Promise<{ matched: boolean; stillRegistered: boolean; otherWorkspaces: number }> {
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const exists = this.opts.fsExists ?? fs.existsSync;
    const regFile = path.join(candidateDir, "registrations.json");

    let registrations: Array<{ workspace_id?: string }> | null = null;
    if (exists(regFile)) {
      try {
        const parsed = JSON.parse(readFile(regFile, "utf8")) as { registrations?: Array<{ workspace_id?: string }> };
        if (Array.isArray(parsed.registrations)) registrations = parsed.registrations;
      } catch {
        registrations = null;
      }
    }

    let recentRegistrations: Array<{ workspace_id?: string; kind?: string; at?: string }> = [];
    if (registrations === null || !registrations.some((item) => item.workspace_id === workspaceId)) {
      try {
        const { stdout } = await exec(this.daemonPath(), ["daemon", "status", "--data-dir", candidateDir], {
          env,
          timeout: 10_000,
        });
        const parsed = parseJsonObject<{
          registrations?: Array<{ workspace_id?: string }>;
          recent_registrations?: Array<{ workspace_id?: string; kind?: string; at?: string }>;
        }>(stdout);
        if (Array.isArray(parsed?.registrations)) registrations = parsed.registrations;
        if (Array.isArray(parsed?.recent_registrations)) recentRegistrations = parsed.recent_registrations;
      } catch {
        /* Ignore unreadable or inaccessible standalone data directories. */
      }
    }

    const items = (registrations ?? []).filter(
      (item): item is { workspace_id: string } => typeof item.workspace_id === "string" && item.workspace_id.trim() !== "",
    );
    const stillRegistered = items.some((item) => item.workspace_id === workspaceId);
    const otherWorkspaces = items.filter((item) => item.workspace_id !== workspaceId).length;
    if (stillRegistered) {
      return { matched: true, stillRegistered: true, otherWorkspaces };
    }

    // If the standalone Daemon beat us with a heartbeat during desktop enrollment and already pruned
    // the revoked workspace locally, recent_registrations still proves it belonged to this workspace.
    const cutoff = Date.now() - 2 * 60_000;
    const recentlyRevoked = recentRegistrations.some((entry) => {
      if (entry.workspace_id !== workspaceId) return false;
      if (entry.kind !== "registration.revoked" && entry.kind !== "registration.unenrolled") return false;
      if (!entry.at) return true;
      const ts = Date.parse(entry.at);
      return Number.isNaN(ts) || ts >= cutoff;
    });
    if (recentlyRevoked) {
      return { matched: true, stillRegistered: false, otherWorkspaces };
    }
    return { matched: false, stillRegistered: false, otherWorkspaces: 0 };
  }

  private removeRegistration(workspaceId: string): void {
    const exists = this.opts.fsExists ?? fs.existsSync;
    const readFile = this.opts.readFile ?? fs.readFileSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    const file = path.join(this.dataDir, "registrations.json");
    if (!exists(file)) return;
    try {
      const parsed = JSON.parse(readFile(file, "utf8")) as { registrations?: Registration[] };
      const items = Array.isArray(parsed.registrations) ? parsed.registrations : [];
      const filtered = items.filter((item) => item.workspace_id !== workspaceId);
      if (filtered.length === items.length) return;
      const temporary = `${file}.tmp`;
      writeFile(temporary, `${JSON.stringify({ ...parsed, registrations: filtered }, null, 2)}\n`, { mode: 0o600 });
      fs.renameSync(temporary, file);
    } catch {
      /* Leave unreadable file untouched; enrollment will rewrite it. */
    }
  }

  private emitStatus(status?: LocalRuntimeStatus): void {
    if (!this.opts.onStatus) return;
    this.opts.onStatus(status ?? this.status());
  }

  private watchRegistrations(): void {
    if (this.watcher || !this.opts.onStatus) return;
    const exists = this.opts.fsExists ?? fs.existsSync;
    if (!exists(this.dataDir)) return;
    try {
      this.watcher = fs.watch(this.dataDir, (_event, filename) => {
        if (filename && filename !== "registrations.json") return;
        if (this.watchDebounce) clearTimeout(this.watchDebounce);
        this.watchDebounce = setTimeout(() => {
          this.watchDebounce = null;
          // If the Daemon dropped the last revoked registration on its own, stop the idle child.
          if (this.registrations().length === 0 && this.child && !this.stopping) {
            this.stopChild();
          }
          this.emitStatus();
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

  private stopWatcher(): void {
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

  private async prepareShellPath(): Promise<void> {
    if (this.platform === "win32" || this.opts.resolveUserShellPath) return;
    await warmUserShellPath({ platform: this.platform });
  }

  private childEnv(): NodeJS.ProcessEnv {
    const shellPath =
      this.platform === "win32"
        ? ""
        : (this.opts.resolveUserShellPath?.() ?? getCachedUserShellPath({ platform: this.platform }));
    const mergedPath = mergeEnvPath({
      platform: this.platform,
      prependDirs: [this.binDir],
      processPath: process.env.PATH,
      shellPath,
    });
    const env: NodeJS.ProcessEnv = {
      ...process.env,
      PODGENTS_DAEMON_DESKTOP: "1",
      PATH: mergedPath,
      // The launcher reuses Electron's own Node to run the pinned bundled Pi build.
      PODGENTS_DESKTOP_NODE: this.nodePath(),
      PODGENTS_DESKTOP_PI_SCRIPT: piScript(bundledPiDir(this.opts.resourcesPath)),
      AGENT_BROWSER_SKILLS_DIR: path.join(this.runtimeRoot, "agent-browser", "skill-data"),
      AGENT_BROWSER_NAMESPACE: this.agentBrowserNamespace(),
      // Keep desktop automation state inside the app directory instead of the user's home.
      AGENT_DESKTOP_HOME: path.join(this.dataDir, "agent-desktop"),
      PODGENTS_DESKTOP_CURSOR_OVERLAY: this.desktopCursorOverlay ? "1" : "0",
    };
    if (this.platform === "win32") {
      for (const key of Object.keys(env)) {
        if (key !== "PATH" && key.toLowerCase() === "path") delete env[key];
      }
    }
    // Every bundled tool run draws on the session started with the runtime; without one the
    // variable stays off so a shell-level value cannot make runs report to another session.
    if (this.agentCursor) env.AGENT_DESKTOP_SESSION = this.agentCursor.id;
    else delete env.AGENT_DESKTOP_SESSION;
    const cursorAssets = resolveAgentCursorAssets(this.opts.resourcesPath);
    if (cursorAssets) {
      env.PODGENTS_DESKTOP_CURSOR_IMAGE = cursorAssets.arrowPath;
      env.PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE = cursorAssets.pointerPath;
    } else {
      delete env.PODGENTS_DESKTOP_CURSOR_IMAGE;
      delete env.PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE;
    }
    const bridge = this.opts.foregroundBridge?.() ?? null;
    if (bridge?.url && bridge.token) {
      env.PODGENTS_FOREGROUND_URL = bridge.url;
      env.PODGENTS_FOREGROUND_TOKEN = bridge.token;
    } else {
      delete env.PODGENTS_FOREGROUND_URL;
      delete env.PODGENTS_FOREGROUND_TOKEN;
    }
    delete env.ELECTRON_RUN_AS_NODE;
    // The Daemon itself never needs the one-time enrollment token.
    delete env.PODGENTS_DAEMON_CONNECT_TOKEN;
    // The Daemon sets this only for the Pi it ships; machine tools must read their own config.
    delete env.PI_CODING_AGENT_DIR;
    return env;
  }

  /**
   * Electron executable used as the Node runtime for Pi. On macOS the bundle's helper binary runs
   * the same framework while staying out of the Dock, so one Pi process does not add an app icon.
   */
  private nodePath(): string {
    return resolveDesktopNodePath(this.opts.execPath, this.platform, this.opts.fsExists ?? fs.existsSync);
  }

  private daemonPath(): string {
    return path.join(this.binDir, this.platform === "win32" ? "podgents.exe" : "podgents");
  }

  private piPath(): string {
    return path.join(this.binDir, this.platform === "win32" ? "pi.exe" : "pi");
  }

  private piDir(): string {
    return path.join(this.dataDir, "pi");
  }

  private configPath(): string {
    return path.join(this.dataDir, "daemon.json");
  }

  /** Persists the desktop cursor overlay preference for the daemon to read without restarting. */
  private writeCursorOverlayFlag(enabled: boolean): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    const desktopHome = path.join(this.dataDir, "agent-desktop");
    try {
      mkdir(desktopHome, { recursive: true, mode: 0o700 });
      writeFile(path.join(desktopHome, ".podgents-cursor-overlay"), enabled ? "1\n" : "0\n", { mode: 0o600 });
    } catch {
      /* Best-effort: the environment variable still applies on the next daemon launch. */
    }
  }
}

/** Reads the Daemon's own JSON failure report; it prints one indented object. */
function daemonError(output: string): LocalRuntimeError | null {
  const text = firstJsonObject(output);
  if (!text) return null;
  try {
    const parsed = JSON.parse(text) as {
      error?: string;
      holder?: { pid?: number; version?: string; data_dir?: string };
    };
    if (!parsed.error) return null;
    const error: LocalRuntimeError = { reason: parsed.error };
    if (parsed.holder) {
      error.holder = {
        pid: parsed.holder.pid,
        version: parsed.holder.version,
        dataDir: parsed.holder.data_dir,
      };
    }
    return error;
  } catch {
    return null;
  }
}

/** Slices the first balanced JSON object out of mixed output, ignoring braces inside strings. */
function firstJsonObject(output: string): string | null {
  const start = output.indexOf("{");
  if (start < 0) return null;
  let depth = 0;
  let inString = false;
  let escaped = false;
  for (let index = start; index < output.length; index += 1) {
    const char = output[index];
    if (inString) {
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === '"') inString = false;
      continue;
    }
    if (char === '"') inString = true;
    else if (char === "{") depth += 1;
    else if (char === "}") {
      depth -= 1;
      if (depth === 0) return output.slice(start, index + 1);
    }
  }
  return null;
}

function lastLine(output: string): string | undefined {
  const lines = output
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  return lines.at(-1);
}

function messageOf(failure: unknown): string | undefined {
  return failure instanceof Error ? failure.message : undefined;
}

/**
 * Resolves the Electron helper executable used as the Node runtime on macOS so spawned tools
 * run under the same helper bundle identity without adding a second Dock icon.
 */
export function resolveDesktopNodePath(
  execPath: string,
  platform: NodeJS.Platform = process.platform,
  fsExists: (target: string) => boolean = fs.existsSync,
): string {
  if (platform !== "darwin") return execPath;
  const name = path.basename(execPath);
  const helper = path.join(
    path.dirname(execPath),
    "..",
    "Frameworks",
    `${name} Helper.app`,
    "Contents",
    "MacOS",
    `${name} Helper`,
  );
  return fsExists(helper) ? helper : execPath;
}

function clampInteger(value: unknown, min: number, max: number, fallback: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, Math.round(value)));
}

/** Reads a Daemon duration (`0s`, `30m`, `1h30m`) as whole minutes. */
function durationMinutes(value: unknown): number | undefined {
  if (typeof value !== "string") return undefined;
  const text = value.trim();
  if (text === "") return undefined;
  const segment = /(\d+(?:\.\d+)?)(h|ms|m|s)/g;
  let total = 0;
  let consumed = 0;
  for (let match = segment.exec(text); match; match = segment.exec(text)) {
    if (match.index !== consumed) return undefined;
    const amount = Number(match[1]);
    const unit = match[2];
    total += unit === "h" ? amount * 60 : unit === "m" ? amount : unit === "s" ? amount / 60 : amount / 60_000;
    consumed = match.index + match[0].length;
  }
  return consumed === text.length ? Math.round(total) : undefined;
}

function formatDuration(minutes: number): string {
  if (minutes <= 0) return "0s";
  return minutes % 60 === 0 ? `${minutes / 60}h` : `${minutes}m`;
}

/** Reads the computer's hardware identity hash from the bundled Daemon; fails silently when unavailable. */
async function readDaemonDeviceId(command: string, env: NodeJS.ProcessEnv): Promise<string | undefined> {
  try {
    const { stdout } = await execFileAsync(command, ["daemon", "device-id"], { env, timeout: 5_000 });
    const parsed = JSON.parse(stdout) as { device_id?: unknown };
    return typeof parsed.device_id === "string" && parsed.device_id.trim() ? parsed.device_id.trim() : undefined;
  } catch {
    return undefined;
  }
}

/** Runs the Daemon's own enrollment command; failures surface the command's diagnostic text. */
async function defaultEnroll(
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
): Promise<void> {
  try {
    await execFileAsync(command, args, options);
  } catch (error) {
    const failure = error as { stderr?: string; stdout?: string; message?: string };
    const detail = `${failure.stderr ?? ""}`.trim() || `${failure.stdout ?? ""}`.trim();
    throw new Error(detail || failure.message || "Enrollment failed");
  }
}

/** Runs a bundled Daemon subcommand and returns its stdout/stderr; failures surface diagnostic text. */
async function defaultCommand(
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
): Promise<{ stdout: string; stderr: string }> {
  try {
    const result = await execFileAsync(command, args, options);
    return { stdout: String(result.stdout ?? ""), stderr: String(result.stderr ?? "") };
  } catch (error) {
    const failure = error as { stderr?: string; stdout?: string; message?: string };
    const detail = `${failure.stderr ?? ""}`.trim() || `${failure.stdout ?? ""}`.trim();
    throw new Error(detail || failure.message || "Daemon command failed");
  }
}

function parseJsonObject<T>(output: string): T | null {
  const text = firstJsonObject(output);
  if (!text) return null;
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}

function samePath(left: string, right: string): boolean {
  const a = path.resolve(left);
  const b = path.resolve(right);
  if (a === b) return true;
  try {
    return fs.realpathSync(a) === fs.realpathSync(b);
  } catch {
    return false;
  }
}

function defaultStandaloneDaemonDirs(platform: NodeJS.Platform): string[] {
  const dirs: string[] = [];
  if (platform === "win32") {
    const localAppData = process.env.LOCALAPPDATA || (process.env.USERPROFILE ? path.join(process.env.USERPROFILE, "AppData", "Local") : "");
    if (localAppData) dirs.push(path.join(localAppData, "PodGents"));
    if (process.env.ProgramData) dirs.push(path.join(process.env.ProgramData, "PodGents"));
    return dirs;
  }
  const xdg = process.env.XDG_DATA_HOME?.trim();
  if (xdg) dirs.push(path.join(xdg, "podgents"));
  const home = os.homedir();
  if (home) dirs.push(path.join(home, ".local", "share", "podgents"));
  if (platform === "linux") dirs.push("/var/lib/podgents");
  return dirs;
}

/** Base address without trailing slashes; a sub-path deployment must keep its path. */
function normalizeUrl(value: string | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
    return `${url.origin}${url.pathname.replace(/\/+$/, "")}`;
  } catch {
    return undefined;
  }
}
