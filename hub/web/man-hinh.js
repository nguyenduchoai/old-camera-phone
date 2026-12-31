import { $, api, show, wait } from './chung.js';
import { gesture } from './thao-tac.js';

const STALE = 4000; // ảnh cũ hơn chừng này thì che lại: chạm vào ảnh cũ là chạm nhầm thứ đang nằm ở đó lúc này

const view = $('view');
let shownAt = 0;
let trouble = 'Đang nối tới điện thoại';

function draw() {
  const text = trouble || (Date.now() - shownAt > STALE ? 'Đang chờ hình mới' : '');
  if ($('cover').textContent !== text) $('cover').textContent = text;
  show($('cover'), Boolean(text));
}

let refused = '';
let black = false;
let hush = 0;
function say(text) {
  refused = text;
  $('message').textContent = refused || (black ? 'Android che màn nhập mã khoá và một số app như ngân hàng nên ảnh đen. Chạm vẫn có tác dụng.' : '');
  clearTimeout(hush);
  if (refused) hush = setTimeout(say, 6000, '');
}

// Màn bị che thì điện thoại vẫn trả ảnh bình thường, chỉ là đen hết, không kèm lời nào.
const sample = new OffscreenCanvas(16, 16).getContext('2d', { willReadFrequently: true });
function allBlack(image) {
  sample.drawImage(image, 0, 0, 16, 16);
  return sample.getImageData(0, 0, 16, 16).data.every((v, i) => i % 4 === 3 || v < 6);
}

// ---- hình ----

async function showImage(blob) {
  const src = URL.createObjectURL(blob);
  const next = new Image();
  next.src = src;
  try {
    await next.decode(); // đổi ảnh khi đã sẵn sàng, không thì chớp trắng giữa hai ảnh
    view.src = src;
    await view.decode();
  } finally {
    URL.revokeObjectURL(src);
  }
  show(view, true);
  shownAt = Date.now();
  if (black !== allBlack(view)) {
    black = !black;
    say(refused);
  }
}

async function watch() {
  for (;;) {
    if (document.hidden) { // không xem thì không xin ảnh, điện thoại tự thôi báo có người vào
      shownAt = 0;
      await wait(300);
      continue;
    }
    let pause = 0;
    try {
      await showImage(await api('POST', '/api/screen/frame'));
      trouble = '';
    } catch (err) {
      trouble = {
        403: 'Máy này không có quyền vào màn hình.',
        409: 'Chưa bật trên điện thoại cũ. Mở app Camera Host trên máy đó rồi bật "Cho điều khiển màn hình".',
        422: err.message,
      }[err.status] ?? `${err.message}. Đang thử lại…`;
      pause = 1000;
    }
    draw();
    await wait(pause);
  }
}

// ---- thao tác: gửi lần lượt; một cái hỏng thì bỏ những cái đã bấm sau nó ----

let line = Promise.resolve();
let round = 0;

function send(input) {
  const mine = round;
  line = line.then(async () => {
    if (mine !== round) return false;
    try {
      await api('POST', '/api/screen/input', JSON.stringify(input));
      say('');
      return true;
    } catch (err) {
      round++;
      say(`${err.message}.`);
      return false;
    }
  });
  return line;
}

const point = (e) => {
  const r = view.getBoundingClientRect();
  return { x: e.clientX, y: e.clientY, t: e.timeStamp, box: r };
};

let from = null;
let trail = 0;

function mark(p) {
  const g = $('glass').getBoundingClientRect();
  const dot = $('touch');
  dot.style.left = `${p.x - g.left}px`;
  dot.style.top = `${p.y - g.top}px`;
  show(dot, true);
  clearTimeout(trail);
  trail = setTimeout(() => show(dot, false), 500); // hình về chậm hơn tay, nên phải cho thấy đã nhận cú chạm
}

view.addEventListener('pointerdown', (e) => {
  if (from || e.button !== 0) return;
  e.preventDefault();
  view.setPointerCapture(e.pointerId);
  from = { ...point(e), id: e.pointerId };
  mark(from);
});
view.addEventListener('pointermove', (e) => {
  if (e.pointerId === from?.id) mark(point(e));
});
view.addEventListener('pointerup', (e) => {
  if (e.pointerId !== from?.id) return;
  const input = gesture(from, point(e));
  from = null;
  send(input);
});
view.addEventListener('pointercancel', () => { from = null; });
view.addEventListener('contextmenu', (e) => e.preventDefault()); // giữ lâu trên ảnh thì trình duyệt mở bảng lưu ảnh

for (const b of document.querySelectorAll('[data-key]')) b.addEventListener('click', () => send({ action: 'key', key: b.dataset.key }));

$('typing').addEventListener('submit', async (e) => {
  e.preventDefault();
  const text = $('text').value;
  if (!text) return;
  if (await send({ action: 'text', text }) && $('text').value === text) $('text').value = ''; // gõ hỏng thì giữ chữ lại cho khỏi gõ lần nữa
});

// ----

api('GET', '/api/cameras').then((all) => {
  const host = all.find((c) => c.id === 'host');
  if (host) $('name').textContent = `Màn hình ${host.name}`;
}).catch(() => {}); // không lấy được tên thì giữ tên chung

setInterval(draw, 500);
watch();
