import { $, api, confirmed, connect, el, everyVisible, fitStage, fullscreen, newerEvents, newPeer, rotate, rotation, show, wait } from './chung.js';
import { startGuests } from './khach.js';
import { ZonePainter } from './ve-vung.js';

const PICKED = 'camera-dang-xem';
const PAGE = 12;
const STALE = 2; // quá chừng này giây không có khung mới thì không được coi là hình trực tiếp

let me = null;
let cameras = [];
let picked = localStorage.getItem(PICKED);
let events = [];
let shown = PAGE;
let busy = false; // đang gửi một lệnh
let sliding = false; // tay đang giữ thanh phóng to, đừng giật nó về chỗ cũ
let offline = '';
let screenOn = false; // chủ đã cho vào màn hình ngay trên điện thoại chạy Host

const painter = new ZonePainter($('video'), $('grid'));

const current = () => cameras.find((c) => c.id === picked);
const playback = (camera, at) => `/xem-lai?${new URLSearchParams(at ? { camera, at } : { camera })}`;
const url = (id, what) => `/api/cameras/${encodeURIComponent(id)}/${what}`;

const troubles = (cam) => cam.health?.problems ?? [];

// Chỉ camera trong app Host mới có pin và nhiệt độ. Nhiệt độ 0 là máy không cho biết.
function describeHealth({ health }) {
  if (!health) return '';
  const parts = [`Pin ${health.battery}%${health.plugged ? ', đang cắm sạc' : ', không cắm sạc'}`];
  if (health.temperature) parts.push(`${Math.round(health.temperature)} °C`);
  if (health.problems.includes('hot')) parts.push('đang nóng nên giữ chất lượng thấp, tắt đèn');
  return parts.join(' · ');
}

// Trạm chỉ có state khi điện thoại đang nối, và live còn đúng thêm vài giây sau gói hình cuối,
// nên phải hỏi "có đang tạm dừng không" trước khi tin live.
function describe(cam) {
  if (cam.state && !cam.state.capturing && troubles(cam).includes('too_hot')) return ['Quá nóng', 'bad', 'Máy quá nóng nên tạm dừng quay. Nguội lại sẽ tự quay tiếp.'];
  if (cam.state && !cam.state.capturing) return ['Tạm dừng', 'warn', 'Đang tạm dừng quay'];
  if (cam.live) return ['Đang quay', 'good', ''];
  if (cam.state) return ['Đang chờ hình', 'warn', 'Camera đã nối, đang chờ hình'];
  return ['Mất kết nối', 'bad', 'Camera mất kết nối. Hình sẽ tự hiện lại khi camera nối được.'];
}

// ---- hình trực tiếp ----

const player = { pc: null, id: null, frames: 0, still: 0 };

function stopPlayer() {
  player.pc?.close();
  Object.assign(player, { pc: null, id: null, frames: 0, still: 0 });
  $('video').srcObject = null;
}

async function startPlayer(id) {
  stopPlayer();
  const pc = newPeer();
  Object.assign(player, { pc, id });
  pc.addTransceiver('video', { direction: 'recvonly' });
  pc.ontrack = (e) => {
    if (player.pc === pc) $('video').srcObject = new MediaStream([e.track]);
  };
  try {
    await connect(pc, url(id, 'watch'));
  } catch {
    if (player.pc === pc) stopPlayer(); // vòng canh bên dưới sẽ thử lại
    else pc.close();
  }
}

// watchPlayer giữ cho hình chạy. Dựa vào số khung giải mã được chứ không dựa vào trạng thái
// kết nối: khi camera nối lại, trình duyệt vẫn báo "connected" trong lúc hình đã đứng.
async function watchPlayer() {
  const cam = current();
  if (document.hidden || !cam?.live || offline) {
    // Chủ tạm dừng thì giữ đường truyền để quay tiếp là có hình ngay; còn lại thì bỏ.
    if (cam?.id !== player.id || !cam?.state || offline) stopPlayer();
    player.still = STALE; // khung đang nằm trên màn hình là hình cũ, che tới khi có khung mới
    return;
  }
  if (player.id !== cam.id) return void startPlayer(cam.id);
  if (!player.pc) return;
  let frames = 0;
  for (const s of (await player.pc.getStats()).values()) if (s.type === 'inbound-rtp') frames = s.framesDecoded ?? 0;
  player.still = frames > player.frames ? 0 : player.still + 1;
  player.frames = frames;
  if (player.still >= STALE + 4) startPlayer(cam.id);
}

function drawStage() {
  const cam = current();
  let text = '';
  if (offline) text = offline;
  else if (!cam) text = cameras.length ? 'Chọn một camera để xem' : 'Chưa có hình';
  else text = describe(cam)[2] || (player.frames && player.still < STALE ? '' : 'Đang nối tới camera');
  $('cover').textContent = text;
  show($('cover'), Boolean(text));
  const picture = !text;
  $('zoneEdit').disabled = !picture || cam.state?.zoom !== 1;
  // Đang vẽ vùng thì cất hai nút này, vì chúng nằm đè lên các ô ở góc.
  show($('rotate'), picture && !painter.camera);
  show($('full'), picture && !painter.camera && fullscreen.available($('stage'), $('video')));
  rotation($('video'), picked, cam?.rotation);
  if (painter.camera) painter.redraw(cam);
  fitStage($('video'));
}

$('video').addEventListener('resize', () => fitStage($('video')));
$('rotate').addEventListener('click', () => {
  rotate(picked);
  drawStage();
});
$('full').addEventListener('click', () => fullscreen.toggle($('stage'), $('video')));

// ---- danh sách và điều khiển ----

let drawnList = '';
function drawList() {
  const key = JSON.stringify([picked, cameras.map((c) => [c.id, c.name, c.approved, describe(c)])]);
  if (key === drawnList) return; // vẽ lại khi không có gì đổi sẽ làm mất chỗ đang bấm
  drawnList = key;
  $('cameras').replaceChildren(...cameras.map((c) => {
    if (!c.approved) {
      const li = el('li', {}, el('span', { className: 'pending' }, `${c.name} `, el('span', { className: 'state warn' }, 'chờ duyệt')));
      if (me.manage) {
        li.append(
          el('button', { type: 'button', className: 'primary', onclick: () => act(() => api('POST', url(c.id, 'approve')), `Đã duyệt ${c.name}`) }, 'Duyệt'),
          el('button', { type: 'button', onclick: () => act(() => api('DELETE', `/api/cameras/${encodeURIComponent(c.id)}`), `Đã từ chối ${c.name}`) }, 'Từ chối'),
        );
      }
      return li;
    }
    const [text, tone] = describe(c);
    const pick = el('button', { type: 'button', className: 'pick', onclick: () => choose(c.id) },
      el('span', {}, c.name), el('span', { className: `state ${tone}` }, text));
    pick.setAttribute('aria-current', String(c.id === picked));
    return el('li', {}, pick);
  }));
  show($('cameras'), cameras.length > 0);
  show($('empty'), cameras.length === 0);
}

// Nói rõ khi vùng đã vẽ đang không có tác dụng, để chủ không tưởng chỗ đó vẫn được bỏ qua.
function describeZone({ motion, state }) {
  if (state && state.zoom !== 1) return motion.ignore.length ? 'Đang phóng to nên tạm canh cả khung hình.' : 'Đưa phóng to về 1× để chọn.';
  if (!motion.ignore.length) return 'Đang canh cả khung hình.';
  if (state && state.lens !== motion.lens) return `Vùng đã chọn là của ống kính ${motion.lens === 'back' ? 'sau' : 'trước'}, nên đang canh cả khung hình.`;
  return `Đang bỏ qua ${Math.max(1, Math.round((motion.ignore.length / 144) * 100))}% khung hình.`;
}

function drawCurrent() {
  const cam = current();
  // Camera, ống kính hay độ phóng đổi giữa chừng thì các ô không còn đúng chỗ đang nhìn.
  if (painter.camera && (cam?.id !== painter.camera.id || cam.state && (cam.state.lens !== painter.lens || cam.state.zoom !== 1))) {
    painter.close();
    say('Hình vừa đổi nên chưa lưu chỗ đang chọn. Hãy chọn lại.', true);
  }
  show($('zone'), Boolean(painter.camera));
  show($('current'), !painter.camera && (Boolean(cam) || Boolean($('message').textContent)));
  show($('motion'), Boolean(cam) && me.manage);
  show($('controls'), Boolean(cam) && me.manage);
  show($('remove'), Boolean(cam) && me.manage && cam.id !== 'host'); // 'host' là chính máy đang phát trang này, không có gì để gỡ
  $('name').textContent = cam?.name ?? '';
  show($('replay'), Boolean(cam));
  if (cam) $('replay').href = playback(cam.id);
  show($('screen'), cam?.id === 'host' && screenOn);
  $('state').textContent = '';
  $('path').textContent = '';
  const health = cam && !offline ? describeHealth(cam) : '';
  $('health').textContent = health;
  $('health').className = troubles(cam ?? {}).length ? 'state bad' : 'soft';
  show($('health'), Boolean(health));
  if (!cam) return;
  const [text, tone] = describe(cam);
  $('state').textContent = text;
  $('state').className = `state ${tone}`;
  $('path').textContent = { direct: '· kết nối thẳng', relay: '· đang đi vòng, hình có thể chậm' }[cam.live ? cam.path : ''] ?? '';

  const s = cam.state;
  $('controls').disabled = !s || busy || Boolean(offline);
  $('capture').textContent = s && !s.capturing ? 'Quay tiếp' : 'Tạm dừng quay';
  for (const b of document.querySelectorAll('[data-lens]')) b.setAttribute('aria-pressed', String(s?.lens === b.dataset.lens));
  show($('torch'), typeof s?.torch === 'boolean');
  $('torch').setAttribute('aria-pressed', String(s?.torch === true));
  show($('zoomRow'), (s?.zoom_max ?? 1) > 1);
  if (s && !sliding) {
    $('zoom').max = s.zoom_max;
    $('zoom').value = s.zoom;
    $('zoomOut').textContent = `${s.zoom}×`;
  }
  if (s) $('quality').value = s.quality;
  $('motion').disabled = busy || Boolean(offline);
  $('sensitivity').value = cam.motion.sensitivity;
  $('zoneNote').textContent = describeZone(cam);
}

function draw() {
  drawList();
  drawCurrent();
  drawStage();
}

function say(text, bad = false) {
  $('message').textContent = text;
  $('message').classList.toggle('error', bad);
}

function choose(id) {
  picked = id;
  localStorage.setItem(PICKED, id);
  say('');
  draw();
  watchPlayer();
}

async function act(work, done = '') {
  if (busy) return;
  busy = true;
  say('');
  draw();
  try {
    const result = await work();
    say(typeof done === 'function' ? done(result) : done);
  } catch (err) {
    say(err.message, true);
  }
  busy = false;
  await refresh();
}

const saveMotion = (cam, change) => act(
  () => api('PUT', url(cam.id, 'motion'), JSON.stringify({ ...cam.motion, ...change })),
  ({ applied }) => (applied ? 'Đã lưu, máy camera dùng ngay' : 'Đã lưu nhưng máy camera chưa nhận. Khi nối lại máy sẽ tự nhận; nếu máy đó đang mở trang camera từ lâu thì tải lại trang.'),
);

const control = (action, value) => act(() => api('POST', url(picked, 'control'), JSON.stringify({ action, value })));

$('capture').addEventListener('click', () => control('capture', !current().state.capturing));
$('torch').addEventListener('click', () => control('torch', !current().state.torch));
$('quality').addEventListener('change', (e) => control('quality', e.target.value));
for (const b of document.querySelectorAll('[data-lens]')) b.addEventListener('click', () => control('lens', b.dataset.lens));
$('zoom').addEventListener('input', (e) => {
  sliding = true;
  $('zoomOut').textContent = `${e.target.value}×`;
});
$('zoom').addEventListener('change', async (e) => {
  await control('zoom', Number(e.target.value));
  sliding = false;
  draw();
});

$('sensitivity').addEventListener('change', (e) => saveMotion(current(), { sensitivity: e.target.value }));
$('zoneEdit').addEventListener('click', () => {
  const cam = current();
  const { lens } = cam.state;
  $('zoneError').textContent = '';
  say('');
  painter.open(cam, lens, cam.motion.lens === lens ? cam.motion.ignore : []);
  draw();
  $('stage').scrollIntoView({ block: 'nearest' });
});
$('zoneClear').addEventListener('click', () => {
  painter.clear();
  $('zoneError').textContent = '';
});
$('grid').addEventListener('pointerdown', () => ($('zoneError').textContent = ''));
$('zoneCancel').addEventListener('click', () => {
  painter.close();
  draw();
});
$('zoneSave').addEventListener('click', () => {
  if (painter.full) {
    $('zoneError').textContent = 'Chừa lại ít nhất một ô, nếu không camera sẽ không bao giờ báo.';
    return;
  }
  const change = { lens: painter.lens, ignore: painter.ignore };
  painter.close();
  saveMotion(current(), change);
});

$('remove').addEventListener('click', async () => {
  const cam = current();
  const sure = await confirmed(`Gỡ ${cam.name}? Hình tắt ngay và máy đó phải xin duyệt lại mới quay được. Ảnh sự kiện cũ vẫn giữ.`, 'Gỡ camera');
  if (sure) act(() => api('DELETE', `/api/cameras/${encodeURIComponent(cam.id)}`), `Đã gỡ ${cam.name}`);
});

// ---- sự kiện ----

const when = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' });

let drawnEvents = '';
function drawEvents() {
  const some = events.slice(0, shown);
  const names = Object.fromEntries(cameras.map((c) => [c.id, c.name]));
  const key = JSON.stringify([some.map((e) => e.id), names, events.length > shown]);
  if (key === drawnEvents) return;
  drawnEvents = key;
  $('events').replaceChildren(...some.map((e) => {
    const src = `/api/events/${encodeURIComponent(e.id)}/snapshot`;
    const text = `${when.format(new Date(e.at))} · ${names[e.camera_id] ?? 'Camera đã gỡ'}`;
    const open = () => {
      $('photoImg').src = src;
      $('photoImg').alt = text;
      $('photoText').textContent = text;
      $('photoReplay').href = playback(e.camera_id, Date.parse(e.at));
      $('photo').showModal();
    };
    return el('li', {}, el('button', { type: 'button', onclick: open }, el('img', { src, alt: '', loading: 'lazy' }), el('span', {}, text)));
  }));
  show($('noEvents'), events.length === 0);
  show($('more'), events.length > shown);
}
$('more').addEventListener('click', () => {
  shown += PAGE;
  drawEvents();
});

// ---- vòng cập nhật ----

async function refresh() {
  try {
    cameras = await api('GET', '/api/cameras');
    offline = '';
  } catch (err) {
    offline = err.status === 403 ? 'Máy này không còn quyền xem.' : `${err.message}. Đang thử lại…`;
  }
  if (!current()?.approved) picked = (cameras.find((c) => c.live) ?? cameras.find((c) => c.approved))?.id ?? null;
  draw();
  if (drawnEvents) drawEvents(); // sự kiện có thể về trước tên camera
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) stopPlayer(); // không tải hình khi không ai nhìn
  else refresh().then(watchPlayer);
});

async function init() {
  while (!me) {
    try {
      me = await api('GET', '/api/me');
    } catch (err) {
      $('cover').textContent = `${err.message}. Đang thử lại…`;
      await wait(3000);
    }
  }
  $('cameraUrl').textContent = `${location.origin}/camera`;
  show($('emptyHow'), me.manage);
  show($('useThis'), (me.register) && window.isSecureContext); // trang không mã hoá thì trình duyệt không cho mở ống kính
  if (me.manage) {
    startGuests();
    everyVisible(5000, async () => {
      screenOn = (await api('GET', '/api/screen')).on;
      drawCurrent();
    });
  }
  everyVisible(2000, refresh);
  everyVisible(1000, async () => {
    await watchPlayer();
    drawStage();
  });
  everyVisible(10000, async () => {
    events = await newerEvents(events);
    drawEvents();
  });
}
init();
