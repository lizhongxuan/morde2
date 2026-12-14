import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { IDBFactory } from 'fake-indexeddb';
import { MemoryRouter } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { nextOutboxRecovery, openMausBotMessageOutbox, openMausBotOutboxScope, recoverStaleOpenMausBotSendingEntries } from '../app/openmausbot-message-outbox';
import { getOpenMausBotSettingsSummary } from '../app/openmausbot-settings-api';
import { ToastNoticeCenter, ToastProvider } from '../app/toast';
import { forkConversation, saveConversationPreferences, listConversationPreferences } from '../app/openmausbot-conversation-actions';
import { BotAssistant } from './BotAssistant';

const auth = vi.hoisted(() => ({ user: { id: 'user-a', name: 'User A' } }));
vi.mock('../app/openmausbot-conversation-actions', () => ({
  listConversationPreferences: vi.fn(), saveConversationPreferences: vi.fn(), forkConversation: vi.fn(),
}));
vi.mock('../app/auth', () => ({ useAuth: () => ({ user: auth.user }) }));
vi.mock('../app/openmausbot-api', () => ({
  listOpenMausBots: vi.fn(), createOpenMausBot: vi.fn(), updateOpenMausBot: vi.fn(), updateOpenMausBotModel: vi.fn(),
  listOpenMausBotConversations: vi.fn(), createOpenMausBotConversation: vi.fn(), updateOpenMausBotConversation: vi.fn(),
  listOpenMausBotDelegatedTasks: vi.fn(), listOpenMausBotMessages: vi.fn(), sendOpenMausBotMessage: vi.fn(),
  isOpenMausBotQueueFullError: (error: unknown) => error instanceof ApiError && error.status === 409 && error.code === 'queue_full',
  openOpenMausBotConversationEvents: vi.fn(), getOpenMausBotConversationRequest: vi.fn(),
  respondOpenMausBotConversationRequest: vi.fn(), stopOpenMausBotMessage: vi.fn(),
  readOpenMausBotStreamEvent: vi.fn(),
}));
vi.mock('../app/openmausbot-settings-api', () => ({ getOpenMausBotSettingsSummary: vi.fn() }));

import { listOpenMausBotConversations, listOpenMausBotMessages, listOpenMausBots,
  openOpenMausBotConversationEvents, sendOpenMausBotMessage } from '../app/openmausbot-api';

const botA = { id: 'bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', name: 'Bot A', description: '', state: 'active' as const };
const botB = { id: 'bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', name: 'Bot B', description: '', state: 'active' as const };
const chatA = { id: 'aaaaaaaa-1234-4234-8234-123456789abc', bot_id: botA.id, title: 'A1', state: 'active' as const,
  created_at: '2026-12-13T00:00:00Z', updated_at: '2026-12-13T00:00:00Z' };
const chatA2 = { ...chatA, id: 'aaaaaaaa-1234-4234-8234-123456789abd', title: 'A2' };
const chatB = { ...chatA, id: 'bbbbbbbb-1234-4234-8234-123456789abc', bot_id: botB.id, title: 'B1' };
const chatB2 = { ...chatB, id: 'bbbbbbbb-1234-4234-8234-123456789abd', title: 'B2' };

function renderAssistant() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } });
  const tree = () => <MemoryRouter><QueryClientProvider client={client}><ToastProvider><BotAssistant /><ToastNoticeCenter /></ToastProvider></QueryClientProvider></MemoryRouter>;
  const view = render(tree());
  return { ...view, client, rerenderAssistant: () => view.rerender(tree()) };
}

function pauseOutboxWrite(ordinal = 1) {
  let release!: () => void;
  const wait = new Promise<void>((resolve) => { release = resolve; });
  const update = openMausBotMessageOutbox.update.bind(openMausBotMessageOutbox);
  let calls = 0;
  const spy = vi.spyOn(openMausBotMessageOutbox, 'update').mockImplementation(async (...args) => {
    calls += 1;
    if (calls === ordinal) await wait;
    return update(...args);
  });
  return { release, spy };
}

beforeEach(() => {
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 900 });
  auth.user = { id: 'user-a', name: 'User A' };
  vi.stubGlobal('indexedDB', new IDBFactory());
  localStorage.clear();
  vi.mocked(listConversationPreferences).mockResolvedValue({ items: [] });
  vi.mocked(listOpenMausBots).mockResolvedValue({ items: [botA, botB] });
  vi.mocked(listOpenMausBotConversations).mockImplementation(async (botID) => ({ items: botID === botA.id ? [chatA, chatA2] : [chatB] }));
  vi.mocked(listOpenMausBotMessages).mockResolvedValue({ items: [], deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null });
  vi.mocked(getOpenMausBotSettingsSummary).mockImplementation(async (botID) => ({
    bot_id: botID, display_name: botID === botA.id ? botA.name : botB.name, model_id: null,
    skills: [], skills_complete: true, memory_index_bytes: 0, tools: [], tools_available: false, tools_blocked_by: ['T10'],
  }));
  vi.mocked(openOpenMausBotConversationEvents).mockImplementation(async () => new Response(new ReadableStream<Uint8Array>({ start() {} }),
    { status: 200, headers: { 'Content-Type': 'text/event-stream' } }));
  vi.mocked(sendOpenMausBotMessage).mockImplementation(async (input) => ({ client_message_id: input.clientMessageID, state: 'accepted', queued: false }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe('Bot conversation drafts', () => {
  it('ages an in-flight send from its send start time, not the original draft time', () => {
    const oldDraft = { botID: botA.id, conversationID: chatA.id, clientMessageID: 'synthetic-old-draft',
      idempotencyKey: 'synthetic-old-key', text: 'old draft', state: 'sending' as const, createdAt: 1, sendingAt: 100_000, attemptID: 'first-try' };
    expect(recoverStaleOpenMausBotSendingEntries([oldDraft], 219_999)[0]?.state).toBe('sending');
    const expired = recoverStaleOpenMausBotSendingEntries([oldDraft], 220_000)[0];
    expect(expired).toBeDefined();
    if (!expired) return;
    expect(expired.state).toBe('unknown');
    expect(expired).not.toHaveProperty('sendingAt');
    expect(expired).not.toHaveProperty('attemptID');

    const legacySending = { ...oldDraft, clientMessageID: 'synthetic-legacy-send', sendingAt: undefined };
    expect(recoverStaleOpenMausBotSendingEntries([legacySending], 120_001)[0]?.state).toBe('unknown');
  });

  it('checks the earliest pending send once and releases its claim without a network retry', async () => {
    const clock = vi.spyOn(Date, 'now').mockReturnValue(105_000);
    const scope = openMausBotOutboxScope('user-a');
    const sending = { botID: botA.id, conversationID: chatA.id, clientMessageID: 'first', idempotencyKey: 'key-1',
      text: 'synthetic', state: 'sending' as const, createdAt: 1, sendingAt: 100_000, attemptID: 'claim-1' };
    expect(nextOutboxRecovery(undefined)).toBe(false);
    await openMausBotMessageOutbox.update(scope, () => [
      { ...sending, clientMessageID: 'second', idempotencyKey: 'key-2', attemptID: 'claim-2', sendingAt: 104_000 },
      sending,
    ]);
    expect(nextOutboxRecovery(await openMausBotMessageOutbox.read(scope))).toBe(115_000);
    clock.mockReturnValue(220_000);
    const pair = await openMausBotMessageOutbox.read(scope);
    expect(pair.map(item => item.state)).toEqual(['sending', 'unknown']);
    expect(pair[1]).not.toHaveProperty('attemptID');
    expect(nextOutboxRecovery(pair)).toBe(4_000);
    clock.mockReturnValue(224_000);
    expect(nextOutboxRecovery(await openMausBotMessageOutbox.read(scope))).toBe(false);
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('keeps an in-flight send unchanged when another view switches and reloads', async () => {
    const user = userEvent.setup();
    let finish: (() => void) | undefined;
    vi.mocked(sendOpenMausBotMessage).mockImplementation((input) => new Promise((resolve) => {
      finish = () => resolve({ client_message_id: input.clientMessageID, state: 'accepted', queued: false });
    }));
    try {
      const viewA = renderAssistant();
      const a = within(viewA.container);
      await a.findByRole('heading', { name: 'A1' });
      await user.type(a.getByLabelText('消息内容'), 'synthetic delayed send');
      const send = a.getByRole('button', { name: '发送' });
      await waitFor(() => expect(send).toBeEnabled());
      await user.click(send);
      await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1), { timeout: 4000 });

      const viewB = renderAssistant();
      const b = within(viewB.container);
      await b.findByRole('heading', { name: 'A1' });
      await b.findByText('synthetic delayed send');
      await user.click(b.getByRole('button', { name: /A2/u }));
      await b.findByRole('heading', { name: 'A2' });
      await user.click(b.getByRole('button', { name: /A1/u }));
      viewB.unmount();
      const reloaded = within(renderAssistant().container);
      await reloaded.findByRole('heading', { name: 'A1' });
      await reloaded.findByText('synthetic delayed send');

      const scope = openMausBotOutboxScope('user-a');
      await waitFor(async () => expect(await openMausBotMessageOutbox.read(scope)).toEqual([
        expect.objectContaining({ botID: botA.id, conversationID: chatA.id, state: 'sending', text: 'synthetic delayed send' }),
      ]));
      expect(reloaded.getByText('发送中或待核对')).toBeInTheDocument();
      await act(async () => { finish?.(); });
      await waitFor(async () => expect((await openMausBotMessageOutbox.read(scope))[0]?.state).toBe('accepted'));
      finish = undefined;
    } finally { finish?.(); }
  });

  it('only clears the matching Bot and conversation for a delivered client ID', async () => {
    const scope = openMausBotOutboxScope('user-a');
    const base = { clientMessageID: 'synthetic-shared-id', idempotencyKey: 'synthetic-idempotency',
      text: 'synthetic outbox entry', state: 'accepted' as const, createdAt: 1 };
    const delivered = { ...base, botID: botA.id, conversationID: chatA.id };
    const otherConversation = { ...base, botID: botA.id, conversationID: chatA2.id };
    const otherBot = { ...base, botID: botB.id, conversationID: chatA.id };
    await openMausBotMessageOutbox.update(scope, () => [delivered, otherConversation, otherBot]);
    const otherAccountScope = openMausBotOutboxScope('user-b');
    await openMausBotMessageOutbox.update(otherAccountScope, () => [delivered]);
    vi.mocked(listOpenMausBotMessages).mockResolvedValue({
      items: [{ id: 'upstream-synthetic-1', role: 'user', kind: 'text', text: base.text, client_message_id: base.clientMessageID }],
      deliveries: [], has_more: false, active_leaf_id: null, active_client_message_id: null,
    });
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    await waitFor(async () => expect(await openMausBotMessageOutbox.read(scope)).toEqual([otherConversation, otherBot]));
    expect(await openMausBotMessageOutbox.read(otherAccountScope)).toEqual([delivered]);
  });

  it.each(['accepted', 'unknown', 'rejected'] as const)(
    'only updates the matching Bot and conversation when a send finishes as %s', async (result) => {
      const user = userEvent.setup();
      const scope = openMausBotOutboxScope('user-a');
      const otherAccountScope = openMausBotOutboxScope('user-b');
      const base = { clientMessageID: 'synthetic-shared-id', idempotencyKey: 'synthetic-idempotency',
        text: 'synthetic retry', state: 'pending' as const, createdAt: Date.now() };
      const current = { ...base, botID: botA.id, conversationID: chatA.id };
      const otherConversation = { ...base, botID: botA.id, conversationID: chatA2.id };
      const otherBot = { ...base, botID: botB.id, conversationID: chatA.id };
      await openMausBotMessageOutbox.update(scope, () => [current, otherConversation, otherBot]);
      await openMausBotMessageOutbox.update(otherAccountScope, () => [current]);
      let finish: (() => void) | undefined;
      vi.mocked(sendOpenMausBotMessage).mockImplementation((input) => new Promise((resolve, reject) => {
        finish = () => {
          if (result === 'accepted') resolve({ client_message_id: input.clientMessageID, state: 'accepted', queued: false });
          else if (result === 'rejected') reject(new ApiError({ message: 'synthetic refusal', code: 'bad_request', status: 400 }));
          else reject(new Error('synthetic connection failure'));
        };
      }));
      try {
        renderAssistant();
        await screen.findByRole('heading', { name: 'A1' });
        await user.click(await screen.findByRole('button', { name: '用原消息重试' }));
        await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
        await waitFor(async () => {
          const items = await openMausBotMessageOutbox.read(scope);
          expect(items[0]).toMatchObject({ ...current, state: 'sending' });
          expect(items.slice(1)).toEqual([otherConversation, otherBot]);
        });
        await act(async () => { finish?.(); });
        finish = undefined;
        await waitFor(async () => {
          const items = await openMausBotMessageOutbox.read(scope);
          expect(items[0]).toMatchObject({ ...current, state: result });
          expect(items.slice(1)).toEqual([otherConversation, otherBot]);
        });
        if (result === 'rejected') {
          expect(await screen.findByText('消息未受理：内容不符合服务端要求。请检查后重新输入发送。')).toBeInTheDocument();
          expect(screen.queryByRole('button', { name: '用原消息重试' })).not.toBeInTheDocument();
        } else if (result === 'unknown') {
          expect(await screen.findByText('消息结果尚未确认。请核对当前会话；如仍需尝试，使用“用原消息重试”，系统会沿用原消息编号。')).toBeInTheDocument();
          expect(screen.getByRole('button', { name: '用原消息重试' })).toBeInTheDocument();
        }
        expect(screen.queryByText(/synthetic refusal|synthetic connection failure/u)).not.toBeInTheDocument();
        expect(await openMausBotMessageOutbox.read(otherAccountScope)).toEqual([current]);
      } finally { finish?.(); }
    },
  );

  it('keeps queue-full messages unaccepted until a manual retry reuses the exact delivery identity', async () => {
    const user = userEvent.setup();
    vi.mocked(sendOpenMausBotMessage)
      .mockRejectedValueOnce(new ApiError({ code: 'queue_full', status: 409, message: 'message queue is full; try again later' }))
      .mockImplementationOnce(async (input) => ({ client_message_id: input.clientMessageID, state: 'accepted', queued: false }));

    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    await user.type(screen.getByLabelText('消息内容'), 'synthetic queue-full message');
    await user.click(screen.getByRole('button', { name: '发送' }));

    expect(await screen.findByText('未受理，可手动重试')).toBeInTheDocument();
    expect(await screen.findByText('对话队列已满，服务端未受理此消息。队列空出后可手动重试，原消息编号和内容会保留。')).toBeInTheDocument();
    expect(screen.queryByText(/打开原会话可用原消息手动重试/u)).not.toBeInTheDocument();
    const retry = await screen.findByRole('button', { name: '用原消息重试' });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));

    const scope = openMausBotOutboxScope('user-a');
    const [saved] = await openMausBotMessageOutbox.read(scope);
    expect(saved).toMatchObject({
      botID: botA.id, conversationID: chatA.id, text: 'synthetic queue-full message', state: 'queue_full',
      clientMessageID: expect.any(String), idempotencyKey: expect.any(String),
    });
    const firstRequest = vi.mocked(sendOpenMausBotMessage).mock.calls[0]?.[0];
    expect(firstRequest).toMatchObject({ botID: botA.id, conversationID: chatA.id,
      clientMessageID: saved?.clientMessageID, idempotencyKey: saved?.idempotencyKey, text: saved?.text });

    await user.click(retry);
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(2));
    await waitFor(async () => expect((await openMausBotMessageOutbox.read(scope))[0]?.state).toBe('accepted'));
    expect(vi.mocked(sendOpenMausBotMessage).mock.calls[1]?.[0]).toMatchObject({
      botID: firstRequest?.botID, conversationID: firstRequest?.conversationID, clientMessageID: firstRequest?.clientMessageID,
      idempotencyKey: firstRequest?.idempotencyKey, text: firstRequest?.text,
    });
  });

  it('keeps idempotency conflicts terminal even when they use HTTP 409', async () => {
    const user = userEvent.setup();
    const scope = openMausBotOutboxScope('user-a');
    const message = { botID: botA.id, conversationID: chatA.id, clientMessageID: 'synthetic-conflict-id',
      idempotencyKey: 'synthetic-conflict-key', text: 'synthetic conflict', state: 'pending' as const, createdAt: Date.now() };
    await openMausBotMessageOutbox.update(scope, () => [message]);
    vi.mocked(sendOpenMausBotMessage).mockRejectedValueOnce(new ApiError({ code: 'conflict', status: 409, message: 'conflict' }));

    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    await user.click(await screen.findByRole('button', { name: '用原消息重试' }));

    await waitFor(async () => expect((await openMausBotMessageOutbox.read(scope))[0]?.state).toBe('rejected'));
    expect(await screen.findByText('未受理')).toBeInTheDocument();
    expect(await screen.findByText('消息未受理：消息编号或状态发生冲突。请重新输入内容发送，系统会使用新的消息编号。')).toBeInTheDocument();
    expect(screen.queryByText('conflict')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '用原消息重试' })).not.toBeInTheDocument();
    expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1);
  });

  it.each(['deleted', 'accepted', 'sending', 'different key', 'different text', 'duplicate identity'] as const)(
    'does not send from a stale view when the saved record is %s', async (change) => {
      const user = userEvent.setup();
      const scope = openMausBotOutboxScope('user-a');
      const current = { botID: botA.id, conversationID: chatA.id, clientMessageID: 'synthetic-stale-id',
        idempotencyKey: 'synthetic-original-key', text: 'synthetic original', state: 'pending' as const, createdAt: 1 };
      const otherConversation = { ...current, conversationID: chatA2.id };
      await openMausBotMessageOutbox.update(scope, () => [current, otherConversation]);
      const view = renderAssistant();
      await screen.findByRole('heading', { name: 'A1' });
      const staleRetry = await screen.findByRole('button', { name: '用原消息重试' });
      const changed = change === 'deleted' ? [] : [{ ...current,
        ...(change === 'accepted' ? { state: 'accepted' as const } : {}),
        ...(change === 'sending' ? { state: 'sending' as const } : {}),
        ...(change === 'different key' ? { idempotencyKey: 'synthetic-replacement-key' } : {}),
        ...(change === 'different text' ? { text: 'synthetic replacement' } : {}),
      }, ...(change === 'duplicate identity' ? [current] : [])];
      await openMausBotMessageOutbox.update(scope, () => [...changed, otherConversation]);
      const invalidate = vi.spyOn(view.client, 'invalidateQueries');
      await user.click(staleRetry);
      await waitFor(() => expect(invalidate).toHaveBeenCalled());
      await act(async () => { await invalidate.mock.results[0]?.value; });
      expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
      expect(await screen.findByText('消息状态已变化，请核对后再操作。')).toBeInTheDocument();
      const expectedChanged = changed.map((item) => change === 'sending' ? { ...item, state: 'unknown' as const } : item);
      expect(await openMausBotMessageOutbox.read(scope)).toEqual([...expectedChanged, otherConversation]);
    },
  );

  it('accepts the same draft only once while its first local save is pending', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'send once');
    const form = screen.getByRole('button', { name: '发送' }).closest('form');
    expect(form).not.toBeNull();
    fireEvent.submit(form!);
    expect(screen.getByRole('button', { name: '发送' })).toBeDisabled();
    fireEvent.submit(form!);
    expect(spy).toHaveBeenCalledTimes(1);
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    const saved = await openMausBotMessageOutbox.read(openMausBotOutboxScope('user-a'));
    expect(saved).toHaveLength(1);
    expect(spy).toHaveBeenCalled();
  });

  it('does not block another conversation while a draft is being saved', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'A1 pending');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await user.click(screen.getByRole('button', { name: /A2/u }));
    await user.type(screen.getByLabelText('消息内容'), 'A2 independent');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({ conversationID: chatA2.id })));
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(2));
  });

  it('allows a newly edited draft to be submitted while an earlier draft is being saved', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release } = pauseOutboxWrite();
    const input = screen.getByLabelText('消息内容');
    await user.type(input, 'first draft');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await user.clear(input);
    await user.type(input, 'second draft');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({ text: 'second draft' })));
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(2));
  });

  it('restores the selected Bot after mounting', async () => {
    localStorage.setItem('morde:openmausbot-selection:v1:user-a:default', botB.id);
    renderAssistant();
    await waitFor(() => expect(screen.getByRole('button', { name: '选择 Bot' })).toHaveTextContent('Bot B'));
    expect(localStorage.getItem('morde:openmausbot-selection:v1:user-a:default')).toBe(botB.id);
  });

  it('restores the selected conversation after mounting and when switching Bots', async () => {
    const user = userEvent.setup();
    vi.mocked(listOpenMausBotConversations).mockImplementation(async (botID) => ({ items: botID === botA.id ? [chatA, chatA2] : [chatB, chatB2] }));
    localStorage.setItem(`morde:openmausbot-selection:v1:user-a:${botA.id}`, chatA2.id);
    localStorage.setItem(`morde:openmausbot-selection:v1:user-a:${botB.id}`, chatB2.id);
    renderAssistant();
    await screen.findByRole('heading', { name: 'A2' });
    await user.click(screen.getByRole('button', { name: '选择 Bot' }));
    await user.click(screen.getByRole('button', { name: /Bot B/u }));
    await screen.findByRole('heading', { name: 'B2' });
    expect(localStorage.getItem(`morde:openmausbot-selection:v1:user-a:${botB.id}`)).toBe(chatB2.id);
  });

  it('restores the new account selection instead of saving the previous account selection', async () => {
    localStorage.setItem('morde:openmausbot-selection:v1:user-b:default', botB.id);
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    auth.user = { id: 'user-b', name: 'User B' };
    view.rerenderAssistant();
    await waitFor(() => expect(screen.getByRole('button', { name: '选择 Bot' })).toHaveTextContent('Bot B'));
    expect(localStorage.getItem('morde:openmausbot-selection:v1:user-b:default')).toBe(botB.id);
  });

  it('restores each account conversation for the same Bot independently', async () => {
    localStorage.setItem(`morde:openmausbot-selection:v1:user-b:${botA.id}`, chatA2.id);
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    auth.user = { id: 'user-b', name: 'User B' };
    view.rerenderAssistant();
    await screen.findByRole('heading', { name: 'A2' });
    expect(localStorage.getItem(`morde:openmausbot-selection:v1:user-b:${botA.id}`)).toBe(chatA2.id);
  });

  it('keeps drafts separate when switching conversations and Bots', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    await user.type(screen.getByLabelText('消息内容'), 'draft A1');
    await user.click(screen.getByRole('button', { name: /A2/u }));
    expect(screen.getByLabelText('消息内容')).toHaveValue('');
    await user.type(screen.getByLabelText('消息内容'), 'draft A2');
    await user.click(screen.getByRole('button', { name: '选择 Bot' }));
    await user.click(screen.getByRole('button', { name: /Bot B/u }));
    await screen.findByRole('heading', { name: 'B1' });
    expect(screen.getByLabelText('消息内容')).toHaveValue('');
    await user.type(screen.getByLabelText('消息内容'), 'draft B1');
    await user.click(screen.getByRole('button', { name: '选择 Bot' }));
    await user.click(screen.getByRole('button', { name: /Bot A/u }));
    await screen.findByRole('heading', { name: 'A2' });
    await user.click(screen.getByRole('button', { name: /A1/u }));
    expect(screen.getByLabelText('消息内容')).toHaveValue('draft A1');
    await user.click(screen.getByRole('button', { name: /A2/u }));
    expect(screen.getByLabelText('消息内容')).toHaveValue('draft A2');
  });

  it('does not erase a different conversation draft while an earlier send is being saved', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'message A1');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    await user.click(screen.getByRole('button', { name: /A2/u }));
    await user.type(screen.getByLabelText('消息内容'), 'draft A2');
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(sendOpenMausBotMessage).toHaveBeenCalledWith(expect.objectContaining({ botID: botA.id, conversationID: chatA.id, text: 'message A1' }));
    expect(screen.getByLabelText('消息内容')).toHaveValue('draft A2');
  });

  it('does not erase text typed after submitting while local storage is busy', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    const input = screen.getByLabelText('消息内容');
    await user.type(input, 'first message');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    await user.clear(input);
    await user.type(input, 'new draft');
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(input).toHaveValue('new draft');
  });

  it('keeps the original outbox pending instead of sending after an account switch', async () => {
    const user = userEvent.setup();
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'private A message');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    auth.user = { id: 'user-b', name: 'User B' };
    view.rerenderAssistant();
    await waitFor(() => expect(screen.getByLabelText('消息内容')).toHaveValue(''));
    await act(async () => { release(); });
    await waitFor(async () => expect(await openMausBotMessageOutbox.read(openMausBotOutboxScope('user-a')))
      .toEqual([expect.objectContaining({ botID: botA.id, conversationID: chatA.id, text: 'private A message', state: 'pending' })]));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('preserves the new draft when the same text is retyped while saving', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    const input = screen.getByLabelText('消息内容');
    await user.type(input, 'same text');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    await user.clear(input);
    await user.type(input, 'same text');
    await act(async () => { release(); });
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
    expect(input).toHaveValue('same text');
  });

  it('retains the draft and does not send if local storage rejects the save', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    vi.spyOn(openMausBotMessageOutbox, 'update').mockRejectedValueOnce(new Error('synthetic storage error'));
    await user.type(screen.getByLabelText('消息内容'), 'unsaved draft');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await screen.findByText(/消息未写入本地发送队列，因此没有发送/u);
    expect(screen.queryByText('synthetic storage error')).not.toBeInTheDocument();
    expect(screen.getByLabelText('消息内容')).toHaveValue('unsaved draft');
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(sendOpenMausBotMessage).toHaveBeenCalledTimes(1));
  });

  it('does not resume an old account send after switching away and back', async () => {
    const user = userEvent.setup();
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'account session draft');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    auth.user = { id: 'user-b', name: 'User B' };
    view.rerenderAssistant();
    await waitFor(() => expect(screen.getByLabelText('消息内容')).toHaveValue(''));
    auth.user = { id: 'user-a', name: 'User A' };
    view.rerenderAssistant();
    await waitFor(() => expect(screen.getByLabelText('消息内容')).toHaveValue('account session draft'));
    await act(async () => { release(); });
    await waitFor(async () => expect(await openMausBotMessageOutbox.read(openMausBotOutboxScope('user-a')))
      .toEqual([expect.objectContaining({ text: 'account session draft', state: 'pending' })]));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('does not send if the account changes while marking the saved message as sending', async () => {
    const user = userEvent.setup();
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite(2);
    await user.type(screen.getByLabelText('消息内容'), 'saved before switch');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy.mock.calls.length).toBeGreaterThanOrEqual(2));
    auth.user = { id: 'user-b', name: 'User B' };
    view.rerenderAssistant();
    await waitFor(() => expect(screen.getByLabelText('消息内容')).toHaveValue(''));
    await act(async () => { release(); });
    await waitFor(async () => expect((await openMausBotMessageOutbox.read(openMausBotOutboxScope('user-a')))[0]?.state)
      .toMatch(/^(sending|unknown)$/u));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });

  it('does not send after the component unmounts while local storage is busy', async () => {
    const user = userEvent.setup();
    const view = renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const { release, spy } = pauseOutboxWrite();
    await user.type(screen.getByLabelText('消息内容'), 'pending while leaving');
    await user.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(spy).toHaveBeenCalled());
    view.unmount();
    await act(async () => { release(); });
    await waitFor(async () => expect(await openMausBotMessageOutbox.read(openMausBotOutboxScope('user-a')))
      .toEqual([expect.objectContaining({ text: 'pending while leaving', state: 'pending' })]));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
  });
});

describe('Conversation actions', () => {
  it('reads server marks and restores an archived conversation before sending', async () => {
    const user = userEvent.setup();
    vi.mocked(listConversationPreferences).mockResolvedValue({ items: [
      { conversation_id: chatA.id, mark: 'archived', participant_bot_ids: [] },
      { conversation_id: chatA2.id, mark: 'pinned', participant_bot_ids: [] },
    ] });
    vi.mocked(saveConversationPreferences).mockResolvedValue({ conversation_id: chatA.id, mark: 'none', participant_bot_ids: [] });
    renderAssistant();
    await screen.findByText('置顶 · A2');
    expect(screen.queryByLabelText('消息内容')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '恢复对话' }));
    await screen.findByLabelText('消息内容');
    expect(saveConversationPreferences).toHaveBeenCalledWith(expect.objectContaining({
      botID: botA.id, conversationID: chatA.id, patch: { mark: 'none' },
    }), expect.anything());
    await user.click(screen.getByLabelText('更多对话操作'));
    await user.click(screen.getByText('归档对话'));
    await user.click(screen.getByRole('button', { name: '取消' }));
    expect(saveConversationPreferences).toHaveBeenCalledTimes(1);
  });

  it('only adds the selected collaborators to an editable draft', async () => {
    const user = userEvent.setup();
    vi.mocked(saveConversationPreferences).mockResolvedValue({ conversation_id: chatA.id, mark: 'none', participant_bot_ids: [botB.id] });
    renderAssistant();
    await user.type(await screen.findByLabelText('消息内容'), 'original');
    await user.click(screen.getByRole('button', { name: 'Bot 协作' }));
    await user.click(screen.getByRole('checkbox', { name: /Bot B/u }));
    await user.click(screen.getByRole('button', { name: '保存并加入草稿' }));
    await waitFor(() => expect(screen.getByLabelText('消息内容')).toHaveValue('original\n请在授权范围内邀请 "Bot B" 协作，核对各自的结果后汇总回复。'));
    expect(sendOpenMausBotMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Bot 协作' }));
    expect(screen.getByRole('checkbox', { name: /Bot B/u })).toBeChecked();
  });

  it('reuses the same fork request after a lost receipt and selects the returned conversation', async () => {
    const user = userEvent.setup();
    const branch = { ...chatA, id: 'c1234567', title: 'Forked' };
    vi.mocked(forkConversation).mockRejectedValueOnce(new Error('offline')).mockImplementationOnce(async () => {
      vi.mocked(listOpenMausBotConversations).mockResolvedValue({ items: [branch, chatA, chatA2] });
      return branch;
    });
    renderAssistant();
    await user.click(await screen.findByLabelText('更多对话操作'));
    await user.click(screen.getByText('从最新消息创建分支'));
    await user.click(await screen.findByRole('button', { name: '重试创建分支' }));
    await screen.findByRole('heading', { name: 'Forked' });
    expect(vi.mocked(forkConversation).mock.calls[0]?.[0]).toEqual(vi.mocked(forkConversation).mock.calls[1]?.[0]);
    expect(vi.mocked(forkConversation).mock.calls[0]?.[0].conversationID).toBe(chatA.id);
  });

  it('restores a separate reading position for each conversation', async () => {
    const user = userEvent.setup();
    renderAssistant();
    await screen.findByRole('heading', { name: 'A1' });
    const log = screen.getByRole('log');
    Object.defineProperties(log, { scrollHeight: { value: 1500 }, clientHeight: { value: 300 } });
    log.scrollTop = 142;
    fireEvent.scroll(log);
    await user.click(screen.getByRole('button', { name: /A2/u }));
    await screen.findByRole('heading', { name: 'A2' });
    expect(log.scrollTop).toBe(1500);
    await user.click(screen.getByRole('button', { name: /A1/u }));
    await screen.findByRole('heading', { name: 'A1' });
    expect(log.scrollTop).toBe(142);
  });
});
