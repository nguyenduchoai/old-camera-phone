// Canh hình của máy camera, thấy chuyển động thì chụp một ảnh gửi về trạm.
import { api, wait } from './chung.js';
import { DEFAULTS, MotionDetector } from './chuyen-dong.js';
import { DEFAULT_SETTINGS, ignoredPixels } from './vung.js';

const LOOK_EVERY_MS = 250;
const PHOTO_WIDTH = 1280;
// Trạm ghi giờ sự kiện theo lúc nhận, nên chỉ gửi lại trong chốc lát: gửi muộn hơn thì giờ sai.
const RETRIES = 6;
const RETRY_MS = 5000;

export class MotionWatch {
  #detector = new MotionDetector();
  #small = Object.assign(document.createElement('canvas'), { width: DEFAULTS.width, height: DEFAULTS.height });
  #gray = new Uint8ClampedArray(DEFAULTS.width * DEFAULTS.height);

  #settings = DEFAULT_SETTINGS;
  #applied = '';

  // active() trả false khi không cần canh: chưa được duyệt hoặc đang tạm dừng.
  constructor(video, lens, active) {
    this.video = video;
    this.lens = lens;
    const ctx = this.#small.getContext('2d', { willReadFrequently: true });
    setInterval(() => {
      if (!active() || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || !video.videoWidth) return;
      this.#configure();
      if (this.#detector.check(this.#look(ctx), performance.now())) this.#report().catch((err) => console.error(err));
    }, LOOK_EVERY_MS);
  }

  // follow dùng độ nhạy và vùng canh chủ vừa đặt; có tác dụng từ lần nhìn kế tiếp.
  follow(settings) {
    this.#settings = settings;
    this.#applied = '';
  }

  // Vùng bỏ qua còn tuỳ ống kính, độ phóng và cỡ hình, là những thứ đổi bất cứ lúc nào.
  #configure() {
    const view = { lens: this.lens.lens, zoom: this.lens.zoom, width: this.video.videoWidth, height: this.video.videoHeight };
    const key = JSON.stringify(view);
    if (key === this.#applied) return;
    this.#applied = key;
    this.#detector.configure({ sensitivity: this.#settings.sensitivity, ignored: ignoredPixels(this.#settings, view) });
  }

  // reset gọi mỗi khi hình đổi do mình chứ không phải do cảnh: đổi ống kính, đèn, phóng to, mở lại.
  reset() {
    this.#detector.reset();
  }

  #look(ctx) {
    const { width, height } = this.#small;
    ctx.drawImage(this.video, 0, 0, width, height);
    const { data } = ctx.getImageData(0, 0, width, height);
    for (let i = 0; i < this.#gray.length; i++) {
      this.#gray[i] = 0.299 * data[i * 4] + 0.587 * data[i * 4 + 1] + 0.114 * data[i * 4 + 2];
    }
    return this.#gray;
  }

  async #report() {
    const { videoWidth, videoHeight } = this.video;
    const scale = Math.min(1, PHOTO_WIDTH / Math.max(videoWidth, videoHeight));
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(videoWidth * scale);
    canvas.height = Math.round(videoHeight * scale);
    canvas.getContext('2d').drawImage(this.video, 0, 0, canvas.width, canvas.height);
    const photo = await new Promise((done) => canvas.toBlob(done, 'image/jpeg', 0.8));
    for (let i = 1; ; i++) {
      try {
        return await api('POST', '/api/events', photo);
      } catch (err) {
        if (err.status >= 400 && err.status < 500) throw err; // trạm từ chối: gửi lại cũng vậy
        if (i === RETRIES) throw err;
        await wait(RETRY_MS);
      }
    }
  }
}
