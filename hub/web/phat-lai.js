// Phát nối tiếp các đoạn đã ghi như một cuốn băng dài. Không biết gì về giao diện.
// Dùng hai thẻ video thay phiên: thẻ kia nạp sẵn đoạn kế tiếp nên chuyển đoạn không bị đen màn hình.

const MIN_SECONDS = 1; // đoạn vừa mở, chưa có gì để xem
const endOf = (s) => s.start + s.seconds * 1000;
// Kèm cỡ tệp vì trình duyệt nhớ video theo địa chỉ: đoạn đang ghi đã dài thêm mà địa chỉ y nguyên
// thì nạp lại vẫn ra bản cũ.
const source = (s) => `/api/recordings/${encodeURIComponent(s.id)}?bytes=${s.bytes}`;

export class Tape {
  segments = []; // cũ trước; start tính bằng mili giây
  playing = false;
  speed = 1;
  #at = 0; // thời điểm đang xem khi video chưa sẵn sàng
  #current = null;
  #partial = false; // bản đang nạp được tải lúc trạm còn ghi dở, nên thiếu phần cuối dù trạm nay đã ghi xong
  #front;
  #spare;
  #spareId = null;
  #turn = 0; // mỗi lần nhảy là một lượt mới; việc dở của lượt cũ phải bỏ

  // onEnd gọi khi hết hình; onChange gọi khi đổi trạng thái phát.
  constructor(front, spare, { onEnd, onChange }) {
    this.#front = front;
    this.#spare = spare;
    this.onEnd = onEnd;
    this.onChange = onChange;
  }

  get at() {
    const v = this.#front;
    return this.#current && v.readyState > 0 && !v.seeking ? this.#current.start + v.currentTime * 1000 : this.#at;
  }

  get ready() {
    return Boolean(this.#current) && this.#front.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA;
  }

  get video() {
    return this.#front;
  }

  setSegments(list) {
    this.segments = list.filter((s) => s.seconds >= MIN_SECONDS);
    // Đoạn đang ghi dài thêm mỗi giây: giữ bản mới nhất của đoạn đang xem.
    if (this.#current) this.#current = this.segments.find((s) => s.id === this.#current.id) ?? this.#current;
  }

  // seek tới thời điểm at; chỗ không có hình thì tới đoạn kế tiếp. Trả false nếu từ đó trở đi không còn hình.
  async seek(at) {
    const turn = ++this.#turn;
    this.#at = at;
    // Hai đoạn liền nhau có thể chồng giờ vài phần trăm giây (giờ của trạm và giờ trong hình trôi khác nhau):
    // lấy đoạn sau, nếu không hết đoạn trước lại quay về chính nó.
    const seg = this.segments.findLast((s) => s.start <= at && endOf(s) > at) ?? this.segments.find((s) => s.start > at);
    if (!seg) {
      this.#stop();
      return false;
    }
    const offset = Math.max(0, (at - seg.start) / 1000);
    this.#at = seg.start + offset * 1000;
    try {
      await this.#show(seg, offset, turn);
    } catch {
      if (turn !== this.#turn) return true;
      // Tệp vừa bị tự xoá hoặc hỏng vì mất điện: bỏ qua, đi tiếp.
      this.segments = this.segments.filter((s) => s !== seg);
      return this.seek(Math.max(at, endOf(seg)));
    }
    return true;
  }

  play() {
    this.playing = true;
    this.#front.play().catch(() => {}); // lượt nạp mới cắt ngang lượt phát cũ là bình thường
    this.onChange();
  }

  pause() {
    this.playing = false;
    this.#front.pause();
    this.onChange();
  }

  setSpeed(speed) {
    this.speed = speed;
    this.#front.playbackRate = speed;
  }

  #stop() {
    this.#current = null;
    this.playing = false;
    for (const v of [this.#front, this.#spare]) {
      v.pause();
      v.onended = null;
      v.removeAttribute('src');
      v.load();
    }
    this.#spareId = null;
    this.onChange();
  }

  async #show(seg, offset, turn) {
    if (this.#current?.id !== seg.id || this.#partial) {
      if (this.#spareId === seg.id) {
        [this.#front, this.#spare] = [this.#spare, this.#front];
      } else {
        await load(this.#front, source(seg));
        if (turn !== this.#turn) return;
      }
      this.#spareId = null;
      this.#current = seg;
      this.#partial = seg.writing;
      this.#front.hidden = false;
      this.#spare.hidden = true;
      this.#spare.pause();
      this.#spare.onended = null;
    }
    const v = this.#front;
    v.playbackRate = this.speed;
    v.onended = () => this.#next();
    v.currentTime = Math.min(offset, Math.max(0, v.duration - 0.05));
    if (this.playing) v.play().catch(() => {});
    this.#prepare();
    this.onChange();
  }

  #prepare() {
    const next = this.#following();
    if (!next || next.writing || next.id === this.#spareId) return;
    this.#spareId = next.id;
    load(this.#spare, source(next)).catch(() => (this.#spareId = null));
  }

  #following() {
    return this.segments.find((s) => s.start > this.#current.start);
  }

  async #next() {
    const done = this.#current;
    const next = this.#following();
    // Hết phần đã nạp của đoạn đang ghi thì phải hỏi trạm xem có thêm chưa, việc đó của trang.
    if (!next || this.#partial) return this.onEnd(done.start + this.#front.duration * 1000);
    await this.seek(next.start);
  }
}

function load(video, src) {
  return new Promise((done, fail) => {
    video.onloadeddata = done;
    video.onerror = () => fail(new Error('không mở được đoạn này'));
    video.preload = 'auto';
    video.src = src;
    video.load();
  });
}
