const fs = require("node:fs");
const path = require("node:path");

const DOS_MAGIC = 0x5a4d;
const PE_SIGNATURE = 0x00004550;
const PE32_MAGIC = 0x10b;
const PE32_PLUS_MAGIC = 0x20b;
const RESOURCE_DATA_DIR_INDEX = 2;
const RT_MANIFEST = 24;
const CREATEPROCESS_MANIFEST_ID = 1;

/**
 * Extracts the embedded RT_MANIFEST (type 24, id 1) XML from a PE32 or PE32+ executable buffer.
 * Returns null if the buffer is not a valid PE image or does not contain a process manifest.
 */
function extractPeManifestXml(buffer) {
  if (!Buffer.isBuffer(buffer) || buffer.length < 64) return null;
  if (buffer.readUInt16LE(0) !== DOS_MAGIC) return null;

  const peOffset = buffer.readUInt32LE(0x3c);
  if (peOffset + 24 > buffer.length) return null;
  if (buffer.readUInt32LE(peOffset) !== PE_SIGNATURE) return null;

  const coffOffset = peOffset + 4;
  const numberOfSections = buffer.readUInt16LE(coffOffset + 2);
  const sizeOfOptionalHeader = buffer.readUInt16LE(coffOffset + 16);
  const optOffset = coffOffset + 20;
  if (optOffset + sizeOfOptionalHeader > buffer.length || sizeOfOptionalHeader < 2) return null;

  const optMagic = buffer.readUInt16LE(optOffset);
  let dataDirOffset;
  let numberOfRvaAndSizesOffset;
  if (optMagic === PE32_MAGIC) {
    numberOfRvaAndSizesOffset = optOffset + 92;
    dataDirOffset = optOffset + 96;
  } else if (optMagic === PE32_PLUS_MAGIC) {
    numberOfRvaAndSizesOffset = optOffset + 108;
    dataDirOffset = optOffset + 112;
  } else {
    return null;
  }

  const rsrcDirEntryOffset = dataDirOffset + RESOURCE_DATA_DIR_INDEX * 8;
  if (rsrcDirEntryOffset + 8 > optOffset + sizeOfOptionalHeader) return null;
  const numberOfRvaAndSizes = buffer.readUInt32LE(numberOfRvaAndSizesOffset);
  if (numberOfRvaAndSizes <= RESOURCE_DATA_DIR_INDEX) return null;

  const rsrcRva = buffer.readUInt32LE(rsrcDirEntryOffset);
  const rsrcSize = buffer.readUInt32LE(rsrcDirEntryOffset + 4);
  if (rsrcRva === 0 || rsrcSize === 0) return null;

  const sectionTableOffset = optOffset + sizeOfOptionalHeader;
  if (sectionTableOffset + numberOfSections * 40 > buffer.length) return null;

  const sections = [];
  for (let i = 0; i < numberOfSections; i += 1) {
    const off = sectionTableOffset + i * 40;
    sections.push({
      virtualSize: buffer.readUInt32LE(off + 8),
      virtualAddress: buffer.readUInt32LE(off + 12),
      sizeOfRawData: buffer.readUInt32LE(off + 16),
      pointerToRawData: buffer.readUInt32LE(off + 20),
    });
  }

  const rvaToFileOffset = (rva) => {
    for (const section of sections) {
      const span = Math.max(section.virtualSize, section.sizeOfRawData);
      if (rva >= section.virtualAddress && rva < section.virtualAddress + span) {
        const delta = rva - section.virtualAddress;
        if (delta >= section.sizeOfRawData) return -1;
        return section.pointerToRawData + delta;
      }
    }
    return -1;
  };

  const rsrcFileOffset = rvaToFileOffset(rsrcRva);
  if (rsrcFileOffset < 0 || rsrcFileOffset + 16 > buffer.length) return null;

  const readDirEntries = (dirOffset) => {
    if (dirOffset < 0 || dirOffset + 16 > buffer.length) return [];
    const namedCount = buffer.readUInt16LE(dirOffset + 12);
    const idCount = buffer.readUInt16LE(dirOffset + 14);
    const total = namedCount + idCount;
    const entries = [];
    for (let i = 0; i < total; i += 1) {
      const entryOffset = dirOffset + 16 + i * 8;
      if (entryOffset + 8 > buffer.length) break;
      const nameOrId = buffer.readUInt32LE(entryOffset);
      const dataOrSubdir = buffer.readUInt32LE(entryOffset + 4);
      entries.push({
        isNamed: i < namedCount,
        nameOrId,
        isSubdir: (dataOrSubdir & 0x80000000) !== 0,
        offsetFromRsrc: dataOrSubdir & 0x7fffffff,
      });
    }
    return entries;
  };

  const typeEntry = readDirEntries(rsrcFileOffset).find(
    (entry) => !entry.isNamed && entry.nameOrId === RT_MANIFEST && entry.isSubdir,
  );
  if (!typeEntry) return null;

  const idEntry = readDirEntries(rsrcFileOffset + typeEntry.offsetFromRsrc).find(
    (entry) => !entry.isNamed && entry.nameOrId === CREATEPROCESS_MANIFEST_ID && entry.isSubdir,
  );
  if (!idEntry) return null;

  const langEntry = readDirEntries(rsrcFileOffset + idEntry.offsetFromRsrc).find(
    (entry) => !entry.isSubdir,
  );
  if (!langEntry) return null;

  const dataEntryOffset = rsrcFileOffset + langEntry.offsetFromRsrc;
  if (dataEntryOffset + 16 > buffer.length) return null;
  const dataRva = buffer.readUInt32LE(dataEntryOffset);
  const dataSize = buffer.readUInt32LE(dataEntryOffset + 4);
  if (dataSize === 0) return null;

  const dataFileOffset = rvaToFileOffset(dataRva);
  if (dataFileOffset < 0 || dataFileOffset + dataSize > buffer.length) return null;

  return buffer
    .subarray(dataFileOffset, dataFileOffset + dataSize)
    .toString("utf8")
    .replace(/^\uFEFF/, "");
}

/** Parses the requestedExecutionLevel level attribute from a Windows application manifest XML. */
function parseRequestedExecutionLevel(manifestXml) {
  if (typeof manifestXml !== "string") return null;
  const stripped = manifestXml.replace(/<!--[\s\S]*?-->/g, "");
  const match = /<requestedExecutionLevel\b[^>]*\blevel\s*=\s*(?:"([^"]+)"|'([^']+)')/i.exec(
    stripped,
  );
  return match?.[1] ?? match?.[2] ?? null;
}

/** Locates the unpacked Windows executable produced by electron-builder inside releaseDir. */
function findUnpackedWinExecutable(releaseDir, arch, executableName = "PodGents.exe") {
  const candidates = [
    path.join(releaseDir, "win-unpacked", executableName),
    ...(arch ? [path.join(releaseDir, `win-${arch}-unpacked`, executableName)] : []),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate;
  }
  return null;
}

/** Verifies that a Windows executable embeds the expected UAC requestedExecutionLevel. */
function verifyWinExecutableManifest(exePath, expectedLevel = "requireAdministrator") {
  if (!fs.existsSync(exePath)) {
    throw new Error(`missing Windows executable: ${exePath}`);
  }
  const xml = extractPeManifestXml(fs.readFileSync(exePath));
  if (!xml) {
    throw new Error(`Windows executable is missing an embedded RT_MANIFEST: ${exePath}`);
  }
  const actualLevel = parseRequestedExecutionLevel(xml);
  if (actualLevel !== expectedLevel) {
    throw new Error(
      `Windows executable requestedExecutionLevel must be "${expectedLevel}", got "${actualLevel ?? "missing"}" (${exePath})`,
    );
  }
  return actualLevel;
}

/** Verifies the packaged Windows app manifest in releaseDir after electron-builder runs. */
function verifyWinManifest(releaseDir, arch, expectedLevel = "requireAdministrator") {
  const exePath = findUnpackedWinExecutable(releaseDir, arch);
  if (!exePath) {
    throw new Error(`missing unpacked Windows executable in ${releaseDir}`);
  }
  return verifyWinExecutableManifest(exePath, expectedLevel);
}

module.exports = {
  extractPeManifestXml,
  parseRequestedExecutionLevel,
  findUnpackedWinExecutable,
  verifyWinExecutableManifest,
  verifyWinManifest,
};
