// Chạy: node --test hub/web/chuyen-dong.test.mjs
// Mọi ca dùng cấu hình mặc định, 4 khung mỗi giây, nền có nhiễu hạt như camera ban đêm.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { DEFAULTS, MotionDetector } from './chuyen-dong.js';

const { width: W, height: H } = DEFAULTS;
const STEP = 250;

function may() {
  const d = new MotionDetector();
  let seed = 7;
  let now = 1_000_000;
  const nhieu = () => ((seed = (seed * 1103515245 + 12345) % 2 ** 31) / 2 ** 31) * 12 - 6; // ±6 mức xám
  return {
    d,
    // quay cho máy xem số giây hình; ve(i) trả { sang, vat: [x, y, rộng, cao, mức xám] }.
    // Trả về giây thứ mấy có báo động.
    quay(giay, ve = () => ({})) {
      const bao = [];
      for (let i = 0; i < (giay * 1000) / STEP; i++, now += STEP) {
        const { sang = 0, vat, nen = (x) => 70 + (x % 24) * 3 } = ve(i);
        const g = new Uint8ClampedArray(W * H);
        for (let y = 0; y < H; y++) {
          for (let x = 0; x < W; x++) {
            const trong = vat && x >= vat[0] && x < vat[0] + vat[2] && y >= vat[1] && y < vat[1] + vat[3];
            g[y * W + x] = (trong ? vat[4] : nen(x, y)) + sang + nhieu();
          }
        }
        if (d.check(g, now)) bao.push((i * STEP) / 1000);
      }
      return bao;
    },
  };
}

// Người cao hơn nửa khung, đi ngang qua đi lại trong khung hình.
const nguoiDi = (i) => ({ vat: [Math.round(40 + 38 * Math.sin(i / 8)), 18, 12, 32, 190] });

test('cảnh đứng yên, chỉ có nhiễu hạt: không báo', () => {
  assert.deepEqual(may().quay(60), []);
});

test('người đi vào khung: báo đúng một lần, trong vòng 1 giây', () => {
  const m = may();
  assert.deepEqual(m.quay(5), []);
  const bao = m.quay(6, nguoiDi);
  assert.equal(bao.length, 1);
  assert.ok(bao[0] <= 1, `báo ở giây ${bao[0]}`);
});

test('bật đèn, cả khung sáng lên: không báo', () => {
  const m = may();
  assert.deepEqual(m.quay(5), []);
  assert.deepEqual(m.quay(20, () => ({ sang: 60 })), []);
});

test('người đi lại liên tục: cách 30 giây mới báo lại', () => {
  const m = may();
  m.quay(5);
  const bao = m.quay(70, nguoiDi);
  assert.equal(bao.length, 3);
  assert.ok(bao[1] - bao[0] >= 30 && bao[2] - bao[1] >= 30, `báo ở các giây ${bao}`);
});

test('vệt sáng loé đúng một khung: không báo', () => {
  const m = may();
  m.quay(5);
  assert.deepEqual(m.quay(10, (i) => (i === 4 ? { vat: [20, 10, 30, 30, 230] } : {})), []);
});

test('vật nhỏ như lá cây, côn trùng: không báo', () => {
  const m = may();
  m.quay(5);
  assert.deepEqual(m.quay(30, (i) => ({ vat: [30 + (i % 20), 20 + (i % 3), 3, 3, 190] })), []);
});

test('đổi ống kính: cảnh mới không bị coi là chuyển động, nhưng người đi vào sau đó vẫn báo', () => {
  const m = may();
  m.quay(5);
  const canhMoi = (x, y) => 150 - (y % 18) * 4;
  m.d.reset();
  assert.deepEqual(m.quay(10, () => ({ nen: canhMoi })), []);
  assert.equal(m.quay(6, (i) => ({ ...nguoiDi(i), nen: canhMoi, vat: [...nguoiDi(i).vat.slice(0, 4), 20] })).length, 1);
});
