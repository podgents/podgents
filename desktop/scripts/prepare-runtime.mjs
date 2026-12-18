#!/usr/bin/env node

/**
 * Stages the runtime the desktop app ships: the Daemon, the Pi client, and the two tools that
 * make a local Agent useful (agent-browser, agent-desktop). The bundled versions are pinned in
 * the repository root versions.env, the same file that pins the release versions.
 *
 * Usage:
 *   node scripts/prepare-runtime.mjs --daemon ../bin/podgents
 *   node scripts/prepare-runtime.mjs --platform win32 --arch x64 --daemon build/podgents.exe
 *
 * Without --platform/--arch the runtime matches the machine running the script. A cross-target
 * needs the Daemon for that target, because the default build only exists for the host.
 */

import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const desktop = path.resolve(here, "..");
const repoRoot = path.resolve(desktop, "..");
const runtime = path.join(desktop, "runtime");
const cache = path.join(desktop, ".runtime-cache");

const STRIPPABLE_DIR_NAMES = new Set([
  "test",
  "tests",
  "__tests__",
  "docs",
  "doc",
  "examples",
  "example",
  ".github",
  ".vscode",
  "coverage",
  "benchmark",
  "benchmarks",
  "fixtures",
]);

const STRIPPABLE_FILE_SUFFIXES = [
  ".map",
  ".d.ts",
  ".d.mts",
  ".d.cts",
  ".tsbuildinfo",
  ".spec.js",
  ".test.js",
  ".spec.mjs",
  ".test.mjs",
  ".spec.cjs",
  ".test.cjs",
];

const STRIPPABLE_DOC_PREFIXES = ["readme", "changelog", "history", "contributing", "authors"];

const STRIPPABLE_EXACT_FILES = new Set([
  ".npmignore",
  ".editorconfig",
  ".gitattributes",
  ".ds_store",
  "security.md",
  "tsconfig.json",
  "tsconfig.build.json",
]);

const PLATFORM_DIR_RE = /^(darwin|linux|win32)-(arm64|x64|ia32|arm)(?:-.+)?$/i;

/** Returns true for non-runtime package directories (tests, docs, examples, CI metadata). */
export function isStrippablePackageDir(dirPath) {
  return STRIPPABLE_DIR_NAMES.has(path.basename(dirPath).toLowerCase());
}

/** Returns true for non-runtime package artifacts (sourcemaps, type declarations, docs, tests). */
export function isStrippablePackageFile(filePath) {
  const lower = path.basename(filePath).toLowerCase();
  if (lower.startsWith("license") || lower.startsWith("notice") || lower.startsWith("copying")) {
    return false;
  }
  if (STRIPPABLE_EXACT_FILES.has(lower)) return true;
  if (lower.startsWith(".eslintrc") || lower.startsWith(".prettierrc")) return true;
  if (STRIPPABLE_FILE_SUFFIXES.some((suffix) => lower.endsWith(suffix))) return true;
  return STRIPPABLE_DOC_PREFIXES.some(
    (prefix) => lower === prefix || lower.startsWith(`${prefix}.`),
  );
}

/**
 * Returns true when a relative directory or file under a platform-matrix folder
 * (such as `prebuilds/<os>-<arch>`) targets a different platform or architecture
 * than the desktop runtime being staged.
 */
export function isIrrelevantPlatformEntry(entryPath, targetPlatform, targetArch) {
  if (!entryPath || !targetPlatform || !targetArch) return false;
  const expectedPlatform = targetPlatform.toLowerCase();
  const expectedArch = targetArch.toLowerCase();
  const segments = entryPath.split(/[\\/]+/);
  for (const segment of segments) {
    const match = PLATFORM_DIR_RE.exec(segment);
    if (!match) continue;
    const entryPlatform = match[1].toLowerCase();
    const entryArch = match[2].toLowerCase();
    if (entryPlatform !== expectedPlatform || entryArch !== expectedArch) {
      return true;
    }
  }
  return false;
}

/** Builds a fs.cpSync filter scoped to `rootDir` that strips dev/doc/foreign-platform files while preserving licenses. */
export function createRuntimeEntryFilter({ platform, arch, rootDir } = {}) {
  return (src) => {
    const rel = rootDir ? path.relative(rootDir, src) : src;
    if (rootDir && rel === "") return true;
    if (isIrrelevantPlatformEntry(rel, platform, arch)) return false;
    if (fs.lstatSync(src).isDirectory()) {
      return !isStrippablePackageDir(src);
    }
    return !isStrippablePackageFile(src);
  };
}

/** Returns the POSIX shell launcher that runs the bundled Pi build with Electron's Node runtime. */
export function buildUnixPiLauncherScript() {
  return [
    "#!/bin/sh",
    "set -eu",
    'if [ -z "${PODGENTS_DESKTOP_NODE:-}" ] || [ -z "${PODGENTS_DESKTOP_PI_SCRIPT:-}" ]; then',
    "  printf '%s\\n' 'pi: the reserved runtime launcher is only available inside the PodGents desktop app' >&2",
    "  exit 1",
    "fi",
    'if [ ! -f "$PODGENTS_DESKTOP_PI_SCRIPT" ]; then',
    "  printf 'pi: bundled client not found: %s\\n' \"$PODGENTS_DESKTOP_PI_SCRIPT\" >&2",
    "  exit 1",
    "fi",
    "export ELECTRON_RUN_AS_NODE=1",
    'exec "$PODGENTS_DESKTOP_NODE" "$PODGENTS_DESKTOP_PI_SCRIPT" "$@"',
    "",
  ].join("\n");
}

/** Copies a file or directory, optionally filtering out non-runtime package files. */
export function copyEntry(from, to, { mode, filter } = {}) {
  if (!fs.existsSync(from)) fail(`missing staged file: ${from}`);
  fs.mkdirSync(path.dirname(to), { recursive: true });
  fs.cpSync(from, to, { recursive: true, ...(filter ? { filter } : {}) });
  if (mode) fs.chmodSync(to, mode);
}

/**
 * Stages the bundled Pi distribution and its external runtime packages.
 * Only the pre-bundled entry point and assets loaded from disk at runtime are copied,
 * omitting unbundled TypeScript output, sourcemaps, type declarations, and readmes.
 */
export function stagePiRuntime(modulesDir, piTargetDir, { platform, arch } = {}) {
  const piPkg = path.join(modulesDir, "@earendil-works", "pi-coding-agent");
  const piDist = path.join(piPkg, "dist");
  const copyFiltered = (from, to) =>
    copyEntry(from, to, {
      filter: createRuntimeEntryFilter({ platform, arch, rootDir: from }),
    });

  copyFiltered(path.join(piDist, "bundle"), path.join(piTargetDir, "dist", "bundle"));
  copyEntry(path.join(piPkg, "package.json"), path.join(piTargetDir, "package.json"));

  // Copy built-in theme definitions loaded by getThemesDir().
  const themesDir = path.join(piDist, "modes", "interactive", "theme");
  if (!fs.existsSync(themesDir)) fail(`missing staged directory: ${themesDir}`);
  for (const entry of fs.readdirSync(themesDir)) {
    if (!entry.endsWith(".json")) continue;
    copyEntry(path.join(themesDir, entry), path.join(piTargetDir, "dist", "modes", "interactive", "theme", entry));
  }

  // Copy HTML export templates and vendor assets loaded by getExportTemplateDir().
  const exportDir = path.join(piDist, "core", "export-html");
  for (const asset of ["template.html", "template.css", "template.js", "vendor"]) {
    copyFiltered(path.join(exportDir, asset), path.join(piTargetDir, "dist", "core", "export-html", asset));
  }

  // Pi loads two dependencies from disk instead of bundling them: Photon decodes and resizes
  // images, QuickJS runs the codemode sandbox. Keep all runtime JS, WASM, extension binaries,
  // manifests, and license notices while omitting sourcemaps, type declarations, docs, tests,
  // and foreign-platform prebuilds.
  for (const dependency of ["@silvia-odwyer/photon-node", "quickjs-wasi"]) {
    copyFiltered(
      path.join(modulesDir, ...dependency.split("/")),
      path.join(piTargetDir, "node_modules", ...dependency.split("/")),
    );
  }
}

/** Stages the platform-appropriate Pi launcher binary or wrapper script. */
export function stagePiLauncher({ platform, goos, goarch, outputPath, launcherDir = path.join(desktop, "launcher") }) {
  fs.mkdirSync(path.dirname(outputPath), { recursive: true });
  if (platform !== "win32") {
    fs.writeFileSync(outputPath, buildUnixPiLauncherScript(), { mode: 0o755 });
    fs.chmodSync(outputPath, 0o755);
    return;
  }

  // A GOROOT inherited from the shell can point at a different Go release than the `go` binary
  // on PATH (version managers export one), which makes go drive the wrong compiler and fail with
  // a cryptic "compile: version ... does not match go tool version ...". Let go derive its own.
  const goEnv = { ...process.env, GOOS: goos, GOARCH: goarch, CGO_ENABLED: "0" };
  delete goEnv.GOROOT;
  execFileSync(
    process.env.GO || "go",
    ["build", "-trimpath", "-ldflags", "-s -w", "-o", outputPath, "."],
    {
      cwd: launcherDir,
      stdio: "inherit",
      env: goEnv,
    },
  );
}

/** Reads the KEY=value pairs from the repository versions file, ignoring comments. */
export function readVersionsEnv(file) {
  if (!fs.existsSync(file)) fail(`missing repository versions file at ${file}`);
  const values = {};
  for (const line of fs.readFileSync(file, "utf8").split("\n")) {
    const entry = line.trim();
    if (!entry || entry.startsWith("#")) continue;
    const at = entry.indexOf("=");
    if (at <= 0) continue;
    values[entry.slice(0, at)] = entry.slice(at + 1).trim();
  }
  return values;
}

function fail(message) {
  console.error(`prepare-runtime: ${message}`);
  process.exit(1);
}

async function main() {
  const pinnedVersions = readVersionsEnv(path.join(repoRoot, "versions.env"));
  const piVersion = pinnedVersions.PI_VERSION;
  const versions = {
    pi: piVersion,
    agentBrowser: pinnedVersions.AGENT_BROWSER_VERSION,
    agentDesktop: pinnedVersions.AGENT_DESKTOP_VERSION,
  };
  for (const [key, value] of Object.entries(versions)) {
    if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(value ?? "")) {
      fail(`invalid versions.env value for ${key}: '${value}'`);
    }
  }

  const args = new Map();
  for (let index = 2; index < process.argv.length; index += 1) {
    const value = process.argv[index];
    if (!value.startsWith("--")) continue;
    const name = value.slice(2);
    const next = process.argv[index + 1];
    if (next && !next.startsWith("--")) {
      args.set(name, next);
      index += 1;
    } else {
      args.set(name, "true");
    }
  }

  const hostPlatform = process.platform;
  const hostArch = process.arch;
  const platform = args.get("platform") ?? hostPlatform;
  const arch = args.get("arch") ?? hostArch;
  const crossTarget = platform !== hostPlatform || arch !== hostArch;
  const executable = (name) => (platform === "win32" ? `${name}.exe` : name);

  // Go names platforms and architectures differently from Node; the Windows launcher is built by Go.
  const goos = { darwin: "darwin", linux: "linux", win32: "windows" }[platform];
  const goarch = { arm64: "arm64", x64: "amd64" }[arch];
  if (!goos || !goarch) {
    fail(`the desktop runtime does not support ${platform}-${arch}`);
  }

  const agentBrowserPackages = {
    "darwin-arm64": "@agent-browser/cli-darwin-arm64",
    "darwin-x64": "@agent-browser/cli-darwin-x64",
    "linux-x64": "@agent-browser/cli-linux-x64-gnu",
    "linux-arm64": "@agent-browser/cli-linux-arm64-gnu",
    "win32-x64": "@agent-browser/cli-win32-x64-msvc",
  };
  const agentBrowserPackage = agentBrowserPackages[`${platform}-${arch}`];
  if (!agentBrowserPackage) {
    fail(`agent-browser has no bundled binary for ${platform}-${arch}`);
  }

  const agentDesktopBinaries = {
    "darwin-arm64": ["agent-desktop-darwin-arm64", "agent-desktop-macos-helper-darwin-arm64"],
    "darwin-x64": ["agent-desktop-darwin-x64", "agent-desktop-macos-helper-darwin-x64"],
    "linux-x64": ["agent-desktop-linux-x64", "agent-desktop-linux-clipboard-owner-linux-x64"],
    "linux-arm64": ["agent-desktop-linux-arm64", "agent-desktop-linux-clipboard-owner-linux-arm64"],
    "win32-x64": ["agent-desktop-win32-x64.exe"],
  };
  const agentDesktopFiles = agentDesktopBinaries[`${platform}-${arch}`];
  if (!agentDesktopFiles) {
    fail(`agent-desktop has no bundled binary for ${platform}-${arch}`);
  }

  if (crossTarget && !args.get("daemon")) {
    fail(`a ${platform}-${arch} runtime needs --daemon <path> built for that target`);
  }
  const daemon = args.get("daemon") ?? path.join(desktop, "..", "bin", executable("podgents"));
  if (!fs.existsSync(daemon)) {
    fail(
      `Daemon binary not found at ${daemon}. Build it with \`make build\` or pass --daemon <path>.`,
    );
  }

  console.log(`Preparing the desktop runtime for ${platform}-${arch} (host ${hostPlatform}-${hostArch})`);
  fs.rmSync(runtime, { recursive: true, force: true });
  fs.rmSync(cache, { recursive: true, force: true });
  fs.mkdirSync(path.join(runtime, "bin"), { recursive: true });

  console.log("Installing pinned packages...");
  const npmArgs = [
    "install",
    "--prefix",
    cache,
    "--no-save",
    "--omit=dev",
    "--ignore-scripts",
    "--no-audit",
    "--no-fund",
    // A cross-target install fetches packages whose os/cpu do not match the host.
    ...(crossTarget ? ["--force"] : []),
    `@earendil-works/pi-coding-agent@${versions.pi}`,
    `agent-browser@${versions.agentBrowser}`,
    `${agentBrowserPackage}@${versions.agentBrowser}`,
    `agent-desktop@${versions.agentDesktop}`,
  ];
  if (process.platform === "win32") {
    // Windows invokes .cmd wrappers through cmd.exe to avoid Node's EINVAL on batch files.
    execFileSync("cmd.exe", ["/c", "npm", ...npmArgs], { stdio: "inherit" });
  } else {
    execFileSync("npm", npmArgs, { stdio: "inherit" });
  }

  const modules = path.join(cache, "node_modules");

  copyEntry(daemon, path.join(runtime, "bin", executable("podgents")), { mode: 0o755 });

  console.log("Staging the Pi launcher...");
  stagePiLauncher({
    platform,
    goos,
    goarch,
    outputPath: path.join(runtime, "bin", executable("pi")),
  });

  stagePiRuntime(modules, path.join(runtime, "pi"), { platform, arch });
  if (platform === "win32") {
    const { stageWindowsBash } = await import("./windows-bash.mjs");
    console.log(`Staging Bash from PortableGit ${pinnedVersions.PORTABLE_GIT_VERSION}...`);
    await stageWindowsBash(runtime, cache, pinnedVersions);
    versions.portableGit = pinnedVersions.PORTABLE_GIT_VERSION;
  }

  copyEntry(
    path.join(modules, agentBrowserPackage, "bin", executable("agent-browser")),
    path.join(runtime, "bin", executable("agent-browser")),
    { mode: 0o755 },
  );
  const skillDataFrom = path.join(modules, "agent-browser", "skill-data");
  copyEntry(skillDataFrom, path.join(runtime, "agent-browser", "skill-data"), {
    filter: createRuntimeEntryFilter({ platform, arch, rootDir: skillDataFrom }),
  });

  const [desktopBinary, ...helpers] = agentDesktopFiles;
  copyEntry(
    path.join(modules, "agent-desktop", "bin", desktopBinary),
    path.join(runtime, "bin", executable("agent-desktop")),
    { mode: 0o755 },
  );
  // The CLI looks for its helpers beside the executable under fixed names.
  if (helpers.length > 0) {
    const helperName = platform === "darwin" ? "agent-desktop-macos-helper" : "agent-desktop-linux-clipboard-owner";
    copyEntry(path.join(modules, "agent-desktop", "bin", helpers[0]), path.join(runtime, "bin", helperName), {
      mode: 0o755,
    });
  }

  fs.writeFileSync(
    path.join(runtime, "versions.json"),
    `${JSON.stringify({ ...versions, staged_at: new Date().toISOString() }, null, 2)}\n`,
  );

  console.log("Desktop runtime staged:");
  console.log(`  Pi ${versions.pi}, agent-browser ${versions.agentBrowser}, agent-desktop ${versions.agentDesktop}`);
  console.log(`  ${path.relative(desktop, runtime)}/`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main();
}
