import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { listOpenMausBotPendingRequests, getOpenMausBotConversationRequest, respondOpenMausBotConversationRequest } from '../app/openmausbot-api';
import { BotInbox } from './BotInbox';

vi.mock('../app/openmausbot-api', () => ({
  listOpenMausBotPendingRequests: vi.fn(),
  getOpenMausBotConversationRequest: vi.fn(),
  respondOpenMausBotConversationRequest: vi.fn(),
}));
vi.mock('../app/openmausbot-request-action-ledger', () => ({
  openMausBotRequestActionLedger: { read: async () => null },
}));

const item = {
  revision: 'a'.repeat(64), bot_id: 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', bot_name: '研究助手', conversation_id: 'c1234567',
  request_id: 'r1234567', message_id: 'm1234567', title: '读取资料', summary: '仅访问选中的工作区',
  tool: 'read_file', options: ['Allow', 'Deny'], kind: 'permission' as const, at: '2026-12-14T10:00:00Z',
};
const page = { items: [item], as_of: item.at, pending_count: 1, next_cursor: '', has_more: false };
const list = vi.mocked(listOpenMausBotPendingRequests);
function show() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  render(<MemoryRouter><QueryClientProvider client={client}><BotInbox userID="u1234567" /></QueryClientProvider></MemoryRouter>);
}
afterEach(() => { cleanup(); vi.resetAllMocks(); });

describe('Bot 待处理', () => {
  it('deduplicates overlapping pages by Bot, conversation and request, preserving the original cursor', async () => {
    const user = userEvent.setup();
    list.mockResolvedValueOnce({ ...page, has_more: true, next_cursor: 'opaque+/=', pending_count: 2 })
      .mockResolvedValueOnce({ ...page, items: [item, { ...item, bot_id: 'bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', bot_name: '开发助手' }], pending_count: 2 });
    show();
    await user.click(await screen.findByRole('button', { name: '更多请求' }));
    expect(list.mock.calls[1]?.[0]).toBe('opaque+/=');
    expect(await screen.findAllByRole('article')).toHaveLength(2);
    const links = screen.getAllByRole('link', { name: '原对话' });
    expect(links[0]).toHaveAttribute('href', `/assistant?bot=${item.bot_id}&conversation=c1234567`);
    expect(links[1]?.getAttribute('href')).toContain('bot_bbbbb');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('removes cached titles, links and actions after access is denied', async () => {
    const user = userEvent.setup();
    list.mockResolvedValueOnce(page).mockRejectedValueOnce(new ApiError({ code: 'forbidden', status: 403, message: 'private diagnostic' }));
    show();
    await screen.findByText(item.title);
    await user.click(screen.getByRole('button', { name: '刷新请求' }));
    expect(await screen.findByRole('alert')).not.toHaveTextContent('private diagnostic');
    expect(screen.queryByText(item.title)).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it.each(['settled', 'target', 'revision', 'revoked'] as const)('rechecks %s before dispatching a decision', async (mode) => {
    const user = userEvent.setup();
    const pending = { ...item, state: 'pending' as const, answered: '', answered_text: '', read_only_reason: '' };
    list.mockResolvedValue(page);
    const read = vi.mocked(getOpenMausBotConversationRequest).mockResolvedValueOnce(pending);
    if (mode === 'revoked') read.mockRejectedValueOnce(new ApiError({ code: 'forbidden', status: 403, message: 'private' }));
    else read.mockResolvedValueOnce({ ...pending, ...(mode === 'settled' ? { state: 'settled' as const } :
      mode === 'target' ? { message_id: 'm8765432' } : { revision: 'b'.repeat(64) }) });
    show();
    await user.click(await screen.findByRole('button', { name: '处理' }));
    await user.click(await screen.findByRole('button', { name: '允许' }));
    expect(read).toHaveBeenCalledTimes(2);
    expect(list).toHaveBeenCalledTimes(2);
    expect(respondOpenMausBotConversationRequest).not.toHaveBeenCalled();
  });

  it('requires the original message and target to match before offering approval', async () => {
    const user = userEvent.setup();
    list.mockResolvedValueOnce(page);
    vi.mocked(getOpenMausBotConversationRequest).mockResolvedValueOnce({
      ...item, message_id: 'm7654321', state: 'pending', answered: '', answered_text: '', read_only_reason: '',
    });
    show();
    await user.click(await screen.findByRole('button', { name: '处理' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('不匹配');
    const request = within(screen.getByRole('region', { name: 'Bot 请求' }));
    expect(request.queryByRole('button', { name: '允许' })).toBeNull();
    expect(request.queryByRole('button', { name: '拒绝' })).toBeNull();
  });
});
