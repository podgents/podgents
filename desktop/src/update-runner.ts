import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

/** Phases the update or install script reports, in the order it runs them. */
export type BuildStep = "download" | "pull" | "deps" | "build" | "install" | "done";

export interface BuildResult {
  /** Process exit code; null when the script was killed or never started. */
  code: number | null;
  /** Trailing output, shown when the build fails. */
  log: string;
}

export interface BuildRunnerOptions {
  /** Checkout the app was packaged from; the update script lives inside it. */
  repoDir: string;
  /** Instance address the rebuilt app keeps opening. */
  serverUrl: string | null;
  arch: string;
  /** File that receives every line the script prints. */
  logPath: string;
  onStep: (step: BuildStep) => void;
  onExit: (result: BuildResult) => void;
}

export interface InstallRunnerOptions {
  /** Bundled install-desktop.sh path. */
  scriptPath: string;
  /** Target desktop version (e.g. 0.1.2-0). */
  version: string;
  /** Release feed URL carrying SHA256SUMS and the macOS archive. */
  feedUrl: string;
  /** Directory holding PodGents.app (e.g. /Applications). */
  installDir: string;
  /** File that receives every line the script prints. */
  logPath: string;
  onStep: (step: BuildStep) => void;
  onExit: (result: BuildResult) => void;
}

const STEP_LINE = /^##step ([a-z]+)$/;
const POLL_MS = 500;
const LOG_TAIL_LINES = 40;

/** Builds the shell command that runs the update script through a login shell. */
function scriptCommand(repoDir: string, arch: string, serverUrl: string | null): string {
  const parts = [shellQuote(updateScriptPath(repoDir)), "--arch", shellQuote(arch)];
  if (serverUrl) parts.push("--server-url", shellQuote(serverUrl));
  return `exec /bin/bash ${parts.join(" ")}`;
}

function shellQuote(value: string): string {
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

function resolveLoginShell(): string {
  const candidates = [process.env.SHELL?.trim(), "/bin/zsh", "/bin/bash", "/bin/sh"];
  for (const candidate of candidates) {
    if (candidate && fs.existsSync(candidate)) return candidate;
  }
  return "/bin/sh";
}

export function updateScriptPath(repoDir: string): string {
  return path.join(repoDir, "scripts", "update-desktop.sh");
}

/** True when this checkout can rebuild the app without a terminal. */
export function canRebuildApp(repoDir: string | null): boolean {
  return Boolean(repoDir && fs.existsSync(updateScriptPath(repoDir)));
}

export function installScriptPath(resourcesPath: string): string {
  return path.join(resourcesPath, "install-desktop.sh");
}

/** True when the packaged macOS installer script is bundled alongside resources. */
export function canInstallFromFeed(scriptPath: string | null): boolean {
  return Boolean(scriptPath && fs.existsSync(scriptPath));
}

/** Release directory of the checkout, holding both the artifacts and the unpacked bundle. */
const RELEASE_DIR = path.join("desktop", "release");

/** Directory names electron-builder uses for the unpacked app next to the artifacts. */
const UNPACKED_BUNDLE = /^(?:mac|mas)(?:-.+)?$|^.+unpacked$/;

/** Absolute path of a directory that may not exist, so symlinked checkouts compare equal. */
function resolvePath(value: string): string {
  try {
    return fs.realpathSync(value);
  } catch {
    return value;
  }
}

/**
 * Removes the unpacked app bundles an update left in the checkout. macOS indexes every bundle it
 * can read, so a rebuild that packaged inside the checkout showed up as a second PodGents next to
 * the installed one. Artifacts, checksums and build info stay untouched.
 *
 * A bundle the app was started from stays: deleting the running app leaves a half-readable one
 * behind, and the next launch from the installed copy removes it.
 */
export function clearLeftoverBundles(repoDir: string | null, execPath: string = process.execPath): void {
  if (!repoDir) return;
  const releaseDir = path.join(repoDir, RELEASE_DIR);
  let entries: fs.Dirent[];
  try {
    entries = fs.readdirSync(releaseDir, { withFileTypes: true });
  } catch {
    return;
  }
  const running = resolvePath(execPath);
  for (const entry of entries) {
    if (!entry.isDirectory() || !UNPACKED_BUNDLE.test(entry.name)) continue;
    const dir = path.join(releaseDir, entry.name);
    const resolved = resolvePath(dir);
    if (running === resolved || running.startsWith(resolved + path.sep)) continue;
    try {
      fs.rmSync(dir, { recursive: true, force: true });
    } catch {
      /* A bundle that is still in use is retried on the next launch. */
    }
  }
}

/**
 * Runs a detached update or install script with output in a log file, polling for phase markers.
 * The install phase quits and replaces this app, so the child must outlive the parent process.
 */
class DetachedScriptRunner {
  private child: ReturnType<typeof spawn> | null = null;
  private timer: NodeJS.Timeout | null = null;
  private offset = 0;
  private lines: string[] = [];
  private step: BuildStep | null = null;
  private pending = "";
  private started = false;

  constructor(
    private readonly config: {
      command: string;
      args: string[];
      cwd?: string;
      env?: NodeJS.ProcessEnv;
      logPath: string;
      onStep: (step: BuildStep) => void;
      onExit: (result: BuildResult) => void;
    },
  ) {}

  start(): void {
    if (this.started) return;
    this.started = true;
    fs.mkdirSync(path.dirname(this.config.logPath), { recursive: true });
    const log = fs.openSync(this.config.logPath, "w");
    try {
      this.child = spawn(this.config.command, this.config.args, {
        cwd: this.config.cwd,
        env: this.config.env,
        detached: true,
        stdio: ["ignore", log, log],
      });
    } finally {
      fs.closeSync(log);
    }
    // Keep the script running if the app quits or restarts while it works.
    this.child.unref();
    this.child.once("exit", (code) => this.finish(code));
    this.timer = setInterval(() => this.read(), POLL_MS);
    this.timer.unref?.();
  }

  /** Stops the script and the packaging tools it started. */
  cancel(): void {
    this.stopWatching();
    if (!this.child?.pid) return;
    try {
      process.kill(-this.child.pid, "SIGTERM");
    } catch {
      /* The script already finished. */
    }
  }

  private read(): void {
    let chunk: string;
    try {
      const size = fs.statSync(this.config.logPath).size;
      if (size <= this.offset) return;
      const buffer = Buffer.alloc(size - this.offset);
      const fd = fs.openSync(this.config.logPath, "r");
      try {
        fs.readSync(fd, buffer, 0, buffer.length, this.offset);
      } finally {
        fs.closeSync(fd);
      }
      this.offset = size;
      chunk = buffer.toString("utf8");
    } catch {
      return;
    }
    // Keep an unterminated tail for the next poll so a marker is never split across reads.
    const text = this.pending + chunk;
    const end = text.lastIndexOf("\n");
    this.pending = end < 0 ? text : text.slice(end + 1);
    for (const line of (end < 0 ? "" : text.slice(0, end)).split("\n")) {
      this.handleLine(line);
    }
    if (this.lines.length > LOG_TAIL_LINES * 4) this.lines = this.lines.slice(-LOG_TAIL_LINES * 2);
  }

  private handleLine(line: string): void {
    const trimmed = line.trim();
    if (!trimmed) return;
    const step = STEP_LINE.exec(trimmed)?.[1] as BuildStep | undefined;
    if (step) {
      if (step === this.step) return;
      this.step = step;
      this.config.onStep(step);
      return;
    }
    this.lines.push(trimmed);
  }

  private finish(code: number | null): void {
    this.read();
    for (const line of this.pending.split("\n")) this.handleLine(line);
    this.pending = "";
    this.stopWatching();
    this.config.onExit({ code, log: this.lines.slice(-LOG_TAIL_LINES).join("\n") });
  }

  private stopWatching(): void {
    if (this.timer) clearInterval(this.timer);
    this.timer = null;
  }
}

/**
 * Runs the repository update script through the user's login shell so apps launched from Finder
 * retain Homebrew and version-manager tools on PATH.
 */
export class LocalBuildRunner extends DetachedScriptRunner {
  constructor(opts: BuildRunnerOptions) {
    super({
      command: resolveLoginShell(),
      args: ["-lc", scriptCommand(opts.repoDir, opts.arch, opts.serverUrl)],
      cwd: opts.repoDir,
      logPath: opts.logPath,
      onStep: opts.onStep,
      onExit: opts.onExit,
    });
  }
}

/**
 * Runs the bundled macOS installer script against the release feed so unsigned builds
 * distributed without a repository checkout can upgrade in-place.
 */
export class LocalInstallRunner extends DetachedScriptRunner {
  constructor(opts: InstallRunnerOptions) {
    super({
      command: "/bin/bash",
      args: [
        opts.scriptPath,
        "--version",
        opts.version,
        "--feed",
        opts.feedUrl,
        "--install-dir",
        opts.installDir,
        "--step-markers",
      ],
      env: { ...process.env, PODGENTS_DESKTOP_STEP_MARKERS: "1" },
      logPath: opts.logPath,
      onStep: opts.onStep,
      onExit: opts.onExit,
    });
  }
}
