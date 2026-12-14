(() => {
  const bridge = window.mordePending;
  const surface = document.getElementById('surface');
  const launch = document.getElementById('launch');
  const panel = document.getElementById('panel');
  const badge = document.getElementById('badge');
  const count = document.getElementById('count');
  const status = document.getElementById('status');
  const list = document.getElementById('items');
  const more = document.getElementById('more');
  const retry = document.getElementById('retry');
  const close = document.getElementById('close');
  if (!bridge || !surface || !launch || !panel || !badge || !count || !status || !list || !more || !retry || !close) return;

  let snapshot = { state: 'loading', pending_count: 0, items: [] };
  let expanded = false;
  const labelFor = (item) => item.kind === 'permission' ? '权限审批' : '需要回答';
  const safeText = (value, fallback) => typeof value === 'string' && value.trim() ? value.trim() : fallback;

  const actionKeys = new WeakMap();
  function renderItems() {
    const previousKey = actionKeys.get(document.activeElement);
    let restore;
    list.replaceChildren();
    for (const item of snapshot.items) {
      const row = document.createElement('li');
      row.className = 'item-row';
      const button = document.createElement('button');
      button.className = 'item';
      button.type = 'button';
      const key = JSON.stringify([item.bot_id, item.conversation_id, item.request_id]);
      actionKeys.set(button, key);
      if (previousKey === key) restore = button;
      button.setAttribute('aria-label', `${safeText(item.title, labelFor(item))}，${safeText(item.bot_name, `Bot ${item.bot_id.slice(0, 10)}`)}，${labelFor(item)}`);
      const dot = document.createElement('span');
      dot.className = 'item-dot';
      dot.setAttribute('aria-hidden', 'true');
      const copy = document.createElement('span');
      copy.className = 'item-copy';
      const title = document.createElement('span');
      title.className = 'item-title';
      title.textContent = safeText(item.title, labelFor(item));
      const meta = document.createElement('span');
      meta.className = 'item-meta';
      meta.textContent = `${safeText(item.bot_name, `Bot ${item.bot_id.slice(0, 10)}`)} · ${labelFor(item)}`;
      copy.append(title, meta);
      const arrow = document.createElement('span');
      arrow.className = 'item-arrow';
      arrow.setAttribute('aria-hidden', 'true');
      arrow.textContent = '›';
      button.append(dot, copy, arrow);
      button.addEventListener('click', () => { void bridge.openPendingRequest({ bot_id: item.bot_id, conversation_id: item.conversation_id, request_id: item.request_id }); });
      row.append(button);
      list.append(row);
    }
    // A refresh can reorder or remove requests. Never focus a different
    // authorization just because it inherited the previous row's position.
    if (expanded && previousKey) (restore || close).focus();
  }

  function render() {
    const total = Number.isSafeInteger(snapshot.pending_count) && snapshot.pending_count >= 0 ? snapshot.pending_count : 0;
    const unavailable = snapshot.state === 'error';
    launch.setAttribute('aria-label', unavailable
      ? 'Morde，待处理数量暂不可用。打开待处理列表。'
      : total > 0 ? `Morde，有 ${total} 项待处理事项。打开待处理列表。` : 'Morde，暂无待处理事项。打开待处理列表。');
    badge.hidden = total === 0 && !unavailable;
    badge.classList.toggle('is-unavailable', unavailable);
    badge.textContent = unavailable ? '!' : total > 99 ? '99+' : String(total);
    count.textContent = unavailable ? '—' : total > 99 ? '99+' : String(total);
    count.hidden = total === 0 && !unavailable;
    status.classList.toggle('is-error', snapshot.state === 'error');
    if (snapshot.state === 'loading') status.textContent = '正在读取待处理事项…';
    else if (snapshot.state === 'error') status.textContent = '连接异常，暂时无法确认待处理事项。';
    else if (snapshot.state === 'signed_out') status.textContent = '请先登录 Morde。';
    else if (total === 0) status.textContent = '暂时没有待处理事项。';
    else status.textContent = '';
    retry.hidden = snapshot.state !== 'error';
    more.hidden = snapshot.state !== 'ready' || !snapshot.has_more || !snapshot.next_cursor;
    more.disabled = false;
    if (!more.hidden) more.textContent = `加载更多（${Math.max(total - snapshot.items.length, 0)} 项后续）`;
    renderItems();
  }

  function setExpanded(value, notify = true) {
    expanded = value;
    surface.classList.toggle('is-expanded', expanded);
    surface.classList.toggle('is-collapsed', !expanded);
    launch.hidden = expanded;
    panel.hidden = !expanded;
    launch.setAttribute('aria-expanded', String(expanded));
    if (expanded) close.focus(); else launch.focus();
    if (notify) void bridge.setPendingPopoverExpanded(expanded);
  }

  async function refresh() {
    snapshot = { state: 'loading', pending_count: 0, items: [] };
    render();
    try { snapshot = await bridge.refreshPendingActions(); }
    catch { snapshot = { state: 'error', pending_count: 0, items: [] }; }
    render();
  }

  launch.addEventListener('click', async () => {
    setExpanded(true);
    void refresh();
  });
  close.addEventListener('click', () => setExpanded(false));
  retry.addEventListener('click', () => { void refresh(); });
  more.addEventListener('click', async () => {
    if (more.disabled || !snapshot.next_cursor) return;
    more.disabled = true;
    more.textContent = '正在读取…';
    try { snapshot = await bridge.loadMorePendingActions(snapshot.next_cursor); render(); }
    catch { void refresh(); }
  });
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && expanded) { event.preventDefault(); setExpanded(false); }
  });
  bridge.onPendingActions((next) => { if (next && typeof next === 'object') { snapshot = next; render(); } });
  bridge.onPendingPopoverExpanded((value) => {
    if (Boolean(value) !== expanded) setExpanded(Boolean(value), false);
  });
  render();
})();
