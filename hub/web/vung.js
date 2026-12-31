// Vùng không cần canh chuyển động: khung hình chia 16 cột, 9 hàng, ô số = hàng × 16 + cột.
// Cùng cách chia và quy đổi với android/host/src/main/kotlin/WatchArea.kt: sửa một bên thì sửa cả bên kia.
//
// Lưới luôn nằm trên phần 16:9 ở giữa khung. Hình chất lượng thấp là 4:3, thấy thêm một dải ở trên và
// dưới, nên cùng một ô vẫn là cùng một chỗ ngoài đời khi đổi chất lượng hoặc khi máy nóng tự hạ xuống.
// Hai dải thêm đó không vẽ được và luôn được canh.
import { DEFAULTS } from './chuyen-dong.js';

export const COLS = 16;
export const ROWS = 9;
export const DEFAULT_SETTINGS = { sensitivity: 'medium', lens: 'back', ignore: [] };

// gridPart: lưới chiếm bao nhiêu phần bề ngang và bề dọc của hình.
function gridPart(width, height) {
  const part = Math.min(1, (Math.max(width, height) * 9) / 16 / Math.min(width, height));
  return width >= height ? [1, part] : [part, 1];
}

// ignoredPixels trả những điểm của ảnh thu nhỏ phải bỏ qua (1 là bỏ), hoặc null khi phải canh cả khung.
// Vùng vẽ ở ống kính khác, hoặc hình đang phóng to, thì không còn đúng chỗ: canh cả khung.
export function ignoredPixels(settings, { lens, zoom, width, height }) {
  if (!settings.ignore.length || settings.lens !== lens || zoom !== 1) return null;
  const { width: w, height: h } = DEFAULTS;
  const skip = new Set(settings.ignore);
  return Uint8Array.from({ length: w * h }, (_, k) =>
    Number(skip.has(cellAt(((k % w) + 0.5) / w, (Math.floor(k / w) + 0.5) / h, { turn: 0, width, height }))));
}

// cellAt cho biết ngón tay đang chỉ ô nào; null là ngoài lưới. x, y từ 0 tới 1 tính trên hình đang hiện
// (đã xoay turn độ theo chiều kim đồng hồ); width, height là cỡ hình gốc, chưa xoay.
export function cellAt(x, y, { turn, width, height }) {
  const [rawX, rawY] = { 0: [x, y], 90: [y, 1 - x], 180: [1 - x, 1 - y], 270: [1 - y, x] }[turn];
  const [partX, partY] = gridPart(width, height);
  const col = Math.floor((0.5 + (rawX - 0.5) / partX) * COLS);
  const row = Math.floor((0.5 + (rawY - 0.5) / partY) * ROWS);
  return col >= 0 && col < COLS && row >= 0 && row < ROWS ? row * COLS + col : null;
}

// cellBox trả chỗ của một ô trên hình gốc: [trái, trên, rộng, cao], tính theo phần của hình.
export function cellBox(cell, { width, height }) {
  const [partX, partY] = gridPart(width, height);
  const [w, h] = [partX / COLS, partY / ROWS];
  return [(1 - partX) / 2 + (cell % COLS) * w, (1 - partY) / 2 + Math.floor(cell / COLS) * h, w, h];
}
