// Mã QR cho đường dẫn mời. Chỉ làm một cỡ (phiên bản 6, sửa lỗi mức M, mặt nạ 0): đủ chỗ cho 106
// byte, nên không cần kéo cả một thư viện vào trang.

const SIZE = 41;
const BLOCKS = 4;
const DATA = 27; // số byte dữ liệu mỗi khối
const ECC = 16; // số byte sửa lỗi mỗi khối
const FORMAT = 0b101010000010010; // mức M, mặt nạ 0, đã kèm mã kiểm

const EXP = new Uint8Array(255);
const LOG = new Uint8Array(256);
for (let i = 0, x = 1; i < 255; i++) {
  EXP[i] = x;
  LOG[x] = i;
  x = (x << 1) ^ (x & 0x80 ? 0x11d : 0);
}
const mul = (a, b) => (a && b ? EXP[(LOG[a] + LOG[b]) % 255] : 0);

// Đa thức sinh của Reed-Solomon, bỏ hệ số đầu (luôn là 1).
const generator = Array.from({ length: ECC }).reduce((g, _, i) => {
  const next = [...g, 0];
  g.forEach((c, j) => { next[j + 1] ^= mul(c, EXP[i]); });
  return next;
}, [1]).slice(1);

function parity(block) {
  const rest = Array(ECC).fill(0);
  for (const b of block) {
    const f = b ^ rest.shift();
    rest.push(0);
    generator.forEach((c, i) => { rest[i] ^= mul(c, f); });
  }
  return rest;
}

function codewords(text) {
  const bytes = new TextEncoder().encode(text);
  if (bytes.length > BLOCKS * DATA - 2) return null;
  // 4 bit kiểu byte, 8 bit độ dài, nội dung, 4 bit kết thúc: lệch nửa byte so với nội dung.
  const all = [0x4, bytes.length >> 4, bytes.length & 15, ...[...bytes].flatMap((b) => [b >> 4, b & 15]), 0];
  const data = [];
  for (let i = 0; i < all.length; i += 2) data.push((all[i] << 4) | all[i + 1]);
  for (let pad = 0xec; data.length < BLOCKS * DATA; pad ^= 0xec ^ 0x11) data.push(pad);
  const blocks = Array.from({ length: BLOCKS }, (_, i) => data.slice(i * DATA, (i + 1) * DATA));
  const checks = blocks.map(parity);
  const weave = (parts, n) => Array.from({ length: n }, (_, i) => parts.map((p) => p[i])).flat();
  return [...weave(blocks, DATA), ...weave(checks, ECC)];
}

/** Trả ma trận true là ô đen, chưa có viền trắng; null nếu chữ quá dài. */
export function qrMatrix(text) {
  const words = codewords(text);
  if (!words) return null;
  const m = Array.from({ length: SIZE }, () => Array(SIZE).fill(null)); // null là ô chưa dùng
  const set = (x, y, on) => { if (m[y]?.[x] !== undefined) m[y][x] = Boolean(on); };

  for (const [cx, cy] of [[3, 3], [SIZE - 4, 3], [3, SIZE - 4]]) {
    for (let y = -4; y <= 4; y++) for (let x = -4; x <= 4; x++) {
      const d = Math.max(Math.abs(x), Math.abs(y));
      set(cx + x, cy + y, d !== 2 && d !== 4);
    }
  }
  for (let y = -2; y <= 2; y++) for (let x = -2; x <= 2; x++) set(34 + x, 34 + y, Math.max(Math.abs(x), Math.abs(y)) !== 1);
  for (let i = 8; i < SIZE - 8; i++) {
    set(i, 6, i % 2 === 0);
    set(6, i, i % 2 === 0);
  }
  for (let i = 0; i < 15; i++) {
    const on = (FORMAT >> i) & 1;
    if (i < 6) set(8, i, on);
    else if (i < 8) set(8, i + 1, on);
    else if (i === 8) set(7, 8, on);
    else set(14 - i, 8, on);
    if (i < 8) set(SIZE - 1 - i, 8, on);
    else set(8, SIZE - 15 + i, on);
  }
  set(8, SIZE - 8, true);

  let bit = 0;
  for (let right = SIZE - 1; right > 0; right -= 2) {
    if (right === 6) right = 5; // cột 6 là vạch nhịp
    const up = ((right + 1) & 2) === 0;
    for (let k = 0; k < SIZE; k++) for (const x of [right, right - 1]) {
      const y = up ? SIZE - 1 - k : k;
      if (m[y][x] !== null) continue;
      const on = (words[bit >> 3] >> (7 - (bit & 7))) & 1; // hết dữ liệu thì các ô thừa là 0
      bit++;
      m[y][x] = Boolean(on) !== ((x + y) % 2 === 0);
    }
  }
  return m;
}
