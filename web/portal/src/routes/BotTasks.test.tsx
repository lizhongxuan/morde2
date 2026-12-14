import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BotTasks } from './BotTasks';
import { listOpenMausBotTasks, listOpenMausBots } from '../app/openmausbot-api';
import type { OpenMausBotTaskPage } from '../app/openmausbot-api';
import { ApiError } from '../api/client';

vi.mock('../app/auth', () => ({ useAuth: () => ({ user: { id: 'u1234567', name: '测试用户' } }) }));
vi.mock('../app/openmausbot-api', () => ({
  listOpenMausBots: vi.fn(),
  listOpenMausBotTasks: vi.fn(),
  openMausBotTaskFeedQueryKey: (userID: string, botID = '') => ['openmausbot-task-feed', userID, botID || 'all'],
}));

const botA = { id: 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', name: '研究助手', description: '', state: 'active' as const };
const botB = { id: 'bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', name: '代码助手', description: '', state: 'active' as const };
const conversationID = '12345678-1234-4234-8234-123456789abc';
const feedPage: OpenMausBotTaskPage = {
  items: [
    { id: 'waiting_1', source: 'handoff', bot_id: botA.id, bot_name: botA.name, title: '整理调研资料',
      status: 'running', status_detail: 'waiting', updated_at: '2026-12-13T01:00:00Z',
      conversation_id: conversationID, waiting_on: { kind: 'person' }, why: '请确认优先侧重业务流程。' },
    { id: 'ended_1', source: 'routine_run', bot_id: botB.id, bot_name: botB.name, title: '夜间构建汇总',
      status: 'ended', status_detail: 'failed', updated_at: '2026-12-13T00:00:00Z', why: '构建退出码非零。',
      routine_id: 'routine_1', routine_run_id: 'run_1' },
    { id: 'unknown_1', source: 'wire_task', bot_id: botA.id, bot_name: botA.name, title: '归档的旧会话',
      status: 'unknown', status_detail: 'archived', updated_at: '2026-12-12T00:00:00Z' },
  ],
  next_cursor: null, has_more: false, as_of: '2026-12-13T01:01:00Z', history_window_days: 7, truncated: false,
};

function renderPage(client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } })) {
  return render(<MemoryRouter><QueryClientProvider client={client}><BotTasks /></QueryClientProvider></MemoryRouter>);
}

beforeEach(() => {
  vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA, botB] });
  vi.mocked(listOpenMausBotTasks).mockResolvedValue(feedPage);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('BotTasks', () => {
  it('matches the design counts without treating an unresolved record as ended', async () => {
    const user = userEvent.setup();
    const items = Array.from({ length: 10 }, (_, i) => {
      const template = feedPage.items[i < 6 ? 0 : i < 9 ? 1 : 2]!;
      const bot = [0, 1, 6].includes(i) ? botA : botB;
      return { ...template, id: String(i), title: `任务 ${i}`, bot_id: bot.id, bot_name: bot.name };
    });
    vi.mocked(listOpenMausBotTasks).mockImplementation(async ({ botID } = {}) => ({
      ...feedPage, items: items.filter(row => !botID || row.bot_id === botID),
    }));
    renderPage();
    const count = (name: string) => within(screen.getByRole('region', { name })).getAllByRole('listitem').length;
    await screen.findByText('任务 0');
    expect([count('运行中'), count('已结束')]).toEqual([6, 3]);
    expect(screen.getByText('1 条记录的结果待核实').closest('details')).not.toHaveAttribute('open');
    await user.selectOptions(screen.getByRole('combobox', { name: '按 Bot 筛选任务' }), botA.id);
    const row = await screen.findByRole('button', { name: /任务 0/u });
    expect([count('运行中'), count('已结束')]).toEqual([2, 1]);
    expect(screen.queryByText(/条记录的结果待核实/u)).toBeNull();
    await user.click(row);
    await user.click(screen.getByRole('button', { name: '返回列表' }));
    expect(screen.getByRole('button', { name: /任务 0/u })).toHaveFocus();
  });

  it('shows a compact account-wide list with running items first and only two visible status groups', async () => {
    renderPage();
    const list = await screen.findByLabelText('Bot 任务列表');
    await within(list).findByText('整理调研资料');
    const taskButtons = within(list).getAllByRole('button').filter((button) => button.closest('.bot-task-group li'));
    expect(taskButtons.map((button) => button.textContent)).toEqual([
      expect.stringContaining('整理调研资料'),
      expect.stringContaining('夜间构建汇总'),
    ]);
    expect(within(list).getByRole('heading', { name: '运行中' })).toBeInTheDocument();
    expect(within(list).getByRole('heading', { name: '已结束' })).toBeInTheDocument();
    expect(within(list).queryByRole('heading', { name: /等待|失败|已完成|历史/u })).not.toBeInTheDocument();
    expect(within(list).getByRole('region', { name: '运行中' }).querySelectorAll('li')).toHaveLength(1);
    expect(within(list).getByRole('region', { name: '已结束' }).querySelectorAll('li')).toHaveLength(1);
    expect(list.querySelectorAll('.bot-task-status')).toHaveLength(0);
    expect(within(list).queryByText('—')).not.toBeInTheDocument();
    expect(within(list).queryByText(/计划运行记录仅覆盖最近/u)).not.toBeInTheDocument();
    expect(listOpenMausBotTasks).toHaveBeenCalledWith({ botID: undefined, cursor: null, limit: 50 });
  });

  it('keeps the Bot selector beside the page heading and applies owner-scoped Bot filtering', async () => {
    const user = userEvent.setup();
    renderPage();
    const picker = await screen.findByRole('combobox', { name: '按 Bot 筛选任务' });
    expect(picker.closest('.bot-task-page-header')).toBeInTheDocument();
    await within(picker).findByRole('option', { name: '代码助手' });

    await user.selectOptions(picker, botB.id);
    await user.click(await screen.findByRole('button', { name: /夜间构建汇总/u }));
    expect(await screen.findByRole('heading', { name: '夜间构建汇总' })).toBeInTheDocument();
    expect(screen.getByText('计划运行记录仅覆盖最近 7 天。')).toBeInTheDocument();
    expect(screen.queryByText('整理调研资料')).not.toBeInTheDocument();
    expect(listOpenMausBotTasks).toHaveBeenCalledWith({ botID: botB.id, cursor: null, limit: 50 });
  });

  it('keeps all tasks available and retries only the Bot filter list when that read fails', async () => {
    vi.mocked(listOpenMausBots).mockRejectedValue(new Error('offline'));
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole('button', { name: /整理调研资料/u })).toBeInTheDocument();
    const picker = await screen.findByRole('combobox', { name: '按 Bot 筛选任务' });
    expect(picker).toBeDisabled();
    expect(await screen.findByRole('alert')).toHaveTextContent('仍可查看全部任务');
    expect(listOpenMausBotTasks).toHaveBeenCalledTimes(1);

    vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA, botB] });
    await user.click(screen.getByRole('button', { name: '重试 Bot 列表' }));
    expect(await within(picker).findByRole('option', { name: '代码助手' })).toBeInTheDocument();
    expect(picker).toBeEnabled();
    expect(listOpenMausBots).toHaveBeenCalledTimes(2);
    expect(listOpenMausBotTasks).toHaveBeenCalledTimes(1);
  });

  it('keeps the last Bot filter options usable when refreshing the Bot list fails', async () => {
    vi.mocked(listOpenMausBots).mockRejectedValue(new Error('offline'));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    client.setQueryData(['openmausbot-bots', 'u1234567'], { items: [botA, botB] });
    renderPage(client);

    const picker = await screen.findByRole('combobox', { name: '按 Bot 筛选任务' });
    expect(await screen.findByRole('alert')).toHaveTextContent('仍显示上次读取的选项');
    expect(picker).toBeEnabled();
    expect(within(picker).getByRole('option', { name: '研究助手' })).toBeInTheDocument();
  });

  it('hides cached Bot options and removes the retry action after access is denied', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    client.setQueryData(['openmausbot-bots', 'u1234567'], { items: [botA, botB] });
    vi.mocked(listOpenMausBots).mockRejectedValueOnce(new ApiError({ code: 'forbidden', status: 403, message: 'private diagnostic' }));
    renderPage(client);

    const picker = await screen.findByRole('combobox', { name: '按 Bot 筛选任务' });
    expect(await screen.findByRole('button', { name: /整理调研资料/u })).toBeInTheDocument();
    expect(picker).toBeDisabled();
    expect(within(picker).queryByRole('option', { name: '研究助手' })).not.toBeInTheDocument();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('当前账号无权读取 Bot 列表');
    expect(alert).toHaveTextContent('仍可查看全部任务');
    expect(alert).not.toHaveTextContent('private diagnostic');
    expect(within(alert).queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows waiting reasons and links only to a mapped conversation', async () => {
    renderPage();
    await userEvent.setup().click(await screen.findByRole('button', { name: /整理调研资料/u }));
    expect(screen.getByText('等待你处理。此任务仍未结束。')).toBeInTheDocument();
    expect(screen.getByText('请确认优先侧重业务流程。')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '打开关联对话' })).toHaveAttribute(
      'href', `/assistant?bot=${botA.id}&conversation=${conversationID}`,
    );
  });

  it('keeps unknown results explicit in details while the list uses only running and ended states', async () => {
    const user = userEvent.setup();
    renderPage();
    await screen.findByRole('button', { name: /整理调研资料/u });

    await user.click(screen.getByText('1 条记录的结果待核实'));
    await user.click(screen.getByRole('button', { name: /归档的旧会话/u }));
    expect(screen.getByText('当前没有可确认的执行结果，请稍后查看。')).toBeInTheDocument();
    expect(within(screen.getByLabelText('任务详情')).queryByText('已结束')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '返回列表' }));
    expect(screen.queryByRole('link', { name: '打开关联对话' })).not.toBeInTheDocument();

    await user.selectOptions(screen.getByRole('combobox', { name: '按 Bot 筛选任务' }), botB.id);
    await user.click(await screen.findByRole('button', { name: /夜间构建汇总/u }));
    await screen.findByRole('heading', { name: '夜间构建汇总' });
    expect(screen.getByText('执行失败')).toBeInTheDocument();
    expect(screen.getByText('构建退出码非零。')).toBeInTheDocument();
    expect(screen.getByText('运行已结束，结果尚未核验。')).toBeInTheDocument();
  });

  it('explains task-list read failures and warns when visible statuses are stale', async () => {
    vi.mocked(listOpenMausBotTasks).mockRejectedValue(new TypeError('Failed to fetch'));
    renderPage();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法读取任务列表。网络连接失败，请检查网络。');
    expect(within(alert).getByRole('button', { name: '重试读取' })).toBeEnabled();
  });

  it('does not offer a retry for a task endpoint missing from the current server version', async () => {
    vi.mocked(listOpenMausBotTasks).mockRejectedValue(new ApiError({ code: 'not_found', status: 404, message: 'not found' }));
    renderPage();

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('当前服务端版本暂不支持任务列表，请联系管理员确认服务版本。');
    expect(within(alert).queryByRole('button')).not.toBeInTheDocument();
  });

  it('explains service outages without showing internal server diagnostics', async () => {
    vi.mocked(listOpenMausBotTasks).mockRejectedValue(new ApiError({ code: 'internal', status: 503, message: 'internal diagnostic' }));
    renderPage();

    const alert = await screen.findByRole('alert');
    expect(alert.querySelector('p')).toHaveTextContent('无法读取任务列表。服务暂时不可用。');
    expect(alert).not.toHaveTextContent('internal diagnostic');
    expect(within(alert).getByRole('button', { name: '重试读取' })).toBeEnabled();
  });

  it('hides cached task data and retry after the task endpoint denies access', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    client.setQueryData(['openmausbot-task-feed', 'u1234567', 'all'], { pages: [feedPage], pageParams: [null] });
    vi.mocked(listOpenMausBotTasks).mockRejectedValueOnce(new ApiError({ code: 'forbidden', status: 403, message: 'private diagnostic' }));
    renderPage(client);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('当前账号无权读取任务，请联系管理员。');
    expect(alert).not.toHaveTextContent('private diagnostic');
    expect(within(alert).queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByText('整理调研资料')).not.toBeInTheDocument();
    expect(screen.queryByText('夜间构建汇总')).not.toBeInTheDocument();
  });

  it('disables the task retry while the list is reloading', async () => {
    let finishRetry: (() => void) | undefined;
    vi.mocked(listOpenMausBotTasks)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockImplementationOnce(() => new Promise((resolve) => { finishRetry = () => resolve(feedPage); }));
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '重试读取' }));
    expect(await screen.findByRole('status')).toHaveTextContent('正在重试读取任务');
    finishRetry?.();
    expect(await screen.findByRole('button', { name: /整理调研资料/u })).toBeInTheDocument();
  });

  it('shows the task-list error without a redundant Bot-filter error when both reads fail', async () => {
    vi.mocked(listOpenMausBots).mockRejectedValue(new TypeError('Failed to fetch'));
    vi.mocked(listOpenMausBotTasks).mockRejectedValue(new TypeError('Failed to fetch'));
    renderPage();

    expect(await screen.findByText('无法读取任务列表。网络连接失败，请检查网络。')).toBeInTheDocument();
    expect(screen.queryByText(/Bot 筛选列表/u)).not.toBeInTheDocument();
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('marks cached task rows as potentially out of date after a refresh failure', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    client.setQueryData(['openmausbot-task-feed', 'u1234567', 'all'], {
      pages: [feedPage], pageParams: [null],
    });
    vi.mocked(listOpenMausBotTasks).mockRejectedValue(new TypeError('Failed to fetch'));
    renderPage(client);
    expect(await screen.findByRole('alert')).toHaveTextContent('仍显示上次成功读取的数据，状态可能已变化');
    expect(screen.getByRole('button', { name: /整理调研资料/u })).toBeInTheDocument();
  });
});

