import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";

// eslint-disable-next-line @typescript-eslint/no-require-imports
const afterSign = require("../scripts/after-sign-mac.cjs") as {
  hasSigningAuthority: (details: string) => boolean;
  needsAdhocBundleSignature: (details: string, bundleId: string) => boolean;
  isMachOFile: (filePath: string) => boolean;
};

describe("after-sign-mac ad-hoc signing helpers", () => {
  it("skips ad-hoc signing when a certificate authority is present", () => {
    const devId = [
      "Identifier=ai.podgents.desktop",
      "Authority=Developer ID Application: PodGents (TEAM12345)",
      "Info.plist entries=32",
    ].join("\n");
    expect(afterSign.hasSigningAuthority(devId)).toBe(true);
    expect(afterSign.needsAdhocBundleSignature(devId, "ai.podgents.desktop")).toBe(false);
  });

  it("detects linker-signed Electron bundles whose Info.plist is not bound", () => {
    const linkerSigned = [
      "Identifier=Electron",
      "CodeDirectory v=20400 size=392 flags=0x20002(adhoc,linker-signed)",
      "Signature=adhoc",
      "Info.plist=not bound",
    ].join("\n");
    expect(afterSign.hasSigningAuthority(linkerSigned)).toBe(false);
    expect(afterSign.needsAdhocBundleSignature(linkerSigned, "ai.podgents.desktop")).toBe(true);
  });

  it("recognizes an already bound ad-hoc bundle signature", () => {
    const adhocBound = [
      "Identifier=ai.podgents.desktop",
      "CodeDirectory v=20400 size=492 flags=0x2(adhoc)",
      "Signature=adhoc",
      "Info.plist entries=32",
    ].join("\n");
    expect(afterSign.needsAdhocBundleSignature(adhocBound, "ai.podgents.desktop")).toBe(false);
  });

  it("distinguishes Mach-O binaries from shell scripts", () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-macho-test-"));
    try {
      const macho = path.join(dir, "tool");
      const script = path.join(dir, "wrapper.sh");
      fs.writeFileSync(macho, Buffer.from([0xcf, 0xfa, 0xed, 0xfe, 0x00, 0x00]));
      fs.writeFileSync(script, "#!/bin/sh\necho hi\n");
      expect(afterSign.isMachOFile(macho)).toBe(true);
      expect(afterSign.isMachOFile(script)).toBe(false);
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });
});
