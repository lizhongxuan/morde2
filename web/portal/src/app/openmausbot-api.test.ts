import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>();
  return { ...actual, requestFetch: vi.fn() };
});

import { ApiError, requestFetch } from '../api/client';
import { createOpenMausBotRoutine, isOpenMausBotQueueFullError, listOpenMausBotTasks, listOpenMausBots,
  respondOpenMausBotConversationRequest, stopOpenMausBotMessage, runOpenMausBotRoutine, setOpenMausBotRoutineEnabled, updateOpenMausBotModel } from './openmausbot-api';

const botID = 'bot_0123456789abcdef0123456789abcdef';

beforeEach(() => vi.mocked(requestFetch).mockReset());
afterEach(() => vi.clearAllMocks());

describe('OpenMausBot action receipts', () => {
  const target = { botID, conversationID: 'c1234567' };

  it('binds the POST to the reviewed revision and rejects a receipt for another request', async () => {
    vi.mocked(requestFetch).mockResolvedValueOnce(Response.json({ state: 'submitted', request_id: 'other-request' }));
    const revision = 'a'.repeat(64);
    await expect(respondOpenMausBotConversationRequest({
      ...target, requestID: 'request_1234', revision, behavior: 'deny',
    })).rejects.toMatchObject({ status: 502 });
    expect(requestFetch).toHaveBeenCalledWith(`/api/bots/${botID}/conversations/c1234567/requests/request_1234/responses`,
      { method: 'POST', body: JSON.stringify({ revision, behavior: 'deny' }) });
  });

  it('cannot confirm a stop without the exact client message identity', async () => {
    vi.mocked(requestFetch).mockResolvedValueOnce(Response.json({ state: 'stop_requested' }));
    await expect(stopOpenMausBotMessage({ ...target, clientMessageID: 'message_1234' })).rejects.toMatchObject({ status: 502 });
  });
});

describe('OpenMausBot message queue errors', () => {
  it('recognizes only the stable queue_full 409 code', () => {
    expect(isOpenMausBotQueueFullError(new ApiError({ code: 'queue_full', status: 409, message: 'safe message' }))).toBe(true);
    expect(isOpenMausBotQueueFullError(new ApiError({ code: 'conflict', status: 409, message: 'safe message' }))).toBe(false);
    expect(isOpenMausBotQueueFullError(new ApiError({ code: 'queue_full', status: 503, message: 'safe message' }))).toBe(false);
    expect(isOpenMausBotQueueFullError(new Error('queue full'))).toBe(false);
  });

});

describe('listOpenMausBots', () => {
  const bot = (id: string) => ({ id, name: id, description: '', state: 'active' as const });

  it('loads and combines every bounded keyset page', async () => {
    vi.mocked(requestFetch)
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000001'), bot('bot_00000000000000000000000000000002')], next_cursor: 'page-2' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000003')], next_cursor: null }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }));

    const result = await listOpenMausBots();

    expect(result.items.map((value) => value.id)).toEqual([
      'bot_00000000000000000000000000000001',
      'bot_00000000000000000000000000000002',
      'bot_00000000000000000000000000000003',
    ]);
    expect(result).not.toHaveProperty('next_cursor');
    expect(requestFetch).toHaveBeenCalledTimes(2);
    const firstURL = new URL(String(vi.mocked(requestFetch).mock.calls[0]?.[0]), window.location.origin);
    const secondURL = new URL(String(vi.mocked(requestFetch).mock.calls[1]?.[0]), window.location.origin);
    expect(firstURL.pathname).toBe('/api/bots');
    expect(firstURL.searchParams.get('limit')).toBe('100');
    expect(firstURL.searchParams.get('cursor')).toBeNull();
    expect(secondURL.searchParams.get('limit')).toBe('100');
    expect(secondURL.searchParams.get('cursor')).toBe('page-2');
  });

  it('fails closed when a cursor repeats or a Bot repeats across pages', async () => {
    vi.mocked(requestFetch)
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000001')], next_cursor: 'loop' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000002')], next_cursor: 'loop' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(listOpenMausBots()).rejects.toBeInstanceOf(ApiError);
    expect(requestFetch).toHaveBeenCalledTimes(2);

    vi.mocked(requestFetch).mockReset()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000001')], next_cursor: 'page-2' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [bot('bot_00000000000000000000000000000001')], next_cursor: null }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(listOpenMausBots()).rejects.toBeInstanceOf(ApiError);
  });
});

describe('updateOpenMausBotModel', () => {
  it('sends only the Morde provider and selected connection ID through the owner-scoped Bot route', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify({
      bot: { id: botID, modelSelection: { instanceId: 'morde', model: 'p1234567' } },
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));

    await updateOpenMausBotModel({ id: botID, modelID: 'p1234567' });

    expect(requestFetch).toHaveBeenCalledWith(`/api/bots/${botID}/model`, {
      method: 'PATCH', body: JSON.stringify({ instanceId: 'morde', model: 'p1234567' }),
    });
  });

  it('rejects a response that does not confirm the requested model', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify({
      bot: { id: botID, modelSelection: { instanceId: 'morde', model: 'different-model' } },
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));

    await expect(updateOpenMausBotModel({ id: botID, modelID: 'p1234567' })).rejects.toBeInstanceOf(ApiError);
  });
});

describe('setOpenMausBotRoutineEnabled', () => {
  it('sends a version-fenced desired state through the owner-scoped Bot route', async () => {
    const routine = { bot_id: botID, id: 'routine_a', enabled: false, next_run_at: null,
      updated_at: Date.parse('2026-12-13T03:01:00Z') };
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify(routine), { status: 200, headers: { 'Content-Type': 'application/json' } }));

    const expectedUpdatedAt = routine.updated_at;
    await expect(setOpenMausBotRoutineEnabled({ botID, routineID: routine.id, enabled: false, expectedUpdatedAt }))
      .resolves.toMatchObject({ id: routine.id, bot_id: botID, enabled: false });

    expect(requestFetch).toHaveBeenCalledWith(`/api/bots/${botID}/routines/${routine.id}/enabled`, {
      method: 'PATCH', body: JSON.stringify({ enabled: false, expected_updated_at: expectedUpdatedAt }),
    });
  });

  it('rejects unsafe state versions before making a request', async () => {
    await expect(setOpenMausBotRoutineEnabled({ botID, routineID: 'routine_a', enabled: false, expectedUpdatedAt: Number.NaN }))
      .rejects.toBeInstanceOf(ApiError);
    expect(requestFetch).not.toHaveBeenCalled();
  });
});

describe('OpenMausBot routine create and run', () => {
  const routineID = 'routine_a';
  const requestID = '9c74ad46-7e9c-4c89-b815-67364fa57e31';

  it('creates one Bot routine with a request ID and drops private fields from the response', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify({
      id: routineID, name: '每日整理', enabled: true, schedule_type: 'daily', next_run_at: '2026-12-14T01:00:00Z',
      updated_at: '2026-12-13T03:01:00Z', last_runs: [], prompt: 'private prompt', attachments: ['/private/path'],
    }), { status: 201, headers: { 'Content-Type': 'application/json' } }));

    const created = await createOpenMausBotRoutine({ botID, requestID, name: '每日整理', prompt: '整理今天的待办',
      schedule: { type: 'daily', time: '09:00', weekdays: [0, 1, 2, 3, 4, 5, 6] } });

    expect(requestFetch).toHaveBeenCalledWith(`/api/bots/${botID}/routines`, {
      method: 'POST', body: JSON.stringify({ request_id: requestID, name: '每日整理', prompt: '整理今天的待办',
        schedule: { type: 'daily', time: '09:00', weekdays: [0, 1, 2, 3, 4, 5, 6] } }),
    });
    expect(created).toMatchObject({ id: routineID, name: '每日整理', enabled: true, schedule_type: 'daily', last_runs: [] });
    expect(created).not.toHaveProperty('prompt');
    expect(created).not.toHaveProperty('attachments');
  });

  it('runs one exact routine version with the stable request ID', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify({
      bot_id: botID, routine_id: routineID, run: { id: 'run_a', status: 'queued', scheduled_at: '2026-12-13T03:01:00Z',
        output: 'private output', error: 'private error' },
    }), { status: 201, headers: { 'Content-Type': 'application/json' } }));

    const expectedUpdatedAt = Date.parse('2026-12-13T03:01:00Z');
    const result = await runOpenMausBotRoutine({ botID, routineID, requestID, expectedUpdatedAt });

    expect(requestFetch).toHaveBeenCalledWith(`/api/bots/${botID}/routines/${routineID}/runs`, {
      method: 'POST', body: JSON.stringify({ request_id: requestID, expected_updated_at: expectedUpdatedAt }),
    });
    expect(result).toMatchObject({ bot_id: botID, routine_id: routineID, run: { id: 'run_a', status: 'queued' } });
    expect(result.run).not.toHaveProperty('output');
    expect(result.run).not.toHaveProperty('error');
  });

  it('rejects a response whose routine identity or run state is inconsistent', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify({
      bot_id: botID, routine_id: 'routine_other', run: { id: 'run_a', status: 'queued', scheduled_at: '2026-12-13T03:01:00Z' },
    }), { status: 201, headers: { 'Content-Type': 'application/json' } }));

    await expect(runOpenMausBotRoutine({ botID, routineID, requestID, expectedUpdatedAt: Date.parse('2026-12-13T03:01:00Z') })).rejects.toBeInstanceOf(ApiError);
  });
});

describe('listOpenMausBotTasks', () => {
  const task = {
    id: 'run_1', source: 'routine_run', bot_id: botID, bot_name: '研究 Bot', title: '定时整理资料',
    status: 'running', status_detail: 'waiting', updated_at: '2026-12-13T01:00:00Z',
    waiting_on: { kind: 'person' }, why: '等待确认。', secret: 'must be dropped',
  };
  const page = { items: [task], next_cursor: 'next_1', has_more: true, as_of: '2026-12-13T01:01:00Z', history_window_days: 7, truncated: false };

  it('requests an owner-scoped Bot page and returns only allowlisted task fields', async () => {
    vi.mocked(requestFetch).mockResolvedValue(new Response(JSON.stringify(page), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    const result = await listOpenMausBotTasks({ botID, cursor: 'cursor_1', limit: 50 });

    expect(String(vi.mocked(requestFetch).mock.calls[0]?.[0])).toContain('/api/bot-tasks?limit=50&bot_id=');
    expect(String(vi.mocked(requestFetch).mock.calls[0]?.[0])).toContain('&cursor=cursor_1');
    expect(result.items[0]).not.toHaveProperty('secret');
    expect(result.items[0]).toMatchObject({ id: 'run_1', source: 'routine_run', status: 'running', waiting_on: { kind: 'person' } });
  });

  it('rejects mismatched status detail or a cross-Bot item in a filtered page', async () => {
    vi.mocked(requestFetch).mockResolvedValueOnce(new Response(JSON.stringify({
      ...page, items: [{ ...task, status: 'ended', status_detail: 'archived' }],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(listOpenMausBotTasks({ botID })).rejects.toBeInstanceOf(ApiError);

    vi.mocked(requestFetch).mockResolvedValueOnce(new Response(JSON.stringify({
      ...page, items: [{ ...task, bot_id: 'bot_other' }],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    await expect(listOpenMausBotTasks({ botID })).rejects.toBeInstanceOf(ApiError);
  });

  it('rejects invalid pagination bounds before making a request', async () => {
    await expect(listOpenMausBotTasks({ limit: 101 })).rejects.toBeInstanceOf(ApiError);
    expect(requestFetch).not.toHaveBeenCalled();
  });
});
