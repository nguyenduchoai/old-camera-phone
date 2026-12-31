import { $, api, confirmed, el, everyVisible, show } from './chung.js';
import { qrMatrix } from './ma-qr.js';

let known = null; // danh sách khách đang hiện
let ends = 0; // giờ mã đang hiện hết hạn
let link = '';
let used = ''; // người vừa vào bằng mã đang hiện

async function drawGuests() {
  const guests = await api('GET', '/api/guests');
  if (known && String(guests) === String(known)) return; // vẽ lại khi không có gì đổi sẽ làm mất chỗ đang bấm
  const fresh = known && guests.find((g) => !known.includes(g));
  known = guests;
  if (fresh && link && Date.now() < ends) {
    used = fresh;
    tick();
  }
  $('guestList').replaceChildren(...guests.map((login) => {
    const remove = el('button', { type: 'button', className: 'danger', onclick: () => removeGuest(login) }, 'Xoá');
    remove.setAttribute('aria-label', `Xoá ${login}`);
    return el('li', {}, el('span', { className: 'who' }, login), remove);
  }));
  show($('noGuests'), guests.length === 0);
}

async function removeGuest(login) {
  if (!await confirmed(`Xoá ${login}? Người này mất quyền xem ngay. Muốn xem lại thì phải mời lại.`, 'Xoá')) return;
  try {
    await api('DELETE', `/api/guests/${encodeURIComponent(login)}`);
    await drawGuests();
  } catch (err) {
    $('guestError').textContent = err.message;
  }
}

async function newInvite() {
  $('guestError').textContent = '';
  try {
    const { code, seconds } = await api('POST', '/api/invites');
    ends = Date.now() + seconds * 1000;
    link = `${location.origin}/moi#${code}`;
    used = '';
    $('inviteLink').textContent = link;
    drawQr();
    tick();
    if (!$('invitation').open) $('invitation').showModal();
  } catch (err) {
    $('invitation').close();
    $('guestError').textContent = err.message;
  }
}

function drawQr() {
  const m = qrMatrix(link);
  show($('inviteQr'), Boolean(m));
  if (!m) return; // địa chỉ quá dài cho mã QR thì vẫn còn đường dẫn để gửi
  const edge = 4; // viền trắng, thiếu nó thì nhiều máy không nhận ra mã
  const dot = 8;
  const size = (m.length + 2 * edge) * dot;
  const c = $('inviteQr');
  c.width = c.height = size;
  const g = c.getContext('2d');
  g.fillStyle = '#fff';
  g.fillRect(0, 0, size, size);
  g.fillStyle = '#000';
  m.forEach((row, y) => row.forEach((on, x) => on && g.fillRect((x + edge) * dot, (y + edge) * dot, dot, dot)));
}

function tick() {
  if (!link) return;
  const left = Math.max(0, Math.ceil((ends - Date.now()) / 1000));
  const live = left > 0 && !used;
  const over = used ? `${used} đã vào xem. Mã này hết dùng, muốn mời thêm thì tạo mã khác.` : 'Mã đã hết hạn. Tạo mã khác để mời.';
  $('inviteLeft').textContent = live ? `Dùng được một lần, còn ${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}` : over;
  $('inviteQr').classList.toggle('spent', !live);
  show($('inviteCopy'), live);
  show($('inviteNew'), !live); // mỗi lúc một nút, để hàng nút không xuống dòng trên điện thoại
}

// navigator.clipboard chỉ có trên trang HTTPS, còn trang này thường mở bằng http trong Tailscale.
function copyLink() {
  getSelection().selectAllChildren($('inviteLink'));
  const ok = document.execCommand('copy');
  $('inviteCopy').textContent = ok ? 'Đã chép' : 'Bấm giữ đường dẫn để chép';
  setTimeout(() => { $('inviteCopy').textContent = 'Chép đường dẫn'; }, 2000);
}

export function startGuests() {
  show($('guests'), true);
  $('invite').addEventListener('click', newInvite);
  $('inviteNew').addEventListener('click', newInvite);
  $('inviteCopy').addEventListener('click', copyLink);
  everyVisible(3000, drawGuests);
  setInterval(tick, 1000);
}
