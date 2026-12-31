// Đổi một lần đặt tay rồi nhấc tay trên ảnh thành thao tác gửi tới điện thoại.

const STILL = 10; // tay run trong chừng này điểm vẫn là chạm
const HOLD = 500;

const part = (v, from, size) => Math.min(1, Math.max(0, (v - from) / size));

// box là khung của ảnh lúc sự kiện xảy ra: điện thoại xoay giữa chừng thì ảnh đổi cỡ.
export function gesture(a, b) {
  const x = part(a.x, a.box.left, a.box.width);
  const y = part(a.y, a.box.top, a.box.height);
  const ms = Math.round(b.t - a.t);
  if (Math.hypot(b.x - a.x, b.y - a.y) <= STILL) return { action: ms >= HOLD ? 'hold' : 'tap', x, y };
  return {
    action: 'swipe', x, y,
    x2: part(b.x, b.box.left, b.box.width),
    y2: part(b.y, b.box.top, b.box.height),
    ms: Math.min(5000, Math.max(50, ms)),
  };
}
