import { describe, expect, it, vi } from "vitest";

import { startAgentCursorSession, supportsAgentCursor, type AgentCursorRunner } from "../src/agent-cursor";

/**
 * The session is the only state an Agent cursor needs from the shell. These tests keep it started
 * when the bundled CLI answers, quiet when it refuses, and ended when the app quits.
 */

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

describe("桌面端 Agent 光标", () => {
  it("只在随包有 overlay 的平台上启用", () => {
    expect(supportsAgentCursor("darwin")).toBe(true);
    expect(supportsAgentCursor("win32")).toBe(true);
    expect(supportsAgentCursor("linux")).toBe(false);
  });

  it("启动会话时只登记，不绘制任何东西，并共用应用内的状态目录", async () => {
    const run = fakeRunner(envelope({ session_id: "run-1" }));
    const session = await startAgentCursorSession({
      binary: "/app/runtime/bin/agent-desktop",
      home: "/app/runtime/agent-desktop",
      platform: "darwin",
      run,
    });

    expect(session?.id).toBe("run-1");
    expect(run.calls.map((call) => call.args)).toEqual([["session", "start", "--no-trace"]]);
    expect(run.calls[0]?.env.AGENT_DESKTOP_HOME).toBe("/app/runtime/agent-desktop");
  });

  it("结束会话时让 CLI 收掉光标，不等待结果", async () => {
    const run = fakeRunner(envelope({ session_id: "run-1" }), envelope({}));
    const session = await startAgentCursorSession({
      binary: "agent-desktop",
      home: "/tmp/home",
      platform: "darwin",
      run,
    });
    session?.close();

    await vi.waitFor(() => expect(run.calls).toHaveLength(2));
    expect(run.calls[1]?.args).toEqual(["session", "end", "run-1"]);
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

  it("不支持的平台不启动进程", async () => {
    const run = fakeRunner();
    await expect(
      startAgentCursorSession({ binary: "agent-desktop", home: "/tmp/home", platform: "linux", run }),
    ).resolves.toBeNull();
    expect(run.calls).toHaveLength(0);
  });
});
