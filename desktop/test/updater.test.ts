import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fake = vi.hoisted(() => {
  const handlers = new Map<string, (payload: unknown) => void>();
  return {
    handlers,
    autoUpdater: {
      autoDownload: true,
      autoInstallOnAppQuit: false,
      allowPrerelease: true,
      setFeedURL: vi.fn(),
      on: vi.fn((event: string, handler: (payload: unknown) => void) => {
        handlers.set(event, handler);
      }),
      checkForUpdates: vi.fn(async () => null),
      downloadUpdate: vi.fn(async () => null),
      quitAndInstall: vi.fn(),
      emit(event: string, payload?: unknown) {
        handlers.get(event)?.(payload);
      },
    },
  };
});

vi.mock("electron", () => ({
  app: { isPackaged: true, getVersion: () => "0.1.2" },
}));

vi.mock("electron-updater", () => ({ autoUpdater: fake.autoUpdater }));

import { compareVersions, UpdateService, type AppUpdateState } from "../src/updater";

/**
 * Update state machine: manual checks wait for confirmation, background checks take over an
 * update the user deferred, and each manual request gets a new id for the renderer.
 */

let auto = false;
let service: UpdateService;
let states: AppUpdateState[];

beforeEach(() => {
  fake.handlers.clear();
  fake.autoUpdater.checkForUpdates.mockReset();
  fake.autoUpdater.downloadUpdate.mockReset();
  fake.autoUpdater.quitAndInstall.mockReset();
  fake.autoUpdater.checkForUpdates.mockImplementation(async () => {
    fake.autoUpdater.emit("update-available", {
      version: "0.2.0",
      releaseDate: "2026-11-18T00:00:00Z",
      releaseNotes: "- Faster startup",
    });
    return null;
  });
  fake.autoUpdater.downloadUpdate.mockImplementation(async () => {
    fake.autoUpdater.emit("download-progress", {
      percent: 40,
      transferred: 4,
      total: 10,
      bytesPerSecond: 1,
    });
    return null;
  });
  auto = false;
  states = [];
  service = new UpdateService({
    autoUpdate: () => auto,
    onState: (next) => states.push(next),
    checkSupport: async () => ({ supported: true }),
  });
  service.start();
});

afterEach(() => {
  service.stop();
});

describe("UpdateService", () => {
  it("waits for confirmation on a manual check", async () => {
    const state = await service.check(true);
    expect(state).toMatchObject({
      phase: "available",
      version: "0.2.0",
      releaseNotes: "- Faster startup",
      requestId: 1,
      manual: true,
    });
    expect(fake.autoUpdater.downloadUpdate).not.toHaveBeenCalled();
  });

  it("increments the request id for every manual check", async () => {
    await service.check(true);
    const second = await service.check(true);
    expect(second.requestId).toBe(2);
    expect(second.phase).toBe("available");
    expect(states.map((state) => state.requestId)).toContain(2);
  });

  it("downloads a deferred update on the next background check", async () => {
    auto = true;
    await service.check(true);
    expect(service.state().phase).toBe("available");

    await service.check(false);
    await Promise.resolve();
    expect(fake.autoUpdater.downloadUpdate).toHaveBeenCalledTimes(1);
    expect(service.state()).toMatchObject({
      phase: "downloading",
      percent: 40,
      requestId: 1,
      manual: false,
    });
  });

  it("downloads without a prompt when the update comes from a background check", async () => {
    auto = true;
    await service.check(false);
    await Promise.resolve();
    expect(fake.autoUpdater.downloadUpdate).toHaveBeenCalledTimes(1);
    expect(service.state()).toMatchObject({ phase: "downloading", manual: false });
  });

  it("keeps the request id during progress events but bumps it on a new manual check", async () => {
    await service.check(true);
    await service.download();
    expect(service.state().requestId).toBe(1);

    const next = await service.check(true);
    expect(next.requestId).toBe(2);
    expect(next.phase).toBe("downloading");
    expect(next.percent).toBe(40);
  });

  it("offers a local rebuild when an unsigned mac build is behind the instance version", async () => {
    const unsigned = unsignedService(async () => "0.1.3-0");

    const state = await unsigned.check(true);
    expect(state).toMatchObject({
      phase: "available",
      version: "0.1.3-0",
      install: "script",
      manual: true,
    });
    expect(fake.autoUpdater.checkForUpdates).not.toHaveBeenCalled();

    await unsigned.download();
    expect(fake.autoUpdater.downloadUpdate).not.toHaveBeenCalled();
    unsigned.stop();
  });

  it("reports an unsigned mac build as up to date when the versions match", async () => {
    const unsigned = unsignedService(async () => "0.1.2-0");

    const state = await unsigned.check(true);
    expect(state).toMatchObject({ phase: "not-available", version: "0.1.2-0", install: "script" });
    expect(fake.autoUpdater.checkForUpdates).not.toHaveBeenCalled();
    unsigned.stop();
  });

  it("reports a failed version check when the instance publishes no desktop version", async () => {
    const unsigned = unsignedService(async () => undefined);

    const state = await unsigned.check(true);
    expect(state.phase).toBe("error");
    expect(state.message).toBeTruthy();
    unsigned.stop();
  });
});

describe("background rebuild", () => {
  it("runs the checkout's update script and reports each phase", async () => {
    const repo = checkoutWithUpdateScript();
    const restarted = vi.fn();
    let handlers: {
      onStep: (step: string) => void;
      onExit: (result: { code: number | null; log: string }) => void;
      serverUrl: string | null;
      arch: string;
    } | null = null;

    const service = unsignedRebuildService(repo, restarted, (options) => {
      handlers = options;
      return { start: () => undefined, cancel: () => undefined };
    });
    await service.check(true);
    expect(service.state()).toMatchObject({ phase: "available", canApply: true });

    const applying = await service.apply();
    expect(applying).toMatchObject({ phase: "applying", step: "pull" });
    expect(handlers).not.toBeNull();
    expect(handlers!.arch).toMatch(/^(arm64|x64)$/);
    expect(handlers!.serverUrl).toBe("https://podgents.example.com");

    handlers!.onStep("build");
    expect(service.state()).toMatchObject({ phase: "applying", step: "build" });

    handlers!.onExit({ code: 0, log: "" });
    expect(service.state().phase).toBe("applied");
    expect(restarted).toHaveBeenCalledTimes(1);
    service.stop();
  });

  it("keeps the build log when the script fails and restarts nothing", async () => {
    const repo = checkoutWithUpdateScript();
    const restarted = vi.fn();
    let exit: ((result: { code: number | null; log: string }) => void) | null = null;

    const service = unsignedRebuildService(repo, restarted, (options) => {
      exit = options.onExit;
      return { start: () => undefined, cancel: () => undefined };
    });
    await service.check(true);
    await service.apply();
    exit!({ code: 1, log: "npm ci failed" });

    expect(service.state()).toMatchObject({ phase: "error", log: "npm ci failed" });
    expect(restarted).not.toHaveBeenCalled();

    // A failed rebuild can be retried from the same dialog.
    expect((await service.apply()).phase).toBe("applying");
    service.stop();
  });

  it("ignores the exit a cancelled rebuild reports", async () => {
    const repo = checkoutWithUpdateScript();
    let exit: ((result: { code: number | null; log: string }) => void) | null = null;
    const service = unsignedRebuildService(repo, vi.fn(), (options) => {
      exit = options.onExit;
      return { start: () => undefined, cancel: () => undefined };
    });
    await service.check(true);
    await service.apply();

    expect(service.cancel()).toMatchObject({ phase: "available" });
    exit!({ code: null, log: "" });
    expect(service.state()).toMatchObject({ phase: "available", install: "script" });
    expect(service.state().log).toBeUndefined();
    service.stop();
  });

  it("refuses to cancel while the install replaces the app", async () => {
    const repo = checkoutWithUpdateScript();
    const cancel = vi.fn();
    let step: ((value: string) => void) | null = null;
    const service = unsignedRebuildService(repo, vi.fn(), (options) => {
      step = options.onStep;
      return { start: () => undefined, cancel };
    });
    await service.check(true);
    await service.apply();
    step!("install");

    expect(service.cancel()).toMatchObject({ phase: "applying", step: "install" });
    expect(cancel).not.toHaveBeenCalled();
    service.stop();
  });

  it("cancels a running rebuild and offers the update again", async () => {
    const repo = checkoutWithUpdateScript();
    const cancel = vi.fn();
    const service = unsignedRebuildService(repo, vi.fn(), () => ({
      start: () => undefined,
      cancel,
    }));
    await service.check(true);
    await service.apply();

    const state = service.cancel();
    expect(state).toMatchObject({ phase: "available", install: "script" });
    expect(cancel).toHaveBeenCalledTimes(1);
    service.stop();
  });

  it("offers only the manual command when the checkout is gone", async () => {
    const service = new UpdateService({
      autoUpdate: () => true,
      onState: (next) => states.push(next),
      checkSupport: async () => ({ supported: false, reason: "unsigned_mac" }),
      instanceDesktopVersion: async () => "0.1.3-0",
      repoDir: () => null,
      buildLogPath: () => path.join(os.tmpdir(), "podgents-update-test.log"),
    });
    service.start();
    const available = await service.check(true);
    expect(available).toMatchObject({
      phase: "available",
      canApply: false,
      scriptKind: "install",
      updateCommand:
        "curl -fsSL https://github.com/podgents/podgents/releases/latest/download/install-desktop.sh | bash -s -- --version 0.1.3-0",
    });

    expect((await service.apply()).phase).toBe("available");
    service.stop();
  });

  it("runs the bundled installer script for release builds without a checkout", async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-installer-"));
    const script = path.join(dir, "install-desktop.sh");
    fs.writeFileSync(script, "#!/usr/bin/env bash\nexit 0\n", { mode: 0o755 });
    tempDirs.push(dir);

    const restarted = vi.fn();
    let captured: import("../src/update-runner").InstallRunnerOptions | null = null;

    const service = new UpdateService({
      autoUpdate: () => true,
      onState: (next) => states.push(next),
      checkSupport: async () => ({ supported: false, reason: "unsigned_mac" }),
      instanceDesktopVersion: async () => "0.1.3-0",
      instanceDesktopDownloadUrl: async () => "https://github.com/podgents/podgents/releases",
      repoDir: () => null,
      installScriptPath: () => script,
      installDir: () => "/Applications",
      buildLogPath: () => path.join(dir, "update-build.log"),
      restart: restarted,
      installRunnerFactory: (options) => {
        captured = options;
        return { start: () => undefined, cancel: () => undefined };
      },
    });
    service.start();
    const available = await service.check(true);
    expect(available).toMatchObject({
      phase: "available",
      install: "script",
      scriptKind: "install",
      canApply: true,
    });

    const applying = await service.apply();
    expect(applying).toMatchObject({ phase: "applying", step: "download" });
    expect(captured).toMatchObject({
      scriptPath: script,
      version: "0.1.3-0",
      feedUrl: "https://github.com/podgents/podgents/releases/latest/download",
      installDir: "/Applications",
    });

    captured!.onStep("install");
    expect(service.state()).toMatchObject({ phase: "applying", step: "install" });
    captured!.onExit({ code: 0, log: "" });
    expect(service.state().phase).toBe("applied");
    expect(restarted).toHaveBeenCalledTimes(1);
    service.stop();
  });
});

function unsignedRebuildService(
  repoDir: string,
  restart: () => void,
  runnerFactory: (options: {
    onStep: (step: string) => void;
    onExit: (result: { code: number | null; log: string }) => void;
    serverUrl: string | null;
    arch: string;
  }) => { start: () => void; cancel: () => void },
): UpdateService {
  const service = new UpdateService({
    autoUpdate: () => true,
    onState: (next) => states.push(next),
    checkSupport: async () => ({ supported: false, reason: "unsigned_mac" }),
    instanceDesktopVersion: async () => "0.1.3-0",
    instanceBase: () => "https://podgents.example.com",
    repoDir: () => repoDir,
    buildLogPath: () => path.join(repoDir, "update-build.log"),
    restart,
    runnerFactory: runnerFactory as never,
  });
  service.start();
  return service;
}

const tempDirs: string[] = [];

function checkoutWithUpdateScript(): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-repo-"));
  fs.mkdirSync(path.join(dir, "scripts"));
  fs.writeFileSync(path.join(dir, "scripts", "update-desktop.sh"), "#!/usr/bin/env bash\nexit 0\n", { mode: 0o755 });
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  for (const dir of tempDirs.splice(0)) fs.rmSync(dir, { recursive: true, force: true });
});

function unsignedService(instanceDesktopVersion: () => Promise<string | undefined>): UpdateService {
  const service = new UpdateService({
    autoUpdate: () => true,
    onState: (next) => states.push(next),
    checkSupport: async () => ({ supported: false, reason: "unsigned_mac" }),
    instanceDesktopVersion,
  });
  service.start();
  return service;
}

describe("compareVersions", () => {
  it("orders product and revision segments", () => {
    expect(compareVersions("0.1.3-0", "0.1.2-0")).toBe(1);
    expect(compareVersions("0.1.2-1", "0.1.2-0")).toBe(1);
    expect(compareVersions("0.1.2-0", "0.1.2")).toBe(0);
    expect(compareVersions("0.1.2-0", "0.1.3-0")).toBe(-1);
    expect(compareVersions("0.1.3-beta.1", "0.1.3-0")).toBe(0);
  });
});
