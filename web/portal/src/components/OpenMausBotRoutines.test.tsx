import { IDBFactory } from 'fake-indexeddb';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { OpenMausBotRoutines } from './OpenMausBotRoutines';
import { openMausBotRoutineLedger } from '../app/openmausbot-routine-ledger';

vi.mock('../app/openmausbot-api', () => ({
  createOpenMausBotRoutine: vi.fn(),
  listOpenMausBots: vi.fn(),
  listOpenMausBotRoutines: vi.fn(),
  openMausBotTaskFeedQueryKey: (userID: string, botID = '') => ['openmausbot-task-feed', userID, botID || 'all'],
  runOpenMausBotRoutine: vi.fn(),
  setOpenMausBotRoutineEnabled: vi.fn(),
}));

import { createOpenMausBotRoutine, listOpenMausBotRoutines, listOpenMausBots, runOpenMausBotRoutine, setOpenMausBotRoutineEnabled } from '../app/openmausbot-api';

const botA = { id: 'bot_0123456789abcdef0123456789abcdef', name: '主 Bot', description: '', state: 'active' as const };
const botB = { id: 'bot_fedcba9876543210fedcba9876543210', name: '另一个 Bot', description: '', state: 'active' as const };
const pageA = {
  bot_id: botA.id, as_of: '2026-12-13T03:00:00Z', truncated: false,
  items: [{ id: 'routine_a', name: '每天整理', enabled: true, schedule_type: 'daily' as const, next_run_at: '2026-12-14T01:00:00Z', updated_at: '2026-12-12T01:00:00Z',
    last_runs: [{ id: 'run_a', status: 'completed' as const, scheduled_at: '2026-12-13T01:00:00Z', started_at: '2026-12-13T01:00:01Z', finished_at: '2026-12-13T01:01:00Z' }] }],
};

function renderPanel(client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } })) {
  return render(<MemoryRouter><QueryClientProvider client={client}><OpenMausBotRoutines userID="u1234567" /></QueryClientProvider></MemoryRouter>);
}

beforeEach(() => {
  vi.stubGlobal('indexedDB', new IDBFactory());
  vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA, botB] });
  vi.mocked(listOpenMausBotRoutines).mockImplementation(async (botID) => botID === botA.id
    ? pageA
    : { bot_id: botB.id, as_of: '2026-12-13T03:00:00Z', truncated: false, items: [] });
  vi.mocked(createOpenMausBotRoutine).mockResolvedValue(pageA.items[0]!);
  vi.mocked(runOpenMausBotRoutine).mockResolvedValue({ bot_id: botA.id, routine_id: pageA.items[0]!.id,
    run: { id: 'run_new', status: 'queued', scheduled_at: '2026-12-13T03:00:00Z' } });
});

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('OpenMausBot routines panel', () => {
  it('shows upstream routines separately from chat with compact create and run actions', async () => {
    renderPanel();
    expect(await screen.findByText('每天整理')).toBeInTheDocument();
    expect(screen.getByText('已结束')).toBeInTheDocument();
    expect(screen.getByText(/下次运行/)).toBeInTheDocument();
    expect(screen.getByText('此 Bot 暂无定时计划。')).toBeInTheDocument();
    expect(screen.getByText(/运行记录统一显示在任务列表/u)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '暂停 每天整理' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '立即运行' })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: '新建计划' })).toBeEnabled());
    expect(listOpenMausBotRoutines).toHaveBeenCalledWith(botA.id);
    expect(listOpenMausBotRoutines).toHaveBeenCalledWith(botB.id);
  });

  it('creates a routine with one selected Bot and a daily schedule, then refreshes its list', async () => {
    renderPanel();
    const newPlan = await screen.findByRole('button', { name: '新建计划' });
    await waitFor(() => expect(newPlan).toBeEnabled());
    fireEvent.click(newPlan);
    fireEvent.change(screen.getByLabelText('计划名称'), { target: { value: '新建整理计划' } });
    fireEvent.change(screen.getByLabelText('执行内容'), { target: { value: '整理当天待办并汇总重点' } });
    fireEvent.change(screen.getByLabelText(/执行时间/u), { target: { value: '10:30' } });
    fireEvent.click(screen.getByRole('button', { name: '创建计划' }));

    await waitFor(() => expect(createOpenMausBotRoutine).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, name: '新建整理计划', prompt: '整理当天待办并汇总重点',
      schedule: { type: 'daily', time: '10:30', weekdays: [0, 1, 2, 3, 4, 5, 6] },
    })));
    expect(vi.mocked(createOpenMausBotRoutine).mock.calls[0]?.[0].requestID).toMatch(/^[0-9a-f-]{36}$/i);
    expect(await screen.findByText('计划已创建。')).toBeInTheDocument();
    await waitFor(() => expect(listOpenMausBotRoutines).toHaveBeenCalledTimes(3));
  });

  it('keeps local request-store diagnostics out of the user-facing error', async () => {
    vi.spyOn(openMausBotRoutineLedger, 'begin').mockRejectedValueOnce(
      new Error('IndexedDB error at /Users/private/Morde data; api_key=secret-value'),
    );
    renderPanel();
    const newPlan = await screen.findByRole('button', { name: '新建计划' });
    await waitFor(() => expect(newPlan).toBeEnabled());
    fireEvent.click(newPlan);
    fireEvent.change(screen.getByLabelText('计划名称'), { target: { value: '安全文案' } });
    fireEvent.change(screen.getByLabelText('执行内容'), { target: { value: '执行合成验证' } });
    fireEvent.click(screen.getByRole('button', { name: '创建计划' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法保存本机请求状态，计划尚未提交。');
    expect(alert).not.toHaveTextContent('/Users/private');
    expect(alert).not.toHaveTextContent('secret-value');
    expect(createOpenMausBotRoutine).not.toHaveBeenCalled();
  });

  it('retries an uncertain create with the same durable request ID and payload', async () => {
    vi.mocked(createOpenMausBotRoutine).mockRejectedValueOnce(new TypeError('offline')).mockResolvedValueOnce(pageA.items[0]!);
    renderPanel();
    const newPlan = await screen.findByRole('button', { name: '新建计划' });
    await waitFor(() => expect(newPlan).toBeEnabled());
    fireEvent.click(newPlan);
    fireEvent.change(screen.getByLabelText('计划名称'), { target: { value: '恢复计划' } });
    fireEvent.change(screen.getByLabelText('执行内容'), { target: { value: '执行合成验证' } });
    fireEvent.click(screen.getByRole('button', { name: '创建计划' }));

    const retry = await screen.findByRole('button', { name: '使用同一请求重试' });
    const original = vi.mocked(createOpenMausBotRoutine).mock.calls[0]?.[0];
    expect(screen.getByRole('alert', { name: '待核对的计划操作' })).toHaveTextContent('创建「恢复计划」');
    expect(screen.getByRole('button', { name: '新建计划' })).toBeDisabled();
    fireEvent.click(retry);

    await waitFor(() => expect(createOpenMausBotRoutine).toHaveBeenCalledTimes(2));
    expect(vi.mocked(createOpenMausBotRoutine).mock.calls[1]?.[0]).toEqual(original);
    expect(await screen.findByText('计划已创建。')).toBeInTheDocument();
    expect(screen.queryByRole('alert', { name: '待核对的计划操作' })).not.toBeInTheDocument();
  });

  it('starts one run using the observed routine version and points results to the task list', async () => {
    renderPanel();
    const runNow = await screen.findByRole('button', { name: '立即运行' });
    await waitFor(() => expect(runNow).toBeEnabled());
    fireEvent.click(runNow);

    await waitFor(() => expect(runOpenMausBotRoutine).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, routineID: 'routine_a', expectedUpdatedAt: Date.parse(pageA.items[0]!.updated_at),
    })));
    expect(vi.mocked(runOpenMausBotRoutine).mock.calls[0]?.[0].requestID).toMatch(/^[0-9a-f-]{36}$/i);
    expect(await screen.findByText('运行已受理；执行记录会出现在任务页。')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: '打开任务列表' })).toHaveAttribute('href', '/bot-tasks');
  });

  it('pauses a routine using its observed version and updates the scoped status', async () => {
    vi.mocked(setOpenMausBotRoutineEnabled).mockResolvedValue({ bot_id: botA.id, id: pageA.items[0]!.id, enabled: false,
      next_run_at: null, updated_at: Date.parse('2026-12-13T03:01:00Z') });
    renderPanel();
    fireEvent.click(await screen.findByRole('button', { name: '暂停 每天整理' }));

    await waitFor(() => expect(setOpenMausBotRoutineEnabled).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, routineID: pageA.items[0]!.id, enabled: false,
      expectedUpdatedAt: Date.parse(pageA.items[0]!.updated_at),
    }), expect.anything()));
    expect(await screen.findByText('已停用')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '启用 每天整理' })).toBeInTheDocument();
    expect(await screen.findByText('计划状态已保存。')).toBeInTheDocument();
  });

  it('refreshes the plan after a version conflict and reports that it needs review', async () => {
    vi.mocked(setOpenMausBotRoutineEnabled).mockRejectedValue(new Error('conflict'));
    renderPanel();
    fireEvent.click(await screen.findByRole('button', { name: '暂停 每天整理' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('计划状态没有确认');
    await waitFor(() => expect(listOpenMausBotRoutines).toHaveBeenCalledTimes(3));
  });

  it('does not show data returned for another Bot', async () => {
    vi.mocked(listOpenMausBotRoutines).mockImplementation(async (botID) => botID === botA.id
      ? { ...pageA, bot_id: botB.id, items: [{ ...pageA.items[0]!, name: '越权计划' }] }
      : { bot_id: botB.id, as_of: '2026-12-13T03:00:00Z', truncated: false, items: [] });
    renderPanel();
    expect(await screen.findByText('计划数据与当前 Bot 不匹配，已停用显示。')).toBeInTheDocument();
    expect(screen.queryByText('越权计划')).not.toBeInTheDocument();
  });

  it('retries only the Bot list in place when Bot discovery fails', async () => {
    vi.mocked(listOpenMausBots).mockRejectedValue(new Error('offline'));
    renderPanel();

    expect(await screen.findByRole('alert')).toHaveTextContent('无法读取 Bot 列表');
    expect(listOpenMausBotRoutines).not.toHaveBeenCalled();
    vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA] });
    fireEvent.click(screen.getByRole('button', { name: '重试读取 Bot 列表' }));

    expect(await screen.findByText('每天整理')).toBeInTheDocument();
    expect(listOpenMausBots).toHaveBeenCalledTimes(2);
    expect(listOpenMausBotRoutines).toHaveBeenCalledTimes(1);
    expect(listOpenMausBotRoutines).toHaveBeenCalledWith(botA.id);
  });

  it('retries only the failed Bot plan and keeps other plans available', async () => {
    let failBotA = true;
    vi.mocked(listOpenMausBotRoutines).mockImplementation(async (botID) => {
      if (botID === botA.id && failBotA) { failBotA = false; throw new Error('offline'); }
      return botID === botA.id ? pageA : { bot_id: botB.id, as_of: '2026-12-13T03:00:00Z', truncated: false, items: [] };
    });
    renderPanel();

    expect(await screen.findByRole('alert')).toHaveTextContent('无法读取此 Bot 的定时计划');
    expect(await screen.findByText('此 Bot 暂无定时计划。')).toBeInTheDocument();
    failBotA = false;
    fireEvent.click(screen.getByRole('button', { name: '重试读取 主 Bot 的计划' }));

    expect(await screen.findByRole('button', { name: '暂停 每天整理' })).toBeInTheDocument();
    expect(vi.mocked(listOpenMausBotRoutines).mock.calls.filter(([id]) => id === botA.id)).toHaveLength(2);
    expect(vi.mocked(listOpenMausBotRoutines).mock.calls.filter(([id]) => id === botB.id)).toHaveLength(1);
  });

  it('keeps the last plan visible and offers a scoped retry after a refresh failure', async () => {
    let failBotA = true;
    vi.mocked(listOpenMausBotRoutines).mockImplementation(async (botID) => {
      if (botID === botA.id && failBotA) { failBotA = false; throw new Error('offline'); }
      return botID === botA.id ? pageA : { bot_id: botB.id, as_of: '2026-12-13T03:00:00Z', truncated: false, items: [] };
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    client.setQueryData(['openmausbot-routines', 'u1234567', botA.id], pageA);
    renderPanel(client);

    expect(await screen.findByRole('alert')).toHaveTextContent('仍显示最近一次读取的计划');
    expect(screen.getByRole('button', { name: '暂停 每天整理' })).toBeInTheDocument();
    failBotA = false;
    fireEvent.click(screen.getByRole('button', { name: '重试读取 主 Bot 的计划' }));

    await waitFor(() => expect(vi.mocked(listOpenMausBotRoutines).mock.calls.filter(([id]) => id === botA.id)).toHaveLength(2));
    expect(vi.mocked(listOpenMausBotRoutines).mock.calls.filter(([id]) => id === botB.id)).toHaveLength(1);
    expect(await screen.findByRole('button', { name: '暂停 每天整理' })).toBeInTheDocument();
  });
});
