import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

class Element {
  attributes = new Map();
  children = [];
  handlers = new Map();
  classList = { toggle: (name, active) => { this.classes ??= new Set(); active ? this.classes.add(name) : this.classes.delete(name); } };
  addEventListener(name, handler) { this.handlers.set(name, handler); }
  setAttribute(name, value) { this.attributes.set(name, value); }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  focus() {}
  async dispatch(name) { return this.handlers.get(name)?.({ key: name }); }
}

test('pending overlay announces its count and refreshes when a pagination cursor goes stale', async () => {
  const elements = new Map(['surface', 'launch', 'panel', 'badge', 'count', 'status', 'items', 'more', 'retry', 'close']
    .map((id) => [id, new Element()]));
  let refreshes = 0;
  const bridge = {
    setPendingPopoverExpanded: async () => true,
    refreshPendingActions: async () => {
      refreshes++;
      return { state: 'ready', pending_count: refreshes === 1 ? 2 : 0, items: [],
        next_cursor: refreshes === 1 ? 'cursor' : null, has_more: refreshes === 1 };
    },
    loadMorePendingActions: async () => { throw new Error('cursor expired'); },
    onPendingActions() {},
    onPendingPopoverExpanded() {},
  };
  const document = {
    getElementById: (id) => elements.get(id),
    addEventListener() {},
  };
  vm.runInNewContext(readFileSync(new URL('../resources/morde-pending.js', import.meta.url), 'utf8'), { window: { mordePending: bridge }, document });

  await elements.get('launch').dispatch('click');
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(elements.get('badge').textContent, '2');
  assert.equal(elements.get('launch').attributes.get('aria-label'), 'Morde，有 2 项待处理事项。打开待处理列表。');

  await elements.get('more').dispatch('click');
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(refreshes, 2);
  assert.equal(elements.get('count').hidden, true);
  assert.equal(elements.get('badge').hidden, true);
  assert.equal(elements.get('launch').attributes.get('aria-label'), 'Morde，暂无待处理事项。打开待处理列表。');
});

test('pending overlay reports offline status and retry accessibly', () => {
  const elements = new Map(['surface', 'launch', 'panel', 'badge', 'count', 'status', 'items', 'more', 'retry', 'close']
    .map((id) => [id, new Element()]));
  let onPendingActions;
  const bridge = {
    setPendingPopoverExpanded: async () => true,
    refreshPendingActions: async () => ({ state: 'error', pending_count: 0, items: [] }),
    loadMorePendingActions: async () => ({ state: 'error', pending_count: 0, items: [] }),
    onPendingActions: (listener) => { onPendingActions = listener; },
    onPendingPopoverExpanded() {},
  };
  const document = { getElementById: (id) => elements.get(id), addEventListener() {} };
  vm.runInNewContext(readFileSync(new URL('../resources/morde-pending.js', import.meta.url), 'utf8'), { window: { mordePending: bridge }, document });

  onPendingActions({ state: 'error', pending_count: 0, items: [] });
  assert.equal(elements.get('badge').hidden, false);
  assert.equal(elements.get('badge').textContent, '!');
  assert.equal(elements.get('badge').classes.has('is-unavailable'), true);
  assert.equal(elements.get('count').textContent, '—');
  assert.equal(elements.get('status').textContent, '连接异常，暂时无法确认待处理事项。');
  assert.equal(elements.get('status').classes.has('is-error'), true);
  assert.equal(elements.get('retry').hidden, false);
  assert.equal(elements.get('launch').attributes.get('aria-label'), 'Morde，待处理数量暂不可用。打开待处理列表。');
});

test('native opening focuses close, and refresh retains only the exact pending request', () => {
  const elements = new Map(['surface', 'launch', 'panel', 'badge', 'count', 'status', 'items', 'more', 'retry', 'close']
    .map((id) => [id, new Element()]));
  const document = {
    getElementById: (id) => elements.get(id),
    createElement() {
      const child = new Element();
      child.focus = () => { this.activeElement = child; };
      return child;
    },
    addEventListener() {},
  };
  for (const element of elements.values()) element.focus = () => { document.activeElement = element; };
  let refresh, open;
  const bridge = {
    onPendingActions(listener) { refresh = listener; },
    onPendingPopoverExpanded(listener) { open = listener; },
    setPendingPopoverExpanded() { assert.fail('native expansion must not be echoed back'); },
  };
  vm.runInNewContext(readFileSync(new URL('../resources/morde-pending.js', import.meta.url), 'utf8'), { window: { mordePending: bridge }, document });
  const first = { bot_id: 'bot-a', conversation_id: 'one', request_id: 'shared', title: 'A' };
  const second = { ...first, bot_id: 'bot-b', title: 'B' };
  const update = (items) => refresh({ state: 'ready', pending_count: items.length, items });
  const row = (i) => elements.get('items').children[i].children[0];
  update([first, second]);
  open(true);
  assert.equal(document.activeElement, elements.get('close'));
  row(1).focus();
  update([second, first]);
  assert.equal(document.activeElement, row(0));
  update([first]);
  assert.equal(document.activeElement, elements.get('close'));
});
