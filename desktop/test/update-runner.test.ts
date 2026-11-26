import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  canInstallFromFeed,
  canRebuildApp,
  clearLeftoverBundles,
  LocalBuildRunner,
  LocalInstallRunner,
  updateScriptPath,
  type BuildResult,
} from "../src/update-runner";

/** A checkout is only rebuildable when it carries the update script. */
function checkout(script?: string): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-update-"));
  if (script !== undefined) {
    fs.mkdirSync(path.join(dir, "scripts"));
    fs.writeFileSync(updateScriptPath(dir), script, { mode: 0o755 });
  }
  return dir;
}

const dirs: string[] = [];

afterEach(() => {
  for (const dir of dirs.splice(0)) fs.rmSync(dir, { recursive: true, force: true });
});

describe("LocalBuildRunner", () => {
  it("only accepts a checkout with the update script", () => {
    const full = checkout("#!/usr/bin/env bash\nexit 0\n");
    const bare = checkout();
    dirs.push(full, bare);

    expect(canRebuildApp(full)).toBe(true);
    expect(canRebuildApp(bare)).toBe(false);
    expect(canRebuildApp(null)).toBe(false);
  });

  it.skipIf(process.platform !== "darwin")("finds the tools an app started from Finder cannot see", async () => {
    // launchd gives a GUI app /usr/bin:/bin; the login shell and the script restore the tool path.
    const dir = checkout(
      ["#!/usr/bin/env bash", "command -v node || exit 7", "command -v npm || exit 8", "exit 0", ""].join("\n"),
    );
    dirs.push(dir);

    const previous = { path: process.env.PATH, shell: process.env.SHELL };
    process.env.PATH = "/usr/bin:/bin:/usr/sbin:/sbin";
    process.env.SHELL = fs.existsSync("/bin/zsh") ? "/bin/zsh" : "/bin/bash";
    try {
      const result = await new Promise<BuildResult>((resolve) => {
        new LocalBuildRunner({
          repoDir: dir,
          serverUrl: null,
          arch: "arm64",
          logPath: path.join(dir, "update-build.log"),
          onStep: () => undefined,
          onExit: resolve,
        }).start();
      });
      expect(result.code).toBe(0);
    } finally {
      process.env.PATH = previous.path;
      process.env.SHELL = previous.shell;
    }
  });

  it("keeps a phase marker that is split across reads", async () => {
    const dir = checkout(
      [
        "#!/usr/bin/env bash",
        "printf '##st'",
        "sleep 1.2",
        "printf 'ep build\\n'",
        "exit 0",
        "",
      ].join("\n"),
    );
    dirs.push(dir);

    const steps: string[] = [];
    await new Promise<BuildResult>((resolve) => {
      new LocalBuildRunner({
        repoDir: dir,
        serverUrl: null,
        arch: "arm64",
        logPath: path.join(dir, "update-build.log"),
        onStep: (step) => steps.push(step),
        onExit: resolve,
      }).start();
    });

    expect(steps).toEqual(["build"]);
  });

  it("reports every phase the script prints and keeps its trailing output", async () => {
    const dir = checkout(
      [
        "#!/usr/bin/env bash",
        "printf 'pulling\\n'",
        "printf '##step pull\\n'",
        "printf '##step build\\n'",
        "printf 'builder failed\\n'",
        "exit 3",
        "",
      ].join("\n"),
    );
    dirs.push(dir);

    const steps: string[] = [];
    const result = await new Promise<BuildResult>((resolve) => {
      new LocalBuildRunner({
        repoDir: dir,
        serverUrl: null,
        arch: "arm64",
        logPath: path.join(dir, "update-build.log"),
        onStep: (step) => steps.push(step),
        onExit: resolve,
      }).start();
    });

    expect(steps).toEqual(["pull", "build"]);
    expect(result.code).toBe(3);
    expect(result.log).toContain("builder failed");
    expect(result.log).not.toContain("##step");
  });
});

describe("LocalInstallRunner", () => {
  it("runs install-desktop.sh with feed flags and tracks phase markers", async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-install-runner-"));
    dirs.push(dir);
    const script = path.join(dir, "install-desktop.sh");
    fs.writeFileSync(
      script,
      [
        "#!/usr/bin/env bash",
        "printf 'args:%s\\n' \"$*\"",
        "printf 'markers:%s\\n' \"${PODGENTS_DESKTOP_STEP_MARKERS:-0}\"",
        "printf '##step download\\n'",
        "printf '##step install\\n'",
        "printf '##step done\\n'",
        "exit 0",
        "",
      ].join("\n"),
      { mode: 0o755 },
    );

    expect(canInstallFromFeed(script)).toBe(true);
    expect(canInstallFromFeed(path.join(dir, "missing.sh"))).toBe(false);

    const steps: string[] = [];
    const logPath = path.join(dir, "install.log");
    const result = await new Promise<BuildResult>((resolve) => {
      new LocalInstallRunner({
        scriptPath: script,
        version: "0.1.3-0",
        feedUrl: "https://example.com/feed",
        installDir: "/Applications",
        logPath,
        onStep: (step) => steps.push(step),
        onExit: resolve,
      }).start();
    });

    expect(result.code).toBe(0);
    expect(steps).toEqual(["download", "install", "done"]);
    const raw = fs.readFileSync(logPath, "utf8");
    expect(raw).toContain("--version 0.1.3-0 --feed https://example.com/feed --install-dir /Applications --step-markers");
    expect(raw).toContain("markers:1");
  });
});

describe("clearLeftoverBundles", () => {
  /** Checkout with a release directory holding an unpacked bundle next to the artifacts. */
  const packaged = (): string => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-release-"));
    dirs.push(dir);
    const release = path.join(dir, "desktop", "release");
    fs.mkdirSync(path.join(release, "mac-arm64", "PodGents.app"), { recursive: true });
    fs.mkdirSync(path.join(release, "win-unpacked"));
    fs.writeFileSync(path.join(release, "PodGents-test-mac-arm64.zip"), "zip");
    fs.writeFileSync(path.join(release, "build-info.json"), "{}");
    return dir;
  };

  it("removes the unpacked bundles and keeps the artifacts", () => {
    const dir = packaged();

    clearLeftoverBundles(dir);

    expect(fs.readdirSync(path.join(dir, "desktop", "release")).sort()).toEqual([
      "PodGents-test-mac-arm64.zip",
      "build-info.json",
    ]);
  });

  it("keeps the bundle the app is running from", () => {
    const dir = packaged();
    const exec = path.join(dir, "desktop", "release", "mac-arm64", "PodGents.app", "Contents", "MacOS", "PodGents");
    fs.mkdirSync(path.dirname(exec), { recursive: true });
    fs.writeFileSync(exec, "");

    clearLeftoverBundles(dir, exec);

    expect(fs.readdirSync(path.join(dir, "desktop", "release")).sort()).toEqual([
      "PodGents-test-mac-arm64.zip",
      "build-info.json",
      "mac-arm64",
    ]);
  });

  it("accepts a checkout without a release directory or no checkout at all", () => {
    const dir = checkout();
    dirs.push(dir);

    expect(() => clearLeftoverBundles(dir)).not.toThrow();
    expect(() => clearLeftoverBundles(null)).not.toThrow();
  });
});
