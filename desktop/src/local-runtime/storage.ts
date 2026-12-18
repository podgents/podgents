import fs from "node:fs";
import path from "node:path";

import { clampInteger, durationMinutes, formatDuration } from "./helpers";
import {
  DEFAULT_LOCAL_RUNTIME_SETTINGS,
  type LocalRuntimeOptions,
  type LocalRuntimeSettings,
  type Registration,
} from "./types";

const MIN_CAPACITY = 1;
const MAX_CAPACITY = 8;
const MAX_TIMEOUT_MINUTES = 24 * 60;

/** Persists and reads daemon configuration, registrations, owners, and preferences. */
export class LocalRuntimeStorage {
  constructor(
    private readonly dataDir: string,
    private readonly opts: LocalRuntimeOptions,
  ) {}

  configPath(): string {
    return path.join(this.dataDir, "daemon.json");
  }

  piDir(): string {
    return path.join(this.dataDir, "pi");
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

  /** Stores clamped limits and returns the normalized settings. */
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
    return next;
  }

  /** Writes the Daemon configuration: private directories, the shipped Pi, and no self-update. */
  prepare(piPath: string, desktopCursorOverlay: boolean): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    // Tool detection runs the shipped Pi before any Agent home exists; this directory keeps that
    // probe from writing auth or model cache files into the user's ~/.pi.
    mkdir(this.piDir(), { recursive: true, mode: 0o700 });
    this.writeCursorOverlayFlag(desktopCursorOverlay);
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
      tools: { ...tools, pi: piPath },
    });
  }

  /** Reads the configuration file; a missing or broken file falls back to the defaults. */
  readConfig(): Record<string, unknown> {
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
  writeConfig(config: Record<string, unknown>): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    const target = this.configPath();
    const temporary = `${target}.tmp`;
    writeFile(temporary, `${JSON.stringify(config, null, 2)}\n`, { mode: 0o600 });
    fs.renameSync(temporary, target);
  }

  registrations(): Registration[] {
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

  owners(): Record<string, string> {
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

  recordOwner(workspaceId: string, userId: string): void {
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    const workspaces = { ...this.owners(), [workspaceId]: userId };
    writeFile(path.join(this.dataDir, "owners.json"), `${JSON.stringify({ workspaces }, null, 2)}\n`, {
      mode: 0o600,
    });
  }

  removeOwner(workspaceId: string): void {
    const exists = this.opts.fsExists ?? fs.existsSync;
    const file = path.join(this.dataDir, "owners.json");
    if (!exists(file)) return;
    const workspaces = { ...this.owners() };
    if (!(workspaceId in workspaces)) return;
    delete workspaces[workspaceId];
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    writeFile(file, `${JSON.stringify({ workspaces }, null, 2)}\n`, { mode: 0o600 });
  }

  standaloneWorkspaces(): string[] {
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

  addStandalonePreference(workspaceId: string): void {
    const current = this.standaloneWorkspaces();
    if (current.includes(workspaceId)) return;
    this.writeStandaloneWorkspaces([...current, workspaceId]);
  }

  removeStandalonePreference(workspaceId: string): void {
    const current = this.standaloneWorkspaces();
    if (!current.includes(workspaceId)) return;
    this.writeStandaloneWorkspaces(current.filter((item) => item !== workspaceId));
  }

  /** Persists the desktop cursor overlay preference for the daemon to read without restarting. */
  writeCursorOverlayFlag(enabled: boolean): void {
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

  private writeStandaloneWorkspaces(workspaces: string[]): void {
    const mkdir = this.opts.mkdir ?? fs.mkdirSync;
    const writeFile = this.opts.writeFile ?? fs.writeFileSync;
    mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    const target = path.join(this.dataDir, "preferences.json");
    const temporary = `${target}.tmp`;
    writeFile(temporary, `${JSON.stringify({ standaloneWorkspaces: workspaces }, null, 2)}\n`, { mode: 0o600 });
    fs.renameSync(temporary, target);
  }
}
