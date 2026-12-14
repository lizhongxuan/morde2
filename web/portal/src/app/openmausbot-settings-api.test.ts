import { afterEach, describe, expect, it, vi } from 'vitest';
import { getOpenMausBotSettingsSummary } from './openmausbot-settings-api';

const botID = 'bot_0123456789abcdef0123456789abcdef';
const page = {
  bot_id: botID, display_name: '需求助手', model_id: 'deepseek-chat', skills: [{ name: 'release-notes', enabled: true }],
  skills_complete: true, memory_index_bytes: 2048, tools: [], tools_available: false, tools_blocked_by: ['T09', 'T10'],
};

afterEach(() => vi.unstubAllGlobals());

describe('OpenMausBot settings summary API', () => {
  it('validates the Bot scope and drops any unapproved secret or memory fields', async () => {
    const fetchStub = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      ...page, api_key: 'sk_private', memory: 'private memory text', mcp_servers: [{ command: 'secret-command' }],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    vi.stubGlobal('fetch', fetchStub);

    const summary = await getOpenMausBotSettingsSummary(botID);

    expect(fetchStub.mock.calls[0]?.[0]).toBe(`/api/bots/${botID}/settings-summary`);
    expect(summary).toEqual(page);
    expect(summary).not.toHaveProperty('api_key');
    expect(summary).not.toHaveProperty('memory');
    expect(summary).not.toHaveProperty('mcp_servers');
  });

  it('rejects mismatched Bot IDs and unsafe model identifiers', async () => {
    const fetchStub = vi.fn().mockResolvedValue(new Response(JSON.stringify({ ...page, bot_id: 'another_bot' }), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    }));
    vi.stubGlobal('fetch', fetchStub);
    await expect(getOpenMausBotSettingsSummary(botID)).rejects.toThrow('OpenMausBot 设置摘要与当前 Bot 不匹配');

    fetchStub.mockResolvedValueOnce(new Response(JSON.stringify({ ...page, model_id: 'sk-live-secret' }), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    }));
    await expect(getOpenMausBotSettingsSummary(botID)).rejects.toThrow('OpenMausBot 设置摘要与当前 Bot 不匹配');
  });

  it('treats an omitted model identifier as unavailable', async () => {
    const withoutModel = { ...page, model_id: undefined };
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(withoutModel), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    })));
    await expect(getOpenMausBotSettingsSummary(botID)).resolves.toMatchObject({ model_id: null });
  });
});
