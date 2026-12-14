import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { requestFetch } from '../api/client';
import { BotTasks } from './BotTasks';

vi.mock('../app/auth', () => ({ useAuth: () => ({ user: { id: 'u1234567' } }) }));
vi.mock('../api/client', async (load) => ({ ...await load<typeof import('../api/client')>(), requestFetch: vi.fn() }));

const main = 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
const child = 'bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb';
const now = '2026-12-14T00:00:00Z';
const item = {
  id: 'opaque', source: 'handoff', title: '检查发布清单', bot_id: child, bot_name: '检查助手',
  main_bot_id: main, main_conversation_id: 'c1234567', delegation_id: 'handoff_123',
  status: 'ended', status_detail: 'done', thread_id: 'runtime-thread',
};
const detail = {
  delegation_id: item.delegation_id, parent_message_id: 'parent', title: '不同标题',
  collaborator_bot_id: child, collaborator_name: item.bot_name, state: 'done', state_at: now,
  why: '', status_consistent: true, details_available: true, result_report: '清单包含 3 项。', result_verified: false,
  can_stop: false, stop_unavailable_reason: 'no_guarded_active_turn_snapshot',
  evidence: [{ message_id: 'tool', tool_name: 'Read', ok: true, output: 'PRIVATE' }], evidence_truncated: true,
};
const path = `/api/bots/${main}/conversations/c1234567/delegated-tasks`;
const page = { main_bot_id: main, conversation_id: 'c1234567', items: [detail], truncated: false, as_of: now };

async function openDetail(response: unknown, row: unknown = item) {
  const user = userEvent.setup();
  vi.mocked(requestFetch).mockImplementation(async (url) => {
    if (String(url).startsWith('/api/bot-tasks')) {
      // The Go API omits an empty next_cursor on its final page.
      return Response.json({ items: [row], as_of: now, has_more: false, truncated: false, history_window_days: 7 });
    }
    if (url === path) return Response.json(response);
    if (String(url).startsWith('/api/bots?')) return Response.json({ items: [] });
    return new Response(null, { status: 404 });
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(<MemoryRouter><QueryClientProvider client={client}><BotTasks /></QueryClientProvider></MemoryRouter>);
  await user.click(await screen.findByRole('button', { name: /检查发布清单/u }));
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('委派结果', () => {
  it('matches only the explicit parent, collaborator and assignment, even with identical titles', async () => {
    await openDetail({ ...page, items: [
      { ...detail, title: item.title, delegation_id: 'other', result_report: '其他任务' }, detail,
    ] });
    expect(await screen.findByText(detail.result_report)).toBeInTheDocument();
    expect(screen.getByText('Read · 成功')).toBeInTheDocument();
    expect(screen.getByText('仅显示部分记录。')).toBeInTheDocument();
    expect(screen.queryByText(/PRIVATE|其他任务/u)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: '打开关联对话' })).toHaveAttribute('href', `/assistant?bot=${main}&conversation=c1234567`);
    expect(screen.queryByRole('button', { name: /停止/u })).not.toBeInTheDocument();
  });

  it.each([
    { ...page, conversation_id: 'c7654321' },
    { ...page, items: [{ ...detail, collaborator_bot_id: main }] },
    { ...page, items: [{ ...detail, status_consistent: false }] },
    { ...page, items: [detail, detail] },
  ])('suppresses mismatched or ambiguous reports', async (value) => {
    await openDetail(value);
    expect(await screen.findByText(/暂时无法确认/u)).toBeInTheDocument();
    expect(screen.queryByText(detail.result_report)).not.toBeInTheDocument();
  });

  it('does not infer a conversation from a runtime thread or partial link', async () => {
    await openDetail(page, { ...item, main_conversation_id: undefined });
    expect(await screen.findByText('没有可访问的关联对话。')).toBeInTheDocument();
    expect(vi.mocked(requestFetch).mock.calls.some(([url]) => url === path)).toBe(false);
  });
});
