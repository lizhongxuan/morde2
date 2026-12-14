const assert = require('node:assert/strict');
const { createServer } = require('node:http');
const { createRequire } = require('node:module');
const { join, resolve } = require('node:path');
const { mkdirSync, readFileSync, rmSync } = require('node:fs');

const root = resolve(__dirname, '../../../../../');
if (process.platform !== 'darwin') {
  process.stdout.write('SKIP actual Electron Portal error smoke test: macOS is required.\n');
  process.exit(0);
}

const portalRequire = createRequire(join(root, 'web/portal/package.json'));
const desktopRequire = createRequire(join(root, 'clients/desktop/harness/desktop/package.json'));
const { _electron, chromium } = portalRequire('playwright');
const executablePath = desktopRequire('electron');
const profileRoot = join(root, `.local/morde2-test/portal-errors-${process.pid}`);
const profile = join(profileRoot, 'profile');
const future = '2099-01-01T00:00:00Z';
const serviceInstanceID = '12345678-1234-4234-8234-123456789abc';
const routineBotID = 'bot_0123456789abcdef0123456789abcdef';
const secondBotID = 'bot_fedcba9876543210fedcba9876543210';
const alphaConversationID = 'c1234567';
const betaConversationID = 'c7654321';
const syntheticBots = [
  { id: routineBotID, name: 'Synthetic Bot', description: '', state: 'active' },
  { id: secondBotID, name: 'Second Bot', description: '', state: 'active' },
];
const conversationsByBot = new Map([
  [routineBotID, [{ id: alphaConversationID, bot_id: routineBotID, title: 'Alpha 会话', state: 'active', created_at: new Date().toISOString(), updated_at: new Date().toISOString() }]],
  [secondBotID, [{ id: betaConversationID, bot_id: secondBotID, title: 'Beta 会话', state: 'active', created_at: new Date().toISOString(), updated_at: new Date().toISOString() }]],
]);
const routineNotifications = [
  { id: 'n4234567', kind: 'routine_run_completed', task_id: null, event_sequence: 0,
    source_kind: 'openmausbot_routine_run', source_id: `${routineBotID}_aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa`,
    source_version: 1, summary: 'Bot 计划已完成', redacted: false, actionable: false,
    created_at: new Date().toISOString(), read_at: null },
  { id: 'n5234567', kind: 'routine_run_failed', task_id: null, event_sequence: 0,
    source_kind: 'openmausbot_routine_run', source_id: `${routineBotID}_bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb`,
    source_version: 1, summary: 'Bot 计划运行失败', redacted: false, actionable: false,
    created_at: new Date().toISOString(), read_at: null },
];
let monitorMode = 'unavailable';
let taskMode = 'unavailable';
let routines = [];
let routineRunTask;
let nextRoutineID = 1;
let nextRunID = 1;
const createReceipts = new Map();
const runReceipts = new Map();
const routineRequests = [];
const chatAttempts = [];
const chatReceipts = new Map();
const chatMessages = new Map();
const answers = [];
const subscriptions = new Map();
const badCursors = [];
let botReadMode = 'ready';
const question = { bot_id: secondBotID, bot_name: 'Second Bot', conversation_id: betaConversationID, request_id: 'request_01',
  message_id: 'message_01', kind: 'question', title: '请选择整理范围', summary: '本次要整理哪些资料？', tool: '', options: ['项目文档', '公开材料'], at: future };
const requestPath = `/api/bots/${secondBotID}/conversations/${betaConversationID}/requests/${question.request_id}`;
let dropNextChatReceipt = true;

for (const botID of [routineBotID, secondBotID]) {
  for (const conversation of conversationsByBot.get(botID)) chatMessages.set(`${botID}:${conversation.id}`, []);
}

async function readJSON(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(Buffer.from(chunk));
  return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

const server = createServer(async (request, response) => {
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
  if (url.pathname === '/api/me') return json({ id: 'u1234567', role: 'user', name: 'synthetic-owner', display_name: 'synthetic-owner' });
  if (url.pathname === '/api/notifications') return json({ items: routineNotifications, next_cursor: null });
  if (url.pathname === '/api/available-models') return json({ items: [{ id: 'p1234567', name: 'DeepSeek', model_name: 'deepseek-chat', capabilities: { text: true, tools: false, vision: false } }],
    configuration_status: 'configured', default_model_configured: true, default_model_id: 'p1234567' });
  if (url.pathname === '/api/me/task-approvals') return json({ items: [], pending_count: 0, next_cursor: null });
  if (url.pathname === '/api/bot-requests') return json({ items: answers.length ? [] : [question], pending_count: answers.length ? 0 : 1,
    next_cursor: '', has_more: false, as_of: future });
  if (url.pathname === requestPath && request.method === 'GET') return json({ ...question, state: answers.length ? 'settled' : 'pending',
    answered: answers.length ? 'answer' : '', answered_text: answers[0]?.message ?? '', read_only_reason: '' });
  if (url.pathname === requestPath + '/responses' && request.method === 'POST') {
    answers.push(await readJSON(request));
    return json({ request_id: question.request_id, state: 'submitted' });
  }
  if (url.pathname === '/api/bots' && request.method === 'POST') {
    const body = await readJSON(request);
    if (!body.name || !request.headers['idempotency-key']) return json({ error: { code: 'invalid_request' } }, 400);
    const bot = { id: 'bot_' + String(syntheticBots.length).padStart(32, '0'), name: body.name, description: body.description, state: 'active' };
    syntheticBots.push(bot);
    conversationsByBot.set(bot.id, []);
    return json(bot, 201);
  }
  if (url.pathname === '/api/bots') {
    if (botReadMode === 'failed') return json({ error: { code: 'unavailable', message: 'private synthetic diagnostic' } }, 503);
    return json({ items: syntheticBots, next_cursor: null });
  }
  const settingsRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/settings-summary$/u);
  if (settingsRoute) {
    const bot = syntheticBots.find((item) => item.id === settingsRoute[1]);
    if (!bot) return json({ error: { code: 'not_found' } }, 404);
    return json({ bot_id: bot.id, display_name: bot.name, model_id: 'p1234567', skills: [], skills_complete: true,
      memory_index_bytes: 0, tools: [], tools_available: false, tools_blocked_by: ['T09', 'T10'] });
  }
  const grantsRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/resource-grants$/u);
  if (grantsRoute) return json({ bot_id: grantsRoute[1], items: [] });
  const conversationRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/conversations(?:\/([^/]+)\/(messages|events|delegated-tasks))?$/u);
  if (conversationRoute) {
    const [, botID, conversationID, resource] = conversationRoute;
    const conversations = conversationsByBot.get(botID);
    const conversation = conversations?.find((item) => item.id === conversationID);
    if (!conversations || (conversationID && !conversation)) return json({ error: { code: 'not_found' } }, 404);
    if (!conversationID && request.method === 'GET') return json({ items: conversations });
    if (!conversationID && request.method === 'POST') {
      const body = await readJSON(request);
      if (!body.title || !request.headers['idempotency-key']) return json({ error: { code: 'invalid_request' } }, 400);
      const id = 'c' + String(chatMessages.size + 1).padStart(7, '0');
      const item = { id, bot_id: botID, title: body.title, state: 'active', created_at: future, updated_at: future };
      conversations.push(item);
      chatMessages.set(`${botID}:${id}`, []);
      return json(item, 201);
    }
    if (resource === 'events' && request.method === 'GET') {
      const since = url.searchParams.get('since');
      if (since && since !== conversationID) badCursors.push(since);
      subscriptions.set(response, conversationID);
      response.once('close', () => subscriptions.delete(response));
      response.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache', connection: 'keep-alive' });
      response.write(`id: ${conversationID}\nevent: ready\ndata: {"cursor":"${conversationID}"}\n\n`);
      return;
    }
    if (resource === 'delegated-tasks' && request.method === 'GET') {
      return json({ main_bot_id: botID, conversation_id: conversationID, items: [], truncated: false, as_of: new Date().toISOString() });
    }
    if (resource === 'messages' && request.method === 'GET') {
      return json({ items: chatMessages.get(`${botID}:${conversationID}`) ?? [], deliveries: [], has_more: false,
        active_leaf_id: null, active_client_message_id: null });
    }
    if (resource === 'messages' && request.method === 'POST') {
      const body = await readJSON(request);
      const idempotencyKey = String(request.headers['idempotency-key'] ?? '');
      chatAttempts.push({ botID, conversationID, idempotencyKey, body });
      if (!idempotencyKey || typeof body.client_message_id !== 'string' || typeof body.text !== 'string' || !body.text.trim()) {
        return json({ error: { code: 'invalid_request' } }, 400);
      }
      const receiptKey = `${botID}:${conversationID}:${idempotencyKey}`;
      let receipt = chatReceipts.get(receiptKey);
      if (receipt && (receipt.clientMessageID !== body.client_message_id || receipt.text !== body.text)) {
        return json({ error: { code: 'idempotency_conflict' } }, 409);
      }
      if (!receipt) {
        receipt = { clientMessageID: body.client_message_id, text: body.text, dispatchCount: 1, transcriptVisible: false,
          response: { client_message_id: body.client_message_id, state: 'accepted', queued: false } };
        chatReceipts.set(receiptKey, receipt);
      }
      if (dropNextChatReceipt) {
        dropNextChatReceipt = false;
        response.writeHead(202, { 'content-type': 'application/json', 'cache-control': 'no-store', connection: 'close' });
        response.flushHeaders();
        response.write('{"client_message_id":');
        await new Promise((resolveDelay) => setTimeout(resolveDelay, 40));
        response.destroy();
        return;
      }
      if (!receipt.transcriptVisible) {
        chatMessages.get(`${botID}:${conversationID}`).push({ id: `message_${body.client_message_id}`, role: 'user', kind: 'text',
          text: body.text, client_message_id: body.client_message_id, delivery_state: 'accepted' });
        receipt.transcriptVisible = true;
      }
      return json(receipt.response, 202);
    }
    return json({ error: { code: 'method_not_allowed' } }, 405);
  }
  const routineRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/routines(?:\/([^/]+)\/(enabled|runs))?$/u);
  if (routineRoute) {
    const [, botID, routineID, action] = routineRoute;
    if (botID === secondBotID && !routineID && request.method === 'GET') {
      return json({ bot_id: botID, as_of: new Date().toISOString(), items: [], truncated: false });
    }
    if (botID !== routineBotID) return json({ error: { code: 'not_found', message: 'synthetic Bot not found' } }, 404);
    if (!routineID && request.method === 'GET') {
      return json({ bot_id: routineBotID, as_of: new Date().toISOString(), items: routines, truncated: false });
    }
    if (!routineID && request.method === 'POST') {
      const body = await readJSON(request);
      routineRequests.push({ method: 'POST', path: url.pathname, body });
      const previous = createReceipts.get(body.request_id);
      if (previous) {
        if (JSON.stringify(previous.body) !== JSON.stringify(body)) return json({ error: { code: 'conflict' } }, 409);
        return json({ routine: previous.routine }, 201);
      }
      const routine = { id: `routine_smoke_${nextRoutineID++}`, name: body.name, enabled: true,
        schedule_type: body.schedule?.type, updated_at: new Date().toISOString(),
        next_run_at: new Date(Date.now() + 60_000).toISOString(), last_runs: [] };
      routines = [...routines, routine];
      createReceipts.set(body.request_id, { body, routine });
      return json({ routine }, 201);
    }
    const routine = routines.find((item) => item.id === routineID);
    if (!routine) return json({ error: { code: 'not_found' } }, 404);
    if (action === 'enabled' && request.method === 'PATCH') {
      const body = await readJSON(request);
      routineRequests.push({ method: 'PATCH', path: url.pathname, body });
      if (body.expected_updated_at !== Date.parse(routine.updated_at)) return json({ error: { code: 'conflict' } }, 409);
      routine.enabled = body.enabled;
      routine.updated_at = new Date(Math.max(Date.now(), Date.parse(routine.updated_at) + 1)).toISOString();
      return json({ bot_id: routineBotID, id: routine.id, enabled: routine.enabled,
        updated_at: Date.parse(routine.updated_at), next_run_at: routine.enabled ? Date.now() + 60_000 : null });
    }
    if (action === 'runs' && request.method === 'POST') {
      const body = await readJSON(request);
      routineRequests.push({ method: 'POST', path: url.pathname, body });
      const previous = runReceipts.get(body.request_id);
      if (previous) {
        if (JSON.stringify(previous.body) !== JSON.stringify(body)) return json({ error: { code: 'conflict' } }, 409);
        return json(previous.result, 201);
      }
      if (body.expected_updated_at !== Date.parse(routine.updated_at) || !routine.enabled) return json({ error: { code: 'conflict' } }, 409);
      const run = { id: `run_smoke_${nextRunID++}`, status: 'queued', scheduled_at: new Date().toISOString() };
      routine.last_runs = [run, ...routine.last_runs].slice(0, 5);
      routineRunTask = { id: run.id, source: 'routine_run', bot_id: routineBotID, bot_name: 'Synthetic Bot',
        title: routine.name, status: 'running', status_detail: 'queued', updated_at: run.scheduled_at,
        routine_id: routine.id, routine_run_id: run.id };
      const result = { bot_id: routineBotID, routine_id: routine.id, run };
      runReceipts.set(body.request_id, { body, result });
      return json(result, 201);
    }
  }
  if (url.pathname === '/api/monitors') {
    if (monitorMode === 'unavailable') return json({ error: { code: 'internal', message: 'private synthetic monitor diagnostic' } }, 503);
    return json({ items: [], next_cursor: null });
  }
  if (url.pathname === '/api/bot-tasks') {
    if (taskMode === 'unavailable') return json({ error: { code: 'internal', message: 'private synthetic task diagnostic' } }, 503);
    if (taskMode === 'forbidden') return json({ error: { code: 'forbidden', message: 'private synthetic access diagnostic' } }, 403);
    return json({ items: [{ id: 'synthetic-task-1', source: 'wire_task', bot_id: routineBotID, bot_name: 'Synthetic Bot',
      title: '本地合成任务', status: 'running', status_detail: 'working', updated_at: new Date().toISOString(), conversation_id: 'c1234567' },
    ...(routineRunTask ? [routineRunTask] : [])],
    next_cursor: null, has_more: false, as_of: new Date().toISOString(), history_window_days: 30, truncated: false });
  }
  if (url.pathname.startsWith('/api/')) return json({ items: [], next_cursor: null });
  response.writeHead(404);
  response.end('Not found');
});

async function main() {
  mkdirSync(profileRoot, { recursive: true });
  await new Promise((resolveListen, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolveListen); });
  const origin = `http://127.0.0.1:${server.address().port}`;
  let app;
  try {
    app = await _electron.launch({ executablePath, args: [join(root, 'clients/desktop/harness/desktop'), '--no-sandbox',
      '--force-renderer-accessibility', '--remote-debugging-port=0'],
    env: { ...process.env, MORDE_TEST_USER_DATA: profile, MORDE_TEST_PORTAL_ASSETS: join(root, 'web/portal/dist'), NODE_DISABLE_COMPILE_CACHE: '1' }, timeout: 30000 });
    const login = await app.firstWindow();
    await login.locator('#origin').fill(origin);
    await login.locator('#name').fill('fixture');
    await login.locator('#password').fill('fixture');
    await login.locator('#login-form').evaluate((form) => form.requestSubmit());

    let devToolsPort;
    for (let attempt = 0; attempt < 40; attempt++) {
      try { devToolsPort = readFileSync(join(profile, 'DevToolsActivePort'), 'utf8').split(/\r?\n/u)[0]; } catch { /* Electron is still starting the Portal view. */ }
      if (devToolsPort && /^\d+$/u.test(devToolsPort)) break;
      await new Promise((resolveWait) => setTimeout(resolveWait, 250));
    }
    assert.match(devToolsPort || '', /^\d+$/u, 'the isolated Electron profile must expose a loopback CDP port');
    const cdpBrowser = await chromium.connectOverCDP(`http://127.0.0.1:${devToolsPort}`);
    const cdpContext = cdpBrowser.contexts()[0];
    let portalPage;
    for (let attempt = 0; attempt < 40; attempt++) {
      portalPage = cdpContext.pages().find((page) => {
        try { return new URL(page.url()).pathname === '/assistant'; } catch { return false; }
      });
      if (portalPage) break;
      await new Promise((resolveWait) => setTimeout(resolveWait, 250));
    }
    assert.ok(portalPage, 'the actual authenticated Electron Portal view must load');
    const portalOrigin = new URL(portalPage.url()).origin;

    await portalPage.goto(`${portalOrigin}/goals?view=monitors`);
    const monitorPage = portalPage.locator('.om-capability-page');
    const monitorAlert = monitorPage.locator('[role="alert"]');
    await monitorAlert.waitFor({ timeout: 10000 });
    const monitorMessage = await monitorAlert.innerText();
    assert.match(monitorMessage, /无法读取监控列表/u);
    assert.doesNotMatch(monitorMessage, /private synthetic monitor diagnostic/u);
    assert.equal(await portalPage.locator('[role="alert"]').count(), 1,
      'a failed monitor read must expose exactly one accessible error');
    assert.equal(await portalPage.locator('.morde-main-error-row [role="alert"]').count(), 0,
      'the monitor error must not also appear in the global error row');
    const monitorBounds = await monitorAlert.boundingBox();
    const monitorPageBounds = await monitorPage.boundingBox();
    assert.ok(monitorBounds && monitorPageBounds && monitorBounds.y >= monitorPageBounds.y &&
      monitorBounds.y + monitorBounds.height <= monitorPageBounds.y + monitorPageBounds.height,
    'the monitor error must remain inside the monitor content flow');
    const originalViewport = await portalPage.evaluate(() => ({ width: window.innerWidth, height: window.innerHeight }));
    assert.ok(originalViewport.width > 0 && originalViewport.height > 0, 'the actual Electron page must report its viewport');
    for (const width of [1120, 960, 720, 620]) {
      await portalPage.setViewportSize({ width, height: originalViewport.height });
      await portalPage.evaluate(() => new Promise((resolveFrame) => requestAnimationFrame(() => requestAnimationFrame(resolveFrame))));
      const [alertBox, contentBox, retryBox, refreshBox, createBox, viewport] = await Promise.all([
        monitorAlert.boundingBox(), monitorPage.boundingBox(), monitorAlert.getByRole('button', { name: /重试读取监控/u }).boundingBox(),
        monitorPage.getByRole('button', { name: /刷新状态/u }).boundingBox(),
        monitorPage.getByRole('button', { name: /新建条件监控/u }).boundingBox(),
        portalPage.evaluate(() => ({ width: window.innerWidth, scrollWidth: document.documentElement.scrollWidth })),
      ]);
      assert.ok(alertBox && contentBox && retryBox && refreshBox && createBox, `monitor controls must remain visible at ${width}px`);
      assert.ok(alertBox.x >= contentBox.x && alertBox.x + alertBox.width <= contentBox.x + contentBox.width &&
        alertBox.y >= contentBox.y && alertBox.y + alertBox.height <= contentBox.y + contentBox.height,
      `monitor error must stay in its content area at ${width}px`);
      assert.ok(retryBox.x >= alertBox.x && retryBox.x + retryBox.width <= alertBox.x + alertBox.width &&
        retryBox.y >= alertBox.y && retryBox.y + retryBox.height <= alertBox.y + alertBox.height,
      `monitor retry must stay inside the error at ${width}px`);
      const overlaps = (left, right) => left.x < right.x + right.width && left.x + left.width > right.x &&
        left.y < right.y + right.height && left.y + left.height > right.y;
      assert.equal(overlaps(alertBox, refreshBox) || overlaps(alertBox, createBox), false,
        `monitor error must not cover page actions at ${width}px`);
      assert.ok(viewport.scrollWidth <= viewport.width + 1, `monitor page must not cause horizontal overflow at ${width}px`);
    }
    await portalPage.setViewportSize(originalViewport);
    monitorMode = 'ready';
    await monitorAlert.getByRole('button', { name: /重试读取监控/u }).click();
    await monitorPage.getByText('还没有条件监控。').waitFor({ timeout: 10000 });
    assert.equal(await monitorPage.locator('[role="alert"]').count(), 0, 'successful retry must clear the monitor error');

    await portalPage.goto(`${portalOrigin}/assistant`);
    const taskPanel = portalPage.locator('.omb-task-panel');
    const taskPanelToggle = portalPage.getByRole('button', { name: /^(显示|隐藏)任务侧栏$/u });
    if (await taskPanelToggle.getAttribute('aria-expanded') !== 'true') await taskPanelToggle.click();
    const taskAlert = taskPanel.locator('.bot-task-feed-error[role="alert"]');
    await taskAlert.waitFor({ timeout: 10000 });
    const taskMessage = await taskAlert.innerText();
    assert.match(taskMessage, /无法读取任务列表。服务暂时不可用/u);
    assert.doesNotMatch(taskMessage, /private synthetic task diagnostic/u);
    assert.equal(await portalPage.locator('[role="alert"]').count(), 1,
      'a failed task read must expose exactly one accessible error');
    assert.equal(await portalPage.locator('.morde-main-error-row [role="alert"]').count(), 0,
      'the task error must remain inside the task panel');
    const taskBounds = await taskAlert.boundingBox();
    const panelBounds = await taskPanel.boundingBox();
    assert.ok(taskBounds && panelBounds && taskBounds.x >= panelBounds.x &&
      taskBounds.x + taskBounds.width <= panelBounds.x + panelBounds.width,
    'the task error must fit inside its panel');

    taskMode = 'ready';
    await taskAlert.getByRole('button', { name: '重试读取' }).click();
    await taskPanel.getByText('本地合成任务').waitFor({ timeout: 10000 });
    assert.equal(await taskPanel.locator('.bot-task-feed-error[role="alert"]').count(), 0,
      'successful retry must clear the task error');

    taskMode = 'forbidden';
    await portalPage.getByRole('button', { name: '隐藏任务侧栏' }).click();
    await portalPage.getByRole('button', { name: '显示任务侧栏' }).click();
    const accessAlert = taskPanel.locator('.bot-task-feed-error[role="alert"]');
    await accessAlert.waitFor({ timeout: 10000 });
    assert.match(await accessAlert.innerText(), /当前账号无权读取任务/u);
    assert.equal(await portalPage.locator('[role="alert"]').count(), 1,
      'a denied task read must expose exactly one accessible error');
    assert.equal(await taskPanel.locator('.bot-task-row').count(), 0, '403 must hide cached task titles');
    assert.equal(await accessAlert.getByRole('button').count(), 0, '403 must not offer a futile retry');
    assert.equal(await portalPage.locator('.morde-main-error-row [role="alert"]').count(), 0);

    taskMode = 'ready';
    await portalPage.goto(`${portalOrigin}/assistant`);
    const alphaConversation = portalPage.locator('.omb-conversation-item').filter({ hasText: 'Alpha 会话' });
    await alphaConversation.waitFor({ timeout: 10000 });
    const nav = portalPage.getByRole('navigation', { name: '工作导航' });
    assert.deepEqual(await nav.locator('a').evaluateAll(links => links.map(link => link.getAttribute('aria-label'))),
      ['对话', '任务', 'Bot', '项目', '待处理', '计划', '资源', '设置']);
    await portalPage.locator('.bot-task-row').first().waitFor({ timeout: 10000 });
    for (const [width, height] of [[1512,820],[1280,800],[1251,760],[1250,760],[1120,710],[1101,740],
      [1100,740],[1024,768],[981,720],[980,720],[721,680],[720,680],[620,580]]) {
      await portalPage.setViewportSize({ width, height });
      await portalPage.evaluate(() => new Promise(resolveFrame => requestAnimationFrame(() => requestAnimationFrame(resolveFrame))));
      const measured = await portalPage.evaluate(() => {
        const box = selector => document.querySelector(selector)?.getBoundingClientRect();
        return [innerWidth, document.documentElement.scrollWidth, box('.morde-topbar').height, box('.morde-sidebar').width,
          box('.omb-sidebar').width, box('.omb-chat-main').width, box('.omb-task-panel').width, box('.omb-chat-heading').height,
          box('.bot-task-row')?.height ?? 0].map(Math.round);
      });
      const rail = width > 720 ? 62 : 58;
      const side = width > 980 ? 235 : width > 720 ? 205 : 0;
      const panel = width > 980 ? 322 : 0;
      assert.deepEqual(measured, [width, width, width > 720 ? 58 : 56, rail, side, width - rail - side - panel, panel, 60, panel ? 58 : 0],
        `desktop workbench layout at ${width}×${height}`);
      if (width === 720 || width === 980) {
        await portalPage.getByRole('button', { name: '显示任务侧栏' }).click();
        assert.equal((await taskPanel.boundingBox()).width, 350);
        await portalPage.keyboard.press('Escape');
        await taskPanel.waitFor({ state: 'hidden', timeout: 3000 });
      }
    }
    await portalPage.setViewportSize(originalViewport);
    await alphaConversation.waitFor({ timeout: 10000 });
    const composer = portalPage.getByLabel('消息内容');
    const sendButton = portalPage.getByRole('button', { name: '发送', exact: true });
    await composer.fill('回执丢失后沿原消息身份恢复');
    assert.equal(await composer.inputValue(), '回执丢失后沿原消息身份恢复');
    await sendButton.click({ timeout: 10000 });
    const uncertainMessage = portalPage.locator('.omb-message-row').filter({ hasText: '回执丢失后沿原消息身份恢复' });
    await uncertainMessage.getByRole('button', { name: '用原消息重试' }).waitFor({ timeout: 10000 });
    assert.match(await uncertainMessage.innerText(), /消息结果尚未确认/u,
      'a dropped response after server acceptance must be shown as unknown, not completed');
    assert.equal(chatAttempts.length, 1, 'the first send must reach the synthetic API exactly once');
    const originalAttempt = chatAttempts[0];
    await uncertainMessage.getByRole('button', { name: '用原消息重试' }).click();

    await uncertainMessage.getByText('已提交').waitFor({ timeout: 10000 });
    await portalPage.waitForFunction(() => document.querySelectorAll('.omb-message-row').length === 1, null, { timeout: 10000 });
    assert.equal(chatAttempts.length, 2, 'manual recovery must perform one explicit retry');
    assert.deepEqual(chatAttempts[1], originalAttempt,
      'the retry must reuse the original Bot, conversation, message body, client message ID, and idempotency key');
    assert.equal(chatReceipts.size, 1, 'the retry must resolve the existing receipt instead of dispatching a duplicate');
    assert.equal([...chatReceipts.values()][0].dispatchCount, 1, 'the upstream dispatch must occur once');
    assert.equal(chatMessages.get(`${routineBotID}:${alphaConversationID}`).length, 1,
      'the recovered message must appear exactly once in its original transcript');

    await portalPage.getByRole('button', { name: '选择 Bot' }).click();
    await portalPage.getByRole('group', { name: 'Bot 列表' }).getByRole('button', { name: /^Second Bot\b/u }).click();
    const betaConversation = portalPage.locator('.omb-conversation-item').filter({ hasText: 'Beta 会话' });
    await betaConversation.waitFor({ timeout: 10000 });
    await betaConversation.click();
    await portalPage.getByRole('heading', { name: 'Beta 会话' }).waitFor({ timeout: 10000 });
    await portalPage.getByRole('heading', { name: '向 Second Bot 说点什么' }).waitFor({ timeout: 10000 });
    assert.equal(await portalPage.locator('.omb-message-row').count(), 0,
      'the second Bot must not inherit the first Bot transcript');
    assert.equal(chatMessages.get(`${secondBotID}:${betaConversationID}`).length, 0,
      'the second Bot fixture must have an independent empty transcript');
    assert.equal(await portalPage.locator('.omb-message-row').filter({ hasText: '回执丢失后沿原消息身份恢复' }).count(), 0,
      'switching Bots must not show the prior Bot transcript');
    const betaText = '仅在第二个 Bot 中提交';
    await composer.fill(betaText);
    await portalPage.getByRole('button', { name: '选择 Bot' }).click();
    await portalPage.getByRole('group', { name: 'Bot 列表' }).getByRole('button', { name: /^Synthetic Bot\b/u }).click();
    await alphaConversation.click();
    assert.equal(await composer.inputValue(), '');
    await composer.fill('第一份独立草稿');
    await portalPage.getByRole('button', { name: '选择 Bot' }).click();
    await portalPage.getByRole('group', { name: 'Bot 列表' }).getByRole('button', { name: /^Second Bot\b/u }).click();
    await betaConversation.click();
    assert.equal(await composer.inputValue(), betaText);
    await sendButton.click({ timeout: 10000 });
    await portalPage.locator('.omb-message-row').filter({ hasText: betaText }).getByText('已提交').waitFor({ timeout: 10000 });
    const betaTranscript = chatMessages.get(`${secondBotID}:${betaConversationID}`);
    assert.equal(betaTranscript.length, 1);
    assert.equal(betaTranscript[0].text, betaText);
    assert.equal(chatAttempts.filter(item => item.botID === secondBotID && item.conversationID === betaConversationID).length, 1);
    await portalPage.getByRole('button', { name: '选择 Bot' }).click();
    await portalPage.getByRole('group', { name: 'Bot 列表' }).getByRole('button', { name: /^Synthetic Bot\b/u }).click();
    await portalPage.locator('.omb-message-row').filter({ hasText: '回执丢失后沿原消息身份恢复' }).waitFor({ timeout: 10000 });
    assert.equal(await portalPage.locator('.omb-message-row').filter({ hasText: 'Beta 会话' }).count(), 0,
      'returning to the first Bot must not show the second Bot transcript');
    assert.equal(chatMessages.get(`${routineBotID}:${alphaConversationID}`).length, 1);

    assert.equal(await composer.inputValue(), '第一份独立草稿');
    assert.equal(await portalPage.locator('.omb-message-row').filter({ hasText: betaText }).count(), 0);
    const filter = taskPanel.getByRole('combobox', { name: '按 Bot 筛选任务' });
    await filter.selectOption(secondBotID);
    await taskPanel.getByRole('link', { name: '打开完整任务列表' }).click();
    assert.equal(await portalPage.locator('.bot-task-feed-page select').inputValue(), secondBotID);
    await nav.getByRole('link', { name: '对话' }).click();
    assert.equal(await composer.inputValue(), '第一份独立草稿');
    assert.equal(await filter.inputValue(), secondBotID);
    await filter.selectOption('');
    await nav.getByRole('link', { name: '计划' }).click();
    const routinePanel = portalPage.locator('.omb-routines-panel');
    const createButton = routinePanel.getByRole('button', { name: '新建计划' });
    await createButton.waitFor({ state: 'visible', timeout: 10000 });
    await createButton.click({ timeout: 10000 });
    await portalPage.getByLabel('计划名称').fill('合成每日计划');
    await portalPage.getByLabel('执行内容').fill('检查合成工作区并汇报结果');
    await portalPage.getByLabel('执行时间').fill('10:30');
    await portalPage.getByRole('button', { name: '创建计划' }).click();
    await routinePanel.getByText('计划已创建。').waitFor({ timeout: 10000 });
    const createRequest = routineRequests.find((item) => item.method === 'POST' && item.path.endsWith('/routines'));
    assert.ok(createRequest, 'creating a routine must reach the API');
    assert.match(createRequest.body.request_id, /^[0-9a-f-]{36}$/iu, 'routine create must use a request ID');
    assert.deepEqual(createRequest.body.schedule, { type: 'daily', time: '10:30', weekdays: [0, 1, 2, 3, 4, 5, 6] });

    await routinePanel.getByRole('button', { name: '暂停 合成每日计划' }).click();
    await routinePanel.getByRole('button', { name: '启用 合成每日计划' }).waitFor({ timeout: 10000 });
    await routinePanel.getByRole('button', { name: '启用 合成每日计划' }).click();
    await routinePanel.getByRole('button', { name: '暂停 合成每日计划' }).waitFor({ timeout: 10000 });
    assert.equal(routineRequests.filter((item) => item.method === 'PATCH').length, 2,
      'pause and enable must both reach the version-checked API');

    await routinePanel.getByRole('button', { name: '立即运行' }).click();
    await routinePanel.getByText('运行已受理；执行记录会出现在任务页。').waitFor({ timeout: 10000 });
    const taskLink = routinePanel.getByRole('link', { name: '打开任务列表' });
    await taskLink.waitFor({ timeout: 10000 });
    assert.equal(routineRequests.filter((item) => item.path.endsWith('/runs')).length, 1,
      'manual run must be dispatched once');
    taskMode = 'ready';
    await taskLink.click();
    await portalPage.waitForURL((current) => new URL(current).pathname === '/bot-tasks', { timeout: 10000 });
    const runningGroup = portalPage.locator('.bot-task-group[aria-label="运行中"]');
    await runningGroup.locator('.bot-task-row').getByText('合成每日计划').waitFor({ timeout: 10000 });

    await portalPage.goto(`${portalOrigin}/notifications`);
    const completedNotice = portalPage.locator('.notification-card').filter({ hasText: 'Bot 计划已完成' });
    const failedNotice = portalPage.locator('.notification-card').filter({ hasText: 'Bot 计划运行失败' });
    await completedNotice.waitFor({ timeout: 10000 });
    await failedNotice.waitFor({ timeout: 10000 });
    assert.equal(await completedNotice.locator('.status').innerText(), 'Bot 计划已完成');
    assert.equal(await failedNotice.locator('.status').innerText(), 'Bot 计划失败');
    await nav.getByRole('link', { name: '待处理' }).click();
    const inbox = portalPage.getByRole('region', { name: 'Bot 待处理' });
    await inbox.getByRole('button', { name: '处理', exact: true }).click({ timeout: 8000 });
    await inbox.getByRole('button', { name: '项目文档' }).click({ timeout: 8000 });
    assert.equal(answers.length, 0, 'choosing an option must not submit the question');
    await inbox.getByLabel('回复 Bot').fill('仅整理本地项目文档');
    await inbox.getByRole('button', { name: '提交答复' }).click();
    await inbox.getByText('暂无 Bot 请求。').waitFor({ timeout: 8000 });
    assert.deepEqual(answers, [{ behavior: 'answer', message: '仅整理本地项目文档' }]);
    assert.equal(await nav.locator('.omb-nav-count').count(), 0);
    assert.equal(subscriptions.size, 0, 'leaving the workbench must release all event streams');
    assert.deepEqual(badCursors, [], 'each subscription must own its event cursor');

    // A fresh empty account has a different presentation from a read failure.
    botReadMode = 'failed';
    syntheticBots.length = 0;
    await portalPage.goto(`${portalOrigin}/assistant`);
    const failure = portalPage.locator('.omb-sidebar [role=alert]');
    await failure.waitFor({ timeout: 8000 });
    assert.doesNotMatch(await failure.innerText(), /private synthetic/u);
    assert.equal(await portalPage.getByText('创建你的第一个 Bot').count(), 0);
    assert.equal(await composer.count(), 0);
    botReadMode = 'ready';
    await failure.getByRole('button', { name: '重试读取 Bot' }).click();
    await portalPage.getByText('创建你的第一个 Bot').waitFor({ timeout: 8000 });
    for (const name of ['研究助手', '代码助手']) {
      await nav.getByRole('link', { name: 'Bot', exact: true }).click();
      await portalPage.getByRole('button', { name: '创建 Bot' }).click();
      const dialog = portalPage.getByRole('dialog', { name: '创建 Bot' });
      await dialog.getByLabel('名称').fill(name);
      await dialog.getByRole('button', { name: '创建', exact: true }).click();
      await portalPage.getByRole('link', { name: `打开 ${name} 的对话` }).click({ timeout: 8000 });
      await portalPage.getByText('还没有会话。').waitFor({ timeout: 8000 });
      const bot = syntheticBots.find(item => item.name === name);
      for (const index of [0, 1]) {
        await portalPage.getByRole('button', { name: '新建会话' }).click({ timeout: 8000 });
        await portalPage.waitForFunction(n => document.querySelectorAll('.omb-conversation-item').length === n,
          index + 1, { timeout: 8000 });
        const text = `${name} · 独立会话 ${index}`;
        await composer.fill(text);
        await sendButton.click({ timeout: 8000 });
        await portalPage.locator('.omb-message-row').filter({ hasText: text }).getByText('已提交').waitFor({ timeout: 8000 });
        const id = conversationsByBot.get(bot.id)[index].id;
        assert.deepEqual(chatMessages.get(`${bot.id}:${id}`).map(message => message.text), [text]);
      }
    }
    assert.equal(syntheticBots.length, 2);
    assert.deepEqual(badCursors, []);
    process.stdout.write('PASS actual Electron Portal: 13 layouts, 2 Bots × 2 conversations, scoped questions, shared task filter, error recovery, durable message retry, Bot isolation, routines/task projection, and notifications\n');
  } finally {
    await app?.close().catch(() => {});
    await new Promise((resolveClose) => server.close(resolveClose));
    rmSync(profileRoot, { recursive: true, force: true });
  }
}

main().catch((error) => { process.stderr.write(`${error.stack || error.message}\n`); process.exitCode = 1; });
