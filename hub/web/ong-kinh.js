// Mở và chỉnh ống kính của điện thoại. Không biết gì về mạng.

export const QUALITY = {
  low: { width: 640, height: 480, fps: 15, bitrate: 400_000 },
  medium: { width: 1280, height: 720, fps: 20, bitrate: 1_200_000 },
  high: { width: 1920, height: 1080, fps: 25, bitrate: 2_500_000 },
};

const MAX_ZOOM = 10; // khớp với trạm

// zoomRange đổi thang riêng của từng máy (có máy báo 100–800, có máy 0.5–10) về "gấp mấy lần".
export function zoomRange(cap) {
  if (!cap || !(cap.max > cap.min)) return { base: 1, max: 1 };
  const base = Math.max(cap.min, 1);
  const max = Math.floor(Math.min(MAX_ZOOM, cap.max / base) * 10) / 10;
  return max > 1 ? { base, max } : { base: 1, max: 1 };
}

export class Lens {
  track = null;
  lens = 'back';
  quality = 'medium';
  torch = null; // null: ống kính này không có đèn
  zoom = 1;
  range = { base: 1, max: 1 };

  // onLost báo khi hệ điều hành lấy mất ống kính (cuộc gọi đến, app khác mở camera).
  constructor(onLost) {
    this.onLost = onLost;
  }

  #constraints() {
    const q = QUALITY[this.quality];
    const c = { width: { ideal: q.width }, height: { ideal: q.height }, frameRate: { ideal: q.fps } };
    // applyConstraints thay toàn bộ ràng buộc cũ, nên luôn gửi đủ đèn và độ phóng cùng nhau.
    const extra = {};
    if (this.torch !== null) extra.torch = this.torch;
    if (this.range.max > 1) extra.zoom = this.zoom * this.range.base;
    if (Object.keys(extra).length) c.advanced = [extra];
    return c;
  }

  async open() {
    this.close(); // iPhone chỉ cho mở một ống kính tại một thời điểm
    this.torch = null;
    this.zoom = 1;
    this.range = { base: 1, max: 1 };
    const facingMode = this.lens === 'back' ? 'environment' : 'user';
    const stream = await navigator.mediaDevices.getUserMedia({ audio: false, video: { ...this.#constraints(), facingMode } });
    const track = stream.getVideoTracks()[0];
    const cap = track.getCapabilities?.() ?? {};
    if (cap.torch) this.torch = false;
    this.range = zoomRange(cap.zoom);
    track.onended = () => this.track === track && this.onLost();
    this.track = track;
  }

  close() {
    const old = this.track;
    this.track = null;
    old?.stop();
  }

  async setLens(lens) {
    if (lens === this.lens) return;
    if (!this.track) {
      this.lens = lens;
      return;
    }
    const before = { lens: this.lens, id: this.track.getSettings().deviceId };
    try {
      this.lens = lens;
      await this.open();
      if (this.track.getSettings().deviceId === before.id) throw new Error('Máy chỉ có một ống kính');
    } catch (err) {
      this.lens = before.lens;
      if (!this.track) await this.open();
      throw err;
    }
  }

  async #apply(change, undo) {
    change();
    try {
      await this.track.applyConstraints(this.#constraints());
    } catch {
      undo();
      throw new Error('Máy không nhận thiết lập này');
    }
  }

  async setTorch(on) {
    if (!this.track) throw new Error('Đang tạm dừng quay');
    if (this.torch === null) throw new Error('Ống kính này không có đèn');
    const old = this.torch;
    await this.#apply(() => (this.torch = on), () => (this.torch = old));
  }

  async setZoom(times) {
    if (!this.track) throw new Error('Đang tạm dừng quay');
    if (times > this.range.max) throw new Error(this.range.max > 1 ? `Máy chỉ phóng tới ${this.range.max} lần` : 'Máy không phóng to được');
    const old = this.zoom;
    await this.#apply(() => (this.zoom = times), () => (this.zoom = old));
  }

  async setQuality(quality) {
    const old = this.quality;
    this.quality = quality;
    if (this.track) await this.#apply(() => {}, () => (this.quality = old));
  }
}
