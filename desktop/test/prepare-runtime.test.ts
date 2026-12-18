import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { beforeAll, describe, expect, it, vi } from "vitest";

// eslint-disable-next-line @typescript-eslint/no-require-imports
const builderConfig = require("../electron-builder.config.cjs") as {
  compression?: string;
  electronLanguages?: string[];
  files?: string[];
  mac?: { compression?: string };
  dmg?: { format?: string };
};

interface PrepareRuntimeModule {
  isStrippablePackageDir: (dirPath: string) => boolean;
  isStrippablePackageFile: (filePath: string) => boolean;
  isIrrelevantPlatformEntry: (entryPath: string, targetPlatform?: string, targetArch?: string) => boolean;
  stagePiLauncher: (opts: {
    platform: string;
    goos: string;
    goarch: string;
    outputPath: string;
    launcherDir?: string;
  }) => void;
  stagePiRuntime: (
    modulesDir: string,
    piTargetDir: string,
    opts?: { platform?: string; arch?: string },
  ) => void;
}

let isStrippablePackageDir: PrepareRuntimeModule["isStrippablePackageDir"];
let isStrippablePackageFile: PrepareRuntimeModule["isStrippablePackageFile"];
let isIrrelevantPlatformEntry: PrepareRuntimeModule["isIrrelevantPlatformEntry"];
let stagePiLauncher: PrepareRuntimeModule["stagePiLauncher"];
let stagePiRuntime: PrepareRuntimeModule["stagePiRuntime"];

beforeAll(async () => {
  const modPath = "../scripts/prepare-runtime.mjs";
  const mod = (await import(modPath)) as PrepareRuntimeModule;
  isStrippablePackageDir = mod.isStrippablePackageDir;
  isStrippablePackageFile = mod.isStrippablePackageFile;
  isIrrelevantPlatformEntry = mod.isIrrelevantPlatformEntry;
  stagePiLauncher = mod.stagePiLauncher;
  stagePiRuntime = mod.stagePiRuntime;
});

function writeFixture(root: string, relativePath: string, content = "ok"): void {
  const full = path.join(root, relativePath);
  fs.mkdirSync(path.dirname(full), { recursive: true });
  fs.writeFileSync(full, content);
}

describe("prepare-runtime packaging helpers", () => {
  it("identifies non-runtime package files, directories, and foreign-platform entries while preserving runtime artifacts and licenses", () => {
    expect(isStrippablePackageFile("/pkg/dist/index.js.map")).toBe(true);
    expect(isStrippablePackageFile("/pkg/dist/index.d.ts.map")).toBe(true);
    expect(isStrippablePackageFile("/pkg/dist/index.d.ts")).toBe(true);
    expect(isStrippablePackageFile("/pkg/dist/index.d.mts")).toBe(true);
    expect(isStrippablePackageFile("/pkg/dist/index.d.cts")).toBe(true);
    expect(isStrippablePackageFile("/pkg/README.md")).toBe(true);
    expect(isStrippablePackageFile("/pkg/CHANGELOG.md")).toBe(true);
    expect(isStrippablePackageFile("/pkg/dist/foo.test.js")).toBe(true);
    expect(isStrippablePackageDir("/pkg/tests")).toBe(true);
    expect(isStrippablePackageDir("/pkg/docs")).toBe(true);
    expect(isStrippablePackageDir("/pkg/examples")).toBe(true);
    expect(isIrrelevantPlatformEntry("/pkg/prebuilds/win32-x64/native.node", "darwin", "arm64")).toBe(true);
    expect(isIrrelevantPlatformEntry("/pkg/prebuilds/darwin-arm64/native.node", "DARWIN", "ARM64")).toBe(false);

    expect(isStrippablePackageFile("/pkg/dist/index.js")).toBe(false);
    expect(isStrippablePackageFile("/pkg/quickjs.wasm")).toBe(false);
    expect(isStrippablePackageFile("/pkg/extensions/url/url.so")).toBe(false);
    expect(isStrippablePackageFile("/pkg/LICENSE")).toBe(false);
    expect(isStrippablePackageFile("/pkg/LICENSE.md")).toBe(false);
    expect(isStrippablePackageFile("/pkg/NOTICE")).toBe(false);
    expect(isStrippablePackageFile("/pkg/package.json")).toBe(false);
    expect(isStrippablePackageDir("/pkg/dist")).toBe(false);
  });

  it("stages Pi bundle, runtime assets, and external WASM packages without unbundled or dev files", () => {
    const temp = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-prepare-runtime-"));
    try {
      // Host build paths under a different platform segment (e.g. CI runner on linux-x64) must not skip staging.
      const modulesDir = path.join(temp, "runner", "linux-x64", "node_modules");
      const targetDir = path.join(temp, "runtime", "pi");

      // Bundled entry and workers that must be preserved verbatim.
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/package.json", '{"version":"1.8.0"}');
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/bundle/cli.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/bundle/chunks/codemode-worker.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/bundle/chunks/image-resize-worker.js");

      // Theme JSONs and export-html templates read from disk at runtime.
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/modes/interactive/theme/dark.json", "{}");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/modes/interactive/theme/light.json", "{}");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/template.html");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/template.css");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/template.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/vendor/marked.min.js");

      // Unbundled duplicates and non-runtime files that must be omitted.
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/cli.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/cli.js.map");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/modes/interactive/theme/theme.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/modes/interactive/theme/theme.js.map");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/modes/interactive/assets/clankolas.png");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/index.js");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/export-html/index.js.map");
      writeFixture(modulesDir, "@earendil-works/pi-coding-agent/dist/core/agent-session.js");

      // External packages loaded from disk by Pi (photon-node + quickjs-wasi).
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/package.json", "{}");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/LICENSE.md");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/README.md");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/photon_rs.d.ts");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/photon_rs.js");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/photon_rs_bg.js");
      writeFixture(modulesDir, "@silvia-odwyer/photon-node/photon_rs_bg.wasm");

      writeFixture(modulesDir, "quickjs-wasi/package.json", "{}");
      writeFixture(modulesDir, "quickjs-wasi/LICENSE");
      writeFixture(modulesDir, "quickjs-wasi/README.md");
      writeFixture(modulesDir, "quickjs-wasi/quickjs.wasm");
      writeFixture(modulesDir, "quickjs-wasi/dist/index.js");
      writeFixture(modulesDir, "quickjs-wasi/dist/index.js.map");
      writeFixture(modulesDir, "quickjs-wasi/dist/index.d.ts");
      writeFixture(modulesDir, "quickjs-wasi/extensions/url/url.so");
      writeFixture(modulesDir, "quickjs-wasi/tests/smoke.test.js");
      writeFixture(modulesDir, "quickjs-wasi/docs/guide.md");
      writeFixture(modulesDir, "quickjs-wasi/examples/demo.js");
      writeFixture(modulesDir, "quickjs-wasi/prebuilds/win32-x64/addon.node");
      writeFixture(modulesDir, "quickjs-wasi/prebuilds/darwin-arm64/addon.node");

      stagePiRuntime(modulesDir, targetDir, { platform: "darwin", arch: "arm64" });

      // Required runtime files exist.
      for (const kept of [
        "package.json",
        "dist/bundle/cli.js",
        "dist/bundle/chunks/codemode-worker.js",
        "dist/bundle/chunks/image-resize-worker.js",
        "dist/modes/interactive/theme/dark.json",
        "dist/modes/interactive/theme/light.json",
        "dist/core/export-html/template.html",
        "dist/core/export-html/template.css",
        "dist/core/export-html/template.js",
        "dist/core/export-html/vendor/marked.min.js",
        "node_modules/@silvia-odwyer/photon-node/package.json",
        "node_modules/@silvia-odwyer/photon-node/LICENSE.md",
        "node_modules/@silvia-odwyer/photon-node/photon_rs.js",
        "node_modules/@silvia-odwyer/photon-node/photon_rs_bg.js",
        "node_modules/@silvia-odwyer/photon-node/photon_rs_bg.wasm",
        "node_modules/quickjs-wasi/package.json",
        "node_modules/quickjs-wasi/LICENSE",
        "node_modules/quickjs-wasi/quickjs.wasm",
        "node_modules/quickjs-wasi/dist/index.js",
        "node_modules/quickjs-wasi/extensions/url/url.so",
        "node_modules/quickjs-wasi/prebuilds/darwin-arm64/addon.node",
      ]) {
        expect(fs.existsSync(path.join(targetDir, kept)), `expected ${kept} to be staged`).toBe(true);
      }

      // Omitted unbundled and non-runtime files do not exist.
      for (const omitted of [
        "dist/cli.js",
        "dist/cli.js.map",
        "dist/modes/interactive/theme/theme.js",
        "dist/modes/interactive/theme/theme.js.map",
        "dist/modes/interactive/assets/clankolas.png",
        "dist/core/export-html/index.js",
        "dist/core/export-html/index.js.map",
        "dist/core/agent-session.js",
        "node_modules/@silvia-odwyer/photon-node/README.md",
        "node_modules/@silvia-odwyer/photon-node/photon_rs.d.ts",
        "node_modules/quickjs-wasi/README.md",
        "node_modules/quickjs-wasi/dist/index.js.map",
        "node_modules/quickjs-wasi/dist/index.d.ts",
        "node_modules/quickjs-wasi/tests/smoke.test.js",
        "node_modules/quickjs-wasi/docs/guide.md",
        "node_modules/quickjs-wasi/examples/demo.js",
        "node_modules/quickjs-wasi/prebuilds/win32-x64/addon.node",
      ]) {
        expect(fs.existsSync(path.join(targetDir, omitted)), `expected ${omitted} to be omitted`).toBe(false);
      }
    } finally {
      fs.rmSync(temp, { recursive: true, force: true });
    }
  });

  it.skipIf(process.platform === "win32")("stages a working POSIX Pi launcher script", () => {
    const temp = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-pi-launcher-"));
    try {
      const launcherPath = path.join(temp, "bin", "pi");
      const probeScript = path.join(temp, "probe.cjs");
      fs.writeFileSync(
        probeScript,
        'console.log(JSON.stringify({ runAsNode: process.env.ELECTRON_RUN_AS_NODE, args: process.argv.slice(2) }));\n',
      );

      stagePiLauncher({ platform: "darwin", goos: "darwin", goarch: "arm64", outputPath: launcherPath });

      // Missing env vars fails with the reserved runtime message.
      const missingEnv = spawnSync(launcherPath, ["--version"], {
        env: { PATH: process.env.PATH },
        encoding: "utf8",
      });
      expect(missingEnv.status).toBe(1);
      expect(missingEnv.stderr).toContain("reserved runtime launcher");

      // Missing Pi script fails clearly.
      const missingScript = spawnSync(launcherPath, ["--version"], {
        env: {
          PATH: process.env.PATH,
          PODGENTS_DESKTOP_NODE: process.execPath,
          PODGENTS_DESKTOP_PI_SCRIPT: path.join(temp, "nonexistent.js"),
        },
        encoding: "utf8",
      });
      expect(missingScript.status).toBe(1);
      expect(missingScript.stderr).toContain("bundled client not found");

      // Valid env sets ELECTRON_RUN_AS_NODE=1 and forwards arguments verbatim.
      const ok = spawnSync(launcherPath, ["--flag", "value with spaces"], {
        env: {
          PATH: process.env.PATH,
          PODGENTS_DESKTOP_NODE: process.execPath,
          PODGENTS_DESKTOP_PI_SCRIPT: probeScript,
        },
        encoding: "utf8",
      });
      expect(ok.status).toBe(0);
      expect(JSON.parse(ok.stdout.trim())).toEqual({
        runAsNode: "1",
        args: ["--flag", "value with spaces"],
      });
    } finally {
      fs.rmSync(temp, { recursive: true, force: true });
    }
  });

  it("rejects a corrupt Windows shell archive before extracting it", async () => {
    const modPath = "../scripts/windows-bash.mjs";
    const { stageWindowsBash } = await import(modPath);
    const download = vi.fn(async () => new Response("invalid archive"));
    vi.stubGlobal("fetch", download);
    const temp = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-bash-"));
    try {
      await expect(stageWindowsBash(temp, temp, {
        PORTABLE_GIT_VERSION: "2.56.1.2",
        PORTABLE_GIT_SHA256: "a".repeat(64),
      })).rejects.toThrow("SHA-256 mismatch");
      expect(download).toHaveBeenCalledWith(
        "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/PortableGit-2.56.1.2-64-bit.7z.exe",
        expect.anything(),
      );
      expect(fs.readdirSync(temp)).toEqual([]);
    } finally {
      vi.unstubAllGlobals();
      fs.rmSync(temp, { recursive: true, force: true });
    }
  });

  it("configures electron-builder for maximum compression, scoped locales, and trimmed asar", () => {
    expect(builderConfig.compression).toBe("maximum");
    expect(builderConfig.mac?.compression).toBe("normal");
    expect(builderConfig.dmg?.format).toBe("UDBZ");
    expect(builderConfig.electronLanguages).toEqual(["en", "zh_CN", "zh_TW"]);
    expect(builderConfig.files).toEqual(
      expect.arrayContaining([
        "!node_modules/**/*.map",
        "!node_modules/**/*.d.ts",
        "!node_modules/**/README*",
        "!node_modules/**/docs/**",
        "!node_modules/**/tests/**",
        "!node_modules/**/examples/**",
        "!node_modules/js-yaml/dist/**",
      ]),
    );
  });
});
