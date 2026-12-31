// So từng ô với mã do ZXing sinh ra (cùng phiên bản 6, mức M, mặt nạ 0): ZXing cũng là thư viện
// đọc mã trong app Remote, và nó không chung dòng mã nào với bản tự viết ở đây.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { qrMatrix } from './ma-qr.js';

const samples = readFileSync(new URL('../testdata/ma-qr-zxing.txt', import.meta.url), 'utf8').trim().split('# ').slice(1);

test('khớp từng ô với ZXing', () => {
  assert.equal(samples.length, 3);
  for (const s of samples) {
    const [text, ...rows] = s.trim().split('\n');
    assert.deepEqual(qrMatrix(text).map((r) => r.map(Number).join('')), rows, text);
  }
});

test('chữ dài hơn sức chứa thì báo không vẽ được', () => {
  assert.equal(qrMatrix('x'.repeat(107)), null);
});
