import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { StageWatcher } from "../src/stage-watcher";
import {
  readVirtualDesktopStreamAuth,
  VIRTUAL_DESKTOP_SESSION_ID,
  VirtualDesktopController,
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
});
