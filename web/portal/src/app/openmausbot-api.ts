import { ApiError, api, requestFetch, unwrapApiResponse, type ServerSentEvent } from '../api/client';
import type { components } from '../api/schema';
import type { OpenMausBotRoutineScheduleInput } from './openmausbot-routine-ledger';

export type OpenMausBot = components['schemas']['OpenMausBot'];
export type OpenMausBotConversation = components['schemas']['OpenMausBotConversation'];
export type OpenMausBotMessage = components['schemas']['OpenMausBotMessage'];
export type OpenMausBotMessageDelivery = components['schemas']['OpenMausBotMessageDelivery'];
export type OpenMausBotMessagePage = components['schemas']['OpenMausBotMessagePage'];
export type OpenMausBotDeliveryState = OpenMausBotMessageDelivery['state'];

export function isOpenMausBotQueueFullError(error: unknown): error is ApiError {
  return error instanceof ApiError && error.status === 409 && error.code === 'queue_full';
}

export type OpenMausBotDelegatedTaskState = 'claimed' | 'working' | 'waiting' | 'done' | 'failed' | 'unknown';

export type OpenMausBotDelegatedTask = {
  delegation_id: string;
  parent_message_id: string;
  collaborator_bot_id: string;
  collaborator_name: string;
  title: string;
  state: OpenMausBotDelegatedTaskState;
  state_at: string;
  waiting_on?: { kind: 'bot' | 'person'; name?: string };
  why: string;
  details_available: boolean;
  status_consistent: boolean;
  result_report: string;
  result_verified: false;
  evidence: Array<{ message_id: string; tool_name: string; ok: boolean; turn_id?: string }>;
  evidence_truncated: boolean;
  can_stop: boolean;
  stop_guard?: string;
  stop_unavailable_reason: 'no_guarded_active_turn_snapshot' | '';
};

export type OpenMausBotDelegatedTaskPage = {
  main_bot_id: string;
  conversation_id: string;
  items: OpenMausBotDelegatedTask[];
  truncated: boolean;
  as_of: string;
};

export type OpenMausBotRoutineRunSummary = {
  id: string;
  status: 'queued' | 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled' | 'missed' | 'unknown';
  scheduled_at: string;
  started_at?: string;
  finished_at?: string;
};

export type OpenMausBotRoutine = {
  id: string;
  name: string;
  enabled: boolean;
  schedule_type: 'cron' | 'limit_reset' | 'once' | 'daily' | 'interval';
  next_run_at?: string;
  updated_at: string;
  last_runs: OpenMausBotRoutineRunSummary[];
};

export type OpenMausBotRoutinePage = {
  bot_id: string;
  as_of: string;
  items: OpenMausBotRoutine[];
  truncated: boolean;
};

export type OpenMausBotRoutineEnabledState = {
  bot_id: string;
  id: string;
  enabled: boolean;
  updated_at: number;
  next_run_at: number | null;
};

export type OpenMausBotRoutineRunResult = {
  bot_id: string;
  routine_id: string;
  run: OpenMausBotRoutineRunSummary;
};

export type OpenMausBotTaskStatus = 'running' | 'ended' | 'unknown';
export type OpenMausBotTaskSource = 'handoff' | 'wire_task' | 'routine_run';
export type OpenMausBotTaskStatusDetail =
  | 'claimed' | 'working' | 'waiting' | 'done' | 'failed' | 'queued' | 'running'
  | 'completed' | 'cancelled' | 'missed' | 'closed' | 'archived' | 'unknown';
export type OpenMausBotTask = {
  id: string;
  source: OpenMausBotTaskSource;
  bot_id: string;
  bot_name: string;
  title: string;
  status: OpenMausBotTaskStatus;
  status_detail: OpenMausBotTaskStatusDetail;
  updated_at?: string;
  thread_id?: string;
  conversation_id?: string;
  main_bot_id?: string;
  main_conversation_id?: string;
  delegation_id?: string;
  routine_id?: string;
  routine_run_id?: string;
  waiting_on?: { kind: 'bot' | 'person'; name?: string };
  why?: string;
};
export type OpenMausBotTaskPage = {
  items: OpenMausBotTask[];
  next_cursor: string | null;
  has_more: boolean;
  as_of: string;
  history_window_days: number;
  truncated: boolean;
};

export type OpenMausBotTaskEvent = components['schemas']['OpenMausBotTaskEvent'];
export type OpenMausBotTaskTimeline = components['schemas']['OpenMausBotTaskTimeline'];

export type OpenMausBotConversationRequest = {
  revision: string;
  bot_id: string;
  conversation_id: string;
  request_id: string;
  message_id: string;
  kind: 'permission' | 'question' | 'unknown';
  state: 'pending' | 'settled' | 'read_only';
  title: string;
  summary: string;
  options: string[];
  tool: string;
  answered: string;
  answered_text: string;
  read_only_reason: string;
};

export type OpenMausBotRequestActionReceipt = {
  request_id?: string;
  client_message_id?: string;
  state: 'submitted' | 'already_settled' | 'unknown' | 'stop_requested' | 'already_stopped';
};

async function requestOpenMausBotJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await requestFetch(path, init);
  const payload: unknown = await response.json().catch(() => null);
  if (!response.ok) {
    const outer = payload && typeof payload === 'object' && !Array.isArray(payload) ? payload as Record<string, unknown> : {};
    const raw = outer.error && typeof outer.error === 'object' && !Array.isArray(outer.error) ? outer.error as Record<string, unknown> : {};
    throw new ApiError({
      message: typeof raw.message === 'string' ? raw.message : '请求失败，请稍后重试',
      code: typeof raw.code === 'string' ? raw.code : 'internal',
      status: response.status,
    });
  }
  if (!payload || typeof payload !== 'object' || Array.isArray(payload)) {
    throw new ApiError({ message: '服务器返回的数据无法读取', code: 'internal', status: response.status });
  }
  return payload as T;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isTimestampString(value: unknown): value is string {
  return typeof value === 'string' && Number.isFinite(Date.parse(value));
}

function parseOpenMausBotDelegatedTaskPage(value: unknown): OpenMausBotDelegatedTaskPage | null {
  if (!isRecord(value) || typeof value.main_bot_id !== 'string' || typeof value.conversation_id !== 'string' ||
    !Array.isArray(value.items) || typeof value.truncated !== 'boolean' || typeof value.as_of !== 'string') return null;
  const items: OpenMausBotDelegatedTask[] = [];
  for (const entry of value.items) {
    if (!isRecord(entry) || typeof entry.delegation_id !== 'string' || typeof entry.parent_message_id !== 'string' ||
      typeof entry.collaborator_bot_id !== 'string' || typeof entry.collaborator_name !== 'string' ||
      typeof entry.title !== 'string' || !['claimed', 'working', 'waiting', 'done', 'failed', 'unknown'].includes(String(entry.state)) ||
      typeof entry.state_at !== 'string' || typeof entry.why !== 'string' || typeof entry.details_available !== 'boolean' ||
      typeof entry.status_consistent !== 'boolean' || typeof entry.result_report !== 'string' || entry.result_verified !== false ||
      typeof entry.evidence_truncated !== 'boolean' || (entry.can_stop === true
        ? entry.status_consistent !== true || entry.details_available !== true || entry.state !== 'working' ||
          typeof entry.stop_guard !== 'string' || !/^[a-f0-9]{64}$/u.test(entry.stop_guard) || entry.stop_unavailable_reason !== ''
        : entry.can_stop !== false || entry.stop_guard !== undefined || entry.stop_unavailable_reason !== 'no_guarded_active_turn_snapshot') ||
      !Array.isArray(entry.evidence)) return null;
    let waitingOn: OpenMausBotDelegatedTask['waiting_on'];
    if (entry.waiting_on !== undefined && entry.waiting_on !== null) {
      if (!isRecord(entry.waiting_on) || (entry.waiting_on.kind !== 'bot' && entry.waiting_on.kind !== 'person') ||
        (entry.waiting_on.name !== undefined && typeof entry.waiting_on.name !== 'string')) return null;
      waitingOn = { kind: entry.waiting_on.kind, ...(typeof entry.waiting_on.name === 'string' ? { name: entry.waiting_on.name } : {}) };
    }
    const evidence: OpenMausBotDelegatedTask['evidence'] = [];
    for (const receipt of entry.evidence) {
      if (!isRecord(receipt) || typeof receipt.message_id !== 'string' || typeof receipt.tool_name !== 'string' ||
        typeof receipt.ok !== 'boolean' || (receipt.turn_id !== undefined && typeof receipt.turn_id !== 'string')) return null;
      // Construct a narrow projection so raw inputs, outputs, or other upstream fields never reach the UI.
      evidence.push({ message_id: receipt.message_id, tool_name: receipt.tool_name, ok: receipt.ok,
        ...(typeof receipt.turn_id === 'string' ? { turn_id: receipt.turn_id } : {}) });
    }
    items.push({
      delegation_id: entry.delegation_id,
      parent_message_id: entry.parent_message_id,
      collaborator_bot_id: entry.collaborator_bot_id,
      collaborator_name: entry.collaborator_name,
      title: entry.title,
      state: entry.state as OpenMausBotDelegatedTaskState,
      state_at: entry.state_at,
      ...(waitingOn ? { waiting_on: waitingOn } : {}),
      why: entry.why,
      details_available: entry.details_available,
      status_consistent: entry.status_consistent,
      result_report: entry.result_report,
      result_verified: false,
      evidence,
      evidence_truncated: entry.evidence_truncated,
      can_stop: entry.can_stop === true,
      ...(entry.can_stop ? { stop_guard: entry.stop_guard as string } : {}),
      stop_unavailable_reason: entry.can_stop ? '' : 'no_guarded_active_turn_snapshot',
    });
  }
  return { main_bot_id: value.main_bot_id, conversation_id: value.conversation_id, items, truncated: value.truncated, as_of: value.as_of };
}

function parseOpenMausBotRoutinePage(value: unknown, expectedBotID: string): OpenMausBotRoutinePage | null {
  if (!isRecord(value) || value.bot_id !== expectedBotID || !isTimestampString(value.as_of) ||
    !Array.isArray(value.items) || typeof value.truncated !== 'boolean') return null;
  const items: OpenMausBotRoutine[] = [];
  const runStatuses = ['queued', 'running', 'waiting', 'completed', 'failed', 'cancelled', 'missed', 'unknown'] as const;
  const scheduleTypes = ['cron', 'limit_reset', 'once', 'daily', 'interval'] as const;
  for (const entry of value.items) {
    const scheduleType = isRecord(entry) ? scheduleTypes.find((type) => type === entry.schedule_type) : undefined;
    if (!isRecord(entry) || typeof entry.id !== 'string' || typeof entry.name !== 'string' ||
      typeof entry.enabled !== 'boolean' || !scheduleType ||
      !isTimestampString(entry.updated_at) || (entry.next_run_at !== undefined && entry.next_run_at !== null && !isTimestampString(entry.next_run_at)) ||
      !Array.isArray(entry.last_runs)) return null;
    const runs: OpenMausBotRoutineRunSummary[] = [];
    for (const run of entry.last_runs) {
      if (!isRecord(run) || typeof run.id !== 'string' || !runStatuses.includes(String(run.status) as typeof runStatuses[number]) ||
        !isTimestampString(run.scheduled_at) || (run.started_at !== undefined && !isTimestampString(run.started_at)) ||
        (run.finished_at !== undefined && !isTimestampString(run.finished_at))) return null;
      runs.push({ id: run.id, status: run.status as OpenMausBotRoutineRunSummary['status'], scheduled_at: run.scheduled_at,
        ...(typeof run.started_at === 'string' ? { started_at: run.started_at } : {}),
        ...(typeof run.finished_at === 'string' ? { finished_at: run.finished_at } : {}) });
    }
    items.push({ id: entry.id, name: entry.name, enabled: entry.enabled, schedule_type: scheduleType,
      updated_at: entry.updated_at, last_runs: runs, ...(isTimestampString(entry.next_run_at) ? { next_run_at: entry.next_run_at } : {}) });
  }
  return { bot_id: value.bot_id, as_of: value.as_of, items, truncated: value.truncated };
}

const openMausBotTaskSources: readonly OpenMausBotTaskSource[] = ['handoff', 'wire_task', 'routine_run'];
const openMausBotTaskStatuses: readonly OpenMausBotTaskStatus[] = ['running', 'ended', 'unknown'];
const openMausBotTaskStatusDetails: readonly OpenMausBotTaskStatusDetail[] = [
  'claimed', 'working', 'waiting', 'done', 'failed', 'queued', 'running', 'completed',
  'cancelled', 'missed', 'closed', 'archived', 'unknown',
];
const openMausBotRunningDetails = new Set<OpenMausBotTaskStatusDetail>(['claimed', 'working', 'waiting', 'queued', 'running']);
const openMausBotEndedDetails = new Set<OpenMausBotTaskStatusDetail>(['done', 'failed', 'completed', 'cancelled', 'missed']);

function parseOpenMausBotTaskPage(value: unknown): OpenMausBotTaskPage | null {
  if (!isRecord(value) || !Array.isArray(value.items) || !isTimestampString(value.as_of) ||
    typeof value.has_more !== 'boolean' || (value.next_cursor != null && typeof value.next_cursor !== 'string') ||
    !Number.isSafeInteger(value.history_window_days) || Number(value.history_window_days) < 1 ||
    typeof value.truncated !== 'boolean') return null;
  if (value.has_more && (typeof value.next_cursor !== 'string' || !value.next_cursor)) return null;
  const items: OpenMausBotTask[] = [];
  for (const entry of value.items) {
    if (!isRecord(entry) || typeof entry.id !== 'string' || !entry.id || entry.id.length > 512 ||
      typeof entry.bot_id !== 'string' || !entry.bot_id || entry.bot_id.length > 256 ||
      typeof entry.bot_name !== 'string' || entry.bot_name.length > 80 ||
      typeof entry.title !== 'string' || entry.title.length > 512 ||
      !openMausBotTaskSources.includes(entry.source as OpenMausBotTaskSource) ||
      !openMausBotTaskStatuses.includes(entry.status as OpenMausBotTaskStatus) ||
      !openMausBotTaskStatusDetails.includes(entry.status_detail as OpenMausBotTaskStatusDetail)) return null;
    const source = entry.source as OpenMausBotTaskSource;
    const status = entry.status as OpenMausBotTaskStatus;
    const statusDetail = entry.status_detail as OpenMausBotTaskStatusDetail;
    if ((status === 'running' && !openMausBotRunningDetails.has(statusDetail)) ||
      (status === 'ended' && !openMausBotEndedDetails.has(statusDetail))) return null;
    if (entry.updated_at !== undefined && !isTimestampString(entry.updated_at)) return null;
    for (const key of ['thread_id', 'conversation_id', 'routine_id', 'routine_run_id'] as const) {
      if (entry[key] !== undefined && (typeof entry[key] !== 'string' || !entry[key] || entry[key].length > 512)) return null;
    }
    if (entry.why !== undefined && (typeof entry.why !== 'string' || entry.why.length > 160)) return null;
    // Older servers and unmapped/archived parent conversations omit the entire link.
    const parent = source === 'handoff' && typeof entry.main_bot_id === 'string' && /^bot_[a-f0-9]{32}$/.test(entry.main_bot_id) &&
      typeof entry.main_conversation_id === 'string' && /^c[a-z0-9]{7}$/.test(entry.main_conversation_id) &&
      typeof entry.delegation_id === 'string' && /^[A-Za-z0-9_.:-]{1,128}$/.test(entry.delegation_id)
      ? { main_bot_id: entry.main_bot_id, main_conversation_id: entry.main_conversation_id, delegation_id: entry.delegation_id }
      : {};
    let waitingOn: OpenMausBotTask['waiting_on'];
    if (entry.waiting_on !== undefined) {
      if (!isRecord(entry.waiting_on) || (entry.waiting_on.kind !== 'bot' && entry.waiting_on.kind !== 'person') ||
        (entry.waiting_on.name !== undefined && (typeof entry.waiting_on.name !== 'string' || entry.waiting_on.name.length > 80))) return null;
      waitingOn = { kind: entry.waiting_on.kind, ...(typeof entry.waiting_on.name === 'string' ? { name: entry.waiting_on.name } : {}) };
    }
    items.push({
      id: entry.id, source, bot_id: entry.bot_id, bot_name: entry.bot_name, title: entry.title,
      status, status_detail: statusDetail, ...parent,
      ...(typeof entry.updated_at === 'string' ? { updated_at: entry.updated_at } : {}),
      ...(typeof entry.thread_id === 'string' ? { thread_id: entry.thread_id } : {}),
      ...(typeof entry.conversation_id === 'string' ? { conversation_id: entry.conversation_id } : {}),
      ...(typeof entry.routine_id === 'string' ? { routine_id: entry.routine_id } : {}),
      ...(typeof entry.routine_run_id === 'string' ? { routine_run_id: entry.routine_run_id } : {}),
      ...(waitingOn ? { waiting_on: waitingOn } : {}),
      ...(typeof entry.why === 'string' ? { why: entry.why } : {}),
    });
  }
  return {
    items, next_cursor: typeof value.next_cursor === 'string' ? value.next_cursor : null,
    has_more: value.has_more, as_of: value.as_of, history_window_days: Number(value.history_window_days), truncated: value.truncated,
  };
}

export function openMausBotTaskFeedQueryKey(userID: string, botID?: string) {
  return ['openmausbot-task-feed', userID, botID || 'all'] as const;
}

export function listOpenMausBotTasks(input: { botID?: string; cursor?: string | null; limit?: number } = {}) {
  const limit = input.limit ?? 50;
  if (!Number.isSafeInteger(limit) || limit < 1 || limit > 100 ||
    (input.botID !== undefined && !input.botID) || (input.cursor !== undefined && input.cursor !== null && !input.cursor)) {
    return Promise.reject(new ApiError({ message: '任务列表范围或分页参数无效', code: 'invalid_argument', status: 400 }));
  }
  const params = new URLSearchParams({ limit: String(limit) });
  if (input.botID) params.set('bot_id', input.botID);
  if (input.cursor) params.set('cursor', input.cursor);
  return requestOpenMausBotJSON<unknown>(`/api/bot-tasks?${params.toString()}`).then((value) => {
    const page = parseOpenMausBotTaskPage(value);
    if (!page || (input.botID && page.items.some((item) => item.bot_id !== input.botID))) {
      throw new ApiError({ message: '服务器返回的 Bot 任务状态无法读取', code: 'internal', status: 502 });
    }
    return page;
  });
}

const taskEventKinds: readonly OpenMausBotTaskEvent['kind'][] = [
  'start', 'request', 'approval', 'question', 'tool', 'activity', 'reply', 'handoff', 'finish',
];
const taskEventOutcomes: readonly OpenMausBotTaskEvent['outcome'][] = ['ok', 'failed', 'cancelled', 'pending', 'unknown'];

function parseTaskEvent(value: unknown): OpenMausBotTaskEvent | null {
  if (!isRecord(value) || !taskEventKinds.includes(value.kind as OpenMausBotTaskEvent['kind']) ||
    typeof value.title !== 'string' || !value.title.trim()) return null;
  // Keep the cache as narrow as the visible timeline. Never retain raw tool payloads.
  const event: OpenMausBotTaskEvent = { kind: value.kind as OpenMausBotTaskEvent['kind'], title: value.title };
  if (value.at !== undefined) {
    if (!isTimestampString(value.at)) return null;
    event.at = value.at;
  }
  if (value.outcome !== undefined) {
    if (!taskEventOutcomes.includes(value.outcome as OpenMausBotTaskEvent['outcome'])) return null;
    event.outcome = value.outcome as OpenMausBotTaskEvent['outcome'];
  }
  for (const key of ['tool_name', 'detail'] as const) {
    if (value[key] === undefined) continue;
    if (typeof value[key] !== 'string') return null;
    event[key] = value[key];
  }
  for (const key of ['input_size', 'output_size'] as const) {
    const size = value[key];
    if (size === undefined) continue;
    if (typeof size !== 'number' || !Number.isSafeInteger(size) || size < 0) return null;
    event[key] = size;
  }
  if (value.clipped !== undefined) {
    if (typeof value.clipped !== 'boolean') return null;
    event.clipped = value.clipped;
  }
  return event;
}

export async function getOpenMausBotTaskTimeline(input: {
  botID: string; taskID: string; signal?: AbortSignal;
}): Promise<OpenMausBotTaskTimeline> {
  const { botID, taskID, signal } = input;
  if (!botID || !taskID) throw new ApiError({ code: 'invalid_argument', status: 400, message: '缺少任务信息' });
  const params = new URLSearchParams({ bot_id: botID, task_id: taskID });
  const data = await requestOpenMausBotJSON<unknown>(`/api/bot-tasks/timeline?${params}`, { signal, cache: 'no-store' });
  if (!isRecord(data) || data.bot_id !== botID || data.task_id !== taskID) {
    throw new ApiError({ code: 'task_mismatch', status: 502, message: '无法核对任务归属' });
  }
  const invalid = () => new ApiError({ code: 'invalid_timeline', status: 502, message: '无法读取执行过程' });
  if (typeof data.truncated !== 'boolean' || typeof data.linked !== 'boolean' || !Array.isArray(data.items)) throw invalid();
  const items: OpenMausBotTaskEvent[] = [];
  for (const value of data.items) {
    const event = parseTaskEvent(value);
    if (!event) throw invalid();
    items.push(event);
  }
  return { bot_id: botID, task_id: taskID, items, truncated: data.truncated, linked: data.linked };
}

function isOpenMausBotConversationRequest(value: unknown): value is OpenMausBotConversationRequest {
  return isRecord(value) && typeof value.bot_id === 'string' && typeof value.conversation_id === 'string' &&
    typeof value.revision === 'string' && /^[a-f0-9]{64}$/u.test(value.revision) &&
    typeof value.request_id === 'string' && typeof value.message_id === 'string' &&
    ['permission', 'question', 'unknown'].includes(String(value.kind)) &&
    ['pending', 'settled', 'read_only'].includes(String(value.state)) &&
    typeof value.title === 'string' && typeof value.summary === 'string' && Array.isArray(value.options) &&
    value.options.every((option) => typeof option === 'string') && typeof value.tool === 'string' &&
    typeof value.answered === 'string' && typeof value.answered_text === 'string' && typeof value.read_only_reason === 'string';
}

function validateActionReceipt(value: unknown, key: 'request_id' | 'client_message_id', id: string, states: readonly string[]): OpenMausBotRequestActionReceipt {
  if (!isRecord(value) || typeof value.state !== 'string' || value[key] !== id || !states.includes(value.state) ||
    (value.request_id !== undefined && typeof value.request_id !== 'string') ||
    (value.client_message_id !== undefined && typeof value.client_message_id !== 'string')) {
    throw new ApiError({ message: '服务器返回的操作状态无法读取', code: 'internal', status: 502 });
  }
  return value as OpenMausBotRequestActionReceipt;
}

function openMausBotConversationRequestPath(botID: string, conversationID: string, requestID: string) {
  return `/api/bots/${encodeURIComponent(botID)}/conversations/${encodeURIComponent(conversationID)}/requests/${encodeURIComponent(requestID)}`;
}

export function listOpenMausBotDelegatedTasks(input: { botID: string; conversationID: string }) {
  const path = `/api/bots/${encodeURIComponent(input.botID)}/conversations/${encodeURIComponent(input.conversationID)}/delegated-tasks`;
  return requestOpenMausBotJSON<unknown>(path).then((value) => {
    const page = parseOpenMausBotDelegatedTaskPage(value);
    if (!page) throw new ApiError({ message: '服务器返回的协作任务状态无法读取', code: 'internal', status: 502 });
    return page;
  });
}

export function listOpenMausBotRoutines(botID: string) {
  return requestOpenMausBotJSON<unknown>(`/api/bots/${encodeURIComponent(botID)}/routines`).then((value) => {
    const page = parseOpenMausBotRoutinePage(value, botID);
    if (!page) throw new ApiError({ message: '服务器返回的 OpenMausBot 计划无法读取', code: 'internal', status: 502 });
    return page;
  });
}

export async function setOpenMausBotRoutineEnabled(input: {
  botID: string; routineID: string; enabled: boolean; expectedUpdatedAt: number;
}): Promise<OpenMausBotRoutineEnabledState> {
  if (!Number.isSafeInteger(input.expectedUpdatedAt) || input.expectedUpdatedAt < 1) {
    throw new ApiError({ message: '计划状态版本无效，请刷新后重试', code: 'invalid_argument', status: 400 });
  }
  const path = `/api/bots/${encodeURIComponent(input.botID)}/routines/${encodeURIComponent(input.routineID)}/enabled`;
  const value = await requestOpenMausBotJSON<unknown>(path, {
    method: 'PATCH',
    body: JSON.stringify({ enabled: input.enabled, expected_updated_at: input.expectedUpdatedAt }),
  });
  const state = isRecord(value) ? value : null;
  if (!state || state.bot_id !== input.botID || state.id !== input.routineID || state.enabled !== input.enabled ||
    typeof state.updated_at !== 'number' || !Number.isSafeInteger(state.updated_at) || state.updated_at < 1 ||
    !(state.next_run_at === null || (typeof state.next_run_at === 'number' && Number.isSafeInteger(state.next_run_at) && state.next_run_at > 0))) {
    throw new ApiError({ message: '服务器返回的计划状态与请求不一致，请刷新后重试', code: 'internal', status: 502 });
  }
  return state as OpenMausBotRoutineEnabledState;
}

export async function createOpenMausBotRoutine(input: {
  botID: string; requestID: string; name: string; prompt: string; schedule: OpenMausBotRoutineScheduleInput;
}): Promise<OpenMausBotRoutine> {
  if (!/^bot_[a-f0-9]{32}$/.test(input.botID) || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(input.requestID) ||
    !input.name.trim() || input.name.length > 120 || !input.prompt.trim() || input.prompt.length > 20_000) {
    throw new ApiError({ message: '计划信息无效，请检查名称和执行内容。', code: 'invalid_argument', status: 400 });
  }
  const path = `/api/bots/${encodeURIComponent(input.botID)}/routines`;
  const value = await requestOpenMausBotJSON<unknown>(path, {
    method: 'POST', body: JSON.stringify({ request_id: input.requestID, name: input.name, prompt: input.prompt, schedule: input.schedule }),
  });
  const envelope = isRecord(value) && isRecord(value.routine) ? value.routine : value;
  const page = parseOpenMausBotRoutinePage({
    bot_id: input.botID,
    as_of: new Date().toISOString(),
    truncated: false,
    items: [{ ...((isRecord(envelope) ? envelope : {}) as Record<string, unknown>), last_runs: isRecord(envelope) && Array.isArray(envelope.last_runs) ? envelope.last_runs : [] }],
  }, input.botID);
  const created = page?.items[0];
  if (!created) throw new ApiError({ message: '服务器返回的计划状态无法确认，请刷新计划列表。', code: 'internal', status: 502 });
  return created;
}

export async function runOpenMausBotRoutine(input: {
  botID: string; routineID: string; requestID: string; expectedUpdatedAt: number;
}): Promise<OpenMausBotRoutineRunResult> {
  if (!/^bot_[a-f0-9]{32}$/.test(input.botID) || !/^[A-Za-z0-9_.:-]{1,128}$/.test(input.routineID) ||
    !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(input.requestID) ||
    !Number.isSafeInteger(input.expectedUpdatedAt) || input.expectedUpdatedAt < 1) {
    throw new ApiError({ message: '计划版本或请求编号无效，请刷新后重试。', code: 'invalid_argument', status: 400 });
  }
  const path = `/api/bots/${encodeURIComponent(input.botID)}/routines/${encodeURIComponent(input.routineID)}/runs`;
  const value = await requestOpenMausBotJSON<unknown>(path, {
    method: 'POST', body: JSON.stringify({ request_id: input.requestID, expected_updated_at: input.expectedUpdatedAt }),
  });
  const envelope = isRecord(value) ? value : null;
  const run = envelope && isRecord(envelope.run) ? envelope.run : null;
  const statuses: OpenMausBotRoutineRunSummary['status'][] = ['queued', 'running', 'waiting', 'completed', 'failed', 'cancelled', 'missed', 'unknown'];
  if (!envelope || envelope.bot_id !== input.botID || envelope.routine_id !== input.routineID || !run || typeof run.id !== 'string' ||
    !statuses.includes(String(run.status) as OpenMausBotRoutineRunSummary['status']) || !isTimestampString(run.scheduled_at) ||
    (run.started_at !== undefined && !isTimestampString(run.started_at)) || (run.finished_at !== undefined && !isTimestampString(run.finished_at))) {
    throw new ApiError({ message: '服务器返回的运行记录与请求不匹配，请刷新任务列表确认结果。', code: 'internal', status: 502 });
  }
  return {
    bot_id: input.botID,
    routine_id: input.routineID,
    run: { id: run.id, status: run.status as OpenMausBotRoutineRunSummary['status'], scheduled_at: run.scheduled_at,
      ...(typeof run.started_at === 'string' ? { started_at: run.started_at } : {}),
      ...(typeof run.finished_at === 'string' ? { finished_at: run.finished_at } : {}) },
  };
}

export function getOpenMausBotConversationRequest(input: { botID: string; conversationID: string; requestID: string }) {
  return requestOpenMausBotJSON<unknown>(openMausBotConversationRequestPath(input.botID, input.conversationID, input.requestID)).then((value) => {
    if (!isOpenMausBotConversationRequest(value)) {
      throw new ApiError({ message: '服务器返回的请求卡片无法读取', code: 'internal', status: 502 });
    }
    return value;
  });
}

export function respondOpenMausBotConversationRequest(input: {
  botID: string; conversationID: string; requestID: string; revision: string; behavior: 'allow' | 'deny' | 'answer'; message?: string;
}) {
  const path = `${openMausBotConversationRequestPath(input.botID, input.conversationID, input.requestID)}/responses`;
  return requestOpenMausBotJSON<unknown>(path, {
    method: 'POST', body: JSON.stringify({ revision: input.revision, behavior: input.behavior, ...(input.message ? { message: input.message } : {}) }),
  }).then((value) => validateActionReceipt(value, 'request_id', input.requestID, ['submitted', 'already_settled', 'unknown']));
}

export function stopOpenMausBotMessage(input: { botID: string; conversationID: string; clientMessageID: string }) {
  const path = `/api/bots/${encodeURIComponent(input.botID)}/conversations/${encodeURIComponent(input.conversationID)}/stop`;
  return requestOpenMausBotJSON<unknown>(path, {
    method: 'POST', body: JSON.stringify({ client_message_id: input.clientMessageID }),
  }).then((value) => validateActionReceipt(value, 'client_message_id', input.clientMessageID, ['stop_requested', 'already_stopped', 'unknown']));
}

export async function listOpenMausBots(): Promise<{ items: OpenMausBot[] }> {
  const items: OpenMausBot[] = [];
  const seenBotIDs = new Set<string>();
  const seenCursors = new Set<string>();
  let cursor: string | undefined;
  for (;;) {
    const query = new URLSearchParams({ limit: '100' });
    if (cursor) query.set('cursor', cursor);
    const page = await requestOpenMausBotJSON<components['schemas']['OpenMausBotPage']>(`/api/bots?${query}`);
    if (!Array.isArray(page.items) || page.items.length > 100 ||
      (page.next_cursor !== null && typeof page.next_cursor !== 'string')) {
      throw new ApiError({ message: 'OpenMausBot 列表分页响应无效', code: 'internal', status: 502 });
    }
    for (const bot of page.items) {
      if (!bot || typeof bot.id !== 'string' || seenBotIDs.has(bot.id)) {
        throw new ApiError({ message: 'OpenMausBot 列表分页包含重复或无效 Bot', code: 'internal', status: 502 });
      }
      seenBotIDs.add(bot.id);
      items.push(bot);
    }
    if (page.next_cursor === null) return { items };
    if (page.next_cursor.length === 0 || page.items.length === 0 || page.next_cursor === cursor || seenCursors.has(page.next_cursor)) {
      throw new ApiError({ message: 'OpenMausBot 列表分页游标未前进', code: 'internal', status: 502 });
    }
    seenCursors.add(page.next_cursor);
    cursor = page.next_cursor;
  }
}

export function createOpenMausBot(input: { name: string; description: string; idempotencyKey: string }) {
  return api.POST('/api/bots', {
    params: { header: { 'Idempotency-Key': input.idempotencyKey } },
    body: { name: input.name, description: input.description },
  }).then(unwrapApiResponse);
}

export function updateOpenMausBot(input: { id: string; name: string; description: string }) {
  return api.PATCH('/api/bots/{id}', {
    params: { path: { id: input.id } },
    body: { name: input.name, description: input.description },
  }).then(unwrapApiResponse);
}

/** Changes a Bot to use one of the current user's verified Morde model connections. Only the connection ID crosses the Bot bridge. */
export async function updateOpenMausBotModel(input: { id: string; modelID: string }): Promise<void> {
  const path = `/api/bots/${encodeURIComponent(input.id)}/model`;
  const selection: components['schemas']['OpenMausBotModelSelection'] = { instanceId: 'morde', model: input.modelID };
  const value = await requestOpenMausBotJSON<unknown>(path, {
    method: 'PATCH', body: JSON.stringify(selection),
  });
  const bot = isRecord(value) && isRecord(value.bot) ? value.bot : null;
  const modelSelection = bot && isRecord(bot.modelSelection) ? bot.modelSelection : null;
  if (!bot || bot.id !== input.id || modelSelection?.instanceId !== 'morde' || modelSelection.model !== input.modelID) {
    throw new ApiError({ message: 'OpenMausBot 返回的模型设置与请求不一致', code: 'internal', status: 502 });
  }
}

export function listOpenMausBotConversations(botID: string) {
  return api.GET('/api/bots/{id}/conversations', { params: { path: { id: botID } } }).then(unwrapApiResponse);
}

export function createOpenMausBotConversation(input: { botID: string; title: string; idempotencyKey: string }) {
  return api.POST('/api/bots/{id}/conversations', {
    params: { path: { id: input.botID }, header: { 'Idempotency-Key': input.idempotencyKey } },
    body: { title: input.title },
  }).then(unwrapApiResponse);
}

export function updateOpenMausBotConversation(input: { botID: string; conversationID: string; title: string }) {
  return api.PATCH('/api/bots/{id}/conversations/{conversation_id}', {
    params: { path: { id: input.botID, conversation_id: input.conversationID } },
    body: { title: input.title },
  }).then(unwrapApiResponse);
}

export function listOpenMausBotMessages(input: { botID: string; conversationID: string; before?: string; limit?: number }) {
  return api.GET('/api/bots/{id}/conversations/{conversation_id}/messages', {
    params: {
      path: { id: input.botID, conversation_id: input.conversationID },
      query: { limit: input.limit ?? 100, ...(input.before ? { before: input.before } : {}) },
    },
  }).then(unwrapApiResponse);
}

export function sendOpenMausBotMessage(input: {
  delegated_bot_ids?: string[];
  workspace_file?: components['schemas']['OpenMausBotWorkspaceFileReference'];
  botID: string; conversationID: string; clientMessageID: string; idempotencyKey: string; text: string;
}) {
  return api.POST('/api/bots/{id}/conversations/{conversation_id}/messages', {
    params: { path: { id: input.botID, conversation_id: input.conversationID }, header: { 'Idempotency-Key': input.idempotencyKey } },
    body: { client_message_id: input.clientMessageID, text: input.text,
      ...(input.delegated_bot_ids && { delegated_bot_ids: input.delegated_bot_ids }),
      ...(input.workspace_file && { workspace_file: input.workspace_file }) },
  }).then(unwrapApiResponse);
}

export async function openOpenMausBotConversationEvents(input: {
  botID: string; conversationID: string; since?: string; signal: AbortSignal;
}): Promise<Response> {
  const query = new URLSearchParams();
  if (input.since) query.set('since', input.since);
  const suffix = query.size ? `?${query.toString()}` : '';
  const path = `/api/bots/${encodeURIComponent(input.botID)}/conversations/${encodeURIComponent(input.conversationID)}/events${suffix}`;
  const response = await requestFetch(path, { method: 'GET', headers: { Accept: 'text/event-stream' }, signal: input.signal });
  if (response.ok) return response;
  let message = '暂时无法连接此会话。';
  const body: unknown = await response.json().catch(() => null);
  if (body && typeof body === 'object' && 'error' in body) {
    const error = (body as { error?: unknown }).error;
    if (error && typeof error === 'object' && 'message' in error && typeof (error as { message?: unknown }).message === 'string') {
      message = (error as { message: string }).message;
    }
  }
  throw new Error(message);
}

export type OpenMausBotStreamEvent = ServerSentEvent & { dataValue?: Record<string, unknown> };

export function readOpenMausBotStreamEvent(event: ServerSentEvent): OpenMausBotStreamEvent {
  try {
    const dataValue: unknown = JSON.parse(event.data);
    if (dataValue && typeof dataValue === 'object' && !Array.isArray(dataValue)) return { ...event, dataValue: dataValue as Record<string, unknown> };
  } catch { /* An invalid frame is ignored and the transcript query remains authoritative. */ }
  return event;
}

type PendingRequestPage = components['schemas']['OpenMausBotPendingRequestPage'];

export async function listOpenMausBotPendingRequests(cursor: string, signal?: AbortSignal): Promise<PendingRequestPage> {
  const query = new URLSearchParams({ limit: '20' });
  if (cursor) query.set('cursor', cursor);
  const page = await requestOpenMausBotJSON<PendingRequestPage>(`/api/bot-requests?${query}`, { signal });
  const invalid = () => new ApiError({ status: 502, code: 'invalid_response', message: '待处理数据不完整，请刷新。' });
  if (!Array.isArray(page.items) || page.items.length > 20 || !isTimestampString(page.as_of) ||
    !Number.isSafeInteger(page.pending_count) || page.pending_count < page.items.length ||
    typeof page.has_more !== 'boolean' || typeof page.next_cursor !== 'string' || page.next_cursor.length > 2048 ||
    page.has_more !== Boolean(page.next_cursor) || (page.has_more && page.next_cursor === cursor) ||
    (!cursor && !page.has_more && page.pending_count !== page.items.length)) throw invalid();
  for (const item of page.items) {
    if (!isRecord(item) || typeof item.bot_id !== 'string' || !/^bot_[a-f0-9]{32}$/u.test(item.bot_id) ||
      typeof item.conversation_id !== 'string' || !/^c[a-z0-9]{7}$/u.test(item.conversation_id) ||
      typeof item.request_id !== 'string' || !/^[A-Za-z0-9_.:-]{1,128}$/u.test(item.request_id) || ['.', '..'].includes(item.request_id) ||
      typeof item.message_id !== 'string' || !/^[A-Za-z0-9_-]{8,128}$/u.test(item.message_id) ||
      !['permission', 'question'].includes(item.kind) || !isTimestampString(item.at) ||
      typeof item.bot_name !== 'string' || !item.bot_name || item.bot_name.length > 80 ||
      typeof item.title !== 'string' || !item.title || item.title.length > 1000 ||
      typeof item.summary !== 'string' || item.summary.length > 10000 ||
      (item.tool !== undefined && (typeof item.tool !== 'string' || item.tool.length > 256)) ||
      !Array.isArray(item.options) || item.options.length > 8 ||
      !item.options.every((option) => typeof option === 'string' && option.length > 0 && option.length <= 256)) throw invalid();
  }
  return page;
}

export async function stopOpenMausBotDelegation(botID: string, conversationID: string, item: OpenMausBotDelegatedTask) {
  if (!item.can_stop || !item.stop_guard) throw new Error('Delegation is not active');
  const response = await requestFetch(`/api/bots/${encodeURIComponent(botID)}/conversations/${encodeURIComponent(conversationID)}/delegated-tasks/stop`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ delegation_id: item.delegation_id, collaborator_bot_id: item.collaborator_bot_id, stop_guard: item.stop_guard }),
  });
  if (response.status !== 204) throw new Error('Stop was not confirmed');
}
