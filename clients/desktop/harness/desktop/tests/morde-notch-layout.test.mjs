import assert from 'node:assert/strict';
import { test } from 'node:test';
import { notchIconBounds, notchPopoverBounds, parseNativeNotchLayouts } from '../out/morde-notch-layout.js';

const display = {
  id: 7, internal: true,
  bounds: { x: 0, y: 0, width: 1512, height: 982 },
  workArea: { x: 0, y: 28, width: 1512, height: 954 },
};
const layout = {
  display_id: 7, safe_area_top: 38,
  auxiliary_top_left_area: { x: 0, y: 0, width: 620, height: 38 },
};

test('native screen layout parsing rejects malformed and oversized payloads', () => {
  assert.deepEqual(parseNativeNotchLayouts(null), []);
  assert.deepEqual(parseNativeNotchLayouts({ screens: [{ display_id: '7', safe_area_top: 38, auxiliary_top_left_area: layout.auxiliary_top_left_area }] }), []);
  assert.deepEqual(parseNativeNotchLayouts({ screens: Array(33).fill(layout) }), []);
  assert.deepEqual(parseNativeNotchLayouts({ screens: [layout] }), [layout]);
});

test('notch icon stays inside the internal display auxiliary area', () => {
  assert.deepEqual(notchIconBounds(display, layout), { x: 572, y: 4, width: 44, height: 30 });
  assert.equal(notchIconBounds({ ...display, internal: false }, layout), null);
  assert.equal(notchIconBounds(display, { ...layout, display_id: 8 }), null);
  assert.equal(notchIconBounds(display, { ...layout, auxiliary_top_left_area: null }), null);
});

test('notch popover opens below the protected top area and remains on screen', () => {
  const icon = notchIconBounds(display, layout);
  assert.ok(icon);
  const panel = notchPopoverBounds(display, layout, icon);
  assert.deepEqual(panel, { x: 276, y: 46, width: 340, height: 360 });
  assert.ok(panel.y >= display.bounds.y + layout.safe_area_top);
  assert.ok(panel.x >= display.bounds.x && panel.x + panel.width <= display.bounds.x + display.bounds.width);
  assert.ok(panel.y + panel.height <= display.bounds.y + display.bounds.height);
});

test('notch layout rejects unsafe native regions and does not overflow short displays', () => {
  assert.equal(notchIconBounds(display, { ...layout, auxiliary_top_left_area: { x: 0, y: 0, width: 620, height: 80 } }), null);
  assert.equal(notchPopoverBounds({ ...display, bounds: { ...display.bounds, height: 190 }, workArea: { ...display.workArea, y: 40, height: 150 } }, layout,
    { x: 572, y: 4, width: 44, height: 30 }), null);
  const narrowDisplay = { ...display, bounds: { x: 0, y: 0, width: 300, height: 600 }, workArea: { x: 0, y: 38, width: 300, height: 562 } };
  const compact = notchPopoverBounds(narrowDisplay, layout, { x: 252, y: 4, width: 44, height: 30 });
  assert.deepEqual(compact, { x: 8, y: 46, width: 284, height: 360 });
});
