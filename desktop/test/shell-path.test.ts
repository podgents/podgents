import { afterEach, describe, expect, it, vi } from "vitest";

import {
  getCachedUserShellPath,
  mergeEnvPath,
  parseShellPathOutput,
  PATH_PROBE_BEGIN,
  PATH_PROBE_END,
  readUserShellPath,
  resetUserShellPathCache,
  resolveLoginShell,
  shellPathProbeCommand,
  warmUserShellPath,
} from "../src/shell-path";

afterEach(() => {
  resetUserShellPathCache();
});

describe("shell-path", () => {
  it("resolves login shell from $SHELL with platform defaults", () => {
    expect(
      resolveLoginShell({
        platform: "darwin",
        env: { SHELL: "/opt/homebrew/bin/zsh" },
        existsSync: (target) => target === "/opt/homebrew/bin/zsh",
      }),
    ).toBe("/opt/homebrew/bin/zsh");

    expect(
      resolveLoginShell({
        platform: "darwin",
        env: { SHELL: "/missing/shell" },
        existsSync: (target) => target === "/bin/zsh",
      }),
    ).toBe("/bin/zsh");

    expect(
      resolveLoginShell({
        platform: "linux",
        env: {},
        existsSync: (target) => target === "/bin/bash",
      }),
    ).toBe("/bin/bash");
  });

  it("extracts PATH between sentinel markers and ignores rc banners and noise", () => {
    const noisy = [
      "\x1b[33mLast login: Mon Dec 14 14:30:00\x1b[0m",
      `motd without newline${PATH_PROBE_BEGIN}/Users/me/.nvm/versions/node/v24.3.0/bin:/opt/homebrew/bin/:/Users/me/Library/Application Support/PodGents/runtime/bin:/opt/homebrew/bin:relative/path${PATH_PROBE_END}trailing banner`,
    ].join("\n");

    expect(parseShellPathOutput(noisy)).toEqual([
      "/Users/me/.nvm/versions/node/v24.3.0/bin",
      "/opt/homebrew/bin",
      "/Users/me/Library/Application Support/PodGents/runtime/bin",
    ]);
    expect(parseShellPathOutput("unmarked stdout\n/opt/homebrew/bin:/usr/bin\n")).toEqual([]);
  });

  it("builds a fish-compatible probe command for fish shells", () => {
    expect(shellPathProbeCommand("/opt/homebrew/bin/fish")).toContain("string join : $PATH");
    expect(shellPathProbeCommand("/bin/zsh")).toContain('"$PATH"');
  });

  it("falls back from failing -ilc to -lc and survives broken or timed-out shells", () => {
    const calls: string[][] = [];
    const pathFromFallback = readUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShell: (_shell, args) => {
        calls.push(args);
        if (args[0] === "-ilc") {
          return { stdout: "interactive rc error without markers", status: 1, error: new Error("timed out") };
        }
        return {
          stdout: `${PATH_PROBE_BEGIN}/opt/homebrew/bin:/usr/local/bin:/usr/bin${PATH_PROBE_END}`,
          status: 0,
        };
      },
    });
    expect(calls.map((args) => args[0])).toEqual(["-ilc", "-lc"]);
    expect(pathFromFallback).toBe("/opt/homebrew/bin:/usr/local/bin:/usr/bin");

    const failed = readUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShell: () => ({ stdout: "error banner", status: 127, error: new Error("timeout") }),
    });
    expect(failed).toBe("");
  });

  it("caches login shell probes once per process and skips probing on Windows", () => {
    const runShell = vi.fn(() => ({
      stdout: `${PATH_PROBE_BEGIN}/opt/homebrew/bin:/usr/bin${PATH_PROBE_END}`,
      status: 0,
    }));

    expect(getCachedUserShellPath({ platform: "win32", runShell })).toBe("");
    expect(runShell).not.toHaveBeenCalled();

    const first = getCachedUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShell,
    });
    const second = getCachedUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShell,
    });
    expect(first).toBe("/opt/homebrew/bin:/usr/bin");
    expect(second).toBe(first);
    expect(runShell).toHaveBeenCalledTimes(1);
  });

  it("merges macOS GUI PATH with runtime/bin priority, shell PATH, Homebrew fallback, and dedup", () => {
    const merged = mergeEnvPath({
      platform: "darwin",
      prependDirs: ["/Applications/PodGents.app/Contents/Resources/runtime/bin"],
      processPath: "/Applications/PodGents.app/Contents/Resources/runtime/bin:/usr/bin:/bin:/usr/sbin:/sbin",
      shellPath: "/Users/me/.nvm/versions/node/v24.3.0/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
      homeDir: "/Users/me",
    });

    expect(merged.split(":")).toEqual([
      "/Applications/PodGents.app/Contents/Resources/runtime/bin",
      "/Users/me/.nvm/versions/node/v24.3.0/bin",
      "/opt/homebrew/bin",
      "/usr/local/bin",
      "/usr/bin",
      "/bin",
      "/opt/homebrew/sbin",
      "/usr/local/sbin",
      "/usr/sbin",
      "/sbin",
    ]);
  });

  it("falls back to Homebrew and /usr/local/bin ahead of /usr/bin when login shell PATH is empty", () => {
    const merged = mergeEnvPath({
      platform: "darwin",
      prependDirs: ["/app/runtime/bin"],
      processPath: "/usr/bin:/bin:/usr/sbin:/sbin",
      shellPath: "",
      homeDir: "/Users/me",
    });
    const parts = merged.split(":");
    expect(parts[0]).toBe("/app/runtime/bin");
    expect(parts.indexOf("/opt/homebrew/bin")).toBeGreaterThan(0);
    expect(parts.indexOf("/opt/homebrew/bin")).toBeLessThan(parts.indexOf("/usr/bin"));
    expect(parts.indexOf("/usr/local/bin")).toBeLessThan(parts.indexOf("/usr/bin"));
  });

  it("preserves existing order without hoisting relative entries and stays idempotent across merges", () => {
    const withDot = mergeEnvPath({
      platform: "darwin",
      prependDirs: ["/app/runtime/bin"],
      processPath: "/usr/bin:/bin:.",
      shellPath: "/opt/homebrew/bin:/usr/bin:/bin",
      homeDir: "/Users/me",
    }).split(":");
    expect(withDot.indexOf(".")).toBeGreaterThan(withDot.indexOf("/usr/bin"));
    expect(withDot.indexOf(".")).toBeGreaterThan(withDot.indexOf("/bin"));

    const first = mergeEnvPath({
      platform: "darwin",
      prependDirs: ["/app/runtime/bin"],
      processPath: "/usr/bin:/bin:/usr/sbin:/sbin",
      shellPath: "/Users/me/.nvm/bin:/opt/homebrew/bin:/usr/bin:/bin",
      homeDir: "/Users/me",
    });
    const second = mergeEnvPath({
      platform: "darwin",
      prependDirs: [],
      processPath: first,
      shellPath: "/Users/me/.nvm/bin:/opt/homebrew/bin:/usr/bin:/bin",
      homeDir: "/Users/me",
    });
    expect(second).toBe(first);
    const secondParts = second.split(":");
    expect(secondParts.indexOf("/opt/homebrew/sbin")).toBeGreaterThan(secondParts.indexOf("/usr/bin"));
  });

  it("coalesces concurrent async warmUserShellPath calls onto one probe", async () => {
    let release!: (value: { stdout: string; status: number }) => void;
    const runShellAsync = vi.fn(
      () =>
        new Promise<{ stdout: string; status: number }>((resolve) => {
          release = resolve;
        }),
    );

    const first = warmUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShellAsync,
    });
    const second = warmUserShellPath({
      platform: "darwin",
      env: { SHELL: "/bin/zsh" },
      existsSync: () => true,
      runShellAsync,
    });
    release({
      stdout: `${PATH_PROBE_BEGIN}/opt/homebrew/bin:/usr/bin${PATH_PROBE_END}`,
      status: 0,
    });

    expect(await Promise.all([first, second])).toEqual([
      "/opt/homebrew/bin:/usr/bin",
      "/opt/homebrew/bin:/usr/bin",
    ]);
    expect(runShellAsync).toHaveBeenCalledTimes(1);
    expect(getCachedUserShellPath({ platform: "darwin" })).toBe("/opt/homebrew/bin:/usr/bin");
  });

  it("preserves Linux fallbacks without macOS Homebrew paths and handles Windows case-insensitive dedup", () => {
    const linuxParts = mergeEnvPath({
      platform: "linux",
      prependDirs: ["/opt/podgents/runtime/bin"],
      processPath: "/custom/bin:/usr/bin:/bin",
      shellPath: "/home/dev/.nvm/bin:/usr/bin",
      homeDir: "/home/dev",
    }).split(":");
    expect(linuxParts.slice(0, 5)).toEqual([
      "/opt/podgents/runtime/bin",
      "/custom/bin",
      "/usr/bin",
      "/bin",
      "/home/dev/.nvm/bin",
    ]);
    expect(linuxParts).toContain("/home/dev/.local/bin");
    expect(linuxParts).toContain("/usr/local/bin");
    expect(linuxParts).not.toContain("/opt/homebrew/bin");

    const winMerged = mergeEnvPath({
      platform: "win32",
      prependDirs: ["C:\\PodGents\\runtime\\bin"],
      processPath: "C:\\Tools\\;C:\\Windows\\System32;c:\\tools;C:\\PodGents\\runtime\\bin\\",
      shellPath: "/opt/homebrew/bin",
    });
    expect(winMerged).toBe("C:\\PodGents\\runtime\\bin;C:\\Tools;C:\\Windows\\System32");
  });
});
