import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { IDBFactory } from 'fake-indexeddb';
import { MemoryRouter } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api } from '../api/client';
import { portalApi } from '../app/api';
import { openMausBotMessageOutbox, openMausBotOutboxScope } from '../app/openmausbot-message-outbox';
import { openMausBotRequestActionLedger } from '../app/openmausbot-request-action-ledger';
import { ToastProvider } from '../app/toast';
import { getOpenMausBotSettingsSummary, type OpenMausBotSettingsSummary as SettingsSummary } from '../app/openmausbot-settings-api';
import { listConversationPreferences } from '../app/openmausbot-conversation-actions';
import { BotAssistant } from './BotAssistant';

vi.mock('../app/openmausbot-conversation-actions', () => ({
  listConversationPreferences: vi.fn(), saveConversationPreferences: vi.fn(), forkConversation: vi.fn(),
}));
vi.mock('../app/auth', () => ({ useAuth: () => ({ user: { id: 'u1234567', name: '测试用户' } }) }));
vi.mock('../app/openmausbot-api', () => ({
  listOpenMausBots: vi.fn(), createOpenMausBot: vi.fn(), updateOpenMausBot: vi.fn(), updateOpenMausBotModel: vi.fn(),
  listOpenMausBotConversations: vi.fn(), createOpenMausBotConversation: vi.fn(), updateOpenMausBotConversation: vi.fn(),
  listOpenMausBotDelegatedTasks: vi.fn(),
  listOpenMausBotTasks: vi.fn(),
  openMausBotTaskFeedQueryKey: (userID: string, botID = '') => ['openmausbot-task-feed', userID, botID || 'all'],
  listOpenMausBotMessages: vi.fn(), sendOpenMausBotMessage: vi.fn(), openOpenMausBotConversationEvents: vi.fn(),
  isOpenMausBotQueueFullError: (error: unknown) => Boolean(error && typeof error === 'object' && 'status' in error && 'code' in error &&
    (error as { status?: unknown }).status === 409 && (error as { code?: unknown }).code === 'queue_full'),
  getOpenMausBotConversationRequest: vi.fn(), respondOpenMausBotConversationRequest: vi.fn(), stopOpenMausBotMessage: vi.fn(),
  readOpenMausBotStreamEvent: (event: { event: string; data: string; id: string }) => {
    try { return { ...event, dataValue: JSON.parse(event.data) as Record<string, unknown> }; } catch { return event; }
  },
}));
vi.mock('../app/openmausbot-settings-api', () => ({ getOpenMausBotSettingsSummary: vi.fn() }));

import {
  createOpenMausBot,
  createOpenMausBotConversation,
  listOpenMausBotConversations,
  listOpenMausBotMessages,
  listOpenMausBots,
  getOpenMausBotConversationRequest,
  listOpenMausBotDelegatedTasks,
  listOpenMausBotTasks,
  openOpenMausBotConversationEvents,
  respondOpenMausBotConversationRequest,
  sendOpenMausBotMessage,
  stopOpenMausBotMessage,
  updateOpenMausBot,
  updateOpenMausBotModel,
  updateOpenMausBotConversation,
  type OpenMausBotDelegatedTaskPage,
  type OpenMausBotTaskPage,
} from '../app/openmausbot-api';

const botA = { id: 'bot_0123456789abcdef0123456789abcdef', name: '需求助手', description: '', state: 'active' as const };
const botB = { id: 'bot_fedcba9876543210fedcba9876543210', name: '测试助手', description: '', state: 'active' as const };
const botSettingsSummary: SettingsSummary = {
  bot_id: botA.id, display_name: botA.name, model_id: 'p1234567', skills: [{ name: 'release-notes', enabled: true }],
  skills_complete: true, memory_index_bytes: 2048, tools: [], tools_available: false, tools_blocked_by: ['T09', 'T10'],
};
const resourceHost = {
  id: 'h1234567', name: '开发电脑', workspaces: [{
    workspace: { id: 'w1234567', name: '项目区', revision: 1, used_bytes: 0, state: 'ready' },
    directory: '/workspace', state: 'active', binding_version: 1, desired_revision: 1, applied_revision: 1,
    sync_state: 'healthy', sync_conflicts: [],
  }],
} as never;
const availableModels = {
  items: [
    { id: 'p1234567', name: 'DeepSeek', model_name: 'deepseek-chat', capabilities: { text: true, tools: false, vision: false } },
    { id: 'p7654321', name: 'Qwen', model_name: 'qwen-plus', capabilities: { text: true, tools: true, vision: false } },
    { id: 'p2222222', name: '未验证', model_name: 'hidden-model', capabilities: { text: false, tools: false, vision: false } },
  ],
  configuration_status: 'configured' as const,
  default_model_configured: true,
  default_model_id: 'p1234567',
};
const conversationA = {
  id: '12345678-1234-4234-8234-123456789abc', bot_id: botA.id, title: '需求评审', state: 'active' as const,
  created_at: '2026-12-13T00:00:00Z', updated_at: '2026-12-13T00:00:00Z',
};
const conversationB = { ...conversationA, id: '87654321-4321-4234-8234-cba987654321', bot_id: botB.id, title: '测试分析' };
const requestCardMessage = {
  id: 'msg_request_0001', role: 'bot', kind: 'options', text: '需要你的确认',
  card: { requestId: 'req_0001', requestType: 'permission', title: '执行命令', subtitle: '是否允许运行此命令？', options: ['Allow', 'Deny'], tool: 'terminal' },
};
const permissionRequest = {
  revision: 'a'.repeat(64),
  bot_id: botA.id, conversation_id: conversationA.id, request_id: 'req_0001', message_id: requestCardMessage.id,
  kind: 'permission' as const, state: 'pending' as const, title: '执行命令', summary: '是否允许运行此命令？',
  options: ['Allow', 'Deny'], tool: 'terminal', answered: '', answered_text: '', read_only_reason: '',
};
const delegatedTaskPage: OpenMausBotDelegatedTaskPage = {
  main_bot_id: botA.id, conversation_id: conversationA.id, truncated: false, as_of: '2026-12-13T01:00:00Z',
  items: [{
    delegation_id: 'delegation_0001', parent_message_id: 'message_0001',
    collaborator_bot_id: 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', collaborator_name: '调研助手', title: '整理背景资料',
    state: 'working' as const, state_at: '2026-12-13T00:59:00Z', why: '', details_available: true, status_consistent: true,
    result_report: '', result_verified: false as const, evidence: [], evidence_truncated: false,
    can_stop: false as const, stop_unavailable_reason: 'no_guarded_active_turn_snapshot',
  }],
};
function hangingEventStream() {
  const stream = new ReadableStream<Uint8Array>({ start() {} });
  return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

function renderAssistant(path = '/assistant', client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } })) {
  return render(<MemoryRouter initialEntries={[path]}><QueryClientProvider client={client}><ToastProvider><BotAssistant /></ToastProvider></QueryClientProvider></MemoryRouter>);
}

beforeEach(() => {
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1120 });
  vi.stubGlobal('indexedDB', new IDBFactory());
  localStorage.clear();
  vi.mocked(listConversationPreferences).mockResolvedValue({ items: [] });
  vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA, botB] });
  vi.mocked(listOpenMausBotConversations).mockImplementation(async (botID) => ({ items: botID === botA.id ? [conversationA] : [conversationB] }));
  vi.mocked(listOpenMausBotDelegatedTasks).mockResolvedValue(delegatedTaskPage);
  vi.mocked(listOpenMausBotTasks).mockResolvedValue({ items: [], next_cursor: null, has_more: false, as_of: '2026-12-13T01:00:00Z', history_window_days: 30, truncated: false } satisfies OpenMausBotTaskPage);
  vi.mocked(listOpenMausBotMessages).mockResolvedValue({ items: [], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null });
  vi.mocked(openOpenMausBotConversationEvents).mockResolvedValue(hangingEventStream());
  vi.mocked(sendOpenMausBotMessage).mockImplementation(async ({ clientMessageID }) => ({ client_message_id: clientMessageID, state: 'accepted', queued: false }));
  vi.mocked(getOpenMausBotConversationRequest).mockResolvedValue(permissionRequest);
  vi.mocked(respondOpenMausBotConversationRequest).mockResolvedValue({ request_id: 'req_0001', state: 'submitted' });
  vi.mocked(stopOpenMausBotMessage).mockResolvedValue({ client_message_id: 'client-message-0001', state: 'stop_requested' });
  vi.mocked(createOpenMausBot).mockResolvedValue({ ...botA, id: 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', name: '新助手' });
  vi.mocked(createOpenMausBotConversation).mockResolvedValue({ ...conversationA, id: 'aaaaaaaa-1234-4234-8234-123456789abc', title: '新会话' });
  vi.mocked(updateOpenMausBot).mockImplementation(async (input) => ({ ...botA, ...input }));
  vi.mocked(updateOpenMausBotModel).mockResolvedValue();
  vi.mocked(updateOpenMausBotConversation).mockImplementation(async (input) => ({ ...conversationA, ...input }));
  vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue(botSettingsSummary);
  vi.spyOn(portalApi, 'capabilities').mockResolvedValue({
    api_version: '1', service_instance_id: '12345678-1234-4234-8234-123456789abc',
    supported_features: ['openmausbot_model_write'], default_max_request_bytes: 1048576,
    hub_version: null, event_version: null, minimum_client_version: null,
  });
  vi.spyOn(portalApi, 'availableModels').mockResolvedValue(availableModels);
  vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
  vi.spyOn(api, 'GET').mockImplementation(((path: string) => Promise.resolve({
    data: path === '/api/bots/{id}/resource-grants' ? { bot_id: botA.id, items: [] } : undefined,
    response: new Response(null, { status: 200 }),
  })) as never);
});

afterEach(() => {
  cleanup();
  window.history.replaceState({}, '', '/');
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  vi.restoreAllMocks();
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1120 });
});

describe('Morde Bot assistant', () => {
  it('shows a Bot-list error beside the list, hides the empty-stream status, and retries that list', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBots)
      .mockRejectedValueOnce(new ApiError({ message: 'internal service detail', code: 'internal', status: 503 }))
      .mockResolvedValue({ items: [botA, botB] });

    renderAssistant();
    const errorCopy = await screen.findByText('无法读取 Bot 列表：服务暂不可用。');
    const alert = errorCopy.closest('[role="alert"]') as HTMLElement;
    expect(alert).toHaveClass('is-error');
    expect(alert).toHaveTextContent('无法读取 Bot 列表：服务暂不可用。');
    expect(alert).not.toHaveTextContent('internal service detail');
    expect(within(alert).getByRole('button', { name: '重试读取 Bot' })).toBeInTheDocument();
    expect(screen.getByText('正在连接实时更新')).toHaveAttribute('hidden');

    await user.click(within(alert).getByRole('button', { name: '重试读取 Bot' }));
    await waitFor(() => expect(listOpenMausBots).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole('button', { name: '选择 Bot' })).toBeEnabled();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('explains an unsupported Bot-list endpoint without offering a futile retry', async () => {
    vi.mocked(listOpenMausBots).mockRejectedValueOnce(new ApiError({
      message: 'private route detail', code: 'not_found', status: 404,
    }));

    renderAssistant();
    const errorCopy = await screen.findByText('当前服务版本暂不支持读取 Bot 列表，请联系管理员确认。');
    const alert = errorCopy.closest('[role="alert"]') as HTMLElement;
    expect(alert).toHaveTextContent('当前服务版本暂不支持读取 Bot 列表，请联系管理员确认。');
    expect(alert).not.toHaveTextContent('private route detail');
    expect(within(alert).queryByRole('button')).toBeNull();
  });

  it('keeps a conversation-list error and its retry beside the conversation list', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotConversations)
      .mockRejectedValueOnce(new ApiError({ message: 'internal service detail', code: 'internal', status: 503 }))
      .mockResolvedValue({ items: [conversationA] });

    renderAssistant();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveClass('is-error');
    expect(alert).toHaveTextContent('无法读取会话列表：服务暂不可用。');
    expect(within(alert).getByRole('button', { name: '重试读取会话' })).toBeInTheDocument();

    await user.click(within(alert).getByRole('button', { name: '重试读取会话' }));
    await waitFor(() => expect(listOpenMausBotConversations).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole('heading', { name: '需求评审' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('groups simultaneous Bot and conversation refresh failures and marks cached data as possibly outdated', async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } });
    client.setQueryData(['openmausbot-bots', 'u1234567'], { items: [botA, botB] });
    client.setQueryData(['openmausbot-conversations', 'u1234567', botA.id], { items: [conversationA] });
    vi.mocked(listOpenMausBots)
      .mockRejectedValueOnce(new ApiError({ message: 'internal diagnostic', code: 'internal', status: 503 }))
      .mockResolvedValue({ items: [botA, botB] });
    vi.mocked(listOpenMausBotConversations)
      .mockRejectedValueOnce(new ApiError({ message: 'internal diagnostic', code: 'internal', status: 503 }))
      .mockResolvedValue({ items: [conversationA] });

    renderAssistant('/assistant', client);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Bot 列表刷新失败，仍显示上次成功读取的数据，可能已过期。服务暂不可用。');
    expect(alert).toHaveTextContent('会话列表刷新失败，仍显示上次成功读取的数据，可能已过期。服务暂不可用。');
    expect(alert).not.toHaveTextContent('internal diagnostic');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    expect(screen.getByRole('heading', { name: '需求评审' })).toBeInTheDocument();

    await user.click(within(alert).getByRole('button', { name: '重试读取 Bot' }));
    await waitFor(() => expect(listOpenMausBots).toHaveBeenCalledTimes(2));
    const remainingAlert = screen.getByRole('alert');
    expect(within(remainingAlert).queryByRole('button', { name: '重试读取 Bot' })).toBeNull();
    expect(within(remainingAlert).getByRole('button', { name: '重试读取会话' })).toBeInTheDocument();

    await user.click(within(remainingAlert).getByRole('button', { name: '重试读取会话' }));
    await waitFor(() => expect(listOpenMausBotConversations).toHaveBeenCalledTimes(2));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('hides cached Bot and conversation names after access is denied', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } });
    client.setQueryData(['openmausbot-bots', 'u1234567'], { items: [botA, botB] });
    client.setQueryData(['openmausbot-conversations', 'u1234567', botA.id], { items: [conversationA] });
    vi.mocked(listOpenMausBots).mockRejectedValueOnce(new ApiError({ message: 'private detail', code: 'forbidden', status: 403 }));

    renderAssistant('/assistant', client);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法读取 Bot 列表：当前账号无权访问，请联系管理员。');
    expect(within(alert).queryByRole('button')).toBeNull();
    expect(screen.queryByText('需求助手')).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: '需求评审' })).not.toBeInTheDocument();
    expect(screen.getByText('无权访问 Bot')).toBeInTheDocument();
  });

  it('shows the OpenMausBot read-only summary inside Bot settings', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    expect(await within(dialog).findByText('p1234567')).toBeInTheDocument();
    expect(within(dialog).getByText('release-notes · 已启用')).toBeInTheDocument();
    expect(getOpenMausBotSettingsSummary).toHaveBeenCalledWith(botA.id);
  });

  it('retries a failed current-model settings read without refreshing unrelated resources', async () => {
    vi.mocked(getOpenMausBotSettingsSummary).mockRejectedValue(new Error('offline'));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    const retry = await within(dialog).findByRole('button', { name: '重试读取模型设置' });
    expect(within(dialog).getAllByRole('alert')).toHaveLength(1);
    const settingsReadsBeforeRetry = vi.mocked(getOpenMausBotSettingsSummary).mock.calls.length;
    const botReadsBeforeRetry = vi.mocked(listOpenMausBots).mock.calls.length;
    const conversationReadsBeforeRetry = vi.mocked(listOpenMausBotConversations).mock.calls.length;
    vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue(botSettingsSummary);
    await user.click(retry);

    expect(await within(dialog).findByRole('combobox', { name: 'Bot 模型' })).toBeInTheDocument();
    expect(getOpenMausBotSettingsSummary).toHaveBeenCalledTimes(settingsReadsBeforeRetry + 1);
    expect(listOpenMausBots).toHaveBeenCalledTimes(botReadsBeforeRetry);
    expect(listOpenMausBotConversations).toHaveBeenCalledTimes(conversationReadsBeforeRetry);
  });

  it('defaults every Bot resource permission to off for an explicitly selected Host and Workspace', async () => {
    vi.mocked(portalApi.hosts).mockResolvedValue({ items: [resourceHost] });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    const targetPicker = await within(dialog).findByRole('combobox', { name: 'Bot 可访问资源' });
    await waitFor(() => expect(targetPicker).toHaveValue(JSON.stringify(['h1234567', 'w1234567'])));
    expect(within(dialog).getByRole('option', { name: '开发电脑 · 项目区' })).toBeInTheDocument();
    for (const permission of ['读取', '写入', '终端', '界面操作']) {
      expect(within(dialog).getByRole('checkbox', { name: permission })).not.toBeChecked();
    }
    expect(within(dialog).getByText(/默认无权限/u)).toBeInTheDocument();
    expect(within(dialog).getByText(/写入、终端和界面操作暂不可授权/u)).toBeInTheDocument();
  });

  it('saves only selected resource permissions with a version-zero compare-and-swap', async () => {
    vi.mocked(portalApi.hosts).mockResolvedValue({ items: [resourceHost] });
    const put = vi.spyOn(api, 'PUT').mockImplementation((() => Promise.resolve({
      data: { bot_id: botA.id, host_id: 'h1234567', workspace_id: 'w1234567', permissions: ['read'], version: 1,
        created_at: '2026-12-13T00:00:00Z', updated_at: '2026-12-13T00:00:00Z', revoked_at: null },
      response: new Response(null, { status: 200 }),
    })) as never);
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));
    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    await within(dialog).findByRole('combobox', { name: 'Bot 可访问资源' });
    await user.click(within(dialog).getByRole('checkbox', { name: '读取' }));
    for (const name of ['写入', '终端', '界面操作']) {
      expect(within(dialog).getByRole('checkbox', { name })).toBeDisabled();
    }
    await user.click(within(dialog).getByRole('button', { name: '保存授权' }));

    await waitFor(() => expect(put).toHaveBeenCalledOnce());
    expect(put.mock.calls[0]?.[0]).toBe('/api/bots/{id}/resource-grants/{host_id}/{workspace_id}');
    expect(put.mock.calls[0]?.[1]).toMatchObject({
      params: { path: { id: botA.id, host_id: 'h1234567', workspace_id: 'w1234567' } },
      body: { permissions: ['read'], expected_version: 0 },
    });
    expect(await within(dialog).findByText('授权已保存。')).toBeInTheDocument();
  });

  it('allows revoking a grant for a Host that is no longer selectable using its exact version', async () => {
    const staleGrant = {
      bot_id: botA.id, host_id: 'h8765432', workspace_id: 'w8765432', permissions: ['read', 'write'], version: 4,
      created_at: '2026-12-12T00:00:00Z', updated_at: '2026-12-12T00:01:00Z', revoked_at: null,
    };
    vi.spyOn(api, 'GET').mockImplementation(((path: string) => Promise.resolve({
      data: path === '/api/bots/{id}/resource-grants' ? { bot_id: botA.id, items: [staleGrant] } : undefined,
      response: new Response(null, { status: 200 }),
    })) as never);
    const remove = vi.spyOn(api, 'DELETE').mockImplementation((() => Promise.resolve({
      data: { ...staleGrant, permissions: [], version: 5, revoked_at: '2026-12-13T00:00:00Z' },
      response: new Response(null, { status: 200 }),
    })) as never);
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));
    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    await within(dialog).findByRole('option', { name: /Host h8765432 · Workspace w8765432/u });
    expect(within(dialog).getByRole('checkbox', { name: '读取' })).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: '撤销授权' }));

    await waitFor(() => expect(remove).toHaveBeenCalledOnce());
    expect(remove.mock.calls[0]?.[0]).toBe('/api/bots/{id}/resource-grants/{host_id}/{workspace_id}');
    expect(remove.mock.calls[0]?.[1]).toMatchObject({ params: {
      path: { id: botA.id, host_id: 'h8765432', workspace_id: 'w8765432' }, query: { expected_version: 4 },
    } });
    expect(await within(dialog).findByText('授权已撤销。')).toBeInTheDocument();
  });

  it('lists only verified text models and saves only the selected connection ID through the Morde provider', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    const modelPicker = await within(dialog).findByRole('combobox', { name: 'Bot 模型' });
    expect(within(dialog).getByRole('option', { name: 'DeepSeek · deepseek-chat · 不支持工具调用' })).toBeInTheDocument();
    expect(within(dialog).getByRole('option', { name: 'Qwen · qwen-plus' })).toBeInTheDocument();
    expect(within(dialog).queryByRole('option', { name: '未验证 · hidden-model' })).not.toBeInTheDocument();

    await user.selectOptions(modelPicker, 'p7654321');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));

    await waitFor(() => expect(vi.mocked(updateOpenMausBotModel).mock.calls[0]?.[0]).toEqual({ id: botA.id, modelID: 'p7654321' }));
    await waitFor(() => expect(vi.mocked(updateOpenMausBot).mock.calls[0]?.[0]).toEqual({ id: botA.id, name: botA.name, description: botA.description }));
  });

  it('omits unverified models from the selector', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));
    await within(screen.getByRole('dialog', { name: 'Bot 设置' })).findByRole('combobox', { name: 'Bot 模型' });

    expect(within(screen.getByRole('dialog', { name: 'Bot 设置' })).queryByRole('option', { name: /未验证/u })).not.toBeInTheDocument();
    expect(updateOpenMausBotModel).not.toHaveBeenCalled();
  });

  it('requires a verified text model before creation and keeps the form during a catalog retry', async () => {
    vi.mocked(portalApi.availableModels).mockResolvedValue({ ...availableModels, items: [] });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: '创建 Bot' }));
    const dialog = within(screen.getByRole('dialog', { name: '创建 Bot' }));
    await user.type(dialog.getByLabelText('名称'), '保留名称');
    expect(await dialog.findByRole('link', { name: '配置并验证文本模型' })).toHaveAttribute('href', '/connections');
    const create = dialog.getByRole('button', { name: '创建' });
    expect(create).toBeDisabled();
    expect(createOpenMausBot).not.toHaveBeenCalled();
    vi.mocked(portalApi.availableModels).mockResolvedValue(availableModels);
    await user.click(dialog.getByRole('button', { name: '重新检查' }));
    await waitFor(() => expect(create).toBeEnabled());
    expect(dialog.getByLabelText('名称')).toHaveValue('保留名称');
  });

  it('explains when no verified text model is available', async () => {
    vi.mocked(portalApi.availableModels).mockResolvedValue({ ...availableModels, items: [availableModels.items[2]!] });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    expect(await within(dialog).findByText(/当前没有已验证且支持文字的模型连接/u)).toBeInTheDocument();
    expect(within(dialog).getByRole('link', { name: '管理模型连接' })).toHaveAttribute('href', '/connections');
  });

  it('shows a model catalog error while still allowing profile settings to save', async () => {
    vi.mocked(portalApi.availableModels).mockRejectedValue(new Error('offline'));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));

    const dialog = screen.getByRole('dialog', { name: 'Bot 设置' });
    expect(await within(dialog).findByText(/模型列表暂时无法读取/u)).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: '重试读取模型列表' })).toBeEnabled();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    await waitFor(() => expect(vi.mocked(updateOpenMausBot).mock.calls[0]?.[0]).toEqual({ id: botA.id, name: botA.name, description: botA.description }));
    expect(updateOpenMausBotModel).not.toHaveBeenCalled();
  });

  it('keeps Bot creation retries on the same request identity after an unknown result', async () => {
    const internalDetail = 'synthetic database host and password';
    vi.mocked(createOpenMausBot)
      .mockRejectedValueOnce(new ApiError({ code: 'internal_error', status: 500, message: internalDetail }))
      .mockRejectedValueOnce(new ApiError({ code: 'internal_error', status: 500, message: internalDetail }));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: '创建 Bot' }));
    const dialog = screen.getByRole('dialog', { name: '创建 Bot' });
    const name = within(dialog).getByLabelText('名称');
    await user.type(name, '待建助手');
    await user.click(within(dialog).getByRole('button', { name: /^创建$/u }));

    const notice = await within(dialog).findByRole('alert');
    expect(notice).toHaveTextContent('创建结果尚未确认');
    expect(notice).not.toHaveTextContent(internalDetail);
    expect(name).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: /^创建$/u }));
    await waitFor(() => expect(createOpenMausBot).toHaveBeenCalledTimes(2));
    expect(vi.mocked(createOpenMausBot).mock.calls[1]?.[0]).toMatchObject({ name: '待建助手' });
    expect(vi.mocked(createOpenMausBot).mock.calls[1]?.[0].idempotencyKey)
      .toBe(vi.mocked(createOpenMausBot).mock.calls[0]?.[0].idempotencyKey);
    expect(screen.queryByText(internalDetail)).not.toBeInTheDocument();
  });

  it('uses a new Bot creation identity when the user changes input after a definite refusal', async () => {
    vi.mocked(createOpenMausBot)
      .mockRejectedValueOnce(new ApiError({ code: 'invalid_request', status: 422, message: 'synthetic validation detail' }))
      .mockRejectedValueOnce(new ApiError({ code: 'invalid_request', status: 422, message: 'synthetic validation detail' }));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: '创建 Bot' }));
    const dialog = screen.getByRole('dialog', { name: '创建 Bot' });
    const name = within(dialog).getByLabelText('名称');
    await user.type(name, '名称不合规');
    await user.click(within(dialog).getByRole('button', { name: /^创建$/u }));
    expect(await within(dialog).findByText(/创建 Bot 失败：请检查填写内容或权限后重试/u)).toBeInTheDocument();

    const firstKey = vi.mocked(createOpenMausBot).mock.calls[0]?.[0].idempotencyKey;
    await user.clear(name);
    await user.type(name, '修正后的名称');
    expect(screen.queryByText('synthetic validation detail')).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: /^创建$/u }));
    await waitFor(() => expect(createOpenMausBot).toHaveBeenCalledTimes(2));
    const secondCall = vi.mocked(createOpenMausBot).mock.calls[1]?.[0];
    expect(secondCall).toMatchObject({ name: '修正后的名称' });
    expect(secondCall?.idempotencyKey).not.toBe(firstKey);
  });

  it('does not expose model writes when the service advertises only a readable catalog', async () => {
    vi.mocked(portalApi.capabilities).mockRejectedValue(new Error('not available'));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    expect(screen.getByRole('combobox', { name: 'Bot 默认模型' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Bot 设置' }));
    expect(await screen.findByRole('combobox', { name: 'Bot 模型' })).toBeDisabled();
    expect(screen.getByText(/当前服务未开放模型切换/u)).toBeInTheDocument();
    expect(updateOpenMausBotModel).not.toHaveBeenCalled();
  });

  it('selects a verified text model through the current Bot configuration', async () => {
    vi.mocked(getOpenMausBotSettingsSummary).mockImplementation(async (id) => ({
      ...botSettingsSummary, bot_id: id, display_name: id === botA.id ? botA.name : botB.name,
    }));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: '选择 Bot' }));
    await user.click(screen.getByRole('button', { name: /测试助手/u }));
    await screen.findByRole('heading', { name: '测试分析' });

    const modelPicker = await screen.findByRole('combobox', { name: 'Bot 默认模型' });
    await waitFor(() => expect(modelPicker).toHaveValue('p1234567'));
    expect(within(modelPicker).queryByRole('option', { name: /未验证/u })).not.toBeInTheDocument();
    expect(within(modelPicker).getByRole('option', { name: 'Qwen · qwen-plus' })).toBeInTheDocument();

    await user.selectOptions(modelPicker, 'p7654321');
    await waitFor(() => expect(vi.mocked(updateOpenMausBotModel).mock.calls[0]?.[0]).toEqual({ id: botB.id, modelID: 'p7654321' }));
    expect(updateOpenMausBotModel).toHaveBeenCalledTimes(1);
  });

  function nativeVoiceBridge() {
    window.history.replaceState({}, '', '/assistant');
    let receive: ((event: unknown) => void) | undefined;
    const bridge = {
      voiceRecognitionAvailable: vi.fn(async () => true),
      startVoiceRecognition: vi.fn(async () => ({ sessionID: 'native-session' })),
      stopVoiceRecognition: vi.fn(async () => ({ stopped: true })),
      cancelVoiceRecognition: vi.fn(async () => ({ stopped: true })),
      onVoiceRecognitionEvent: vi.fn((listener: (event: unknown) => void) => {
        receive = listener;
        return () => { receive = undefined; };
      }),
    };
    vi.stubGlobal('morde', bridge);
    return { bridge, emit: (event: string, text = '') => receive?.({ sessionID: 'native-session', event, text, final: true }) };
  }

  it('uses explicit native voice input to add speech to the current draft without sending automatically', async () => {
    const { bridge, emit } = nativeVoiceBridge();
    const user = userEvent.setup();
    renderAssistant();
    const composer = await screen.findByLabelText('消息内容');
    await user.type(composer, '先写下的内容');
    await user.click(screen.getByRole('button', { name: '开始语音输入' }));
    expect(bridge.startVoiceRecognition).toHaveBeenCalledExactlyOnceWith('zh-CN');
    act(() => {
      emit('listening');
      emit('transcript', '语音补充内容');
    });
    expect(composer).toHaveValue('先写下的内容');
    await user.click(screen.getByRole('button', { name: '停止语音输入' }));
    expect(bridge.stopVoiceRecognition).toHaveBeenCalledExactlyOnceWith('native-session');
    act(() => emit('stopped'));
    await waitFor(() => expect(composer).toHaveValue('先写下的内容 语音补充内容'));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole('button', { name: '发送' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, conversationID: conversationA.id, text: '先写下的内容 语音补充内容',
    })));
  });

  it('cancels native input on conversation switch and ignores delayed speech in both drafts', async () => {
    const { bridge, emit } = nativeVoiceBridge();
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotConversations).mockResolvedValue({ items: [conversationA, { ...conversationB, bot_id: botA.id }] });
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), '原稿');
    await user.click(screen.getByRole('button', { name: '开始语音输入' }));
    act(() => {
      emit('listening');
      emit('transcript', '尚未接收的片段');
    });
    await user.click(screen.getByRole('button', { name: /测试分析/u }));
    await screen.findByRole('heading', { name: '测试分析' });
    expect(bridge.cancelVoiceRecognition).toHaveBeenCalledExactlyOnceWith('native-session');
    expect(bridge.stopVoiceRecognition).not.toHaveBeenCalled();
    act(() => {
      emit('transcript', '迟到片段');
      emit('stopped');
    });
    expect(screen.getByLabelText('消息内容')).toHaveValue('');
    await user.click(screen.getByRole('button', { name: /需求评审/u }));
    await screen.findByRole('heading', { name: '需求评审' });
    expect(screen.getByLabelText('消息内容')).toHaveValue('原稿');
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('uses Morde Bot/session APIs and sends with durable message and idempotency identities', async () => {
    const user = userEvent.setup();
    renderAssistant();

    expect(await screen.findByRole('heading', { name: '需求评审' })).toBeInTheDocument();
    expect(screen.queryByTitle('多 Bot 工作台')).not.toBeInTheDocument();
    expect(listOpenMausBotConversations).toHaveBeenCalledWith(botA.id);
    await user.type(screen.getByLabelText('消息内容'), '检查这个需求');
    await user.click(screen.getByRole('button', { name: '发送' }));

    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    const request = vi.mocked(sendOpenMausBotMessage).mock.calls[0]?.[0];
    expect(request).toMatchObject({ botID: botA.id, conversationID: conversationA.id, text: '检查这个需求' });
    expect(request?.clientMessageID).toMatch(/^[A-Za-z0-9_-]{8,128}$/u);
    expect(request?.idempotencyKey).toMatch(/^[A-Za-z0-9._~-]{8,128}$/u);
    expect(await screen.findByText('已提交')).toBeInTheDocument();
    expect(listOpenMausBotMessages).toHaveBeenCalledWith({ botID: botA.id, conversationID: conversationA.id, limit: 100, before: undefined });
  });

  it('preserves a conflicting local draft when an older message has the same ID', async () => {
    const scope = openMausBotOutboxScope('u1234567');
    const pending = {
      botID: botA.id, conversationID: conversationA.id, clientMessageID: 'collision-id-0001',
      idempotencyKey: 'collision-key-0001', text: '本地未发出的不同正文', state: 'unknown' as const, createdAt: Date.now(),
    };
    await openMausBotMessageOutbox.update(scope, () => [pending]);
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'msg_remote_01', role: 'user', kind: 'text', text: '已提交的原消息',
        delivery_state: 'accepted', client_message_id: pending.clientMessageID }],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    renderAssistant();
    expect(await screen.findByText('已提交的原消息')).toBeInTheDocument();
    expect(await screen.findByText(/消息编号相同但内容不同/u)).toBeInTheDocument();
    expect(screen.getByText(pending.text)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '用原消息重试' })).not.toBeInTheDocument();
    expect(await openMausBotMessageOutbox.read(scope)).toEqual([pending]);
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('does not attribute another message receipt to the current send', async () => {
    vi.mocked(sendOpenMausBotMessage).mockResolvedValueOnce({ client_message_id: 'unrelated_0001', state: 'accepted', queued: false });
    const user = userEvent.setup();
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), '验证回执归属');
    await user.click(screen.getByRole('button', { name: '发送' }));
    expect(await screen.findByText('结果待核对')).toBeInTheDocument();
    expect(screen.queryByText('已提交')).not.toBeInTheDocument();
    expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1);
  });

  it('does not let a late failure overwrite a receipt accepted in another window', async () => {
    const scope = openMausBotOutboxScope('u1234567');
    const user = userEvent.setup();
    let fail!: () => void;
    vi.mocked(sendOpenMausBotMessage).mockImplementationOnce(() => new Promise((_, reject) => {
      fail = () => reject(new TypeError('connection lost'));
    }));
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), '另一窗口已经确认');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(fail).toBeTypeOf('function'));
    await openMausBotMessageOutbox.update(scope, items => items.map(item => ({ ...item, state: 'accepted' })));
    await act(async () => fail());
    expect(await screen.findByText('已提交')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '用原消息重试' })).not.toBeInTheDocument();
  });

  it('keeps sending paused and preserves the draft when the local message queue cannot be read', async () => {
    const scope = openMausBotOutboxScope('u1234567');
    const pendingEntry = {
      botID: botA.id, conversationID: conversationA.id, clientMessageID: 'uncertain-message-0001',
      idempotencyKey: 'uncertain-request-0001', text: '断线前结果未知的消息', state: 'unknown' as const, createdAt: Date.now(),
    };
    await openMausBotMessageOutbox.update(scope, (items) => [...items, pendingEntry]);
    vi.spyOn(openMausBotMessageOutbox, 'read').mockRejectedValueOnce(new Error('IndexedDB unavailable'));
    const user = userEvent.setup();
    renderAssistant();

    expect(await screen.findByRole('heading', { name: '需求评审' })).toBeInTheDocument();
    expect(await screen.findByText(/无法读取本地发送队列/u)).toBeInTheDocument();
    expect(screen.queryByText(pendingEntry.text)).not.toBeInTheDocument();
    const composer = screen.getByLabelText('消息内容');
    await user.type(composer, '先留在输入框的草稿');
    const send = screen.getByRole('button', { name: '发送' });
    expect(send).toBeDisabled();
    await user.click(send);
    await user.keyboard('{Enter}');
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    expect(composer).toHaveValue('先留在输入框的草稿');

    await user.click(screen.getByRole('button', { name: '重新读取' }));
    expect(await screen.findByText(pendingEntry.text)).toBeInTheDocument();
    expect(composer).toHaveValue('先留在输入框的草稿');
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    expect(await openMausBotMessageOutbox.read(scope)).toEqual([pendingEntry]);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('does not resend an uncertain message when its local sending state cannot be saved', async () => {
    const scope = openMausBotOutboxScope('u1234567');
    const pendingEntry = {
      botID: botA.id, conversationID: conversationA.id, clientMessageID: 'uncertain-message-0002',
      idempotencyKey: 'uncertain-request-0002', text: '需要沿用编号的原消息', state: 'unknown' as const, createdAt: Date.now(),
    };
    await openMausBotMessageOutbox.update(scope, (items) => [...items, pendingEntry]);
    vi.spyOn(openMausBotMessageOutbox, 'update').mockRejectedValueOnce(new Error('IndexedDB unavailable'));
    const user = userEvent.setup();
    renderAssistant();

    expect(await screen.findByText(pendingEntry.text)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '用原消息重试' }));
    expect(await screen.findByText(/本地发送状态无法更新/u)).toBeInTheDocument();
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    expect(await openMausBotMessageOutbox.read(scope)).toEqual([pendingEntry]);

    await user.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
    await user.click(screen.getByRole('button', { name: '用原消息重试' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({
      clientMessageID: pendingEntry.clientMessageID, idempotencyKey: pendingEntry.idempotencyKey, text: pendingEntry.text,
    }));
  });

  it('recovers stale local sending as a manual same-identity check without auto resending', async () => {
    const user = userEvent.setup();
    const scope = openMausBotOutboxScope('u1234567');
    const entry = {
      botID: botA.id, conversationID: conversationA.id, clientMessageID: 'persisted-message-0001',
      idempotencyKey: 'persisted-request-0001', text: '断线前保存的消息', state: 'sending' as const,
      createdAt: Date.now() - 3 * 60 * 1000,
    };
    await openMausBotMessageOutbox.update(scope, (items) => [...items, entry]);
    const recovered = await openMausBotMessageOutbox.read(scope);
    expect(recovered[0]).toMatchObject({
      clientMessageID: entry.clientMessageID, idempotencyKey: entry.idempotencyKey, state: 'unknown',
    });

    renderAssistant();
    expect(await screen.findByText('结果待核对')).toBeInTheDocument();
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: '用原消息重试' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, conversationID: conversationA.id, clientMessageID: entry.clientMessageID,
      idempotencyKey: entry.idempotencyKey, text: entry.text,
    }));
  });

  it('shows an explicit notice when a transcript message exceeds the display limit', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'message_long_0001', role: 'bot', kind: 'text', text_truncated: true }],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    renderAssistant();

    expect(await screen.findByText('正文超过当前显示上限，已省略。')).toBeInTheDocument();
    expect(screen.queryByText('这条消息暂时没有可显示的文字内容。')).not.toBeInTheDocument();
  });

  it('omits message time when the transcript timestamp is missing or invalid', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [
        { id: 'message_missing_time_0001', role: 'bot', kind: 'text', text: '缺少时间戳的消息' },
        { id: 'message_invalid_time_0001', role: 'user', kind: 'text', text: '无效时间戳的消息', at: 'not-a-timestamp' },
      ],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    const view = renderAssistant();

    expect(await screen.findByText('缺少时间戳的消息')).toBeInTheDocument();
    expect(screen.getByText('无效时间戳的消息')).toBeInTheDocument();
    expect(view.container.querySelectorAll('.omb-message-time')).toHaveLength(0);
  });

  it('switches Bots and keeps each Bot conversation list scoped to its own ID', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    const picker = screen.getByRole('button', { name: '选择 Bot' });
    expect(picker).toHaveTextContent('需求助手');
    await user.click(picker);
    expect(picker).toHaveAttribute('aria-expanded', 'true');
    await user.click(screen.getByRole('button', { name: /测试助手/u }));

    expect(await screen.findByRole('heading', { name: '测试分析' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '选择 Bot' })).toHaveTextContent('测试助手');
    expect(screen.getByRole('button', { name: '选择 Bot' })).toHaveAttribute('aria-expanded', 'false');
    expect(listOpenMausBotConversations).toHaveBeenCalledWith(botB.id);
    expect(listOpenMausBotMessages).toHaveBeenCalledWith({ botID: botB.id, conversationID: conversationB.id, limit: 100, before: undefined });
  });

  it('opens the linked Bot conversation from a task deep link instead of the saved chat', async () => {
    const user = userEvent.setup();
    renderAssistant(`/assistant?bot=${botB.id}&conversation=${conversationB.id}`);

    expect(await screen.findByRole('heading', { name: '测试分析' })).toBeInTheDocument();
    expect(listOpenMausBotMessages).toHaveBeenCalledWith({ botID: botB.id, conversationID: conversationB.id, limit: 100, before: undefined });
    await user.click(screen.getByRole('button', { name: '选择 Bot' }));
    await user.click(screen.getByRole('button', { name: /需求助手/u }));
    expect(await screen.findByRole('heading', { name: '需求评审' })).toBeInTheDocument();
  });

  it('opens and rechecks the exact pending request in a dialog from a notification deep link', async () => {
    const user = userEvent.setup();
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);

    const requestDialog = await screen.findByRole('dialog', { name: '待处理事项' });
    expect(await screen.findByRole('button', { name: '允许' })).toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByRole('region', { name: 'Bot 请求' })).not.toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByText('需要你的确认')).not.toBeInTheDocument();
    expect(getOpenMausBotConversationRequest).toHaveBeenCalledWith({ botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001' });
    await user.click(within(requestDialog).getAllByRole('button', { name: '返回对话' })[0]!);
    expect(screen.queryByRole('dialog', { name: '待处理事项' })).not.toBeInTheDocument();
  });

  it('keeps task activity out of the transcript while showing it in the separate task sidebar', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1120 });
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [
        { id: 'activity_0001', role: 'bot', kind: 'activity', text: '正在等待授权后继续' },
        { id: 'reply_0001', role: 'bot', kind: 'text', text: '正常答复包含 [digest]' },
        { id: 'digest_0001', role: 'bot', kind: 'digest', text: '正常答复包含 [digest]' },
        { id: 'plan_0001', role: 'bot', kind: 'routine.run', text: '仅计划执行记录' },
        { id: 'goal_0001', role: 'bot', kind: 'goal.run', text: '仅目标执行记录' },
        { id: 'compact_0001', role: 'bot', kind: 'compaction', text: '仅压缩记录' },
      ],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });

    const transcript = screen.getByRole('log');
    expect(await within(transcript).findAllByText('正常答复包含 [digest]')).toHaveLength(1);
    expect(within(transcript).queryByText(/仅计划执行记录|仅目标执行记录|仅压缩记录/u)).toBeNull();
    expect(within(transcript).queryByText('正在等待授权后继续')).not.toBeInTheDocument();
    expect(within(transcript).queryByText('Bot 执行状态已更新。')).not.toBeInTheDocument();
    expect(screen.getByRole('complementary', { name: '任务动态工作区' })).toBeInTheDocument();
    expect(await screen.findByLabelText('Bot 任务列表')).toBeInTheDocument();
    await waitFor(() => expect(listOpenMausBotTasks).toHaveBeenCalledWith({ botID: undefined, cursor: null, limit: 50 }));
    expect(listOpenMausBotDelegatedTasks).not.toHaveBeenCalled();
  });

  it('keeps the conversation, session list, and task list in independent panes', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1440 });
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });

    expect(screen.getByRole('complementary', { name: '会话' })).toBeInTheDocument();
    expect(screen.getByRole('complementary', { name: '任务动态工作区' })).toBeInTheDocument();
    expect(screen.getByRole('main')).toBeInTheDocument();
    expect(await screen.findByLabelText('Bot 任务列表')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '隐藏任务侧栏' })).toHaveAttribute('aria-expanded', 'true');
    expect(listOpenMausBotDelegatedTasks).not.toHaveBeenCalled();
  });

  it('shows the account-wide task feed in running-first order without inserting it into chat', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1120 });
    vi.mocked(listOpenMausBotTasks).mockResolvedValue({
      items: [
        { id: 'ended_feed', source: 'routine_run', bot_id: botA.id, bot_name: botA.name, title: '已结束任务',
          status: 'ended', status_detail: 'failed', updated_at: '2026-12-13T00:00:00Z', why: '合成失败记录' },
        { id: 'running_feed', source: 'handoff', bot_id: botB.id, bot_name: botB.name, title: '运行中的任务',
          status: 'running', status_detail: 'waiting', updated_at: '2026-12-13T01:00:00Z', waiting_on: { kind: 'person' }, why: '等待处理' },
      ],
      next_cursor: null, has_more: false, as_of: '2026-12-13T01:01:00Z', history_window_days: 30, truncated: false,
    } satisfies OpenMausBotTaskPage);
    renderAssistant();

    const panel = await screen.findByRole('complementary', { name: '任务动态工作区' });
    await within(panel).findByText('运行中的任务');
    expect(within(panel).getByRole('heading', { name: '运行中' })).toBeInTheDocument();
    expect(within(panel).getByRole('heading', { name: '已结束' })).toBeInTheDocument();
    const rows = within(panel).getAllByRole('button').filter((button) => button.closest('li'));
    expect(rows.map((button) => button.textContent)).toEqual([
      expect.stringContaining('运行中的任务'),
      expect.stringContaining('已结束任务'),
    ]);
    expect(within(panel).getByRole('link', { name: '打开完整任务列表' })).toHaveAttribute('href', '/bot-tasks');
    expect(within(screen.getByRole('log')).queryByText('运行中的任务')).not.toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByText('合成失败记录')).not.toBeInTheDocument();
  });

  it('opens the task sidebar as a drawer at compact desktop widths', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 900 });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });

    expect(screen.queryByRole('complementary', { name: '任务动态工作区' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '显示任务侧栏' }));
    const panel = await screen.findByRole('complementary', { name: '任务动态工作区' });
    expect(screen.getByRole('button', { name: '隐藏任务侧栏' })).toHaveAttribute('aria-expanded', 'true');
    await user.click(within(panel).getByRole('button', { name: '关闭任务侧栏' }));
    expect(screen.queryByRole('complementary', { name: '任务动态工作区' })).not.toBeInTheDocument();
  });

  it('opens and closes the conversation sidebar at narrow widths', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 700 });
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });

    const workbench = screen.getByRole('region', { name: 'Morde 对话' }).querySelector('.omb-workbench');
    const sidebarToggle = workbench?.querySelector<HTMLButtonElement>('.omb-sidebar-toggle');
    expect(sidebarToggle).not.toBeNull();
    fireEvent.click(sidebarToggle!);
    expect(workbench).toHaveClass('is-sidebar-open');
    fireEvent.click(workbench?.querySelector('.omb-conversation-item') as HTMLButtonElement);
    expect(workbench).not.toHaveClass('is-sidebar-open');
  });

  it('searches only the conversation list by title', async () => {
    vi.mocked(listOpenMausBotConversations).mockResolvedValue({ items: [conversationA, { ...conversationA, id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', title: '项目回顾' }] });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });

    await user.type(screen.getByLabelText('搜索对话名称'), '项目');
    expect(screen.getByRole('button', { name: /项目回顾/u })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /需求评审/u })).not.toBeInTheDocument();
  });

  it('creates a Bot with an idempotency key while keeping task activity off the conversation page', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: '需求评审' });
    await user.click(screen.getByRole('button', { name: '创建 Bot' }));
    await user.type(screen.getByLabelText('名称'), '新助手');
    await user.click(screen.getByRole('button', { name: /^创建$/u }));

    await waitFor(() => expect(createOpenMausBot).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createOpenMausBot).mock.calls[0]?.[0]).toMatchObject({ name: '新助手' });
    expect(vi.mocked(createOpenMausBot).mock.calls[0]?.[0].idempotencyKey).toMatch(/^[A-Za-z0-9._~-]{8,128}$/u);
    expect(screen.getByRole('complementary', { name: '任务动态工作区' })).toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByText(/正在协作|运行中的任务|任务结果/u)).not.toBeInTheDocument();
    expect(listOpenMausBotDelegatedTasks).not.toHaveBeenCalled();
  });

  it('reads the public delegated-task contract and strips non-allowlisted receipt fields', async () => {
    const responseBody = {
      ...delegatedTaskPage,
      items: [{ ...delegatedTaskPage.items[0]!, evidence: [{
        message_id: 'message_receipt_1', tool_name: 'write_file', ok: true, turn_id: 'turn_1',
        input: 'private input', output: 'private output', credential: 'private value',
      }] }],
    };
    const fetchStub = vi.fn().mockResolvedValue(new Response(JSON.stringify(responseBody), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    }));
    vi.stubGlobal('fetch', fetchStub);
    const actualAPI = await vi.importActual<typeof import('../app/openmausbot-api')>('../app/openmausbot-api');
    const page = await actualAPI.listOpenMausBotDelegatedTasks({ botID: botA.id, conversationID: conversationA.id });

    expect(fetchStub.mock.calls[0]?.[0]).toBe(`/api/bots/${botA.id}/conversations/${conversationA.id}/delegated-tasks`);
    expect(page.items[0]?.evidence).toEqual([{ message_id: 'message_receipt_1', tool_name: 'write_file', ok: true, turn_id: 'turn_1' }]);

    fetchStub.mockResolvedValueOnce(new Response(JSON.stringify({
      ...responseBody, items: [{ ...responseBody.items[0], can_stop: true }],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(actualAPI.listOpenMausBotDelegatedTasks({ botID: botA.id, conversationID: conversationA.id }))
      .rejects.toThrow('服务器返回的协作任务状态无法读取');
  });

  it('creates a conversation under the selected Bot and exposes truthful delivery states', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotConversations).mockResolvedValue({ items: [] });
    renderAssistant();
    await screen.findByText('还没有会话。');
    await user.click(screen.getAllByRole('button', { name: '新建会话' })[0]!);

    await waitFor(() => expect(createOpenMausBotConversation).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createOpenMausBotConversation).mock.calls[0]?.[0]).toMatchObject({ botID: botA.id, title: '新会话' });
    expect(vi.mocked(createOpenMausBotConversation).mock.calls[0]?.[0].idempotencyKey).toMatch(/^[A-Za-z0-9._~-]{8,128}$/u);
  });

  it('keeps unknown and read-only request cards in the request dialog without adding them to the transcript', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [requestCardMessage], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    vi.mocked(getOpenMausBotConversationRequest).mockResolvedValue({
      ...permissionRequest, kind: 'unknown', state: 'read_only', read_only_reason: 'unsupported request fields',
    });
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);

    expect(await screen.findByRole('dialog', { name: '待处理事项' })).toBeInTheDocument();
    expect(await screen.findByText(/此类请求暂不支持通过 Morde 处理/u)).toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByRole('region', { name: 'Bot 请求' })).not.toBeInTheDocument();
    expect(within(screen.getByRole('log')).queryByText('需要你的确认')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '允许' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '拒绝' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '提交答复' })).not.toBeInTheDocument();
    expect(getOpenMausBotConversationRequest).toHaveBeenCalledWith({ botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001' });
  });

  it('does not double submit an approval while pending and does not report an unknown result as complete', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [requestCardMessage], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    let finishResponse: ((value: { request_id: string; state: 'unknown' }) => void) | undefined;
    vi.mocked(respondOpenMausBotConversationRequest).mockReturnValue(new Promise((resolve) => { finishResponse = resolve; }));
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);

    const allow = await screen.findByRole('button', { name: '允许' });
    await user.click(allow);
    await waitFor(() => expect(respondOpenMausBotConversationRequest).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('button', { name: '允许' })).not.toBeInTheDocument();
    expect(respondOpenMausBotConversationRequest).toHaveBeenCalledTimes(1);
    finishResponse?.({ request_id: 'req_0001', state: 'unknown' });

    expect(await screen.findByText(/操作结果待核对/u)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '重新核对状态' })).toBeInTheDocument();
    expect(screen.queryByText(/审批已完成|任务已完成/u)).not.toBeInTheDocument();
    expect(vi.mocked(respondOpenMausBotConversationRequest).mock.calls[0]?.[0]).toEqual({
      botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001', revision: permissionRequest.revision, behavior: 'allow',
    });
    await waitFor(() => expect(listOpenMausBotMessages).toHaveBeenCalledTimes(2));
  });

  it('hides raw approval API errors and keeps an uncertain operation locked for rechecking', async () => {
    const secret = 'internal upstream address and token';
    const identity = {
      scope: openMausBotOutboxScope('u1234567'), botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001',
    };
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [requestCardMessage], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    vi.mocked(respondOpenMausBotConversationRequest).mockRejectedValueOnce(
      new ApiError({ code: 'upstream_error', status: 503, message: secret }),
    );
    const user = userEvent.setup();
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);

    await user.click(await screen.findByRole('button', { name: '允许' }));
    expect(await screen.findByText('操作结果暂不确定，正在重新读取会话。')).toBeInTheDocument();
    expect(screen.queryByText(secret)).not.toBeInTheDocument();
    expect(screen.queryByText(/此请求已有提交记录，暂不重复提交/u)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '允许' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '重新核对状态' })).toBeInTheDocument();
    await waitFor(async () => expect(await openMausBotRequestActionLedger.read(identity)).toMatchObject({ state: 'unknown' }));
    expect(respondOpenMausBotConversationRequest).toHaveBeenCalledTimes(1);
  });

  it('offers a safe recovery action when the local approval ledger cannot be read', async () => {
    vi.spyOn(openMausBotRequestActionLedger, 'read').mockRejectedValueOnce(new Error('synthetic local storage detail'));
    const user = userEvent.setup();
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);
    const dialog = await screen.findByRole('dialog', { name: '待处理事项' });
    expect(await within(dialog).findByText('无法读取本地操作记录，处理按钮已停用。可重新读取记录后再处理。')).toBeInTheDocument();
    expect(within(dialog).queryByText('synthetic local storage detail')).not.toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: '允许' })).not.toBeInTheDocument();

    await user.click(within(dialog).getByRole('button', { name: '重试读取本地记录' }));
    expect(await within(dialog).findByRole('button', { name: '允许' })).toBeInTheDocument();
  });

  it('keeps an unknown approval locked across route unmount and clears it only after a settled server read', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [requestCardMessage], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    vi.mocked(respondOpenMausBotConversationRequest).mockResolvedValue({ request_id: 'req_0001', state: 'unknown' });
    const route = `/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`;
    const identity = {
      scope: openMausBotOutboxScope('u1234567'), botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001',
    };
    const firstRender = renderAssistant(route);

    await user.click(await screen.findByRole('button', { name: '允许' }));
    expect(await screen.findByText(/操作结果待核对/u)).toBeInTheDocument();
    expect(await openMausBotRequestActionLedger.read(identity)).toMatchObject({ state: 'unknown' });

    firstRender.unmount();
    renderAssistant(route);
    expect(await screen.findByText(/此请求已有提交记录，暂不重复提交/u)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '允许' })).not.toBeInTheDocument();

    const recheck = screen.getByRole('button', { name: '重新核对状态' });
    await user.click(recheck);
    await waitFor(() => expect(screen.getByText(/重新读取后请求仍待处理/u)).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: '允许' })).not.toBeInTheDocument();
    expect(respondOpenMausBotConversationRequest).toHaveBeenCalledTimes(1);

    vi.mocked(getOpenMausBotConversationRequest).mockResolvedValue({
      ...permissionRequest, kind: 'unknown', state: 'read_only', read_only_reason: 'synthetic upstream reason',
    });
    await user.click(recheck);
    expect(await screen.findByText(/无法确认操作结果。已保留提交记录/u)).toBeInTheDocument();
    expect(screen.queryByText(/synthetic upstream reason/u)).toBeNull();
    expect(await openMausBotRequestActionLedger.read(identity)).toMatchObject({ state: 'unknown' });
    expect(screen.queryByRole('button', { name: '允许' })).toBeNull();

    vi.mocked(getOpenMausBotConversationRequest).mockResolvedValue({
      ...permissionRequest, state: 'settled', answered: 'allowed', answered_text: '',
    });
    await user.click(screen.getByRole('button', { name: '重新核对状态' }));
    expect(await screen.findByText('此请求已结束：已允许')).toBeInTheDocument();
    await waitFor(async () => expect(await openMausBotRequestActionLedger.read(identity)).toBeNull());
  });

  it('answers a supported question and reconciles an already-settled response without claiming task completion', async () => {
    const user = userEvent.setup();
    const questionMessage = { ...requestCardMessage, card: { ...requestCardMessage.card, requestType: 'question', options: [] } };
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [questionMessage], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    vi.mocked(getOpenMausBotConversationRequest)
      .mockResolvedValueOnce({ ...permissionRequest, kind: 'question', options: [] })
      .mockResolvedValueOnce({ ...permissionRequest, kind: 'question', options: [] })
      .mockResolvedValue({ ...permissionRequest, kind: 'question', state: 'settled', answered: 'answered', answered_text: '好的' });
    vi.mocked(respondOpenMausBotConversationRequest).mockResolvedValue({ request_id: 'req_0001', state: 'already_settled' });
    renderAssistant(`/assistant?bot=${botA.id}&conversation=${conversationA.id}&request=req_0001`);

    await screen.findByText('是否允许运行此命令？');
    await user.type(await screen.findByLabelText('回复 Bot'), '按计划继续');
    await user.click(screen.getByRole('button', { name: '提交答复' }));

    await waitFor(() => expect(respondOpenMausBotConversationRequest).toHaveBeenCalledTimes(1));
    expect(vi.mocked(respondOpenMausBotConversationRequest).mock.calls[0]?.[0]).toEqual({
      botID: botA.id, conversationID: conversationA.id, requestID: 'req_0001', revision: permissionRequest.revision, behavior: 'answer', message: '按计划继续',
    });
    expect(await screen.findByText('此请求已结束：已答复 · 好的')).toBeInTheDocument();
    expect(await screen.findByText('已从服务端核对请求结束状态。')).toBeInTheDocument();
    expect(screen.queryByText(/任务已完成/u)).not.toBeInTheDocument();
  });

  it('stops only by the persisted client message ID and reports that stop is still being confirmed', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'msg_user_0001', role: 'user', kind: 'text', text: '长任务', client_message_id: 'stable-client-msg-01', delivery_state: 'accepted' }],
      deliveries: [], has_more: false, active_leaf_id: 'msg_user_0001', active_client_message_id: 'stable-client-msg-01',
    });
    renderAssistant();

    await user.click(await screen.findByRole('button', { name: '停止此任务' }));
    expect(vi.mocked(stopOpenMausBotMessage).mock.calls[0]?.[0]).toEqual({
      botID: botA.id, conversationID: conversationA.id, clientMessageID: 'stable-client-msg-01',
    });
    expect(await screen.findByText('已请求停止，正在等待上游状态确认。')).toBeInTheDocument();
    expect(screen.queryByText(/任务已停止|任务已完成/u)).not.toBeInTheDocument();
    await waitFor(() => expect(listOpenMausBotMessages).toHaveBeenCalledTimes(2));
  });

  it('keeps the stop action on an active request after Bot progress becomes the active leaf', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [
        { id: 'msg_user_0001', role: 'user', kind: 'text', text: '已完成的旧任务', client_message_id: 'stable-client-msg-01', delivery_state: 'accepted' },
        { id: 'msg_bot_0002', role: 'bot', kind: 'text', text: '任务已完成。' },
      ],
      deliveries: [], has_more: false, active_leaf_id: 'msg_bot_0002', active_client_message_id: 'stable-client-msg-01',
    });
    renderAssistant();

    expect(await screen.findByText('任务已完成。')).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: '停止此任务' })).toBeInTheDocument();
  });

  it('shows the active stop action in the header when the request message is outside the current page', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'msg_bot_0002', role: 'bot', kind: 'activity', text: 'Still working.' }],
      deliveries: [], has_more: true, active_leaf_id: 'msg_bot_0002', active_client_message_id: 'stable-client-msg-01',
    });
    renderAssistant();

    expect(await screen.findByRole('button', { name: '停止此任务' })).toBeInTheDocument();
  });

  it('does not show stop on a settled historical user message', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [
        { id: 'msg_user_0001', role: 'user', kind: 'text', text: '已完成的旧任务', client_message_id: 'stable-client-msg-01', delivery_state: 'accepted' },
        { id: 'msg_bot_0002', role: 'bot', kind: 'text', text: '任务已完成。' },
      ],
      deliveries: [], has_more: false, active_leaf_id: 'msg_bot_0002', active_client_message_id: null,
    });
    renderAssistant();

    expect(await screen.findByText('任务已完成。')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '停止此任务' })).not.toBeInTheDocument();
    expect(stopOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('preserves the reading position while loading older messages and hides pagination after the final page', async () => {
    let scrollHeight = 640;
    vi.mocked(listOpenMausBotMessages)
      .mockResolvedValueOnce({
        items: [
          { id: 'msg_recent_oldest', role: 'user', kind: 'text', text: '当前页最早', at: '2026-12-13T00:00:00Z' },
          { id: 'msg_recent_latest', role: 'bot', kind: 'text', text: '当前页最新', at: '2026-12-13T01:00:00Z' },
        ], deliveries: [], has_more: true, active_leaf_id: null, active_client_message_id: null,
      })
      .mockImplementationOnce(async () => {
        scrollHeight = 1020;
        return {
          items: [
            { id: 'msg_older_oldest', role: 'user', kind: 'text', text: '更早的消息一', at: '2026-12-12T22:00:00Z' },
            { id: 'msg_older_latest', role: 'bot', kind: 'text', text: '更早的消息二', at: '2026-12-12T23:00:00Z' },
          ], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
        };
      });
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByText('当前页最早');
    const log = screen.getByRole('log');
    Object.defineProperty(log, 'scrollHeight', { configurable: true, get: () => scrollHeight });
    Object.defineProperty(log, 'clientHeight', { configurable: true, value: 400 });
    log.scrollTop = 100;
    fireEvent.scroll(log);

    await user.click(within(log).getByRole('button', { name: '查看更早的消息' }));
    await screen.findByText('更早的消息一');
    await waitFor(() => expect(log.scrollTop).toBe(480));
    expect(within(log).queryByRole('button', { name: '查看更早的消息' })).not.toBeInTheDocument();
    expect(listOpenMausBotMessages).toHaveBeenCalledTimes(2);
    expect(vi.mocked(listOpenMausBotMessages).mock.calls[1]?.[0]).toMatchObject({ before: 'msg_recent_oldest' });
  });

  it('keeps the loaded transcript and retry button after an older-page request fails', async () => {
    vi.mocked(listOpenMausBotMessages)
      .mockResolvedValueOnce({
        items: [{ id: 'msg_recent', role: 'bot', kind: 'text', text: '已读取的消息', at: '2026-12-13T00:00:00Z' }],
      deliveries: [], has_more: true, active_leaf_id: null, active_client_message_id: null,
      })
      .mockRejectedValueOnce(new Error('synthetic history failure'));
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByText('已读取的消息');
    const log = screen.getByRole('log');

    await user.click(within(log).getByRole('button', { name: '查看更早的消息' }));
    expect(await within(log).findByRole('alert')).toBeInTheDocument();
    expect(within(log).getByText('暂时无法读取更早的消息；已载入的对话保持不变，点击“查看更早的消息”可重试。')).toBeInTheDocument();
    expect(within(log).queryByText('synthetic history failure')).not.toBeInTheDocument();
    expect(within(log).getByText('已读取的消息')).toBeInTheDocument();
    expect(within(log).getByRole('button', { name: '查看更早的消息' })).toBeEnabled();
    expect(within(log).queryByText('消息暂时无法读取，原有记录仍保留在服务器。')).not.toBeInTheDocument();

    await user.click(within(log).getByRole('button', { name: '查看更早的消息' }));
    await waitFor(() => expect(within(log).queryByRole('button', { name: '查看更早的消息' })).not.toBeInTheDocument());
    expect(listOpenMausBotMessages).toHaveBeenCalledTimes(3);
  });

  it('does not show stop when the server has no active leaf', async () => {
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'msg_user_0001', role: 'user', kind: 'text', text: '历史消息', client_message_id: 'stable-client-msg-01', delivery_state: 'accepted' }],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    renderAssistant();

    expect(await screen.findByText('历史消息')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '停止此任务' })).not.toBeInTheDocument();
    expect(stopOpenMausBotMessage).not.toHaveBeenCalled();
  });
});

describe('Authorized workspace files', () => {
  const file = { host_id: 'h1234567', workspace_id: 'w1234567', path: 'docs/notes.md', size_bytes: 9, revision: 5, sha256: 'b3cc0475bb78a5026098858e9889acf666d31062d513d303314eca31d36e72f2' };
  const tooBig = { ...file, path: 'docs/large.md', size_bytes: 40961 };
  const allow = () => {
    vi.mocked(portalApi.hosts).mockResolvedValue({ items: [resourceHost] });
    vi.mocked(api.GET).mockImplementation((() => Promise.resolve({
      data: { bot_id: botA.id, items: [{ bot_id: botA.id, host_id: file.host_id, workspace_id: file.workspace_id, permissions: ['read'], revoked_at: null }] },
      response: new Response(null, { status: 200 }),
    })) as never);
  };
  it('sends the selected reference without retaining the preview in the outbox', async () => {
    const user = userEvent.setup();
    allow();
    vi.spyOn(api, 'POST').mockImplementation(((_path: string, options: { body: { file?: unknown } }) => Promise.resolve({
      data: options.body.file ? { items: [file], revision: 5, preview: 'synthetic' } : { items: [file, tooBig], revision: 5 },
      response: new Response(null, { status: 200 }),
    })) as never);
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), 'check');
    await user.click(screen.getByRole('button', { name: '引用工作区文件' }));
    await user.click(await screen.findByRole('button', { name: /开发电脑 · 项目区/u }));
    expect(await screen.findByRole('button', { name: /large.md/u })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: /notes.md/u }));
    await screen.findByText('synthetic');
    await user.click(screen.getByRole('button', { name: '引用到草稿' }));
    await user.type(screen.getByLabelText('消息内容'), ' it');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(vi.mocked(sendOpenMausBotMessage).mock.calls[0]?.[0]).toMatchObject({ workspace_file: file, text: 'check it' });
    const items = await openMausBotMessageOutbox.read(openMausBotOutboxScope('u1234567'));
    expect(JSON.stringify(items)).not.toContain('synthetic');
    await user.click(await screen.findByRole('button', { name: /查看引用 · docs/u }));
    await screen.findByText('synthetic');
  });
  it('rejects a different preview even with identical size and reference', async () => {
    const user = userEvent.setup();
    allow();
    vi.spyOn(api, 'POST').mockImplementation(((_path: string, options: { body: { file?: unknown } }) => Promise.resolve({
      data: options.body.file ? { items: [file], revision: 5, preview: 'Synthetic' } : { items: [file], revision: 5 },
      response: new Response(null, { status: 200 }),
    })) as never);
    renderAssistant();
    await user.click(await screen.findByRole('button', { name: '引用工作区文件' }));
    await user.click(await screen.findByRole('button', { name: /开发电脑 · 项目区/u }));
    await user.click(await screen.findByRole('button', { name: /notes.md/u }));
    await screen.findByText(/未能确认完整文件/u);
    expect(screen.queryByText('Synthetic')).not.toBeInTheDocument();
    expect(screen.queryByText('引用到草稿')).not.toBeInTheDocument();
  });
  it('requires an explicit grant and keeps text after cancellation', async () => {
    const user = userEvent.setup();
    vi.mocked(portalApi.hosts).mockResolvedValue({ items: [resourceHost] });
    const post = vi.spyOn(api, 'POST');
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), 'draft');
    await user.click(screen.getByRole('button', { name: '引用工作区文件' }));
    await screen.findByText(/暂无可读的工作区/u);
    expect(post).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '关闭窗口' }));
    expect(screen.getByLabelText('消息内容')).toHaveValue('draft');
  });
  it('does not reuse a preview after the read grant is revoked', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'message-001', role: 'user', kind: 'text', text: 'read', workspace_file: file }],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    vi.spyOn(api, 'POST').mockRejectedValue(new ApiError({ message: 'private', code: 'forbidden', status: 403 }));
    renderAssistant();
    await user.click(await screen.findByRole('button', { name: /查看引用 · docs/u }));
    await screen.findByText(/无法访问此文件/u);
    expect(screen.queryByText('引用到草稿')).not.toBeInTheDocument();
  });
});

describe('Explicit collaborator consent', () => {
  function setup(enabled: boolean) {
    vi.mocked(listConversationPreferences).mockResolvedValue({ items: [
      { conversation_id: conversationA.id, mark: 'none', participant_bot_ids: [botB.id] },
    ] });
    vi.mocked(portalApi.capabilities).mockResolvedValue({
      api_version: '1', service_instance_id: '12345678-1234-4234-8234-123456789abc',
      supported_features: enabled ? ['openmausbot_delegation_write'] : [], default_max_request_bytes: 1048576,
      hub_version: null, event_version: null, minimum_client_version: null,
    });
    renderAssistant();
  }
  it('requires explicit consent on a single text message and never applies it to the following send', async () => {
    vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue({ ...botSettingsSummary, model_id: 'p7654321' });
    setup(true);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText('消息内容'), 'single task');
    await user.click(await screen.findByRole('button', { name: '协作发送' }));
    const dialog = screen.getByRole('dialog', { name: '委派本条消息' });
    const confirm = within(dialog).getByRole('button', { name: '确认授权并发送' });
    expect(confirm).toBeDisabled();
    await user.click(within(dialog).getByRole('checkbox', { name: /测试助手/u }));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    await user.click(confirm);
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(vi.mocked(sendOpenMausBotMessage).mock.calls[0]?.[0]).toMatchObject({ delegated_bot_ids: [botB.id], text: 'single task' });
    await user.type(screen.getByLabelText('消息内容'), 'private follow-up');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(sendOpenMausBotMessage).mock.calls[1]?.[0]).not.toHaveProperty('delegated_bot_ids');
  });
  it('blocks collaborator consent on a text-only model and preserves the draft', async () => {
    setup(true);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText('消息内容'), 'single task');
    await user.click(await screen.findByRole('button', { name: '协作发送' }));
    const dialog = within(screen.getByRole('dialog', { name: '委派本条消息' }));
    await user.click(dialog.getByRole('checkbox', { name: /测试助手/u }));
    expect(await dialog.findByText(/当前模型不支持工具调用/u)).toBeInTheDocument();
    expect(dialog.getByRole('button', { name: '确认授权并发送' })).toBeDisabled();
    await user.click(dialog.getByRole('button', { name: '取消' }));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    expect(screen.getByLabelText('消息内容')).toHaveValue('single task');
  });
  it('keeps saved candidates private when the service does not offer delegation', async () => {
    setup(false);
    await screen.findByLabelText('消息内容');
    expect(screen.queryByRole('button', { name: '协作发送' })).not.toBeInTheDocument();
  });
});
