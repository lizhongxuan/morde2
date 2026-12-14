import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { components } from '../api/schema';
import { portalApi } from '../app/api';
import { ToastNoticeCenter, ToastProvider } from '../app/toast';
import { Notifications } from './Notifications';

const timestamp = '2026-10-22T08:00:00.000Z';
const unread: components['schemas']['Notification'] = { id: 'n1234567', kind: 'waiting_user', task_id: 'q1234567', event_sequence: 4, summary: '需要补充任务信息。', redacted: false, actionable: true, created_at: timestamp, read_at: null };
const read: components['schemas']['Notification'] = { ...unread, read_at: timestamp };
const secondPageRead: components['schemas']['Notification'] = { ...read, id: 'n7654321', task_id: 'q7654321', summary: '第二页通知。' };

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}><ToastProvider><ToastNoticeCenter autoOpenErrors overlay /><MemoryRouter><Notifications /></MemoryRouter></ToastProvider></QueryClientProvider>);
}

describe('Notifications', () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks(); });

  it('shows historical notifications without a dead task link', async () => {
    vi.spyOn(portalApi, 'notifications').mockResolvedValueOnce({ items: [unread], next_cursor: null }).mockResolvedValue({ items: [read], next_cursor: null });
    const markRead = vi.spyOn(portalApi, 'markNotificationRead').mockResolvedValue(undefined);
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByText('需要补充任务信息。')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: '打开任务详情' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '标记已读' }));

    await waitFor(() => expect(markRead).toHaveBeenCalledWith(unread.id));
    expect(await screen.findByText('已读')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '标记已读' })).not.toBeInTheDocument();
  });

  it('labels source notifications for monitor and Bot routine runs', async () => {
    const monitor: components['schemas']['Notification'] = {
      id: 'n2234567', kind: 'monitor_satisfied', task_id: null, event_sequence: 0,
      source_kind: 'monitor', source_id: 'n3234567', source_version: 2,
      summary: '条件监控已满足', redacted: false, actionable: false, created_at: timestamp, read_at: null,
    };
    const routine: components['schemas']['Notification'] = {
      id: 'n4234567', kind: 'routine_run_completed', task_id: null, event_sequence: 0,
      source_kind: 'openmausbot_routine_run', source_id: 'bot_00000000000000000000000000000001_aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
      source_version: 1, summary: 'Bot 计划已完成', redacted: false, actionable: false, created_at: timestamp, read_at: null,
    };
    vi.spyOn(portalApi, 'notifications').mockResolvedValue({ items: [routine, monitor], next_cursor: null });
    renderPage();

    expect(await screen.findByText('Bot 计划已完成', { selector: '.status' })).toBeInTheDocument();
    expect(screen.getByText('Bot 计划已完成', { selector: '.notification-card p' })).toBeInTheDocument();
    expect(screen.getByText('Bot 计划已完成', { selector: '.status' })).toBeInTheDocument();
    expect(screen.getByText('条件监控已满足', { selector: '.status' })).toBeInTheDocument();
  });

  it('keeps a mark-read failure on its notification and allows an in-place retry', async () => {
    let rows = [unread];
    vi.spyOn(portalApi, 'notifications').mockImplementation(async () => ({ items: [...rows], next_cursor: null }));
    const markRead = vi.spyOn(portalApi, 'markNotificationRead')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockImplementation(async (id) => {
        rows = rows.map((item) => item.id === id ? { ...item, read_at: timestamp } : item);
        return undefined;
      });
    const user = userEvent.setup();
    renderPage();

    const summary = await screen.findByText(unread.summary!);
    const card = summary.closest<HTMLElement>('.notification-card')!;
    await user.click(within(card).getByRole('button', { name: '标记已读' }));

    const notice = await within(card).findByRole('alert');
    expect(notice).toHaveTextContent('未能确认这条通知是否已标记为已读');
    expect(notice.closest('.error-notice-overlay')).not.toBeInTheDocument();
    await user.click(within(notice).getByRole('button', { name: '重试标记已读' }));

    await waitFor(() => expect(markRead).toHaveBeenCalledTimes(2));
    expect(markRead).toHaveBeenNthCalledWith(1, unread.id);
    expect(markRead).toHaveBeenNthCalledWith(2, unread.id);
    expect(await within(card).findByText('已读')).toBeInTheDocument();
    expect(within(card).queryByRole('alert')).not.toBeInTheDocument();
  });

  it('hides content when the server redacts it', async () => {
    vi.spyOn(portalApi, 'notifications').mockResolvedValue({ items: [{ ...unread, redacted: true, summary: null, actionable: false }], next_cursor: null });
    renderPage();
    expect(await screen.findByText('相关内容因当前权限而隐藏。')).toBeInTheDocument();
    expect(screen.queryByText('关联请求已处理、已失效或当前不可访问。')).not.toBeInTheDocument();
    expect(screen.queryByText(unread.summary!)).not.toBeInTheDocument();
  });

  it('keeps notification content hidden after a permission error and retries loading', async () => {
    const list = vi.spyOn(portalApi, 'notifications')
      .mockRejectedValueOnce(Object.assign(new Error('当前账号无权读取通知'), { status: 403 }))
      .mockResolvedValue({ items: [unread], next_cursor: null });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('当前账号无权读取通知');
    expect(screen.queryByText(unread.summary!)).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText(unread.summary!)).toBeInTheDocument();
    expect(list).toHaveBeenCalledTimes(2);
  });

  it('keeps the initial list recoverable after a network error', async () => {
    const list = vi.spyOn(portalApi, 'notifications')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [unread], next_cursor: null });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('网络异常，通知暂时无法读取。');
    const pageAlert = screen.getAllByRole('alert').find((alert) => alert.closest('.design-panel'));
    expect(pageAlert).toHaveTextContent('网络异常，通知暂时无法读取。');
    expect(pageAlert?.closest('.error-notice-overlay')).not.toBeInTheDocument();
    await user.click(within(pageAlert!).getByRole('button', { name: '重试' }));

    expect(await screen.findByText(unread.summary!)).toBeInTheDocument();
    expect(list).toHaveBeenCalledTimes(2);
  });

  it('filters unread notifications through the API', async () => {
    const list = vi.spyOn(portalApi, 'notifications').mockResolvedValue({ items: [unread], next_cursor: null });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByText('需要补充任务信息。')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '未读' }));
    await waitFor(() => expect(list).toHaveBeenLastCalledWith(undefined, true));
    expect(screen.getByRole('button', { name: '未读' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('paginates loaded notifications and keeps mark-read actions on the selected page', async () => {
    const secondUnread = { ...unread, id: 'n7654321', task_id: 'q7654321', summary: '第二页未读通知。' };
    let rows = [unread, secondUnread];
    vi.spyOn(portalApi, 'notifications').mockImplementation(async () => ({ items: [...rows], next_cursor: null }));
    vi.spyOn(portalApi, 'markNotificationRead').mockImplementation(async (id) => {
      rows = rows.map((item) => item.id === id ? { ...item, read_at: timestamp } : item);
      return undefined;
    });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByText('需要补充任务信息。')).toBeInTheDocument();
    const pagination = screen.getByRole('navigation', { name: '通知列表分页' });
    const firstRow = screen.getByText('需要补充任务信息。').closest<HTMLElement>('.screen-pagination__item')!;
    const secondRow = screen.getByText('第二页未读通知。').closest<HTMLElement>('.screen-pagination__item')!;
    expect(firstRow).not.toHaveAttribute('hidden');
    expect(secondRow).toHaveAttribute('hidden');

    await user.click(within(pagination).getByRole('button', { name: '下一页' }));
    expect(firstRow).toHaveAttribute('hidden');
    expect(secondRow).not.toHaveAttribute('hidden');
    await user.click(within(secondRow).getByRole('button', { name: '标记已读' }));

    await waitFor(() => expect(within(secondRow).getByText('已读')).toBeInTheDocument());
    expect(within(secondRow).queryByRole('button', { name: '标记已读' })).not.toBeInTheDocument();
    expect(screen.getByRole('navigation', { name: '通知列表分页' })).toBeInTheDocument();
  });

  it('keeps loaded notifications visible when loading another page fails', async () => {
    vi.spyOn(portalApi, 'notifications')
      .mockResolvedValueOnce({ items: [unread], next_cursor: 'next' })
      .mockRejectedValueOnce(new Error('网络暂不可用'))
      .mockResolvedValueOnce({ items: [secondPageRead], next_cursor: null });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByText('需要补充任务信息。')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '加载更多通知' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('加载更多通知失败');
    expect(screen.getByText('需要补充任务信息。')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText('已读')).toBeInTheDocument();
  });

  it('keeps loaded notifications and retries transient pagination failures inline', async () => {
    vi.spyOn(portalApi, 'notifications')
      .mockResolvedValueOnce({ items: [unread], next_cursor: 'next' })
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ items: [secondPageRead], next_cursor: null });
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByText(unread.summary!)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '加载更多通知' }));
    const notice = await screen.findByRole('alert');
    expect(notice).toHaveTextContent('加载更多通知失败：网络连接异常。');
    expect(notice.closest('.error-notice-overlay')).not.toBeInTheDocument();
    expect(notice.closest('.design-panel')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '加载更多通知' })).not.toBeInTheDocument();
    expect(screen.getByText(unread.summary!)).toBeInTheDocument();
    await user.click(within(notice).getByRole('button', { name: '重试' }));
    expect(await screen.findByText('第二页通知。')).toBeInTheDocument();
  });
});
