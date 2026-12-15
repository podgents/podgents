import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { StageWatcher } from "../src/stage-watcher";
import {
  PATH_PROBE_BEGIN,
  PATH_PROBE_END,
  resetUserShellPathCache,
  warmUserShellPath,
} from "../src/shell-path";
import {
  DOCKER_DESKTOP_DOWNLOAD_URL,
  readVirtualDesktopStreamAuth,
  VIRTUAL_DESKTOP_SESSION_ID,
  VirtualDesktopController,
  type VirtualDesktopStatus,
} from "../src/virtual-desktop";

describe("virtual desktop shell integration", () => {
  it("reads loopback stream auth only when enabled and running", () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-"));
    const stateFile = path.join(dir, "state.json");

    expect(readVirtualDesktopStreamAuth(stateFile)).toBeNull();

    fs.writeFileSync(
      stateFile,
      JSON.stringify({ enabled: true, state: "sleeping", stream_port: 18001, stream_token: "abc" }),
    );
    expect(readVirtualDesktopStreamAuth(stateFile)).toBeNull();

    fs.writeFileSync(
      stateFile,
      JSON.stringify({ enabled: true, state: "running", stream_port: 18001, stream_token: "secret" }),
    );
    expect(readVirtualDesktopStreamAuth(stateFile)).toEqual({ port: 18001, token: "secret" });
  });

  it("discovers running virtual desktop sessions alongside browser sessions in StageWatcher", () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-stage-vd-"));
    const browserRunDir = path.join(dir, "browser");
    fs.mkdirSync(browserRunDir, { recursive: true });
    const stateFile = path.join(dir, "state.json");
    fs.writeFileSync(
      stateFile,
      JSON.stringify({
        enabled: true,
        state: "running",
        backend: "boxlite",
        resolution: "1280x800",
        stream_port: 19234,
        stream_token: "never-exposed-to-snapshot",
        updated_at: "2026-12-08T08:00:00Z",
      }),
    );

    const onChange = vi.fn();
    const watcher = new StageWatcher({
      browserRunDir,
      virtualDesktopStatePath: stateFile,
      onChange,
    });
    const snap = watcher.refresh();
    expect(snap.hasActiveSessions).toBe(true);
    expect(snap.sessions).toHaveLength(1);
    expect(snap.sessions[0]).toMatchObject({
      id: VIRTUAL_DESKTOP_SESSION_ID,
      kind: "virtual",
      title: "Linux",
      backend: "boxlite",
      resolution: "1280x800",
      streamPort: 19234,
      active: true,
    });
    expect(JSON.stringify(snap)).not.toContain("never-exposed-to-snapshot");
  });

  it("prefixes unified podgents CLI invocations with daemon vdesktop", async () => {
    const calls: string[][] = [];
    const onStatus = vi.fn();
    const controller = new VirtualDesktopController({
      daemonBinary: "/app/runtime/bin/podgents",
      runtimeDataDir: "/tmp/podgents-rt",
      exec: async (_cmd, args) => {
        calls.push(args);
        return {
          stdout: JSON.stringify({
            enabled: true,
            state: "sleeping",
            backend: "boxlite",
            resolution: "1440x900",
            profile: "standard",
            idle_sleep_minutes: 30,
            mount_workspace: true,
          }),
          stderr: "",
        };
      },
      onStatus,
    });

    const next = await controller.updateConfig({ enabled: true, resolution: "1440x900" });
    expect(next.enabled).toBe(true);
    expect(next.resolution).toBe("1440x900");
    expect(calls[0]?.slice(0, 2)).toEqual(["daemon", "vdesktop"]);
    expect(calls[0]).toContain("config");
    expect(onStatus).toHaveBeenCalledWith(next);
  });

  it("streams setup progress phases without prematurely flipping enabled and returns final restart status", async () => {
    if (process.platform === "win32") return;
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-setup-"));
    const fakeBin = path.join(dir, "podgents");
    fs.writeFileSync(
      fakeBin,
      [
        "#!/bin/sh",
        'echo \'{"event":"progress","phase":"download","percent":42}\'',
        'echo \'{"event":"status","status":{"enabled":false,"state":"unavailable","error_reason":"docker_restart_required","can_setup":false}}\'',
        "exit 1",
      ].join("\n"),
      { mode: 0o700 },
    );

    const emitted: VirtualDesktopStatus[] = [];
    const controller = new VirtualDesktopController({
      daemonBinary: fakeBin,
      runtimeDataDir: dir,
      onStatus: (st) => emitted.push(st),
    });

    const result = await controller.setup();
    expect(DOCKER_DESKTOP_DOWNLOAD_URL.startsWith("https://www.docker.com/")).toBe(true);
    expect(result).toMatchObject({
      enabled: false,
      state: "unavailable",
      error_reason: "docker_restart_required",
      can_setup: false,
    });
    expect(emitted.some((st) => st.state === "preparing" && st.progress_phase === "download" && st.progress === 42 && !st.enabled)).toBe(true);
  });

  it("treats cancelPrepare exit with non-zero code and null signal (Windows TerminateProcess semantics) as cancel", async () => {
    if (process.platform === "win32") return;
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-cancel-"));
    const fakeBin = path.join(dir, "podgents");
    // Trap SIGTERM and exit 1 so Node reports signal=null, code=1 just like Windows TerminateProcess.
    fs.writeFileSync(
      fakeBin,
      [
        "#!/bin/sh",
        "trap 'exit 1' TERM",
        'for a in "$@"; do',
        '  if [ "$a" = "status" ]; then',
        '    echo \'{"enabled":false,"state":"unavailable","error_reason":"docker_required","can_setup":true}\'',
        "    exit 0",
        "  fi",
        "done",
        'echo \'{"event":"progress","phase":"download","percent":25}\'',
        "while true; do sleep 0.1; done",
      ].join("\n"),
      { mode: 0o700 },
    );

    let cancelTriggered = false;
    const controller = new VirtualDesktopController({
      daemonBinary: fakeBin,
      runtimeDataDir: dir,
      onStatus: (st) => {
        if (!cancelTriggered && st.state === "preparing" && st.progress === 25) {
          cancelTriggered = true;
          expect(controller.cancelPrepare()).toBe(true);
        }
      },
    });

    const result = await controller.setup();
    expect(cancelTriggered).toBe(true);
    expect(result).toMatchObject({
      enabled: false,
      state: "unavailable",
      error_reason: "docker_required",
      can_setup: true,
    });
  });

  it("forwards --pull on prepare and restart streaming actions", async () => {
    if (process.platform === "win32") return;
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-pull-"));
    const logFile = path.join(dir, "args.log");
    const fakeBin = path.join(dir, "podgents");
    fs.writeFileSync(
      fakeBin,
      [
        "#!/bin/sh",
        `echo "$@" >> "${logFile}"`,
        'echo \'{"event":"progress","phase":"image","percent":60}\'',
        'echo \'{"event":"status","status":{"enabled":true,"state":"running","backend":"docker","image":"ghcr.io/podgents/podgents-vdesktop:0.2.0","running_image":"ghcr.io/podgents/podgents-vdesktop:0.2.0"}}\'',
      ].join("\n"),
      { mode: 0o700 },
    );

    const controller = new VirtualDesktopController({
      daemonBinary: fakeBin,
      runtimeDataDir: dir,
    });

    const prep = await controller.prepare({ pull: true });
    expect(prep.image).toBe("ghcr.io/podgents/podgents-vdesktop:0.2.0");

    const restarted = await controller.restart({ pull: true });
    expect(restarted.running_image).toBe("ghcr.io/podgents/podgents-vdesktop:0.2.0");

    const lines = fs.readFileSync(logFile, "utf8").trim().split("\n");
    expect(lines[0]).toContain("prepare --pull --stream");
    expect(lines[1]).toContain("restart --pull --stream");
  });

  it("rejects prepare and restart on non-zero exit even when a final status event was streamed", async () => {
    if (process.platform === "win32") return;
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-pull-fail-"));
    const fakeBin = path.join(dir, "podgents");
    fs.writeFileSync(
      fakeBin,
      [
        "#!/bin/sh",
        'echo \'{"event":"progress","phase":"image","percent":20}\'',
        'echo \'{"event":"status","status":{"enabled":true,"state":"running","backend":"docker","image":"ghcr.io/podgents/podgents-vdesktop:0.1.0","running_image":"ghcr.io/podgents/podgents-vdesktop:0.1.0"}}\'',
        'echo "docker pull failed: manifest unknown" >&2',
        "exit 1",
      ].join("\n"),
      { mode: 0o700 },
    );

    const emitted: VirtualDesktopStatus[] = [];
    const controller = new VirtualDesktopController({
      daemonBinary: fakeBin,
      runtimeDataDir: dir,
      onStatus: (st) => emitted.push(st),
    });

    await expect(controller.restart({ pull: true })).rejects.toThrow("manifest unknown");
    await expect(controller.prepare({ pull: true })).rejects.toThrow("manifest unknown");
    expect(emitted[emitted.length - 1]).toMatchObject({
      state: "running",
      running_image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
    });
  });

  it("awaits an in-flight shell PATH warm-up for both plain and streaming actions", async () => {
    if (process.platform === "win32") return;
    resetUserShellPathCache();
    const previousPath = process.env.PATH;
    process.env.PATH = "/usr/bin:/bin:/usr/sbin:/sbin";
    try {
      let releaseWarm!: (value: { stdout: string; status: number }) => void;
      const runShellAsync = vi.fn(
        () =>
          new Promise<{ stdout: string; status: number }>((resolve) => {
            releaseWarm = resolve;
          }),
      );
      const warmPromise = warmUserShellPath({
        platform: process.platform,
        env: { SHELL: "/bin/zsh" },
        existsSync: () => true,
        runShellAsync,
      });

      const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pg-vd-warm-"));
      const capturedPathFile = path.join(dir, "stream-path.txt");
      const fakeBin = path.join(dir, "podgents");
      fs.writeFileSync(
        fakeBin,
        [
          "#!/bin/sh",
          `printf '%s' "$PATH" > '${capturedPathFile}'`,
          'echo \'{"event":"status","status":{"enabled":true,"state":"running"}}\'',
          "exit 0",
        ].join("\n"),
        { mode: 0o700 },
      );

      let cliEnvPath = "";
      const plainController = new VirtualDesktopController({
        daemonBinary: "/app/runtime/bin/podgents",
        runtimeDataDir: dir,
        platform: process.platform,
        exec: async (_cmd, _args, options) => {
          cliEnvPath = options.env.PATH ?? "";
          return { stdout: JSON.stringify({ enabled: true, state: "sleeping" }), stderr: "" };
        },
      });
      const streamController = new VirtualDesktopController({
        daemonBinary: fakeBin,
        runtimeDataDir: dir,
        platform: process.platform,
      });

      const plainCall = plainController.updateConfig({ enabled: true });
      const streamCall = streamController.start();

      // Neither call should have spawned before the in-flight warm-up resolves.
      await new Promise((resolve) => setTimeout(resolve, 30));
      expect(cliEnvPath).toBe("");
      expect(fs.existsSync(capturedPathFile)).toBe(false);

      releaseWarm({
        stdout: `${PATH_PROBE_BEGIN}/opt/warmed-toolchain/bin:/usr/bin:/bin${PATH_PROBE_END}`,
        status: 0,
      });
      await Promise.all([warmPromise, plainCall, streamCall]);

      expect(runShellAsync).toHaveBeenCalledTimes(1);
      expect(cliEnvPath.split(":")).toContain("/opt/warmed-toolchain/bin");
      expect(fs.readFileSync(capturedPathFile, "utf8").split(":")).toContain("/opt/warmed-toolchain/bin");
    } finally {
      process.env.PATH = previousPath;
      resetUserShellPathCache();
    }
  });
});
