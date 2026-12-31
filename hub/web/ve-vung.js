// Vẽ vùng không cần canh lên hình trực tiếp: chạm hoặc kéo tay qua các ô.
import { $, rotation, show } from './chung.js';
import { cellAt, cellBox, COLS, ROWS } from './vung.js';

const CELLS = COLS * ROWS;

export class ZonePainter {
  #cells = new Set();
  #turn = 0;
  #painting = null; // true: đang tô thêm, false: đang xoá
  #last = null;

  constructor(video, canvas) {
    this.video = video;
    this.canvas = canvas;
    this.camera = null; // null là không vẽ
    canvas.addEventListener('pointerdown', (e) => {
      if (!e.isPrimary || e.button !== 0) return;
      const cell = this.#cellUnder(e);
      if (cell === null) return;
      canvas.setPointerCapture(e.pointerId);
      this.#painting = !this.#cells.has(cell);
      this.#last = e;
      this.#paint(cell);
    });
    canvas.addEventListener('pointermove', (e) => {
      if (this.#painting === null || !e.isPrimary) return;
      // Kéo nhanh thì các điểm báo về cách nhau hơn một ô, nên phải tô cả đoạn ở giữa.
      const from = this.#last;
      const steps = Math.ceil(Math.hypot(e.clientX - from.clientX, e.clientY - from.clientY) / 8) || 1;
      for (let i = 1; i <= steps; i++) {
        this.#paint(this.#cellUnder({ clientX: from.clientX + ((e.clientX - from.clientX) * i) / steps, clientY: from.clientY + ((e.clientY - from.clientY) * i) / steps }));
      }
      this.#last = e;
    });
    for (const end of ['pointerup', 'pointercancel']) canvas.addEventListener(end, () => (this.#painting = null));
    new ResizeObserver(() => this.camera && this.#draw()).observe(video);
    video.addEventListener('resize', () => this.camera && this.#draw());
  }

  // open bắt đầu vẽ trên hình của một camera; lens là ống kính lúc này, để biết khi nào hình đã đổi.
  open(camera, lens, ignore) {
    this.camera = camera;
    this.lens = lens;
    this.#cells = new Set(ignore);
    this.#painting = null;
    this.#show(true);
    this.redraw(camera);
  }

  close() {
    this.camera = null;
    this.#show(false);
  }

  #show(on) {
    show(this.canvas, on);
    this.canvas.parentElement.classList.toggle('painting', on);
  }

  clear() {
    this.#cells.clear();
    this.#draw();
  }

  get ignore() {
    return [...this.#cells].sort((a, b) => a - b);
  }

  get full() {
    return this.#cells.size === CELLS;
  }

  // redraw theo góc xoay đang hiện. Lưới xoay cùng hình nên bên dưới chỉ vẽ trên hình gốc.
  redraw(camera) {
    this.#turn = rotation(this.canvas, camera.id, camera.rotation);
    this.#draw();
  }

  // Cỡ hình đang hiện trên màn hình, đã xoay, tính bằng điểm CSS.
  #shown() {
    const box = this.canvas.parentElement.getBoundingClientRect();
    const { videoWidth: width, videoHeight: height } = this.video;
    const [w, h] = this.#turn % 180 ? [height, width] : [width, height];
    const scale = Math.min(box.width / w, box.height / h);
    return { left: box.left + (box.width - w * scale) / 2, top: box.top + (box.height - h * scale) / 2, w: w * scale, h: h * scale, scale, width, height };
  }

  #cellUnder({ clientX, clientY }) {
    const p = this.#shown();
    if (!p.width) return null;
    return cellAt((clientX - p.left) / p.w, (clientY - p.top) / p.h, { turn: this.#turn, width: p.width, height: p.height });
  }

  #paint(cell) {
    if (cell === null || this.#cells.has(cell) === this.#painting) return;
    if (this.#painting) this.#cells.add(cell);
    else this.#cells.delete(cell);
    this.#draw();
  }

  #draw() {
    const { width, height, scale } = this.#shown();
    if (!width || !(scale > 0)) return;
    const dot = devicePixelRatio;
    const c = this.canvas;
    c.width = Math.round(width * scale * dot);
    c.height = Math.round(height * scale * dot);
    const ctx = c.getContext('2d');
    ctx.lineWidth = dot;
    for (let k = 0; k < CELLS; k++) {
      const [x, y, w, h] = cellBox(k, { width, height }).map((v, i) => v * (i % 2 ? c.height : c.width));
      if (this.#cells.has(k)) {
        ctx.fillStyle = 'rgb(0 0 0 / .62)';
        ctx.fillRect(x, y, w, h);
        ctx.strokeStyle = 'rgb(255 255 255 / .85)'; // gạch chéo để hình ban đêm vẫn thấy ô nào đã bỏ
        ctx.beginPath();
        ctx.moveTo(x + w * 0.2, y + h * 0.8);
        ctx.lineTo(x + w * 0.8, y + h * 0.2);
        ctx.stroke();
      }
      ctx.strokeStyle = 'rgb(255 255 255 / .35)';
      ctx.strokeRect(x, y, w, h);
    }
  }
}
