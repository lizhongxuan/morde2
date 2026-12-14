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
let pending = [
  { bot_id: 'b1234567', bot_name: 'Alpha', conversation_id: 'c1234567', request_id: 'r1234567', message_id: 'm1234567', kind: 'permission', title: '读取项目目录', summary: '允许 Alpha 读取已选工作区？', tool: 'read_file', options: ['允许一次', '拒绝'], at: future },
  { bot_id: 'b7654321', bot_name: 'Beta', conversation_id: 'c7654321', request_id: 'r7654321', message_id: 'm7654321', kind: 'question', title: '确认实现方向', summary: '先完成哪一部分？', options: ['接口', '界面'], at: future },
];
let offline = false;
const server = createServer((request, response) => {
  const url = new URL(request.url || '/', 'http://127.0.0.1');
  const json = (body, status = 200) => {
    response.writeHead(status, { 'content-type': 'application/json', 'cache-control': 'no-store' });
    response.end(JSON.stringify(body));
  };
  if (url.pathname === '/api/capabilities') return json({ service_instance_id: serviceInstanceID, api_version: '1', hub_version: null,
    event_version: null, minimum_client_version: null, supported_features: ['password_login', 'client_installations', 'ordered_client_login'], default_max_request_bytes: 1048576 });
  if (url.pathname === '/api/auth/client-login' || url.pathname === '/api/auth/client-web-session') return json({ installation_id: 'i1234567',
    client_credential: 'synthetic-client-credential', client_expires_at: future, sync_credential: 'synthetic-sync-credential', sync_expires_at: future,
    web_session_credential: 'synthetic-web-session', web_session_expires_at: future, web_session_host_frame_source: 'https://*.hosts.example.test' });
  if (url.pathname === '/api/bot-requests') {
    if (offline) return json({ error: 'synthetic network outage' }, 503);
    return json({ items: pending, pending_count: pending.length, next_cursor: null, has_more: false, as_of: new Date().toISOString() });
  }
  if (url.pathname === '/api/notifications') return json({ items: [], next_cursor: null });
  if (url.pathname === '/api/me') return json({ name: 'synthetic-owner', display_name: 'synthetic-owner' });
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
    await login.locator('#login-form').evaluate((form, url) => {
      form.querySelector('#origin').value = url;
      form.querySelector('#name').value = 'fixture';
      form.querySelector('#password').value = 'fixture';
      form.requestSubmit();
    }, origin);
    await login.waitForFunction(() => document.querySelector('#login')?.hidden &&
      document.querySelector('#connecting-page')?.hidden && document.querySelector('#offline-page')?.hidden);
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

    let helperPid;
    for (let attempt = 0; attempt < 40; attempt++) {
      const processes = execFileSync('/bin/ps', ['-Ao', 'pid=,ppid=,command='], { encoding: 'utf8' });
      const line = processes.split('\n').map((row) => row.trim().split(/\s+/))
        .find((row) => Number(row[1]) === app.process().pid && row.slice(2).join(' ').includes('morde-screen-layout') && row.slice(2).join(' ').includes('--overlay'));
      helperPid = Number(line?.[0]);
      if (helperPid) break;
      await new Promise((resolveWait) => setTimeout(resolveWait, 250));
    }
    assert.ok(helperPid, 'the real Electron app must launch the native notch helper');
    const nativeWindows = JSON.parse(execFileSync('swift', ['-e', `
      import AppKit
      import CoreGraphics
      let pid = Int(CommandLine.arguments[1])!
      let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
      let rows = all.filter { ($0[kCGWindowOwnerPID as String] as? Int) == pid }.map { ["name": $0[kCGWindowName as String] as? String ?? "", "bounds": $0[kCGWindowBounds as String] ?? [:]] as [String: Any] }
      print(String(data: try! JSONSerialization.data(withJSONObject: rows), encoding: .utf8)!)
    `, String(helperPid)], { encoding: 'utf8' }));
    const panel = nativeWindows.find((item) => item.name === 'Morde Pending')?.bounds;
    assert.ok(display?.internal && panel && area && Number(panel.X) >= display.bounds.x + area.x &&
      Number(panel.X) + Number(panel.Width) <= display.bounds.x + area.x + area.width && Number(panel.Y) >= display.bounds.y + area.y &&
      Number(panel.Y) + Number(panel.Height) <= display.bounds.y + area.y + area.height,
    `the native icon window must stay inside the actual notch-adjacent safe area: ${JSON.stringify({ display, panel, area, nativeWindows })}`);
    process.stdout.write(`READY native notch helper ${helperPid}; menu bar icon at ${panel.X},${panel.Y} ${panel.Width}x${panel.Height}. Click the Morde icon to continue.\n`);
    execFileSync('swift', ['-e', `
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
    pending = pending.slice(0, 1);
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    await overlay.locator('#badge').filter({ hasText: '1' }).waitFor({ timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 1);
    pending = [];
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    await overlay.waitForFunction(() => document.querySelector('#badge').hidden, null, { timeout: 5000 });
    assert.equal(await overlay.locator('.item').count(), 0);
    offline = true;
    await overlay.evaluate(() => window.mordePending.refreshPendingActions());
    assert.equal(await overlay.locator('#badge').textContent(), '!');
    offline = false;
    pending = [
      { bot_id: 'b1234567', bot_name: 'Alpha', conversation_id: 'c1234567', request_id: 'r1234567', message_id: 'm1234567', kind: 'permission', title: '读取项目目录', summary: '允许 Alpha 读取已选工作区？', tool: 'read_file', options: ['允许一次', '拒绝'], at: future },
      { bot_id: 'b7654321', bot_name: 'Beta', conversation_id: 'c7654321', request_id: 'r7654321', message_id: 'm7654321', kind: 'question', title: '确认实现方向', summary: '先完成哪一部分？', options: ['接口', '界面'], at: future },
    ];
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
    process.stdout.write(`PASS real Electron: layout-during-open=${relayout}, native icon bounds ${panel.X},${panel.Y} ${panel.Width}x${panel.Height}; two-Bot badge, service refresh to 1/0, outage ! and recovery, compact list, exact request deep link\n`);

  } finally {
    await app?.close().catch(() => {});
    await new Promise((resolveClose) => server.close(resolveClose));
    rmSync(profileRoot, { recursive: true, force: true });
  }
}

main().catch((error) => { process.stderr.write(`${error.message}\n`); process.exitCode = 1; });
