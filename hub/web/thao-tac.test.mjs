import assert from 'node:assert/strict';
import test from 'node:test';
import { gesture } from './thao-tac.js';

const box = { left: 100, top: 50, width: 200, height: 400 };
const at = (x, y, t) => ({ x, y, t, box });

test('chạm, giữ và vuốt được phân biệt đúng', () => {
  assert.deepEqual(gesture(at(200, 150, 0), at(204, 153, 120)), { action: 'tap', x: 0.5, y: 0.25 });
  assert.deepEqual(gesture(at(200, 150, 0), at(200, 150, 700)), { action: 'hold', x: 0.5, y: 0.25 });
  assert.deepEqual(gesture(at(200, 400, 0), at(200, 100, 300.4)), { action: 'swipe', x: 0.5, y: 0.875, x2: 0.5, y2: 0.125, ms: 300 });
});

test('kéo ra ngoài ảnh hay vẩy rất nhanh vẫn là thao tác trạm nhận', () => {
  assert.deepEqual(gesture(at(100, 50, 0), at(900, -20, 8)), { action: 'swipe', x: 0, y: 0, x2: 1, y2: 0, ms: 50 });
  assert.equal(gesture(at(110, 60, 0), at(290, 440, 9000)).ms, 5000);
});
