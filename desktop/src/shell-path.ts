import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

/**
 * Resolves and merges the user's login shell PATH for GUI-launched desktop processes on macOS and
 * Linux. Finder and desktop launchers provide a minimal system PATH (e.g. /usr/bin:/bin), which
 * hides Homebrew and version-manager toolchains such as nvm, fnm, volta, and pyenv.
 */

export const PATH_PROBE_BEGIN = "__PODGENTS_PATH_BEGIN__";
export const PATH_PROBE_END = "__PODGENTS_PATH_END__";

const DEFAULT_SHELL_TIMEOUT_MS = 3_000;
const MAX_SHELL_OUTPUT_BYTES = 256 * 1024;
const UNIX_BASE_SYSTEM_DIRS = new Set(["/usr/bin", "/bin", "/usr/sbin", "/sbin"]);

export interface ShellRunResult {
  stdout: string;
  status: number | null;
  error?: Error;
}

export type ShellRunnerSync = (
  shell: string,
  args: string[],
  timeoutMs: number,
) => ShellRunResult;

export type ShellRunnerAsync = (
  shell: string,
  args: string[],
  timeoutMs: number,
) => Promise<ShellRunResult>;

export interface ReadUserShellPathOptions {
  platform?: NodeJS.Platform;
  env?: NodeJS.ProcessEnv;
  timeoutMs?: number;
  existsSync?: (target: string) => boolean;
  runShell?: ShellRunnerSync;
}

export interface WarmUserShellPathOptions {
  platform?: NodeJS.Platform;
  env?: NodeJS.ProcessEnv;
  timeoutMs?: number;
  existsSync?: (target: string) => boolean;
  runShellAsync?: ShellRunnerAsync;
}

export interface MergeEnvPathOptions {
  platform?: NodeJS.Platform;
  prependDirs?: Array<string | undefined>;
  processPath?: string;
  shellPath?: string;
  homeDir?: string;
}

let cachedShellPath: string | null = null;
let inflightWarmPromise: Promise<string> | null = null;

/** Selects the user's POSIX login shell binary with platform-appropriate fallbacks. */
export function resolveLoginShell(options?: {
  platform?: NodeJS.Platform;
  env?: NodeJS.ProcessEnv;
  existsSync?: (target: string) => boolean;
}): string {
  const platform = options?.platform ?? process.platform;
  const env = options?.env ?? process.env;
  const exists = options?.existsSync ?? fs.existsSync;
  const defaults = platform === "darwin" ? ["/bin/zsh", "/bin/bash", "/bin/sh"] : ["/bin/bash", "/bin/zsh", "/bin/sh"];
  const candidates = [env.SHELL?.trim(), ...defaults];
  for (const candidate of candidates) {
    if (candidate && exists(candidate)) return candidate;
  }
  return "/bin/sh";
}

/** Builds a shell command that prints PATH between sentinel markers to isolate it from rc noise. */
export function shellPathProbeCommand(shell: string): string {
  const base = path.basename(shell.trim()).toLowerCase();
  if (base === "fish") {
    return `printf '\\n${PATH_PROBE_BEGIN}%s${PATH_PROBE_END}\\n' (string join : $PATH)`;
  }
  return `printf '\\n${PATH_PROBE_BEGIN}%s${PATH_PROBE_END}\\n' "$PATH"`;
}

/** Extracts clean, deduplicated absolute POSIX directories from marker-delimited shell stdout. */
export function parseShellPathOutput(output: string): string[] {
  const start = output.lastIndexOf(PATH_PROBE_BEGIN);
  if (start < 0) return [];
  const rest = output.slice(start + PATH_PROBE_BEGIN.length);
  const end = rest.indexOf(PATH_PROBE_END);
  if (end < 0) return [];
  const raw = rest.slice(0, end).replace(/[\r\n]+/g, "").trim();
  if (!raw) return [];
  const seen = new Set<string>();
  const dirs: string[] = [];
  for (const part of raw.split(":")) {
    const trimmed = part.trim();
    if (!trimmed || !trimmed.startsWith("/")) continue;
    const cleaned = path.posix.normalize(trimmed).replace(/\/+$/, "") || "/";
    if (seen.has(cleaned)) continue;
    seen.add(cleaned);
    dirs.push(cleaned);
  }
  return dirs;
}

function defaultRunShellSync(shell: string, args: string[], timeoutMs: number): ShellRunResult {
  const result = spawnSync(shell, args, {
    encoding: "utf8",
    timeout: timeoutMs,
    maxBuffer: MAX_SHELL_OUTPUT_BYTES,
    killSignal: "SIGKILL",
    stdio: ["ignore", "pipe", "ignore"],
  });
  return {
    stdout: typeof result.stdout === "string" ? result.stdout : "",
    status: result.status,
    ...(result.error ? { error: result.error } : {}),
  };
}

function runShellAsync(shell: string, args: string[], timeoutMs: number): Promise<ShellRunResult> {
  return new Promise((resolve) => {
    let stdout = "";
    let settled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const finish = (result: ShellRunResult) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      resolve(result);
    };

    let child: ReturnType<typeof spawn>;
    try {
      child = spawn(shell, args, {
        detached: true,
        stdio: ["ignore", "pipe", "ignore"],
      });
    } catch (error) {
      finish({ stdout: "", status: null, error: error instanceof Error ? error : new Error(String(error)) });
      return;
    }

    const terminateGroup = () => {
      if (!child.pid) return;
      try {
        process.kill(-child.pid, "SIGKILL");
      } catch {
        try {
          child.kill("SIGKILL");
        } catch {
          /* Process already exited. */
        }
      }
    };

    timer = setTimeout(() => {
      terminateGroup();
      finish({ stdout, status: null, error: new Error("login shell PATH probe timed out") });
    }, timeoutMs);
    timer.unref?.();

    child.stdout?.on("data", (chunk: Buffer | string) => {
      const text = String(chunk);
      if (stdout.length + text.length > MAX_SHELL_OUTPUT_BYTES) {
        stdout += text.slice(0, Math.max(0, MAX_SHELL_OUTPUT_BYTES - stdout.length));
        terminateGroup();
        finish({ stdout, status: null, error: new Error("login shell PATH probe output exceeded limit") });
        return;
      }
      stdout += text;
    });
    child.on("error", (error) => {
      finish({ stdout, status: null, error });
    });
    child.on("close", (code) => {
      finish({ stdout, status: code });
    });
  });
}

/** Reads the user's login shell PATH synchronously with timeout protection and -ilc -> -lc fallback. */
export function readUserShellPath(options?: ReadUserShellPathOptions): string {
  const platform = options?.platform ?? process.platform;
  if (platform === "win32") return "";
  const shell = resolveLoginShell(options);
  const timeoutMs = options?.timeoutMs ?? DEFAULT_SHELL_TIMEOUT_MS;
  const runShell = options?.runShell ?? defaultRunShellSync;
  const probeCmd = shellPathProbeCommand(shell);

  for (const flag of ["-ilc", "-lc"]) {
    try {
      const result = runShell(shell, [flag, probeCmd], timeoutMs);
      const dirs = parseShellPathOutput(result.stdout);
      if (dirs.length > 0) return dirs.join(":");
    } catch {
      /* Try fallback flag or return empty for static fallbacks. */
    }
  }
  return "";
}

/** Asynchronously warms the process-wide cached login shell PATH without blocking the event loop. */
export function warmUserShellPath(options?: WarmUserShellPathOptions): Promise<string> {
  const platform = options?.platform ?? process.platform;
  if (platform === "win32") return Promise.resolve("");
  if (cachedShellPath !== null) return Promise.resolve(cachedShellPath);
  if (inflightWarmPromise) return inflightWarmPromise;

  const shell = resolveLoginShell(options);
  const timeoutMs = options?.timeoutMs ?? DEFAULT_SHELL_TIMEOUT_MS;
  const runAsync = options?.runShellAsync ?? runShellAsync;
  const probeCmd = shellPathProbeCommand(shell);

  inflightWarmPromise = (async () => {
    try {
      for (const flag of ["-ilc", "-lc"]) {
        const result = await runAsync(shell, [flag, probeCmd], timeoutMs);
        const dirs = parseShellPathOutput(result.stdout);
        if (dirs.length > 0) {
          cachedShellPath = dirs.join(":");
          return cachedShellPath;
        }
      }
      cachedShellPath = "";
      return "";
    } finally {
      inflightWarmPromise = null;
    }
  })();

  return inflightWarmPromise;
}

/** Returns the cached login shell PATH, probing once synchronously if warming has not finished yet. */
export function getCachedUserShellPath(options?: ReadUserShellPathOptions): string {
  const platform = options?.platform ?? process.platform;
  if (platform === "win32") return "";
  if (cachedShellPath !== null) return cachedShellPath;
  cachedShellPath = readUserShellPath(options);
  return cachedShellPath;
}

/** Clears the cached login shell PATH; intended for unit tests. */
export function resetUserShellPathCache(): void {
  cachedShellPath = null;
  inflightWarmPromise = null;
}

function normalizeEntry(platform: NodeJS.Platform, raw: string): { key: string; cleaned: string } | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (platform === "win32") {
    let cleaned = trimmed.replace(/\//g, "\\");
    while (cleaned.length > 3 && cleaned.endsWith("\\")) {
      cleaned = cleaned.slice(0, -1);
    }
    return { key: cleaned.toLowerCase(), cleaned };
  }
  const cleaned = path.posix.normalize(trimmed).replace(/\/+$/, "") || "/";
  return { key: cleaned, cleaned };
}

function splitEntries(delimiter: string, value?: string): string[] {
  if (!value) return [];
  return value
    .split(delimiter)
    .map((entry) => entry.trim())
    .filter(Boolean);
}

function platformFallbackDirs(platform: NodeJS.Platform, homeDir: string): string[] {
  if (platform === "darwin") {
    return ["/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"];
  }
  const dirs: string[] = [];
  if (homeDir) dirs.push(path.posix.join(homeDir, ".local", "bin"));
  dirs.push("/usr/local/bin", "/usr/local/sbin");
  return dirs;
}

function isMinimalUnixPath(entries: string[], prependKeys: Set<string>): boolean {
  for (const entry of entries) {
    const normalized = normalizeEntry("darwin", entry);
    if (!normalized) continue;
    if (prependKeys.has(normalized.key) || UNIX_BASE_SYSTEM_DIRS.has(normalized.cleaned)) continue;
    return false;
  }
  return true;
}

/**
 * Merges PodGents runtime directories, current process PATH, login shell PATH, and common
 * platform fallbacks in priority order with deduplication.
 */
export function mergeEnvPath(options: MergeEnvPathOptions): string {
  const platform = options.platform ?? process.platform;
  const delimiter = platform === "win32" ? ";" : ":";
  const seen = new Set<string>();
  const merged: string[] = [];
  const add = (raw: string | undefined) => {
    if (!raw) return;
    const normalized = normalizeEntry(platform, raw);
    if (!normalized || seen.has(normalized.key)) return;
    seen.add(normalized.key);
    merged.push(normalized.cleaned);
  };

  const processEntries = splitEntries(delimiter, options.processPath);
  if (platform === "win32") {
    for (const dir of options.prependDirs ?? []) add(dir);
    for (const dir of processEntries) add(dir);
    return merged.join(delimiter);
  }

  const prependKeys = new Set<string>();
  for (const dir of options.prependDirs ?? []) {
    if (!dir) continue;
    const normalized = normalizeEntry(platform, dir);
    if (normalized) prependKeys.add(normalized.key);
  }

  // Treat processPath as a minimal GUI/launchd PATH only when every entry is either a base system
  // directory or already in prependDirs; otherwise preserve its exact existing order so relative
  // entries (such as ".") and user-ordered directories are never hoisted and merges stay idempotent.
  const minimalProcess = isMinimalUnixPath(processEntries, prependKeys);

  for (const dir of options.prependDirs ?? []) add(dir);
  if (minimalProcess) {
    for (const dir of splitEntries(delimiter, options.shellPath)) add(dir);
    for (const dir of platformFallbackDirs(platform, options.homeDir ?? os.homedir())) add(dir);
    for (const dir of processEntries) add(dir);
  } else {
    for (const dir of processEntries) add(dir);
    for (const dir of splitEntries(delimiter, options.shellPath)) add(dir);
    for (const dir of platformFallbackDirs(platform, options.homeDir ?? os.homedir())) add(dir);
  }
  for (const dir of ["/usr/bin", "/bin", "/usr/sbin", "/sbin"]) add(dir);
  return merged.join(delimiter);
}
