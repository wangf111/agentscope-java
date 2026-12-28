import React, { useMemo } from "react";

// Pure-TypeScript offline QR Code generator (ISO/IEC 18004, Byte mode, ECC Level L, Versions 1..10)
// Zero external network calls and zero third-party runtime dependencies.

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
  for (let i = 255; i < 512; i++) GF_EXP[i] = GF_EXP[i - 255];
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(ecLen: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < ecLen; i++) {
    const next = new Uint8Array(poly.length + 1);
    const factor = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], factor);
    }
    poly = next;
  }
  return poly;
}

function rsCompute(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGeneratorPoly(ecLen);
  const res = new Uint8Array(ecLen);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ res[0];
    res.copyWithin(0, 1);
    res[ecLen - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecLen; j++) {
        res[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return res;
}

// Version specs for ECC Level L: [totalCodewords, ecPerBlock, blocksG1, dataG1, blocksG2, dataG2, alignCenters]
const VERSION_SPECS: Array<[number, number, number, number, number, number, number[]]> = [
  [0, 0, 0, 0, 0, 0, []],
  [26, 7, 1, 19, 0, 0, []],
  [44, 10, 1, 34, 0, 0, [6, 18]],
  [70, 15, 1, 55, 0, 0, [6, 22]],
  [100, 20, 1, 80, 0, 0, [6, 26]],
  [134, 26, 1, 108, 0, 0, [6, 30]],
  [172, 18, 2, 68, 0, 0, [6, 34]],
  [196, 20, 2, 78, 0, 0, [6, 22, 38]],
  [242, 24, 2, 97, 0, 0, [6, 24, 42]],
  [292, 30, 2, 116, 0, 0, [6, 26, 46]],
  [346, 18, 2, 68, 2, 69, [6, 28, 50]],
];

function encodeQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  let ver = 1;
  while (ver <= 10) {
    const [, , b1, d1, b2, d2] = VERSION_SPECS[ver];
    const capBytes = b1 * d1 + b2 * d2 - (ver < 10 ? 2 : 3);
    if (bytes.length <= capBytes) break;
    ver++;
  }
  if (ver > 10) ver = 10;
  const [, ecLen, b1, d1, b2, d2, align] = VERSION_SPECS[ver];
  const totalData = b1 * d1 + b2 * d2;

  // Build bit buffer (Byte mode = 0100)
  const bits: number[] = [];
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) bits.push((val >> i) & 1);
  };
  pushBits(0b0100, 4);
  pushBits(Math.min(bytes.length, totalData - 3), ver < 10 ? 8 : 16);
  const maxBytes = Math.min(bytes.length, totalData - (ver < 10 ? 2 : 3));
  for (let i = 0; i < maxBytes; i++) pushBits(bytes[i], 8);
  const maxBits = totalData * 8;
  for (let i = 0; i < 4 && bits.length < maxBits; i++) bits.push(0);
  while (bits.length % 8 !== 0) bits.push(0);
  const dataCW = new Uint8Array(totalData);
  for (let i = 0; i < bits.length / 8; i++) {
    let v = 0;
    for (let b = 0; b < 8; b++) v = (v << 1) | bits[i * 8 + b];
    dataCW[i] = v;
  }
  const padBytes = [0xec, 0x11];
  for (let i = bits.length / 8, p = 0; i < totalData; i++, p ^= 1) {
    dataCW[i] = padBytes[p];
  }

  // Split into RS blocks & interleave
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;
  for (let i = 0; i < b1; i++) {
    const blk = dataCW.slice(offset, offset + d1);
    offset += d1;
    dataBlocks.push(blk);
    ecBlocks.push(rsCompute(blk, ecLen));
  }
  for (let i = 0; i < b2; i++) {
    const blk = dataCW.slice(offset, offset + d2);
    offset += d2;
    dataBlocks.push(blk);
    ecBlocks.push(rsCompute(blk, ecLen));
  }

  const finalBits: number[] = [];
  const maxD = Math.max(d1, d2);
  for (let i = 0; i < maxD; i++) {
    for (const blk of dataBlocks) {
      if (i < blk.length) {
        for (let b = 7; b >= 0; b--) finalBits.push((blk[i] >> b) & 1);
      }
    }
  }
  for (let i = 0; i < ecLen; i++) {
    for (const blk of ecBlocks) {
      for (let b = 7; b >= 0; b--) finalBits.push((blk[i] >> b) & 1);
    }
  }

  const size = ver * 4 + 17;
  const mat: boolean[][] = Array.from({ length: size }, () => Array(size).fill(false));
  const reserved: boolean[][] = Array.from({ length: size }, () => Array(size).fill(false));

  const setMod = (r: number, c: number, val: boolean) => {
    if (r >= 0 && r < size && c >= 0 && c < size) {
      mat[r][c] = val;
      reserved[r][c] = true;
    }
  };

  const drawFinder = (r0: number, c0: number) => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const r = r0 + dr;
        const c = c0 + dc;
        if (r < 0 || r >= size || c < 0 || c >= size) continue;
        const inOuter = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        const dark =
          inOuter &&
          (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4));
        setMod(r, c, dark);
      }
    }
  };
  drawFinder(0, 0);
  drawFinder(0, size - 7);
  drawFinder(size - 7, 0);

  // Timing patterns
  for (let i = 8; i < size - 8; i++) {
    setMod(6, i, i % 2 === 0);
    setMod(i, 6, i % 2 === 0);
  }
  // Dark module
  setMod(size - 8, 8, true);

  // Alignment patterns
  for (const r0 of align) {
    for (const c0 of align) {
      // Skip only alignment centers that overlap a finder pattern.
      // Timing modules on row 6 / column 6 are reserved, but version 7+
      // still needs the alignment patterns centered on those timing lines.
      if ((r0 === 6 && c0 === 6) || (r0 === 6 && c0 === size - 7) || (r0 === size - 7 && c0 === 6)) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dark = Math.abs(dr) === 2 || Math.abs(dc) === 2 || (dr === 0 && dc === 0);
          setMod(r0 + dr, c0 + dc, dark);
        }
      }
    }
  }

  // Reserve format info areas (ECC L = 01, Mask 0 = 000 -> format bits 111011111000100)
  const fmtBits = 0b111011111000100;
  for (let i = 0; i <= 5; i++) setMod(8, i, ((fmtBits >> (14 - i)) & 1) === 1);
  setMod(8, 7, ((fmtBits >> 8) & 1) === 1);
  setMod(8, 8, ((fmtBits >> 7) & 1) === 1);
  setMod(7, 8, ((fmtBits >> 6) & 1) === 1);
  for (let i = 0; i <= 5; i++) setMod(5 - i, 8, ((fmtBits >> (5 - i)) & 1) === 1);
  for (let i = 0; i <= 7; i++) setMod(8, size - 1 - i, ((fmtBits >> i) & 1) === 1);
  for (let i = 0; i <= 6; i++) setMod(size - 7 + i, 8, ((fmtBits >> (14 - i)) & 1) === 1);

  // Version info for ver >= 7
  if (ver >= 7) {
    let rem = ver;
    for (let i = 0; i < 12; i++) rem = (rem << 1) ^ (((rem >> 11) & 1) * 0x1f25);
    const vBits = (ver << 12) | rem;
    for (let i = 0; i < 18; i++) {
      const bit = ((vBits >> i) & 1) === 1;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      setMod(a, b, bit);
      setMod(b, a, bit);
    }
  }

  // Place data bits (mask 0: (r + c) % 2 === 0)
  let bitIdx = 0;
  let upward = true;
  for (let col = size - 1; col >= 1; col -= 2) {
    if (col === 6) col--;
    for (let step = 0; step < size; step++) {
      const row = upward ? size - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = col - dc;
        if (reserved[row][c]) continue;
        const bit = bitIdx < finalBits.length ? finalBits[bitIdx++] === 1 : false;
        mat[row][c] = (row + c) % 2 === 0 ? !bit : bit;
      }
    }
    upward = !upward;
  }

  return mat;
}

export function QrCodeSvg({ value, label = "扫码授权二维码" }: { value: string; label?: string }) {
  const { size, pathD } = useMemo(() => {
    const matrix = encodeQrMatrix(value || "https://login.dingtalk.com");
    const n = matrix.length;
    const quiet = 4;
    const total = n + quiet * 2;
    const parts: string[] = [];
    for (let r = 0; r < n; r++) {
      for (let c = 0; c < n; c++) {
        if (matrix[r][c]) {
          parts.push("M" + (c + quiet) + " " + (r + quiet) + "h1v1h-1z");
        }
      }
    }
    return { size: total, pathD: parts.join("") };
  }, [value]);

  return (
    <svg
      className="cc-dws-qr-svg"
      viewBox={"0 0 " + size + " " + size}
      role="img"
      aria-label={label}
      shapeRendering="crispEdges"
    >
      <rect width={size} height={size} fill="#ffffff" />
      <path d={pathD} fill="#1d1d1f" />
    </svg>
  );
}
