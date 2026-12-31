import { $, api, connect, newPeer, show, wait } from './chung.js';
import { Lens, QUALITY } from './ong-kinh.js';
import { MotionWatch } from './su-kien.js';
import { DEFAULT_SETTINGS } from './vung.js';

const REMEMBER = 'dang-lam-camera'; // để máy tự quay lại sau khi trang bị tải lại hay mất điện
const lens = new Lens(() => recoverLens());

let running = false;
let capturing = true;
let approved = false;
let pc = null;
let channel = null;
let sender = null;
let wakeLock = null;
const motion = new MotionWatch($('preview'), lens, () => running && approved && capturing);

const status = (text) => ($('status').textContent = text);

function fail(text) {
  $('error').textContent = text ?? '';
  show($('error'), Boolean(text));
}

function showPart(name) {
  show($('start'), name === 'start');
  show($('run'), name === 'run');
}

function lensError(err) {
  switch (err.name) {
    case 'NotAllowedError': return 'Trình duyệt chưa được phép dùng camera. Mở cài đặt của trang này, cho phép Camera rồi thử lại.';
    case 'NotFoundError': return 'Máy này không có ống kính nào dùng được.';
    case 'NotReadableError': return 'Ống kính đang bị ứng dụng khác dùng. Đóng ứng dụng đó rồi thử lại.';
    default: return err.message;
  }
}

// ---- ống kính ----

async function useTrack() {
  motion.reset();
  $('preview').srcObject = lens.track ? new MediaStream([lens.track]) : null;
  if (!sender) return;
  await sender.replaceTrack(lens.track);
  const q = QUALITY[lens.quality];
  const p = sender.getParameters();
  if (p.encodings?.length) {
    p.encodings[0].maxBitrate = q.bitrate;
    p.encodings[0].maxFramerate = q.fps;
    await sender.setParameters(p).catch(() => {}); // máy cũ không nhận thì vẫn quay được, chỉ tốn băng thông hơn
  }
}

async function recoverLens() {
  if (!running || !capturing) return;
  status('Ống kính bị ngắt, đang mở lại');
  for (let i = 0; running && capturing && i < 5; i++) {
    try {
      await lens.open();
      await useTrack();
      fail();
      status(channel?.readyState === 'open' ? 'Đang quay' : 'Đang nối lại với trạm');
      tellState();
      return;
    } catch (err) {
      fail(lensError(err));
      await wait(2000 * (i + 1));
    }
  }
}

async function keepAwake() {
  if (!running || document.hidden) return;
  try {
    wakeLock = await navigator.wakeLock.request('screen');
    show($('sleepy'), false);
  } catch {
    show($('sleepy'), true);
  }
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden || !running) return;
  keepAwake();
  if (capturing && (!lens.track || lens.track.readyState === 'ended' || lens.track.muted)) recoverLens();
});

// ---- lệnh từ chủ ----

const commands = {
  lens: (v) => lens.setLens(v),
  torch: (v) => lens.setTorch(v),
  zoom: (v) => lens.setZoom(v),
  quality: (v) => lens.setQuality(v),
  motion: (v) => motion.follow(v),
  async capture(on) {
    if (on === capturing) return;
    if (on) await lens.open();
    else lens.close(); // tắt hẳn ống kính, không chỉ ngừng gửi
    capturing = on;
    status(on ? 'Đang quay' : 'Chủ đã tạm dừng quay');
  },
};

const send = (msg) => channel?.readyState === 'open' && channel.send(JSON.stringify(msg));

function tellState() {
  send({
    type: 'state',
    state: { lens: lens.lens, torch: lens.torch, zoom: lens.zoom, zoom_max: lens.range.max, quality: lens.quality, capturing },
  });
}

let queue = Promise.resolve(); // hai lệnh cùng đòi đổi ống kính một lúc thì làm lần lượt
function onCommand({ data }) {
  queue = queue.then(async () => {
    const { id, action, value } = JSON.parse(data);
    try {
      await commands[action](value);
      if (action !== 'motion') await useTrack(); // hình không đổi thì đừng bắt bộ canh học lại cảnh
      send({ type: 'reply', id, ok: true });
    } catch (err) {
      await useTrack().catch(() => {});
      send({ type: 'reply', id, ok: false, error: lensError(err) });
    }
    tellState();
  }).catch((err) => console.error(err));
}

// ---- kết nối với trạm ----

function closePeer() {
  pc?.close();
  pc = channel = sender = null;
}

async function publish() {
  closePeer();
  const peer = (pc = newPeer());
  const dc = (channel = peer.createDataChannel('control'));
  sender = peer.addTransceiver('video', { direction: 'sendonly' }).sender;
  await useTrack();
  dc.onmessage = onCommand;
  const opened = new Promise((done, stop) => {
    dc.onopen = () => {
      // Trạm coi máy vừa nối là đang dùng mức mặc định, và chỉ gửi xuống khi chủ đã đặt khác.
      queue = queue.then(() => motion.follow(DEFAULT_SETTINGS));
      done();
    };
    setTimeout(() => stop(new Error('Trạm không trả lời')), 10000);
  });
  opened.catch(() => {});
  await connect(peer, '/api/publish');
  approved = true; // trạm chỉ nhận hình của máy đã duyệt
  await opened;
  await useTrack(); // có trình duyệt chỉ nhận giới hạn băng thông sau khi đã bắt tay
  tellState();
}

// lost chờ tới khi mất kết nối. Kênh lệnh đóng là dấu hiệu sớm nhất;
// connectionState còn báo "connected" một lúc sau khi trạm đã ngắt.
function lost() {
  const peer = pc;
  return new Promise((done) => {
    channel.onclose = done;
    let timer;
    peer.onconnectionstatechange = () => {
      clearTimeout(timer);
      if (['failed', 'closed'].includes(peer.connectionState)) done();
      if (peer.connectionState === 'disconnected') timer = setTimeout(done, 3000);
    };
  });
}

async function waitForApproval() {
  approved = false;
  status('Chờ duyệt. Mở trạm trên máy của chủ rồi bấm Duyệt.');
  while (running) {
    const me = await api('GET', '/api/me').catch(() => null);
    if (me && !me.camera) return stop('Chủ đã từ chối hoặc gỡ máy này.');
    if (me?.camera.approved) return;
    await wait(2000);
  }
}

async function run() {
  running = true;
  localStorage.setItem(REMEMBER, '1');
  showPart('run');
  keepAwake();
  for (let delay = 1000; running; delay = Math.min(delay * 2, 15000)) {
    try {
      status('Đang nối với trạm');
      await publish();
      fail();
      status(capturing ? 'Đang quay' : 'Chủ đã tạm dừng quay');
      delay = 1000;
      await lost();
    } catch (err) {
      if (err.status === 403) {
        await waitForApproval();
        delay = 500;
        continue;
      }
      if (err.status === 400) fail('Trình duyệt này không gửi được hình kiểu H.264. Thử Chrome hoặc Safari bản mới.');
    }
    if (!running) return;
    status('Mất kết nối với trạm, đang thử lại');
    await wait(delay);
  }
}

function stop(reason) {
  running = false;
  approved = false;
  capturing = true;
  localStorage.removeItem(REMEMBER);
  closePeer();
  lens.close();
  wakeLock?.release().catch(() => {});
  show($('dark'), false);
  show($('sleepy'), false);
  showPart('start');
  fail(reason);
}

$('form').addEventListener('submit', async (e) => {
  e.preventDefault();
  $('begin').disabled = true;
  fail();
  try {
    await lens.open(); // phải mở ngay trong cú bấm, nếu không iPhone từ chối
    await useTrack();
    const cam = await api('POST', '/api/cameras/register', JSON.stringify({ name: $('name').value }));
    $('camName').textContent = cam.name;
    run();
  } catch (err) {
    lens.close();
    fail(lensError(err));
  } finally {
    $('begin').disabled = false;
  }
});

$('dim').addEventListener('click', () => {
  show($('dark'), true);
  $('dark').focus();
});
$('dark').addEventListener('click', () => {
  show($('dark'), false);
  $('dim').focus();
});

async function init() {
  if (!navigator.mediaDevices?.getUserMedia) {
    fail('Trình duyệt không cho mở camera ở đây. Mở trạm bằng địa chỉ https://… rồi thử lại.');
    return;
  }
  let me;
  while (!me) {
    try {
      me = await api('GET', '/api/me');
      fail();
    } catch (err) {
      fail(`${err.message}. Đang thử lại…`);
      await wait(3000);
    }
  }
  $('name').value = me.camera?.name ?? '';
  show($('ownerNote'), me.view);
  if (me.camera && localStorage.getItem(REMEMBER)) {
    try {
      await lens.open();
      await useTrack();
      $('camName').textContent = me.camera.name;
      run();
      return;
    } catch { /* trình duyệt đòi bấm lại: hiện nút */ }
  }
  showPart('start');
}
init();
