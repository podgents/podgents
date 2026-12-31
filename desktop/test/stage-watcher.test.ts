import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import {
  formatBrowserTitle,
  readSnapshotRefmapMeta,
  resolveAgentBrowserRunDir,
  StageWatcher,
} from "../src/stage-watcher";
import { matchBrowserRunRecord } from "../src/stage-watcher/provenance";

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

  it("skips idle run scans and rereads only changed provenance while sessions are live", () => {
    const dir = makeTempDir("podgents-stage-cache-");
    const stageRunsDir = path.join(dir, "runs");
    fs.mkdirSync(stageRunsDir);
    const run = path.join(stageRunsDir, "run.json");
    const other = path.join(stageRunsDir, "other.json");
    const topic = (id: string) => JSON.stringify({ browser_session: "a", topic_id: id });
    fs.writeFileSync(run, topic("first"));
    fs.writeFileSync(other, JSON.stringify({ browser_session: "b", topic_id: "second" }));
    const watcher = new StageWatcher({ browserRunDir: dir, stageRunsDir, onChange: () => {} });
    const read = vi.spyOn(fs, "readFileSync");
    const runReads = () => read.mock.calls.filter(([file]) => file === run || file === other).length;
    try {
      expect(watcher.refresh().sessions).toHaveLength(0);
      expect(runReads()).toBe(0);
      fs.writeFileSync(path.join(dir, "a.stream"), "5123");
      fs.writeFileSync(path.join(dir, "b.stream"), "5124");
      const current = () => watcher.refresh().sessions.find((s) => s.id === "browser:a")?.topicId;
      expect(current()).toBe("first");
      expect(current()).toBe("first");
      expect(runReads()).toBe(2);
      fs.writeFileSync(run + ".tmp", topic("third"));
      fs.renameSync(run + ".tmp", run);
      expect(current()).toBe("third");
      expect(runReads()).toBe(3);
      fs.unlinkSync(run);
      expect(current()).toBeUndefined();
      expect(runReads()).toBe(3);
    } finally {
      read.mockRestore();
      watcher.stop();
      fs.rmSync(dir, { recursive: true, force: true });
    }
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

  it("ingests commandless snapshot.saved events, reads refmap metadata, and clears stale windows on app switch", async () => {
    const browserRunDir = makeTempDir("podgents-stage-empty-");
    const desktopHome = makeTempDir("podgents-stage-desktop-");
    const sessionId = "run-99";
    const sessionDir = path.join(desktopHome, "sessions", sessionId);
    const traceDir = path.join(sessionDir, "trace");
    const snap1Dir = path.join(sessionDir, "snapshots", "snap-notes");
    fs.mkdirSync(traceDir, { recursive: true });
    fs.mkdirSync(snap1Dir, { recursive: true });
    fs.writeFileSync(path.join(sessionDir, "latest_snapshot_id"), "snap-notes\n");
    fs.writeFileSync(
      path.join(snap1Dir, "refmap.json"),
      JSON.stringify({
        counter: 2,
        inner: {
          e1: { source_app: "Dock", source_surface: "dock", source_window_title: "Dock", pid: 10 },
          e2: { source_app: "Notes", source_surface: "window", source_window_title: "Roadmap", pid: 777 },
        },
      }),
    );

    expect(readSnapshotRefmapMeta(desktopHome, sessionId)).toEqual({
      appName: "Notes",
      windowTitle: "Roadmap",
      pid: 777,
    });

    const resolveDesktopMeta = vi.fn(async (_sid: string, hint?: { appName?: string }) =>
      hint?.appName === "Notes"
        ? { appName: "Notes", windowId: "w-777", windowTitle: "Roadmap" }
        : { appName: "Slack", windowId: "w-888", windowTitle: "General" },
    );

    let clock = 1_700_000_050_000;
    const watcher = new StageWatcher({
      browserRunDir,
      agentDesktopHome: desktopHome,
      agentDesktopSessionId: sessionId,
      resolveDesktopMeta,
      now: () => clock,
      onChange: () => undefined,
    });

    const traceFile = path.join(traceDir, "2001-1.jsonl");
    fs.writeFileSync(
      traceFile,
      [
        JSON.stringify({ event: "command.start", command: "snapshot", ts_ms: clock }),
        JSON.stringify({ event: "snapshot.saved", app: "Notes", snapshot_id: "snap-notes", ref_count: 2, ts_ms: clock + 10 }),
        JSON.stringify({ event: "command.end", command: "snapshot", ok: true, duration_ms: 15, ts_ms: clock + 20 }),
      ].join("\n") + "\n",
    );

    const first = watcher.refresh();
    expect(first.sessions[0]).toMatchObject({
      kind: "desktop",
      appName: "Notes",
      windowTitle: "Roadmap",
    });

    await vi.waitFor(() => {
      const s = watcher.snapshot().sessions[0];
      expect(s?.kind === "desktop" && s.windowId).toBe("w-777");
    });

    // Switch to another app within the throttle window and verify immediate re-probe.
    clock += 200;
    fs.appendFileSync(
      traceFile,
      JSON.stringify({ event: "snapshot.saved", app: "Slack", snapshot_id: "snap-slack", ref_count: 1, ts_ms: clock }) + "\n",
    );
    const switching = watcher.refresh();
    expect(switching.sessions[0]).toMatchObject({
      kind: "desktop",
      appName: "Slack",
    });
    expect(switching.sessions[0]?.kind === "desktop" && switching.sessions[0].windowId).toBeUndefined();

    await vi.waitFor(() => {
      const s = watcher.snapshot().sessions[0];
      expect(s?.kind === "desktop" && s.windowId).toBe("w-888");
    });
    watcher.stop();
  });

  it("attributes browser, desktop, and virtual desktop sessions to their owning topic and agent", () => {
    const browserRunDir = makeTempDir("podgents-stage-attr-browser-");
    const desktopHome = makeTempDir("podgents-stage-attr-desktop-");
    const stageRunsDir = makeTempDir("podgents-stage-attr-runs-");
    const vdesktopDir = makeTempDir("podgents-stage-attr-vdesktop-");
    const vdesktopStatePath = path.join(vdesktopDir, "state.json");

    fs.writeFileSync(path.join(browserRunDir, "topic-394662f9-849c4ce4.stream"), "62400\n");
    fs.writeFileSync(path.join(browserRunDir, "topic-394662f9-849c4ce4.pid"), "5151\n");
    fs.writeFileSync(
      path.join(browserRunDir, "topic-394662f9-849c4ce4.target"),
      JSON.stringify({ url: "https://podgents.dev/docs" }),
    );

    const traceDir = path.join(desktopHome, "sessions", "desk-1", "trace");
    fs.mkdirSync(traceDir, { recursive: true });
    const now = 1_700_000_200_000;
    fs.writeFileSync(
      path.join(traceDir, "1.jsonl"),
      JSON.stringify({ event: "command.start", command: "click", app: "Notes", ts_ms: now }) + "\n",
    );

    fs.writeFileSync(
      path.join(stageRunsDir, "run-1.json"),
      JSON.stringify({
        run_id: "run-1",
        workspace_id: "ws-1",
        topic_id: "394662f9-ca22-4691-a1b1-084c61d5634e",
        topic_title: "话题小窗支持内嵌与窗口模式",
        agent_id: "849c4ce4-959c-4dd1-a814-2514e6e82485",
        agent_name: "Gemini Neon",
        browser_session: "topic-394662f9-849c4ce4",
        desktop_session: "desk-1",
        active: true,
        updated_at: new Date(now).toISOString(),
      }),
    );

    fs.writeFileSync(
      vdesktopStatePath,
      JSON.stringify({
        enabled: true,
        state: "running",
        backend: "boxlite",
        resolution: "1280x800",
        stream_port: 62500,
        pid: 5152,
        last_topic_id: "topic-vd-1",
        last_topic_title: "虚拟桌面任务",
        last_agent_id: "agent-vd-1",
        last_agent_name: "Claude Ops",
        last_activity_at: new Date(now).toISOString(),
      }),
    );

    const watcher = new StageWatcher({
      browserRunDir,
      agentDesktopHome: desktopHome,
      agentDesktopSessionId: "desk-1",
      virtualDesktopStatePath: vdesktopStatePath,
      stageRunsDir,
      isPidAlive: (pid) => pid === 5151 || pid === 5152,
      now: () => now,
      onChange: () => undefined,
    });

    const snap = watcher.refresh();
    const browser = snap.sessions.find((s) => s.kind === "browser");
    const desktop = snap.sessions.find((s) => s.kind === "desktop");
    const virtual = snap.sessions.find((s) => s.kind === "virtual");

    expect(browser).toMatchObject({
      topicId: "394662f9-ca22-4691-a1b1-084c61d5634e",
      topicTitle: "话题小窗支持内嵌与窗口模式",
      agentId: "849c4ce4-959c-4dd1-a814-2514e6e82485",
      agentName: "Gemini Neon",
    });
    expect(desktop).toMatchObject({
      topicId: "394662f9-ca22-4691-a1b1-084c61d5634e",
      topicTitle: "话题小窗支持内嵌与窗口模式",
      agentId: "849c4ce4-959c-4dd1-a814-2514e6e82485",
      agentName: "Gemini Neon",
    });
    expect(virtual).toMatchObject({
      topicId: "topic-vd-1",
      topicTitle: "虚拟桌面任务",
      agentId: "agent-vd-1",
      agentName: "Claude Ops",
      active: true,
    });
    watcher.stop();
  });

  it("marks browser and virtual desktop sessions inactive once their owning run finishes or goes idle", () => {
    const browserRunDir = makeTempDir("podgents-stage-idle-browser-");
    const stageRunsDir = makeTempDir("podgents-stage-idle-runs-");
    const vdesktopDir = makeTempDir("podgents-stage-idle-vdesktop-");
    const vdesktopStatePath = path.join(vdesktopDir, "state.json");
    let clock = 1_700_000_500_000;

    fs.writeFileSync(path.join(browserRunDir, "bot-abc12345.stream"), "62410\n");
    fs.writeFileSync(path.join(browserRunDir, "bot-abc12345.pid"), "5252\n");
    fs.writeFileSync(
      path.join(browserRunDir, "bot-abc12345.target"),
      JSON.stringify({ url: "https://mail.podgents.com" }),
    );

    const runPath = path.join(stageRunsDir, "run-bot-1.json");
    const writeRun = (active: boolean, updatedAt: number) => {
      fs.writeFileSync(
        runPath + ".tmp",
        JSON.stringify({
          run_id: "run-bot-1",
          workspace_id: "ws-1",
          topic_id: "topic-home-1",
          topic_title: "PodGents 官方运营",
          agent_id: "abc12345-0000-0000-0000-000000000001",
          agent_name: "PodGents 官方运营",
          browser_session: "bot-abc12345",
          active,
          updated_at: new Date(updatedAt).toISOString(),
        }),
      );
      fs.renameSync(runPath + ".tmp", runPath);
    };

    writeRun(true, clock);
    fs.writeFileSync(
      vdesktopStatePath,
      JSON.stringify({
        enabled: true,
        state: "running",
        backend: "docker",
        resolution: "1280x800",
        stream_port: 62510,
        pid: 5253,
        last_topic_id: "topic-home-1",
        last_topic_title: "PodGents 官方运营",
        last_agent_id: "abc12345-0000-0000-0000-000000000001",
        last_agent_name: "PodGents 官方运营",
        last_activity_at: new Date(clock).toISOString(),
      }),
    );

    const watcher = new StageWatcher({
      browserRunDir,
      virtualDesktopStatePath: vdesktopStatePath,
      stageRunsDir,
      isPidAlive: (pid) => pid === 5252 || pid === 5253,
      now: () => clock,
      onChange: () => undefined,
    });

    try {
      const runningSnap = watcher.refresh();
      expect(runningSnap.hasActiveSessions).toBe(true);
      expect(runningSnap.sessions.filter((s) => s.active)).toHaveLength(2);

      // Once the run finishes, both persistent browser and warm virtual desktop become inactive.
      clock += 2_000;
      writeRun(false, clock);
      const finishedSnap = watcher.refresh();
      expect(finishedSnap.hasActiveSessions).toBe(false);
      expect(finishedSnap.sessions).toHaveLength(2);
      expect(finishedSnap.sessions.every((s) => s.active === false)).toBe(true);
    } finally {
      watcher.stop();
      fs.rmSync(browserRunDir, { recursive: true, force: true });
      fs.rmSync(stageRunsDir, { recursive: true, force: true });
      fs.rmSync(vdesktopDir, { recursive: true, force: true });
    }
  });

  it("does not misattribute pruned named browsers, partial vdesktop matches, or crashed daemon runs", () => {
    const browserRunDir = makeTempDir("podgents-stage-strict-browser-");
    const stageRunsDir = makeTempDir("podgents-stage-strict-runs-");
    const vdesktopDir = makeTempDir("podgents-stage-strict-vdesktop-");
    const vdesktopStatePath = path.join(vdesktopDir, "state.json");
    let clock = 1_700_000_900_000;

    // Old named bot browser whose run record has already been pruned (>30m ago).
    const oldStream = path.join(browserRunDir, "bot-deadbeef.stream");
    fs.writeFileSync(oldStream, "62420\n");
    fs.writeFileSync(path.join(browserRunDir, "bot-deadbeef.pid"), "6100\n");
    const oldTime = new Date(clock - 120_000);
    fs.utimesSync(oldStream, oldTime, oldTime);

    // Warm virtual desktop whose last owner was (agent-a, topic-a) two minutes ago.
    fs.writeFileSync(
      vdesktopStatePath,
      JSON.stringify({
        enabled: true,
        state: "running",
        backend: "docker",
        resolution: "1280x800",
        stream_port: 62520,
        pid: 6101,
        last_topic_id: "topic-a",
        last_agent_id: "agent-a",
        last_activity_at: new Date(clock - 120_000).toISOString(),
      }),
    );

    // An unrelated active run for the SAME agent in a DIFFERENT topic (topic-b).
    fs.writeFileSync(
      path.join(stageRunsDir, "run-other.json"),
      JSON.stringify({
        run_id: "run-other",
        topic_id: "topic-b",
        topic_title: "其他话题",
        agent_id: "agent-a",
        agent_name: "Agent A",
        browser_session: "topic-topicb-agenta",
        daemon_pid: 6200,
        active: true,
        updated_at: new Date(clock).toISOString(),
      }),
    );

    // A browser owned by a run whose daemon PID already exited without writing active: false.
    const crashedStream = path.join(browserRunDir, "bot-c0ffee01.stream");
    fs.writeFileSync(crashedStream, "62421\n");
    fs.writeFileSync(path.join(browserRunDir, "bot-c0ffee01.pid"), "6102\n");
    fs.utimesSync(crashedStream, oldTime, oldTime);
    fs.writeFileSync(
      path.join(stageRunsDir, "run-crashed.json"),
      JSON.stringify({
        run_id: "run-crashed",
        topic_id: "topic-c",
        agent_id: "c0ffee01-0000-0000-0000-000000000001",
        browser_session: "bot-c0ffee01",
        daemon_pid: 99999,
        active: true,
        updated_at: new Date(clock).toISOString(),
      }),
    );

    const alivePids = new Set([6100, 6101, 6102, 6200]);
    const watcher = new StageWatcher({
      browserRunDir,
      virtualDesktopStatePath: vdesktopStatePath,
      stageRunsDir,
      isPidAlive: (pid) => alivePids.has(pid),
      now: () => clock,
      onChange: () => undefined,
    });

    try {
      const snap = watcher.refresh();
      const oldBrowser = snap.sessions.find((s) => s.id === "browser:bot-deadbeef");
      const vdesktop = snap.sessions.find((s) => s.id === "virtual:vdesktop");
      const crashedBrowser = snap.sessions.find((s) => s.id === "browser:bot-c0ffee01");

      expect(oldBrowser?.active).toBe(false);
      expect(oldBrowser?.topicId).toBeUndefined();
      expect(oldBrowser?.agentId).toBeUndefined();
      expect(vdesktop?.active).toBe(false);
      expect(crashedBrowser?.active).toBe(false);
      expect(snap.hasActiveSessions).toBe(false);

      // Even a legacy active record without daemon_pid expires once staleRunTtlMs elapses.
      fs.writeFileSync(
        path.join(stageRunsDir, "run-legacy.json"),
        JSON.stringify({
          run_id: "run-legacy",
          topic_id: "topic-legacy",
          agent_id: "deadbeef-0000-0000-0000-000000000001",
          browser_session: "bot-deadbeef",
          active: true,
          updated_at: new Date(clock - 3 * 60 * 60 * 1_000).toISOString(),
        }),
      );
      const staleSnap = watcher.refresh();
      expect(staleSnap.sessions.find((s) => s.id === "browser:bot-deadbeef")?.active).toBe(false);
    } finally {
      watcher.stop();
      fs.rmSync(browserRunDir, { recursive: true, force: true });
      fs.rmSync(stageRunsDir, { recursive: true, force: true });
      fs.rmSync(vdesktopDir, { recursive: true, force: true });
    }
  });

  it("does not attribute a shared bot browser session to a run record bound to a topic-scoped session", () => {
    const agentId = "849c4ce4-959c-4dd1-a814-2514e6e82485";
    const taskRecord = {
      topicId: "11223344-ca22-4691-a1b1-084c61d5634e",
      topicTitle: "PAY-1",
      agentId,
      agentName: "BotLead",
      browserSession: "topic-11223344-849c4ce4",
      active: true,
      updatedAt: 1_700_000_500_000,
    };
    expect(matchBrowserRunRecord("bot-849c4ce4959c", [taskRecord])).toBeUndefined();
    expect(matchBrowserRunRecord("topic-11223344-849c4ce4", [taskRecord])).toEqual(taskRecord);
  });
});
