// 零依赖 ISO/IEC 18004 二维码（Byte 模式，纠错等级 L，支持版本 1–12，最大 367 字节 UTF-8）
// 供 Web 设置页生成鸿蒙客户端扫码配对二维码（guizhi://connect?...），不引入外部 npm 依赖。

const EC_CODEWORDS_L: readonly number[] = [
  0, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24,
];
const NUM_BLOCKS_L: readonly number[] = [
  0, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4,
];
const ALIGNMENT_PATTERNS: readonly (readonly number[])[] = [
  [],
  [],
  [6, 18],
  [6, 22],
  [6, 26],
  [6, 30],
  [6, 34],
  [6, 22, 38],
  [6, 24, 42],
  [6, 26, 46],
  [6, 28, 50],
  [6, 30, 54],
  [6, 32, 58],
];

// 总码字数（数据 + 纠错）
function totalCodewords(version: number): number {
  const size = version * 4 + 17;
  let totalModules = size * size - 3 * 64 - 2 * (size - 16) - 31;
  if (version >= 7) totalModules -= 36;
  const pos = ALIGNMENT_PATTERNS[version];
  if (pos.length > 0) {
    const count = pos.length * pos.length - 3;
    totalModules -= count * 25;
    totalModules += (pos.length - 2) * 2 * 5;
  }
  return Math.floor(totalModules / 8);
}

function dataCodewordsCapacity(version: number): number {
  return totalCodewords(version) - EC_CODEWORDS_L[version] * NUM_BLOCKS_L[version];
}

function gfMul(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z;
}

function rsGeneratorPoly(degree: number): Uint8Array {
  const poly = new Uint8Array(degree);
  poly[degree - 1] = 1;
  let root = 1;
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < degree; j++) {
      poly[j] = gfMul(poly[j], root);
      if (j + 1 < degree) poly[j] ^= poly[j + 1];
    }
    root = gfMul(root, 0x02);
  }
  return poly;
}

function rsRemainder(data: Uint8Array, divisor: Uint8Array): Uint8Array {
  const result = new Uint8Array(divisor.length);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ result[0];
    result.copyWithin(0, 1);
    result[result.length - 1] = 0;
    for (let j = 0; j < divisor.length; j++) {
      result[j] ^= gfMul(divisor[j], factor);
    }
  }
  return result;
}

function pushBits(buf: number[], value: number, len: number): void {
  for (let i = len - 1; i >= 0; i--) {
    buf.push((value >>> i) & 1);
  }
}

export interface QrMatrix {
  version: number;
  size: number;
  modules: boolean[][];
}

export function encodeQrMatrix(text: string): QrMatrix {
  const bytes = new TextEncoder().encode(text);
  let version = 0;
  for (let v = 1; v <= 12; v++) {
    const charCountBits = v <= 9 ? 8 : 16;
    const neededBytes = Math.ceil((4 + charCountBits + bytes.length * 8) / 8);
    if (neededBytes <= dataCodewordsCapacity(v)) {
      version = v;
      break;
    }
  }
  if (version === 0) {
    throw new Error("二维码内容超出最大长度限制");
  }

  const dataCap = dataCodewordsCapacity(version);
  const bits: number[] = [];
  pushBits(bits, 0b0100, 4); // Byte mode
  pushBits(bits, bytes.length, version <= 9 ? 8 : 16);
  for (let i = 0; i < bytes.length; i++) pushBits(bits, bytes[i], 8);
  const maxBits = dataCap * 8;
  pushBits(bits, 0, Math.min(4, maxBits - bits.length));
  while (bits.length % 8 !== 0) bits.push(0);

  const dataBytes = new Uint8Array(dataCap);
  for (let i = 0; i < bits.length; i++) {
    dataBytes[i >>> 3] |= bits[i] << (7 - (i & 7));
  }
  let padByte = 0xec;
  for (let i = bits.length >>> 3; i < dataCap; i++) {
    dataBytes[i] = padByte;
    padByte = padByte === 0xec ? 0x11 : 0xec;
  }

  // 分块计算 Reed-Solomon 纠错码并交错输出
  const numBlocks = NUM_BLOCKS_L[version];
  const ecLen = EC_CODEWORDS_L[version];
  const totalCw = totalCodewords(version);
  const numShortBlocks = numBlocks - (totalCw % numBlocks);
  const shortBlockDataLen = Math.floor(totalCw / numBlocks) - ecLen;
  const rsDiv = rsGeneratorPoly(ecLen);

  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;
  for (let b = 0; b < numBlocks; b++) {
    const blockDataLen = shortBlockDataLen + (b < numShortBlocks ? 0 : 1);
    const slice = dataBytes.subarray(offset, offset + blockDataLen);
    offset += blockDataLen;
    dataBlocks.push(slice);
    ecBlocks.push(rsRemainder(slice, rsDiv));
  }

  const allCodewords: number[] = [];
  const maxDataLen = shortBlockDataLen + (numShortBlocks < numBlocks ? 1 : 0);
  for (let i = 0; i < maxDataLen; i++) {
    for (let b = 0; b < numBlocks; b++) {
      if (i < dataBlocks[b].length) allCodewords.push(dataBlocks[b][i]);
    }
  }
  for (let i = 0; i < ecLen; i++) {
    for (let b = 0; b < numBlocks; b++) {
      allCodewords.push(ecBlocks[b][i]);
    }
  }

  const size = version * 4 + 17;
  const modules: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));
  const isFunc: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));

  const setFunc = (x: number, y: number, dark: boolean) => {
    modules[y][x] = dark;
    isFunc[y][x] = true;
  };

  // Timing patterns
  for (let i = 0; i < size; i++) {
    setFunc(6, i, i % 2 === 0);
    setFunc(i, 6, i % 2 === 0);
  }

  // Finder patterns + separators
  const drawFinder = (cx: number, cy: number) => {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const x = cx + dx;
        const y = cy + dy;
        if (x < 0 || x >= size || y < 0 || y >= size) continue;
        const dist = Math.max(Math.abs(dx), Math.abs(dy));
        setFunc(x, y, dist !== 2 && dist !== 4);
      }
    }
  };
  drawFinder(3, 3);
  drawFinder(size - 4, 3);
  drawFinder(3, size - 4);

  // Alignment patterns
  const alignPos = ALIGNMENT_PATTERNS[version];
  for (let i = 0; i < alignPos.length; i++) {
    for (let j = 0; j < alignPos.length; j++) {
      if (
        (i === 0 && j === 0) ||
        (i === 0 && j === alignPos.length - 1) ||
        (i === alignPos.length - 1 && j === 0)
      ) {
        continue;
      }
      const cx = alignPos[i];
      const cy = alignPos[j];
      for (let dy = -2; dy <= 2; dy++) {
        for (let dx = -2; dx <= 2; dx++) {
          setFunc(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
        }
      }
    }
  }

  // Reserve format info & dark module
  const drawFormat = (mask: number) => {
    const data = (0b01 << 3) | mask; // ECC L = 01
    let rem = data;
    for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
    const formatBits = ((data << 10) | rem) ^ 0x5412;
    for (let i = 0; i <= 5; i++) setFunc(8, i, ((formatBits >>> i) & 1) !== 0);
    setFunc(8, 7, ((formatBits >>> 6) & 1) !== 0);
    setFunc(8, 8, ((formatBits >>> 7) & 1) !== 0);
    setFunc(7, 8, ((formatBits >>> 8) & 1) !== 0);
    for (let i = 9; i < 15; i++) setFunc(14 - i, 8, ((formatBits >>> i) & 1) !== 0);
    for (let i = 0; i < 8; i++) setFunc(size - 1 - i, 8, ((formatBits >>> i) & 1) !== 0);
    for (let i = 8; i < 15; i++) setFunc(8, size - 15 + i, ((formatBits >>> i) & 1) !== 0);
    setFunc(8, size - 8, true);
  };
  drawFormat(0);

  // Version info for version >= 7
  if (version >= 7) {
    let rem = version;
    for (let i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
    const vBits = (version << 12) | rem;
    for (let i = 0; i < 18; i++) {
      const bit = ((vBits >>> i) & 1) !== 0;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      setFunc(a, b, bit);
      setFunc(b, a, bit);
    }
  }

  // Fill data bits in zig-zag order
  let bitIdx = 0;
  const totalBits = allCodewords.length * 8;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const x = right - j;
        const upward = ((right + 1) & 2) === 0;
        const y = upward ? size - 1 - vert : vert;
        if (!isFunc[y][x] && bitIdx < totalBits) {
          modules[y][x] = ((allCodewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) !== 0;
          bitIdx++;
        }
      }
    }
  }

  // Pick optimal mask (0..7)
  const applyMask = (mask: number) => {
    for (let y = 0; y < size; y++) {
      for (let x = 0; x < size; x++) {
        if (isFunc[y][x]) continue;
        let invert = false;
        switch (mask) {
          case 0: invert = (x + y) % 2 === 0; break;
          case 1: invert = y % 2 === 0; break;
          case 2: invert = x % 3 === 0; break;
          case 3: invert = (x + y) % 3 === 0; break;
          case 4: invert = (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0; break;
          case 5: invert = ((x * y) % 2) + ((x * y) % 3) === 0; break;
          case 6: invert = (((x * y) % 2) + ((x * y) % 3)) % 2 === 0; break;
          case 7: invert = (((x + y) % 2) + ((x * y) % 3)) % 2 === 0; break;
        }
        if (invert) modules[y][x] = !modules[y][x];
      }
    }
  };

  const penaltyScore = (): number => {
    let score = 0;
    for (let y = 0; y < size; y++) {
      let runColor = modules[y][0];
      let runLen = 1;
      for (let x = 1; x < size; x++) {
        if (modules[y][x] === runColor) {
          runLen++;
        } else {
          if (runLen >= 5) score += 3 + (runLen - 5);
          runColor = modules[y][x];
          runLen = 1;
        }
      }
      if (runLen >= 5) score += 3 + (runLen - 5);
    }
    for (let x = 0; x < size; x++) {
      let runColor = modules[0][x];
      let runLen = 1;
      for (let y = 1; y < size; y++) {
        if (modules[y][x] === runColor) {
          runLen++;
        } else {
          if (runLen >= 5) score += 3 + (runLen - 5);
          runColor = modules[y][x];
          runLen = 1;
        }
      }
      if (runLen >= 5) score += 3 + (runLen - 5);
    }
    let dark = 0;
    for (let y = 0; y < size - 1; y++) {
      for (let x = 0; x < size - 1; x++) {
        const c = modules[y][x];
        if (c) dark++;
        if (c === modules[y][x + 1] && c === modules[y + 1][x] && c === modules[y + 1][x + 1]) {
          score += 3;
        }
      }
    }
    const pct = Math.abs(Math.floor((dark * 100) / (size * size)) - 50);
    score += Math.floor(pct / 5) * 10;
    return score;
  };

  let bestMask = 0;
  let bestPenalty = Number.MAX_SAFE_INTEGER;
  for (let m = 0; m < 8; m++) {
    applyMask(m);
    drawFormat(m);
    const p = penaltyScore();
    if (p < bestPenalty) {
      bestPenalty = p;
      bestMask = m;
    }
    applyMask(m); // revert
  }
  applyMask(bestMask);
  drawFormat(bestMask);

  return { version, size, modules };
}

export function qrSvgPath(matrix: QrMatrix, quietZone: number = 4): { viewBox: string; path: string } {
  const parts: string[] = [];
  for (let y = 0; y < matrix.size; y++) {
    for (let x = 0; x < matrix.size; x++) {
      if (matrix.modules[y][x]) {
        parts.push(`M${x + quietZone},${y + quietZone}h1v1h-1z`);
      }
    }
  }
  const full = matrix.size + quietZone * 2;
  return { viewBox: `0 0 ${full} ${full}`, path: parts.join("") };
}
