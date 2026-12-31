// Chọn khoảng hình để lưu về máy đang xem. Không biết gì về giao diện.
export const LENGTHS = [30, 60, 300]; // giây; trạm không gửi dài hơn 5 phút

const SEAM = 2000; // hai tệp ghi liền nhau vẫn có thể lệch chừng này mili giây
const NAME_BYTES = 160; // cả tên tệp chỉ được 255 byte, một chữ có dấu chiếm tới 3

// clipRange trả khoảng dài `seconds` giây kể từ `at`, tính bằng mili giây; null khi không có hình.
// Gần hết hình thì lùi lại cho đủ độ dài, nhưng không vượt qua chỗ camera nghỉ.
export function clipRange(at, seconds, segments) {
  const runs = [];
  for (const s of segments) {
    if (!s.seconds) continue;
    const to = s.start + s.seconds * 1000;
    const last = runs.at(-1);
    if (last && s.start - last.to <= SEAM) last.to = to;
    else runs.push({ from: s.start, to });
  }
  const run = runs.find((r) => r.to > at) ?? runs.at(-1);
  if (!run) return null;
  const to = Math.min(run.to, Math.max(run.from, at) + seconds * 1000);
  return { from: Math.max(run.from, to - seconds * 1000), to };
}

export function clipUrl(camera, { from, to }) {
  return `/api/clip?${new URLSearchParams({ camera, from: new Date(from).toISOString(), to: new Date(to).toISOString() })}`;
}

// clipName: tên camera do người dùng đặt nên phải bỏ những dấu mà hệ thống tệp không nhận.
export function clipName(camera, at) {
  let name = '';
  const clean = camera.replace(/[\\/:*?"<>|\p{Cc}]/gu, ' ').replace(/\s+/g, ' ').replace(/^[ .]+|[ .]+$/g, '');
  for (const c of clean || 'Camera') {
    if (new TextEncoder().encode(name + c).length > NAME_BYTES) break;
    name += c;
  }
  const d = new Date(at);
  const two = (n) => String(n).padStart(2, '0');
  const day = [d.getFullYear(), two(d.getMonth() + 1), two(d.getDate())].join('-');
  return `${name} ${day} ${[d.getHours(), d.getMinutes(), d.getSeconds()].map(two).join('.')}.mp4`;
}
