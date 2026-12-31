// Chạy: node --test hub/web/vung.test.mjs
// Cảnh quay giống chuyen-dong.test.mjs: 4 khung mỗi giây, nền có nhiễu hạt như camera ban đêm.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { DEFAULTS, MotionDetector } from './chuyen-dong.js';
import { cellAt, COLS, ignoredPixels, ROWS } from './vung.js';

const { width: W, height: H } = DEFAULTS;
const HD = { lens: 'back', zoom: 1, width: 1280, height: 720 };
const NEN = (x) => 70 + (x % 24) * 3;
const MUC = ['low', 'medium', 'high'];

// quay(giay, ve): ve(i, x, y) trả mức xám của một điểm, chưa kể nhiễu. Trả về giây thứ mấy có báo.
function may(sensitivity, ignored = null) {
  const d = new MotionDetector();
  d.configure({ sensitivity, ignored });
  let seed = 7;
  let now = 1_000_000;
  const nhieu = () => ((seed = (seed * 1103515245 + 12345) % 2 ** 31) / 2 ** 31) * 12 - 6;
  return {
    d,
    quay(giay, ve = (i, x) => NEN(x)) {
      const bao = [];
      for (let i = 0; i < giay * 4; i++, now += 250) {
        const g = new Uint8ClampedArray(W * H);
        for (let k = 0; k < g.length; k++) g[k] = ve(i, k % W, Math.floor(k / W)) + nhieu();
        if (d.check(g, now)) bao.push(i / 4);
      }
      return bao;
    },
  };
}

const trong = ([l, t, w, h], x, y) => x >= l && x < l + w && y >= t && y < t + h;
const vat = (hop, xam = 190) => (i, x, y) => (trong(hop(i), x, y) ? xam : NEN(x));
const diNgang = (rong, cao, tren) => vat((i) => [Math.round(40 + 38 * Math.sin(i / 8)), tren, rong, cao]);
const NGUOI = diNgang(12, 32, 18);
const CHO = diNgang(10, 8, 40); // chó: khoảng 1,5% khung
const MEO = diNgang(6, 5, 44); // mèo, hoặc người ở rất xa: khoảng 0,6% khung

// Các ô nằm trong khoảng cột [a, b).
const cot = (a, b) => Array.from({ length: COLS * ROWS }, (_, k) => k).filter((k) => k % COLS >= a && k % COLS < b);
const boQua = (ignore, khung = HD) => ignoredPixels({ sensitivity: 'medium', lens: 'back', ignore }, khung);

test('độ nhạy: thấp bỏ qua chó, vừa thì báo', () => {
  for (const [muc, muon] of [['low', 0], ['medium', 1], ['high', 1]]) {
    const m = may(muc);
    m.quay(5);
    assert.equal(m.quay(10, CHO).length, muon, `độ nhạy ${muc}`);
  }
});

test('độ nhạy: cao thấy cả mèo, vừa và thấp thì không', () => {
  for (const [muc, muon] of [['low', 0], ['medium', 0], ['high', 1]]) {
    const m = may(muc);
    m.quay(5);
    assert.equal(m.quay(10, MEO).length, muon, `độ nhạy ${muc}`);
  }
});

test('mức nào cũng thấy người đi vào, trong vòng 1,5 giây', () => {
  for (const muc of MUC) {
    const m = may(muc);
    m.quay(5);
    const bao = m.quay(6, NGUOI);
    assert.equal(bao.length, 1, `độ nhạy ${muc}`);
    assert.ok(bao[0] <= 1.5, `độ nhạy ${muc} báo ở giây ${bao[0]}`);
  }
});

test('mức nào cũng không báo vì nhiễu hạt, bật đèn hay loé sáng một khung', () => {
  for (const muc of MUC) {
    const m = may(muc);
    assert.deepEqual(m.quay(60), [], `${muc}: nhiễu hạt`);
    assert.deepEqual(m.quay(10, (i, x, y) => (i === 4 && trong([20, 10, 30, 30], x, y) ? 230 : NEN(x))), [], `${muc}: loé sáng`);
    assert.deepEqual(m.quay(20, (i, x) => NEN(x) + 60), [], `${muc}: bật đèn`);
  }
});

test('chuyển động trong vùng bỏ qua: không báo; bước ra khỏi vùng: báo', () => {
  const m = may('medium', boQua(cot(0, 8))); // nửa trái là đường cái
  m.quay(5);
  assert.deepEqual(m.quay(20, vat((i) => [(i * 2) % 34, 18, 12, 32])), [], 'xe cộ ngoài đường');
  const bao = m.quay(6, vat((i) => [Math.min(30 + i * 2, 80), 18, 12, 32]));
  assert.equal(bao.length, 1, 'người từ đường đi vào sân');
});

test('chỉ canh đúng một ô: người đứng chật ô đó vẫn báo', () => {
  const o = 4 * COLS + 8;
  const m = may('medium', boQua(cot(0, COLS).filter((k) => k !== o)));
  m.quay(5);
  assert.deepEqual(m.quay(10, vat((i) => [(i * 3) % 34, 18, 12, 32])), [], 'người đi chỗ khác');
  assert.equal(m.quay(6, vat(() => [45, 18, 12, 32])).length, 1, 'người đứng vào ô');
});

test('vùng bỏ qua chiếm phần lớn khung mà đổi sáng, như tivi hay đèn đường: không báo', () => {
  const m = may('medium', boQua(cot(0, 11)));
  m.quay(5);
  assert.deepEqual(m.quay(20, (i, x) => NEN(x) + (x < 66 && i % 8 < 4 ? 60 : 0)), [], 'tivi chớp');
  assert.deepEqual(m.quay(20, (i, x) => NEN(x) + 60), [], 'rồi có người bật đèn cả phòng');
});

test('có vùng bỏ qua thì bật đèn cả phòng vẫn không báo', () => {
  const m = may('medium', boQua(cot(0, 11)));
  m.quay(5);
  assert.deepEqual(m.quay(20, (i, x) => NEN(x) + 60), []);
});

test('bỏ vùng đi: xe đã đậu sẵn ở đó không bị coi là chuyển động', () => {
  const m = may('medium', boQua(cot(0, 8)));
  m.quay(5);
  const xe = vat(() => [5, 20, 30, 20]);
  assert.deepEqual(m.quay(240, xe), [], 'xe vào đậu trong vùng bỏ qua');
  m.d.configure({ sensitivity: 'medium', ignored: null });
  assert.deepEqual(m.quay(20, xe), [], 'vừa canh lại cả khung');
  assert.equal(m.quay(6, (i, x, y) => (trong([50, 18, 12, 32], x, y) ? 190 : xe(i, x, y))).length, 1, 'người đi vào sau đó');
});

test('chưa vẽ gì, đổi ống kính hoặc đang phóng to: canh cả khung', () => {
  const s = { sensitivity: 'medium', lens: 'back', ignore: cot(0, 8) };
  assert.ok(ignoredPixels(s, HD), 'đúng ống kính, không phóng to thì vùng phải có tác dụng');
  assert.equal(ignoredPixels({ ...s, ignore: [] }, HD), null);
  assert.equal(ignoredPixels(s, { ...HD, lens: 'front' }), null);
  assert.equal(ignoredPixels(s, { ...HD, zoom: 1.5 }), null);
});

// Các hàng của ảnh thu nhỏ bị bỏ qua ở cột x.
const hang = (p, x) => Array.from({ length: H }, (_, y) => y).filter((y) => p[y * W + x]);

test('hình 16:9: mỗi ô đúng 6 × 6 điểm, đếm từ góc trên bên trái', () => {
  const p = boQua([0, 143]);
  assert.equal(p.length, W * H);
  assert.equal(p.reduce((a, b) => a + b), 72);
  assert.deepEqual([hang(p, 0), hang(p, 5), hang(p, 6)], [[0, 1, 2, 3, 4, 5], [0, 1, 2, 3, 4, 5], []]);
  assert.deepEqual([hang(p, 89), hang(p, 90), hang(p, 95)], [[], [48, 49, 50, 51, 52, 53], [48, 49, 50, 51, 52, 53]]);
});

test('máy nóng hạ xuống hình 4:3: vùng vẫn đúng chỗ, dải thấy thêm ở trên và dưới vẫn được canh', () => {
  const thap = { ...HD, width: 640, height: 480 };
  const tren = hang(boQua(cot(0, COLS).filter((k) => k < COLS), thap), 40); // hàng ô trên cùng
  assert.ok(tren[0] === 7 && tren.at(-1) >= 10 && tren.at(-1) <= 11, `hàng ô đầu phủ các dòng ${tren}`);
  const duoi = hang(boQua(cot(0, COLS).filter((k) => k >= COLS * 8), thap), 40);
  assert.ok(duoi.at(-1) === 46, `hàng ô cuối phủ các dòng ${duoi}`);
});

test('điện thoại quay dọc: lưới nằm ở phần 9:16 giữa khung', () => {
  const p = boQua(cot(0, 1), { ...HD, width: 480, height: 640 }); // cột ô ngoài cùng bên trái
  const cacCot = Array.from({ length: W }, (_, x) => x).filter((x) => p[20 * W + x]);
  assert.ok(cacCot[0] === 12 && cacCot.at(-1) >= 15 && cacCot.at(-1) <= 16, `hai dải thấy thêm nằm bên trái và phải, cột ô đầu phủ ${cacCot}`);
  assert.equal(boQua(cot(0, 1), { ...HD, width: 720, height: 1280 })[0], 1, 'hình 9:16 thì lưới phủ hết');
});

test('chạm vào hình đã xoay: ra đúng ô của hình gốc', () => {
  const goc = (turn) => [[0.01, 0.01], [0.99, 0.01], [0.99, 0.99], [0.01, 0.99]].map(([x, y]) => cellAt(x, y, { turn, width: 1280, height: 720 }));
  assert.deepEqual(goc(0), [0, 15, 143, 128]);
  assert.deepEqual(goc(90), [128, 0, 15, 143]); // xoay theo chiều kim đồng hồ: góc dưới trái lên trên trái
  assert.deepEqual(goc(180), [143, 128, 0, 15]);
  assert.deepEqual(goc(270), [15, 143, 128, 0]);
});

test('chỗ chạm và chỗ bị bỏ qua là một, ở mọi cỡ hình; ngoài lưới thì không ra ô nào', () => {
  for (const [width, height] of [[1280, 720], [640, 480], [720, 1280], [480, 640]]) {
    let ngoai = 0;
    for (let k = 0; k < W * H; k += 7) {
      const o = cellAt(((k % W) + 0.5) / W, (Math.floor(k / W) + 0.5) / H, { turn: 0, width, height });
      if (o === null) {
        ngoai++;
        continue;
      }
      assert.ok(Number.isInteger(o) && o >= 0 && o < COLS * ROWS, `ô ${o}`);
      assert.equal(boQua([o], { ...HD, width, height })?.[k], 1, `hình ${width}×${height}, điểm ${k}, ô ${o}`);
    }
    if (width * 9 === height * 16 || height * 9 === width * 16) assert.equal(ngoai, 0);
    else assert.ok(ngoai > 0, `hình ${width}×${height} phải có dải ngoài lưới`);
  }
  for (const [x, y] of [[-0.1, 0.5], [1.1, 0.5], [0.5, -0.1], [0.5, 1.1], [0.5, 1], [1, 0.5]]) {
    const o = cellAt(x, y, { turn: 0, width: 1280, height: 720 });
    assert.ok(o === null || (o >= 0 && o < COLS * ROWS && x >= 0 && x <= 1 && y >= 0 && y <= 1), `chạm ${x}, ${y} ra ô ${o}`);
  }
});
