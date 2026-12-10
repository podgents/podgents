import { describe, expect, it, vi } from "vitest";

import {
  foregroundCursorStyleForAgent,
  startAgentCursorSession,
  supportsAgentCursor,
  supportsAgentDesktopSession,
  type AgentCursorRunner,
} from "../src/agent-cursor";

const envelope = (data: Record<string, unknown>) => JSON.stringify({ version: "2.6", ok: true, data });

function fakeRunner(...outputs: string[]): AgentCursorRunner & { calls: { args: string[]; env: NodeJS.ProcessEnv }[] } {
  const calls: { args: string[]; env: NodeJS.ProcessEnv }[] = [];
  const run = vi.fn(async (_binary: string, args: string[], env: NodeJS.ProcessEnv) => {
    calls.push({ args, env });
    const next = outputs[calls.length - 1];
    if (next === undefined) throw new Error("unexpected call");
    return next;
  });
  return Object.assign(run, { calls }) as never;
}

describe("桌面端 Agent 会话与光标", () => {
  it("区分系统级光标叠层平台与三端会话支持", () => {
    expect(supportsAgentCursor("darwin")).toBe(true);
    expect(supportsAgentCursor("win32")).toBe(true);
    expect(supportsAgentCursor("linux")).toBe(false);

    expect(supportsAgentDesktopSession("darwin")).toBe(true);
    expect(supportsAgentDesktopSession("win32")).toBe(true);
    expect(supportsAgentDesktopSession("linux")).toBe(true);
    expect(supportsAgentDesktopSession("freebsd")).toBe(false);
  });

  it("启动带 trace 的会话并在后台清理历史已结束会话", async () => {
    const run = fakeRunner(envelope({ session_id: "run-1" }), envelope({}));
    const session = await startAgentCursorSession({
      binary: "/app/runtime/bin/agent-desktop",
      home: "/app/runtime/agent-desktop",
      platform: "darwin",
      run,
    });

    expect(session?.id).toBe("run-1");
    await vi.waitFor(() => expect(run.calls).toHaveLength(2));
    expect(run.calls.map((call) => call.args)).toEqual([
      ["session", "start"],
      ["session", "gc", "--ended"],
    ]);
    expect(run.calls[0]?.env.AGENT_DESKTOP_HOME).toBe("/app/runtime/agent-desktop");
  });

  it("Linux 同样启动带 trace 的会话以驱动运行视窗", async () => {
    const run = fakeRunner(envelope({ session_id: "run-linux" }), envelope({}));
    const session = await startAgentCursorSession({
      binary: "/app/runtime/bin/agent-desktop",
      home: "/tmp/home-linux",
      platform: "linux",
      run,
    });

    expect(session?.id).toBe("run-linux");
    expect(run.calls[0]?.args).toEqual(["session", "start"]);
  });

  it("结束会话时让 CLI 收掉会话与叠层，不阻塞退出", async () => {
    const run = fakeRunner(envelope({ session_id: "run-1" }), envelope({}), envelope({}));
    const session = await startAgentCursorSession({
      binary: "agent-desktop",
      home: "/tmp/home",
      platform: "darwin",
      run,
    });
    session?.close();

    await vi.waitFor(() => expect(run.calls).toHaveLength(3));
    expect(run.calls[2]?.args).toEqual(["session", "end", "run-1"]);
  });

  it("CLI 拒绝或没有会话 id 时不留半开状态", async () => {
    const failing = fakeRunner();
    await expect(
      startAgentCursorSession({
        binary: "agent-desktop",
        home: "/tmp/home",
        platform: "darwin",
        run: failing,
      }),
    ).resolves.toBeNull();

    const empty = fakeRunner(JSON.stringify({ ok: false, error: { code: "INVALID_ARGS" } }));
    await expect(
      startAgentCursorSession({ binary: "agent-desktop", home: "/tmp/home", platform: "darwin", run: empty }),
    ).resolves.toBeNull();

    const noId = fakeRunner(envelope({ session_id: " " }));
    await expect(
      startAgentCursorSession({ binary: "agent-desktop", home: "/tmp/home", platform: "darwin", run: noId }),
    ).resolves.toBeNull();
  });

  it("支持动态开关系统级桌面光标叠层，Linux 上保持静默", async () => {
    const macRun = fakeRunner(envelope({ session_id: "run-mac" }), envelope({}), envelope({}), envelope({}));
    const macSession = await startAgentCursorSession({
      binary: "agent-desktop",
      home: "/tmp/home-mac",
      platform: "darwin",
      run: macRun,
    });
    macSession?.setOverlayEnabled?.(true);
    macSession?.setOverlayEnabled?.(false);

    await vi.waitFor(() => expect(macRun.calls).toHaveLength(4));
    expect(macRun.calls[2]?.args).toEqual(["cursor-overlay", "enable", "--session", "run-mac", "--size", "0.5"]);
    expect(macRun.calls[3]?.args).toEqual(["cursor-overlay", "disable", "--session", "run-mac"]);

    const linuxRun = fakeRunner(envelope({ session_id: "run-lin" }), envelope({}));
    const linuxSession = await startAgentCursorSession({
      binary: "agent-desktop",
      home: "/tmp/home-lin",
      platform: "linux",
      run: linuxRun,
    });
    linuxSession?.setOverlayEnabled?.(true);
    await vi.waitFor(() => expect(linuxRun.calls).toHaveLength(2));
  });

  it("非桌面平台不启动进程", async () => {
    const run = fakeRunner();
    await expect(
      startAgentCursorSession({ binary: "agent-desktop", home: "/tmp/home", platform: "freebsd", run }),
    ).resolves.toBeNull();
    expect(run.calls).toHaveLength(0);
  });

  it("前台接管光标支持极光配色与 Agent 名称标签并过滤危险前缀", async () => {
    const run = fakeRunner(envelope({ session_id: "run-fg" }), envelope({}), envelope({}), envelope({}));
    const session = await startAgentCursorSession({
      binary: "agent-desktop",
      home: "/tmp/home",
      platform: "darwin",
      run,
    });
    session?.setOverlayEnabled?.(true, foregroundCursorStyleForAgent("  --Gemini NeonX\nExtra  "));
    session?.setOverlayEnabled?.(false);

    await vi.waitFor(() => expect(run.calls).toHaveLength(4));
    expect(run.calls[2]?.args).toEqual([
      "cursor-overlay",
      "enable",
      "--session",
      "run-fg",
      "--size",
      "0.9",
      "--accent",
      "#24D1A0",
      "--fill",
      "#0B191C",
      "--rim",
      "#74FBD8",
      "--label",
      "Gemini NeonX Extra",
    ]);
    expect(run.calls[3]?.args).toEqual(["cursor-overlay", "disable", "--session", "run-fg"]);
  });
});
