import { $, api, el, everyVisible, fitStage, fullscreen, newerEvents, rotation, rotate, show } from './chung.js';
import { clipName, clipRange, clipUrl, LENGTHS } from './luu-doan.js';
import { Tape } from './phat-lai.js';

const DAY = 86_400_000;
const HOUR = 3_600_000;
const PAGE = 12;
const EDGE = 3000; // còn ít hơn chừng này thì coi như đã tới hiện tại
const EVENT_LEAD = 5000; // xem từ trước lúc có chuyển động một chút

const params = new URLSearchParams(location.search);
let camera = params.get('camera');
let dayStart = 0;
let segments = [];
let events = [];
let shown = PAGE;
let dragging = false;
let loadTurn = 0;
let lastEnd = 0;

const tape = new Tape($('a'), $('b'), { onEnd: reachedEnd, onChange: draw });

const midnight = (t) => new Date(t).setHours(0, 0, 0, 0);
const nextMidnight = (t) => {
  const d = new Date(t);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1).getTime();
};
const two = (n) => String(n).padStart(2, '0');
const isoDate = (t) => {
  const d = new Date(t);
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
};
const clock = (t) => new Date(t).toLocaleTimeString('vi-VN', { hour12: false });
const say = (text) => {
  $('cover').textContent = text;
  show($('cover'), Boolean(text));
};

// ---- dữ liệu ----

async function fetchSegments(from, to) {
  const q = new URLSearchParams({ camera, from: new Date(from).toISOString(), to: new Date(to).toISOString() });
  const list = await api('GET', `/api/recordings?${q}`);
  return list.map((s) => ({ ...s, start: Date.parse(s.start) }));
}

const fetchEvents = () => newerEvents(events, new Date(dayStart).toISOString());
const daysEvents = () => events.filter((e) => e.camera_id === camera).map((e) => ({ ...e, at: Date.parse(e.at) })).filter((e) => e.at >= dayStart && e.at < nextMidnight(dayStart));

async function openDay(at, { from = null } = {}) {
  const turn = ++loadTurn;
  const wasPlaying = tape.playing;
  tape.pause();
  dayStart = midnight(at);
  segments = [];
  events = [];
  shown = PAGE;
  $('date').value = isoDate(dayStart);
  $('next').disabled = nextMidnight(dayStart) > Date.now();
  say('Đang tải');
  draw();
  try {
    const [segs, evs] = await Promise.all([fetchSegments(dayStart, nextMidnight(dayStart)), fetchEvents()]);
    if (turn !== loadTurn) return;
    segments = segs;
    events = evs;
    tape.setSegments(segments);
    drawEvents();
    await goTo(from ?? defaultStart(), { play: wasPlaying || from !== null });
  } catch (err) {
    if (turn === loadTurn) say(err.message);
  }
}

// defaultStart: hôm nay thì mở gần hiện tại, ngày cũ thì mở từ đầu ngày.
function defaultStart() {
  const last = tape.segments.at(-1);
  if (!last || dayStart !== midnight(Date.now())) return dayStart;
  return Math.max(tape.segments[0].start, last.start + last.seconds * 1000 - 60_000);
}

async function goTo(at, { play = tape.playing } = {}) {
  if (!tape.segments.length) {
    await tape.seek(at);
    say(segments.length ? 'Đoạn đầu tiên đang được ghi' : 'Ngày này không có hình');
    return draw();
  }
  if (play) tape.playing = true;
  if (await tape.seek(at)) say('');
  else say(dayStart === midnight(Date.now()) ? 'Đã tới lúc hiện tại' : 'Từ lúc này trở đi không còn hình');
  draw();
}

// refresh lấy thêm phần mới ghi của hôm nay, chỉ hỏi vài phút cuối để đỡ tốn mạng.
async function refresh() {
  if (dayStart !== midnight(Date.now()) || !camera) return;
  const turn = loadTurn;
  const [fresh, evs] = await Promise.all([fetchSegments(Math.max(dayStart, Date.now() - 5 * 60_000), nextMidnight(dayStart)), fetchEvents()]);
  if (turn !== loadTurn) return;
  if (evs.length !== events.length) {
    events = evs;
    drawEvents();
  }
  const byId = new Map([...segments, ...fresh].map((s) => [s.id, s]));
  segments = [...byId.values()].sort((a, b) => a.start - b.start);
  tape.setSegments(segments);
  draw();
}

async function reachedEnd(at) {
  await refresh().catch(() => {});
  // Chỉ đi tiếp khi có thêm vài giây hình và lần này đã tiến xa hơn lần trước, để không nạp đi nạp lại liên tục.
  const more = tape.segments.some((s) => s.start + s.seconds * 1000 > at + EDGE);
  if (more && Math.abs(at - lastEnd) > 500) {
    lastEnd = at;
    return goTo(at);
  }
  tape.pause();
  if (nextMidnight(dayStart) <= Date.now()) return openDay(nextMidnight(dayStart), { from: nextMidnight(dayStart) });
  say('Đã tới lúc hiện tại');
}

// ---- vẽ ----

function drawMap(canvas, from, length) {
  const ratio = devicePixelRatio || 1;
  const width = canvas.clientWidth * ratio;
  const height = canvas.clientHeight * ratio;
  if (!width) return;
  if (canvas.width !== width || canvas.height !== height) Object.assign(canvas, { width, height });
  const style = getComputedStyle(canvas);
  const ctx = canvas.getContext('2d');
  ctx.clearRect(0, 0, width, height);
  const x = (t) => ((t - from) / length) * width;
  ctx.fillStyle = style.getPropertyValue('color');
  for (const s of segments) {
    const end = s.start + s.seconds * 1000;
    if (end > from && s.start < from + length) ctx.fillRect(x(s.start), 0, Math.max(1, x(end) - x(s.start) + ratio * 0.5), height);
  }
  ctx.fillStyle = style.getPropertyValue('border-top-color');
  for (const e of daysEvents()) if (e.at >= from && e.at < from + length) ctx.fillRect(x(e.at) - ratio, height * 0.55, 2 * ratio, height * 0.45);
}

function hourStart(at) {
  return dayStart + Math.floor((at - dayStart) / HOUR) * HOUR;
}

function draw() {
  const at = Math.min(Math.max(tape.at, dayStart), dayStart + DAY - 1);
  const hour = hourStart(at);
  if (!dragging) {
    $('day').value = (at - dayStart) / 1000;
    $('hour').value = (at - hour) / 1000;
    label(at);
  }
  drawMap($('dayMap'), dayStart, DAY);
  drawMap($('hourMap'), hour, HOUR);
  $('play').textContent = tape.playing ? 'Dừng' : 'Phát';
  for (const id of ['play', 'back', 'ahead', 'hour', 'day']) $(id).disabled = !tape.segments.length;
  show($('rotate'), tape.ready);
  show($('full'), tape.ready && fullscreen.available($('stage'), tape.video));
  for (const v of [$('a'), $('b')]) rotation(v, camera);
  if (tape.ready) fitStage(tape.video);
  const range = chosenRange();
  $('save').disabled = !range;
  $('saveLine').textContent = range ? `Lưu hình từ ${clock(range.from)} đến ${clock(range.to)}` : '';
}

const chosenRange = () => clipRange(tape.at, Number($('length').value), segments);

function label(at) {
  $('clock').textContent = tape.segments.length ? clock(at) : '--:--:--';
  $('hour').setAttribute('aria-valuetext', clock(at));
  $('day').setAttribute('aria-valuetext', clock(at));
  const h = new Date(hourStart(at)).getHours();
  $('hourLabel').textContent = `Từ ${h}h tới ${h + 1}h`;
}

function drawEvents() {
  const today = daysEvents();
  $('events').replaceChildren(...today.slice(0, shown).map((e) =>
    el('li', {}, el('button', { type: 'button', onclick: () => goTo(e.at - EVENT_LEAD, { play: true }) },
      el('img', { src: `/api/events/${encodeURIComponent(e.id)}/snapshot`, alt: '', loading: 'lazy' }),
      el('span', {}, clock(e.at))))));
  show($('noEvents'), today.length === 0);
  show($('more'), today.length > shown);
}

// ---- nút bấm ----

$('play').addEventListener('click', async () => {
  if (tape.playing) return tape.pause();
  const from = tape.ready ? tape.at : defaultStart();
  await refresh().catch(() => {}); // vừa xem tới hiện tại thì trạm đã ghi thêm được một đoạn
  await goTo(from, { play: true }); // không gọi thẳng play(): video đã hết sẽ phát lại từ đầu đoạn
});
$('back').addEventListener('click', () => goBack(10_000));
$('ahead').addEventListener('click', () => goTo(tape.at + 10_000));
$('speed').addEventListener('change', (e) => tape.setSpeed(Number(e.target.value)));
// Cỡ hình và khung sau khi tua tới muộn hơn lệnh phát, nên phải vẽ lại khi chúng về.
for (const v of [$('a'), $('b')]) for (const e of ['resize', 'seeked']) v.addEventListener(e, draw);
$('length').append(...LENGTHS.map((n) => el('option', { value: n }, n < 60 ? `${n} giây` : `${n / 60} phút`)));
$('length').addEventListener('change', draw);
$('save').addEventListener('click', () => {
  const range = chosenRange();
  const name = clipName($('camera').selectedOptions[0].textContent, range.from);
  // Khung xem của app Remote không cho biết tên tệp trang muốn đặt, nên gửi kèm sau dấu #; trạm không nhận phần này.
  const link = el('a', { href: `${clipUrl(camera, range)}#${encodeURIComponent(name)}`, download: name });
  document.body.append(link); // Firefox bỏ qua thẻ không nằm trong trang
  link.click();
  link.remove();
});
$('rotate').addEventListener('click', () => {
  rotate(camera);
  draw();
});
$('full').addEventListener('click', () => fullscreen.toggle($('stage'), tape.video));

// goBack: lùi vào khoảng trống thì về cuối đoạn trước, chứ không bị đẩy ngược về chỗ cũ.
function goBack(ms) {
  const now = tape.at;
  let to = now - ms;
  const before = tape.segments.findLast((s) => s.start <= to);
  if (!before) to = tape.segments[0].start;
  else if (before.start + before.seconds * 1000 <= to) to = Math.max(before.start, before.start + before.seconds * 1000 - ms);
  return goTo(to);
}

for (const [id, base] of [['day', () => dayStart], ['hour', () => hourStart(tape.at)]]) {
  let from = 0;
  $(id).addEventListener('input', (e) => {
    if (!dragging) from = base();
    dragging = true;
    label(from + e.target.value * 1000);
  });
  $(id).addEventListener('change', async (e) => {
    if (!dragging) from = base();
    dragging = false;
    await goTo(from + e.target.value * 1000);
  });
}

$('date').addEventListener('change', (e) => {
  const [y, m, d] = e.target.value.split('-').map(Number);
  if (y) openDay(new Date(y, m - 1, d).getTime());
});
$('prev').addEventListener('click', () => openDay(dayStart - 1));
$('next').addEventListener('click', () => openDay(nextMidnight(dayStart)));
$('camera').addEventListener('change', (e) => {
  camera = e.target.value;
  history.replaceState(null, '', `?${new URLSearchParams({ camera })}`);
  openDay(dayStart);
});
$('more').addEventListener('click', () => {
  shown += PAGE;
  drawEvents();
});
addEventListener('resize', draw);

async function init() {
  let cameras;
  try {
    cameras = (await api('GET', '/api/cameras')).filter((c) => c.approved);
  } catch (err) {
    return say(err.message);
  }
  // Camera đã gỡ không còn trong danh sách nhưng hình cũ vẫn xem được qua đường dẫn của sự kiện.
  if (camera && !cameras.some((c) => c.id === camera)) cameras.push({ id: camera, name: 'Camera đã gỡ' });
  camera ??= cameras[0]?.id ?? null;
  $('camera').append(...cameras.map((c) => el('option', { value: c.id }, c.name)));
  if (!camera) {
    draw();
    return say('Chưa có camera nào');
  }
  $('camera').value = camera;
  $('date').max = isoDate(Date.now());
  const at = Number(params.get('at'));
  await openDay(at || Date.now(), at ? { from: at - EVENT_LEAD } : {});
  setInterval(() => tape.playing && !document.hidden && draw(), 250);
  everyVisible(10_000, refresh);
}
init();
