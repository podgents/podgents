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

// Go names platforms and architectures differently from Node; the launcher is built by Go.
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
const copy = (from, to, mode) => {
  if (!fs.existsSync(from)) fail(`missing staged file: ${from}`);
  fs.mkdirSync(path.dirname(to), { recursive: true });
  fs.cpSync(from, to, { recursive: true });
  if (mode) fs.chmodSync(to, mode);
};

copy(daemon, path.join(runtime, "bin", executable("podgents")), 0o755);

console.log("Building the Pi launcher...");
// A GOROOT inherited from the shell can point at a different Go release than the `go` binary
// on PATH (version managers export one), which makes go drive the wrong compiler and fail with
// a cryptic "compile: version ... does not match go tool version ...". Let go derive its own.
const goEnv = { ...process.env, GOOS: goos, GOARCH: goarch, CGO_ENABLED: "0" };
delete goEnv.GOROOT;
execFileSync(process.env.GO || "go", ["build", "-o", path.join(runtime, "bin", executable("pi")), "."], {
  cwd: path.join(desktop, "launcher"),
  stdio: "inherit",
  env: goEnv,
});

copy(path.join(modules, "@earendil-works", "pi-coding-agent", "dist"), path.join(runtime, "pi", "dist"));
copy(
  path.join(modules, "@earendil-works", "pi-coding-agent", "package.json"),
  path.join(runtime, "pi", "package.json"),
);

// Pi loads two dependencies from disk instead of bundling them: Photon decodes and resizes
// images, QuickJS runs the codemode sandbox. Each ships a WASM file beside its entry point,
// so both packages must stay resolvable from the staged client.
for (const dependency of ["@silvia-odwyer/photon-node", "quickjs-wasi"]) {
  copy(
    path.join(modules, ...dependency.split("/")),
    path.join(runtime, "pi", "node_modules", ...dependency.split("/")),
  );
}

copy(path.join(modules, agentBrowserPackage, "bin", executable("agent-browser")), path.join(runtime, "bin", executable("agent-browser")), 0o755);
copy(path.join(modules, "agent-browser", "skill-data"), path.join(runtime, "agent-browser", "skill-data"));

const [desktopBinary, ...helpers] = agentDesktopFiles;
copy(
  path.join(modules, "agent-desktop", "bin", desktopBinary),
  path.join(runtime, "bin", executable("agent-desktop")),
  0o755,
);
// The CLI looks for its helpers beside the executable under fixed names.
if (helpers.length > 0) {
  const helperName = platform === "darwin" ? "agent-desktop-macos-helper" : "agent-desktop-linux-clipboard-owner";
  copy(path.join(modules, "agent-desktop", "bin", helpers[0]), path.join(runtime, "bin", helperName), 0o755);
}

fs.writeFileSync(
  path.join(runtime, "versions.json"),
  `${JSON.stringify({ ...versions, staged_at: new Date().toISOString() }, null, 2)}\n`,
);

console.log("Desktop runtime staged:");
console.log(`  Pi ${versions.pi}, agent-browser ${versions.agentBrowser}, agent-desktop ${versions.agentDesktop}`);
console.log(`  ${path.relative(desktop, runtime)}/`);

function fail(message) {
  console.error(`prepare-runtime: ${message}`);
  process.exit(1);
}

/** Reads the KEY=value pairs from the repository versions file, ignoring comments. */
function readVersionsEnv(file) {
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
