// Phần dùng chung của trang camera và trang xem.

export const $ = (id) => document.getElementById(id);
export const wait = (ms) => new Promise((done) => setTimeout(done, ms));

// api gọi trạm; lỗi mang theo mã trả về và câu giải thích của trạm.
export async function api(method, path, body) {
  let r;
  try {
    r = await fetch(path, { method, body, signal: AbortSignal.timeout(15000) });
  } catch {
    throw Object.assign(new Error('Không kết nối được trạm'), { status: 0 });
  }
  if (r.ok && r.headers.get('content-type') === 'image/jpeg') return r.blob();
  const text = await r.text();
  if (!r.ok) {
    const reason = text.trim() || `trạm báo lỗi ${r.status}`;
    throw Object.assign(new Error(reason[0].toUpperCase() + reason.slice(1)), { status: r.status });
  }
  return r.headers.get('content-type')?.includes('json') ? JSON.parse(text) : text;
}

// connect bắt tay WebRTC với trạm. Hình chỉ đi trong Tailscale nên không khai máy chủ trung gian nào.
export async function connect(pc, path) {
  await pc.setLocalDescription();
  if (pc.iceGatheringState !== 'complete') {
    await Promise.race([
      wait(2000),
      new Promise((done) => pc.addEventListener('icegatheringstatechange', () => pc.iceGatheringState === 'complete' && done())),
    ]);
  }
  const sdp = await api('POST', path, pc.localDescription.sdp);
  await pc.setRemoteDescription({ type: 'answer', sdp });
}

export const newPeer = () => new RTCPeerConnection({ iceServers: [] });

export function show(el, visible) {
  el.hidden = !visible;
}

// el dựng thẻ. Chữ do người dùng đặt (tên camera) luôn vào dạng chữ, không bao giờ dạng HTML.
export function el(tag, props = {}, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
}

// confirmed hỏi lại trước một việc khó hoàn tác, dùng hộp #confirm của trang.
export function confirmed(question, yes) {
  const box = $('confirm');
  $('confirmText').textContent = question;
  $('confirmYes').textContent = yes;
  box.returnValue = '';
  box.showModal();
  return new Promise((done) => box.addEventListener('close', () => done(box.returnValue === 'yes'), { once: true }));
}

export async function everyVisible(ms, work) {
  for (;;) {
    if (!document.hidden) await work().catch((err) => console.error(err));
    await wait(ms);
  }
}

// newerEvents chỉ hỏi trạm phần sự kiện mới hơn những gì đã có, để trang mở cả ngày không tốn 4G.
export async function newerEvents(have, from = null) {
  const since = have[0]?.at ?? from;
  const fresh = await api('GET', `/api/events${since ? `?${new URLSearchParams({ from: since })}` : ''}`);
  const known = new Set(have.map((e) => e.id));
  return [...fresh.filter((e) => !known.has(e.id)), ...have];
}

// ---- xoay hình: nhớ riêng cho từng camera, dùng chung cho xem trực tiếp và xem lại ----

const TURNED = 'xoay-hinh';
const turns = () => JSON.parse(localStorage.getItem(TURNED) ?? '{}');

export function rotate(camera) {
  const all = turns();
  all[camera] = ((all[camera] ?? 0) + 90) % 360;
  localStorage.setItem(TURNED, JSON.stringify(all));
}

// base là góc máy quay tự báo; góc người xem bấm thêm thì cộng vào.
// Trả về góc đang hiện.
export function rotation(video, camera, base = 0) {
  const turn = (base + (turns()[camera] ?? 0)) % 360;
  video.style.transform = turn ? `rotate(${turn}deg)` : '';
  video.classList.toggle('quarter', turn % 180 !== 0);
  return turn;
}

/** Điện thoại dựng đứng cho hình dọc: khung ngang sẽ ép hình còn một dải nhỏ, nên khung đổi theo hình. */
export function fitStage(video) {
  if (!video.videoWidth) return;
  const upright = video.videoHeight > video.videoWidth;
  video.closest('.stage').classList.toggle('tall', upright !== video.classList.contains('quarter'));
}

export const fullscreen = {
  available: (stage, video) => Boolean(stage.requestFullscreen || video.webkitEnterFullscreen),
  toggle(stage, video) {
    if (document.fullscreenElement) document.exitFullscreen();
    else if (stage.requestFullscreen) stage.requestFullscreen();
    else video.webkitEnterFullscreen(); // iPhone chỉ phóng được riêng thẻ video
  },
};
