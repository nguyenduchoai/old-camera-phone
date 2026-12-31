// Bắt chuyển động trên ảnh xám thu nhỏ, chạy ngay trong điện thoại để không phải giải mã hình ở trạm.
// So từng khung với một ảnh nền tự học, không so hai khung liền nhau: vệt sáng loé một khung
// làm hai cặp khung liền nhau cùng khác, nên cách đó không phân biệt được loé sáng với người đi.

export const DEFAULTS = {
  width: 96,
  height: 54,
  pixelDelta: 25, // điểm ảnh lệch nền quá chừng này mức xám mới tính là đổi
  areaRatio: 0.01, // phần khung hình phải đổi; người cao khoảng một phần tư khung là đủ
  frames: 2, // số khung liên tiếp phải đổi
  learnRate: 0.02, // nền học theo cảnh: vật để yên khoảng một phút thì thành nền
  settleMs: 2000, // ống kính vừa mở còn tự chỉnh sáng, chưa tin được
  cooldownMs: 30_000,
};

// Cùng mức với enum Sensitivity trong WatchArea.kt. Mức vừa là mức khi chưa ai đặt gì.
const SENSITIVITY = {
  low: { areaRatio: 0.025, frames: 3 },
  medium: { areaRatio: DEFAULTS.areaRatio, frames: DEFAULTS.frames },
  high: { areaRatio: 0.004, frames: 2 },
};

export class MotionDetector {
  #background = null;
  #settledAt = 0;
  #streak = 0;
  #lastAlert = -Infinity;
  #ignored = null;
  #watched = 0; // số điểm còn canh khi có vùng bỏ qua

  constructor(config = DEFAULTS) {
    this.config = config;
  }

  // configure đổi độ nhạy ('low', 'medium', 'high') và những điểm ảnh không cần canh
  // (Uint8Array, 1 là bỏ qua; null là canh cả khung).
  configure({ sensitivity, ignored }) {
    this.config = { ...this.config, ...SENSITIVITY[sensitivity] };
    this.#ignored = ignored;
    this.#watched = ignored ? ignored.reduce((n, skip) => n - skip, ignored.length) : 0;
    this.#streak = 0;
  }

  // check nhận một khung ảnh xám (width × height byte) và giờ tính bằng mili giây,
  // trả true đúng lúc cần ghi một sự kiện.
  check(gray, now) {
    const c = this.config;
    if (!this.#background) this.#settledAt = now + c.settleMs;
    if (now < this.#settledAt) {
      this.#background = Float32Array.from(gray);
      return false;
    }
    const bg = this.#background;
    const skip = this.#ignored;
    const shift = this.#lightShift(gray);
    let changed = 0;
    for (let i = 0; i < gray.length; i++) {
      let expected = Math.min(255, Math.max(0, bg[i] + shift));
      // Điểm cháy sáng hay tối đen chỉ cho biết "ít nhất" hoặc "nhiều nhất" chừng đó, nên khi ánh sáng
      // đổi thì tường trắng không giảm đều theo phần còn lại. Không tính đó là chuyển động.
      if ((shift < 0 && bg[i] > 250 && gray[i] > expected) || (shift > 0 && bg[i] < 5 && gray[i] < expected)) expected = gray[i];
      const diff = gray[i] - expected;
      if (!skip?.[i] && Math.abs(diff) > c.pixelDelta) changed++;
      // Vùng bỏ qua vẫn học nền: bỏ vùng đi thì xe đã đậu sẵn ở đó không bị coi là vừa tới.
      bg[i] = expected + diff * c.learnRate;
    }
    // Chỉ canh một góc nhỏ thì cả góc đó đổi cũng không tới mức chung, nên lấy một phần tư chỗ còn canh.
    const enough = Math.min(gray.length * c.areaRatio, skip ? this.#watched / 4 : Infinity);
    this.#streak = changed >= enough ? this.#streak + 1 : 0;
    if (this.#streak < c.frames || now - this.#lastAlert < c.cooldownMs) return false;
    this.#lastAlert = now;
    return true;
  }

  // reset quên cảnh cũ. Gọi khi đổi ống kính, bật đèn, phóng to hoặc quay tiếp sau tạm dừng.
  // Giữ thời gian nghỉ, để bấm nút liên tục không sinh ra một loạt sự kiện.
  reset() {
    this.#background = null;
    this.#streak = 0;
  }

  // lightShift là mức sáng lệch của phần lớn khung hình (trung vị): bật đèn thì mọi điểm cùng
  // lệch và bị trừ đi, còn người đi qua chỉ lệch một phần nên không kéo được trung vị.
  // Có vùng bỏ qua thì tính riêng phần còn canh, vì tivi trong vùng đó chớp không được làm lệch phần kia.
  // Nhưng cả khung cũng phải lệch theo: người đứng chật góc còn canh không phải là đèn vừa bật.
  #lightShift(gray) {
    const all = this.#median(gray, null, gray.length);
    if (!this.#ignored) return all;
    const own = this.#median(gray, this.#ignored, this.#watched);
    return all * own > 0 && Math.abs(all) * 2 >= Math.abs(own) ? own : 0;
  }

  #median(gray, skip, size) {
    const count = new Uint32Array(511);
    for (let i = 0; i < gray.length; i++) if (!skip?.[i]) count[Math.round(gray[i] - this.#background[i]) + 255]++;
    let seen = 0;
    let k = 0;
    while ((seen += count[k]) <= size / 2) k++;
    return k - 255;
  }
}
