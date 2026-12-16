import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";

// eslint-disable-next-line @typescript-eslint/no-require-imports
const builderConfig = require("../electron-builder.config.cjs") as {
  win?: {
    requestedExecutionLevel?: string;
    target?: Array<{ target: string; arch: string[] }>;
  };
  nsis?: {
    oneClick?: boolean;
    perMachine?: boolean;
    packElevateHelper?: boolean;
    allowToChangeInstallationDirectory?: boolean;
    createDesktopShortcut?: boolean;
    deleteAppDataOnUninstall?: boolean;
  };
};

// eslint-disable-next-line @typescript-eslint/no-require-imports
const winManifest = require("../scripts/verify-win-manifest.cjs") as {
  extractPeManifestXml: (buffer: Buffer) => string | null;
  parseRequestedExecutionLevel: (manifestXml: string) => string | null;
  findUnpackedWinExecutable: (releaseDir: string, arch?: string, executableName?: string) => string | null;
  verifyWinExecutableManifest: (exePath: string, expectedLevel?: string) => string;
  verifyWinManifest: (releaseDir: string, arch?: string, expectedLevel?: string) => string;
};

/** Builds a minimal valid PE32 or PE32+ binary containing a single RT_MANIFEST resource. */
function buildSyntheticPeWithManifest(manifestXml: string | null, pe64 = true): Buffer {
  const peOffset = 0x80;
  const optSize = pe64 ? 0xf0 : 0xe0;
  const sectionTableOffset = peOffset + 4 + 20 + optSize;
  const rsrcFileOffset = 0x200;
  const rsrcRva = 0x2000;

  const manifestBytes = manifestXml !== null ? Buffer.from(manifestXml, "utf8") : Buffer.alloc(0);
  // 3 directory levels (24 bytes each) + 1 data entry (16 bytes) = 88 bytes before manifest payload.
  const level1Offset = 0;
  const level2Offset = 24;
  const level3Offset = 48;
  const dataEntryOffset = 72;
  const payloadOffset = 88;
  const rsrcSize = manifestXml !== null ? payloadOffset + manifestBytes.length : 0;

  const totalSize = Math.max(sectionTableOffset + 40, rsrcFileOffset + Math.max(rsrcSize, 16));
  const buf = Buffer.alloc(totalSize);

  // DOS header
  buf.writeUInt16LE(0x5a4d, 0);
  buf.writeUInt32LE(peOffset, 0x3c);

  // PE signature and COFF header
  buf.writeUInt32LE(0x00004550, peOffset);
  const coffOffset = peOffset + 4;
  buf.writeUInt16LE(1, coffOffset + 2); // NumberOfSections
  buf.writeUInt16LE(optSize, coffOffset + 16); // SizeOfOptionalHeader

  // Optional header
  const optOffset = coffOffset + 20;
  buf.writeUInt16LE(pe64 ? 0x20b : 0x10b, optOffset);
  const numRvaOffset = pe64 ? optOffset + 108 : optOffset + 92;
  const dataDirOffset = pe64 ? optOffset + 112 : optOffset + 96;
  buf.writeUInt32LE(16, numRvaOffset);
  if (manifestXml !== null) {
    buf.writeUInt32LE(rsrcRva, dataDirOffset + 16);
    buf.writeUInt32LE(rsrcSize, dataDirOffset + 20);
  }

  // .rsrc section header
  buf.write(".rsrc", sectionTableOffset, "ascii");
  buf.writeUInt32LE(Math.max(rsrcSize, 16), sectionTableOffset + 8); // VirtualSize
  buf.writeUInt32LE(rsrcRva, sectionTableOffset + 12); // VirtualAddress
  buf.writeUInt32LE(Math.max(rsrcSize, 16), sectionTableOffset + 16); // SizeOfRawData
  buf.writeUInt32LE(rsrcFileOffset, sectionTableOffset + 20); // PointerToRawData

  if (manifestXml !== null) {
    // Level 1: Type = RT_MANIFEST (24)
    buf.writeUInt16LE(0, rsrcFileOffset + level1Offset + 12);
    buf.writeUInt16LE(1, rsrcFileOffset + level1Offset + 14);
    buf.writeUInt32LE(24, rsrcFileOffset + level1Offset + 16);
    buf.writeUInt32LE((0x80000000 | level2Offset) >>> 0, rsrcFileOffset + level1Offset + 20);

    // Level 2: ID = CREATEPROCESS_MANIFEST_RESOURCE_ID (1)
    buf.writeUInt16LE(0, rsrcFileOffset + level2Offset + 12);
    buf.writeUInt16LE(1, rsrcFileOffset + level2Offset + 14);
    buf.writeUInt32LE(1, rsrcFileOffset + level2Offset + 16);
    buf.writeUInt32LE((0x80000000 | level3Offset) >>> 0, rsrcFileOffset + level2Offset + 20);

    // Level 3: Language = en-US (1033)
    buf.writeUInt16LE(0, rsrcFileOffset + level3Offset + 12);
    buf.writeUInt16LE(1, rsrcFileOffset + level3Offset + 14);
    buf.writeUInt32LE(1033, rsrcFileOffset + level3Offset + 16);
    buf.writeUInt32LE(dataEntryOffset, rsrcFileOffset + level3Offset + 20);

    // Data entry
    buf.writeUInt32LE(rsrcRva + payloadOffset, rsrcFileOffset + dataEntryOffset);
    buf.writeUInt32LE(manifestBytes.length, rsrcFileOffset + dataEntryOffset + 4);

    manifestBytes.copy(buf, rsrcFileOffset + payloadOffset);
  }

  return buf;
}

describe("Windows packaging configuration", () => {
  it("configures requireAdministrator and elevated per-machine NSIS packaging", () => {
    expect(builderConfig.win?.requestedExecutionLevel).toBe("requireAdministrator");
    expect(builderConfig.nsis?.perMachine).toBe(true);
    expect(builderConfig.nsis?.packElevateHelper).toBe(true);
    expect(builderConfig.nsis?.oneClick).toBe(false);
    expect(builderConfig.nsis?.allowToChangeInstallationDirectory).toBe(true);
  });
});

describe("verify-win-manifest", () => {
  const adminManifest =
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>' +
    '<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">' +
    '<trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>' +
    '<requestedExecutionLevel level="requireAdministrator" uiAccess="false"/>' +
    "</requestedPrivileges></security></trustInfo></assembly>";

  const invokerManifest = adminManifest.replace("requireAdministrator", "asInvoker");

  it("extracts RT_MANIFEST XML from PE32+ and PE32 executables and strips UTF-8 BOM", () => {
    const pe64 = buildSyntheticPeWithManifest(`\uFEFF${adminManifest}`, true);
    const pe32 = buildSyntheticPeWithManifest(adminManifest, false);

    expect(winManifest.extractPeManifestXml(pe64)).toBe(adminManifest);
    expect(winManifest.extractPeManifestXml(pe32)).toBe(adminManifest);
    expect(winManifest.parseRequestedExecutionLevel(adminManifest)).toBe("requireAdministrator");
    expect(
      winManifest.parseRequestedExecutionLevel(
        `<!-- <requestedExecutionLevel level="asInvoker"/> -->${adminManifest}`,
      ),
    ).toBe("requireAdministrator");
  });

  it("verifies unpacked Windows executables in releaseDir", () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-win-manifest-"));
    try {
      const unpacked = path.join(dir, "win-unpacked");
      fs.mkdirSync(unpacked, { recursive: true });
      const exePath = path.join(unpacked, "PodGents.exe");
      fs.writeFileSync(exePath, buildSyntheticPeWithManifest(adminManifest, true));

      expect(winManifest.findUnpackedWinExecutable(dir, "x64")).toBe(exePath);
      expect(winManifest.verifyWinManifest(dir, "x64")).toBe("requireAdministrator");
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });

  it("rejects executables whose manifest stays at asInvoker or lacks RT_MANIFEST", () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "podgents-win-manifest-fail-"));
    try {
      const invokerExe = path.join(dir, "invoker.exe");
      fs.writeFileSync(invokerExe, buildSyntheticPeWithManifest(invokerManifest, true));
      expect(() => winManifest.verifyWinExecutableManifest(invokerExe)).toThrow(
        /must be "requireAdministrator", got "asInvoker"/,
      );

      const noManifestExe = path.join(dir, "no-manifest.exe");
      fs.writeFileSync(noManifestExe, buildSyntheticPeWithManifest(null, true));
      expect(() => winManifest.verifyWinExecutableManifest(noManifestExe)).toThrow(
        /missing an embedded RT_MANIFEST/,
      );
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });
});
