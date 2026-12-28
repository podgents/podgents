import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { LocalRuntime, type LocalRuntimeOptions } from "../src/local-runtime";

/**
 * The bundled runtime is what makes the desktop a local execution host. These tests keep the
 * boundary between "this build has no runtime" and "the runtime is installed but not enrolled",
 * and check that enrollment never touches the user's own Pi configuration.
 */

function makeRuntime(overrides: Partial<LocalRuntimeOptions> = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-local-runtime-"));
  const resources = path.join(root, "resources");
  const bin = path.join(resources, "runtime", "bin");
  fs.mkdirSync(bin, { recursive: true });
  for (const name of ["podgents", "pi"]) fs.writeFileSync(path.join(bin, name), "");
  const piDir = path.join(resources, "runtime", "pi");
  fs.mkdirSync(path.join(piDir, "dist", "bundle"), { recursive: true });
  fs.writeFileSync(path.join(piDir, "package.json"), JSON.stringify({ version: "1.5.2" }));
  fs.writeFileSync(path.join(piDir, "dist", "bundle", "cli.js"), "bundled");
  const dataDir = path.join(root, "data");

  const child = { on: vi.fn(), kill: vi.fn(() => true) };
  const enroll = vi.fn(async (_command: string, args: string[], _options: { env: NodeJS.ProcessEnv; timeout: number }) => {
    const index = args.indexOf("--data-dir");
    const target = index >= 0 ? (args[index + 1] ?? "") : "";
    fs.mkdirSync(target, { recursive: true });
    fs.writeFileSync(
      path.join(target, "registrations.json"),
      JSON.stringify({
        version: 1,
        registrations: [
          {
            workspace_id: "ws-1",
            machine_id: "machine-1",
            control_plane_url: "https://podgents.example.com",
          },
        ],
      }),
    );
  });

  const runtime = new LocalRuntime({
    resourcesPath: resources,
    execPath: "/Applications/PodGents.app/Contents/MacOS/PodGents",
    dataDir,
    version: "0.1.2",
    platform: "darwin",
    spawn: vi.fn(() => child),
    enroll,
    ...overrides,
  });
  return { runtime, root, resources, dataDir, child, enroll };
}

const input = {
  serverUrl: "https://podgents.example.com/",
  token: "token-1",
  workspaceId: "ws-1",
  userId: "user-1",
};

describe("桌面端本地运行时", () => {
  it("没有内置二进制时不冒充可用", async () => {
    const { runtime, resources } = makeRuntime();
    fs.rmSync(path.join(resources, "runtime"), { recursive: true });
    expect(runtime.status()).toEqual({ state: "unavailable" });
    await expect(runtime.enable(input)).rejects.toThrow();
  });

  it("有二进制但未接入时状态为 idle 并携带随包 Pi 版本", () => {
    const { runtime } = makeRuntime();
    expect(runtime.status()).toMatchObject({ state: "idle", version: "0.1.2", piVersion: "1.5.2" });
  });

  it("接入后记录循环地址、写入独立 Pi 配置并启动 Daemon", async () => {
    const { runtime, dataDir } = makeRuntime();
    const status = await runtime.enable(input);

    expect(status).toMatchObject({
      state: "enrolled",
      serverUrl: "https://podgents.example.com",
      machineId: "machine-1",
      workspaces: ["ws-1"],
      owners: { "ws-1": "user-1" },
    });
    const config = JSON.parse(fs.readFileSync(path.join(dataDir, "runtime", "daemon.json"), "utf8"));
    expect(config.tools.pi).toBe(
      path.join(dataDir, "..", "resources", "runtime", "bin", "pi"),
    );
    expect(config.workspace_root).toBe(path.join(dataDir, "runtime", "workspaces"));
    expect(config.bundled_skills).toBeUndefined();
  });

  it("Daemon 的环境只多出桌面端需要的变量，Pi 状态留在应用目录", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const { runtime, dataDir } = makeRuntime({
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
    });
    await runtime.enable(input);

    const env = sent[0] ?? {};
    expect(env.PODGENTS_DAEMON_DESKTOP).toBe("1");
    expect(env.PI_CODING_AGENT_DIR).toBeUndefined();
    expect(env.PODGENTS_DAEMON_CONNECT_TOKEN).toBeUndefined();
    expect(env.PODGENTS_DESKTOP_PI_SCRIPT).toContain(path.join("runtime", "pi", "dist", "bundle", "cli.js"));
    expect(env.AGENT_BROWSER_SKILLS_DIR).toContain(path.join("runtime", "agent-browser", "skill-data"));
    expect(env.AGENT_BROWSER_NAMESPACE).toBe("podgents");
    expect(env.AGENT_DESKTOP_HOME).toContain(path.join("runtime", "agent-desktop"));
    expect(env.PODGENTS_DESKTOP_CURSOR_OVERLAY).toBe("0");
    expect(env.AGENT_DESKTOP_SESSION).toBeUndefined();
    expect(env.PATH?.split(":").at(0)).toContain(path.join("runtime", "bin"));
  });

  it("在精简 GUI PATH 下合并用户 login shell PATH，保留 runtime/bin 优先级并去重", async () => {
    const previousPath = process.env.PATH;
    process.env.PATH = "/usr/bin:/bin:/usr/sbin:/sbin";
    try {
      const sent: NodeJS.ProcessEnv[] = [];
      const { runtime, resources } = makeRuntime({
        resolveUserShellPath: () => "/Users/dev/.nvm/versions/node/v24.3.0/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin",
        spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
          sent.push(options.env);
          return { on: vi.fn(), kill: vi.fn(() => true) };
        }) as never,
      });
      await runtime.enable(input);

      const parts = (sent[0]?.PATH ?? "").split(":");
      expect(parts[0]).toBe(path.join(resources, "runtime", "bin"));
      expect(parts[1]).toBe("/Users/dev/.nvm/versions/node/v24.3.0/bin");
      expect(parts[2]).toBe("/opt/homebrew/bin");
      expect(new Set(parts).size).toBe(parts.length);
    } finally {
      process.env.PATH = previousPath;
    }
  });

  it("login shell 读取失败时仍对 /opt/homebrew/bin 与 /usr/local/bin 兜底", async () => {
    const previousPath = process.env.PATH;
    process.env.PATH = "/usr/bin:/bin:/usr/sbin:/sbin";
    try {
      const sent: NodeJS.ProcessEnv[] = [];
      const { runtime, resources } = makeRuntime({
        resolveUserShellPath: () => "",
        spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
          sent.push(options.env);
          return { on: vi.fn(), kill: vi.fn(() => true) };
        }) as never,
      });
      await runtime.enable(input);

      const parts = (sent[0]?.PATH ?? "").split(":");
      expect(parts[0]).toBe(path.join(resources, "runtime", "bin"));
      expect(parts).toContain("/opt/homebrew/bin");
      expect(parts).toContain("/usr/local/bin");
      expect(parts.indexOf("/opt/homebrew/bin")).toBeLessThan(parts.indexOf("/usr/bin"));
    } finally {
      process.env.PATH = previousPath;
    }
  });

  it("桌面全局光标开关实时生效且不重启正在运行的 Daemon", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const sessionIds: Array<string | null> = [];
    const setOverlayEnabled = vi.fn();
    const kill = vi.fn(() => true);
    const { runtime, dataDir } = makeRuntime({
      desktopCursorOverlay: true,
      agentCursor: vi.fn(async () => ({ id: "run-9", setOverlayEnabled, close: vi.fn() })),
      onAgentDesktopSession: (id) => sessionIds.push(id),
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill };
      }) as never,
    });
    await runtime.enable(input);

    expect(sent[0]?.PODGENTS_DESKTOP_CURSOR_OVERLAY).toBe("1");
    expect(sessionIds).toEqual(["run-9"]);

    runtime.setDesktopCursorOverlay(false);
    expect(kill).not.toHaveBeenCalled();
    expect(setOverlayEnabled).toHaveBeenCalledWith(false);
    expect(
      fs.readFileSync(path.join(dataDir, "runtime", "agent-desktop", ".podgents-cursor-overlay"), "utf8").trim(),
    ).toBe("0");

    runtime.stop();
    expect(sessionIds).toEqual(["run-9", null]);
  });

  it("工具进程继承光标会话，停掉运行时时一并结束", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const close = vi.fn();
    const { runtime } = makeRuntime({
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
      agentCursor: vi.fn(async () => ({ id: "run-1", close })),
    });
    await runtime.enable(input);

    expect(sent[0]?.AGENT_DESKTOP_SESSION).toBe("run-1");
    runtime.stop();
    expect(close).toHaveBeenCalledTimes(1);
  });

  it("没有光标会话时工具进程不带会话变量", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const { runtime } = makeRuntime({
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
      agentCursor: vi.fn(async () => null),
    });
    await runtime.enable(input);

    expect(sent[0]?.AGENT_DESKTOP_SESSION).toBeUndefined();
  });

  it("macOS 上用包内的 Helper 当作 Pi 的 Node 运行时，Pi 进程不再多占一个 Dock 图标", async () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-dock-"));
    const execPath = path.join(root, "PodGents.app", "Contents", "MacOS", "PodGents");
    const helper = path.join(
      root,
      "PodGents.app",
      "Contents",
      "Frameworks",
      "PodGents Helper.app",
      "Contents",
      "MacOS",
      "PodGents Helper",
    );
    fs.mkdirSync(path.dirname(execPath), { recursive: true });
    fs.mkdirSync(path.dirname(helper), { recursive: true });
    fs.writeFileSync(execPath, "");
    fs.writeFileSync(helper, "");
    const sent: NodeJS.ProcessEnv[] = [];
    const { runtime } = makeRuntime({
      execPath,
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
    });

    await runtime.enable(input);

    expect(sent[0]?.PODGENTS_DESKTOP_NODE).toBe(helper);
  });

  it("其他平台直接用 Electron 自身作为 Pi 的 Node 运行时", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const execPath = "/opt/podgents/podgents";
    const { runtime } = makeRuntime({
      platform: "linux",
      execPath,
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
    });

    await runtime.enable(input);

    expect(sent[0]?.PODGENTS_DESKTOP_NODE).toBe(execPath);
  });

  it("始终使用随包固定的 Pi 版本，忽略旧版遗留的 pi-updates 目录", async () => {
    const sent: NodeJS.ProcessEnv[] = [];
    const { runtime, resources, dataDir } = makeRuntime({
      spawn: vi.fn((_command: string, _args: string[], options: { env: NodeJS.ProcessEnv }) => {
        sent.push(options.env);
        return { on: vi.fn(), kill: vi.fn(() => true) };
      }) as never,
    });
    const legacy = path.join(dataDir, "pi-updates", "1.6.0");
    fs.mkdirSync(path.join(legacy, "dist", "bundle"), { recursive: true });
    fs.writeFileSync(path.join(legacy, "package.json"), JSON.stringify({ version: "1.6.0" }));
    fs.writeFileSync(path.join(legacy, "dist", "bundle", "cli.js"), "legacy-updated");
    fs.mkdirSync(path.join(dataDir, "pi-updates"), { recursive: true });
    fs.writeFileSync(path.join(dataDir, "pi-updates", "active.json"), JSON.stringify({ version: "1.6.0" }));

    const status = await runtime.enable(input);
    expect(sent[0]?.PODGENTS_DESKTOP_PI_SCRIPT).toBe(path.join(resources, "runtime", "pi", "dist", "bundle", "cli.js"));
    expect(runtime.bundledPiVersion()).toBe("1.5.2");
    expect(status.piVersion).toBe("1.5.2");
  });

  it("断开单个空间时移除本地登记与归属记录，无剩余空间时停掉 Daemon", async () => {
    const onStatus = vi.fn();
    const exec = vi.fn(async (_command: string, args: string[]) => {
      const dir = args[args.indexOf("--data-dir") + 1]!;
      fs.writeFileSync(path.join(dir, "registrations.json"), JSON.stringify({ registrations: [] }));
      return { stdout: "", stderr: "" };
    });
    const { runtime, child } = makeRuntime({ onStatus, exec });
    await runtime.enable(input);
    expect(runtime.status().workspaces).toEqual(["ws-1"]);
    expect(runtime.status().machineIds).toEqual({ "ws-1": "machine-1" });

    const next = await runtime.disable("ws-1");
    expect(exec.mock.calls[0]?.[1].slice(0, 2)).toEqual(["daemon", "unenroll"]);
    expect(exec.mock.calls[0]?.[1].slice(-2)).toEqual(["--workspace", "ws-1"]);
    expect(next.state).toBe("idle");
    expect(next.workspaces).toBeUndefined();
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
    expect(onStatus).toHaveBeenLastCalledWith(expect.objectContaining({ state: "idle", piVersion: "1.5.2" }));
  });

  it("keeps the enrollment and owner when the bundled unenroll command fails", async () => {
    const { runtime } = makeRuntime({ exec: vi.fn().mockRejectedValue(new Error("unenroll failed")) });
    await runtime.enable(input);
    await expect(runtime.keepStandalone("ws-1")).rejects.toThrow("unenroll failed");
    expect(runtime.status().owners?.["ws-1"]).toBe("user-1");
    expect(runtime.status().workspaces).toEqual(["ws-1"]);
    expect(runtime.status().standaloneWorkspaces).toBeUndefined();
  });

  it("一次性令牌走环境变量，不进入命令行参数", async () => {
    const { runtime, enroll } = makeRuntime();
    await runtime.enable(input);
    const call = enroll.mock.calls[0];
    if (!call) throw new Error("enroll was not called");
    const [command, args, options] = call;
    expect(command).toContain(path.join("runtime", "bin", "podgents"));
    expect(args).not.toContain("token-1");
    expect(options?.env.PODGENTS_DAEMON_CONNECT_TOKEN).toBe("token-1");
  });

  it("重新接入会重启 Daemon，用新凭据继续领取任务", async () => {
    const { runtime, child, enroll } = makeRuntime();
    await runtime.enable(input);
    await runtime.enable({ ...input, token: "token-2" });
    expect(enroll).toHaveBeenCalledTimes(2);
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
  });

  it("reports the default limits before the user changes them", () => {
    const { runtime } = makeRuntime();
    expect(runtime.settings()).toEqual({ capacity: 1, runTimeoutMinutes: 0, idleTimeoutMinutes: 120 });
  });

  it("stores changed limits, restarts the Daemon and keeps the rest of the configuration", async () => {
    const { runtime, dataDir, child } = makeRuntime();
    await runtime.enable(input);

    const saved = runtime.saveSettings({ capacity: 3, runTimeoutMinutes: 60, idleTimeoutMinutes: 30 });

    expect(saved).toEqual({ capacity: 3, runTimeoutMinutes: 60, idleTimeoutMinutes: 30 });
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
    const config = JSON.parse(fs.readFileSync(path.join(dataDir, "runtime", "daemon.json"), "utf8"));
    expect(config).toMatchObject({
      capacity: 3,
      run_timeout: "1h",
      run_idle_timeout: "30m",
      workspace_root: path.join(dataDir, "runtime", "workspaces"),
    });
    expect(config.tools.pi).toBe(path.join(dataDir, "..", "resources", "runtime", "bin", "pi"));
  });

  it("restarts the Daemon after it exits so new settings apply", async () => {
    const exits: Array<() => void> = [];
    const spawn = vi.fn(() => ({
      on: (event: string, listener: () => void) => {
        if (event === "exit") exits.push(listener);
        return undefined;
      },
      kill: vi.fn(() => true),
    }));
    const { runtime } = makeRuntime({ spawn: spawn as never });

    await runtime.enable(input);
    expect(spawn).toHaveBeenCalledTimes(1);

    runtime.saveSettings({ capacity: 2 });
    exits[0]!();

    expect(spawn).toHaveBeenCalledTimes(2);
    expect(runtime.status().error).toBeUndefined();
  });

  it("waits for the previous Daemon child to exit before spawning a replacement on re-enable", async () => {
    const exits: Array<() => void> = [];
    const kills: ReturnType<typeof vi.fn>[] = [];
    const spawn = vi.fn(() => {
      const kill = vi.fn(() => true);
      kills.push(kill);
      return {
        on: (event: string, listener: () => void) => {
          if (event === "exit") exits.push(listener);
          return undefined;
        },
        kill,
      };
    });
    const { runtime } = makeRuntime({ spawn: spawn as never });

    await runtime.enable(input);
    expect(spawn).toHaveBeenCalledTimes(1);

    await runtime.enable({ ...input, token: "token-2" });
    expect(kills[0]).toHaveBeenCalledWith("SIGTERM");
    expect(spawn).toHaveBeenCalledTimes(1);

    exits[0]!();
    expect(spawn).toHaveBeenCalledTimes(2);
  });

  it("keeps the stopping child tracked on rapid disable then enable until exit fires", async () => {
    const exits: Array<() => void> = [];
    const kills: ReturnType<typeof vi.fn>[] = [];
    const spawn = vi.fn(() => {
      const kill = vi.fn(() => true);
      kills.push(kill);
      return {
        pid: 4200 + kills.length,
        on: (event: string, listener: () => void) => {
          if (event === "exit") exits.push(listener);
          return undefined;
        },
        kill,
      };
    });
    const exec = vi.fn(async (_command: string, args: string[]) => {
      const dir = args[args.indexOf("--data-dir") + 1]!;
      fs.writeFileSync(path.join(dir, "registrations.json"), JSON.stringify({ registrations: [] }));
      return { stdout: "", stderr: "" };
    });
    const { runtime } = makeRuntime({ spawn: spawn as never, exec });

    await runtime.enable(input);
    expect(spawn).toHaveBeenCalledTimes(1);

    await runtime.disable("ws-1");
    expect(kills[0]).toHaveBeenCalledWith("SIGTERM");

    // Re-enabling before the previous Daemon has exited must not race and spawn a second process.
    await runtime.enable({ ...input, token: "token-rapid" });
    expect(spawn).toHaveBeenCalledTimes(1);

    exits[0]!();
    expect(spawn).toHaveBeenCalledTimes(2);
  });

  it("ignores child error events while the spawned process has a live pid and waits for exit", async () => {
    vi.useFakeTimers();
    try {
      const exits: Array<() => void> = [];
      const errors: Array<(err: Error) => void> = [];
      const spawn = vi.fn(() => ({
        pid: 5150,
        on: (event: string, listener: (...args: never[]) => void) => {
          if (event === "exit") exits.push(listener as () => void);
          if (event === "error") errors.push(listener as (err: Error) => void);
          return undefined;
        },
        kill: vi.fn(() => true),
      }));
      const { runtime } = makeRuntime({ spawn: spawn as never });

      await runtime.enable(input);
      expect(spawn).toHaveBeenCalledTimes(1);

      // A failed kill emits "error" on a live child; the supervisor must not clear the child or spawn a duplicate.
      errors[0]!(new Error("EPERM kill failed"));
      vi.advanceTimersByTime(60_000);
      expect(spawn).toHaveBeenCalledTimes(1);
      expect(runtime.status().error).toBeUndefined();

      // Re-enable still waits for the live child to exit before spawning a replacement.
      await runtime.enable({ ...input, token: "token-after-err" });
      expect(spawn).toHaveBeenCalledTimes(1);

      exits[0]!();
      expect(spawn).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("handles async child spawn errors without crashing and schedules backoff retries with a cap", async () => {
    vi.useFakeTimers();
    try {
      const errorListeners: Array<(err: Error) => void> = [];
      const spawn = vi.fn(() => ({
        on: (event: string, listener: (err: Error) => void) => {
          if (event === "error") errorListeners.push(listener);
          return undefined;
        },
        kill: vi.fn(() => true),
      }));
      const onStatus = vi.fn();
      const { runtime } = makeRuntime({ spawn: spawn as never, onStatus });

      await runtime.enable(input);
      expect(spawn).toHaveBeenCalledTimes(1);

      const expectedDelays = [5_000, 10_000, 20_000, 40_000, 60_000, 60_000];
      for (let attempt = 0; attempt < expectedDelays.length; attempt += 1) {
        errorListeners[attempt]!(new Error(`ENOENT attempt ${attempt + 1}`));
        expect(runtime.status().error).toEqual({
          reason: "spawn_failed",
          detail: `ENOENT attempt ${attempt + 1}`,
        });
        const delay = expectedDelays[attempt]!;
        vi.advanceTimersByTime(delay - 1);
        expect(spawn).toHaveBeenCalledTimes(attempt + 1);
        vi.advanceTimersByTime(1);
        expect(spawn).toHaveBeenCalledTimes(attempt + 2);
      }

      // After exhausting the retry cap, another failure stops automatic restarts.
      errorListeners[expectedDelays.length]!(new Error("ENOENT final"));
      vi.advanceTimersByTime(10 * 60_000);
      expect(spawn).toHaveBeenCalledTimes(expectedDelays.length + 1);
      expect(onStatus).toHaveBeenCalled();

      // Explicit re-enable resets the retry budget and starts again.
      await runtime.enable({ ...input, token: "token-reset" });
      expect(spawn).toHaveBeenCalledTimes(expectedDelays.length + 2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not start the runtime when settings are saved while quitting", async () => {
    const spawn = vi.fn(() => ({ on: vi.fn(), kill: vi.fn(() => true) }));
    const { runtime } = makeRuntime({ spawn: spawn as never });
    await runtime.enable(input);

    runtime.stop();
    spawn.mockClear();
    runtime.saveSettings({ capacity: 3 });

    expect(spawn).not.toHaveBeenCalled();
  });

  it("keeps saved limits when the app prepares the runtime again", async () => {
    const { runtime, dataDir } = makeRuntime();
    await runtime.enable(input);
    runtime.saveSettings({ capacity: 4, runTimeoutMinutes: 120, idleTimeoutMinutes: 60 });

    await runtime.enable(input);

    const config = JSON.parse(fs.readFileSync(path.join(dataDir, "runtime", "daemon.json"), "utf8"));
    expect(config.capacity).toBe(4);
    expect(config.run_timeout).toBe("2h");
    expect(config.run_idle_timeout).toBe("1h");
    expect(runtime.settings()).toEqual({ capacity: 4, runTimeoutMinutes: 120, idleTimeoutMinutes: 60 });
  });

  it("clamps limits to what a computer can run", () => {
    const { runtime } = makeRuntime();
    expect(runtime.saveSettings({ capacity: 99 }).capacity).toBe(8);
    expect(runtime.saveSettings({ capacity: 0 }).capacity).toBe(1);
    expect(runtime.saveSettings({ capacity: 2.6 }).capacity).toBe(3);
  });

  it("reads hand-edited durations such as mixed units", () => {
    const { runtime, dataDir } = makeRuntime();
    fs.mkdirSync(path.join(dataDir, "runtime"), { recursive: true });
    fs.writeFileSync(
      path.join(dataDir, "runtime", "daemon.json"),
      JSON.stringify({ capacity: 2, run_timeout: "1h30m", run_idle_timeout: "0s" }),
    );
    expect(runtime.settings()).toEqual({ capacity: 2, runTimeoutMinutes: 90, idleTimeoutMinutes: 0 });
  });

  it("换账号登录时状态提示需要重新接入", async () => {
    const { runtime } = makeRuntime();
    await runtime.enable(input);
    expect(runtime.status().owners?.["ws-1"]).toBe("user-1");
    expect(runtime.status().owners?.["ws-1"]).not.toBe("user-2");
  });

  it("退出应用时停掉 Daemon，不留下继续领取任务的进程", async () => {
    const { runtime, child } = makeRuntime();
    await runtime.enable(input);
    runtime.stop();
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
  });

  it("reports the daemon that already owns this computer", async () => {
    const exits: Array<() => void> = [];
    let feed: ((chunk: string) => void) | undefined;
    const { runtime } = makeRuntime({
      spawn: vi.fn(() => ({
        on: (event: string, listener: () => void) => {
          if (event === "exit") exits.push(listener);
          return undefined;
        },
        stdout: {
          on: (_event: "data", listener: (chunk: Buffer | string) => void) => {
            feed = (chunk: string) => listener(chunk);
            return undefined;
          },
        },
        stderr: { on: () => undefined },
        kill: vi.fn(() => true),
      })) as never,
    });

    await runtime.enable(input);
    expect(runtime.status().error).toBeUndefined();

    feed?.(
      [
        "{",
        '  "error": "already_running",',
        '  "holder": {',
        '    "pid": 42234,',
        '    "version": "0.1.57",',
        '    "data_dir": "/Users/someone/.local/share/podgents",',
        '    "started_at": "2026-11-18T05:43:34.431611Z"',
        "  }",
        "}",
        "",
      ].join("\n"),
    );
    for (const exit of exits) exit();

    expect(runtime.status().error).toEqual({
      reason: "already_running",
      holder: { pid: 42234, version: "0.1.57", dataDir: "/Users/someone/.local/share/podgents" },
    });
  });

  it("persists keepStandalone per workspace and clears it when switching to desktop runtime", async () => {
    const updates: Array<{ state: string; standaloneWorkspaces?: string[] }> = [];
    const { runtime } = makeRuntime({
      onStatus: (next) => updates.push({ state: next.state, standaloneWorkspaces: next.standaloneWorkspaces }),
    });

    const kept = await runtime.keepStandalone("ws-1");
    expect(kept.state).toBe("idle");
    expect(kept.standaloneWorkspaces).toEqual(["ws-1"]);
    expect(runtime.status().standaloneWorkspaces).toEqual(["ws-1"]);

    // Switching to desktop runtime clears the standalone preference for that workspace.
    const enabled = await runtime.enable(input);
    expect(enabled.state).toBe("enrolled");
    expect(enabled.standaloneWorkspaces).toBeUndefined();
    expect(updates.at(-1)?.standaloneWorkspaces).toBeUndefined();
  });

  it("unenrolls and stops a standalone daemon when it only serves the switched workspace", async () => {
    const standaloneDir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-standalone-only-"));
    fs.writeFileSync(
      path.join(standaloneDir, "registrations.json"),
      JSON.stringify({ registrations: [{ workspace_id: "ws-1", machine_id: "m-1", control_plane_url: "https://podgents.example.com" }] }),
    );
    const calls: string[][] = [];
    const killProcess = vi.fn();
    const { runtime } = makeRuntime({
      defaultStandaloneDataDirs: () => [],
      killProcess,
      exec: vi.fn(async (_cmd: string, args: string[]) => {
        calls.push(args);
        if (args[1] === "status") {
          return {
            stdout: JSON.stringify({
              host_lock: { instances: [{ pid: 98765, version: "0.2.0", data_dir: standaloneDir }] },
            }),
            stderr: "",
          };
        }
        if (args[1] === "service" && args[2] === "status") {
          return { stdout: JSON.stringify({ installed: true, active: true, scope: "system" }), stderr: "" };
        }
        return { stdout: "{}", stderr: "" };
      }),
    });

    const result = await runtime.stopStandaloneDaemon("ws-1");
    expect(result).toEqual({ outcome: "stopped" });
    expect(calls).toContainEqual(["daemon", "unenroll", "--data-dir", standaloneDir, "--workspace", "ws-1"]);
    expect(calls).toContainEqual(["daemon", "service", "uninstall", "--data-dir", standaloneDir]);
    expect(killProcess).toHaveBeenCalledWith(98765, "SIGTERM");
  });

  it("keeps the standalone daemon running when other workspaces are still registered on it", async () => {
    const standaloneDir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-standalone-multi-"));
    fs.writeFileSync(
      path.join(standaloneDir, "registrations.json"),
      JSON.stringify({
        registrations: [
          { workspace_id: "ws-1", machine_id: "m-1", control_plane_url: "https://podgents.example.com" },
          { workspace_id: "ws-2", machine_id: "m-2", control_plane_url: "https://podgents.example.com" },
        ],
      }),
    );
    const calls: string[][] = [];
    const killProcess = vi.fn();
    const { runtime } = makeRuntime({
      defaultStandaloneDataDirs: () => [],
      killProcess,
      exec: vi.fn(async (_cmd: string, args: string[]) => {
        calls.push(args);
        if (args[1] === "status") {
          return {
            stdout: JSON.stringify({
              host_lock: { instances: [{ pid: 88888, version: "0.2.0", data_dir: standaloneDir }] },
            }),
            stderr: "",
          };
        }
        return { stdout: "{}", stderr: "" };
      }),
    });

    const result = await runtime.stopStandaloneDaemon("ws-1");
    expect(result).toEqual({ outcome: "kept_for_other_workspaces", otherWorkspaces: 1 });
    expect(calls).toContainEqual(["daemon", "unenroll", "--data-dir", standaloneDir, "--workspace", "ws-1"]);
    expect(calls.some((args) => args[1] === "service" && args[2] === "uninstall")).toBe(false);
    expect(killProcess).not.toHaveBeenCalled();
  });

  it("still stops a standalone daemon that already pruned the revoked workspace during switch", async () => {
    const standaloneDir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-standalone-pruned-"));
    fs.writeFileSync(path.join(standaloneDir, "registrations.json"), JSON.stringify({ registrations: [] }));
    const killProcess = vi.fn();
    const { runtime } = makeRuntime({
      defaultStandaloneDataDirs: () => [],
      killProcess,
      exec: vi.fn(async (_cmd: string, args: string[]) => {
        if (args[1] === "status" && args[3] === standaloneDir) {
          return {
            stdout: JSON.stringify({
              registrations: [],
              recent_registrations: [
                { workspace_id: "ws-1", kind: "registration.revoked", at: new Date().toISOString() },
              ],
            }),
            stderr: "",
          };
        }
        if (args[1] === "status") {
          return {
            stdout: JSON.stringify({
              host_lock: { instances: [{ pid: 77777, version: "0.2.0", data_dir: standaloneDir }] },
            }),
            stderr: "",
          };
        }
        if (args[1] === "service" && args[2] === "status") {
          return { stdout: JSON.stringify({ installed: false, active: false }), stderr: "" };
        }
        return { stdout: "{}", stderr: "" };
      }),
    });

    const result = await runtime.stopStandaloneDaemon("ws-1");
    expect(result).toEqual({ outcome: "stopped" });
    expect(killProcess).toHaveBeenCalledWith(77777, "SIGTERM");
  });

  it("ignores a standalone daemon registered only to a different workspace", async () => {
    const standaloneDir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-standalone-other-"));
    fs.writeFileSync(
      path.join(standaloneDir, "registrations.json"),
      JSON.stringify({ registrations: [{ workspace_id: "ws-other", machine_id: "m-9", control_plane_url: "https://podgents.example.com" }] }),
    );
    const killProcess = vi.fn();
    const { runtime } = makeRuntime({
      defaultStandaloneDataDirs: () => [],
      killProcess,
      exec: vi.fn(async (_cmd: string, args: string[]) => {
        if (args[1] === "status" && args[3] === standaloneDir) {
          return { stdout: JSON.stringify({ registrations: [{ workspace_id: "ws-other" }], recent_registrations: [] }), stderr: "" };
        }
        if (args[1] === "status") {
          return {
            stdout: JSON.stringify({
              host_lock: { instances: [{ pid: 66666, version: "0.2.0", data_dir: standaloneDir }] },
            }),
            stderr: "",
          };
        }
        return { stdout: "{}", stderr: "" };
      }),
    });

    const result = await runtime.stopStandaloneDaemon("ws-1");
    expect(result).toEqual({ outcome: "not_found" });
    expect(killProcess).not.toHaveBeenCalled();
  });

  it("reports manual_required when uninstalling a system service fails", async () => {
    const standaloneDir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-standalone-perm-"));
    fs.writeFileSync(
      path.join(standaloneDir, "registrations.json"),
      JSON.stringify({ registrations: [{ workspace_id: "ws-1", machine_id: "m-1", control_plane_url: "https://podgents.example.com" }] }),
    );
    const { runtime } = makeRuntime({
      platform: "linux",
      defaultStandaloneDataDirs: () => [],
      exec: vi.fn(async (_cmd: string, args: string[]) => {
        if (args[1] === "status") {
          return {
            stdout: JSON.stringify({
              host_lock: { instances: [{ pid: 55555, version: "0.2.0", data_dir: standaloneDir }] },
            }),
            stderr: "",
          };
        }
        if (args[1] === "service" && args[2] === "status") {
          return { stdout: JSON.stringify({ installed: true, active: true, scope: "system" }), stderr: "" };
        }
        if (args[1] === "service" && args[2] === "uninstall") {
          throw new Error("permission denied");
        }
        return { stdout: "{}", stderr: "" };
      }),
    });

    const result = await runtime.stopStandaloneDaemon("ws-1");
    expect(result).toMatchObject({
      outcome: "manual_required",
      command: "sudo podgents daemon service uninstall",
    });
  });

  it("temporarily enables themed cursor overlay during foreground takeover and restores user preference", async () => {
    const setOverlayEnabled = vi.fn();
    const { runtime, dataDir } = makeRuntime({
      desktopCursorOverlay: false,
      agentCursor: async () => ({
        id: "sess-fg",
        setOverlayEnabled,
        close: vi.fn(),
      }),
    });

    // Trigger agentCursor initialization via start with a registration present.
    const runtimeDir = path.join(dataDir, "runtime");
    fs.mkdirSync(runtimeDir, { recursive: true });
    fs.writeFileSync(
      path.join(runtimeDir, "registrations.json"),
      JSON.stringify({ registrations: [{ workspace_id: "ws-1", machine_id: "m-1", control_plane_url: "https://podgents.example.com" }] }),
    );
    runtime.start();
    await vi.waitFor(() => expect(runtime.agentDesktopSessionId()).toBe("sess-fg"));

    const fgStyle = { accent: "#24D1A0", fill: "#0B191C", rim: "#74FBD8", size: 0.9, label: "OpsBot" };
    runtime.setForegroundCursorOverride(fgStyle);
    expect(setOverlayEnabled).toHaveBeenLastCalledWith(true, fgStyle);

    // Persisted preference file stays disabled ("0").
    const flagPath = path.join(runtimeDir, "agent-desktop", ".podgents-cursor-overlay");
    expect(fs.readFileSync(flagPath, "utf8").trim()).toBe("0");

    // Releasing foreground disables the overlay again when user setting is off.
    runtime.setForegroundCursorOverride(null);
    expect(setOverlayEnabled).toHaveBeenLastCalledWith(false);

    // When user enabled the global cursor overlay, releasing foreground restores the plain overlay.
    runtime.setDesktopCursorOverlay(true);
    runtime.setForegroundCursorOverride(fgStyle);
    runtime.setForegroundCursorOverride(null);
    expect(setOverlayEnabled).toHaveBeenLastCalledWith(true);
    runtime.stop();
  });
});
