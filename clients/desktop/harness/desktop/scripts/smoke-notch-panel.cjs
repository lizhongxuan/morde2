const assert = require('node:assert/strict');
const { createServer } = require('node:http');
const { createRequire } = require('node:module');
const { execFileSync } = require('node:child_process');
const { join, resolve } = require('node:path');
const { mkdirSync, rmSync } = require('node:fs');
const root = resolve(__dirname, '../../../../../');
if (process.platform !== 'darwin') {
  process.stdout.write('SKIP native notch panel smoke test: macOS is required.\n');
  process.exit(0);
}
const portalRequire = createRequire(join(root, 'web/portal/package.json'));
const desktopRequire = createRequire(join(root, 'clients/desktop/harness/desktop/package.json'));
const { _electron } = portalRequire('playwright');
const executablePath = desktopRequire('electron');
const future = '2099-01-01T00:00:00Z';
const serviceInstanceID = '12345678-1234-4234-8234-123456789abc';
const profileRoot = join(root, `.local/morde2-test/notch-run-${process.pid}`);
const profile = join(profileRoot, 'profile');
const firstAccount = [
  { bot_id: 'b1234567', bot_name: 'Alpha', conversation_id: 'c1234567', request_id: 'r1234567', message_id: 'm1234567', kind: 'permission', title: '读取项目目录', summary: '允许 Alpha 读取已选工作区？', tool: 'read_file', options: ['允许一次', '拒绝'], at: future },
  { bot_id: 'b7654321', bot_name: 'Beta', conversation_id: 'c7654321', request_id: 'r7654321', message_id: 'm7654321', kind: 'question', title: '确认实现方向', summary: '先完成哪一部分？', options: ['接口', '界面'], at: future },
];
let pending = [...firstAccount];
const lifecycle = process.argv.includes('--lifecycle');
const secondAccount = { ...pending[0], bot_id: 'b9876543', conversation_id: 'c9876543',
  request_id: 'r9876543', message_id: 'm9876543', bot_name: 'Gamma', title: '确认范围', summary: '确认 Gamma 的范围？' };
let offline = false;
let signedOut = false;
let secondReads = 0;
const server = createServer(async (request, response) => {
  const url = new URL(request.url || '/', 'http://127.0.0.1');
  const json = (body, status = 200) => {
    response.writeHead(status, { 'content-type': 'application/json', 'cache-control': 'no-store' });
    response.end(JSON.stringify(body));
  };
  if (url.pathname === '/api/capabilities') return json({ service_instance_id: serviceInstanceID, api_version: '1', hub_version: null,
    event_version: null, minimum_client_version: null, supported_features: ['password_login', 'client_installations', 'ordered_client_login'], default_max_request_bytes: 1048576 });
  let other = request.headers.authorization === 'Bearer synthetic-client-other';
  if (url.pathname === '/api/auth/client-login' || url.pathname === '/api/auth/client-web-session') {
    if (url.pathname === '/api/auth/client-login') {
      let body = '';
      for await (const chunk of request) body += chunk;
      other = JSON.parse(body).name === 'other';
    }
    const account = other ? 'other' : 'fixture';
    return json({ installation_id: other ? 'i7654321' : 'i1234567',
      client_credential: `synthetic-client-${account}`, client_expires_at: future,
      sync_credential: `synthetic-sync-${account}`, sync_expires_at: future,
      web_session_credential: `synthetic-web-${account}`, web_session_expires_at: future, web_session_host_frame_source: 'https://*.hosts.example.test' });
  }
  if (url.pathname === '/api/auth/client-logout') {
    signedOut = request.method === 'POST' && request.headers.authorization === 'Bearer synthetic-client-fixture';
    response.writeHead(204); response.end(); return;
  }
  if (url.pathname === '/api/bot-requests') {
    if (other) {
      secondReads++;
      return json({ items: [secondAccount], pending_count: 1, next_cursor: null, has_more: false, as_of: new Date().toISOString() });
    }
    if (offline) return json({ error: 'synthetic network outage' }, 503);
    return json({ items: pending, pending_count: pending.length, next_cursor: null, has_more: false, as_of: new Date().toISOString() });
  }
  if (url.pathname === '/api/notifications') return json({ items: [], next_cursor: null });
  if (url.pathname === '/api/me') return json({ name: other ? 'other' : 'fixture', display_name: other ? 'other' : 'fixture' });
  if (url.pathname.startsWith('/api/')) return json({ items: [], next_cursor: null });
  response.writeHead(404); response.end('Not found');
});

async function main() {
  mkdirSync(profileRoot, { recursive: true });
  await new Promise((resolveListen, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolveListen); });
  const origin = `http://127.0.0.1:${server.address().port}`;
  let app;
  try {
    app = await _electron.launch({ executablePath, args: [join(root, 'clients/desktop/harness/desktop'), '--no-sandbox', '--force-renderer-accessibility', '--enable-logging=stderr'],
      env: { ...process.env, MORDE_TEST_USER_DATA: profile, MORDE_TEST_PORTAL_ASSETS: join(root, 'web/portal/dist'), NODE_DISABLE_COMPILE_CACHE: '1' }, timeout: 30000 });
    const login = await app.firstWindow();
    await login.waitForFunction(() => typeof document.querySelector('#login-form')?.onsubmit === 'function');
    const signIn = async (name) => {
      await login.locator('#login-form').evaluate((form, values) => {
        form.querySelector('#origin').value = values.url;
        form.querySelector('#name').value = values.name;
        form.querySelector('#password').value = 'fixture';
        form.requestSubmit();
      }, { url: origin, name });
      await login.waitForFunction(() => document.querySelector('#login')?.hidden &&
        document.querySelector('#connecting-page')?.hidden && document.querySelector('#offline-page')?.hidden);
    };
    await signIn('fixture');
    const relayout = process.argv.includes('--layout-during-open');
    if (relayout) {
      // Simulate the OS reporting a display change while the panel is still
      // loading. Do not modify the real display or the user's preferences.
      await app.evaluate(({ BrowserWindow, screen }) => {
        globalThis.notchRaceProbe = { triggered: false, premature: false };
        const load = BrowserWindow.prototype.loadFile;
        BrowserWindow.prototype.loadFile = async function (path, ...args) {
          if (path.endsWith('/morde-pending.html')) {
            BrowserWindow.prototype.loadFile = load;
            screen.emit('display-metrics-changed', {}, screen.getPrimaryDisplay(), ['bounds']);
            await new Promise(resolveDelay => setTimeout(resolveDelay, 500));
            globalThis.notchRaceProbe = { triggered: true, premature: this.isVisible() };
          }
          return load.call(this, path, ...args);
        };
      });
    }
    const placement = await app.evaluate(({ screen }) => screen.getAllDisplays().filter((item) => item.internal).map((item) => ({
      id: item.id, internal: item.internal, bounds: item.bounds,
    })));
    const nativeLayouts = JSON.parse(execFileSync(join(root, 'clients/desktop/harness/desktop/bin/morde-screen-layout'), { encoding: 'utf8' })).screens;
    const display = placement[0];
    const layout = nativeLayouts.find((item) => item.display_id === display?.id);
    const area = layout?.auxiliary_top_left_area;
    if (!display || !area || layout.safe_area_top <= 0) {
      process.stdout.write('SKIP native notch panel smoke test: no internal notched display is available.\n');
      return;
    }
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find((win) => win.getTitle() === 'morde-pc').minimize());

    const nativePanel = () => JSON.parse(execFileSync('swift', ['-e', `
      import AppKit
      import CoreGraphics
      import Darwin
      let parent = UInt32(CommandLine.arguments[1])!
      let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
      let rows = all.compactMap { row -> [String: Any]? in
        guard row[kCGWindowName as String] as? String == "Morde Pending",
              let pid = row[kCGWindowOwnerPID as String] as? Int32 else { return nil }
        var info = proc_bsdinfo()
        let size = Int32(MemoryLayout<proc_bsdinfo>.size)
        guard proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, size) == size, info.pbi_ppid == parent else { return nil }
        return ["pid": pid, "bounds": row[kCGWindowBounds as String] ?? [:]]
      }
      print(String(data: try! JSONSerialization.data(withJSONObject: rows), encoding: .utf8)!)
    `, String(app.process().pid)], { encoding: 'utf8' }));
    const panelBounds = () => nativePanel()[0]?.bounds;
    let windows;
    await until(() => (windows = nativePanel()).length > 0, 'native notch helper window');
    assert.equal(windows.length, 1);
    const { pid: helperPid, bounds: panel } = windows[0];
    assert.ok(display?.internal && panel && area && Number(panel.X) >= display.bounds.x + area.x &&
      Number(panel.X) + Number(panel.Width) <= display.bounds.x + area.x + area.width && Number(panel.Y) >= display.bounds.y + area.y &&
      Number(panel.Y) + Number(panel.Height) <= display.bounds.y + area.y + area.height,
    `the native icon window must stay inside the actual notch-adjacent safe area: ${JSON.stringify({ display, panel, area, windows })}`);
    process.stdout.write(`READY native notch helper at ${panel.X},${panel.Y} ${panel.Width}x${panel.Height}.\n`);
    const clickIcon = () => execFileSync('swift', ['-e', `
      import CoreGraphics
      import Foundation
      let x = Double(CommandLine.arguments[1])!
      let y = Double(CommandLine.arguments[2])!
      let point = CGPoint(x: x, y: y)
      let source = CGEventSource(stateID: .hidSystemState)
      let down = CGEvent(mouseEventSource: source, mouseType: .leftMouseDown, mouseCursorPosition: point, mouseButton: .left)!
      let up = CGEvent(mouseEventSource: source, mouseType: .leftMouseUp, mouseCursorPosition: point, mouseButton: .left)!
      down.post(tap: .cghidEventTap)
      up.post(tap: .cghidEventTap)
    `, String(Number(panel.X) + Number(panel.Width) / 2), String(Number(panel.Y) + Number(panel.Height) / 2)], { stdio: 'ignore' });

    clickIcon();
    let overlay;
    for (let attempt = 0; attempt < 40; attempt++) {
      overlay = (await app.windows()).find((page) => page.url().endsWith('/morde-pending.html'));
      if (overlay) break;
      await new Promise((resolveWait) => setTimeout(resolveWait, 250));
    }
    if (relayout) assert.deepEqual(await app.evaluate(() => globalThis.notchRaceProbe),
      { triggered: true, premature: false }, 'a layout change must not reveal a partially loaded panel');
    assert.ok(overlay, 'clicking the native notch icon should open the compact Morde pending list');
    assert.equal(await overlay.locator('#launch img').count(), 1);
    assert.equal(await overlay.locator('#badge').textContent(), '2');
    await overlay.locator('#panel:not([hidden])').waitFor({ timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 2);
    assert.match(await overlay.locator('.item').nth(0).innerText(), /Alpha/);
    assert.match(await overlay.locator('.item').nth(1).innerText(), /Beta/);
    if (lifecycle) {
      await overlay.keyboard.press('Tab');
      await overlay.keyboard.press('Tab');
      await overlay.locator('.item:focus').filter({ hasText: 'Beta' }).waitFor({ timeout: 5000 });
    }
    pending = pending.slice(0, 1);
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    await overlay.locator('#badge').filter({ hasText: '1' }).waitFor({ timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 1);
    if (lifecycle) await overlay.locator('#close:focus').waitFor({ timeout: 5000 });
    pending = [];
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    await overlay.waitForFunction(() => document.querySelector('#badge').hidden, null, { timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 0);
    offline = true;
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    assert.equal(await overlay.locator('#badge').textContent(), '!');
    offline = false;
    pending = [...firstAccount];
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    await overlay.locator('#badge').filter({ hasText: '2' }).waitFor({ timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 2);
    if (relayout) {
      await overlay.waitForFunction(() => document.activeElement?.id === 'close', null, { timeout: 5000 });
      await overlay.keyboard.press('Tab');
      await overlay.keyboard.press('Tab');
      await overlay.locator('.item:focus').filter({ hasText: 'Beta' }).waitFor({ timeout: 5000 });
      pending.reverse();
      await overlay.evaluate(() => window.mordePending.refreshPendingActions());
      await overlay.locator('.item').first().filter({ hasText: 'Beta' }).waitFor({ timeout: 5000 });
      assert.match(await overlay.locator('.item:focus').innerText({ timeout: 5000 }), /Beta/);
      await overlay.keyboard.press('Enter');
    } else {
      await overlay.locator('.item').nth(1).click();
    }
    let assistantURL;
    for (let attempt = 0; attempt < 100 && !assistantURL; attempt++) {
      assistantURL = await app.evaluate(({ webContents }) => webContents.getAllWebContents()
        .map((content) => content.getURL()).find((value) => value.includes('/assistant?')));
      if (!assistantURL) await new Promise(resolveDelay => setTimeout(resolveDelay, 100));
    }
    assert.ok(assistantURL, 'the selected request should open the Assistant deep link');
    const parsed = new URL(assistantURL);
    assert.equal(parsed.searchParams.get('bot'), 'b7654321');
    assert.equal(parsed.searchParams.get('conversation'), 'c7654321');
    assert.equal(parsed.searchParams.get('request'), 'r7654321');
    if (lifecycle) {
      await runLifecycle({ app, login, overlay, signIn, panelBounds, clickIcon, panel });
      await app.close();
      app = null;
      await until(() => {
        try { process.kill(helperPid, 0); return false; }
        catch (error) { return error.code === 'ESRCH'; }
      }, 'native helper exits after morde-pc quits');
      process.stdout.write('PASS lifecycle: native helper exited with morde-pc.\n');
    }
    process.stdout.write(`PASS real Electron: layout-during-open=${relayout}, native icon bounds ${panel.X},${panel.Y} ${panel.Width}x${panel.Height}; two-Bot badge, service refresh to 1/0, outage ! and recovery, compact list, exact request deep link\n`);

  } finally {
    await app?.close().catch(() => {});
    await new Promise((resolveClose) => server.close(resolveClose));
    rmSync(profileRoot, { recursive: true, force: true });
  }
}

main().catch((error) => { process.stderr.write(`${error.stack}\n`); process.exitCode = 1; });

async function until(check, name) {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    if (await check()) return;
    await new Promise(done => setTimeout(done, 100));
  }
  throw new Error(`Timed out waiting for ${name}`);
}

async function runLifecycle({ app, login, overlay, signIn, panelBounds, clickIcon, panel }) {
  const menu = (action) => app.evaluate(({ Menu }, labels) => {
    const find = (menu) => {
      for (const item of menu.items) {
        if (labels.includes(item.label)) return item;
        const nested = item.submenu && find(item.submenu);
        if (nested) return nested;
      }
    };
    const target = find(Menu.getApplicationMenu());
    if (!target || !target.enabled) throw new Error('Missing menu action');
    target.click();
  }, action === 'toggle' ? ['显示刘海待处理图标', 'Show notch pending icon'] : ['退出此电脑', 'Sign Out This PC']);
  const main = (action) => app.evaluate(async ({ BrowserWindow }, action) => {
    const win = BrowserWindow.getAllWindows().find((item) => item.getTitle() === 'morde-pc');
    if (action === 'minimize' || action === 'restore') {
      win[action]();
      return;
    }
    const full = action === 'enter';
    if (win.isFullScreen() !== full) {
      await new Promise((resolveEvent, reject) => {
        const timeout = setTimeout(() => reject(new Error('Full screen transition timed out')), 9000);
        win.once(full ? 'enter-full-screen' : 'leave-full-screen', () => { clearTimeout(timeout); resolveEvent(); });
        win.setFullScreen(full);
      });
    }
    if (win.isFullScreen() !== full || !win.isVisible()) throw new Error('Incorrect main window full screen state');
  }, action);
  const expanded = () => overlay.locator('#panel:not([hidden])').waitFor({ timeout: 5000 });
  const collapsed = () => overlay.locator('#panel[hidden]').waitFor({ state: 'attached', timeout: 5000 });
  const reopen = async () => {
    await until(() => Boolean(panelBounds()), 'native icon visible');
    assert.deepEqual(panelBounds(), panel, 'native icon position changed');
    clickIcon();
    await expanded();
    await overlay.locator('#close:focus').waitFor({ timeout: 5000 });
  };
  const hidden = async () => {
    await collapsed();
    await until(() => !panelBounds(), 'native icon hidden');
    assert.equal(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().some((win) =>
      win.webContents.getURL().endsWith('/morde-pending.html') && win.isVisible())), false);
  };
  await hidden();
  await main('enter');
  try { await hidden(); } finally { await main('leave'); }
  process.stdout.write('PASS lifecycle: full screen entered and exited with no overlay over the restored main window.\n');
  await main('minimize');
  await reopen();
  await overlay.keyboard.press('Tab');
  await overlay.keyboard.press('Shift+Tab');
  await overlay.locator('#close:focus').waitFor({ timeout: 5000 });
  await overlay.keyboard.press('Escape');
  await collapsed();
  await reopen();
  await overlay.keyboard.press('Space');
  await collapsed();
  await menu('toggle');
  await hidden();
  await menu('toggle');
  await reopen();
  process.stdout.write('PASS lifecycle: removed item focus recovery, Shift+Tab, Escape, Space, off and on from Settings.\n');
  // These notifications are local to the Electron test process. No physical
  // display is disconnected and macOS itself stays unlocked.
  await app.evaluate(({ powerMonitor }) => powerMonitor.emit('lock-screen'));
  await hidden();
  await app.evaluate(({ powerMonitor }) => powerMonitor.emit('unlock-screen'));
  await reopen();
  await app.evaluate(({ screen }) => {
    const displays = screen.getAllDisplays;
    globalThis.restoreNotchDisplays = () => { screen.getAllDisplays = displays; };
    screen.getAllDisplays = () => displays.call(screen).map((display) => ({ ...display, internal: false }));
    screen.emit('display-metrics-changed', {}, screen.getPrimaryDisplay(), ['bounds']);
  });
  try { await hidden(); } finally {
    await app.evaluate(({ screen }) => {
      globalThis.restoreNotchDisplays();
      delete globalThis.restoreNotchDisplays;
      screen.emit('display-metrics-changed', {}, screen.getPrimaryDisplay(), ['bounds']);
    });
  }
  await reopen();
  process.stdout.write('PASS simulated lock/unlock and loss/restoration of an eligible internal display.\n');
  await menu('logout');
  await until(() => signedOut, 'first account signed out');
  await hidden();
  await overlay.waitForFunction(() => document.querySelector('#badge').hidden && !document.querySelector('.item'));
  await main('restore');
  await login.locator('#login').waitFor({ state: 'visible' });
  await signIn('other');
  await main('minimize');
  await reopen();
  await overlay.locator('.item').filter({ hasText: 'Gamma' }).waitFor({ timeout: 5000 });
  assert.ok(secondReads > 0);
  assert.equal(await overlay.locator('.item').count(), 1);
  assert.equal(await overlay.locator('#badge').textContent(), '1');
  assert.doesNotMatch(await overlay.locator('#items').innerText(), /Alpha|Beta/);
  const oldRequest = await overlay.evaluate(async () => {
    try {
      return await window.mordePending.openPendingRequest({ bot_id: 'b7654321', conversation_id: 'c7654321', request_id: 'r7654321' });
    } catch { return null; }
  });
  assert.notEqual(oldRequest?.opened, true, 'a stale request opened after switching accounts');
  await expanded();
  process.stdout.write('PASS lifecycle: logout cleared the old panel, new account loaded one distinct request and refused stale navigation.\n');
}
