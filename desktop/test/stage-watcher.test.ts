import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { formatBrowserTitle, resolveAgentBrowserRunDir, StageWatcher } from "../src/stage-watcher";

function makeTempDir(prefix: string): string {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

describe("StageWatcher", () => {
  it("computes the agent-browser namespace run directory and concise browser titles", () => {
    expect(resolveAgentBrowserRunDir("podgents", "/home/alice")).toBe(
      path.join("/home/alice", ".agent-browser", "namespaces", "podgents", "run"),
    );
    expect(formatBrowserTitle("https://www.github.com/podgents/podgents", "task-1")).toBe("github.com");
    expect(formatBrowserTitle("about:blank", "task-1")).toBe("task-1");
  });

  it("discovers live agent-browser sessions and skips stale dead PIDs", () => {
    const browserRunDir = makeTempDir("podgents-stage-browser-");
    fs.writeFileSync(path.join(browserRunDir, "live.stream"), "62361\n");
    fs.writeFileSync(path.join(browserRunDir, "live.pid"), "4242\n");
    fs.writeFileSync(
      path.join(browserRunDir, "live.target"),
      JSON.stringify({ targetId: "t1", url: "https://example.com/app", pinned: false }),
    );
    fs.writeFileSync(path.join(browserRunDir, "live.engine"), "chrome\n");

    fs.writeFileSync(path.join(browserRunDir, "stale.stream"), "62362\n");
    fs.writeFileSync(path.join(browserRunDir, "stale.pid"), "9999\n");

    const updates: number[] = [];
    const watcher = new StageWatcher({
      browserRunDir,
      isPidAlive: (pid) => pid === 4242,
      onChange: (snap) => updates.push(snap.sessions.length),
    });

    const snapshot = watcher.refresh();
    expect(snapshot.hasActiveSessions).toBe(true);
    expect(snapshot.sessions).toHaveLength(1);
    expect(snapshot.sessions[0]).toMatchObject({
      id: "browser:live",
      kind: "browser",
      sessionName: "live",
      title: "example.com",
      url: "https://example.com/app",
      streamPort: 62361,
      engine: "chrome",
      pid: 4242,
      active: true,
    });
    expect(updates).toEqual([1]);

    // A repeat scan with no change must not fire duplicate updates.
    watcher.refresh();
    expect(updates).toEqual([1]);
    watcher.stop();
  });

  it("tails agent-desktop trace segments, ignores passive probes, and enriches metadata", async () => {
    const browserRunDir = makeTempDir("podgents-stage-empty-");
    const desktopHome = makeTempDir("podgents-stage-desktop-");
    const sessionId = "run-42";
    const traceDir = path.join(desktopHome, "sessions", sessionId, "trace");
    fs.mkdirSync(traceDir, { recursive: true });

    let clock = 1_700_000_010_000;
    const resolveDesktopMeta = vi.fn(async () => ({
      appName: "Finder",
      windowId: "w-4521",
      windowTitle: "Downloads",
      windowBounds: { x: 100, y: 100, width: 1000, height: 800 },
    }));

    const watcher = new StageWatcher({
      browserRunDir,
      agentDesktopHome: desktopHome,
      agentDesktopSessionId: sessionId,
      resolveDesktopMeta,
      now: () => clock,
      onChange: () => undefined,
    });

    const traceFile = path.join(traceDir, "1001-1.jsonl");
    fs.writeFileSync(
      traceFile,
      [
        JSON.stringify({ event: "trace.meta", ts_ms: clock - 100 }),
        JSON.stringify({ event: "command.start", command: "permissions", ts_ms: clock - 50 }),
        JSON.stringify({ event: "command.end", command: "permissions", ok: true, ts_ms: clock - 40 }),
      ].join("\n") + "\n",
    );

    // Passive probe commands must not open the floating stage.
    expect(watcher.refresh().sessions).toHaveLength(0);

    // Append real automation commands and verify incremental tail + metadata enrichment.
    fs.appendFileSync(
      traceFile,
      [
        JSON.stringify({ event: "command.start", command: "snapshot", ts_ms: clock }),
        JSON.stringify({ event: "command.end", command: "snapshot", ok: true, duration_ms: 48, ts_ms: clock + 50 }),
        JSON.stringify({
          event: "command.end",
          command: "click",
          ok: true,
          duration_ms: 21,
          bounds: { x: 550, y: 450, width: 100, height: 100 },
          ts_ms: clock + 120,
        }),
      ].join("\n") + "\n",
    );

    const first = watcher.refresh();
    expect(first.sessions).toHaveLength(1);
    expect(first.sessions[0]).toMatchObject({
      id: "desktop:run-42",
      kind: "desktop",
      lastCommand: "click",
      status: "idle",
      active: true,
    });

    await vi.waitFor(() => {
      const snap = watcher.snapshot();
      expect(snap.sessions[0]?.kind === "desktop" && snap.sessions[0].windowId).toBe("w-4521");
    });

    const enriched = watcher.snapshot().sessions[0];
    expect(enriched).toMatchObject({
      kind: "desktop",
      appName: "Finder",
      windowId: "w-4521",
      windowTitle: "Downloads",
      title: "Downloads",
    });

    // Switching to another window clears cached bounds from the previous window.
    fs.appendFileSync(
      traceFile,
      JSON.stringify({
        event: "command.end",
        command: "click",
        ok: true,
        window_id: "w-9999",
        bounds: { x: 2000, y: 2000, width: 100, height: 100 },
        ts_ms: clock + 200,
      }) + "\n",
    );
    const switched = watcher.refresh();
    const switchedDesktop = switched.sessions[0];
    expect(switchedDesktop?.kind).toBe("desktop");
    if (switchedDesktop?.kind === "desktop") {
      expect(switchedDesktop.windowId).toBe("w-9999");
      expect(switchedDesktop.cursor).toBeDefined();
      // If stale 100..1100 bounds were still applied to x=2000, cursor would clamp to 0.95.
      expect(switchedDesktop.cursor!.x).toBeLessThan(0.9);
    }

    // After the active TTL elapses without further commands, the desktop session expires cleanly.
    clock += 60_000;
    expect(watcher.refresh().sessions).toHaveLength(0);
    watcher.stop();
  });
});
