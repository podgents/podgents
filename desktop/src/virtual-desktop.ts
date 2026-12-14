import { execFile, spawn, type ChildProcess } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { promisify } from "node:util";

import { getCachedUserShellPath, mergeEnvPath, warmUserShellPath } from "./shell-path";

/**
 * Coordinates the optional isolated Linux virtual desktop via the bundled Daemon CLI,
 * streaming preparation progress to the renderer and keeping stream tokens out of main-window IPC.
 */

export type VirtualDesktopState =
  | "off"
  | "preparing"
  | "starting"
  | "running"
  | "sleeping"
  | "error"
  | "unavailable";

export type VirtualDesktopBackend = "auto" | "xvfb" | "boxlite" | "docker";
export type VirtualDesktopProfile = "light" | "standard" | "plus";

export interface VirtualDesktopStatus {
  enabled: boolean;
  state: VirtualDesktopState;
  backend?: string;
  preferred_backend?: VirtualDesktopBackend;
  supported_backends?: string[];
  resolution?: string;
  profile?: VirtualDesktopProfile;
  idle_sleep_minutes?: number;
  mount_workspace?: boolean;
  image?: string;
  running_image?: string;
  image_digest?: string;
  progress?: number;
  progress_phase?: string;
  can_setup?: boolean;
  error_reason?: string;
}

export interface VirtualDesktopConfigPatch {
  enabled?: boolean;
  backend?: VirtualDesktopBackend;
  resolution?: string;
  profile?: VirtualDesktopProfile;
  idle_sleep_minutes?: number;
  mount_workspace?: boolean;
  image?: string;
}

export interface VirtualDesktopActionOptions {
  /** Forces re-pulling the configured OCI image even if a local image with the same tag exists. */
  pull?: boolean;
}

export interface VirtualDesktopStreamAuth {
  port: number;
  token: string;
}

export interface VirtualDesktopControllerOptions {
  /** Absolute path to the bundled Daemon executable (`podgents-daemon` or `podgents`). */
  daemonBinary: string;
  /** Daemon data directory (`<userData>/runtime`). */
  runtimeDataDir: string;
  /** Optional platform override for tests. */
  platform?: NodeJS.Platform;
  /** Optional command runner override for unit tests. */
  exec?: (
    command: string,
    args: string[],
    options: { env: NodeJS.ProcessEnv; timeout: number },
  ) => Promise<{ stdout: string; stderr: string }>;
  /** Invoked whenever virtual desktop status or preparation progress changes. */
  onStatus?: (status: VirtualDesktopStatus) => void;
  /** Resolves the user's login shell PATH; injectable for unit tests. */
  resolveUserShellPath?: () => string;
}

const execFileAsync = promisify(execFile);
const DEFAULT_TIMEOUT_MS = 45_000;

/** Official Docker Desktop download page opened when manual fallback is needed. */
export const DOCKER_DESKTOP_DOWNLOAD_URL = "https://www.docker.com/products/docker-desktop/";

export const VIRTUAL_DESKTOP_SESSION_ID = "virtual:vdesktop";

/** Reads loopback x11stage port and bearer token directly from the 0600 local state file. */
export function readVirtualDesktopStreamAuth(stateFilePath: string): VirtualDesktopStreamAuth | null {
  try {
    const raw = fs.readFileSync(stateFilePath, "utf8");
    const parsed = JSON.parse(raw) as {
      enabled?: unknown;
      state?: unknown;
      stream_port?: unknown;
      stream_token?: unknown;
    };
    if (
      parsed.enabled !== true ||
      parsed.state !== "running" ||
      typeof parsed.stream_port !== "number" ||
      !Number.isInteger(parsed.stream_port) ||
      parsed.stream_port <= 0 ||
      typeof parsed.stream_token !== "string" ||
      !parsed.stream_token
    ) {
      return null;
    }
    return { port: parsed.stream_port, token: parsed.stream_token };
  } catch {
    return null;
  }
}

export class VirtualDesktopController {
  private readonly opts: VirtualDesktopControllerOptions;
  private readonly statePath: string;
  private readonly configPath: string;
  private activeChild: ChildProcess | null = null;
  private activeActionToken = 0;
  private preparingAction = false;
  private readonly canceledChildren = new WeakSet<ChildProcess>();
  private lastStatus: VirtualDesktopStatus = {
    enabled: false,
    state: "off",
    preferred_backend: "auto",
    resolution: "1280x800",
    profile: "standard",
    idle_sleep_minutes: 30,
    mount_workspace: true,
  };

  constructor(options: VirtualDesktopControllerOptions) {
    this.opts = options;
    this.statePath = path.join(options.runtimeDataDir, "vdesktop", "state.json");
    this.configPath = path.join(options.runtimeDataDir, "daemon.yaml");
  }

  /** Returns the path to `<runtimeDataDir>/vdesktop/state.json`. */
  stateFilePath(): string {
    return this.statePath;
  }

  /** Returns the loopback bearer auth token for main-process WebSocket header injection only. */
  streamAuth(): VirtualDesktopStreamAuth | null {
    return readVirtualDesktopStreamAuth(this.statePath);
  }

  /** Queries current redacted status via the bundled Daemon CLI. */
  async status(): Promise<VirtualDesktopStatus> {
    if (!this.binaryExists()) {
      const next: VirtualDesktopStatus = { ...this.lastStatus, state: "unavailable", error_reason: "runtime_unavailable" };
      this.publish(next);
      return next;
    }
    try {
      const { stdout } = await this.runCli(["status"], 15_000);
      const parsed = JSON.parse(stdout.trim()) as VirtualDesktopStatus;
      this.publish(parsed);
      return parsed;
    } catch {
      return this.lastStatus;
    }
  }

  /** Applies a validated partial configuration update to daemon.yaml. */
  async updateConfig(patch: VirtualDesktopConfigPatch): Promise<VirtualDesktopStatus> {
    const { stdout } = await this.runCli(["config", "--json", JSON.stringify(patch)], 20_000);
    const parsed = JSON.parse(stdout.trim()) as VirtualDesktopStatus;
    this.publish(parsed);
    return parsed;
  }

  /** Automatically installs, upgrades, starts, or repairs Docker prerequisites with progress streaming. */
  async setup(): Promise<VirtualDesktopStatus> {
    return this.runStreamingAction("setup");
  }

  /** Pulls or refreshes the virtual desktop runtime and image without disrupting an idle desktop. */
  async prepare(options?: VirtualDesktopActionOptions): Promise<VirtualDesktopStatus> {
    return this.runStreamingAction("prepare", options);
  }

  /** Prepares (if missing) and starts the virtual desktop, emitting incremental progress events. */
  async start(options?: VirtualDesktopActionOptions): Promise<VirtualDesktopStatus> {
    return this.runStreamingAction("start", options);
  }

  /** Stops the running virtual desktop into sleeping/off state while keeping persistent files. */
  async stop(): Promise<VirtualDesktopStatus> {
    this.cancelPrepare();
    const { stdout } = await this.runCli(["stop"], DEFAULT_TIMEOUT_MS);
    const parsed = JSON.parse(stdout.trim()) as VirtualDesktopStatus;
    this.publish(parsed);
    return parsed;
  }

  /** Restarts the virtual desktop so updated resolution, profile, or image take effect. */
  async restart(options?: VirtualDesktopActionOptions): Promise<VirtualDesktopStatus> {
    return this.runStreamingAction("restart", options);
  }

  /** Wipes the virtual desktop persistent disk volume and returns to sleeping/off state. */
  async reset(): Promise<VirtualDesktopStatus> {
    this.cancelPrepare();
    const { stdout } = await this.runCli(["reset"], DEFAULT_TIMEOUT_MS);
    const parsed = JSON.parse(stdout.trim()) as VirtualDesktopStatus;
    this.publish(parsed);
    return parsed;
  }

  /** Cancels any active runtime download or image pull initiated by setup/start/restart. */
  cancelPrepare(): boolean {
    const wasPreparing = this.preparingAction;
    this.preparingAction = false;
    this.activeActionToken += 1;
    const child = this.activeChild;
    if (!child || child.killed) return wasPreparing;
    this.activeChild = null;
    this.canceledChildren.add(child);
    child.kill("SIGTERM");
    return true;
  }

  private binaryExists(): boolean {
    return Boolean(this.opts.exec) || fs.existsSync(this.opts.daemonBinary);
  }

  private baseArgs(subArgs: string[]): string[] {
    const base = path.basename(this.opts.daemonBinary).toLowerCase();
    const prefix = base === "podgents" || base === "podgents.exe" ? ["daemon", "vdesktop"] : ["vdesktop"];
    return [...prefix, "--config", this.configPath, "--data-dir", this.opts.runtimeDataDir, ...subArgs];
  }

  private async prepareShellPath(): Promise<void> {
    const platform = this.opts.platform ?? process.platform;
    if (platform === "win32" || this.opts.resolveUserShellPath) return;
    await warmUserShellPath({ platform });
  }

  private childEnv(): NodeJS.ProcessEnv {
    const platform = this.opts.platform ?? process.platform;
    const shellPath =
      platform === "win32"
        ? ""
        : (this.opts.resolveUserShellPath?.() ?? getCachedUserShellPath({ platform }));
    const mergedPath = mergeEnvPath({
      platform,
      prependDirs: [path.dirname(this.opts.daemonBinary)],
      processPath: process.env.PATH,
      shellPath,
    });
    const env: NodeJS.ProcessEnv = { ...process.env, PATH: mergedPath };
    if (platform === "win32") {
      for (const key of Object.keys(env)) {
        if (key !== "PATH" && key.toLowerCase() === "path") delete env[key];
      }
    }
    return env;
  }

  private async runCli(subArgs: string[], timeout: number): Promise<{ stdout: string; stderr: string }> {
    await this.prepareShellPath();
    const args = this.baseArgs(subArgs);
    const runner = this.opts.exec ?? ((cmd, a, o) => execFileAsync(cmd, a, o));
    return runner(this.opts.daemonBinary, args, { env: this.childEnv(), timeout });
  }

  private async runStreamingAction(
    action: "setup" | "prepare" | "start" | "restart",
    options?: VirtualDesktopActionOptions,
  ): Promise<VirtualDesktopStatus> {
    this.cancelPrepare();
    const actionToken = this.activeActionToken;
    this.preparingAction = true;
    const subArgs: string[] = [action];
    if (options?.pull && action !== "setup") {
      subArgs.push("--pull");
    }
    subArgs.push("--stream");
    const args = this.baseArgs(subArgs);
    if (action === "setup") {
      this.publish({
        ...this.lastStatus,
        state: "preparing",
        progress: 5,
        progress_phase: "setup",
        can_setup: false,
        error_reason: undefined,
      });
    } else if (action === "prepare") {
      this.publish({
        ...this.lastStatus,
        state: "preparing",
        progress: 5,
        progress_phase: "image",
        error_reason: undefined,
      });
    } else {
      this.publish({ ...this.lastStatus, state: "starting", error_reason: undefined });
    }

    await this.prepareShellPath();
    if (this.activeActionToken !== actionToken) {
      return this.status().catch(() => this.lastStatus);
    }

    const env = this.childEnv();
    return new Promise((resolve, reject) => {
      const child = spawn(this.opts.daemonBinary, args, {
        env,
        stdio: ["ignore", "pipe", "pipe"],
      });
      this.preparingAction = false;
      this.activeChild = child;

      let buf = "";
      let errBuf = "";
      let finalStatus: VirtualDesktopStatus | null = null;

      child.stdout.on("data", (chunk: Buffer | string) => {
        buf += chunk.toString();
        const lines = buf.split("\n");
        buf = lines.pop() ?? "";
        for (const rawLine of lines) {
          const line = rawLine.trim();
          if (!line) continue;
          try {
            const ev = JSON.parse(line) as {
              event?: string;
              phase?: string;
              percent?: number;
              status?: VirtualDesktopStatus;
            };
            if (ev.event === "progress") {
              const pct = typeof ev.percent === "number" ? Math.max(0, Math.min(100, Math.round(ev.percent))) : 0;
              this.publish({
                ...this.lastStatus,
                enabled: action === "setup" || action === "prepare" ? this.lastStatus.enabled : true,
                state: "preparing",
                progress: pct,
                progress_phase: typeof ev.phase === "string" ? ev.phase : this.lastStatus.progress_phase,
                error_reason: undefined,
              });
            } else if (ev.event === "status" && ev.status) {
              finalStatus = ev.status;
              this.publish(ev.status);
            }
          } catch {
            /* Ignore non-JSON diagnostic lines. */
          }
        }
      });

      child.stderr.on("data", (chunk: Buffer | string) => {
        if (errBuf.length < 4096) errBuf += chunk.toString();
      });

      child.on("error", (err) => {
        if (this.activeChild === child) this.activeChild = null;
        reject(err);
      });

      child.on("close", (code, signal) => {
        if (this.activeChild === child) this.activeChild = null;
        if (this.canceledChildren.has(child) || signal === "SIGTERM" || signal === "SIGINT") {
          void this.status().then(resolve, () => resolve(this.lastStatus));
          return;
        }
        if (action === "setup" && finalStatus) {
          resolve(finalStatus);
          return;
        }
        if (code === 0) {
          if (finalStatus) {
            resolve(finalStatus);
            return;
          }
          void this.status().then(resolve, () => resolve(this.lastStatus));
          return;
        }
        if (!finalStatus) {
          const failed: VirtualDesktopStatus = {
            ...this.lastStatus,
            state: "error",
            progress: 0,
            progress_phase: undefined,
            error_reason: action === "setup" ? "setup_failed" : "start_failed",
          };
          this.publish(failed);
        }
        reject(new Error(errBuf.trim() || `virtual desktop ${action} failed (exit ${code ?? -1})`));
      });
    });
  }

  private publish(next: VirtualDesktopStatus): void {
    this.lastStatus = next;
    this.opts.onStatus?.(next);
  }
}
