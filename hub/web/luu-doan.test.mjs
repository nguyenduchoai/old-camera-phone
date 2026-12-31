// Chạy: node --test hub/web/luu-doan.test.mjs
// Nút "Lưu về máy" ở trang xem lại: lưu một khoảng tính từ chỗ đang xem.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clipName, clipRange, clipUrl, LENGTHS } from './luu-doan.js';

const T = Date.parse('2027-01-05T21:00:00+07:00');
const doan = (tu, giay, them = {}) => ({ id: `d${tu}`, start: T + tu * 1000, seconds: giay, ...them });
// Kết quả tính bằng giây kể từ T cho dễ đọc.
const khoang = (at, giay, ds) => {
  const r = clipRange(T + at * 1000, giay, ds);
  return r && [(r.from - T) / 1000, (r.to - T) / 1000];
};
const MOT_GIO = Array.from({ length: 60 }, (_, i) => doan(i * 60, 60));

test('cho chọn 30 giây, 1 phút, 5 phút; trạm không gửi dài hơn 5 phút', () => {
  assert.deepEqual(LENGTHS, [30, 60, 300]);
});

test('lưu từ chỗ đang xem trở đi, vắt qua nhiều tệp ghi', () => {
  assert.deepEqual(khoang(100, 30, MOT_GIO), [100, 130]);
  assert.deepEqual(khoang(100, 300, MOT_GIO), [100, 400]);
});

test('gần hết hình thì lùi lại cho đủ độ dài, không chờ hình chưa quay', () => {
  assert.deepEqual(khoang(3590, 30, MOT_GIO), [3570, 3600]);
  assert.deepEqual(khoang(3600, 60, MOT_GIO), [3540, 3600]); // vừa xem tới hiện tại
});

test('cả camera chỉ có ít hình thì lưu hết chỗ đang có', () => {
  assert.deepEqual(khoang(5, 300, [doan(0, 12)]), [0, 12]);
});

test('đang đứng ở chỗ không có hình thì lưu từ đoạn kế tiếp', () => {
  assert.deepEqual(khoang(200, 30, [doan(0, 60), doan(600, 60), doan(1200, 60)]), [600, 630]);
});

test('lùi lại không được vượt qua chỗ trống sang hình cũ của lúc khác', () => {
  // Hình sáng rồi nghỉ 9 phút: 5 giây cuối cùng thì chỉ lưu đoạn cuối, không kèm hình trước lúc nghỉ.
  assert.deepEqual(khoang(615, 60, [doan(0, 60), doan(600, 20)]), [600, 620]);
});

test('khe hở nhỏ giữa hai tệp ghi không tính là chỗ trống', () => {
  const ds = [doan(0, 59.8), doan(60, 59.9), doan(120, 10)];
  assert.deepEqual(khoang(125, 60, ds), [70, 130]);
});

test('lưu tới giữa một chỗ trống thì dừng ở chỗ hết hình', () => {
  assert.deepEqual(khoang(40, 60, [doan(0, 60), doan(600, 60)]), [0, 60]);
});

test('không có hình thì không có gì để lưu', () => {
  assert.equal(khoang(0, 30, []), null);
  assert.equal(khoang(100, 30, [doan(0, 0)]), null); // đoạn vừa mở, chưa có giây nào
});

test('địa chỉ mang đúng camera và giờ, mã lạ không chen được tham số', () => {
  const u = new URL(clipUrl('a&to=x', { from: T, to: T + 30_000 }), 'http://100.64.0.2');
  assert.equal(u.pathname, '/api/clip');
  assert.equal(u.searchParams.get('camera'), 'a&to=x');
  assert.equal(Date.parse(u.searchParams.get('from')), T);
  assert.equal(Date.parse(u.searchParams.get('to')), T + 30_000);
  assert.deepEqual([...u.searchParams.keys()], ['camera', 'from', 'to']);
});

test('tên tệp có tên camera và giờ trên máy đang xem, xếp theo tên là theo giờ', () => {
  const at = new Date(2027, 0, 5, 9, 7, 3).getTime();
  assert.equal(clipName('Sân trước', at), 'Sân trước 2027-01-05 09.07.03.mp4');
});

test('tên camera lạ không làm hỏng tên tệp', () => {
  const at = new Date(2027, 0, 5, 21, 0, 0).getTime();
  assert.equal(clipName('../Cổng: 1/2\n"A"', at), 'Cổng 1 2 A 2027-01-05 21.00.00.mp4');
  assert.equal(clipName(' .. ', at), 'Camera 2027-01-05 21.00.00.mp4');
  assert.ok(new TextEncoder().encode(clipName('Ổ'.repeat(300), at)).length <= 200); // hệ thống tệp chỉ cho 255 byte
});
