const { execFileSync, spawnSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const MACH_O_MAGICS = new Set([
  0xfeedface, // MH_MAGIC
  0xcefaedfe, // MH_CIGAM
  0xfeedfacf, // MH_MAGIC_64
  0xcffaedfe, // MH_CIGAM_64
  0xcafebabe, // FAT_MAGIC
  0xbebafeca, // FAT_CIGAM
  0xcafebabf, // FAT_MAGIC_64
  0xbfbafeca, // FAT_CIGAM_64
]);

/** Returns true when codesign metadata contains a certificate authority (Developer ID or Development). */
function hasSigningAuthority(codesignDetails) {
  return /^Authority=.+/m.test(codesignDetails);
}

/** Returns true when a macOS app bundle lacks a bound bundle identifier signature. */
function needsAdhocBundleSignature(codesignDetails, expectedBundleId) {
  if (hasSigningAuthority(codesignDetails)) return false;
  if (/^Info\.plist=not bound$/m.test(codesignDetails)) return true;
  const idMatch = /^Identifier=(.+)$/m.exec(codesignDetails);
  return !idMatch || idMatch[1].trim() !== expectedBundleId;
}

/** Checks whether a file begins with a Mach-O or universal binary magic header. */
function isMachOFile(filePath) {
  let fd;
  try {
    const stat = fs.lstatSync(filePath);
    if (!stat.isFile() || stat.size < 4) return false;
    const header = Buffer.alloc(4);
    fd = fs.openSync(filePath, "r");
    if (fs.readSync(fd, header, 0, 4, 0) < 4) return false;
    return MACH_O_MAGICS.has(header.readUInt32BE(0));
  } catch {
    return false;
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

function readCodesignDetails(targetPath) {
  const result = spawnSync("codesign", ["-dv", "--verbose=4", targetPath], { encoding: "utf8" });
  return `${result.stdout ?? ""}\n${result.stderr ?? ""}`;
}

/**
 * Applies an ad-hoc bundle signature to unsigned macOS builds so Info.plist and CFBundleIdentifier
 * are bound for macOS TCC (Accessibility, Screen Recording) and UserNotifications.
 */
function adHocSignMacApp(appPath, expectedBundleId) {
  const before = readCodesignDetails(appPath);
  if (!needsAdhocBundleSignature(before, expectedBundleId)) return false;

  const runtimeBinDir = path.join(appPath, "Contents", "Resources", "runtime", "bin");
  if (fs.existsSync(runtimeBinDir)) {
    for (const entry of fs.readdirSync(runtimeBinDir)) {
      const fullPath = path.join(runtimeBinDir, entry);
      if (!isMachOFile(fullPath)) continue;
      execFileSync("codesign", ["--force", "--sign", "-", fullPath], { stdio: "inherit" });
    }
  }

  execFileSync("codesign", ["--force", "--deep", "--sign", "-", appPath], { stdio: "inherit" });
  execFileSync("codesign", ["--verify", "--deep", "--strict", appPath], { stdio: "inherit" });

  const after = readCodesignDetails(appPath);
  if (needsAdhocBundleSignature(after, expectedBundleId)) {
    throw new Error(`ad-hoc codesign did not bind ${expectedBundleId} on ${appPath}`);
  }
  return true;
}

/** electron-builder afterSign hook for macOS bundles. */
async function afterSign(context) {
  if (context.electronPlatformName !== "darwin" || process.platform !== "darwin") return;
  const appName = context.packager.appInfo.productFilename;
  const bundleId = context.packager.appInfo.id || "ai.podgents.desktop";
  const appPath = path.join(context.appOutDir, `${appName}.app`);
  if (!fs.existsSync(appPath)) return;
  if (adHocSignMacApp(appPath, bundleId)) {
    console.log(`desktop package: applied ad-hoc bundle signature (${bundleId})`);
  }
}

afterSign.hasSigningAuthority = hasSigningAuthority;
afterSign.needsAdhocBundleSignature = needsAdhocBundleSignature;
afterSign.isMachOFile = isMachOFile;
afterSign.adHocSignMacApp = adHocSignMacApp;

module.exports = afterSign;
