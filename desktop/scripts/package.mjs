#!/usr/bin/env node

/**
 * Packages the desktop app for one platform/arch and verifies the result.
 *
 * The desktop component version from versions.env is the only version source: the script writes
 * it into package.json for the duration of the build and restores the file afterwards, so the
 * working tree stays clean while electron-builder names artifacts with the release version.
 * It is <product>-<revision> because electron-builder and npm require semver.
 *
 * macOS distribution rules:
 *   - Developer ID Application signature + hardened runtime + notarization + stapled ticket
 *     are required for Gatekeeper and for in-app updates.
 *   - Any other result is an unsigned build: it is useful only through scripts/install-desktop.sh,
 *     and update metadata (latest*.yml, *.blockmap) is removed so no client is offered an
 *     update it cannot install.
 *
 * Usage:
 *   node scripts/package.mjs --platform darwin --arch arm64
 *   node scripts/package.mjs --platform darwin --arch arm64 --require-signature
 *   node scripts/package.mjs --platform linux --arch x64 --dir
 */

import { execFileSync, spawnSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { verifyWindowsBash } from "./windows-bash.mjs";

import { verifyWinManifest } from "./verify-win-manifest.cjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const desktop = path.resolve(here, "..");
const root = path.resolve(desktop, "..");
// Builds that only exist to install themselves (the in-app update) package into a scratch
// directory so the checkout never holds a second PodGents.app.
const buildDirOverride = process.env.PODGENTS_DESKTOP_BUILD_DIR?.trim();
const releaseDir = buildDirOverride
  ? path.resolve(root, buildDirOverride)
  : path.join(desktop, "release");
const packagePath = path.join(desktop, "package.json");

class PackageError extends Error {}

const fail = (message) => {
  throw new PackageError(message);
};

const run = (command, args, opts = {}) => {
  try {
    return execFileSync(command, args, { encoding: "utf8", ...opts });
  } catch (error) {
    const output = [error.stdout, error.stderr].filter(Boolean).join("\n").trim();
    fail(`${command} ${args.join(" ")} failed${output ? `\n${output}` : ""}`);
  }
};

// Windows .cmd shims (npm, electron-builder) cannot be executed directly via execFileSync.
const runBatch = (command, args, opts = {}) =>
  process.platform === "win32"
    ? run("cmd.exe", ["/c", command, ...args], opts)
    : run(command, args, opts);

const parseArgs = () => {
  const options = new Map();
  for (let index = 2; index < process.argv.length; index += 1) {
    const value = process.argv[index];
    if (!value.startsWith("--")) continue;
    const name = value.slice(2);
    const next = process.argv[index + 1];
    if (next && !next.startsWith("--")) {
      options.set(name, next);
      index += 1;
    } else {
      options.set(name, "true");
    }
  }
  return options;
};

const sha256 = (file) => crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");

const listArtifacts = () =>
  fs
    .readdirSync(releaseDir)
    .filter((name) => fs.statSync(path.join(releaseDir, name)).isFile())
    .filter((name) => !["SHA256SUMS", "build-info.json", "UNSIGNED"].includes(name))
    .filter((name) => !name.startsWith("builder-"))
    .sort();

const verifyMac = (version, arch) => {
  const zip = path.join(releaseDir, `PodGents-${version}-mac-${arch}.zip`);
  if (!fs.existsSync(zip)) fail(`missing macOS update archive: ${path.basename(zip)}`);

  const temp = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-sign-"));
  try {
    const unpack = spawnSync("ditto", ["-xk", zip, temp], { encoding: "utf8" });
    if (unpack.status !== 0) fail(`could not unpack ${path.basename(zip)}: ${unpack.stderr ?? ""}`.trim());
    const app = path.join(temp, "PodGents.app");
    if (!fs.existsSync(app)) fail("macOS archive does not contain PodGents.app");

    const verify = spawnSync("codesign", ["--verify", "--deep", "--strict", app], { encoding: "utf8" });
    const details = spawnSync("codesign", ["-dv", "--verbose=4", app], { encoding: "utf8" });
    const identity = /Authority=(.+)/.exec(`${details.stdout ?? ""}\n${details.stderr ?? ""}`)?.[1]?.trim() ?? "";
    const signed = verify.status === 0 && identity.length > 0;
    const notarized = signed && spawnSync("xcrun", ["stapler", "validate", app], { encoding: "utf8" }).status === 0;

    if (!signed) console.warn("desktop package: unsigned build (no code-signing identity)");
    else if (!notarized) console.warn(`desktop package: signed with "${identity}" but not notarized`);

    return { platform: "darwin", signed, notarized, identity: identity || null };
  } finally {
    fs.rmSync(temp, { recursive: true, force: true });
  }
};

const main = () => {
  const options = parseArgs();
  if (options.has("help")) {
    console.log(
      [
        "Packages PodGents for one platform and verifies the result.",
        "",
        "  node scripts/package.mjs [--platform darwin|win32|linux] [--arch arm64|x64]",
        "                           [--dir] [--require-signature]",
        "",
        "The version comes from versions.env (DESKTOP_REV); PODGENTS_DESKTOP_BUILD_DIR",
        "redirects the output directory (relative paths start at the repository root).",
      ].join("\n"),
    );
    return;
  }
  const versionsFile = fs.readFileSync(path.join(root, "versions.env"), "utf8");
  const versionKey = (key) => {
    const match = versionsFile.match(new RegExp(`^${key}=(.*)$`, "m"));
    if (!match) fail(`versions.env is missing ${key}`);
    return match[1].trim();
  };
  const version = `${versionKey("PRODUCT_VERSION")}-${versionKey("DESKTOP_REV")}`;
  if (!/^\d+\.\d+\.\d+-\d+$/.test(version)) fail(`desktop version must be x.y.z-n, got "${version}"`);

  const hostPlatform = { darwin: "darwin", linux: "linux", win32: "win32" }[process.platform];
  const hostArch = { arm64: "arm64", x64: "x64" }[process.arch];
  const platformFlag = options.has("mac") ? "darwin" : options.has("win") ? "win32" : options.has("linux") ? "linux" : null;
  const archFlag = options.has("arm64") ? "arm64" : options.has("x64") ? "x64" : null;
  const platform = options.get("platform") ?? platformFlag ?? hostPlatform;
  const arch = options.get("arch") ?? archFlag ?? hostArch;
  if (!["darwin", "win32", "linux"].includes(platform)) fail(`unsupported platform "${platform}"`);
  if (!["arm64", "x64"].includes(arch)) fail(`unsupported arch "${arch}"`);
  if (platform === "win32" && arch !== "x64") fail("Windows packages are x64 only");

  const dirOnly = options.has("dir");
  const requireSignature = options.has("require-signature");
  if (requireSignature && dirOnly) fail("--require-signature requires a packaged archive; omit --dir");
  const commit = run("git", ["-C", root, "rev-parse", "--short", "HEAD"], { cwd: root }).trim();

  const builder = path.join(
    desktop,
    "node_modules",
    ".bin",
    process.platform === "win32" ? "electron-builder.cmd" : "electron-builder",
  );
  if (!fs.existsSync(builder)) fail("desktop dependencies are missing; run npm ci in desktop/");

  const originalPackage = fs.readFileSync(packagePath, "utf8");
  const packageJson = JSON.parse(originalPackage);
  const versionChanged = packageJson.version !== version;
  if (versionChanged) {
    packageJson.version = version;
    fs.writeFileSync(packagePath, `${JSON.stringify(packageJson, null, 2)}\n`);
  }

  const flags = ["--config", "electron-builder.config.cjs"];
  if (platform === "darwin") flags.push("--mac", `--${arch}`);
  if (platform === "win32") flags.push("--win", `--${arch}`);
  if (platform === "linux") flags.push("--linux", `--${arch}`);
  if (dirOnly) flags.push("--dir");
  else flags.push("--publish", "never");

  const builderEnv = {
    ...process.env,
    PODGENTS_DESKTOP_TARGET_PLATFORM: platform,
    PODGENTS_DESKTOP_ARCH: arch,
  };
  // Unset blank signing variables so unset CI secrets do not make electron-builder resolve "" as cwd.
  for (const key of [
    "CSC_LINK",
    "CSC_KEY_PASSWORD",
    "CSC_NAME",
    "WIN_CSC_LINK",
    "WIN_CSC_KEY_PASSWORD",
    "APPLE_ID",
    "APPLE_APP_SPECIFIC_PASSWORD",
    "APPLE_TEAM_ID",
    "APPLE_API_KEY",
    "APPLE_API_KEY_ID",
    "APPLE_API_ISSUER",
  ]) {
    if (!builderEnv[key]?.trim()) {
      delete builderEnv[key];
    }
  }

  try {
    // electron-builder appends to release/; start clean so checksums and update metadata only
    // describe this build.
    fs.rmSync(releaseDir, { recursive: true, force: true });
    console.log(`desktop package: PodGents ${version} (${commit}) for ${platform}-${arch}`);
    runBatch("npm", ["run", "build"], { cwd: desktop, stdio: "inherit" });
    runBatch(builder, flags, { cwd: desktop, env: builderEnv, stdio: "inherit" });
    if (platform === "win32") verifyWindowsBash(path.join(releaseDir, "win-unpacked", "resources", "runtime"));
  } finally {
    if (versionChanged) fs.writeFileSync(packagePath, originalPackage);
  }

  if (platform === "win32") {
    try {
      verifyWinManifest(releaseDir, arch);
    } catch (error) {
      fail(error instanceof Error ? error.message : String(error));
    }
  }

  const signing = platform === "darwin" && !dirOnly ? verifyMac(version, arch) : { platform };
  const distributable = platform === "darwin" ? Boolean(signing.signed && signing.notarized) : true;

  if (!dirOnly && !distributable) {
    for (const name of fs.readdirSync(releaseDir)) {
      if (/^latest.*\.ya?ml$/.test(name) || name.endsWith(".blockmap")) {
        fs.rmSync(path.join(releaseDir, name), { force: true });
      }
    }
    fs.writeFileSync(
      path.join(releaseDir, "UNSIGNED"),
      "This build is not signed with a Developer ID and is not notarized.\n" +
        "Install it with scripts/install-desktop.sh; in-app updates are disabled.\n",
    );
    console.warn("desktop package: update metadata removed; install with scripts/install-desktop.sh");
    if (requireSignature) {
      fail("a Developer ID Application signature and a stapled notarization ticket are required");
    }
  }

  if (dirOnly) {
    console.log(`desktop package: unpacked app in ${path.relative(root, releaseDir)}`);
    return;
  }

  const files = listArtifacts();
  const info = {
    version,
    commit,
    platform,
    arch,
    built_at: new Date().toISOString(),
    distributable,
    server_url_baked: Boolean(process.env.PODGENTS_DESKTOP_SERVER_URL?.trim()),
    update_url: distributable ? process.env.PODGENTS_DESKTOP_UPDATE_URL?.trim() || "github" : null,
    signing,
    artifacts: files,
  };
  fs.writeFileSync(path.join(releaseDir, "build-info.json"), `${JSON.stringify(info, null, 2)}\n`);
  const sums = files.map((name) => `${sha256(path.join(releaseDir, name))}  ${name}`).join("\n");
  fs.writeFileSync(path.join(releaseDir, "SHA256SUMS"), `${sums}\n`);
  console.log(`desktop package: ${files.length} artifact(s) in ${path.relative(root, releaseDir)}`);
  for (const name of files) console.log(`  ${name}`);
  if (!distributable) console.log("  install: scripts/install-desktop.sh");
};

try {
  main();
} catch (error) {
  if (error instanceof PackageError) console.error(`desktop package: ${error.message}`);
  else console.error(error);
  process.exit(1);
}
