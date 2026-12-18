import fs from "node:fs";
import path from "node:path";

import type { AgentCursorSession, AgentCursorStyle } from "../agent-cursor";
import { bundledPiDir, readPiVersion } from "../lib/pi-versions";
import { warmUserShellPath } from "../shell-path";
import { buildLocalRuntimeChildEnv } from "./env";
import { defaultCommand, defaultEnroll, normalizeUrl, readDaemonDeviceId } from "./helpers";
import { DaemonSupervisor } from "./process";
import { stopStandaloneDaemonInstance } from "./standalone";
import { LocalRuntimeStorage } from "./storage";
import {
  DEFAULT_AGENT_BROWSER_NAMESPACE,
  type LocalRuntimeEnableInput,
  type LocalRuntimeOptions,
  type LocalRuntimeSettings,
  type LocalRuntimeStatus,
  type StopStandaloneResult,
} from "./types";

/**
 * Runtime bundled with the desktop app: a Daemon plus the Pi client, both shipped inside the
 * package so the user never installs either. It enrolls as the current user's own machine and
 * keeps every file inside the app's data directory.
 */
export class LocalRuntime {
  private readonly runtimeRoot: string;
  private readonly binDir: string;
  private readonly dataDir: string;
  private readonly platform: NodeJS.Platform;
  private readonly opts: LocalRuntimeOptions;
  private readonly storage: LocalRuntimeStorage;
  private readonly supervisor: DaemonSupervisor;
  private agentCursor: AgentCursorSession | null = null;
  private desktopCursorOverlay: boolean;
  private foregroundCursorStyle: AgentCursorStyle | null = null;
  private cachedDeviceId: string | undefined = undefined;
  private deviceIdResolved = false;

  constructor(options: LocalRuntimeOptions) {
    this.opts = options;
    this.platform = options.platform ?? process.platform;
    this.runtimeRoot = path.join(options.resourcesPath, "runtime");
    this.binDir = path.join(this.runtimeRoot, "bin");
    this.dataDir = path.join(options.dataDir, "runtime");
    this.storage = new LocalRuntimeStorage(this.dataDir, options);
    this.desktopCursorOverlay = options.desktopCursorOverlay === true;
    this.supervisor = new DaemonSupervisor({
      daemonPath: () => this.daemonPath(),
      configPath: () => this.storage.configPath(),
      dataDir: this.dataDir,
      childEnv: () => this.childEnv(),
      hasRegistrations: () => this.storage.registrations().length > 0,
      onStatusChange: () => this.emitStatus(),
      opts: options,
    });
  }

  /** True when this package actually contains the bundled Daemon and Pi. */
  available(): boolean {
    const exists = this.opts.fsExists ?? fs.existsSync;
    return exists(this.daemonPath()) && exists(this.piPath());
  }

  status(): LocalRuntimeStatus {
    if (!this.available()) return { state: "unavailable" };
    const piVersion = this.bundledPiVersion();
    const standaloneWorkspaces = this.storage.standaloneWorkspaces();
    const registrations = this.storage.registrations();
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
    const storedOwners = this.storage.owners();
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
    const error = this.supervisor.error();
    if (error) status.error = error;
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
    if (this.storage.registrations().length === 0) return;
    await this.prepareShellPath();
    await this.prepareAgentCursor();
    this.storage.prepare(this.piPath(), this.desktopCursorOverlay);
    this.supervisor.start();
    this.supervisor.watchRegistrations();
  }

  /** Version of the client shipped inside this package. */
  bundledPiVersion(): string | undefined {
    return readPiVersion(bundledPiDir(this.opts.resourcesPath));
  }

  /** Daemon limits currently stored for this computer. */
  settings(): LocalRuntimeSettings {
    return this.storage.settings();
  }

  /**
   * Stores new limits and restarts the Daemon, which reads its configuration once at startup.
   * A run in progress on this computer is interrupted by the restart.
   */
  saveSettings(input: Partial<LocalRuntimeSettings>): LocalRuntimeSettings {
    const next = this.storage.saveSettings(input);
    this.supervisor.reload();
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
    this.storage.prepare(this.piPath(), this.desktopCursorOverlay);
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
        this.storage.configPath(),
        "--data-dir",
        this.dataDir,
      ],
      { env, timeout: 30_000 },
    );
    this.storage.recordOwner(workspaceId, userId);
    this.storage.removeStandalonePreference(workspaceId);
    // Restart the running Daemon so it picks up the newly written registration credential.
    if (this.supervisor.isRunning()) {
      this.supervisor.stopChild();
    }
    this.supervisor.start();
    this.supervisor.watchRegistrations();
    const next = this.status();
    this.emitStatus(next);
    return next;
  }

  /**
   * Disconnects this computer's bundled Daemon from a single workspace locally.
   * Registrations for other workspaces stay intact; if none remain, the Daemon process stops.
   */
  async disable(workspaceId: string): Promise<LocalRuntimeStatus> {
    const trimmed = workspaceId.trim();
    if (trimmed) {
      await this.removeRegistration(trimmed);
      this.storage.removeOwner(trimmed);
    }
    return this.finishWorkspaceRemoval();
  }

  /**
   * Records that this workspace should keep using an existing standalone Daemon instead of
   * enrolling the bundled desktop runtime, and clears any local bundled registration for it.
   */
  async keepStandalone(workspaceId: string): Promise<LocalRuntimeStatus> {
    const trimmed = workspaceId.trim();
    if (trimmed) {
      await this.removeRegistration(trimmed);
      this.storage.addStandalonePreference(trimmed);
      this.storage.removeOwner(trimmed);
    }
    return this.finishWorkspaceRemoval();
  }

  /**
   * Unenrolls the given workspace from a local standalone Daemon on this host and stops/uninstalls
   * the standalone Daemon service only when no other workspaces remain registered on it.
   */
  async stopStandaloneDaemon(workspaceId: string): Promise<StopStandaloneResult> {
    const trimmed = workspaceId.trim();
    if (!trimmed || !this.available()) return { outcome: "not_found" };
    await this.prepareShellPath();
    return stopStandaloneDaemonInstance({
      workspaceId: trimmed,
      dataDir: this.dataDir,
      daemonPath: this.daemonPath(),
      platform: this.platform,
      opts: this.opts,
      env: this.childEnv(),
    });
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
    this.storage.writeCursorOverlayFlag(next);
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
    this.supervisor.stopWatcher();
    this.supervisor.stopChild();
    this.stopAgentCursor();
  }

  private finishWorkspaceRemoval(): LocalRuntimeStatus {
    const remaining = this.storage.registrations();
    if (remaining.length === 0) {
      this.supervisor.stopChild();
      this.stopAgentCursor();
    } else if (this.supervisor.isRunning()) {
      this.supervisor.reload();
    }
    const next = this.status();
    this.emitStatus(next);
    return next;
  }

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

  private async removeRegistration(workspaceId: string): Promise<void> {
    const exists = this.opts.fsExists ?? fs.existsSync;
    if (!exists(path.join(this.dataDir, "registrations.json"))) return;
    const exec = this.opts.exec ?? defaultCommand;
    await exec(
      this.daemonPath(),
      ["daemon", "unenroll", "--config", this.storage.configPath(), "--data-dir", this.dataDir, "--workspace", workspaceId],
      { env: this.childEnv(), timeout: 10_000 },
    );
  }

  private emitStatus(status?: LocalRuntimeStatus): void {
    if (!this.opts.onStatus) return;
    this.opts.onStatus(status ?? this.status());
  }

  private async prepareShellPath(): Promise<void> {
    if (this.platform === "win32" || this.opts.resolveUserShellPath) return;
    await warmUserShellPath({ platform: this.platform });
  }

  private childEnv(): NodeJS.ProcessEnv {
    return buildLocalRuntimeChildEnv({
      platform: this.platform,
      runtimeRoot: this.runtimeRoot,
      binDir: this.binDir,
      dataDir: this.dataDir,
      opts: this.opts,
      agentCursor: this.agentCursor,
      agentBrowserNamespace: this.agentBrowserNamespace(),
      desktopCursorOverlay: this.desktopCursorOverlay,
    });
  }

  private daemonPath(): string {
    return path.join(this.binDir, this.platform === "win32" ? "podgents.exe" : "podgents");
  }

  private piPath(): string {
    return path.join(this.binDir, this.platform === "win32" ? "pi.exe" : "pi");
  }
}
