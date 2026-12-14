import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { IDBFactory } from 'fake-indexeddb';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter, Route, Routes } from 'react-router';
import type { components } from '../api/schema';
import { api, ApiError } from '../api/client';
import { portalApi } from '../app/api';
import { RecoverablePageBoundary } from '../app/PageErrorBoundary';
import { ToastProvider } from '../app/toast';
import { PortalLayout } from '../components/PortalLayout';
import ChatMarkdownContent from '../components/ChatMarkdownContent';
import { GoalsAndSchedules } from './GoalsAndSchedules';

vi.mock('../app/auth', () => ({ useAuth: () => ({ user: { id: 'u1234567', name: 'Alice', role: 'user' }, signOut: async () => {} }) }));
vi.mock('../app/openmausbot-api', () => ({ listOpenMausBots: vi.fn(), listOpenMausBotRoutines: vi.fn(), setOpenMausBotRoutineEnabled: vi.fn() }));

import { listOpenMausBotRoutines, listOpenMausBots } from '../app/openmausbot-api';

const goal: components['schemas']['PersonalObject'] = {
  object_type: 'goal', object_id: 'goal_1', revision: 4,
  body: { title: '完成迁移', description: '整理旧数据', status: 'active', steps: [], related_material_ids: [] },
};

const schedule: components['schemas']['Schedule'] = {
  id: 'j1234567', version: 2, status: 'enabled', host_id: 'h1234567', model_id: 'model-1', title: '日报标题', objective: '检查日报',
  file_delivery_intent: 'none',
  timing: { kind: 'daily', starts_on: '2026-11-02', local_time: '09:00', time_zone: 'Asia/Shanghai' },
  budget: { active_seconds: 300, tool_calls: 12, model_tokens: 9000 }, misfire_policy: 'skip',
  notification_events: ['completed', 'failed'], observation: null, next_run_at: '2026-11-03T01:00:00Z',
  personal_rule: null,
  last_run: null, current_run: null, created_at: '2026-11-01T00:00:00Z', updated_at: '2026-11-02T00:00:00Z',
};
type TestHost = Awaited<ReturnType<typeof portalApi.hosts>>['items'][number];
const scheduleHost: TestHost = {
  id: 'h1234567', name: '个人主机', owner_id: 'u1234567', template_id: 't1', isolation: 'container', state: 'running',
  state_reason: '', runtime_generation: 1, control_version: 1, control_state: 'ai', url: 'https://host.test', workspaces: [],
  resources: { cpu_milli: 1000, mem_mib: 1024, cpu_limit_milli: 1000, mem_limit_mib: 1024 }, expires_at: null, last_active_at: null, created_at: '2026-11-01T00:00:00Z',
};
const alternateScheduleHost: TestHost = { ...scheduleHost, id: 'h7654321', name: '第二台电脑' };
const routineBot = { id: 'bot_0123456789abcdef0123456789abcdef', name: '计划 Bot', description: '', state: 'active' as const };

describe('GoalsAndSchedules', () => {
  afterEach(() => { cleanup(); window.localStorage.clear(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

  beforeEach(() => {
    vi.stubGlobal('indexedDB', new IDBFactory());
    vi.spyOn(portalApi, 'preferences').mockResolvedValue({ assistant_name: 'Morde', selected_model_id: null, default_host_id: null, updated_at: null });
    vi.mocked(listOpenMausBots).mockResolvedValue({ items: [routineBot] });
    vi.mocked(listOpenMausBotRoutines).mockResolvedValue({ bot_id: routineBot.id, as_of: '2026-12-13T03:00:00Z', truncated: false, items: [] });
  });

  function renderPage(path = '/goals', cachedDetail?: components['schemas']['Schedule']) {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    if (cachedDetail) queryClient.setQueryData(['schedules', 'detail', cachedDetail.id], cachedDetail);
    const page = render(<QueryClientProvider client={queryClient}><ToastProvider><MemoryRouter initialEntries={[path]}><RecoverablePageBoundary homePath="/assistant" homeLabel="返回助手"><Routes>
      <Route element={<PortalLayout />}><Route path="/goals" element={<GoalsAndSchedules />} />
        <Route path="/assistant" element={<ChatMarkdownContent content="[查看定时计划](/goals?view=schedules&schedule=j1234567)" />} />
      </Route>
    </Routes></RecoverablePageBoundary></MemoryRouter></ToastProvider></QueryClientProvider>);
    return { ...page, queryClient };
  }

  function mockAvailableModels() {
    vi.spyOn(api, 'GET').mockResolvedValue({
      data: { items: [{ id: 'model-1', name: '团队模型', model_name: 'gpt-test', capabilities: { text: true, tools: true, vision: false, text_stream: false } }] },
      response: new Response(null, { status: 200 }),
    } as never);
  }

  function mockEmptyGoalsAndSchedules() {
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [scheduleHost] });
    mockAvailableModels();
  }

  it('shows one goal-specific error for a network outage and retries only the goal list', async () => {
    const user = userEvent.setup();
    const goals = vi.spyOn(portalApi, 'goals')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [], next_cursor: null });
    const page = renderPage();

    expect(await screen.findByText('无法读取目标列表。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
    expect(page.container.querySelectorAll('[role="alert"]')).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: '重试读取目标' }));

    await waitFor(() => expect(goals).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('无法读取目标列表。网络连接失败，请检查网络。')).not.toBeInTheDocument();
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
  });

  it('explains a missing goal-list endpoint as an unsupported server feature without offering a futile retry', async () => {
    const goals = vi.spyOn(portalApi, 'goals').mockRejectedValue(new ApiError({
      code: 'not_found', status: 404, message: 'not found',
    }));
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [scheduleHost] });
    mockAvailableModels();

    const page = renderPage();
    const alert = await screen.findByRole('alert');

    expect(alert).toHaveTextContent('当前服务端版本暂不支持读取目标列表，请联系管理员确认服务端版本。');
    expect(within(alert).queryByRole('button')).toBeNull();
    expect(goals).toHaveBeenCalledTimes(1);
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
  });

  it('keeps a monitor-list network error beside the list and retries only that resource', async () => {
    const user = userEvent.setup();
    const goals = vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    const schedules = vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    const monitors = vi.spyOn(portalApi, 'monitors')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    const page = renderPage('/goals?view=monitors');

    expect(await screen.findByText('无法读取监控列表。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
    expect(page.container.querySelectorAll('[role="alert"]')).toHaveLength(1);
    const unrelatedRequestCounts = { goals: goals.mock.calls.length, schedules: schedules.mock.calls.length };
    await user.click(screen.getByRole('button', { name: '重试读取监控' }));

    await waitFor(() => expect(monitors).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('无法读取监控列表。网络连接失败，请检查网络。')).not.toBeInTheDocument();
    expect(goals).toHaveBeenCalledTimes(unrelatedRequestCounts.goals);
    expect(schedules).toHaveBeenCalledTimes(unrelatedRequestCounts.schedules);
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
  });

  it('explains unsupported condition monitoring without exposing transport IDs or offering a futile retry', async () => {
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'monitors').mockRejectedValue(new ApiError({
      code: 'unsupported', status: 422, message: 'operation unsupported', details: {
        request_id: '123e4567-e89b-42d3-a456-426614174000', trace_id: 'a'.repeat(32),
      },
    }));
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    const page = renderPage('/goals?view=monitors');

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('当前服务暂不支持条件监控，请联系管理员确认服务端版本。');
    expect(alert).not.toHaveTextContent('123e4567-e89b-42d3-a456-426614174000');
    expect(alert).not.toHaveTextContent('a'.repeat(32));
    expect(alert.querySelector('button')).toBeNull();
    expect(screen.getByRole('button', { name: '刷新状态' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '＋ 新建条件监控' })).toBeDisabled();
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
  });

  it('keeps cached monitors visible and reports a failed refresh beside the stale list', async () => {
    const user = userEvent.setup();
    const existingMonitor: components['schemas']['Monitor'] = {
      id: 'n1234567', conversation_id: 'c1234567', status: 'enabled',
      condition: { kind: 'task', task: { task_id: 'q1234567', task_revision: 2, subject: 'task', expected_task_state: 'completed' } },
      policy: { mode: 'once', expires_at: '2026-12-10T00:00:00Z' },
      action: { kind: 'notify', conversation_id: 'c1234567' }, version: 2, generation: 1,
      created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    const monitors = vi.spyOn(portalApi, 'monitors')
      .mockResolvedValueOnce({ items: [existingMonitor], next_cursor: null })
      .mockRejectedValueOnce(new ApiError({ code: 'internal', status: 503, message: 'internal diagnostic' }))
      .mockResolvedValue({ items: [existingMonitor], next_cursor: null });
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    const page = renderPage('/goals?view=monitors');

    expect(await screen.findByRole('heading', { name: '任务状态 · 已完成' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '刷新状态' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('监控列表刷新失败；仍显示上次成功读取的数据，状态可能已过期。服务暂时不可用。');
    expect(within(alert).getByRole('button', { name: '重试刷新监控' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '任务状态 · 已完成' })).toBeInTheDocument();
    expect(page.container.querySelectorAll('[role="alert"]')).toHaveLength(1);
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();

    await user.click(within(alert).getByRole('button', { name: '重试刷新监控' }));
    await waitFor(() => expect(monitors).toHaveBeenCalledTimes(3));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '任务状态 · 已完成' })).toBeInTheDocument();
  });

  it('names service outages and preserves the resource-specific retry action', async () => {
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'monitors').mockRejectedValue(new ApiError({ code: 'internal', status: 503, message: 'internal diagnostic' }));
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    const page = renderPage('/goals?view=monitors');

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法读取监控列表。服务暂时不可用。');
    expect(alert).not.toHaveTextContent('internal diagnostic');
    expect(within(alert).getByRole('button', { name: '重试读取监控' })).toBeInTheDocument();
    expect(page.container.querySelectorAll('[role="alert"]')).toHaveLength(1);
    expect(alert.closest('.morde-page')).toBeInTheDocument();
    expect(page.container.querySelector('.morde-main-error-row [role="alert"]')).not.toBeInTheDocument();
  });

  it.each([
    [401, '无法读取监控列表。登录已失效，请重新登录。'],
    [403, '无法读取监控列表。没有读取该内容的权限，请联系管理员。'],
  ])('explains a %s access failure without offering a retry that cannot resolve it', async (status, expectedMessage) => {
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'monitors').mockRejectedValue(new ApiError({ code: status === 401 ? 'unauthenticated' : 'forbidden', status, message: 'private diagnostic' }));
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage('/goals?view=monitors');

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(expectedMessage);
    expect(alert).not.toHaveTextContent('private diagnostic');
    expect(within(alert).queryByRole('button')).toBeNull();
  });

  it('retries a failed next goals page using its cursor', async () => {
    const user = userEvent.setup();
    const goals = vi.spyOn(portalApi, 'goals')
      .mockResolvedValueOnce({ items: [goal], next_cursor: 'goal-next' })
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ items: [], next_cursor: null });
    renderPage();

    expect(await screen.findByRole('heading', { level: 3, name: '完成迁移' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '加载更多目标' }));
    expect(await screen.findByText('目标列表刷新失败；仍显示上次成功读取的数据，状态可能已过期。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '重试加载更多目标' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '加载更多目标' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试加载更多目标' }));

    await waitFor(() => expect(goals).toHaveBeenCalledTimes(3));
    expect(goals).toHaveBeenLastCalledWith('goal-next');
    expect(screen.queryByText('目标列表刷新失败；仍显示上次成功读取的数据，状态可能已过期。网络连接失败，请检查网络。')).not.toBeInTheDocument();
  });

  it('keeps host and model errors separate and retries only the selected resource', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    const hosts = vi.spyOn(portalApi, 'hosts')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [scheduleHost] });
    let modelRequestFails = true;
    let availableModelsRequestCount = 0;
    vi.spyOn(api, 'GET').mockImplementation((async (path: string) => {
      if (path === '/api/available-models') {
        availableModelsRequestCount += 1;
        if (modelRequestFails) {
          modelRequestFails = false;
          throw new TypeError('Failed to fetch');
        }
      }
      return {
        data: path === '/api/available-models'
          ? { items: [{ id: 'model-1', name: '团队模型', model_name: 'gpt-test', capabilities: { text: true, tools: true, vision: false, text_stream: false } }] }
          : { items: [], next_cursor: null, account_change_sequence: 0 },
        response: new Response(null, { status: 200 }),
      };
    }) as never);
    const page = renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    expect(await screen.findByText('无法读取可用主机。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(await screen.findByText('无法读取可用模型。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(page.container.querySelector('.error-notice-overlay')).toBeNull();
    await user.click(screen.getByRole('button', { name: '重试读取可用主机' }));
    await waitFor(() => expect(hosts).toHaveBeenCalledTimes(2));
    expect(availableModelsRequestCount).toBe(1);

    await user.click(screen.getByRole('button', { name: '重试读取可用模型' }));
    await waitFor(() => expect(availableModelsRequestCount).toBe(2));
    expect(hosts).toHaveBeenCalledTimes(2);
    expect(screen.queryByText('无法读取可用主机。网络连接失败，请检查网络。')).not.toBeInTheDocument();
    expect(screen.queryByText('无法读取可用模型。网络连接失败，请检查网络。')).not.toBeInTheDocument();
  });

  it('does not present a failed monitor dependency as an empty resource and provides its own retry', async () => {
    const user = userEvent.setup();
    const conversation: components['schemas']['Conversation'] = {
      id: 'c1234567', scope: 'personal', is_main: true, title: '工作对话', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'monitors').mockResolvedValue({ items: [], next_cursor: null });
    const conversations = vi.spyOn(portalApi, 'conversations')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [conversation], next_cursor: null });
    const workspaces = vi.spyOn(portalApi, 'workspaces')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    renderPage('/goals?view=monitors');

    await user.click(await screen.findByRole('button', { name: '＋ 新建条件监控' }));
    expect(await screen.findByText('无法读取对话列表。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(screen.queryByText('当前没有可用对话，请先在对话页创建一个对话。')).not.toBeInTheDocument();
    expect(screen.getByText('无法读取可用工作区。网络连接失败，请检查网络。')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试读取对话' }));
    await waitFor(() => expect(conversations).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('无法读取对话列表。网络连接失败，请检查网络。')).not.toBeInTheDocument();
    expect(workspaces).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '重试读取可用工作区' }));
    await waitFor(() => expect(workspaces).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('无法读取可用工作区。网络连接失败，请检查网络。')).not.toBeInTheDocument();
  });

  it('shows cloud goals and schedule states', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [goal], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    expect(await screen.findByRole('heading', { level: 3, name: '完成迁移' })).toBeInTheDocument();
    expect(screen.queryByText(/旧 nanoMuse/)).not.toBeInTheDocument();
    expect(screen.queryByLabelText('选择旧客户端导出的计划 JSON')).not.toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: '定时计划' }));
    expect(screen.getByRole('heading', { level: 3, name: '日报标题' })).toBeInTheDocument();
    expect(screen.getByText('执行内容：检查日报')).toBeInTheDocument();
    expect(screen.getByText('版本 2')).toBeInTheDocument();
    expect(screen.getByText('每天 09:00 (Asia/Shanghai) · 主机：h1234567 · 模型：团队模型')).toBeInTheDocument();
  });

  it('shows Bot schedules from OpenMausBot as read-only records', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    vi.mocked(listOpenMausBotRoutines).mockResolvedValue({
      bot_id: routineBot.id, as_of: '2026-12-13T03:00:00Z', truncated: false,
      items: [{ id: 'routine_1', name: '每日摘要', enabled: true, schedule_type: 'daily', next_run_at: '2026-12-14T01:00:00Z', updated_at: '2026-12-13T01:00:00Z', last_runs: [] }],
    });
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    expect(await screen.findByText('每日摘要')).toBeInTheDocument();
    expect(screen.getByText(/由 OpenMausBot 执行/u)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '新建计划' })).toBeInTheDocument();
    expect(listOpenMausBotRoutines).toHaveBeenCalledWith(routineBot.id);
  });

  it('updates a goal using the latest server revision and preserves its existing fields', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [goal], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'getGoal').mockResolvedValue(goal);
    const update = vi.spyOn(portalApi, 'updateGoal').mockResolvedValue({ object_type: 'goal', object_id: 'goal_1', result_revision: 5, account_change_sequence: 7, replay: false });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '编辑' }));
    const title = await screen.findByLabelText('目标名称');
    await user.clear(title);
    await user.type(title, '完成云端迁移');
    await user.click(screen.getByRole('button', { name: '保存目标' }));

    await waitFor(() => expect(update).toHaveBeenCalledWith('goal_1', {
      base_revision: 4,
      body: { title: '完成云端迁移', description: '整理旧数据', status: 'active', steps: [], related_material_ids: [] },
    }));
  });

  it('creates a goal only after explicit form submission', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createGoal').mockResolvedValue({ object_type: 'goal', object_id: 'goal_new', result_revision: 1, account_change_sequence: 1, replay: false });
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 新建目标' }));
    await user.type(screen.getByLabelText('目标名称'), '每周复盘');
    await user.type(screen.getByLabelText('说明'), '每周五总结进度');
    await user.click(screen.getByRole('button', { name: '保存目标' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      id: expect.any(String),
      body: { title: '每周复盘', description: '每周五总结进度', status: 'active', steps: [], related_material_ids: [] },
    }), expect.any(String)));
  });

  it('retries an uncertain goal creation with the same goal ID, body, and idempotency key', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createGoal')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ object_type: 'goal', object_id: 'goal_new', result_revision: 1, account_change_sequence: 1, replay: true });
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 新建目标' }));
    await user.type(screen.getByLabelText('目标名称'), '每周复盘');
    await user.type(screen.getByLabelText('说明'), '每周五总结进度');
    await user.click(screen.getByRole('button', { name: '保存目标' }));

    const retry = await screen.findByRole('button', { name: '沿用原请求重试' });
    expect(screen.getByLabelText('目标名称')).toBeDisabled();
    expect(screen.getByRole('button', { name: '保存目标' })).toBeDisabled();
    await user.click(retry);

    await waitFor(() => expect(create).toHaveBeenCalledTimes(2));
    expect(create.mock.calls[1]?.[0]).toEqual(create.mock.calls[0]?.[0]);
    expect(create.mock.calls[1]?.[1]).toBe(create.mock.calls[0]?.[1]);
    await waitFor(() => expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument());
  });

  it('restores an uncertain goal creation after unmount and reuses the persisted identity', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createGoal')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ object_type: 'goal', object_id: 'goal_new', result_revision: 1, account_change_sequence: 1, replay: true });
    const firstPage = renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 新建目标' }));
    await user.type(screen.getByLabelText('目标名称'), '跨页面恢复目标');
    await user.type(screen.getByLabelText('说明'), '保留原始请求身份');
    await user.click(screen.getByRole('button', { name: '保存目标' }));
    await screen.findByRole('button', { name: '沿用原请求重试' });
    const key = 'morde.pending-create.v1:goal:u1234567';
    expect(window.localStorage.getItem(key)).toContain('跨页面恢复目标');
    const firstRequest = create.mock.calls[0];
    firstPage.unmount();

    renderPage();
    expect(await screen.findByText('待确认目标：跨页面恢复目标')).toBeInTheDocument();
    expect(screen.getByLabelText('目标名称')).toHaveValue('跨页面恢复目标');
    expect(screen.getByLabelText('目标名称')).toBeDisabled();
    await user.click(screen.getByRole('button', { name: '沿用原请求重试' }));

    await waitFor(() => expect(create).toHaveBeenCalledTimes(2));
    expect(create.mock.calls[1]?.[0]).toEqual(firstRequest?.[0]);
    expect(create.mock.calls[1]?.[1]).toBe(firstRequest?.[1]);
    await waitFor(() => expect(window.localStorage.getItem(key)).toBeNull());
  });

  it('keeps another account’s pending goal isolated and never replays it', async () => {
    mockEmptyGoalsAndSchedules();
    const otherOwnerID = 'u7654321';
    const key = `morde.pending-create.v1:goal:${encodeURIComponent(otherOwnerID)}`;
    window.localStorage.setItem(key, JSON.stringify({
      version: 1, kind: 'goal', ownerID: otherOwnerID,
      attempt: {
        id: 'goal_other_owner', idempotencyKey: 'other_owner_key',
        body: { title: '其他账号的目标', description: '不得恢复到当前账号', status: 'active', steps: [], related_material_ids: [] },
      },
    }));
    const create = vi.spyOn(portalApi, 'createGoal');
    renderPage();

    await screen.findByRole('button', { name: '＋ 新建目标' });
    expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument();
    expect(screen.queryByText(/其他账号的目标/)).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(key)).not.toBeNull();
  });

  it('keeps another account’s pending schedule isolated and never replays it', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const otherOwnerID = 'u7654321';
    const key = `morde.pending-create.v1:schedule:${encodeURIComponent(otherOwnerID)}`;
    window.localStorage.setItem(key, JSON.stringify({
      version: 1, kind: 'schedule', ownerID: otherOwnerID,
      attempt: {
        idempotencyKey: 'other_owner_schedule_key',
        body: {
          host_id: 'h1234567', model_id: 'model-1', objective: '其他账号的计划',
          file_delivery_intent: 'none',
          timing: { kind: 'daily', starts_on: '2026-11-02', local_time: '09:00', time_zone: 'Asia/Shanghai' },
          budget: { active_seconds: 300, tool_calls: 12, model_tokens: 9000 },
          misfire_policy: 'skip', notification_events: ['completed', 'failed'], personal_rule: null,
        },
      },
    }));
    const create = vi.spyOn(portalApi, 'createSchedule');
    renderPage();

    await user.click(await screen.findByRole('link', { name: '定时计划' }));
    await screen.findByRole('button', { name: '＋ 新建云端计划' });
    expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument();
    expect(screen.queryByText(/其他账号的计划/)).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(key)).not.toBeNull();
  });

  it('fails closed on a corrupt pending goal record until the user confirms cleanup', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const key = 'morde.pending-create.v1:goal:u1234567';
    window.localStorage.setItem(key, '{corrupt json');
    vi.stubGlobal('confirm', vi.fn(() => true));
    const create = vi.spyOn(portalApi, 'createGoal');
    renderPage();

    expect(await screen.findByText(/本机待确认记录无法识别/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '＋ 新建目标' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '确认已核对并清除记录' }));

    await waitFor(() => expect(window.localStorage.getItem(key)).toBeNull());
    expect(screen.getByRole('button', { name: '＋ 新建目标' })).toBeEnabled();
    expect(create).not.toHaveBeenCalled();
  });

  it('blocks goal creation when the current account recovery record cannot be read', async () => {
    mockEmptyGoalsAndSchedules();
    const originalGetItem = Storage.prototype.getItem;
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (this: Storage, key: string) {
      if (key === 'morde.pending-create.v1:goal:u1234567') throw new DOMException('storage unavailable', 'SecurityError');
      return originalGetItem.call(this, key);
    });
    const create = vi.spyOn(portalApi, 'createGoal');
    renderPage();

    expect(await screen.findByText(/本机恢复存储暂不可用/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '＋ 新建目标' })).toBeDisabled();
    expect(create).not.toHaveBeenCalled();
  });

  it('blocks schedule creation when the current account recovery record cannot be read', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const originalGetItem = Storage.prototype.getItem;
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (this: Storage, key: string) {
      if (key === 'morde.pending-create.v1:schedule:u1234567') throw new DOMException('storage unavailable', 'SecurityError');
      return originalGetItem.call(this, key);
    });
    const create = vi.spyOn(portalApi, 'createSchedule');
    renderPage();

    await user.click(await screen.findByRole('link', { name: '定时计划' }));
    expect(await screen.findByText(/本机恢复存储暂不可用/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '＋ 新建云端计划' })).toBeDisabled();
    expect(create).not.toHaveBeenCalled();
  });

  it('does not replay a corrupt schedule record or enable schedule creation', async () => {
    mockEmptyGoalsAndSchedules();
    const key = 'morde.pending-create.v1:schedule:u1234567';
    window.localStorage.setItem(key, JSON.stringify({
      version: 1, kind: 'schedule', ownerID: 'u7654321',
      attempt: { idempotencyKey: 'bad_schedule_key', body: { objective: '其他账号的计划' } },
    }));
    const create = vi.spyOn(portalApi, 'createSchedule');
    renderPage('/goals?view=schedules');

    expect(await screen.findByText(/本机待确认记录无法识别/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '＋ 新建云端计划' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(key)).not.toBeNull();
  });

  it('keeps an unfinished schedule form when switching main menu entries', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    const newSchedule = await screen.findByRole('button', { name: '＋ 新建云端计划' });
    await waitFor(() => expect(newSchedule).toBeEnabled());
    await user.click(newSchedule);
    await user.type(screen.getByLabelText('计划内容'), '保留这个编辑草稿');
    await user.click(screen.getByRole('link', { name: '目标' }));
    await user.click(screen.getByRole('link', { name: '定时计划' }));

    expect(screen.getByLabelText('计划内容')).toHaveValue('保留这个编辑草稿');
  });

  it('keeps an unfinished goal form when switching main menu entries', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 新建目标' }));
    await user.type(screen.getByLabelText('目标名称'), '保留目标草稿');
    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(screen.getByRole('link', { name: '目标' }));

    expect(screen.getByLabelText('目标名称')).toHaveValue('保留目标草稿');
  });

  it('keeps an unfinished schedule form while paging the schedule list', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule, { ...schedule, id: 'j2234567', title: '第二个计划' }], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '＋ 新建云端计划' }));
    await user.type(screen.getByLabelText('计划内容'), '分页时保留编辑内容');
    await user.click(screen.getByRole('button', { name: '下一页' }));

    expect(await screen.findByRole('heading', { level: 3, name: '第二个计划' })).toBeInTheDocument();
    expect(screen.getByLabelText('计划内容')).toHaveValue('分页时保留编辑内容');
  });

  it('updates and deletes a goal using the latest server revision', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [goal], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'getGoal').mockResolvedValue(goal);
    const update = vi.spyOn(portalApi, 'updateGoal').mockResolvedValue({ object_type: 'goal', object_id: 'goal_1', result_revision: 5, account_change_sequence: 7, replay: false });
    const remove = vi.spyOn(portalApi, 'deleteGoal').mockResolvedValue({ object_type: 'goal', object_id: 'goal_1', result_revision: 5, account_change_sequence: 8, replay: false });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '暂停目标' }));
    await waitFor(() => expect(update).toHaveBeenCalledWith('goal_1', {
      base_revision: 4,
      body: { ...goal.body, status: 'paused' },
    }));
    await user.click(screen.getByRole('button', { name: '删除' }));
    await user.click(screen.getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith('goal_1', { base_revision: 4 }));
  });

  it('creates an enabled cloud schedule through the Portal session API', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    vi.mocked(portalApi.preferences).mockResolvedValue({ assistant_name: 'Morde', selected_model_id: null, default_host_id: 'h1234567', updated_at: null });
    const create = vi.spyOn(portalApi, 'createSchedule').mockResolvedValue(schedule);
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '＋ 新建云端计划' }));
    expect(screen.queryByLabelText('主机')).not.toBeInTheDocument();
    expect(screen.getByRole('note')).toHaveTextContent('创建时固定使用默认云端电脑“个人主机”');
    await user.type(screen.getByLabelText('计划内容'), '检查工作日进度');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      host_id: 'h1234567', model_id: 'model-1', objective: '检查工作日进度',
      timing: expect.objectContaining({ kind: 'daily', time_zone: expect.any(String) }),
      budget: { active_seconds: 900, tool_calls: 20, model_tokens: 10000 },
    }), expect.any(String)));
  });

  it('retries an uncertain schedule creation with the same body and idempotency key', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createSchedule')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue(schedule);
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    const newSchedule = await screen.findByRole('button', { name: '＋ 新建云端计划' });
    await waitFor(() => expect(newSchedule).toBeEnabled());
    await user.click(newSchedule);
    await user.type(screen.getByLabelText('计划内容'), '检查工作日进度');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    const retry = await screen.findByRole('button', { name: '沿用原请求重试' });
    expect(screen.getByLabelText('计划内容').closest('[inert]')).toBeInTheDocument();
    await user.click(retry);

    await waitFor(() => expect(create).toHaveBeenCalledTimes(2));
    expect(create.mock.calls[1]?.[0]).toEqual(create.mock.calls[0]?.[0]);
    expect(create.mock.calls[1]?.[1]).toBe(create.mock.calls[0]?.[1]);
    await waitFor(() => expect(screen.queryByRole('button', { name: '沿用原请求重试' })).not.toBeInTheDocument());
  });

  it('restores an uncertain schedule creation after unmount and reuses the persisted identity', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createSchedule')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue(schedule);
    const firstPage = renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    const newSchedule = await screen.findByRole('button', { name: '＋ 新建云端计划' });
    await waitFor(() => expect(newSchedule).toBeEnabled());
    await user.click(newSchedule);
    await user.type(screen.getByLabelText('计划内容'), '跨页面恢复计划');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));
    await screen.findByRole('button', { name: '沿用原请求重试' });
    const key = 'morde.pending-create.v1:schedule:u1234567';
    expect(window.localStorage.getItem(key)).toContain('跨页面恢复计划');
    const firstRequest = create.mock.calls[0];
    firstPage.unmount();

    renderPage('/goals?view=schedules');
    expect(await screen.findByText('待确认计划：跨页面恢复计划')).toBeInTheDocument();
    expect(screen.getByLabelText('计划内容')).toHaveValue('跨页面恢复计划');
    await user.click(screen.getByRole('button', { name: '沿用原请求重试' }));

    await waitFor(() => expect(create).toHaveBeenCalledTimes(2));
    expect(create.mock.calls[1]?.[0]).toEqual(firstRequest?.[0]);
    expect(create.mock.calls[1]?.[1]).toBe(firstRequest?.[1]);
    await waitFor(() => expect(window.localStorage.getItem(key)).toBeNull());
  });

  it('does not send a goal create request if its pending identity cannot be stored locally', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createGoal');
    const page = renderPage();
    await user.click(await screen.findByRole('button', { name: '＋ 新建目标' }));
    await user.type(screen.getByLabelText('目标名称'), '本机存储失败');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('quota exceeded', 'QuotaExceededError'); });

    await user.click(screen.getByRole('button', { name: '保存目标' }));

    expect(await screen.findByText(/新的创建请求尚未发送/)).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    expect(screen.getByLabelText('目标名称')).toBeDisabled();
    expect(page.container.querySelector('[inert]')).toBeNull();
  });

  it('does not send a schedule create request if its pending identity cannot be stored locally', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createSchedule');
    renderPage();
    await user.click(screen.getByRole('link', { name: '定时计划' }));
    const newSchedule = await screen.findByRole('button', { name: '＋ 新建云端计划' });
    await waitFor(() => expect(newSchedule).toBeEnabled());
    await user.click(newSchedule);
    await user.type(screen.getByLabelText('计划内容'), '本机存储失败');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('quota exceeded', 'QuotaExceededError'); });

    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    expect(await screen.findByText(/新的创建请求尚未发送/)).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    expect(screen.getByLabelText('计划内容').closest('[inert]')).toBeInTheDocument();
  });

  it('creates a hostless text schedule when no Host is available', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    const create = vi.spyOn(portalApi, 'createSchedule').mockResolvedValue({ ...schedule, host_id: null });
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '＋ 新建云端计划' }));
    expect(screen.queryByLabelText('主机')).not.toBeInTheDocument();
    expect(screen.getByRole('note')).toHaveTextContent('未设置默认云端电脑，此计划仅使用模型');
    await user.type(screen.getByLabelText('计划内容'), '每天总结公开新闻');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      host_id: null, model_id: 'model-1', objective: '每天总结公开新闻',
      timing: expect.objectContaining({ kind: 'daily' }),
    }), expect.any(String)));
  });

  it('does not create a hostless schedule when the saved default Host cannot be resolved', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    vi.mocked(portalApi.preferences).mockResolvedValue({ assistant_name: 'Morde', selected_model_id: null, default_host_id: 'h7654321', updated_at: null });
    mockAvailableModels();
    const create = vi.spyOn(portalApi, 'createSchedule');
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    expect(await screen.findByText(/当前默认云端电脑不可用/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '＋ 新建云端计划' })).toBeDisabled();
    expect(create).not.toHaveBeenCalled();
  });

  it('omits host_id when saving an unchanged existing schedule target', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [{
      id: 'h1234567', name: '个人主机', owner_id: 'u1234567', template_id: 't1', isolation: 'container', state: 'running',
      state_reason: '', runtime_generation: 1, control_version: 1, control_state: 'ai', url: 'https://host.test', workspaces: [],
      resources: { cpu_milli: 1000, mem_mib: 1024, cpu_limit_milli: 1000, mem_limit_mib: 1024 }, expires_at: null, last_active_at: null, created_at: '2026-11-01T00:00:00Z',
    }] });
    vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(schedule);
    mockAvailableModels();
    const update = vi.spyOn(portalApi, 'updateSchedule').mockResolvedValue(schedule);
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '编辑版本' }));
    const objective = await screen.findByLabelText('计划内容');
    await user.clear(objective);
    await user.type(objective, '保留原电脑目标');
    await user.click(screen.getByRole('button', { name: '保存新版本' }));

    await waitFor(() => expect(update).toHaveBeenCalled());
    const call = update.mock.calls[0];
    expect(call?.[1]).toMatchObject({ expected_version: schedule.version, objective: '保留原电脑目标' });
    expect(Object.hasOwn(call?.[1] ?? {}, 'host_id')).toBe(false);
  });

  it('sends a changed target only after the user explicitly selects another Host', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [scheduleHost, alternateScheduleHost] });
    vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(schedule);
    mockAvailableModels();
    const update = vi.spyOn(portalApi, 'updateSchedule').mockResolvedValue({ ...schedule, host_id: alternateScheduleHost.id });
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '编辑版本' }));
    await user.selectOptions(await screen.findByLabelText('主机'), alternateScheduleHost.id);
    await user.click(screen.getByRole('button', { name: '保存新版本' }));

    await waitFor(() => expect(update).toHaveBeenCalled());
    expect(update.mock.calls[0]?.[1]).toMatchObject({ host_id: alternateScheduleHost.id });
  });

  it('creates an every-N-hours schedule using elapsed-hour timing', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const create = vi.spyOn(portalApi, 'createSchedule').mockResolvedValue({
      ...schedule,
      timing: { kind: 'every_n_hours', interval_hours: 6, time_zone: 'Asia/Shanghai' },
    });
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '＋ 新建云端计划' }));
    await user.type(screen.getByLabelText('计划内容'), '每六小时检查一次');
    await user.click(screen.getByRole('radio', { name: '每 N 小时' }));
    await user.clear(screen.getByLabelText('间隔小时'));
    await user.type(screen.getByLabelText('间隔小时'), '6');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      objective: '每六小时检查一次',
      timing: { kind: 'every_n_hours', interval_hours: 6, time_zone: expect.any(String) },
    }), expect.any(String)));
  });

  it('updates the current schedule version and sends version-checked actions', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(schedule);
    const update = vi.spyOn(portalApi, 'updateSchedule').mockResolvedValue({ ...schedule, version: 3, objective: '检查新日报' });
    const action = vi.spyOn(portalApi, 'scheduleAction').mockResolvedValue({ schedule: { ...schedule, status: 'disabled', version: 3 }, current_run: null });
    mockAvailableModels();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '编辑版本' }));
    const objective = await screen.findByLabelText('计划内容');
    await user.clear(objective);
    await user.type(objective, '检查新日报');
    await user.click(screen.getByRole('button', { name: '保存新版本' }));
    await waitFor(() => expect(update).toHaveBeenCalledWith(schedule.id, expect.objectContaining({ expected_version: 2, objective: '检查新日报' })));

    await user.click(await screen.findByRole('button', { name: '停用' }));
    await waitFor(() => expect(action).toHaveBeenCalledWith(schedule.id, { action: 'disable', expected_version: 2 }));
  });

  it('locks an uncertain plan action until a successful status read, without replaying it', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    const updated = { ...schedule, version: 3, status: 'disabled' as const };
    const getSchedule = vi.spyOn(portalApi, 'getSchedule')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(updated);
    const action = vi.spyOn(portalApi, 'scheduleAction').mockRejectedValue(new TypeError('Failed to fetch'));
    renderPage('/goals?view=schedules');

    await user.click(await screen.findByRole('button', { name: '停用' }));
    expect(await screen.findByText(/未能确认此计划操作是否已生效/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '停用' })).toBeDisabled();
    expect(action).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '读取最新状态' }));
    expect(await screen.findByText(/最新状态仍无法读取，操作保持锁定/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '停用' })).toBeDisabled();
    expect(action).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '读取最新状态' }));
    expect(await screen.findByRole('button', { name: '启用' })).toBeEnabled();
    expect(screen.queryByText(/未能确认此计划操作是否已生效/)).not.toBeInTheDocument();
    expect(getSchedule).toHaveBeenCalledTimes(2);
    expect(action).toHaveBeenCalledTimes(1);
  });

  it.each(['/goals?view=schedules', '/goals?view=schedules&schedule=j1234567'])(
    'preserves an unsaved draft when another device edits the plan (%s)', async (path) => {
      const user = userEvent.setup();
      mockEmptyGoalsAndSchedules();
      const newer = { ...schedule, version: 3, title: '另一端更新后的计划', objective: '另一端的新内容' };
      const linked = path.includes('&schedule');
      const list = vi.mocked(portalApi.schedules).mockResolvedValueOnce({ items: [schedule], next_cursor: '' })
        .mockResolvedValue({ items: [newer], next_cursor: '' });
      const detail = vi.spyOn(portalApi, 'getSchedule').mockResolvedValueOnce(linked ? schedule : newer).mockResolvedValue(newer);
      vi.spyOn(portalApi, 'scheduleRuns').mockResolvedValue({ items: [], next_cursor: '' });
      const update = vi.spyOn(portalApi, 'updateSchedule').mockImplementation(async (_id, request) => {
        if (request.expected_version === 2) {
          throw new ApiError({ status: 409, code: 'conflict', message: 'schedule version changed', details: { expected_version: 2, actual_version: 3 } });
        }
        return { ...newer, version: 4, objective: request.objective ?? newer.objective };
      });
      renderPage(path);

      await user.click(await screen.findByRole('button', { name: '编辑版本' }));
      const objective = screen.getByLabelText('计划内容');
      await user.clear(objective);
      await user.type(objective, '我的未保存草稿');
      await user.click(screen.getByRole('button', { name: '保存新版本' }));
      await waitFor(() => expect(update).toHaveBeenCalledWith(schedule.id, expect.objectContaining({
        expected_version: 2, objective: '我的未保存草稿',
      })));
      expect(await screen.findByText(/计划已有更新，草稿未保存/)).toBeInTheDocument();
      expect(screen.getByLabelText('计划内容')).toHaveValue('我的未保存草稿');
      expect(screen.getByRole('button', { name: '保存新版本' })).toBeDisabled();
      expect(linked ? detail : list).toHaveBeenCalledTimes(1);

      await user.click(screen.getByRole('button', { name: '放弃草稿并刷新计划' }));
      expect(await screen.findByRole('heading', { name: newer.title })).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: '编辑版本' }));
      expect(screen.getByLabelText('计划内容')).toHaveValue(newer.objective);
      expect(screen.getByRole('button', { name: '保存新版本' })).toBeEnabled();
      expect(update).toHaveBeenCalledTimes(1);
      await user.type(screen.getByLabelText('计划内容'), '，确认后再保存');
      await user.click(screen.getByRole('button', { name: '保存新版本' }));
      await waitFor(() => expect(update).toHaveBeenNthCalledWith(2, schedule.id, expect.objectContaining({
        expected_version: 3, objective: '另一端的新内容，确认后再保存',
      })));
      await waitFor(() => expect(screen.queryByLabelText('计划内容')).not.toBeInTheDocument());
    }
  );

  it('preserves and previews the schedule cadence anchor when editing an hourly schedule', async () => {
    const user = userEvent.setup();
    const anchor = '2026-11-04T10:15:00+08:00';
    const hourlySchedule: components['schemas']['Schedule'] = {
      ...schedule,
      timing: { kind: 'every_n_hours', interval_hours: 6, anchor_at: anchor, time_zone: 'Asia/Shanghai' },
    };
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [hourlySchedule], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(hourlySchedule);
    const update = vi.spyOn(portalApi, 'updateSchedule').mockResolvedValue(hourlySchedule);
    mockAvailableModels();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    expect(await screen.findByText((text, element) => element?.classList.contains('schedule-card-meta') === true && text.includes(`锚点 ${anchor}`))).toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: '编辑版本' }));
    expect(await screen.findByText(`调度锚点：${anchor}（编辑时保留该相位）`)).toBeInTheDocument();
    await user.clear(screen.getByLabelText('计划内容'));
    await user.type(screen.getByLabelText('计划内容'), '检查新日报');
    await user.clear(screen.getByLabelText('间隔小时'));
    await user.type(screen.getByLabelText('间隔小时'), '12');
    await user.click(screen.getByRole('button', { name: '保存新版本' }));

    await waitFor(() => expect(update).toHaveBeenCalledWith(hourlySchedule.id, expect.objectContaining({
      objective: '检查新日报',
      timing: { kind: 'every_n_hours', interval_hours: 12, anchor_at: anchor, time_zone: 'Asia/Shanghai' },
    })));
  });

  it('locks schedule writes after a server permission denial without requesting another credential', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    vi.spyOn(portalApi, 'createSchedule').mockRejectedValue(new ApiError({ status: 403, code: 'forbidden', message: '计划管理权限不足' }));
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '＋ 新建云端计划' }));
    await user.type(screen.getByLabelText('计划内容'), '安全检查');
    await user.click(screen.getByRole('button', { name: '创建并启用' }));

    const denied = await screen.findByRole('alert');
    expect(denied).toHaveTextContent('当前账号没有管理云端计划的权限');
    expect(denied).toHaveTextContent('请联系管理员开通计划管理权限');
    expect(denied).not.toHaveTextContent('403');
    expect(denied).toHaveClass('error-inline');
    expect(document.querySelectorAll('[role="alert"]')).toHaveLength(1);
    expect(screen.getByRole('button', { name: '＋ 新建云端计划' })).toBeDisabled();
  });


  it('opens a linked watch directly, distinguishes unknown from unchanged and can pause it', async () => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const observation = { url: 'https://example.test/private-report', selector: '#date', field: 'iso_date' as const };
    const outcome = (id: string, value: components['schemas']['ScheduleRun']['observation_outcome'], date: string):
      components['schemas']['ScheduleRun'] => ({
      id, schedule_id: schedule.id, schedule_version: 2, occurrence_key: id, scheduled_at: date,
      coalesced_count: 0, status: 'completed', skip_reason: null, task_id: null, notification_events: [], observation,
      personal_rule: null, personal_rule_validation_status: 'not_bound', personal_rule_validated_at: null, personal_rule_revoked_at: null,
      observation_outcome: value, created_at: date, updated_at: date, finished_at: date,
    });
    const unknown = outcome('y1234567', 'unknown', '2026-11-03T02:00:00Z');
    const verified = outcome('y1234568', 'no_change', '2026-11-02T02:00:00Z');
    const watch = { ...schedule, observation, last_run: unknown };
    const detail = vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(watch);
    const history = vi.spyOn(portalApi, 'scheduleRuns').mockResolvedValue({ items: [unknown, verified], next_cursor: '' });
    const action = vi.spyOn(portalApi, 'scheduleAction').mockResolvedValue({ schedule: { ...watch, status: 'disabled' }, current_run: null });
    renderPage('/assistant');
    await user.click(screen.getByRole('link', { name: '查看定时计划' }));

    expect(await screen.findByRole('heading', { name: '日报标题' })).toBeInTheDocument();
    expect(detail).toHaveBeenCalledWith('j1234567');
    expect(portalApi.schedules).not.toHaveBeenCalled();
    expect(screen.getByText('https://example.test')).toBeInTheDocument();
    expect(screen.queryByText(/private-report/)).not.toBeInTheDocument();
    expect(screen.getByText('未能核实，不能判断变化')).toBeInTheDocument();
    expect(await screen.findByText(/已核实无变化/)).toBeInTheDocument();
    expect(history).toHaveBeenCalledWith('j1234567', {});
    const expectedTime = new Date(verified.finished_at!).toLocaleString();
    expect(screen.getByText('最后成功核实').nextElementSibling).toHaveTextContent(expectedTime);

    await user.click(screen.getByRole('button', { name: '停用' }));
    await waitFor(() => expect(action).toHaveBeenCalledWith('j1234567', { expected_version: 2, action: 'disable' }));
  });

  it.each([
    { path: '/goals?view=schedules', status: 'enabled', label: '停用', action: 'disable' },
    { path: '/goals?view=schedules&schedule=j1234567', status: 'disabled', label: '启用', action: 'enable' },
  ] as const)('does not apply $action to a schedule version updated elsewhere', async ({ path, status, label, action }) => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const displayed = { ...schedule, status };
    const updated = { ...displayed, version: 3, title: '另一端更新后的计划' };
    const list = vi.mocked(portalApi.schedules).mockResolvedValueOnce({ items: [displayed], next_cursor: '' })
      .mockResolvedValue({ items: [updated], next_cursor: '' });
    const detail = vi.spyOn(portalApi, 'getSchedule').mockResolvedValueOnce(path.includes('&schedule') ? displayed : updated)
      .mockResolvedValue(updated);
    vi.spyOn(portalApi, 'scheduleRuns').mockResolvedValue({ items: [], next_cursor: '' });
    const write = vi.spyOn(portalApi, 'scheduleAction').mockImplementation(async (_id, request) => {
      if (request.expected_version !== displayed.version) {
        return { schedule: updated, current_run: null };
      }
      throw new ApiError({ status: 409, code: 'conflict', message: 'schedule version changed', details: { expected_version: 2, actual_version: 3 } });
    });
    renderPage(path);

    await user.click(await screen.findByRole('button', { name: label }));
    await waitFor(() => expect(write).toHaveBeenCalledWith(schedule.id, { action, expected_version: displayed.version }));
    expect(await screen.findByText(/计划已有更新，本次操作未执行/)).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: updated.title })).toBeInTheDocument();
    expect(write).toHaveBeenCalledTimes(1);
    expect(path.includes('&schedule') ? detail : list).toHaveBeenCalledTimes(2);
  });

  it.each([
    { command: 'continue', label: '停用并继续当前运行', conflict: false },
    { command: 'cancel', label: '停用并取消当前运行', conflict: false },
    { command: 'cancel', label: '停用并取消当前运行', conflict: true },
  ] as const)('binds $command to the displayed plan and run (conflict: $conflict)', async ({ command, label, conflict }) => {
    const user = userEvent.setup();
    mockEmptyGoalsAndSchedules();
    const currentRun: components['schemas']['ScheduleRun'] = {
      id: 'y1234567', schedule_id: schedule.id, schedule_version: 2, occurrence_key: 'occurrence-1', scheduled_at: schedule.next_run_at,
      coalesced_count: 0, status: 'running', skip_reason: null, task_id: 'q1234567', notification_events: [],
      observation: null, personal_rule: null, personal_rule_validation_status: 'not_bound',
      personal_rule_validated_at: null, personal_rule_revoked_at: null, observation_outcome: 'unknown',
      created_at: schedule.created_at, updated_at: schedule.updated_at, finished_at: null,
    };
    const displayed = { ...schedule, current_run: currentRun };
    const refreshed = { ...schedule, title: '刷新后的计划', current_run: { ...currentRun, id: 'y7654321' } };
    const reads = vi.mocked(portalApi.schedules).mockResolvedValueOnce({ items: [displayed], next_cursor: '' })
      .mockResolvedValue({ items: [refreshed], next_cursor: '' });
    const detail = vi.spyOn(portalApi, 'getSchedule').mockResolvedValue(refreshed);
    const write = vi.spyOn(portalApi, 'scheduleAction').mockImplementation(async () => {
      if (conflict) {
        throw new ApiError({ status: 409, code: 'conflict', message: 'run changed', details: { expected_run_id: currentRun.id } });
      }
      return { schedule: { ...displayed, status: 'disabled', version: 3 }, current_run: currentRun };
    });
    renderPage('/goals?view=schedules');

    await user.click(await screen.findByRole('button', { name: label }));
    await waitFor(() => expect(write).toHaveBeenCalledWith(schedule.id, {
      action: 'disable', expected_version: 2, current_run_action: command,
      ...(command === 'cancel' ? { expected_run_id: currentRun.id } : {}),
    }));
    if (conflict) expect(await screen.findByText(/当前运行已变更或正在更新，本次操作未执行/)).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: refreshed.title })).toBeInTheDocument();
    expect(write).toHaveBeenCalledTimes(1);
    expect(reads).toHaveBeenCalledTimes(2);
    expect(detail).not.toHaveBeenCalled();
  });

  it.each(['confirmed', 'revoked'] as const)(
    'gates an open draft while the original-chat schedule is revalidated: %s', async (access) => {
      const user = userEvent.setup();
      mockEmptyGoalsAndSchedules();
      let finishCheck: (() => void) | undefined;
      vi.spyOn(portalApi, 'getSchedule').mockResolvedValueOnce(schedule).mockImplementationOnce(() => new Promise((resolve, reject) => {
        finishCheck = () => access === 'confirmed'
          ? resolve(schedule)
          : reject(new ApiError({ status: 403, code: 'forbidden', message: 'schedule unavailable' }));
      }));
      vi.spyOn(portalApi, 'scheduleRuns').mockResolvedValue({ items: [], next_cursor: '' });
      const update = vi.spyOn(portalApi, 'updateSchedule').mockResolvedValue(schedule);
      const { queryClient } = renderPage('/goals?view=schedules&schedule=j1234567');
      await user.click(await screen.findByRole('button', { name: '编辑版本' }));
      await user.clear(screen.getByRole('textbox', { name: '计划内容' }));
      await user.type(screen.getByRole('textbox', { name: '计划内容' }), '切换窗口前的未保存草稿');

      let pendingCheck: Promise<void>;
      act(() => { pendingCheck = queryClient.invalidateQueries({ queryKey: ['schedules', 'detail', schedule.id] }); });
      expect(await screen.findByText('正在读取定时计划…')).toBeInTheDocument();
      expect(screen.queryByRole('textbox', { name: '计划内容' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: '保存新版本' })).not.toBeInTheDocument();
      await act(async () => { finishCheck?.(); await pendingCheck; });

      if (access === 'confirmed') {
        expect(await screen.findByRole('textbox', { name: '计划内容' })).toHaveValue('切换窗口前的未保存草稿');
      } else {
        expect(await screen.findByText('该计划不存在或现在无法读取。')).toBeInTheDocument();
        expect(screen.queryByLabelText('计划内容')).not.toBeInTheDocument();
      }
      expect(update).not.toHaveBeenCalled();
    }
  );

  it('does not read history or expose controls for an unauthorized schedule link', async () => {
    mockEmptyGoalsAndSchedules();
    vi.spyOn(portalApi, 'getSchedule').mockRejectedValue(new ApiError({ status: 403, code: 'forbidden', message: 'schedule unavailable' }));
    const history = vi.spyOn(portalApi, 'scheduleRuns');
    renderPage('/goals?view=schedules&schedule=j1234567', schedule);
    expect(screen.queryByRole('heading', { name: '日报标题' })).not.toBeInTheDocument();

    expect(await screen.findByText('该计划不存在或现在无法读取。')).toBeInTheDocument();
    expect(history).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: '停用' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: '日报标题' })).not.toBeInTheDocument();
  });

  it('loads schedule run history when requested', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    vi.spyOn(portalApi, 'scheduleRuns').mockResolvedValue({ items: [{
      id: 'y1234567', schedule_id: schedule.id, schedule_version: 2, occurrence_key: 'occurrence-1', scheduled_at: schedule.next_run_at,
      coalesced_count: 0, status: 'completed', skip_reason: null, task_id: 'task-1', notification_events: ['completed'], observation: null,
      personal_rule: null, personal_rule_validation_status: 'not_bound', personal_rule_validated_at: null, personal_rule_revoked_at: null,
      observation_outcome: 'unknown', created_at: '2026-11-02T01:00:00Z', updated_at: '2026-11-02T01:05:00Z', finished_at: '2026-11-02T01:05:00Z',
    }], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '运行记录' }));
    expect(await screen.findByText(/已完成/)).toBeInTheDocument();
    expect(screen.getByText(/计划版本 2 · 任务 task-1/)).toBeInTheDocument();
  });

  it('loads later schedule run history pages with the returned cursor', async () => {
    const user = userEvent.setup();
    vi.spyOn(portalApi, 'goals').mockResolvedValue({ items: [], next_cursor: null });
    vi.spyOn(portalApi, 'schedules').mockResolvedValue({ items: [schedule], next_cursor: '' });
    const runs = vi.spyOn(portalApi, 'scheduleRuns')
      .mockResolvedValueOnce({ items: [{
        id: 'y1234567', schedule_id: schedule.id, schedule_version: 2, occurrence_key: 'occurrence-1', scheduled_at: schedule.next_run_at,
        coalesced_count: 0, status: 'completed', skip_reason: null, task_id: 'task-1', notification_events: ['completed'], observation: null,
        personal_rule: null, personal_rule_validation_status: 'not_bound', personal_rule_validated_at: null, personal_rule_revoked_at: null,
        observation_outcome: 'unknown', created_at: '2026-11-02T01:00:00Z', updated_at: '2026-11-02T01:05:00Z', finished_at: '2026-11-02T01:05:00Z',
      }], next_cursor: 'runs-next' })
      .mockResolvedValueOnce({ items: [{
        id: 'y2234567', schedule_id: schedule.id, schedule_version: 3, occurrence_key: 'occurrence-2', scheduled_at: schedule.next_run_at,
        coalesced_count: 0, status: 'failed', skip_reason: null, task_id: 'task-2', notification_events: ['failed'], observation: null,
        personal_rule: null, personal_rule_validation_status: 'not_bound', personal_rule_validated_at: null, personal_rule_revoked_at: null,
        observation_outcome: 'unknown', created_at: '2026-11-03T01:00:00Z', updated_at: '2026-11-03T01:05:00Z', finished_at: '2026-11-03T01:05:00Z',
      }], next_cursor: '' });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [] });
    mockAvailableModels();
    renderPage();

    await user.click(screen.getByRole('link', { name: '定时计划' }));
    await user.click(await screen.findByRole('button', { name: '运行记录' }));
    expect(await screen.findByText(/任务 task-1/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '加载更多运行记录' }));

    expect(await screen.findByText(/任务 task-2/)).toBeInTheDocument();
    expect(runs).toHaveBeenNthCalledWith(2, schedule.id, { cursor: 'runs-next' });
  });

  it('creates a supported wake-wait event trigger and lets the user dismiss its one-time secret', async () => {
    const user = userEvent.setup();
    const conversation: components['schemas']['Conversation'] = {
      id: 'c1234567', scope: 'personal', is_main: true, title: '部署对话', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    const createdTrigger: components['schemas']['EventTrigger'] = {
      id: 'e1234567', name: '部署完成', target_conversation_id: conversation.id, protocol: 'generic', event_types: ['release.published'], action: 'wake_wait',
      action_event_type: 'external_confirmation', instruction: '继续已有等待', allowed_tools: [], resource_ids: [], enabled: true,
      revision: 1, secret_version: 1, has_secret: true, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'eventTriggers').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'conversations').mockResolvedValue({ items: [conversation], next_cursor: null });
    const create = vi.spyOn(portalApi, 'createEventTrigger').mockResolvedValue({ trigger: createdTrigger, secret: 'one-time-secret-value' });
    renderPage('/goals?view=events');

    await user.click(await screen.findByRole('button', { name: '＋ 新建事件入口' }));
    await user.type(screen.getByLabelText('入口名称'), '部署完成');
    await user.clear(screen.getByLabelText(/事件类型筛选/));
    await user.type(screen.getByLabelText(/事件类型筛选/), 'release.published');
    expect(screen.getByLabelText(/唯一动作/)).toBeDisabled();
    expect(screen.getByLabelText(/唯一动作/)).toHaveValue('wake_wait');
    await user.click(screen.getByRole('button', { name: '创建入口' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith({
      name: '部署完成', target_conversation_id: conversation.id, protocol: 'generic', event_types: ['release.published'], action_event_type: 'external_confirmation',
      action: 'wake_wait', instruction: '匹配事件后，仅继续由签名载荷指定的现有等待。', allowed_tools: [], resource_ids: [],
    }));
    expect(await screen.findByText('one-time-secret-value')).toBeInTheDocument();
    expect(screen.getByText(`${window.location.origin}/hooks/e1234567`)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '我已保存，关闭' }));
    expect(screen.queryByText('one-time-secret-value')).not.toBeInTheDocument();
  });

  it('binds GitHub entries to repository_dispatch and does not allow other event types', async () => {
    const user = userEvent.setup();
    const conversation: components['schemas']['Conversation'] = {
      id: 'c1234567', scope: 'personal', is_main: true, title: '部署对话', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'eventTriggers').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'conversations').mockResolvedValue({ items: [conversation], next_cursor: null });
    const create = vi.spyOn(portalApi, 'createEventTrigger').mockResolvedValue({
      trigger: { id: 'e1234567', name: 'GitHub', target_conversation_id: conversation.id, protocol: 'github', event_types: ['repository_dispatch'], action: 'wake_wait',
        action_event_type: 'external_confirmation', instruction: '继续已有等待', allowed_tools: [], resource_ids: [], enabled: true,
        revision: 1, secret_version: 1, has_secret: true, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
      secret: 'github-one-time-secret',
    });
    renderPage('/goals?view=events');

    await user.click(await screen.findByRole('button', { name: '＋ 新建事件入口' }));
    await user.type(screen.getByLabelText('入口名称'), 'GitHub');
    await user.selectOptions(screen.getByLabelText(/来源协议/), 'github');
    expect(screen.getByLabelText(/事件类型筛选/)).toHaveValue('repository_dispatch');
    expect(screen.getByLabelText(/事件类型筛选/)).toBeDisabled();
    await user.click(screen.getByRole('button', { name: '创建入口' }));
    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      protocol: 'github', event_types: ['repository_dispatch'], target_conversation_id: conversation.id,
    })));
  });

  it('requires migrated unconfigured entries to bind a protocol before rotating or enabling', async () => {
    const user = userEvent.setup();
    const trigger: components['schemas']['EventTrigger'] = {
      id: 'e1234567', name: '旧入口', target_conversation_id: 'c1234567', protocol: 'unconfigured', event_types: ['release.published'], action: 'wake_wait',
      action_event_type: 'external_confirmation', instruction: '继续已有等待', allowed_tools: [], resource_ids: [], enabled: false,
      revision: 2, secret_version: 0, has_secret: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'eventTriggers').mockResolvedValue({ items: [trigger] });
    vi.spyOn(portalApi, 'conversations').mockResolvedValue({ items: [{
      id: 'c1234567', scope: 'personal', is_main: true, title: '部署对话', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    }], next_cursor: null });
    const update = vi.spyOn(portalApi, 'updateEventTrigger').mockResolvedValue({ ...trigger, protocol: 'generic', revision: 3 });
    renderPage('/goals?view=events');

    expect(await screen.findByText(/未配置（需重新绑定）/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '启用' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '轮换密钥' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: '编辑配置' }));
    expect(await screen.findByText('保存所选协议后，需重新轮换密钥才能启用。')).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText(/来源协议/), 'generic');
    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => expect(update).toHaveBeenCalledWith(trigger.id, expect.objectContaining({
      protocol: 'generic', expected_revision: trigger.revision,
    })));
  });

  it('shows only event delivery metadata and reveals a rotated secret once', async () => {
    const user = userEvent.setup();
    const trigger: components['schemas']['EventTrigger'] = {
      id: 'e1234567', name: '部署完成', target_conversation_id: 'c1234567', protocol: 'github', event_types: ['repository_dispatch'], action: 'wake_wait',
      action_event_type: 'external_confirmation', instruction: '继续已有等待', allowed_tools: [], resource_ids: [], enabled: true,
      revision: 4, secret_version: 2, has_secret: true, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'eventTriggers').mockResolvedValue({ items: [trigger] });
    vi.spyOn(portalApi, 'eventTriggerDeliveries').mockResolvedValue({ items: [{
      receipt_id: 'o1234567', event_type: 'repository_dispatch', status: 'dispatched', attempts: 1,
      received_at: '2026-12-01T00:01:00Z', updated_at: '2026-12-01T00:01:02Z', dispatched_at: '2026-12-01T00:01:02Z',
    }] });
    const action = vi.spyOn(portalApi, 'eventTriggerAction').mockResolvedValue({ trigger: { ...trigger, secret_version: 3 }, secret: 'rotated-one-time-secret' });
    renderPage('/goals?view=events');

    expect(await screen.findByRole('heading', { name: '部署完成' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '投递状态' }));
    expect(await screen.findByText(/repository_dispatch · 已发送到等待/)).toBeInTheDocument();
    expect(screen.queryByText(/原始正文|raw_body|payload contents/iu)).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '轮换密钥' }));
    await waitFor(() => expect(action).toHaveBeenCalledWith(trigger.id, { action: 'rotate_secret', expected_revision: 4 }));
    expect(await screen.findByText('rotated-one-time-secret')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '我已保存，关闭' }));
    expect(screen.queryByText('rotated-one-time-secret')).not.toBeInTheDocument();
  });

  it('creates an HTTPS web monitor with bounded-read guidance and shows uncheckable process reasons', async () => {
    const user = userEvent.setup();
    const conversation: components['schemas']['Conversation'] = {
      id: 'c1234567', scope: 'personal', is_main: true, title: '工作对话', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    const processMonitor: components['schemas']['Monitor'] = {
      id: 'n1234567', conversation_id: conversation.id, status: 'enabled',
      condition: { kind: 'process', process: { target: { kind: 'host', id: scheduleHost.id }, pid: 123, start_identity: 'boot-1', predicate: 'exits' } },
      policy: { mode: 'repeat', check_interval_seconds: 60, expires_at: '2026-12-10T00:00:00Z' },
      action: { kind: 'notify', conversation_id: conversation.id }, version: 3, generation: 1,
      last_observation: { outcome: 'uncheckable', reason: 'process_probe_unavailable', evidence: {}, checked_at: '2026-12-08T00:00:00Z' },
      created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'monitors').mockResolvedValue({ items: [processMonitor], next_cursor: null });
    vi.spyOn(portalApi, 'conversations').mockResolvedValue({ items: [conversation], next_cursor: null });
    vi.spyOn(portalApi, 'workspaces').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'hosts').mockResolvedValue({ items: [scheduleHost] });
    const observations = vi.spyOn(portalApi, 'monitorObservations').mockResolvedValue({ items: [
      { outcome: 'uncheckable', reason: 'process_probe_unavailable', evidence: {}, checked_at: '2026-12-08T00:00:00Z' },
    ] });
    const create = vi.spyOn(portalApi, 'createMonitor').mockResolvedValue({
      ...processMonitor, id: 'n7654321', condition: { kind: 'web', web: { url: 'https://status.example.test', text: 'ready', predicate: 'contains' } },
    });
    renderPage('/goals?view=monitors');

    expect(await screen.findByText(/暂时无法检查 ·/)).toBeInTheDocument();
    expect(screen.getAllByText(/进程检查能力尚未接入/).length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: '检查记录' }));
    expect(await screen.findAllByText(/进程检查能力尚未接入/)).toHaveLength(2);
    expect(observations).toHaveBeenCalledWith(processMonitor.id);
    expect(screen.queryByText('process_probe_unavailable')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '收起检查记录' }));
    await user.click(screen.getByRole('button', { name: '＋ 新建条件监控' }));
    const conditionSelect = await screen.findByLabelText('观察条件');
    await user.selectOptions(conditionSelect, 'process');
    expect(screen.getByText(/保存后检查会显示“不可检查”/)).toBeInTheDocument();
    await user.selectOptions(conditionSelect, 'web');
    expect(screen.getByText(/最多扫描 12 个页面、每页 1200 个字符/)).toBeInTheDocument();
    await user.clear(screen.getByLabelText('公开网页 HTTPS 地址'));
    await user.type(screen.getByLabelText('公开网页 HTTPS 地址'), 'http://status.example.test/health');
    await user.type(screen.getByLabelText('匹配文本'), 'ready');
    await user.click(screen.getByRole('button', { name: '创建监控' }));
    expect(await screen.findByText('网页条件只接受不含账号信息或片段的 HTTPS 地址。')).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();
    await user.clear(screen.getByLabelText('公开网页 HTTPS 地址'));
    await user.type(screen.getByLabelText('公开网页 HTTPS 地址'), 'https://status.example.test/health');
    await user.click(screen.getByRole('button', { name: '创建监控' }));

    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({
      conversation_id: conversation.id,
      condition: { kind: 'web', web: { url: 'https://status.example.test/health', text: 'ready', predicate: 'contains' } },
      policy: expect.objectContaining({ mode: 'once' }),
      action: { kind: 'notify', conversation_id: conversation.id },
    })));
  });

  it('uses the current monitor version when pausing, resuming, and stopping', async () => {
    const user = userEvent.setup();
    let currentMonitor: components['schemas']['Monitor'] = {
      id: 'n1234567', conversation_id: 'c1234567', status: 'enabled',
      condition: { kind: 'task', task: { task_id: 'q1234567', task_revision: 2, subject: 'task', expected_task_state: 'completed' } },
      policy: { mode: 'once', expires_at: '2026-12-10T00:00:00Z' },
      action: { kind: 'notify', conversation_id: 'c1234567' }, version: 2, generation: 1,
      created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    vi.spyOn(portalApi, 'monitors').mockImplementation(async () => ({ items: [currentMonitor], next_cursor: null }));
    const control = vi.spyOn(portalApi, 'monitorAction').mockImplementation(async (_id, request) => {
      currentMonitor = { ...currentMonitor, status: request.action === 'pause' ? 'paused' : request.action === 'resume' ? 'enabled' : 'stopped', version: currentMonitor.version + 1 };
      return currentMonitor;
    });
    renderPage('/goals?view=monitors');

    await user.click(await screen.findByRole('button', { name: '暂停' }));
    await waitFor(() => expect(control).toHaveBeenNthCalledWith(1, 'n1234567', { action: 'pause', expected_version: 2 }));
    await user.click(await screen.findByRole('button', { name: '继续' }));
    await waitFor(() => expect(control).toHaveBeenNthCalledWith(2, 'n1234567', { action: 'resume', expected_version: 3 }));
    await user.click(await screen.findByRole('button', { name: '停止' }));
    await waitFor(() => expect(control).toHaveBeenNthCalledWith(3, 'n1234567', { action: 'stop', expected_version: 4 }));
    expect(await screen.findByText('已停止')).toBeInTheDocument();
  });

  it('blocks a monitor control retry with a stale version until status is re-read', async () => {
    const user = userEvent.setup();
    let currentMonitor: components['schemas']['Monitor'] = {
      id: 'n1234567', conversation_id: 'c1234567', status: 'enabled',
      condition: { kind: 'task', task: { task_id: 'q1234567', task_revision: 2, subject: 'task', expected_task_state: 'completed' } },
      policy: { mode: 'once', expires_at: '2026-12-10T00:00:00Z' },
      action: { kind: 'notify', conversation_id: 'c1234567' }, version: 2, generation: 1,
      created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    };
    const monitors = vi.spyOn(portalApi, 'monitors').mockImplementation(async () => ({ items: [currentMonitor], next_cursor: null }));
    const control = vi.spyOn(portalApi, 'monitorAction').mockImplementation(async (_id, request) => {
      if (request.action === 'pause') {
        // The server changed state but the response was lost; repeating this action with
        // version 2 would be unsafe, so the client must read version 3 first.
        currentMonitor = { ...currentMonitor, status: 'paused', version: 3 };
        throw new TypeError('Failed to fetch');
      }
      currentMonitor = { ...currentMonitor, status: 'enabled', version: currentMonitor.version + 1 };
      return currentMonitor;
    });
    renderPage('/goals?view=monitors');

    await user.click(await screen.findByRole('button', { name: '暂停' }));
    expect(await screen.findByText('未能确认“暂停”是否已生效。请先重新读取状态，确认后再继续。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '暂停' })).toBeDisabled();
    expect(monitors).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '重新读取状态' }));
    expect(await screen.findByRole('button', { name: '继续' })).toBeInTheDocument();
    expect(screen.queryByText('未能确认“暂停”是否已生效。请先重新读取状态，确认后再继续。')).not.toBeInTheDocument();
    expect(monitors).toHaveBeenCalledTimes(2);
    expect(control).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '继续' }));
    await waitFor(() => expect(control).toHaveBeenNthCalledWith(2, 'n1234567', { action: 'resume', expected_version: 3 }));
  });
});
