const assert = require('node:assert/strict');
const { createServer, request: httpRequest } = require('node:http');
const { EventEmitter, once } = require('node:events');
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
const botModels = new Map();
let refuseModel = false;
let noModels = false;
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
let denyTimeline = false;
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
const attachmentSmoke = require('./smoke-attachment.cjs').createAttachmentSmoke();
const answers = [];
const subscriptions = new Map();
const badCursors = [];
let botReadMode = 'ready';
const question = { bot_id: secondBotID, bot_name: 'Second Bot', conversation_id: betaConversationID, request_id: 'request_01',
  message_id: 'message_01', kind: 'question', title: '请选择整理范围', summary: '本次要整理哪些资料？', tool: '', options: ['项目文档', '公开材料'], at: future };
const reviewPath = `/api/bots/${secondBotID}/conversations/${betaConversationID}/requests/`;
const reviews = new Map([[question.request_id, { ...question, revision: 'a'.repeat(64), state: 'pending' }]]);
let dropNextChatReceipt = true;
let nextChatRefusal;

for (const botID of [routineBotID, secondBotID]) {
  for (const conversation of conversationsByBot.get(botID)) chatMessages.set(`${botID}:${conversation.id}`, []);
}

async function readJSON(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(Buffer.from(chunk));
  return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

// Opt-in tests forward desktop login and Bot requests to one isolated Go router.
const delegationMode = process.argv[2] === '--managed-runtime' && process.argv[3] === 'delegations';
const managed = process.argv[2] === '--managed-runtime' && !delegationMode;
const delegationAction = process.env.MORDE_TEST_DELEGATION;
delete process.env.MORDE_TEST_DELEGATION;
const botOrigin = process.env.MORDE_TEST_BOT_ORIGIN;
const otherUser = managed && process.argv[3] === 'other';
const managedResponses = [];
const startedOrigin = process.env.MORDE_TEST_MODEL_STARTED;
delete process.env.MORDE_TEST_MODEL_STARTED;
delete process.env.MORDE_TEST_BOT_ORIGIN;
if (managed || delegationMode) {
  assert.ok(/^http:\/\/127\.0\.0\.1:\d{1,5}$/u.test(botOrigin), 'expected a local Go fixture');
  assert.ok(['other', 'owner', 'reopen', 'actions', 'delegations'].includes(process.argv[3]));
}

// Exercise the two sides of the acceptance boundary in the real desktop run.
// Never hide reads or events. If a receipt is lost, the normal read path must
// still be able to reconcile the send without a second model invocation.
const managedAttempts = [];
let nextManagedFault;
const managedEvents = new EventEmitter();
async function proxyManagedAPI(request, response, url) {
  const sending = request.method === 'POST' && url.pathname.endsWith('/messages');
  const fault = sending ? nextManagedFault : undefined;
  let message;
  if (sending) {
    // Chromium may reconnect a reused socket when it closes before headers.
    // Keep the outage active until the user sees the recoverable message.
    if (fault !== 'before') nextManagedFault = undefined;
    message = await readJSON(request);
    if (fault === 'conflict') {
      // Reuse a committed identity with different text. The Go service, not
      // this proxy, must reject the collision before it can reach the model.
      const previous = managedAttempts.find(item => item.path === url.pathname);
      if (!previous || previous.message.text === message.text) return response.destroy();
      message.client_message_id = previous.message.client_message_id;
      request.headers['idempotency-key'] = previous.key;
    }
    managedAttempts.push({ path: url.pathname, key: request.headers['idempotency-key'], message });
    if (fault === 'before') return response.destroy();
  }
  const headers = { origin: botOrigin };
  for (const name of ['accept', 'content-type', 'idempotency-key', 'last-event-id', 'cookie', 'authorization']) {
    if (request.headers[name]) headers[name] = request.headers[name];
  }
  if (delegationMode) {
    delete headers.authorization;
    delete headers.cookie;
  }
  const upstream = httpRequest(botOrigin + url.pathname + url.search, { method: request.method, headers }, result => {
    managedResponses.push([url.pathname, result.statusCode]);
    result.on('error', () => response.destroy());
    if (fault === 'after') {
      const chunks = [];
      result.on('data', chunk => chunks.push(chunk));
      result.on('end', () => {
        managedEvents.emit('receipt', result.statusCode, Buffer.concat(chunks).toString('utf8'));
        response.destroy();
      });
      return;
    }
    response.writeHead(result.statusCode, { 'content-type': result.headers['content-type'] ?? 'application/json', 'cache-control': 'no-store' });
    result.pipe(response);
  });
  upstream.on('error', () => response.destroy());
  response.on('close', () => upstream.destroy());
  if (sending) upstream.end(JSON.stringify(message));
  else request.pipe(upstream);
}

const paused = new Set();
const conversationMarks = new Map();
const server = createServer(async (request, response) => {
  const url = new URL(request.url || '/', 'http://127.0.0.1');
  if (delegationMode && (url.pathname === '/api/bot-tasks' || url.pathname === '/api/bot-tasks/timeline' || url.pathname.endsWith('/delegated-tasks') || url.pathname.endsWith('/delegated-tasks/stop'))) {
    return proxyManagedAPI(request, response, url);
  }
  if (managed && /^\/api\/(capabilities|auth|me|bots|bot-tasks|bot-requests|available-models)(?:\/|$)/u.test(url.pathname)) {
    return proxyManagedAPI(request, response, url);
  }
  const json = (body, status = 200) => {
    response.writeHead(status, { 'content-type': 'application/json', 'cache-control': 'no-store' });
    response.end(JSON.stringify(body));
  };
  if (url.pathname === '/api/capabilities') return json({ service_instance_id: serviceInstanceID, api_version: '1', hub_version: null,
    event_version: null, minimum_client_version: null, supported_features: ['password_login', 'client_installations', 'ordered_client_login', 'available_models', 'model_gateway', 'openmausbot_model_write', ...(!managed && !delegationMode ? ['openmausbot_delegation_write'] : [])], default_max_request_bytes: 1048576 });
  if (url.pathname === '/api/auth/client-login' || url.pathname === '/api/auth/client-web-session') return json({ installation_id: 'i1234567',
    client_credential: 'synthetic-client-credential', client_expires_at: future, sync_credential: 'synthetic-sync-credential', sync_expires_at: future,
    web_session_credential: 'synthetic-web-session', web_session_expires_at: future, web_session_host_frame_source: 'https://*.hosts.example.test' });
  if (url.pathname === '/api/me') return json({ id: 'u1234567', role: 'user', name: 'synthetic-owner', display_name: 'synthetic-owner' });
  if (url.pathname === '/api/notifications') return json({ items: routineNotifications, next_cursor: null });
  if (url.pathname === '/api/available-models' && noModels) return json({ items: [],
    configuration_status: 'not_configured', default_model_configured: false, default_model_id: null });
  if (url.pathname === '/api/available-models') return json({ items: [{ id: 'p1234567', name: 'DeepSeek', model_name: 'deepseek-chat', capabilities: { text: true, tools: false, vision: false } },
    { id: 'p7654321', name: 'Qwen', model_name: 'qwen-plus', capabilities: { text: true, tools: true, vision: false } }],
    configuration_status: 'configured', default_model_configured: true, default_model_id: 'p1234567' });
  if (url.pathname === '/api/me/task-approvals') return json({ items: [], pending_count: 0, next_cursor: null });
  if (url.pathname === '/api/bot-requests') {
    const items = [...reviews.values()].filter(item => item.state === 'pending');
    return json({ items, pending_count: items.length, next_cursor: '', has_more: false, as_of: future });
  }
  if (url.pathname.startsWith(reviewPath)) {
    const [id, action] = url.pathname.slice(reviewPath.length).split('/');
    const card = reviews.get(id);
    if (!card || card.revoked) return json({ error: { code: 'forbidden' } }, 403);
    if (!action && request.method === 'GET') return json({ answered: '', answered_text: '', read_only_reason: '', ...card });
    if (action === 'responses' && request.method === 'POST') {
      const body = await readJSON(request);
      answers.push({ id, ...body });
      if (body.revision !== card.revision || card.state !== 'pending') return json({ error: { code: 'conflict' } }, 409);
      Object.assign(card, { state: 'settled', answered: body.behavior, answered_text: body.message ?? '' });
      if (card.lost) {
        response.writeHead(200, { 'content-type': 'application/json', 'content-length': 90 });
        response.write('{');
        return response.end();
      }
      return json({ request_id: id, state: 'submitted' });
    }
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
  const modelRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/model$/u);
  if (modelRoute && request.method === 'PATCH') {
    const selection = await readJSON(request);
    const id = modelRoute[1];
    if (refuseModel || !syntheticBots.some(bot => bot.id === id) || selection.instanceId !== 'morde' ||
        !['p1234567', 'p7654321'].includes(selection.model)) {
      return json({ error: { code: 'forbidden', message: 'private synthetic model refusal' } }, 403);
    }
    botModels.set(id, selection.model);
    return json({ bot: { id, modelSelection: selection } });
  }
  const skillRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/private-skills\/release-notes$/u);
  if (skillRoute && request.method === 'PATCH') {
    const botID = skillRoute[1];
    const body = await readJSON(request);
    if (body.enabled !== paused.has(botID) || body.revision !== (paused.has(botID) ? 'b' : 'a').repeat(64)) return json({}, 409);
    if (body.enabled) paused.delete(botID); else paused.add(botID);
    response.writeHead(204);
    return response.end();
  }
  const settingsRoute = url.pathname.match(/^\/api\/bots\/([^/]+)\/settings-summary$/u);
  if (settingsRoute) {
    const bot = syntheticBots.find((item) => item.id === settingsRoute[1]);
    if (!bot) return json({ error: { code: 'not_found' } }, 404);
    return json({ bot_id: bot.id, display_name: bot.name, model_id: botModels.get(bot.id) ?? 'p1234567', skills: [{ name: 'release-notes', enabled: !paused.has(bot.id), revision: (paused.has(bot.id) ? 'b' : 'a').repeat(64) }], skills_complete: true,
      memory_index_bytes: 0, tools: [], tools_available: false, tools_blocked_by: ['T09', 'T10'] });
  }
  if (!managed && !delegationMode && await attachmentSmoke.handle(request, url, json, readJSON)) return;
  const prefs = url.pathname.match(/^\/api\/bots\/([^/]+)\/conversation-preferences$/u);
  if (prefs && request.method === 'GET') return json({ items: Array.from(conversationMarks.values())
    .filter(row => row.bot === prefs[1]).map(row => row.entry) });
  const preference = url.pathname.match(/^\/api\/bots\/([^/]+)\/conversations\/([^/]+)\/preferences$/u);
  if (preference && request.method === 'PATCH') {
    const [, bot, id] = preference;
    if (!conversationsByBot.get(bot)?.some(item => item.id === id)) return json({}, 404);
    const entry = { conversation_id: id, mark: 'none', participant_bot_ids: [],
      ...conversationMarks.get(id)?.entry, ...await readJSON(request) };
    conversationMarks.set(id, { bot, entry });
    return json(entry);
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
      if (nextChatRefusal) {
        const code = nextChatRefusal;
        nextChatRefusal = undefined;
        return json({ error: { code, message: 'synthetic internal protocol detail' } }, code === 'unavailable' ? 503 : 409);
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
          text: body.text, client_message_id: body.client_message_id, delivery_state: 'accepted',
          ...(body.workspace_file && { workspace_file: body.workspace_file }) });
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
  if (url.pathname === '/api/bot-tasks/timeline') {
    if (denyTimeline) return json({ error: { code: 'forbidden', message: 'private timeline' } }, 403);
    return json({ bot_id: routineBotID, task_id: 'synthetic-task-1', linked: true, truncated: false,
      items: [{ kind: 'start', title: '创建工作任务' },
        ...Array.from({ length: 13 }, (_, i) => ({ kind: 'tool', title: '调用工具',
          tool_name: i === 12 ? 'mcp__docs__' + 'fetch'.repeat(25) : 'WebSearch',
          outcome: i === 12 ? 'failed' : 'ok', output_size: 1000, clipped: true, at: new Date().toISOString() }))] });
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

async function confirmModel(page, expected) {
  await page.waitForFunction(value => {
    const field = document.querySelector('select[aria-label="Bot 默认模型"]');
    return field && !field.disabled && field.value === value;
  }, expected, { timeout: 10000 });
}

// Exercise two independent renderers with the same desktop session and
// IndexedDB. No separate web client or injected authorization is involved.
async function withPeer(app, page, exercise) {
  const target = new URL(page.url());
  assert.ok(target.protocol === 'http:' && target.hostname === '127.0.0.1' && ['/assistant', '/reviews'].includes(target.pathname));
  const [peer, id] = await Promise.all([
    page.context().waitForEvent('page', { timeout: 10000 }),
    app.evaluate(async ({ BrowserWindow, webContents }, url) => {
      const main = webContents.getAllWebContents().find(view => view.getURL() === url);
      if (!main) throw new Error('Missing signed-in desktop view');
      const window = new BrowserWindow({ show: false, width: 1120, height: 760,
        webPreferences: { session: main.session, contextIsolation: true, nodeIntegration: false,
          sandbox: true, webSecurity: true, backgroundThrottling: false } });
      window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
      await window.loadURL(url);
      return window.id;
    }, target.href),
  ]);
  try {
    await exercise(peer);
  } finally {
    await app.evaluate(({ BrowserWindow }, windowID) => BrowserWindow.fromId(windowID)?.destroy(), id);
  }
}

async function retryFromTwoWindows(app, page, originalRetry, text) {
  await withPeer(app, page, async peer => {
    const rows = peer.locator('.omb-message-row');
    const retry = rows.filter({ hasText: text }).getByRole('button', { name: '用原消息重试' });
    await retry.waitFor({ timeout: 10000 });
    const before = managedAttempts.length;
    await Promise.all([originalRetry, retry].map(button => button.evaluate(element => {
      if (element.disabled) throw new Error('Expected an actionable retry');
      element.click();
    })));
    await rows.filter({ hasText: 'Synthetic PostgreSQL reply' }).waitFor({ timeout: 30000 });
    await page.locator('.omb-message-row').filter({ hasText: 'Synthetic PostgreSQL reply' }).waitFor();
    assert.equal(managedAttempts.length - before, 1, 'two windows must share one send claim');
    assert.equal(await rows.filter({ hasText: text }).count(), 1);
  });
}

async function exerciseDecisions(app, page, inbox) {
  const action = (view, name) => view.getByRole('button', { name, exact: true });
  const open = async (suffix) => {
    const card = { ...question, request_id: `request_${suffix}`, message_id: `message_${suffix}`,
      kind: 'permission', title: `查看资料 ${suffix}`, summary: '仅限选定工作区', tool: 'read_file',
      options: ['Allow', 'Deny'], state: 'pending', revision: 'b'.repeat(64) };
    reviews.set(card.request_id, card);
    await action(inbox, '刷新请求').click();
    await action(inbox, '处理').click();
    await action(inbox, '允许').waitFor();
    return card;
  };
  const concurrent = await open('concurrent');
  await withPeer(app, page, async peer => {
    const other = peer.getByRole('region', { name: 'Bot 待处理' });
    await action(other, '处理').click();
    await action(other, '允许').waitFor();
    await Promise.all([inbox, other].map(view => action(view, '允许').evaluate(button => button.click())));
    await Promise.all([inbox, other].map(view => view.getByText('暂无 Bot 请求。').waitFor()));
    assert.deepEqual(answers.filter(row => row.id === concurrent.request_id),
      [{ id: concurrent.request_id, behavior: 'allow', revision: concurrent.revision }]);
  });
  const denied = await open('deny');
  denied.lost = true;
  await action(inbox, '拒绝').click();
  await inbox.getByText('暂无 Bot 请求。').waitFor();
  await inbox.locator('summary').click();
  await inbox.getByText('已拒绝', { exact: true }).waitFor();
  await inbox.getByText('已允许', { exact: true }).waitFor();
  await inbox.getByText('已答复', { exact: true }).waitFor();
  await inbox.locator('summary').click();
  assert.deepEqual(answers.at(-1), { id: denied.request_id, behavior: 'deny', revision: denied.revision });
  for (const reason of ['expired', 'revoked', 'changed']) {
    const card = await open(reason);
    if (reason === 'expired') card.state = 'settled';
    if (reason === 'revoked') { card.revoked = true; card.state = 'unavailable'; }
    if (reason === 'changed') { card.summary = '另一个工作区'; card.revision = 'c'.repeat(64); }
    await action(inbox, '允许').click();
    if (reason === 'changed') {
      await action(inbox, '处理').waitFor();
      assert.equal(await action(inbox, '允许').count(), 0);
      card.state = 'settled';
      await action(inbox, '刷新请求').click();
    }
    await inbox.getByText('暂无 Bot 请求。').waitFor();
    assert.equal(answers.length, 3, reason);
  }
}

async function assertOutboxWriteFailure(page, text) {
  const before = managedAttempts.length;
  await page.evaluate(() => {
    const open = indexedDB.open.bind(indexedDB);
    indexedDB.open = (name, ...args) => {
      if (name !== 'morde-openmausbot-message-outbox-v1') return open(name, ...args);
      delete indexedDB.open;
      throw new DOMException('synthetic storage error', 'QuotaExceededError');
    };
  });
  await page.getByRole('button', { name: '发送', exact: true }).click();
  const notice = page.locator('.omb-outbox-error');
  await notice.getByText(/消息未写入本地发送队列/u).waitFor();
  assert.equal(await page.getByLabel('消息内容').inputValue(), text);
  assert.equal(managedAttempts.length, before);
  await notice.getByRole('button', { name: '重新读取' }).click();
  await notice.waitFor({ state: 'hidden' });
}

async function createManagedBot(page, nav, name) {
  await nav.getByRole('link', { name: 'Bot', exact: true }).click();
  await page.getByRole('button', { name: '创建 Bot' }).click();
  const dialog = page.getByRole('dialog', { name: '创建 Bot' });
  await dialog.getByLabel('名称').fill(name);
  await dialog.getByRole('button', { name: '创建', exact: true }).click();
  await page.getByRole('link', { name: `打开 ${name} 的对话` }).click();
  await page.getByText('还没有会话。').waitFor();
}

async function exerciseDelegationReports(page) {
  await page.getByRole('navigation', { name: '工作导航' }).getByRole('link', { name: '任务', exact: true }).click();
  const tasks = page.getByRole('region', { name: 'Bot 任务', exact: true });
  for (const name of ['Research', 'Code']) {
    const row = tasks.locator('.bot-task-row-button').filter({ hasText: name });
    await row.click();
    const detail = tasks.getByRole('article', { name: '任务详情' });
    await detail.locator('.bot-task-detail-meta').filter({ hasText: name }).waitFor();
    await detail.getByRole('link', { name: '打开关联对话' }).waitFor();
    if (delegationAction === 'interrupt') {
      const stop = detail.getByRole('button', { name: '停止本次委派' });
      await stop.click();
      await detail.getByRole('button', { name: '取消', exact: true }).click();
      await stop.click();
      const response = page.waitForResponse(r => r.url().endsWith('/delegated-tasks/stop'));
      await detail.getByRole('button', { name: '确认停止委派' }).click();
      assert.equal((await response).status(), 204);
      assert.equal(managedResponses.filter(([path]) => path.endsWith('/delegated-tasks/stop')).length, 1);
      process.stdout.write('PASS managed desktop: cancel then stop one exact delegation\n');
      return;
    }
    const trace = detail.getByRole('region', { name: '执行过程' });
    const tools = trace.getByRole('button', { name: /仅看工具/u });
    await tools.click();
    const bash = trace.locator('li').filter({ hasText: 'Bash' });
    await bash.waitFor();
    assert.equal(await bash.count(), 1);
    await bash.locator('summary').press('Enter');
    await bash.locator('details[open]').waitFor();
    assert.doesNotMatch(await trace.innerText(), /echo hi/u);
    await trace.getByRole('button', { name: '全部', exact: true }).click();
    await trace.getByText('收到委派', { exact: true }).waitFor();
    await trace.getByText('委派结束', { exact: true }).waitFor();
    await trace.getByRole('button', { name: '刷新执行过程' }).click();
    if (name === 'Code' || delegationAction === 'finish') {
      await detail.getByRole('heading', { name: '工具回执' }).waitFor();
      const report = detail.locator('section').filter({ hasText: 'Bot 报告' });
      assert.ok((await report.locator('p').innerText()).length > 100);
    } else {
      await detail.getByText('结束原因').waitFor();
      assert.equal(await detail.getByRole('heading', { name: 'Bot 报告' }).count(), 0);
    }
    await detail.getByRole('button', { name: '返回列表' }).click();
    await row.waitFor();
  }
  assert.ok(managedResponses.filter(([path, status]) => path.endsWith('/delegated-tasks') && status === 200).length >= 2);
  process.stdout.write('PASS managed desktop: delegation reports and scoped receipts\\n');
}

async function exerciseManagedActions(page) {
  assert.match(startedOrigin, /^http:\/\/127\.0\.0\.1:\d{1,5}$/u);
  const nav = page.getByRole('navigation', { name: '工作导航' });
  await page.getByText('创建你的第一个 Bot').waitFor();
  await createManagedBot(page, nav, '问答助手');
  const send = async (index, text) => {
    await page.getByRole('button', { name: '新建会话' }).click();
    await page.waitForFunction(count => document.querySelectorAll('.omb-conversation-item').length === count, index);
    await page.getByRole('heading', { name: '向 问答助手 说点什么' }).waitFor();
    await page.getByLabel('消息内容').fill(text);
    await page.getByRole('button', { name: '发送', exact: true }).click();
    await page.locator('.omb-message-row').filter({ hasText: text }).waitFor();
  };
  await send(1, 'Ask one question');
  await nav.getByRole('link', { name: '待处理' }).click();
  const inbox = page.getByRole('region', { name: 'Bot 待处理' });
  const processButton = inbox.getByRole('button', { name: '处理', exact: true });
  for (let i = 0; i < 12 && !await processButton.count(); i++) {
    await inbox.getByRole('button', { name: '刷新请求' }).click();
    await processButton.waitFor({ timeout: 400 }).catch(() => {});
  }
  try {
    await processButton.click({ timeout: 3000 });
    await inbox.getByLabel('回复 Bot').fill('SyntheticScope42', { timeout: 4000 });
    await inbox.getByRole('button', { name: '提交答复' }).click();
    await inbox.getByText('暂无 Bot 请求。').waitFor();
    await inbox.locator('summary').click();
    await inbox.getByText('已答复', { exact: true }).waitFor();
    await inbox.getByRole('link', { name: '原对话' }).click();
  } catch (error) {
    throw new Error(`${error.message} · ${(await inbox.innerText()).slice(0, 350)}`);
  }
  const reply = page.locator('.omb-message-row').filter({ hasText: 'Verified answer from desktop' });
  await reply.waitFor();
  await send(2, 'Hold until interrupted');
  const started = await fetch(startedOrigin, { redirect: 'error', signal: AbortSignal.timeout(15000) });
  assert.equal(started.status, 204);
  const stop = page.getByRole('button', { name: '停止此任务' });
  const receipt = page.waitForResponse(response => response.url().endsWith('/stop'));
  await stop.click();
  const result = await receipt;
  assert.ok(result.ok(), `stop returned ${result.status()}`);
  assert.equal((await result.json()).client_message_id, managedAttempts[1].message.client_message_id);
  await stop.waitFor({ state: 'hidden' });
  await page.locator('.omb-conversation-item:not([aria-current])').click();
  await reply.waitFor();
  assert.equal(managedAttempts.length, 2);
  assert.equal(managedResponses.filter(([path]) => path.endsWith('/responses')).length, 1);
  assert.equal(managedResponses.filter(([path]) => path.endsWith('/stop')).length, 1);
  process.stdout.write('PASS managed desktop: question, verified history, exact stop, prior conversation intact\n');
}

async function exerciseSettingsAndPreferences(page, reopen) {
  const button = name => page.getByRole('button', { name, exact: true });
  const dialog = page.getByRole('dialog');
  const toggle = reopen ? '启用记忆' : '停用记忆';
  const menu = page.getByLabel('更多对话操作');
  const pinned = page.locator('.omb-conversation-item[aria-current]').filter({ hasText: '置顶 ·' });
  if (reopen) await pinned.waitFor();
  await button('Bot 设置').click();
  await button(toggle).click();
  await button('确认' + toggle).click();
  await button(reopen ? '停用记忆' : '启用记忆').waitFor();
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
  await button('Bot 协作').click();
  const partner = dialog.getByRole('checkbox', { name: /研究助手/u });
  if (reopen) {
    assert.ok(await partner.isChecked());
    await button('保存名单').click();
    await dialog.waitFor({ state: 'hidden' });
    await menu.click();
    await button('归档对话').click();
    await button('确认归档').click();
    await button('恢复对话').click();
    await page.getByLabel('消息内容').waitFor();
    await menu.click();
    const response = page.waitForResponse(r => r.url().endsWith('/forks'));
    await button('从最新消息创建分支').click();
    assert.equal((await response).status(), 201);
    await page.waitForFunction(() => document.querySelectorAll('.omb-conversation-item').length === 3);
    await page.locator('.omb-message-row').filter({ hasText: 'Synthetic offline delivery' }).waitFor();
    assert.equal(managedAttempts.length, 0);
    process.stdout.write('PASS managed desktop: new installation reads settings, collaboration, pin, archive, restore and fork\n');
  } else {
    await partner.check();
    await button('保存并加入草稿').click();
    await dialog.waitFor({ state: 'hidden' });
    const input = page.getByLabel('消息内容');
    assert.match(await input.inputValue(), /研究助手/u);
    await input.fill('');
    await menu.click();
    await button('置顶对话').click();
    await pinned.waitFor();
    process.stdout.write('PASS managed desktop: memory readback, draft only and pin\n');
  }
}

async function exerciseManagedBots(app, page) {
  const nav = page.getByRole('navigation', { name: '工作导航' });
  const messageRows = page.locator('.omb-message-row');
  await page.getByText('创建你的第一个 Bot').waitFor();
  for (const name of ['研究助手', '代码助手']) {
    await createManagedBot(page, nav, name);
    for (const index of [1, 2]) {
      await page.getByRole('button', { name: '新建会话' }).click();
      await page.waitForFunction(count => document.querySelectorAll('.omb-conversation-item').length === count, index);
      await page.getByRole('heading', { name: `向 ${name} 说点什么` }).waitFor();
      assert.equal(await messageRows.count(), 0);
      const picker = page.getByRole('combobox', { name: 'Bot 默认模型' });
      if (name === '研究助手' && index === 1) await picker.selectOption('p7654321');
      await confirmModel(page, name === '研究助手' ? 'p7654321' : 'p1234567');
      const text = `${name} · 本地合成消息 ${index}`;
      const fault = name === '研究助手' ? (index === 1 ? 'before' : 'after') : undefined;
      const lostReceipt = fault === 'after' ? once(managedEvents, 'receipt', { signal: AbortSignal.timeout(30000) }) : undefined;
      nextManagedFault = fault;
      const start = managedAttempts.length;
      await page.getByLabel('消息内容').fill(text);
      if (fault === 'before') await assertOutboxWriteFailure(page, text);
      await page.getByRole('button', { name: '发送', exact: true }).click();
      if (fault === 'before') {
        const retry = messageRows.filter({ hasText: text }).getByRole('button', { name: '用原消息重试' });
        await messageRows.filter({ hasText: text }).getByText('结果待核对', { exact: true }).waitFor();
        await retry.waitFor();
        const failedAttempts = managedAttempts.length;
        assert.ok(failedAttempts > start);
        nextManagedFault = undefined;
        await page.reload();
        await retry.waitFor();
        assert.equal(managedAttempts.length, failedAttempts, 'reload must not silently post the message');
        await retryFromTwoWindows(app, page, retry, text);
      }
      if (lostReceipt) {
        const [status, content] = await lostReceipt;
        assert.ok(status >= 200 && status < 300);
        const receipt = JSON.parse(content);
        assert.equal(receipt.client_message_id, managedAttempts[start].message.client_message_id);
        assert.equal(receipt.state, 'accepted');
      }
      await messageRows.filter({ hasText: 'Synthetic PostgreSQL reply' }).waitFor({ timeout: 30000 });
      if (fault === 'before') assert.ok(managedAttempts.length - start >= 2);
      if (!fault) assert.equal(managedAttempts.length - start, 1);
      const attempt = managedAttempts[start];
      assert.ok(attempt.key && attempt.message.client_message_id);
      for (const retry of managedAttempts.slice(start + 1)) assert.deepEqual(retry, attempt);
      if (fault === 'after') {
        await messageRows.filter({ hasText: text }).getByRole('button', { name: '用原消息重试' }).waitFor({ state: 'hidden' });
      }
      assert.equal(await messageRows.filter({ hasText: text }).count(), 1);
      assert.equal(await messageRows.count(), 2);
    }
    await page.reload();
    for (const index of [2, 1]) {
      if (index === 1) await page.locator('.omb-conversation-item:not([aria-current])').click();
      await messageRows.filter({ hasText: `${name} · 本地合成消息 ${index}` }).waitFor();
      await messageRows.filter({ hasText: 'Synthetic PostgreSQL reply' }).waitFor();
      assert.equal(await messageRows.count(), 2);
    }
  }
  await exerciseSettingsAndPreferences(page, false);
  const collision = '相同身份的不同消息';
  const sentBefore = managedAttempts.length;
  nextManagedFault = 'conflict';
  await page.getByLabel('消息内容').fill(collision);
  await page.getByRole('button', { name: '发送', exact: true }).click();
  const refused = messageRows.filter({ hasText: collision });
  await refused.getByText(/消息编号或状态发生冲突/u).waitFor();
  assert.equal(await refused.getByRole('button', { name: '用原消息重试' }).count(), 0);
  assert.equal(managedAttempts.length, sentBefore + 1);
  assert.ok(managedResponses.some(([path, status]) => path === managedAttempts[sentBefore].path && status === 409));
  await page.getByRole('combobox', { name: 'Bot 默认模型' }).selectOption('p7654321');
  await confirmModel(page, 'p7654321');
  await page.getByLabel('消息内容').fill('代码助手 · 离线交付');
  await page.getByRole('button', { name: '发送', exact: true }).click();
  await messageRows.filter({ hasText: '代码助手 · 离线交付' }).getByText('已提交').waitFor();
  assert.equal(await messageRows.filter({ hasText: 'Synthetic offline delivery' }).count(), 0);
  process.stdout.write('PASS managed desktop: 2 Bots × 2 conversations, pre-acceptance recovery, lost receipt reconciliation, isolated replies and reload\n');
}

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
    // The login markup is present before the renderer installs the submit handler.
    // A native form navigation here loses the credentials and never contacts Go.
    await login.waitForFunction(() => typeof document.querySelector('#login-form')?.onsubmit === 'function');
    // Use one renderer turn so macOS focus changes between successive
    // Electron launches cannot divert individual keystrokes to another field.
    await login.locator('#login-form').evaluate((form, fields) => {
      for (const [id, value] of Object.entries(fields)) form.querySelector('#' + id).value = value;
      if (!form.checkValidity()) throw new Error('The synthetic desktop login form is invalid.');
      form.requestSubmit(form.querySelector('#submit'));
    }, { origin, name: managed ? (otherUser ? 'another-user' : 'synthetic-user') : 'fixture',
      password: managed ? 'desktop-test-only' : 'fixture' });
    await login.waitForFunction(() => document.querySelector('#login')?.hidden ||
      document.querySelector('#message.error')?.textContent, null, { timeout: 20000 });
    assert.ok(await login.locator('#login').isHidden(), 'desktop login failed before loading the workspace');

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
    portalPage.setDefaultTimeout(managed ? 20000 : 10000);
    // The view loads before the native window attaches it and sets its bounds.
    // Navigating earlier can interrupt the initial navigation at 0 × 0.
    await portalPage.waitForFunction(() => window.innerWidth > 0 && window.innerHeight > 0);
    await portalPage.getByRole('navigation', { name: '工作导航' }).waitFor();
    if (delegationMode) {
      await exerciseDelegationReports(portalPage);
      return;
    }
    if (managed) {
      assert.ok(managedResponses.some(([path, status]) => path === '/api/auth/client-login' && status === 200));
      if (process.argv[3] === 'actions') {
        await exerciseManagedActions(portalPage);
      } else if (otherUser) {
        await portalPage.getByText('创建你的第一个 Bot').waitFor();
        assert.equal(await portalPage.locator('.omb-conversation-item, .omb-message-row').count(), 0);
        process.stdout.write('PASS managed desktop: separate account with empty Bot list\n');
      } else if (process.argv[3] === 'reopen') {
        await portalPage.getByRole('navigation', { name: '工作导航' }).getByRole('link', { name: 'Bot', exact: true }).click();
        await portalPage.getByRole('link', { name: '打开 代码助手 的对话' }).click();
        const rows = portalPage.locator('.omb-message-row');
        await portalPage.waitForFunction(() => document.querySelectorAll('.omb-conversation-item').length === 2);
        await rows.first().waitFor();
        if (!await rows.filter({ hasText: '代码助手 · 离线交付' }).count()) {
          await portalPage.locator('.omb-conversation-item:not([aria-current])').click();
        }
        await rows.filter({ hasText: 'Synthetic offline delivery' }).waitFor();
        assert.equal(await rows.filter({ hasText: '代码助手 · 离线交付' }).count(), 1);
        assert.equal(managedAttempts.length, 0);
        await confirmModel(portalPage, 'p7654321');
        await exerciseSettingsAndPreferences(portalPage, true);
        process.stdout.write('PASS managed desktop: durable reply after exit without resubmission\n');
      } else {
        await exerciseManagedBots(app, portalPage);
      }
      assert.ok(managedResponses.some(([path, status]) => path === '/api/me' && status === 200));
      return;
    }

    if (process.argv[2] === '--attachment') {
      dropNextChatReceipt = false;
      await attachmentSmoke.exercise(portalPage, routineBotID, alphaConversationID, chatAttempts, chatMessages, syntheticBots);
      return;
    }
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
    assert.equal(await portalPage.locator('.morde-network-connecting').count(), 0,
      'a task HTTP error must not put the entire client in reconnecting mode');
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

    await taskPanel.getByText('本地合成任务').click();
    const taskTrace = taskPanel.getByRole('region', { name: '执行过程' });
    await taskTrace.getByRole('button', { name: '查看更早的 2 条' }).click();
    await taskTrace.getByText('创建工作任务').waitFor();
    await taskTrace.getByRole('button', { name: '仅看工具 · 13' }).click();
    await taskTrace.locator('summary').last().press('Enter');
    await taskTrace.getByText('输出片段 1000 字节').last().waitFor();
    assert.ok(await taskTrace.evaluate(el => el.scrollWidth <= el.clientWidth + 1), 'timeline overflowed the side panel');
    denyTimeline = true;
    await taskTrace.getByRole('button', { name: '刷新执行过程' }).click();
    await taskTrace.getByText('当前账号无权查看执行过程。').waitFor();
    assert.doesNotMatch(await taskTrace.innerText(), /WebSearch|mcp__docs__|private timeline/u);
    denyTimeline = false;
    await taskPanel.getByRole('button', { name: '返回列表' }).click();
    process.stdout.write('PASS task panel: timeline expansion, narrow layout, access revoked\n');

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
    await portalPage.getByRole('button', { name: 'Bot 设置', exact: true }).click();
    const options = portalPage.getByRole('dialog', { name: 'Bot 设置' });
    for (const action of ['暂停技能', '恢复技能']) {
      await options.getByRole('button', { name: action + ' release-notes' }).click();
      await options.getByRole('button', { name: '确认' + action }).click();
    }
    await options.getByRole('button', { name: '暂停技能 release-notes' }).waitFor();
    await options.getByRole('button', { name: '取消', exact: true }).click();
    process.stdout.write('PASS private skill pause, resume and readback\n');
    const modelPicker = portalPage.getByRole('combobox', { name: 'Bot 默认模型' });
    await confirmModel(portalPage, 'p1234567');
    await modelPicker.selectOption('p7654321');
    await confirmModel(portalPage, 'p7654321');
    assert.equal(botModels.get(routineBotID), 'p7654321');
    await portalPage.reload();
    await confirmModel(portalPage, 'p7654321');
    refuseModel = true;
    await modelPicker.selectOption('p1234567');
    const modelError = portalPage.locator('.omb-composer [role="alert"]').filter({ hasText: '保存 Bot 模型失败' });
    await modelError.waitFor({ timeout: 10000 });
    assert.doesNotMatch(await modelError.innerText(), /private synthetic/u);
    await confirmModel(portalPage, 'p7654321');
    assert.equal(botModels.size, 1);
    refuseModel = false;
    await modelError.getByRole('button', { name: '知道了' }).click();
    await composer.fill('回执丢失后沿原消息身份恢复');
    assert.equal(await composer.inputValue(), '回执丢失后沿原消息身份恢复');
    await sendButton.click({ timeout: 10000 });
    const uncertainMessage = portalPage.locator('.omb-message-row').filter({ hasText: '回执丢失后沿原消息身份恢复' });
    // A persisted, unclaimed draft can also expose retry. Wait for the
    // actual lost-receipt state before inspecting the message or clicking.
    await uncertainMessage.getByText('结果待核对', { exact: true }).waitFor({ timeout: 10000 });
    await uncertainMessage.getByRole('button', { name: '用原消息重试' }).waitFor({ timeout: 10000 });
    assert.match(await uncertainMessage.innerText(), /消息结果尚未确认|尚未确认是否收到/u,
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
    await confirmModel(portalPage, 'p1234567');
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
    const more = portalPage.locator('.omb-actions-menu summary');
    await more.click();
    await portalPage.getByRole('button', { name: '搜索对话内容' }).click({ timeout: 4000 });
    const findText = portalPage.getByRole('textbox', { name: '搜索对话内容' });
    await findText.fill('回执丢失');
    assert.equal(await portalPage.locator('.omb-message-row').count(), 1);
    await findText.fill('不存在的合成内容');
    assert.equal(await portalPage.locator('.omb-message-row').count(), 0);
    await findText.press('Escape');
    await more.click();
    await portalPage.getByRole('button', { name: '置顶对话' }).click();
    await alphaConversation.getByText('置顶 · Alpha 会话').waitFor({ timeout: 4000 });
    await more.click();
    await portalPage.getByRole('button', { name: '归档对话' }).click();
    await portalPage.getByRole('button', { name: '确认归档' }).click();
    await portalPage.getByRole('heading', { name: '已归档' }).waitFor({ timeout: 4000 });
    await more.click();
    await portalPage.getByRole('button', { name: '取消归档' }).click();
    await alphaConversation.waitFor({ timeout: 4000 });
    assert.equal(await composer.inputValue(), '第一份独立草稿');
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
    assert.deepEqual(answers, [{ id: question.request_id, revision: 'a'.repeat(64), behavior: 'answer', message: '仅整理本地项目文档' }]);
    await exerciseDecisions(app, portalPage, inbox);
    process.stdout.write('PASS decisions: shared approval claim, lost denial receipt, revalidated history, expiry, revocation, changed target\n');
    assert.equal(await nav.locator('.omb-nav-count').count(), 0);
    assert.equal(subscriptions.size, 0, 'leaving the workbench must release all event streams');
    assert.deepEqual(badCursors, [], 'each subscription must own its event cursor');

    // A fresh empty account has a different presentation from a read failure.
    noModels = true;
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
      if (noModels) {
        await dialog.getByRole('link', { name: '配置并验证文本模型' }).waitFor({ timeout: 8000 });
        assert.equal(await dialog.getByRole('button', { name: '创建', exact: true }).isDisabled(), true);
        assert.equal(syntheticBots.length, 0);
        noModels = false;
        await dialog.getByRole('button', { name: '重新检查' }).click();
        assert.equal(await dialog.getByLabel('名称').inputValue(), name);
      }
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
    const beforeFull = chatReceipts.size;
    const queueText = '队列满后仍用原编号';
    nextChatRefusal = 'queue_full';
    await composer.fill(queueText);
    await sendButton.click();
    const fullRow = portalPage.locator('.omb-message-row').filter({ hasText: queueText });
    await fullRow.getByText(/对话队列已满/u).waitFor();
    assert.equal(chatReceipts.size, beforeFull);
    const firstFullAttempt = chatAttempts.at(-1);
    await fullRow.getByRole('button', { name: '用原消息重试' }).click();
    await fullRow.getByText('已提交').waitFor();
    assert.deepEqual(chatAttempts.at(-1), firstFullAttempt);
    assert.equal(chatReceipts.size, beforeFull + 1);

    // The upstream accepted the message but an intermediary returned 503.
    // A gap notice must force a read even when no changed event is available.
    const uncertain = '服务恢复后通过快照核对';
    nextChatRefusal = 'unavailable';
    await composer.fill(uncertain);
    await sendButton.click();
    const recoveryRow = portalPage.locator('.omb-message-row').filter({ hasText: uncertain });
    await recoveryRow.getByText('结果待核对').waitFor();
    await recoveryRow.getByText(/消息服务暂时不可用/u).waitFor();
    assert.doesNotMatch(await recoveryRow.innerText(), /synthetic internal protocol detail/u);
    const attemptCount = chatAttempts.length;
    const { conversationID, botID, body } = chatAttempts.at(-1);
    assert.equal(body.text, uncertain);
    const stream = [...subscriptions].find(([, id]) => id === conversationID)?.[0];
    assert.ok(stream, 'the current conversation needs a live event subscription');
    chatMessages.get(`${botID}:${conversationID}`).push({
      id: 'message_after_gap', role: 'user', kind: 'text', text: body.text,
      client_message_id: body.client_message_id, delivery_state: 'accepted',
    });
    stream.write('event: ready\ndata: {"resync":true}\n\n');
    await recoveryRow.getByText('已提交').waitFor();
    assert.equal(await recoveryRow.count(), 1);
    assert.equal(await recoveryRow.getByRole('button', { name: '用原消息重试' }).count(), 0);
    assert.equal(chatAttempts.length, attemptCount);

    const conflictText = '编号冲突时不可覆盖原消息';
    nextChatRefusal = 'idempotency_conflict';
    await composer.fill(conflictText);
    await sendButton.click();
    const refusedRow = portalPage.locator('.omb-message-row').filter({ hasText: conflictText });
    await refusedRow.getByText(/消息编号或状态发生冲突/u).waitFor();
    assert.equal(await refusedRow.getByRole('button', { name: '用原消息重试' }).count(), 0);
    assert.doesNotMatch(await refusedRow.innerText(), /synthetic internal protocol detail/u);
    assert.equal(chatReceipts.size, beforeFull + 1);
    assert.deepEqual(badCursors, []);
    await attachmentSmoke.exercise(portalPage, botID, conversationID, chatAttempts, chatMessages, syntheticBots);
    process.stdout.write('PASS actual Electron Portal: 13 layouts, 2 Bots × 2 conversations, scoped questions, shared task filter, error recovery, durable message retry, queue full, 503 recovery via event resync and ID conflict, Bot isolation, empty catalog, model switch/reload/refusal, routines/task projection, and notifications\n');
  } catch (error) {
    if (managed || delegationMode) process.stderr.write(JSON.stringify(managedResponses.slice(-12).map(([path, status]) => [path.split('/')[2], status])) + '\n');
    throw error;
  } finally {
    await app?.close().catch(() => {});
    await new Promise((resolveClose) => server.close(resolveClose));
    rmSync(profileRoot, { recursive: true, force: true });
  }
}

main().catch((error) => { process.stderr.write(`${error.stack || error.message}\n`); process.exitCode = 1; });
