const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { isDeepStrictEqual } = require('node:util');

// In-memory fixture only. Never read a user's disk or contact an upstream host.
function createAttachmentSmoke() {
  const text = 'Synthetic workspace preview';
  const ref = {
    host_id: 'h1234567', workspace_id: 'w1234567', path: 'docs/summary.md', revision: 7,
    size_bytes: Buffer.byteLength(text), sha256: createHash('sha256').update(text).digest('hex'),
  };
  const large = { ...ref, path: 'docs/large.md', size_bytes: 40961 };
  const host = { id: ref.host_id, name: '测试电脑', state: 'running', owned: true,
    workspaces: [{ workspace: { id: ref.workspace_id, state: 'ready', name: '测试工作区', revision: ref.revision },
      state: 'active', binding_version: 1, desired_revision: ref.revision, applied_revision: ref.revision, sync_state: 'healthy' }] };
  let subject;
  let revoked = false;
  let previews = 0;
  let refused = 0;
  async function handle(request, url, json, readJSON) {
    if (!subject) return false;
    const { botID, conversationID, partner } = subject;
    if (url.pathname === `/api/bots/${botID}/conversation-preferences` && request.method === 'GET') {
      json({ items: [{ conversation_id: conversationID, mark: 'none', participant_bot_ids: [partner.id] }] });
      return true;
    }
    if (url.pathname === '/api/hosts' && request.method === 'GET') {
      json({ items: [host] });
      return true;
    }
    if (url.pathname === `/api/bots/${botID}/resource-grants` && request.method === 'GET') {
      json({ bot_id: botID, items: revoked ? [] : [{ bot_id: botID, host_id: host.id, workspace_id: ref.workspace_id,
        version: 1, permissions: ['read'], revoked_at: null, created_at: new Date().toISOString(), updated_at: new Date().toISOString() }] });
      return true;
    }
    if (url.pathname !== `/api/bots/${botID}/conversations/${conversationID}/workspace-files` || request.method !== 'POST') return false;
    const body = await readJSON(request);
    if (revoked || body.host_id !== host.id || body.workspace_id !== ref.workspace_id || (body.file && !isDeepStrictEqual(body.file, ref))) {
      refused++;
      json({ error: { code: 'forbidden', message: 'private synthetic denial' } }, 403);
    } else if (body.file) {
      previews++;
      json({ items: [ref], preview: text, revision: ref.revision });
    } else if (body.after === ref.path && body.revision === ref.revision) {
      json({ items: [{ ...ref, path: 'docs/tail.md' }], revision: ref.revision });
    } else json({ items: [large, ref], revision: ref.revision, next_after: ref.path });
    return true;
  }
  async function exercise(page, botID, conversationID, chatAttempts, chatMessages, bots) {
    const partner = bots.find(bot => bot.id !== botID);
    assert.ok(partner);
    subject = { botID, conversationID, partner };
    const button = name => page.getByRole('button', { name, exact: true });
    const composer = page.getByLabel('消息内容');
    const message = '检查合成工作区摘要';
    const dialog = page.getByRole('dialog');
    const before = chatAttempts.length;
    await composer.fill(message);
    await button('引用工作区文件').click();
    await button('测试电脑 · 测试工作区').click();
    const big = dialog.getByRole('button', { name: /large.md/u });
    await big.waitFor();
    assert.ok(await big.isDisabled());
    await dialog.getByRole('button', { name: '下一页' }).click();
    await dialog.getByRole('button', { name: /tail.md/u }).waitFor();
    await dialog.getByRole('button', { name: '上一页' }).click();
    await big.waitFor();
    assert.match(await big.innerText(), /超过 40 KiB/u);
    await dialog.getByRole('button', { name: /summary.md/u }).click();
    await dialog.getByText(text, { exact: true }).waitFor();
    await button('关闭窗口').click();
    assert.equal(await composer.inputValue(), message);
    assert.equal(chatAttempts.length, before);
    await button('引用工作区文件').click();
    await button('测试电脑 · 测试工作区').click();
    await dialog.getByRole('button', { name: /summary.md/u }).click();
    await button('引用到草稿').click();
    await button('移除文件引用').waitFor();
    assert.equal(await composer.inputValue(), message);
    await button('发送').click();
    const row = page.locator('.omb-message-row').filter({ hasText: message });
    await row.getByText('已提交').waitFor();
    assert.equal(chatAttempts.length, before + 1);
    const sent = chatAttempts.at(-1);
    assert.equal(sent.botID, botID);
    assert.equal(sent.conversationID, conversationID);
    assert.equal(sent.body.text, message);
    assert.deepEqual(sent.body.workspace_file, ref);
    assert.ok(!JSON.stringify(sent.body).includes(text));
    assert.deepEqual(chatMessages.get(`${botID}:${conversationID}`).at(-1).workspace_file, ref);
    await page.reload();
    const open = row.getByRole('button', { name: /查看引用 · docs/u });
    await open.click();
    await dialog.getByText(text, { exact: true }).waitFor();
    await button('关闭窗口').click();
    revoked = true;
    await open.click();
    await dialog.getByText(/无法访问此文件/u).waitFor();
    assert.doesNotMatch(await dialog.innerText(), /private synthetic denial|Synthetic workspace preview/u);
    assert.equal(previews, 3);
    assert.equal(refused, 1);
    assert.equal(chatAttempts.length, before + 1);
    await button('关闭窗口').click();
    const task = '合成单次委派';
    await composer.fill(task);
    const model = page.getByRole('combobox', { name: 'Bot 默认模型' });
    const waitModel = value => page.waitForFunction(id => {
      const field = document.querySelector('select[aria-label="Bot 默认模型"]');
      return field && !field.disabled && field.value === id;
    }, value, { timeout: 10000 });
    if (await model.inputValue() !== 'p1234567') await model.selectOption('p1234567');
    await waitModel('p1234567');
    await button('协作发送').click();
    const confirm = button('确认授权并发送');
    const candidate = dialog.getByRole('checkbox', { name: partner.name, exact: false });
    await candidate.check();
    await dialog.getByText(/当前模型不支持工具调用/u).waitFor();
    assert.ok(await confirm.isDisabled());
    await button('取消').click();
    assert.equal(await composer.inputValue(), task);
    await model.selectOption('p7654321');
    await waitModel('p7654321');
    await button('协作发送').click();
    await confirm.waitFor();
    assert.ok(await confirm.isDisabled());
    assert.match(await dialog.innerText(), /不开放对话历史或工作区文件/u);
    await candidate.check();
    assert.equal(chatAttempts.length, before + 1);
    await confirm.click();
    await page.locator('.omb-message-row').filter({ hasText: task }).getByText('已提交').waitFor();
    assert.deepEqual(chatAttempts.at(-1).body.delegated_bot_ids, [partner.id]);
    assert.equal(chatAttempts.at(-1).body.workspace_file, undefined);
    const next = '合成独立消息';
    await composer.fill(next);
    await button('发送').click();
    await page.locator('.omb-message-row').filter({ hasText: next }).getByText('已提交').waitFor();
    assert.equal(chatAttempts.length, before + 3);
    assert.equal(chatAttempts.at(-1).body.delegated_bot_ids, undefined);
    process.stdout.write('PASS actual Electron, synthetic API: explicit consent limited to one message and one collaborator\n');
    subject = undefined;
    process.stdout.write('PASS actual Electron, synthetic API: workspace file preview, cancellation, size limit, reference send, reload, and revocation\n');
  }
  return { handle, exercise };
}

module.exports = { createAttachmentSmoke };
