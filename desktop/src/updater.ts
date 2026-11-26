import { execFile } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { app, net } from "electron";
import { autoUpdater, type UpdateInfo } from "electron-updater";

import {
  buildMacInstallCommand,
  resolveDesktopFeedUrl,
  serverMetaUrl,
} from "./lib/url";
import {
  canInstallFromFeed,
  canRebuildApp,
  installScriptPath,
  LocalBuildRunner,
  LocalInstallRunner,
  type BuildResult,
  type BuildRunnerOptions,
  type BuildStep,
  type InstallRunnerOptions,
} from "./update-runner";

/** Minimal surface the update state machine needs from a rebuild runner. */
export interface BuildRunner {
  start: () => void;
  cancel: () => void;
}

const CHECK_INTERVAL_MS = 6 * 60 * 60 * 1000;
const INITIAL_DELAY_MS = 15 * 1000;
const META_TIMEOUT_MS = 8000;

export type UnsupportedUpdateReason = "unpackaged" | "linux_non_appimage" | "unsigned_mac";

export type UpdateSupport =
  | { supported: true }
  | { supported: false; reason: UnsupportedUpdateReason };

/** How a newer version gets installed: the packaged feed, or a script flow for unsigned builds. */
export type UpdateInstallMode = "in-app" | "script";

/** Whether an unsigned macOS update installs from a release feed or rebuilds a local checkout. */
export type ScriptUpdateKind = "install" | "rebuild";

export type AppUpdatePhase =
  | "idle"
  | "checking"
  | "available"
  | "applying"
  | "applied"
  | "downloading"
  | "downloaded"
  | "not-available"
  | "unsupported"
  | "error";

export interface AppUpdateState {
  phase: AppUpdatePhase;
  currentVersion: string;
  version?: string;
  releaseNotes?: string;
  releaseDate?: string;
  percent?: number;
  transferred?: number;
  total?: number;
  bytesPerSecond?: number;
  /** Increments for each user-triggered check so the renderer can reopen on a new request. */
  requestId: number;
  manual: boolean;
  message?: string;
  unsupportedReason?: UnsupportedUpdateReason;
  /** Set for the newest version found so the renderer knows whether to download or run a script. */
  install?: UpdateInstallMode;
  /** Distinguishes release-feed script installation from local checkout rebuilds. */
  scriptKind?: ScriptUpdateKind;
  /** Copy-ready terminal command for manual installation when in-app script execution cannot run. */
  updateCommand?: string;
  /** True when the shell can run the scripted install or rebuild in the background. */
  canApply?: boolean;
  /** Phase of the background rebuild, reported while `install` is "script". */
  step?: BuildStep;
  /** Trailing output of a failed rebuild. */
  log?: string;
}

export interface UpdateServiceOptions {
  /** Whether background checks and downloads are enabled. */
  autoUpdate: () => boolean;
  onState: (state: AppUpdateState) => void;
  /** Overrides platform support detection in tests. */
  checkSupport?: () => Promise<UpdateSupport>;
  /** Address of the instance the window shows; absent when no instance is open yet. */
  instanceBase?: () => string | null;
  /** Overrides the instance version lookup in tests. */
  instanceDesktopVersion?: () => Promise<string | undefined>;
  /** Overrides the instance download feed lookup in tests. */
  instanceDesktopDownloadUrl?: () => Promise<string | undefined>;
  /** Checkout this build came from; the background rebuild runs its update script. */
  repoDir?: () => string | null;
  /** Bundled macOS installer script path for release builds without a checkout. */
  installScriptPath?: () => string | null;
  /** Target directory containing PodGents.app when replacing via install-desktop.sh. */
  installDir?: () => string;
  /** File that collects the rebuild or install output. */
  buildLogPath?: () => string;
  /** Restarts the app once a background rebuild installed the new version. */
  restart?: () => void;
  /** Overrides the rebuild runner in tests. */
  runnerFactory?: (options: BuildRunnerOptions) => BuildRunner;
  /** Overrides the feed install runner in tests. */
  installRunnerFactory?: (options: InstallRunnerOptions) => BuildRunner;
}

/**
 * Client-side update checks. A packaged build compares against its feed (repository releases or
 * a self-hosted generic feed); an unsigned macOS build cannot install in place, so it compares
 * against the desktop version the instance ships and points at the local build script.
 *
 * A manual check stops at a version/notes prompt; the renderer asks to download, follows
 * progress, and then offers a restart. Background checks download without a prompt and ask
 * for the restart once the package is ready.
 */
export class UpdateService {
  private timer: NodeJS.Timeout | null = null;
  private initialTimer: NodeJS.Timeout | null = null;
  private manual = false;
  private checking = false;
  private started = false;
  private supportPromise: Promise<UpdateSupport> | null = null;
  private support: UpdateSupport | null = null;
  private unsupportedReason: UnsupportedUpdateReason | undefined;
  private request = 0;
  private phase: AppUpdatePhase = "idle";
  private version: string | undefined;
  private releaseNotes: string | undefined;
  private releaseDate: string | undefined;
  private percent: number | undefined;
  private transferred: number | undefined;
  private total: number | undefined;
  private bytesPerSecond: number | undefined;
  private message: string | undefined;
  private installMode: UpdateInstallMode | undefined;
  private scriptKind: ScriptUpdateKind | undefined;
  private feedUrl: string | undefined;
  private updateCommand: string | undefined;
  private step: BuildStep | undefined;
  private buildLog: string | undefined;
  private runner: BuildRunner | null = null;

  constructor(private readonly opts: UpdateServiceOptions) {}

  start(): void {
    this.started = true;
    this.supportPromise = this.resolveSupport();
    void this.supportPromise.then((support) => {
      if (!this.started) return;
      if (!support.supported) {
        this.phase = "unsupported";
        this.unsupportedReason = support.reason;
        this.emit();
        return;
      }

      const feed = process.env.PODGENTS_DESKTOP_UPDATE_URL?.trim();
      if (feed) {
        try {
          autoUpdater.setFeedURL({ provider: "generic", url: feed.replace(/\/+$/, "") });
        } catch (error) {
          console.error("desktop: invalid update feed", error);
        }
      }

      autoUpdater.autoDownload = false;
      autoUpdater.autoInstallOnAppQuit = true;
      autoUpdater.allowPrerelease = false;

      autoUpdater.on("update-available", (info) => this.onAvailable(info));
      autoUpdater.on("update-not-available", (info) => this.onNotAvailable(info));
      autoUpdater.on("download-progress", (progress) => {
        this.phase = "downloading";
        this.percent = Math.max(0, Math.min(100, progress.percent));
        this.transferred = progress.transferred;
        this.total = progress.total;
        this.bytesPerSecond = progress.bytesPerSecond;
        this.emit();
      });
      autoUpdater.on("update-downloaded", (info) => {
        this.phase = "downloaded";
        this.version = info.version;
        this.percent = 100;
        this.emit();
      });
      autoUpdater.on("error", (error) => this.fail(error));
      this.applyAutoUpdate();
    });
  }

  stop(): void {
    this.started = false;
    this.clearSchedule();
    // A running rebuild keeps going: its install phase replaces this app and restarts it.
  }

  /** Starts or stops periodic checks after the user changes the preference. */
  applyAutoUpdate(): void {
    if (!this.started) return;
    if (!this.opts.autoUpdate()) {
      this.clearSchedule();
      return;
    }
    void this.ensureSupport().then((support) => {
      if (!this.started || !support.supported || !this.opts.autoUpdate()) return;
      if (this.initialTimer || this.timer) return;
      this.initialTimer = setTimeout(() => {
        this.initialTimer = null;
        void this.check(false);
      }, INITIAL_DELAY_MS);
      this.initialTimer.unref?.();
      this.timer = setInterval(() => void this.check(false), CHECK_INTERVAL_MS);
      this.timer.unref?.();
    });
  }

  state(): AppUpdateState {
    return {
      phase: this.phase,
      currentVersion: app.getVersion(),
      version: this.version,
      releaseNotes: this.releaseNotes,
      releaseDate: this.releaseDate,
      percent: this.percent,
      transferred: this.transferred,
      total: this.total,
      bytesPerSecond: this.bytesPerSecond,
      requestId: this.request,
      manual: this.manual,
      message: this.message,
      unsupportedReason: this.unsupportedReason,
      install: this.installMode,
      scriptKind: this.scriptKind,
      updateCommand: this.updateCommand,
      canApply: this.installMode === "script" ? this.canApplyScript() : undefined,
      step: this.step,
      log: this.buildLog,
    };
  }

  async check(manual: boolean): Promise<AppUpdateState> {
    if (!manual && !this.opts.autoUpdate()) return this.state();
    if (manual) this.request += 1;
    if (this.phase === "applying" || this.phase === "applied") return this.state();

    const support = await this.ensureSupport();
    if (!support.supported) {
      if (support.reason === "unsigned_mac") return this.checkBuildVersion(manual);
      this.phase = "unsupported";
      this.unsupportedReason = support.reason;
      this.message = undefined;
      if (manual) {
        this.manual = true;
        this.emit();
      }
      return this.state();
    }

    if (this.phase === "downloading" || this.phase === "downloaded") {
      if (manual) {
        this.manual = true;
        this.emit();
      }
      return this.state();
    }
    if (this.phase === "available") {
      if (manual) {
        this.manual = true;
        this.emit();
      } else if (this.opts.autoUpdate()) {
        this.manual = false;
        void this.download();
      }
      return this.state();
    }
    if (this.checking) {
      if (manual) {
        this.manual = true;
        this.emit();
      }
      return this.state();
    }

    this.checking = true;
    this.manual = manual;
    this.phase = "checking";
    this.unsupportedReason = undefined;
    this.installMode = "in-app";
    this.resetProgress();
    this.emit();
    try {
      await autoUpdater.checkForUpdates();
    } catch (error) {
      this.fail(error);
    } finally {
      this.checking = false;
    }
    return this.state();
  }

  /**
   * Unsigned macOS builds cannot use Squirrel.Mac in-place updates, so checks read the desktop
   * version from the instance meta endpoint and update either from a local checkout or via
   * install-desktop.sh against the release feed.
   */
  private async checkBuildVersion(manual: boolean): Promise<AppUpdateState> {
    this.checking = true;
    this.manual = manual;
    this.phase = "checking";
    this.unsupportedReason = "unsigned_mac";
    this.installMode = "script";
    this.scriptKind = canRebuildApp(this.repoDir()) ? "rebuild" : "install";
    this.resetProgress();
    this.emit();
    try {
      const meta = await this.latestBuildMeta();
      this.version = meta.version;
      this.feedUrl = resolveDesktopFeedUrl(meta.downloadUrl, process.env.PODGENTS_DESKTOP_UPDATE_URL);
      this.updateCommand =
        this.scriptKind === "rebuild"
          ? buildRebuildCommand(this.opts.instanceBase?.() ?? null)
          : buildMacInstallCommand(this.feedUrl, meta.version);
      this.phase = compareVersions(meta.version, app.getVersion()) > 0 ? "available" : "not-available";
    } catch (error) {
      console.error("desktop: build version check failed", error);
      this.phase = "error";
      this.message = error instanceof Error ? error.message : String(error);
    } finally {
      this.checking = false;
    }
    this.emit();
    return this.state();
  }

  private async latestBuildMeta(): Promise<{ version: string; downloadUrl?: string }> {
    if (this.opts.instanceDesktopVersion) {
      const version = (await this.opts.instanceDesktopVersion())?.trim();
      if (!version) throw new Error("the instance does not publish a desktop version");
      const downloadUrl = (await this.opts.instanceDesktopDownloadUrl?.())?.trim() || undefined;
      return { version, downloadUrl };
    }
    const meta = await fetchInstanceMeta(this.opts.instanceBase?.() ?? null);
    if (!meta.desktopVersion) throw new Error("the instance does not publish a desktop version");
    return { version: meta.desktopVersion, downloadUrl: meta.desktopDownloadUrl };
  }

  /**
   * Runs the unsigned macOS update in the background: rebuilds from a local checkout when present,
   * or runs the bundled install-desktop.sh against the release feed.
   */
  async apply(): Promise<AppUpdateState> {
    const retryable = this.phase === "available" || this.phase === "error";
    if (this.installMode !== "script" || !retryable || !this.canApplyScript()) {
      return this.state();
    }
    const logPath = this.opts.buildLogPath?.();
    if (!logPath) return this.state();

    const kind: ScriptUpdateKind = this.scriptKind ?? (canRebuildApp(this.repoDir()) ? "rebuild" : "install");
    this.scriptKind = kind;
    this.runner?.cancel();
    this.phase = "applying";
    this.step = kind === "rebuild" ? "pull" : "download";
    this.buildLog = undefined;
    this.message = undefined;
    this.emit();

    const onStep = (step: BuildStep) => {
      this.step = step;
      if (this.phase === "applying") this.emit();
    };
    let runner: BuildRunner;
    const onExit = ({ code, log }: BuildResult) => {
      // A cancelled run still reports its exit; only the run that owns the state may finish it.
      if (this.runner !== runner) return;
      this.runner = null;
      if (code === 0) {
        this.phase = "applied";
        this.step = undefined;
        this.emit();
        this.opts.restart?.();
        return;
      }
      this.phase = "error";
      this.step = undefined;
      this.buildLog = log;
      this.message = kind === "rebuild" ? "the rebuild did not finish" : "the installer did not finish";
      this.emit();
    };

    if (kind === "rebuild") {
      const repoDir = this.repoDir()!;
      const createRunner = this.opts.runnerFactory ?? ((options: BuildRunnerOptions) => new LocalBuildRunner(options));
      runner = createRunner({
        repoDir,
        serverUrl: this.opts.instanceBase?.() ?? null,
        arch: process.arch === "x64" ? "x64" : "arm64",
        logPath,
        onStep,
        onExit,
      });
    } else {
      const scriptPath = this.installScript()!;
      const targetVersion = this.version;
      if (!targetVersion) return this.state();
      const createRunner =
        this.opts.installRunnerFactory ?? ((options: InstallRunnerOptions) => new LocalInstallRunner(options));
      runner = createRunner({
        scriptPath,
        version: targetVersion,
        feedUrl: this.feedUrl ?? resolveDesktopFeedUrl(undefined, process.env.PODGENTS_DESKTOP_UPDATE_URL),
        installDir: this.opts.installDir?.() ?? "/Applications",
        logPath,
        onStep,
        onExit,
      });
    }
    this.runner = runner;
    runner.start();
    return this.state();
  }

  /** Stops a running background rebuild and keeps offering the update. */
  cancel(): AppUpdateState {
    // Replacing the bundle half-way would leave a broken app, so install runs to the end.
    if (this.phase !== "applying" || this.step === "install") return this.state();
    this.runner?.cancel();
    this.runner = null;
    this.phase = "available";
    this.step = undefined;
    this.buildLog = undefined;
    this.emit();
    return this.state();
  }

  async download(): Promise<AppUpdateState> {
    if (this.installMode === "script") return this.state();
    if (this.phase !== "available" && this.phase !== "error") return this.state();
    if (!this.version) return this.check(true);
    this.phase = "downloading";
    this.percent = 0;
    this.emit();
    try {
      await autoUpdater.downloadUpdate();
    } catch (error) {
      this.fail(error);
    }
    return this.state();
  }

  install(): void {
    if (this.phase !== "downloaded") return;
    try {
      autoUpdater.quitAndInstall(false, true);
    } catch (error) {
      console.error("desktop: install failed", error);
    }
  }

  private onAvailable(info: UpdateInfo): void {
    this.version = info.version;
    this.releaseNotes = releaseNotesText(info);
    this.releaseDate = info.releaseDate;
    this.phase = "available";
    this.percent = undefined;
    this.transferred = undefined;
    this.total = undefined;
    this.bytesPerSecond = undefined;
    this.emit();
    if (!this.manual && this.opts.autoUpdate()) void this.download();
  }

  private onNotAvailable(info: UpdateInfo): void {
    this.phase = "not-available";
    this.version = info.version;
    this.releaseNotes = undefined;
    this.releaseDate = undefined;
    this.percent = undefined;
    this.transferred = undefined;
    this.total = undefined;
    this.bytesPerSecond = undefined;
    this.emit();
  }

  private fail(error: unknown): void {
    console.error("desktop: update failed", error);
    this.phase = "error";
    this.percent = undefined;
    this.message = error instanceof Error ? error.message : String(error);
    this.emit();
  }

  private resetProgress(): void {
    this.version = undefined;
    this.releaseNotes = undefined;
    this.releaseDate = undefined;
    this.percent = undefined;
    this.transferred = undefined;
    this.total = undefined;
    this.bytesPerSecond = undefined;
    this.message = undefined;
    this.step = undefined;
    this.buildLog = undefined;
  }

  private repoDir(): string | null {
    return this.opts.repoDir?.() ?? null;
  }

  private installScript(): string | null {
    if (this.opts.installScriptPath) return this.opts.installScriptPath();
    const resourcesPath = typeof process.resourcesPath === "string" ? process.resourcesPath : "";
    return resourcesPath ? installScriptPath(resourcesPath) : null;
  }

  private canApplyScript(): boolean {
    if (this.scriptKind === "rebuild") return canRebuildApp(this.repoDir());
    if (this.scriptKind === "install") return Boolean(this.version && canInstallFromFeed(this.installScript()));
    return canRebuildApp(this.repoDir()) || Boolean(this.version && canInstallFromFeed(this.installScript()));
  }

  private emit(): void {
    this.opts.onState(this.state());
  }

  private clearSchedule(): void {
    if (this.initialTimer) clearTimeout(this.initialTimer);
    if (this.timer) clearInterval(this.timer);
    this.initialTimer = null;
    this.timer = null;
  }

  private async ensureSupport(): Promise<UpdateSupport> {
    if (this.support) return this.support;
    if (!this.supportPromise) this.supportPromise = this.resolveSupport();
    return this.supportPromise;
  }

  private async resolveSupport(): Promise<UpdateSupport> {
    const resolved = this.opts.checkSupport ? await this.opts.checkSupport() : await detectUpdateSupport();
    this.support = resolved;
    return resolved;
  }
}

async function detectUpdateSupport(): Promise<UpdateSupport> {
  if (!app.isPackaged) return { supported: false, reason: "unpackaged" };
  // AppImage exposes APPIMAGE; other Linux packages have no in-place updater.
  if (process.platform === "linux" && !process.env.APPIMAGE) {
    return { supported: false, reason: "linux_non_appimage" };
  }
  if (process.platform === "darwin") {
    const resourcesPath = typeof process.resourcesPath === "string" ? process.resourcesPath : "";
    if (!resourcesPath || !fs.existsSync(path.join(resourcesPath, "app-update.yml"))) {
      return { supported: false, reason: "unsigned_mac" };
    }
    const appBundle = path.resolve(resourcesPath, "..", "..");
    if (!appBundle.endsWith(".app") || !(await hasDeveloperIdSignature(appBundle))) {
      return { supported: false, reason: "unsigned_mac" };
    }
  }
  return { supported: true };
}

function hasDeveloperIdSignature(appBundle: string): Promise<boolean> {
  return new Promise((resolve) => {
    execFile("codesign", ["-dv", appBundle], { timeout: 3000 }, (error, stdout, stderr) => {
      if (error) {
        resolve(false);
        return;
      }
      const details = `${stdout ?? ""}\n${stderr ?? ""}`;
      resolve(/Authority=Developer ID Application:/.test(details));
    });
  });
}

/**
 * Reads the desktop version and download URL published by the instance meta endpoint.
 * An unreachable or older instance yields no version and the check reports a failure.
 */
async function fetchInstanceMeta(
  base: string | null,
): Promise<{ desktopVersion?: string; desktopDownloadUrl?: string }> {
  if (!base) return {};
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), META_TIMEOUT_MS);
  try {
    const response = await net.fetch(serverMetaUrl(base), {
      headers: { Accept: "application/json" },
      signal: controller.signal,
    });
    if (!response.ok) return {};
    const meta = (await response.json()) as {
      desktop_version?: unknown;
      desktop_download_url?: unknown;
    };
    return {
      desktopVersion: typeof meta.desktop_version === "string" ? meta.desktop_version.trim() || undefined : undefined,
      desktopDownloadUrl:
        typeof meta.desktop_download_url === "string" ? meta.desktop_download_url.trim() || undefined : undefined,
    };
  } catch {
    return {};
  } finally {
    clearTimeout(timer);
  }
}

function buildRebuildCommand(base: string | null): string {
  const prefix = base ? `PODGENTS_DESKTOP_SERVER_URL=${base} ` : "";
  return `${prefix}./scripts/update-desktop.sh`;
}

/**
 * Compares `<product>-<revision>` versions. A missing segment counts as zero, so 0.1.2 and
 * 0.1.2-0 are the same release; a non-numeric suffix is ignored, so 0.1.2-beta counts as 0.1.2.
 */
export function compareVersions(a: string, b: string): number {
  const left = versionSegments(a);
  const right = versionSegments(b);
  for (let index = 0; index < Math.max(left.length, right.length); index += 1) {
    const diff = (left[index] ?? 0) - (right[index] ?? 0);
    if (diff !== 0) return diff > 0 ? 1 : -1;
  }
  return 0;
}

function versionSegments(version: string): number[] {
  const [core = "", revision = ""] = version.trim().split("-");
  const segments = core
    .split(".")
    .map((part) => Number.parseInt(part, 10))
    .filter((value) => Number.isFinite(value));
  const revisionNumber = Number.parseInt(revision, 10);
  segments.push(Number.isFinite(revisionNumber) ? revisionNumber : 0);
  return segments;
}

function releaseNotesText(info: UpdateInfo): string | undefined {
  const notes = info.releaseNotes;
  if (typeof notes === "string") return notes.trim() || undefined;
  if (!Array.isArray(notes)) return undefined;
  const text = notes
    .map((entry) => [entry.version, entry.note].filter(Boolean).join("\n"))
    .join("\n\n")
    .trim();
  return text || undefined;
}
