import { $, api, show } from './chung.js';

// Mã nằm sau dấu # nên trình duyệt không gửi nó trong địa chỉ, không lọt vào nhật ký nào.
const code = location.hash.slice(1);

function problem(title, line, retry = false) {
  $('title').textContent = title;
  $('line').textContent = line;
  show($('again'), retry);
}

async function join() {
  problem('Đang nhận lời mời', '');
  try {
    await api('POST', '/api/join', JSON.stringify({ code }));
    location.replace('/'); // thay luôn trang này để bấm quay lại không gặp mã đã dùng
  } catch (err) {
    if (err.status === 403) problem('Mã mời không dùng được', 'Mỗi mã chỉ dùng một lần và hết hạn sau vài phút. Nhờ chủ camera gửi mã mới.');
    else problem('Chưa nhận được lời mời', `${err.message}. Kiểm tra Tailscale đang bật rồi thử lại.`, true);
  }
}

$('again').addEventListener('click', join);
addEventListener('hashchange', () => location.reload()); // dán mã mới vào trang đang mở thì trình duyệt không tự tải lại
// Mở trang mà thiếu mã thì đừng hỏi trạm: trạm sẽ tính là một lần đoán sai mã của người khác.
if (code) join();
else problem('Đường dẫn thiếu mã mời', 'Mở lại đúng đường dẫn chủ camera đã gửi, chép đủ cả phần sau dấu #.');
