import { useMemo } from "react";

/**
 * Pure TypeScript ISO/IEC 18004 Byte-mode QR Code encoder (Versions 1-10, ECC Level M)
 * rendered directly as crisp vector SVG without third-party dependencies or external requests.
 */

interface VersionSpec {
  version: number;
  size: number;
  ecPerBlock: number;
  blocks: Array<{ count: number; dataCodewords: number }>;
  alignments: number[];
  versionBits?: number;
}

const VERSIONS_M: VersionSpec[] = [
  { version: 1, size: 21, ecPerBlock: 10, blocks: [{ count: 1, dataCodewords: 16 }], alignments: [] },
  { version: 2, size: 25, ecPerBlock: 16, blocks: [{ count: 1, dataCodewords: 28 }], alignments: [6, 18] },
  { version: 3, size: 29, ecPerBlock: 26, blocks: [{ count: 1, dataCodewords: 44 }], alignments: [6, 22] },
  { version: 4, size: 33, ecPerBlock: 18, blocks: [{ count: 2, dataCodewords: 32 }], alignments: [6, 26] },
  { version: 5, size: 37, ecPerBlock: 24, blocks: [{ count: 2, dataCodewords: 43 }], alignments: [6, 30] },
  { version: 6, size: 41, ecPerBlock: 16, blocks: [{ count: 4, dataCodewords: 27 }], alignments: [6, 34] },
  { version: 7, size: 45, ecPerBlock: 18, blocks: [{ count: 4, dataCodewords: 31 }], alignments: [6, 22, 38], versionBits: 0x07c94 },
  { version: 8, size: 49, ecPerBlock: 22, blocks: [{ count: 2, dataCodewords: 38 }, { count: 2, dataCodewords: 39 }], alignments: [6, 24, 42], versionBits: 0x085bc },
  { version: 9, size: 53, ecPerBlock: 22, blocks: [{ count: 3, dataCodewords: 36 }, { count: 2, dataCodewords: 37 }], alignments: [6, 26, 46], versionBits: 0x09a99 },
  { version: 10, size: 57, ecPerBlock: 26, blocks: [{ count: 4, dataCodewords: 43 }, { count: 1, dataCodewords: 44 }], alignments: [6, 28, 50], versionBits: 0x0a4d3 },
];

// Precomputed 15-bit format strings for ECC level M (00) and masks 0..7 (BCH(15,5) XOR 0x5412).
const FORMAT_M = [0x5412, 0x5125, 0x5e7c, 0x5b4b, 0x45f9, 0x40ce, 0x4f97, 0x4aa0];

const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) GF_EXP[i] = GF_EXP[i - 255] ?? 0;
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[(GF_LOG[a] ?? 0) + (GF_LOG[b] ?? 0)] ?? 0;
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const root = GF_EXP[i] ?? 0;
    for (let j = 0; j < poly.length; j++) {
      const coeff = poly[j] ?? 0;
      next[j] = (next[j] ?? 0) ^ coeff;
      next[j + 1] = (next[j + 1] ?? 0) ^ gfMul(coeff, root);
    }
    poly = next;
  }
  return poly;
}

function rsCompute(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGeneratorPoly(ecLen);
  const rem = new Uint8Array(ecLen);
  for (let i = 0; i < data.length; i++) {
    const factor = (data[i] ?? 0) ^ (rem[0] ?? 0);
    rem.copyWithin(0, 1);
    rem[ecLen - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecLen; j++) {
        rem[j] = (rem[j] ?? 0) ^ gfMul(gen[j + 1] ?? 0, factor);
      }
    }
  }
  return rem;
}

function totalDataCodewords(spec: VersionSpec): number {
  return spec.blocks.reduce((sum, b) => sum + b.count * b.dataCodewords, 0);
}

/** Encodes arbitrary UTF-8 text into a boolean QR module matrix (true = dark module). */
export function encodeQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  const spec = VERSIONS_M.find((v) => {
    const lenBits = v.version <= 9 ? 8 : 16;
    const totalBits = totalDataCodewords(v) * 8;
    return 4 + lenBits + bytes.length * 8 <= totalBits;
  });
  if (!spec) {
    throw new Error("QR payload exceeds version 10 capacity");
  }

  const dataCap = totalDataCodewords(spec);
  const bitBuf: number[] = [];
  const pushBits = (val: number, count: number) => {
    for (let i = count - 1; i >= 0; i--) bitBuf.push((val >>> i) & 1);
  };

  // Byte mode indicator (0100) + length + payload bytes.
  pushBits(0b0100, 4);
  pushBits(bytes.length, spec.version <= 9 ? 8 : 16);
  for (const b of bytes) pushBits(b, 8);

  const maxBits = dataCap * 8;
  const terminator = Math.min(4, maxBits - bitBuf.length);
  for (let i = 0; i < terminator; i++) bitBuf.push(0);
  while (bitBuf.length % 8 !== 0) bitBuf.push(0);

  const dataWords = new Uint8Array(dataCap);
  let byteIdx = 0;
  for (let i = 0; i < bitBuf.length; i += 8) {
    let val = 0;
    for (let b = 0; b < 8; b++) val = (val << 1) | (bitBuf[i + b] ?? 0);
    dataWords[byteIdx++] = val;
  }
  const pads = [0xec, 0x11];
  for (let padIdx = 0; byteIdx < dataCap; padIdx++) {
    dataWords[byteIdx++] = pads[padIdx & 1] ?? 0xec;
  }

  // Split into RS blocks and interleave data + error-correction codewords.
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;
  for (const grp of spec.blocks) {
    for (let c = 0; c < grp.count; c++) {
      const slice = dataWords.slice(offset, offset + grp.dataCodewords);
      offset += grp.dataCodewords;
      dataBlocks.push(slice);
      ecBlocks.push(rsCompute(slice, spec.ecPerBlock));
    }
  }

  const interleaved: number[] = [];
  const maxDataLen = Math.max(...dataBlocks.map((b) => b.length));
  for (let i = 0; i < maxDataLen; i++) {
    for (const blk of dataBlocks) {
      if (i < blk.length) interleaved.push(blk[i] ?? 0);
    }
  }
  for (let i = 0; i < spec.ecPerBlock; i++) {
    for (const blk of ecBlocks) {
      interleaved.push(blk[i] ?? 0);
    }
  }

  const size = spec.size;
  const grid: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));
  const reserved: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));

  const setCell = (m: boolean[][], r: number, c: number, v: boolean) => {
    const row = m[r];
    if (row) row[c] = v;
  };
  const getCell = (m: boolean[][], r: number, c: number): boolean => m[r]?.[c] ?? false;

  const setFixed = (r: number, c: number, dark: boolean) => {
    if (r < 0 || c < 0 || r >= size || c >= size) return;
    setCell(grid, r, c, dark);
    setCell(reserved, r, c, true);
  };

  // Finder patterns + separators.
  const placeFinder = (top: number, left: number) => {
    for (let r = -1; r <= 7; r++) {
      for (let c = -1; c <= 7; c++) {
        const rr = top + r;
        const cc = left + c;
        if (rr < 0 || cc < 0 || rr >= size || cc >= size) continue;
        const inBorder = r === 0 || r === 6 || c === 0 || c === 6;
        const inCenter = r >= 2 && r <= 4 && c >= 2 && c <= 4;
        const inBounds = r >= 0 && r <= 6 && c >= 0 && c <= 6;
        setFixed(rr, cc, inBounds && (inBorder || inCenter));
      }
    }
  };
  placeFinder(0, 0);
  placeFinder(0, size - 7);
  placeFinder(size - 7, 0);

  // Alignment patterns.
  for (const r of spec.alignments) {
    for (const c of spec.alignments) {
      if (getCell(reserved, r, c)) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dist = Math.max(Math.abs(dr), Math.abs(dc));
          setFixed(r + dr, c + dc, dist === 0 || dist === 2);
        }
      }
    }
  }

  // Timing patterns.
  for (let i = 8; i < size - 8; i++) {
    if (!getCell(reserved, 6, i)) setFixed(6, i, i % 2 === 0);
    if (!getCell(reserved, i, 6)) setFixed(i, 6, i % 2 === 0);
  }

  // Dark module and format reserve areas.
  setFixed(size - 8, 8, true);
  for (let i = 0; i < 9; i++) {
    if (!getCell(reserved, 8, i)) setCell(reserved, 8, i, true);
    if (!getCell(reserved, i, 8)) setCell(reserved, i, 8, true);
  }
  for (let i = 0; i < 8; i++) {
    setCell(reserved, 8, size - 1 - i, true);
    setCell(reserved, size - 1 - i, 8, true);
  }

  // Version info blocks for versions 7..10.
  if (spec.versionBits !== undefined) {
    for (let i = 0; i < 18; i++) {
      const bit = ((spec.versionBits >>> i) & 1) === 1;
      const r = Math.floor(i / 3);
      const c = size - 11 + (i % 3);
      setFixed(r, c, bit);
      setFixed(c, r, bit);
    }
  }

  // Place data bits in upward/downward two-column zigzag.
  let bitPos = 0;
  const totalBits = interleaved.length * 8;
  let upward = true;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let step = 0; step < size; step++) {
      const r = upward ? size - 1 - step : step;
      for (let dx = 0; dx < 2; dx++) {
        const c = right - dx;
        if (getCell(reserved, r, c)) continue;
        let bit = false;
        if (bitPos < totalBits) {
          bit = (((interleaved[bitPos >>> 3] ?? 0) >>> (7 - (bitPos & 7))) & 1) === 1;
        }
        bitPos++;
        setCell(grid, r, c, bit);
      }
    }
    upward = !upward;
  }

  // Pick the lowest-penalty data mask (0..7) and write format bits.
  let bestScore = Number.POSITIVE_INFINITY;
  let bestGrid: boolean[][] = grid;

  for (let mask = 0; mask < 8; mask++) {
    const candidate = grid.map((row, r) =>
      row.map((val, c) => (getCell(reserved, r, c) ? val : val !== maskBit(mask, r, c))),
    );
    writeFormat(candidate, FORMAT_M[mask] ?? 0);
    const score = penaltyScore(candidate);
    if (score < bestScore) {
      bestScore = score;
      bestGrid = candidate;
    }
  }
  return bestGrid;
}

function maskBit(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0: return (r + c) % 2 === 0;
    case 1: return r % 2 === 0;
    case 2: return c % 3 === 0;
    case 3: return (r + c) % 3 === 0;
    case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5: return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6: return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    default: return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
  }
}

function writeFormat(grid: boolean[][], format: number) {
  const size = grid.length;
  const set = (r: number, c: number, v: boolean) => {
    const row = grid[r];
    if (row) row[c] = v;
  };
  const bit = (i: number) => ((format >>> i) & 1) === 1;
  // Around top-left finder.
  for (let i = 0; i <= 5; i++) set(8, i, bit(14 - i));
  set(8, 7, bit(8));
  set(8, 8, bit(7));
  set(7, 8, bit(6));
  for (let i = 0; i <= 5; i++) set(5 - i, 8, bit(5 - i));
  // Top-right and bottom-left copies.
  for (let i = 0; i <= 7; i++) set(8, size - 1 - i, bit(i));
  for (let i = 0; i <= 6; i++) set(size - 1 - i, 8, bit(14 - i));
}

function penaltyScore(grid: boolean[][]): number {
  const n = grid.length;
  const at = (r: number, c: number) => grid[r]?.[c] ?? false;
  let score = 0;
  for (let r = 0; r < n; r++) {
    let run = 1;
    for (let c = 1; c < n; c++) {
      if (at(r, c) === at(r, c - 1)) run++;
      else {
        if (run >= 5) score += 3 + (run - 5);
        run = 1;
      }
    }
    if (run >= 5) score += 3 + (run - 5);
  }
  for (let c = 0; c < n; c++) {
    let run = 1;
    for (let r = 1; r < n; r++) {
      if (at(r, c) === at(r - 1, c)) run++;
      else {
        if (run >= 5) score += 3 + (run - 5);
        run = 1;
      }
    }
    if (run >= 5) score += 3 + (run - 5);
  }
  for (let r = 0; r < n - 1; r++) {
    for (let c = 0; c < n - 1; c++) {
      const v = at(r, c);
      if (v === at(r, c + 1) && v === at(r + 1, c) && v === at(r + 1, c + 1)) score += 3;
    }
  }
  return score;
}

export function QrCodeSvg({
  value,
  size = 192,
  label,
  className,
}: {
  value: string;
  size?: number;
  label?: string;
  className?: string;
}) {
  const { modules, path } = useMemo(() => {
    try {
      const matrix = encodeQrMatrix(value);
      const quiet = 3;
      const dim = matrix.length + quiet * 2;
      const parts: string[] = [];
      for (let r = 0; r < matrix.length; r++) {
        const row = matrix[r];
        if (!row) continue;
        for (let c = 0; c < row.length; c++) {
          if (row[c]) {
            parts.push(`M${c + quiet},${r + quiet}h1v1h-1z`);
          }
        }
      }
      return { modules: dim, path: parts.join("") };
    } catch {
      return { modules: 0, path: "" };
    }
  }, [value]);

  if (!modules || !path) return null;

  return (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${modules} ${modules}`}
      shapeRendering="crispEdges"
      role="img"
      aria-label={label ?? "QR code"}
      className={className}
    >
      <rect width={modules} height={modules} fill="#FFFFFF" rx={1} />
      <path d={path} fill="#111827" />
    </svg>
  );
}
