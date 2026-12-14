import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { requestFetch } from '../api/client';
import { getOpenMausBotTaskTimeline, openMausBotTaskFeedQueryKey } from '../app/openmausbot-api';
import { OpenMausBotTaskFeed } from './BotTasks';

vi.mock('../api/client', async (load) => ({ ...await load<typeof import('../api/client')>(), requestFetch: vi.fn() }));

const userID = 'u1234567';
const botID = 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
const taskID = 'run/abc?d=1&e';
const at = '2026-12-14T03:00:00Z';
const item = {
  id: taskID, bot_id: botID, bot_name: '研究助手', source: 'wire_task', title: '核对发布记录',
  status: 'running', status_detail: 'working', updated_at: at,
};
const page = { items: [item], as_of: at, has_more: false, truncated: false, history_window_days: 7 };
const event = {
  kind: 'tool', title: '调用工具', tool_name: 'Read', outcome: 'ok', at, input_size: 0, output_size: 123,
  input: 'PRIVATE_INPUT', output: 'PRIVATE_OUTPUT',
};
const data = { bot_id: botID, task_id: taskID, linked: true, truncated: false, items: [event] };
const timelinePath = '/api/bot-tasks/timeline?bot_id=' + botID + '&task_id=run%2Fabc%3Fd%3D1%26e';

function setup(variant: 'page' | 'panel' = 'page', row: unknown = item, report?: unknown) {
  const timeline = vi.fn<() => Response>().mockImplementation(() => Response.json(data));
  vi.mocked(requestFetch).mockImplementation(async (url) => {
    if (url === timelinePath) return timeline();
    if (String(url).startsWith('/api/bot-tasks?')) return Response.json({ ...page, items: [row] });
    if (String(url).startsWith('/api/bots?')) return Response.json({ items: [] });
    if (report && String(url).endsWith('/delegated-tasks')) return Response.json(report);
    return new Response(null, { status: 404 });
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  const view = (id: string) => <MemoryRouter><QueryClientProvider client={client}>
    <OpenMausBotTaskFeed userID={id} variant={variant} />
  </QueryClientProvider></MemoryRouter>;
  const { rerender } = render(view(userID));
  const user = userEvent.setup();
  const open = async () => user.click(await screen.findByRole('button', { name: /核对发布记录/u }));
  return { client, user, open, timeline, changeAccount: () => rerender(view('u7654321')) };
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.resetAllMocks();
});

describe('任务执行过程', () => {
  it.each(['page', 'panel'] as const)('loads only the selected task on %s and preserves repeated tool calls in order', async (variant) => {
    const { user, open, timeline, client } = setup(variant);
    timeline.mockReturnValueOnce(Response.json({ ...data, truncated: true, items: [
      { kind: 'start', title: '任务开始' }, event, { ...event, outcome: 'failed', detail: '文件不可用', clipped: true },
      { kind: 'reply', title: 'Bot 回复', detail: '请确认文件位置。' },
    ] }));
    await screen.findByRole('button', { name: /核对发布记录/u });
    expect(timeline).not.toHaveBeenCalled();
    await open();
    const section = within(await screen.findByRole('region', { name: '执行过程' }));
    expect(await section.findByText('任务开始')).toBeInTheDocument();
    expect(section.getByText(/仅显示部分执行记录/u)).toBeInTheDocument();
    expect(section.getAllByRole('listitem')).toHaveLength(4);
    const filter = section.getByRole('button', { name: '仅看工具 · 2' });
    filter.focus();
    await user.keyboard('{Enter}');
    expect(filter).toHaveAttribute('aria-pressed', 'true');
    const calls = section.getAllByRole('listitem');
    expect(calls).toHaveLength(2);
    expect(calls[0]).toHaveTextContent(/Read.*成功/u);
    expect(calls[1]).toHaveTextContent(/Read.*失败.*已截断/u);
    const summary = calls[1]!.querySelector('summary')!;
    await user.tab(); // refresh
    await user.tab(); // first disclosure
    await user.tab();
    expect(summary).toHaveFocus();
    await user.click(summary);
    expect(section.getAllByText('输入片段 0 字节')[1]).toBeVisible();
    expect(section.getAllByText('输出片段 123 字节')[1]).toBeVisible();
    expect(section.getByText('文件不可用')).toBeVisible();
    expect(JSON.stringify(client.getQueriesData({ queryKey: ['openmausbot-task-timeline'] }))).not.toContain('PRIVATE');
    await user.click(section.getByRole('button', { name: '全部' }));
    expect(section.getByText('Bot 回复')).toBeVisible();
    await user.click(screen.getByRole('button', { name: '返回列表' }));
    expect(screen.getByRole('button', { name: /核对发布记录/u })).toHaveFocus();
    expect(screen.queryByRole('region', { name: '执行过程' })).toBeNull();
  });

  it('shows the latest entries and allows all earlier ones to be reached', async () => {
    const { user, open, timeline } = setup();
    timeline.mockReturnValueOnce(Response.json({ ...data, items: Array.from({ length: 63 }, (_, i) => ({
      kind: 'activity', title: `步骤 ${i}`,
    })) }));
    await open();
    expect(await screen.findByText('步骤 62')).toBeVisible();
    expect(screen.queryByText('步骤 0')).toBeNull();
    await user.click(screen.getByRole('button', { name: /查看更早/u }));
    expect(screen.getByText('步骤 0')).toBeVisible();
    expect(screen.getAllByRole('listitem')).toHaveLength(63);
    await user.click(screen.getByRole('button', { name: /仅看工具/u }));
    expect(screen.getByText('当前记录中没有工具调用。')).toBeVisible();
  });

  it('reports missing linkage independently of task-level events, empty records and outages', async () => {
    const { user, open, timeline } = setup();
    timeline.mockReturnValueOnce(Response.json({ ...data, linked: false, items: [{ kind: 'start', title: '已排队' }] }))
      .mockReturnValueOnce(Response.json({ ...data, items: [] }))
      .mockReturnValueOnce(Response.json({ error: { message: 'PRIVATE' } }, { status: 503 }));
    await open();
    expect(await screen.findByText(/未关联执行会话/u)).toBeVisible();
    expect(screen.getByText('已排队')).toBeVisible();
    const refresh = screen.getByRole('button', { name: '刷新执行过程' });
    await user.click(refresh);
    expect(await screen.findByText('暂无执行记录。')).toBeVisible();
    await user.click(refresh);
    expect(await screen.findByText(/暂时无法读取执行过程/u)).toBeVisible();
    expect(screen.queryByText(/PRIVATE/u)).toBeNull();
    await user.click(refresh);
    expect(await screen.findByText('Read')).toBeVisible();
  });

  it.each([
    () => Response.json({ error: { message: 'PRIVATE' } }, { status: 403 }),
    () => Response.json({ ...data, bot_id: 'other' }),
    () => Response.json({ ...data, task_id: 'other' }),
  ])('hides prior results and disables retry on denial or mismatched identity', async response => {
    const { user, open, timeline } = setup();
    await open();
    expect(await screen.findByText('Read')).toBeVisible();
    timeline.mockReturnValueOnce(response());
    await user.click(screen.getByRole('button', { name: '刷新执行过程' }));
    expect(await screen.findByText(/无权查看执行过程|记录与当前任务不匹配/u)).toBeVisible();
    expect(screen.queryByRole('button', { name: '刷新执行过程' })).toBeNull();
    expect(screen.queryByText(/Read|PRIVATE/u)).toBeNull();
  });

  it('drops the selected timeline when the account changes', async () => {
    const { open, changeAccount } = setup();
    await open();
    expect(await screen.findByText('Read')).toBeVisible();
    changeAccount();
    expect(screen.queryByText('Read')).toBeNull();
    expect(screen.queryByRole('article', { name: '任务详情' })).toBeNull();
  });

  it('does not infer success or failure when a tool has no receipt', async () => {
    const { open, timeline } = setup();
    timeline.mockReturnValueOnce(Response.json({ ...data, items: [{ kind: 'tool', title: '调用工具', tool_name: 'Read' }] }));
    await open();
    expect(await screen.findByText('结果未知')).toBeVisible();
    expect(screen.queryByText(/成功|失败/u)).toBeNull();
  });

  it('polls during execution and reads the terminal state once', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { open, client, timeline } = setup();
    await open();
    await screen.findByText('Read');
    timeline.mockReturnValueOnce(Response.json({ ...data, items: [event, event] }));
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(await screen.findByText('仅看工具 · 2')).toBeVisible();
    timeline.mockReturnValueOnce(Response.json({ ...data, items: [{ kind: 'finish', title: '任务已结束' }] }));
    client.setQueryData(openMausBotTaskFeedQueryKey(userID), {
      pages: [{ ...page, items: [{ ...item, status: 'ended', status_detail: 'completed' }] }], pageParams: [null],
    });
    await screen.findByText('任务已结束');
    await act(() => vi.advanceTimersByTimeAsync(15_000));
    expect(timeline).toHaveBeenCalledTimes(3);
  });

  it('keeps the delegation report and avoids duplicating the same ordered receipts', async () => {
    const main = 'bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb';
    const row = { ...item, source: 'handoff', main_bot_id: main, main_conversation_id: 'c1234567',
      delegation_id: 'handoff_123', status: 'ended', status_detail: 'done' };
    const report = { main_bot_id: main, conversation_id: row.main_conversation_id, truncated: false, as_of: at, items: [{
      delegation_id: row.delegation_id, parent_message_id: 'parent', title: item.title,
      collaborator_bot_id: botID, collaborator_name: item.bot_name, state: 'done', state_at: at, why: '',
      status_consistent: true, details_available: true, result_report: '发布记录已核对。', result_verified: false,
      can_stop: false, stop_unavailable_reason: 'no_guarded_active_turn_snapshot',
      evidence: [{ message_id: 'message', tool_name: 'Read', ok: true }], evidence_truncated: false,
    }] };
    const { open, user, timeline } = setup('page', row, report);
    await open();
    expect(await screen.findByText('发布记录已核对。')).toBeVisible();
    expect(await screen.findByText(/1 条回执可在上方/u)).toBeVisible();
    expect(screen.getAllByText(/Read/u)).toHaveLength(1);
    timeline.mockReturnValueOnce(Response.json({ ...data, items: [event, event] }));
    await user.click(screen.getByRole('button', { name: '刷新执行过程' }));
    await waitFor(() => expect(screen.getAllByText('Read')).toHaveLength(2));
    expect(screen.getByText('Read · 成功')).toBeVisible();
  });

  it.each([{ outcome: 'invalid' }, { input_size: -1 }, { at: 'invalid' }, { detail: {} }, { kind: 'invalid' }])(
    'rejects an invalid event %o', async overrides => {
      vi.mocked(requestFetch).mockResolvedValueOnce(Response.json({ ...data, items: [{ ...event, ...overrides }] }));
      await expect(getOpenMausBotTaskTimeline({ botID, taskID })).rejects.toMatchObject({ code: 'invalid_timeline' });
    });
});
