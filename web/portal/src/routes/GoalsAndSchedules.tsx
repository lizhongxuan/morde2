import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useLocation } from 'react-router';
import type { components } from '../api/schema';
import { ApiError, api, unwrapApiResponse } from '../api/client';
import { errorMessage, isTransientNetworkError } from '../api/errors';
import { errorDetails, newIdempotencyKey, portalApi } from '../app/api';
import { useAuth } from '../app/auth';
import { ScreenPagination } from '../components/ScreenPagination';
import { FloatingError, FloatingNotice } from '../components/FloatingError';
import { OpenMausBotRoutines } from '../components/OpenMausBotRoutines';
import './GoalsAndSchedules.css';

type GoalBody = components['schemas']['GoalBody'];
type GoalStep = components['schemas']['GoalStep'];
type PersonalObject = components['schemas']['PersonalObject'];
type GoalRecord = Omit<PersonalObject, 'body' | 'object_type'> & { object_type: 'goal'; body: GoalBody };
type Schedule = components['schemas']['Schedule'];
type ScheduleRun = components['schemas']['ScheduleRun'];
type ScheduleCreateRequest = components['schemas']['ScheduleCreateRequest'];
type ScheduleUpdateRequest = components['schemas']['ScheduleUpdateRequest'];
type ScheduleFields = Omit<ScheduleCreateRequest, 'observation' | 'host_id'> & { host_id?: string | null };
type EventTrigger = components['schemas']['EventTrigger'];
type Monitor = components['schemas']['Monitor'];
type MonitorControlKind = components['schemas']['MonitorControlRequest']['action'];
type MonitorCondition = components['schemas']['MonitorCondition'];
type MonitorAction = components['schemas']['MonitorAction'];
type MonitorActionKind = Exclude<MonitorAction['kind'], 'create_task'>;
type MonitorTaskCondition = components['schemas']['MonitorTaskCondition'];
type MonitorAgentState = NonNullable<MonitorTaskCondition['expected_agent_state']>;
type Conversation = Awaited<ReturnType<typeof portalApi.conversations>>['items'][number];
type Workspace = Awaited<ReturnType<typeof portalApi.workspaces>>['items'][number];
type ScheduleStatusChange = { id: string; expectedVersion: number } & (
  | { action: 'enable' | 'disable'; currentRunAction?: undefined; expectedRunID?: undefined }
  | { action: 'disable'; currentRunAction: 'continue'; expectedRunID?: undefined }
  | { action: 'disable'; currentRunAction: 'cancel'; expectedRunID: string }
);
type GoalCreateAttempt = { ownerID: string; id: string; idempotencyKey: string; body: GoalBody; unknown: boolean };
type ScheduleCreateAttempt = { ownerID: string; idempotencyKey: string; body: ScheduleCreateRequest; unknown: boolean };
type ScheduleActionFailure = { error: unknown; checking: boolean; checkFailed: boolean };
type CreateAttemptKind = 'goal' | 'schedule';
type CreateAttemptStorage<T> = {
  ownerID: string | null;
  storageKey: string | null;
  status: 'ready' | 'unavailable' | 'corrupt' | 'cleanup-required';
  cleanupOutcome?: 'succeeded' | 'rejected';
  attempt: T | null;
};
type ScheduleRuleOption = { candidateID: string; revision: number; sourceMemoryID: string; sourceMemoryRevision: number; label: string };
type Host = Awaited<ReturnType<typeof portalApi.hosts>>['items'][number];
type AvailableModel = Awaited<ReturnType<typeof loadAvailableModels>>['items'][number];

async function loadAvailableModels() {
  return unwrapApiResponse(await api.GET('/api/available-models'));
}

function makeID(prefix: string) {
  const uuid = globalThis.crypto?.randomUUID?.();
  return uuid ? `${prefix}_${uuid}` : `${prefix}_${Date.now()}_${Math.random().toString(36).slice(2)}`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function createAttemptStorageKey(kind: CreateAttemptKind, ownerID: string) {
  return `morde.pending-create.v1:${kind}:${encodeURIComponent(ownerID)}`;
}

function isIdempotencyIdentity(id: unknown) {
  return typeof id === 'string' && id.length > 0 && id.length <= 256 && /^[A-Za-z0-9_-]+$/u.test(id);
}

function hasOnlyKeys(value: Record<string, unknown>, allowed: string[]) {
  return Object.keys(value).every((key) => allowed.includes(key));
}

function isGoalCreateAttempt(value: unknown): value is Omit<GoalCreateAttempt, 'ownerID' | 'unknown'> {
  if (!isRecord(value) || !hasOnlyKeys(value, ['id', 'idempotencyKey', 'body']) ||
    typeof value.id !== 'string' || !/^goal_[A-Za-z0-9_-]{1,240}$/u.test(value.id) ||
    !isIdempotencyIdentity(value.idempotencyKey) || !isRecord(value.body) ||
    !hasOnlyKeys(value.body, ['title', 'description', 'status', 'steps', 'related_material_ids'])) return false;
  const body = value.body;
  return typeof body.title === 'string' && typeof body.description === 'string' &&
    body.status === 'active' && Array.isArray(body.steps) && body.steps.length === 0 &&
    Array.isArray(body.related_material_ids) && body.related_material_ids.length === 0;
}

function isScheduleCreateAttempt(value: unknown): value is Omit<ScheduleCreateAttempt, 'ownerID' | 'unknown'> {
  if (!isRecord(value) || !hasOnlyKeys(value, ['idempotencyKey', 'body']) ||
    !isIdempotencyIdentity(value.idempotencyKey) || !isRecord(value.body) ||
    !hasOnlyKeys(value.body, ['host_id', 'model_id', 'objective', 'file_delivery_intent', 'timing', 'budget', 'misfire_policy', 'notification_events', 'personal_rule'])) return false;
  const body = value.body;
  const timing = body.timing;
  const budget = body.budget;
  const timingIsValid = isRecord(timing) && typeof timing.kind === 'string' &&
    ((timing.kind === 'once' && typeof timing.run_at === 'string' && typeof timing.time_zone === 'string') ||
      ((timing.kind === 'daily' || timing.kind === 'weekly') && typeof timing.starts_on === 'string' &&
        typeof timing.local_time === 'string' && typeof timing.time_zone === 'string' &&
        (timing.kind !== 'weekly' || (Array.isArray(timing.weekdays) && timing.weekdays.every((day) => Number.isInteger(day))))) ||
      (timing.kind === 'every_n_hours' && Number.isInteger(timing.interval_hours) && typeof timing.time_zone === 'string' &&
        (timing.anchor_at === undefined || typeof timing.anchor_at === 'string'))) &&
    hasOnlyKeys(timing, timing.kind === 'once' ? ['kind', 'run_at', 'time_zone']
      : timing.kind === 'daily' ? ['kind', 'starts_on', 'local_time', 'time_zone']
        : timing.kind === 'weekly' ? ['kind', 'starts_on', 'local_time', 'time_zone', 'weekdays']
          : ['kind', 'interval_hours', 'anchor_at', 'time_zone']);
  const budgetIsValid = isRecord(budget) && Number.isInteger(budget.active_seconds) &&
    Number.isInteger(budget.tool_calls) && Number.isInteger(budget.model_tokens) &&
    hasOnlyKeys(budget, ['active_seconds', 'tool_calls', 'model_tokens']);
  const personalRuleIsValid = body.personal_rule === undefined || body.personal_rule === null ||
    (isRecord(body.personal_rule) && hasOnlyKeys(body.personal_rule, ['candidate_id', 'candidate_revision']) &&
      typeof body.personal_rule.candidate_id === 'string' && Number.isInteger(body.personal_rule.candidate_revision));
  return typeof body.model_id === 'string' && body.model_id.length > 0 && typeof body.objective === 'string' &&
    timingIsValid && budgetIsValid &&
    (body.host_id === undefined || body.host_id === null || typeof body.host_id === 'string') &&
    (body.title === undefined || typeof body.title === 'string') &&
    (body.file_delivery_intent === undefined || ['none', 'required', 'unclear'].includes(String(body.file_delivery_intent))) &&
    (body.misfire_policy === undefined || ['skip', 'run_once'].includes(String(body.misfire_policy))) &&
    (body.notification_events === undefined || (Array.isArray(body.notification_events) && body.notification_events.every((event) => ['completed', 'failed', 'waiting_user'].includes(String(event))))) &&
    personalRuleIsValid;
}

function readPendingCreateAttempt<T extends { ownerID: string; unknown: boolean }>(
  kind: CreateAttemptKind,
  ownerID: string | null,
  validate: (value: unknown) => value is Omit<T, 'ownerID' | 'unknown'>,
): CreateAttemptStorage<T> {
  if (!ownerID || typeof window === 'undefined') return { ownerID, storageKey: null, status: 'unavailable', attempt: null };
  const storageKey = createAttemptStorageKey(kind, ownerID);
  let raw: string | null;
  try {
    raw = window.localStorage.getItem(storageKey);
  } catch {
    return { ownerID, storageKey, status: 'unavailable', attempt: null };
  }
  if (raw === null) return { ownerID, storageKey, status: 'ready', attempt: null };
  let parsed: unknown;
  try { parsed = JSON.parse(raw); } catch {
    return { ownerID, storageKey, status: 'corrupt', attempt: null };
  }
  if (!isRecord(parsed) || parsed.version !== 1 || parsed.kind !== kind || parsed.ownerID !== ownerID || !validate(parsed.attempt)) {
    return { ownerID, storageKey, status: 'corrupt', attempt: null };
  }
  return { ownerID, storageKey, status: 'ready', attempt: { ...parsed.attempt, ownerID, unknown: true } as T };
}

function persistPendingCreateAttempt(
  kind: CreateAttemptKind,
  ownerID: string | null,
  attempt: GoalCreateAttempt | ScheduleCreateAttempt,
) {
  if (!ownerID || typeof window === 'undefined') return false;
  try {
    const payload = 'id' in attempt
      ? { id: attempt.id, idempotencyKey: attempt.idempotencyKey, body: attempt.body }
      : { idempotencyKey: attempt.idempotencyKey, body: attempt.body };
    window.localStorage.setItem(createAttemptStorageKey(kind, ownerID), JSON.stringify({ version: 1, kind, ownerID, attempt: payload }));
    return true;
  } catch {
    return false;
  }
}

function removePendingCreateAttempt(kind: CreateAttemptKind, ownerID: string | null) {
  if (!ownerID || typeof window === 'undefined') return false;
  try {
    window.localStorage.removeItem(createAttemptStorageKey(kind, ownerID));
    return true;
  } catch {
    return false;
  }
}

function toGoalRecord(value: PersonalObject): GoalRecord | null {
  if (value.object_type !== 'goal') return null;
  return { ...value, object_type: 'goal', body: value.body as GoalBody };
}

function scheduleRuleOptions(objects: PersonalObject[]): ScheduleRuleOption[] {
  const memorySetting = objects.find((item) => item.object_type === 'skill_setting' && item.object_id === 'builtin_memory');
  const memoryEnabled = !memorySetting || (memorySetting.body as { enabled?: boolean }).enabled !== false;
  if (!memoryEnabled) return [];
  const memories = new Map(objects.filter((item) => item.object_type === 'memory').map((item) => [item.object_id, item.revision]));
  return objects.flatMap((item) => {
    if (item.object_type !== 'rule_candidate') return [];
    const body = item.body as unknown as { scope?: string; status?: string; source_memory_id?: string; source_memory_revision?: number };
    if (body.status !== 'active' || !body.source_memory_id || !Number.isSafeInteger(body.source_memory_revision) ||
      memories.get(body.source_memory_id) !== body.source_memory_revision) return [];
    return [{
      candidateID: item.object_id,
      revision: item.revision,
      sourceMemoryID: body.source_memory_id,
      sourceMemoryRevision: body.source_memory_revision!,
      label: `${body.scope || '个人'} · ${item.object_id} v${item.revision} · 来源记忆 v${body.source_memory_revision}`,
    }];
  });
}

function forbidden(error: unknown) {
  return typeof error === 'object' && error !== null && 'status' in error && (error as { status?: unknown }).status === 403;
}

function readFailureMessage(resource: string, error: unknown, hasData = false) {
  if (resource === '监控列表' && isUnsupportedCollectionRead(resource, error)) {
    return hasData
      ? '当前服务暂不支持条件监控；仍显示上次成功读取的数据，状态可能已过期。请联系管理员确认服务端版本。'
      : '当前服务暂不支持条件监控，请联系管理员确认服务端版本。';
  }
  if (isUnsupportedCollectionRead(resource, error)) {
    return `当前服务端版本暂不支持读取${resource}，请联系管理员确认服务端版本。`;
  }
  const cause = error instanceof ApiError && error.status === 401
    ? '登录已失效，请重新登录'
    : error instanceof ApiError && error.status === 403
      ? '没有读取该内容的权限，请联系管理员'
      : error instanceof ApiError && error.status >= 500
        ? '服务暂时不可用'
        : error instanceof TypeError
          ? '网络连接失败，请检查网络'
        : errorDetails(error).message
          .replace(/[，,]\s*(?:请稍后重试|请检查网络(?:或服务地址)?后重试)[。.!！?？]*$/u, '')
          .replace(/[。.!！?？]+$/u, '');
  const context = hasData
    ? `${resource}刷新失败；仍显示上次成功读取的数据，状态可能已过期`
    : `无法读取${resource}`;
  return `${context}。${cause}。`;
}

function readRetryLabel(resource: string, hasData = false, loadingMore = false) {
  if (loadingMore) return `重试加载更多${resource}`;
  return `重试${hasData ? '刷新' : '读取'}${resource}`;
}

function isUnsupportedCollectionRead(resource: string, error: unknown) {
  return resource.endsWith('列表') && error instanceof ApiError &&
    (error.code === 'unsupported' || error.status === 404 || error.status === 501);
}

function canRetryCollectionRead(resource: string, error: unknown) {
  return !isUnsupportedCollectionRead(resource, error) &&
    !(error instanceof ApiError && (error.status === 401 || error.status === 403));
}

function monitorControlFailureMessage(action: MonitorControlKind, error: unknown) {
  const actionLabel = ({ pause: '暂停', resume: '继续', stop: '停止' })[action];
  if (error instanceof ApiError && error.status === 409) return '监控状态已变化。请先读取最新状态，再决定下一步。';
  if (isTransientNetworkError(error)) return `未能确认“${actionLabel}”是否已生效。请先重新读取状态，确认后再继续。`;
  return `“${actionLabel}”未成功。请重新读取当前状态后再试。${errorDetails(error).message}`;
}

function scheduleVersionChanged(error: unknown) {
  return error instanceof ApiError && error.status === 409 &&
    typeof error.details?.expected_version === 'number' && typeof error.details?.actual_version === 'number';
}

function scheduleRunChanged(error: unknown) {
  return error instanceof ApiError && error.status === 409 && typeof error.details?.expected_run_id === 'string';
}

function statusLabel(status: GoalBody['status']) {
  return ({ active: '进行中', paused: '已暂停', done: '已完成', cancelled: '已取消' })[status];
}

function scheduleStatusLabel(status: Schedule['status']) {
  return ({ enabled: '已启用', disabled: '已停用', completed: '已完成' })[status];
}

function runStatusLabel(status: ScheduleRun['status']) {
  return ({ queued: '排队中', running: '运行中', waiting_user: '等待你确认', pausing: '正在暂停', paused: '已暂停', stopping: '正在停止', completed: '已完成', failed: '失败', cancelled: '已取消', skipped: '已跳过', missed: '错过', followup_pending: '等待一次后续跟进', followup_dispatched: '已启动一次后续跟进', followup_paused: '一次后续跟进已暂停', followup_unknown: '一次后续跟进状态未知' })[status];
}

function skipReasonLabel(reason: NonNullable<ScheduleRun['skip_reason']>) {
  return ({ dst_gap: '夏令时跳过', overlap: '与上次运行重叠', authorization_ended: '授权已结束',
    personal_rule_revoked: '个人规则或来源已撤销', budget_protection: '已达到本周期预算保护上限' })[reason];
}

function isActiveRun(run: ScheduleRun | null) {
  return run !== null && ['queued', 'running', 'waiting_user', 'pausing', 'paused', 'stopping'].includes(run.status);
}

function observationLabel(run: ScheduleRun) {
  if (!run.observation) return '';
  if (run.observation_outcome === 'baseline') return '已建立核实基线';
  if (run.observation_outcome === 'changed') return '已核实有变化';
  if (run.observation_outcome === 'no_change') return '已核实无变化';
  return run.finished_at ? '未能核实，不能判断变化' : '尚未核实';
}

function lastVerifiedObservation(schedule: Schedule, history: ScheduleRun[]) {
  return [schedule.last_run, ...history].filter((run): run is ScheduleRun =>
    Boolean(run?.finished_at && run.schedule_id === schedule.id &&
      run.schedule_version === schedule.version && run.observation &&
      run.status === 'completed' && ['baseline', 'no_change', 'changed'].includes(run.observation_outcome)))
    .sort((a, b) => Date.parse(b.finished_at!) - Date.parse(a.finished_at!))[0];
}

function observationSourceOrigin(value: string) {
  try {
    const url = new URL(value);
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.origin : '';
  } catch {
    return '';
  }
}

export function GoalsAndSchedules() {
  const client = useQueryClient();
  const { user } = useAuth();
  const ownerID = user?.id ?? null;
  const [goalCreateStorage, setGoalCreateStorage] = useState(() => readPendingCreateAttempt<GoalCreateAttempt>('goal', ownerID, isGoalCreateAttempt));
  const [scheduleCreateStorage, setScheduleCreateStorage] = useState(() => readPendingCreateAttempt<ScheduleCreateAttempt>('schedule', ownerID, isScheduleCreateAttempt));
  const [goalCreateAttempt, setGoalCreateAttempt] = useState<GoalCreateAttempt | null>(() => goalCreateStorage.attempt);
  const [scheduleCreateAttempt, setScheduleCreateAttempt] = useState<ScheduleCreateAttempt | null>(() => scheduleCreateStorage.attempt);
  const location = useLocation();
  const search = new URLSearchParams(location.search);
  const selectedView = search.get('view');
  const activeView: 'goals' | 'schedules' | 'events' | 'monitors' = selectedView === 'schedules' || selectedView === 'events' || selectedView === 'monitors'
    ? selectedView : 'goals';
  const scheduleLinkID = activeView === 'schedules' ? search.get('schedule') : null;
  const focusedScheduleID = scheduleLinkID && /^j[a-z0-9]{7}$/.test(scheduleLinkID) ? scheduleLinkID : null;
  const [goalFormOpen, setGoalFormOpen] = useState(() => Boolean(goalCreateStorage.attempt));
  const [expandedGoalID, setExpandedGoalID] = useState<string | null>(null);
  const [editingGoalID, setEditingGoalID] = useState<string | null>(null);
  const [deleteGoalID, setDeleteGoalID] = useState<string | null>(null);
  const [scheduleForm, setScheduleForm] = useState<{ mode: 'create' } | { mode: 'edit'; schedule: Schedule } | null>(() => scheduleCreateStorage.attempt ? { mode: 'create' } : null);
  const [manualExpandedScheduleID, setExpandedScheduleID] = useState<string | null>(null);
  const [collapsedFocusedScheduleID, setCollapsedFocusedScheduleID] = useState<string | null>(null);
  const expandedScheduleID = focusedScheduleID
    ? (collapsedFocusedScheduleID === focusedScheduleID ? null : focusedScheduleID)
    : manualExpandedScheduleID;
  const [scheduleWriteDenied, setScheduleWriteDenied] = useState(false);
  const [scheduleActionFailures, setScheduleActionFailures] = useState<Record<string, ScheduleActionFailure>>({});
  const [verifiedScheduleOverrides, setVerifiedScheduleOverrides] = useState<Record<string, Schedule>>({});
  // The authenticated owner can change without unmounting this route. Re-read that owner's
  // persisted create attempt before enabling any write, so records never cross accounts.
  /* eslint-disable react-hooks/set-state-in-effect */
  useEffect(() => {
    if (goalCreateStorage.ownerID !== ownerID) {
      const loaded = readPendingCreateAttempt<GoalCreateAttempt>('goal', ownerID, isGoalCreateAttempt);
      setGoalCreateStorage(loaded);
      setGoalCreateAttempt(loaded.attempt);
      setGoalFormOpen(false);
    }
    if (scheduleCreateStorage.ownerID !== ownerID) {
      const loaded = readPendingCreateAttempt<ScheduleCreateAttempt>('schedule', ownerID, isScheduleCreateAttempt);
      setScheduleCreateStorage(loaded);
      setScheduleCreateAttempt(loaded.attempt);
      setScheduleForm(loaded.attempt ? { mode: 'create' } : null);
    }
  }, [ownerID, goalCreateStorage.ownerID, scheduleCreateStorage.ownerID]);
  /* eslint-enable react-hooks/set-state-in-effect */
  const goalCreateStorageCurrent = goalCreateStorage.ownerID === ownerID;
  const scheduleCreateStorageCurrent = scheduleCreateStorage.ownerID === ownerID;
  const activeGoalCreateAttempt = goalCreateStorageCurrent ? goalCreateAttempt : null;
  const activeScheduleCreateAttempt = scheduleCreateStorageCurrent ? scheduleCreateAttempt : null;
  const canPersistGoalCreate = Boolean(ownerID && goalCreateStorageCurrent && goalCreateStorage.status === 'ready');
  const canPersistScheduleCreate = Boolean(ownerID && scheduleCreateStorageCurrent && scheduleCreateStorage.status === 'ready');
  const goals = useInfiniteQuery({
    queryKey: ['goals'],
    queryFn: ({ pageParam }) => portalApi.goals(pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
    enabled: activeView === 'goals',
  });
  const schedules = useInfiniteQuery({
    queryKey: ['schedules'],
    enabled: activeView === 'schedules' && scheduleLinkID === null,
    queryFn: ({ pageParam }) => portalApi.schedules(pageParam ? { cursor: pageParam } : {}),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  const personalData = useInfiniteQuery({
    queryKey: ['schedule-personal-data'],
    queryFn: ({ pageParam }) => portalApi.personalDataSnapshot(pageParam, 100),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
    enabled: activeView === 'schedules',
  });
  const hosts = useQuery({ queryKey: ['hosts'], queryFn: portalApi.hosts, enabled: activeView === 'schedules' });
  const preferences = useQuery({ queryKey: ['user-preferences'], queryFn: portalApi.preferences, retry: false, enabled: activeView === 'schedules' });
  const models = useQuery({ queryKey: ['available-models'], queryFn: loadAvailableModels, enabled: activeView === 'schedules' });
  const goalDetail = useQuery({
    queryKey: ['goals', 'detail', expandedGoalID],
    queryFn: () => portalApi.getGoal(expandedGoalID!),
    enabled: activeView === 'goals' && Boolean(expandedGoalID),
  });
  const scheduleDetail = useQuery({
    queryKey: ['schedules', 'detail', focusedScheduleID],
    queryFn: () => portalApi.getSchedule(focusedScheduleID!),
    enabled: activeView === 'schedules' && Boolean(focusedScheduleID),
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
  });
  // A bookmarked link can outlive ownership or a sign-in. Do not expose a
  // cached title or enable actions until the current request confirmed access.
  const focusedSchedule = !scheduleDetail.isFetching && !scheduleDetail.isError &&
    scheduleDetail.data?.id === focusedScheduleID ? scheduleDetail.data : null;
  const runs = useInfiniteQuery({
    queryKey: ['schedules', expandedScheduleID, 'runs'],
    queryFn: ({ pageParam }) => portalApi.scheduleRuns(expandedScheduleID!, pageParam ? { cursor: pageParam } : {}),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
    enabled: activeView === 'schedules' && Boolean(expandedScheduleID && (!focusedScheduleID || focusedSchedule)),
  });
  const goalCreate = useMutation({
    mutationFn: (attempt: GoalCreateAttempt) => portalApi.createGoal({ id: attempt.id, body: attempt.body }, attempt.idempotencyKey),
    onSuccess: async (_receipt, attempt) => {
      if (removePendingCreateAttempt('goal', attempt.ownerID)) {
        setGoalCreateStorage((current) => current.ownerID === attempt.ownerID ? { ...current, status: 'ready', attempt: null } : current);
        setGoalCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      } else {
        setGoalCreateStorage((current) => current.ownerID === attempt.ownerID
          ? { ...current, status: 'cleanup-required', cleanupOutcome: 'succeeded', attempt }
          : current);
        setGoalCreateAttempt((current) => current?.ownerID === attempt.ownerID ? { ...attempt, unknown: true } : current);
      }
      if (ownerID === attempt.ownerID) setGoalFormOpen(false);
      await client.invalidateQueries({ queryKey: ['goals'] });
    },
    onError: (error, attempt) => {
      if (isTransientNetworkError(error)) {
        setGoalCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey
          ? { ...attempt, unknown: true }
          : current);
      } else if (removePendingCreateAttempt('goal', attempt.ownerID)) {
        setGoalCreateStorage((current) => current.ownerID === attempt.ownerID ? { ...current, status: 'ready', attempt: null } : current);
        setGoalCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      } else {
        setGoalCreateStorage((current) => current.ownerID === attempt.ownerID
          ? { ...current, status: 'cleanup-required', cleanupOutcome: 'rejected', attempt: null }
          : current);
        setGoalCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      }
    },
  });
  const goalUpdate = useMutation({
    mutationFn: async ({ id, body }: { id: string; body: GoalBody }) => {
      const latest = await portalApi.getGoal(id);
      return portalApi.updateGoal(id, { base_revision: latest.revision, body });
    },
    onSuccess: async (_receipt, variables) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ['goals'] }),
        client.invalidateQueries({ queryKey: ['goals', 'detail', variables.id] }),
      ]);
      setEditingGoalID(null);
    },
  });
  const goalDelete = useMutation({
    mutationFn: async (id: string) => {
      const latest = await portalApi.getGoal(id);
      return portalApi.deleteGoal(id, { base_revision: latest.revision });
    },
    onSuccess: async (_receipt, id) => {
      setDeleteGoalID(null);
      setExpandedGoalID((current) => current === id ? null : current);
      await client.invalidateQueries({ queryKey: ['goals'] });
    },
  });
  const goalStatus = useMutation({
    mutationFn: async ({ id, status }: { id: string; status: GoalBody['status'] }) => {
      const latest = await portalApi.getGoal(id);
      const body: GoalBody = { ...(latest.body as GoalBody), status };
      return portalApi.updateGoal(id, { base_revision: latest.revision, body });
    },
    onSuccess: async (_receipt, variables) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ['goals'] }),
        client.invalidateQueries({ queryKey: ['goals', 'detail', variables.id] }),
      ]);
    },
  });

  const scheduleCreate = useMutation({
    mutationFn: (attempt: ScheduleCreateAttempt) => portalApi.createSchedule(attempt.body, attempt.idempotencyKey),
    onSuccess: async (_result, attempt) => {
      if (removePendingCreateAttempt('schedule', attempt.ownerID)) {
        setScheduleCreateStorage((current) => current.ownerID === attempt.ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
        setScheduleCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      } else {
        setScheduleCreateStorage((current) => current.ownerID === attempt.ownerID
          ? { ...current, status: 'cleanup-required', cleanupOutcome: 'succeeded', attempt }
          : current);
        setScheduleCreateAttempt((current) => current?.ownerID === attempt.ownerID ? { ...attempt, unknown: true } : current);
      }
      if (ownerID === attempt.ownerID) setScheduleForm(null);
      await client.invalidateQueries({ queryKey: ['schedules'] });
    },
    onError: (error, attempt) => {
      if (forbidden(error) && ownerID === attempt.ownerID) setScheduleWriteDenied(true);
      if (isTransientNetworkError(error)) {
        setScheduleCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey
          ? { ...attempt, unknown: true }
          : current);
      } else if (removePendingCreateAttempt('schedule', attempt.ownerID)) {
        setScheduleCreateStorage((current) => current.ownerID === attempt.ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
        setScheduleCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      } else {
        setScheduleCreateStorage((current) => current.ownerID === attempt.ownerID
          ? { ...current, status: 'cleanup-required', cleanupOutcome: 'rejected', attempt: null }
          : current);
        setScheduleCreateAttempt((current) => current?.ownerID === attempt.ownerID && current.idempotencyKey === attempt.idempotencyKey ? null : current);
      }
    },
  });
  const scheduleUpdate = useMutation({
    mutationFn: ({ id, expectedVersion, fields }: { id: string; expectedVersion: number; fields: ScheduleFields }) => {
      const body: ScheduleUpdateRequest = { ...fields, expected_version: expectedVersion };
      return portalApi.updateSchedule(id, body);
    },
    onSuccess: async () => {
      setScheduleForm(null);
      await client.invalidateQueries({ queryKey: ['schedules'] });
    },
    onError: (error) => { if (forbidden(error)) setScheduleWriteDenied(true); },
  });
  const scheduleAction = useMutation({
    mutationFn: (change: ScheduleStatusChange) => portalApi.scheduleAction(change.id, {
      action: change.action,
      expected_version: change.expectedVersion,
      ...(change.currentRunAction ? { current_run_action: change.currentRunAction } : {}),
      ...(change.expectedRunID ? { expected_run_id: change.expectedRunID } : {}),
    }),
    onSuccess: async (_result, variables) => {
      setVerifiedScheduleOverrides((current) => {
        if (!current[variables.id]) return current;
        const next = { ...current };
        delete next[variables.id];
        return next;
      });
      setScheduleActionFailures((current) => {
        if (!current[variables.id]) return current;
        const next = { ...current };
        delete next[variables.id];
        return next;
      });
      await Promise.all([
        client.invalidateQueries({ queryKey: ['schedules'] }),
        client.invalidateQueries({ queryKey: ['schedules', variables.id, 'runs'] }),
      ]);
    },
    onError: async (error, variables) => {
      if (forbidden(error)) setScheduleWriteDenied(true);
      if (isTransientNetworkError(error)) {
        setScheduleActionFailures((current) => ({ ...current, [variables.id]: { error, checking: false, checkFailed: false } }));
      }
      if (scheduleVersionChanged(error) || scheduleRunChanged(error)) {
        // Re-read the plan for review; do not replay the user's write.
        await client.invalidateQueries({ queryKey: ['schedules'] });
      }
    },
  });

  const checkScheduleActionStatus = async (id: string) => {
    setScheduleActionFailures((current) => current[id] ? { ...current, [id]: { ...current[id], checking: true, checkFailed: false } } : current);
    try {
      const latest = await portalApi.getSchedule(id);
      if (latest.id !== id) throw new Error('schedule identity mismatch');
      setVerifiedScheduleOverrides((current) => ({ ...current, [id]: latest }));
      setScheduleActionFailures((current) => {
        if (!current[id]) return current;
        const next = { ...current };
        delete next[id];
        return next;
      });
      void client.invalidateQueries({ queryKey: ['schedules'] });
      void client.invalidateQueries({ queryKey: ['schedules', 'detail', id] });
    } catch {
      setScheduleActionFailures((current) => current[id]
        ? { ...current, [id]: { ...current[id], checking: false, checkFailed: true } }
        : current);
    }
  };

  const submitGoalCreate = (body: GoalBody) => {
    if (!canPersistGoalCreate || !ownerID || activeGoalCreateAttempt?.unknown) return;
    const attempt = activeGoalCreateAttempt && JSON.stringify(activeGoalCreateAttempt.body) === JSON.stringify(body)
      ? { ...activeGoalCreateAttempt, unknown: false }
      : { ownerID, id: makeID('goal'), idempotencyKey: newIdempotencyKey(), body, unknown: false };
    if (!persistPendingCreateAttempt('goal', ownerID, attempt)) {
      setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt } : current);
    setGoalCreateAttempt(attempt);
    goalCreate.mutate(attempt);
  };
  const retryGoalCreate = () => {
    const attempt = activeGoalCreateAttempt;
    if (!canPersistGoalCreate || !ownerID || !attempt?.unknown || attempt.ownerID !== ownerID) return;
    if (!persistPendingCreateAttempt('goal', ownerID, attempt)) {
      setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    goalCreate.mutate(attempt);
  };
  const submitScheduleCreate = (body: ScheduleCreateRequest) => {
    if (!canPersistScheduleCreate || !ownerID || activeScheduleCreateAttempt?.unknown) return;
    const attempt = activeScheduleCreateAttempt && JSON.stringify(activeScheduleCreateAttempt.body) === JSON.stringify(body)
      ? { ...activeScheduleCreateAttempt, unknown: false }
      : { ownerID, idempotencyKey: newIdempotencyKey(), body, unknown: false };
    if (!persistPendingCreateAttempt('schedule', ownerID, attempt)) {
      setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt } : current);
    setScheduleCreateAttempt(attempt);
    scheduleCreate.mutate(attempt);
  };
  const retryScheduleCreate = () => {
    const attempt = activeScheduleCreateAttempt;
    if (!canPersistScheduleCreate || !ownerID || !attempt?.unknown || attempt.ownerID !== ownerID) return;
    if (!persistPendingCreateAttempt('schedule', ownerID, attempt)) {
      setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    scheduleCreate.mutate(attempt);
  };
  const reloadGoalCreateStorage = () => {
    const loaded = readPendingCreateAttempt<GoalCreateAttempt>('goal', ownerID, isGoalCreateAttempt);
    setGoalCreateStorage(loaded);
    setGoalCreateAttempt(loaded.attempt);
    if (loaded.attempt) setGoalFormOpen(true);
  };
  const reloadScheduleCreateStorage = () => {
    const loaded = readPendingCreateAttempt<ScheduleCreateAttempt>('schedule', ownerID, isScheduleCreateAttempt);
    setScheduleCreateStorage(loaded);
    setScheduleCreateAttempt(loaded.attempt);
    if (loaded.attempt) setScheduleForm({ mode: 'create' });
  };
  const clearGoalCreateStorage = () => {
    if (!ownerID || !goalCreateStorageCurrent || goalCreateStorage.status === 'unavailable') return;
    const requiresConfirmation = goalCreateStorage.status === 'corrupt' || Boolean(activeGoalCreateAttempt?.unknown);
    if (requiresConfirmation && !window.confirm('只有在目标列表中核实原请求未创建后才继续。清除记录后再新建可能产生重复目标。是否清除本机待确认记录？')) return;
    if (!removePendingCreateAttempt('goal', ownerID)) {
      setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
    setGoalCreateAttempt((current) => current?.ownerID === ownerID ? null : current);
  };
  const clearScheduleCreateStorage = () => {
    if (!ownerID || !scheduleCreateStorageCurrent || scheduleCreateStorage.status === 'unavailable') return;
    const requiresConfirmation = scheduleCreateStorage.status === 'corrupt' || Boolean(activeScheduleCreateAttempt?.unknown);
    if (requiresConfirmation && !window.confirm('只有在计划列表中核实原请求未创建后才继续。清除记录后再新建可能产生重复计划。是否清除本机待确认记录？')) return;
    if (!removePendingCreateAttempt('schedule', ownerID)) {
      setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'unavailable' } : current);
      return;
    }
    setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
    setScheduleCreateAttempt((current) => current?.ownerID === ownerID ? null : current);
  };
  const retryGoalCreateStorageCleanup = () => {
    if (!ownerID || !goalCreateStorageCurrent || goalCreateStorage.status !== 'cleanup-required') return;
    if (!removePendingCreateAttempt('goal', ownerID)) return;
    setGoalCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
    setGoalCreateAttempt((current) => current?.ownerID === ownerID ? null : current);
  };
  const retryScheduleCreateStorageCleanup = () => {
    if (!ownerID || !scheduleCreateStorageCurrent || scheduleCreateStorage.status !== 'cleanup-required') return;
    if (!removePendingCreateAttempt('schedule', ownerID)) return;
    setScheduleCreateStorage((current) => current.ownerID === ownerID ? { ...current, status: 'ready', attempt: null, cleanupOutcome: undefined } : current);
    setScheduleCreateAttempt((current) => current?.ownerID === ownerID ? null : current);
  };
  const goalCreateStorageMessage = !goalCreateStorageCurrent
    ? '正在读取当前账号的本机恢复记录。'
    : goalCreateStorage.status === 'unavailable'
      ? '本机恢复存储暂不可用，新的创建请求尚未发送。请恢复浏览器本地存储后重试读取。'
      : goalCreateStorage.status === 'corrupt'
        ? '本机待确认记录无法识别，未自动重放。请先在目标列表核实结果，再清除记录。'
        : goalCreateStorage.status === 'cleanup-required'
          ? goalCreateStorage.cleanupOutcome === 'succeeded'
            ? '服务端已确认目标创建成功，但本机恢复记录未能清除。清理完成前不能开始新的创建。'
            : '服务端已确认目标创建未成功，但本机恢复记录未能清除。清理完成前不能开始新的创建。'
          : '';
  const scheduleCreateStorageMessage = !scheduleCreateStorageCurrent
    ? '正在读取当前账号的本机恢复记录。'
    : scheduleCreateStorage.status === 'unavailable'
      ? '本机恢复存储暂不可用，新的创建请求尚未发送。请恢复浏览器本地存储后重试读取。'
      : scheduleCreateStorage.status === 'corrupt'
        ? '本机待确认记录无法识别，未自动重放。请先在计划列表核实结果，再清除记录。'
        : scheduleCreateStorage.status === 'cleanup-required'
          ? scheduleCreateStorage.cleanupOutcome === 'succeeded'
            ? '服务端已确认计划创建成功，但本机恢复记录未能清除。清理完成前不能开始新的创建。'
            : '服务端已确认计划创建未成功，但本机恢复记录未能清除。清理完成前不能开始新的创建。'
          : '';

  const goalRecords = (goals.data?.pages.flatMap((page) => page.items.map(toGoalRecord).filter((item): item is GoalRecord => item !== null)) ?? []);
  const scheduleRecords = (scheduleLinkID === null ? schedules.data?.pages.flatMap((page) => page.items) ?? [] : focusedSchedule ? [focusedSchedule] : [])
    .map((schedule) => {
      const verified = verifiedScheduleOverrides[schedule.id];
      return verified && verified.version >= schedule.version ? verified : schedule;
    });
  const scheduleReadPending = scheduleLinkID === null ? schedules.isPending && !schedules.data : Boolean(focusedScheduleID && (scheduleDetail.isPending || scheduleDetail.isFetching));
  const scheduleReadError = scheduleLinkID !== null &&
    (!focusedScheduleID || Boolean(scheduleDetail.isError || (!scheduleReadPending && !focusedSchedule)));
  // Keep the existing form mounted during a same-plan background read, but
  // do not expose its contents or allow writes until access is confirmed again.
  const revalidatingScheduleDraft = scheduleForm?.mode === 'edit' && focusedScheduleID === scheduleForm.schedule.id &&
    scheduleDetail.data?.id === focusedScheduleID && scheduleDetail.isFetching && !scheduleDetail.isError;
  const displayedScheduleForm = scheduleForm?.mode === 'edit' && scheduleLinkID !== null &&
    focusedSchedule?.id !== scheduleForm.schedule.id && !revalidatingScheduleDraft ? null : scheduleForm;
  const scheduleCreateFormLocked = displayedScheduleForm?.mode === 'create' &&
    (!canPersistScheduleCreate || activeScheduleCreateAttempt?.unknown === true);
  const ruleOptions = scheduleRuleOptions(personalData.data?.pages.flatMap((page) => page.items) ?? []);
  const hostItems = hosts.data?.items ?? [];
  const defaultHostID = preferences.data?.default_host_id ?? null;
  const defaultHost = defaultHostID ? hostItems.find((host) => host.id === defaultHostID) ?? null : null;
  const defaultHostUnavailable = hosts.isSuccess && Boolean(defaultHostID && !defaultHost);
  const modelItems = models.data?.items ?? [];
  const detail = goalDetail.data ? toGoalRecord(goalDetail.data) : null;
  const staleScheduleDraft = displayedScheduleForm?.mode === 'edit' &&
    scheduleUpdate.variables?.id === displayedScheduleForm.schedule.id &&
    scheduleUpdate.variables.expectedVersion === displayedScheduleForm.schedule.version &&
    scheduleVersionChanged(scheduleUpdate.error);
  const actionOutcomeUnknown = Boolean(scheduleAction.variables && scheduleActionFailures[scheduleAction.variables.id]);
  const scheduleWriteError = scheduleWriteDenied || activeScheduleCreateAttempt?.unknown || actionOutcomeUnknown
    ? null
    : scheduleCreate.error ?? (staleScheduleDraft ? null : scheduleUpdate.error) ?? scheduleAction.error;
  const actionConflict = scheduleAction.error && scheduleWriteError === scheduleAction.error
    ? scheduleRunChanged(scheduleAction.error) ? '当前运行已变更或正在更新，本次操作未执行。请查看最新状态后再操作。'
      : scheduleVersionChanged(scheduleAction.error) ? '计划已有更新，本次操作未执行。请查看当前版本后再操作。' : null
    : null;
  const goalWriteError = activeGoalCreateAttempt?.unknown ? null : goalCreate.error ?? goalUpdate.error ?? goalDelete.error ?? goalStatus.error;

  if (activeView === 'events') return <EventTriggersPanel />;
  if (activeView === 'monitors') return <MonitorsPanel />;

  return <section className="goals-grid">
    <section className="connection-section" aria-labelledby="goals-title" hidden={activeView !== 'goals'}>
      <div className="connection-section-heading">
        <div><h2 id="goals-title" className="sr-only">目标</h2><p className="muted">目标状态和修订版本保存在你的个人云端数据中。</p></div>
        <button type="button" className="button button-primary" disabled={!canPersistGoalCreate || activeGoalCreateAttempt?.unknown} onClick={() => setGoalFormOpen((open) => !open)}>{goalFormOpen ? '收起' : '＋ 新建目标'}</button>
      </div>
      {goalFormOpen && goalCreateStorageCurrent && <GoalEditorForm
        busy={goalCreate.isPending}
        createDraft={activeGoalCreateAttempt?.body}
        locked={!canPersistGoalCreate || activeGoalCreateAttempt?.unknown === true}
        onCancel={() => { setGoalFormOpen(false); goalCreate.reset(); }}
        onSubmit={submitGoalCreate}
      />}
      {goalCreateStorageMessage && <FloatingError inline className="error-inline" role="alert">
        {goalCreateStorageMessage}
        {goalCreateStorage.status === 'unavailable' && <button type="button" className="button button-secondary" onClick={reloadGoalCreateStorage}>重试读取本机记录</button>}
        {goalCreateStorage.status === 'corrupt' && <button type="button" className="button button-secondary" onClick={clearGoalCreateStorage}>确认已核对并清除记录</button>}
        {goalCreateStorage.status === 'cleanup-required' && <button type="button" className="button button-secondary" onClick={retryGoalCreateStorageCleanup}>重试清理本机记录</button>}
      </FloatingError>}
      {activeGoalCreateAttempt?.unknown && goalCreateStorage.status === 'ready' && <FloatingError inline className="error-inline" role="alert">
        请求未能确认是否已创建目标。表单已锁定；请使用同一请求重试，避免重复创建。
        <p>待确认目标：{activeGoalCreateAttempt.body.title}</p>
        <button type="button" className="button button-secondary" disabled={goalCreate.isPending} onClick={retryGoalCreate}>{goalCreate.isPending ? '正在提交原请求…' : '沿用原请求重试'}</button>
        <button type="button" className="button button-secondary" onClick={clearGoalCreateStorage}>已在云端核对，清除本机记录</button>
      </FloatingError>}
      {goalWriteError && <FloatingError inline className="error-card" role="alert">{errorDetails(goalWriteError).message}</FloatingError>}
      {goals.isPending && !goals.data ? <div className="loading-card" role="status">正在读取目标…</div>
        : goals.isError && !goals.data ? <FloatingError inline className="error-card" role="alert">{readFailureMessage('目标列表', goals.error)}{canRetryCollectionRead('目标列表', goals.error) && <button type="button" className="button button-secondary" onClick={() => void goals.refetch()}>{readRetryLabel('目标')}</button>}</FloatingError>
          : <>
            {goals.isError && <FloatingError inline className="error-card" role="alert">{readFailureMessage('目标列表', goals.error, true)}{canRetryCollectionRead('目标列表', goals.error) && <button type="button" className="button button-secondary" onClick={() => void (goals.isFetchNextPageError ? goals.fetchNextPage() : goals.refetch())}>{readRetryLabel('目标', true, goals.isFetchNextPageError)}</button>}</FloatingError>}
            {goalRecords.length === 0 ? <div className="empty-card"><h3>还没有云端目标</h3></div>
          : <ScreenPagination
            items={goalRecords}
            getKey={(goal) => goal.object_id}
            estimatedItemHeight={170}
            height="min(48dvh, 460px)"
            gap={10}
            ariaLabel="目标列表"
            className="schedule-list"
            renderItem={(goal) => <article className="schedule-card">
              <div className="schedule-card-heading"><div><h3>{goal.body.title}</h3><span className={`status ${goal.body.status === 'done' ? 'status-ready' : goal.body.status === 'active' ? 'status-running' : ''}`}>{statusLabel(goal.body.status)}</span></div><span className="muted">修订 {goal.revision}</span></div>
              {goal.body.description && <p className="schedule-card-meta">{goal.body.description}</p>}
              {goal.body.steps.length > 0 && <ul>{goal.body.steps.map((step) => <li key={step.id}>{step.title} · {goalStepStatus(step.status)}</li>)}</ul>}
              <div className="schedule-actions">
                <button type="button" className="button button-secondary" onClick={() => { setExpandedGoalID((current) => current === goal.object_id ? null : goal.object_id); setEditingGoalID(null); }}>查看详情</button>
                <button type="button" className="button button-secondary" onClick={() => { setExpandedGoalID(goal.object_id); setEditingGoalID(goal.object_id); }}>编辑</button>
                {goal.body.status !== 'done' && goal.body.status !== 'cancelled' && <button type="button" className="button button-secondary" disabled={goalStatus.isPending} onClick={() => goalStatus.mutate({ id: goal.object_id, status: goal.body.status === 'paused' ? 'active' : 'paused' })}>{goal.body.status === 'paused' ? '恢复目标' : '暂停目标'}</button>}
                {goal.body.status !== 'done' && <button type="button" className="button button-secondary" disabled={goalStatus.isPending} onClick={() => goalStatus.mutate({ id: goal.object_id, status: 'done' })}>标记完成</button>}
                {deleteGoalID === goal.object_id ? <><button type="button" className="button button-danger" disabled={goalDelete.isPending} onClick={() => goalDelete.mutate(goal.object_id)}>确认删除</button><button type="button" className="button button-secondary" onClick={() => setDeleteGoalID(null)}>取消</button></> : <button type="button" className="button button-danger-quiet" onClick={() => setDeleteGoalID(goal.object_id)}>删除</button>}
              </div>
              {expandedGoalID === goal.object_id && <div className="schedule-runs">
                {goalDetail.isPending && !goalDetail.data ? <p role="status">正在读取目标详情…</p>
                  : goalDetail.isError && !goalDetail.data ? <FloatingError inline className="error-inline" role="alert">{readFailureMessage('目标详情', goalDetail.error)}<button type="button" className="button button-small button-secondary" onClick={() => void goalDetail.refetch()}>{readRetryLabel('目标详情')}</button></FloatingError>
                    : detail && <>
                      {goalDetail.isError && <FloatingError inline className="error-inline" role="alert">{readFailureMessage('目标详情', goalDetail.error, true)}<button type="button" className="button button-small button-secondary" onClick={() => void goalDetail.refetch()}>{readRetryLabel('目标详情', true)}</button></FloatingError>}
                      <p><strong>当前状态：</strong>{statusLabel(detail.body.status)} · <strong>服务端修订：</strong>{detail.revision}</p>
                      {editingGoalID === goal.object_id ? <GoalEditorForm
                        initial={detail.body}
                        busy={goalUpdate.isPending}
                        onCancel={() => setEditingGoalID(null)}
                        onSubmit={(body) => goalUpdate.mutate({ id: detail.object_id, body })}
                      /> : <p>{detail.body.description || '此目标没有补充说明。'}</p>}
                    </>}
              </div>}
            </article>}
          />}
          </>}
      {goals.hasNextPage && !goals.isFetchNextPageError && <button type="button" className="button button-secondary schedule-load-more" disabled={goals.isFetchingNextPage} onClick={() => void goals.fetchNextPage()}>{goals.isFetchingNextPage ? '正在加载…' : '加载更多目标'}</button>}
    </section>

    <section className="connection-section" aria-labelledby="schedules-title" hidden={activeView !== 'schedules'}>
      <OpenMausBotRoutines userID={user?.id ?? ''} enabled={activeView === 'schedules'} />
      <div className="connection-section-heading">
        <div><h2 id="schedules-title" className="sr-only">定时计划</h2><p className="muted">查看计划版本、运行状态和历史记录。</p>
          {scheduleLinkID !== null && <Link to="/goals?view=schedules" onClick={() => { setScheduleForm(null); setCollapsedFocusedScheduleID(null); }}>查看全部定时计划</Link>}</div>
        <button type="button" className="button button-primary" disabled={scheduleWriteDenied || !canPersistScheduleCreate || activeScheduleCreateAttempt?.unknown || staleScheduleDraft || scheduleUpdate.isPending || hosts.isPending || hosts.isError || preferences.isPending || preferences.isError || defaultHostUnavailable || models.isPending || !modelItems.length} onClick={() => setScheduleForm({ mode: 'create' })}>＋ 新建云端计划</button>
      </div>
      {scheduleWriteDenied && <FloatingError inline className="error-inline" role="alert">当前账号没有管理云端计划的权限，计划页面已切换为只读。请联系管理员开通计划管理权限。</FloatingError>}
      {scheduleWriteError && <FloatingError inline className="error-card" role="alert">{actionConflict ?? errorDetails(scheduleWriteError).message}</FloatingError>}
      {scheduleCreateStorageMessage && <FloatingError inline className="error-inline" role="alert">
        {scheduleCreateStorageMessage}
        {scheduleCreateStorage.status === 'unavailable' && <button type="button" className="button button-secondary" onClick={reloadScheduleCreateStorage}>重试读取本机记录</button>}
        {scheduleCreateStorage.status === 'corrupt' && <button type="button" className="button button-secondary" onClick={clearScheduleCreateStorage}>确认已核对并清除记录</button>}
        {scheduleCreateStorage.status === 'cleanup-required' && <button type="button" className="button button-secondary" onClick={retryScheduleCreateStorageCleanup}>重试清理本机记录</button>}
      </FloatingError>}
      {preferences.isError && <FloatingError inline className="error-card" role="alert">{readFailureMessage('默认云端电脑设置', preferences.error, Boolean(preferences.data))}<button type="button" className="button button-secondary" onClick={() => void preferences.refetch()}>{readRetryLabel('默认云端电脑设置', Boolean(preferences.data))}</button></FloatingError>}
      {defaultHostUnavailable && <FloatingNotice className="notice-warning" data-notice-label="默认主机不可用">当前默认云端电脑不可用。请先在云端电脑页面重新选择默认电脑；不会自动切换到其他电脑。</FloatingNotice>}
      {displayedScheduleForm && scheduleCreateStorageCurrent && <div hidden={revalidatingScheduleDraft} inert={revalidatingScheduleDraft || scheduleCreateFormLocked}>
        <ScheduleEditor
          key={displayedScheduleForm.mode === 'edit' ? `${displayedScheduleForm.schedule.id}:${displayedScheduleForm.schedule.version}` : 'new-schedule'}
          initial={displayedScheduleForm.mode === 'edit' ? displayedScheduleForm.schedule : null}
          createDraft={displayedScheduleForm.mode === 'create' ? activeScheduleCreateAttempt?.body ?? null : null}
          hosts={hostItems}
          defaultHost={defaultHost}
          models={modelItems}
          personalRules={ruleOptions}
          personalRulesLoading={personalData.isPending}
          personalRulesError={personalData.isError ? personalData.error : null}
          personalRulesHaveData={Boolean(personalData.data)}
          personalRulesHasMore={personalData.hasNextPage}
          personalRulesLoadingMore={personalData.isFetchingNextPage}
          onRetryPersonalRules={() => void (personalData.isFetchNextPageError ? personalData.fetchNextPage() : personalData.refetch())}
          personalRulesNextPageError={personalData.isFetchNextPageError}
          onLoadMorePersonalRules={() => void personalData.fetchNextPage()}
          busy={scheduleCreate.isPending || scheduleUpdate.isPending || revalidatingScheduleDraft || scheduleCreateFormLocked === true}
          stale={staleScheduleDraft}
          onCancel={() => {
            setScheduleForm(null);
            if (displayedScheduleForm.mode === 'edit') scheduleUpdate.reset();
            else { setScheduleCreateAttempt(null); scheduleCreate.reset(); }
            if (staleScheduleDraft) void client.invalidateQueries({ queryKey: ['schedules'] });
          }}
          onSubmit={(fields) => displayedScheduleForm.mode === 'create'
            ? submitScheduleCreate(fields)
            : scheduleUpdate.mutate({ id: displayedScheduleForm.schedule.id, expectedVersion: displayedScheduleForm.schedule.version, fields })}
        />
      </div>}
      {activeScheduleCreateAttempt?.unknown && scheduleCreateStorage.status === 'ready' && <FloatingError inline className="error-inline" role="alert">
        未能确认计划是否已创建。为避免重复计划，表单已锁定；请使用同一请求重试。
        <p>待确认计划：{activeScheduleCreateAttempt.body.title || activeScheduleCreateAttempt.body.objective}</p>
        <button type="button" className="button button-secondary" disabled={scheduleCreate.isPending} onClick={retryScheduleCreate}>{scheduleCreate.isPending ? '正在提交原请求…' : '沿用原请求重试'}</button>
        <button type="button" className="button button-secondary" onClick={clearScheduleCreateStorage}>已在计划列表核对，清除本机记录</button>
      </FloatingError>}
      {hosts.isError && <FloatingError inline className="error-card" role="alert">{readFailureMessage('可用主机', hosts.error, Boolean(hosts.data))}<button type="button" className="button button-secondary" onClick={() => void hosts.refetch()}>{readRetryLabel('可用主机', Boolean(hosts.data))}</button></FloatingError>}
      {models.isError && <FloatingError inline className="error-card" role="alert">{readFailureMessage('可用模型', models.error, Boolean(models.data))}<button type="button" className="button button-secondary" onClick={() => void models.refetch()}>{readRetryLabel('可用模型', Boolean(models.data))}</button></FloatingError>}
      {!hosts.isPending && !hosts.isError && !hostItems.length && <FloatingNotice className="notice-warning" data-notice-label="主机不可用">当前没有可访问的主机。可以创建仅文本计划；使用浏览器观察时必须选择 Host。</FloatingNotice>}
      {scheduleReadPending ? <div className="loading-card" role="status">正在读取定时计划…</div>
        : scheduleReadError ? <FloatingError inline className="error-card" role="alert">{focusedScheduleID && isTransientNetworkError(scheduleDetail.error) ? '计划暂时无法读取。' : '该计划不存在或现在无法读取。'}{focusedScheduleID && <button type="button" className="button button-secondary" onClick={() => void scheduleDetail.refetch()}>重试读取计划</button>}</FloatingError>
        : scheduleLinkID === null && schedules.isError && !schedules.data ? <FloatingError inline className="error-card" role="alert">{readFailureMessage('计划列表', schedules.error)}{canRetryCollectionRead('计划列表', schedules.error) && <button type="button" className="button button-secondary" onClick={() => void schedules.refetch()}>{readRetryLabel('计划')}</button>}</FloatingError>
          : <>
            {scheduleLinkID === null && schedules.isError && <FloatingError inline className="error-card" role="alert">{readFailureMessage('计划列表', schedules.error, true)}{canRetryCollectionRead('计划列表', schedules.error) && <button type="button" className="button button-secondary" onClick={() => void (schedules.isFetchNextPageError ? schedules.fetchNextPage() : schedules.refetch())}>{readRetryLabel('计划', true, schedules.isFetchNextPageError)}</button>}</FloatingError>}
            {scheduleRecords.length === 0 ? <div className="empty-card"><p>只有通过上方按钮提交创建后，计划才会写入云端。</p></div>
            : <ScreenPagination
              items={scheduleRecords}
              getKey={(schedule) => schedule.id}
              estimatedItemHeight={230}
              height="min(48dvh, 460px)"
              gap={10}
              ariaLabel="定时计划列表"
              className="schedule-list"
              renderItem={(schedule) => {
              const actionFailure = scheduleActionFailures[schedule.id];
              const currentRun = schedule.current_run;
              const currentRunActive = isActiveRun(currentRun);
              const cancellableRun = currentRun?.task_id && ['queued', 'running', 'waiting_user', 'paused'].includes(currentRun.status)
                ? currentRun : null;
              const scheduleRuns = expandedScheduleID === schedule.id ? runs.data?.pages.flatMap((page) => page.items) ?? [] : [];
              const lastVerified = schedule.observation ? lastVerifiedObservation(schedule, scheduleRuns) : null;
              return <article className="schedule-card" key={schedule.id}>
                <div className="schedule-card-heading"><div><h3>{schedule.title}</h3><span className={`status ${schedule.status === 'enabled' ? 'status-running' : schedule.status === 'completed' ? 'status-ready' : ''}`}>{scheduleStatusLabel(schedule.status)}</span></div><span className="muted">版本 {schedule.version}</span></div>
                {actionFailure && <FloatingError inline className="error-inline" role="alert">
                  未能确认此计划操作是否已生效。请先读取最新状态；不会自动重试。
                  {actionFailure.checkFailed && <span>最新状态仍无法读取，操作保持锁定。</span>}
                  <button type="button" className="button button-secondary" disabled={actionFailure.checking} onClick={() => void checkScheduleActionStatus(schedule.id)}>{actionFailure.checking ? '正在读取状态…' : '读取最新状态'}</button>
                </FloatingError>}
                <p className="schedule-card-meta">执行内容：{schedule.objective}</p>
                <p className="schedule-card-meta">{timingLabel(schedule.timing)} · 主机：{schedule.host_id ? hostItems.find((host) => host.id === schedule.host_id)?.name ?? schedule.host_id : '无（文本计划）'} · 模型：{modelItems.find((model) => model.id === schedule.model_id)?.name ?? schedule.model_id}</p>
                {schedule.personal_rule && <p className="schedule-card-meta">已绑定个人规则 {schedule.personal_rule.candidate_id} v{schedule.personal_rule.candidate_revision} · 来源记忆 {schedule.personal_rule.source_memory_id} v{schedule.personal_rule.source_memory_revision}</p>}
                <dl className="schedule-facts"><div><dt>下次运行</dt><dd>{schedule.next_run_at ? formatDate(schedule.next_run_at) : '无'}</dd></div><div><dt>当前运行</dt><dd>{schedule.current_run ? runStatusLabel(schedule.current_run.status) : '未运行'}</dd></div><div><dt>上次运行</dt><dd>{schedule.last_run ? `${runStatusLabel(schedule.last_run.status)} · ${formatDate(schedule.last_run.updated_at)}` : '尚无记录'}</dd></div><div><dt>运行预算</dt><dd>{schedule.budget.active_seconds} 秒 · {schedule.budget.tool_calls} 次工具调用 · {schedule.budget.model_tokens.toLocaleString()} tokens</dd></div></dl>
                {schedule.observation && <dl className="schedule-facts" aria-label="观察状态">
                  <div><dt>核实来源</dt><dd>{observationSourceOrigin(schedule.observation.url) || '来源不可显示'}</dd></div>
                  <div><dt>最近一次检查</dt><dd>{schedule.last_run?.schedule_version === schedule.version ? observationLabel(schedule.last_run) || '尚未核实' : '当前版本尚未检查'}</dd></div>
                  <div><dt>最后成功核实</dt><dd>{lastVerified?.finished_at ? formatDate(lastVerified.finished_at)
                    : expandedScheduleID === schedule.id && runs.isPending ? '正在查询…'
                    : runs.hasNextPage && expandedScheduleID === schedule.id ? '已加载记录中未找到，可加载更多' : '没有可显示的核实记录'}</dd></div>
                </dl>}
                <div className="schedule-actions">
                  {!scheduleWriteDenied && schedule.status !== 'completed' && !(schedule.status === 'enabled' && currentRunActive) && <button type="button" className="button button-secondary" disabled={scheduleAction.isPending || Boolean(actionFailure)} onClick={() => scheduleAction.mutate({ id: schedule.id, action: schedule.status === 'enabled' ? 'disable' : 'enable', expectedVersion: schedule.version })}>{schedule.status === 'enabled' ? '停用' : '启用'}</button>}
                  {!scheduleWriteDenied && currentRunActive && schedule.status === 'enabled' && <>
                    <button type="button" className="button button-secondary" disabled={scheduleAction.isPending || Boolean(actionFailure)} onClick={() => scheduleAction.mutate({ id: schedule.id, action: 'disable', expectedVersion: schedule.version, currentRunAction: 'continue' })}>停用并继续当前运行</button>
                    {cancellableRun && <button type="button" className="button button-danger-quiet" disabled={scheduleAction.isPending || Boolean(actionFailure)} onClick={() => scheduleAction.mutate({ id: schedule.id, action: 'disable', expectedVersion: schedule.version, currentRunAction: 'cancel', expectedRunID: cancellableRun.id })}>停用并取消当前运行</button>}
                  </>}
                  {!scheduleWriteDenied && <button type="button" className="button button-secondary" disabled={staleScheduleDraft || scheduleUpdate.isPending || Boolean(actionFailure)} onClick={() => {
                    scheduleUpdate.reset();
                    setScheduleForm({ mode: 'edit', schedule });
                  }}>编辑版本</button>}
                  <button type="button" className="button button-secondary" onClick={() => focusedScheduleID
                    ? setCollapsedFocusedScheduleID((current) => current === schedule.id ? null : schedule.id)
                    : setExpandedScheduleID((current) => current === schedule.id ? null : schedule.id)}>{expandedScheduleID === schedule.id ? '收起运行记录' : '运行记录'}</button>
                </div>
                {expandedScheduleID === schedule.id && <div className="schedule-runs">
                  {runs.isPending && !runs.data ? <p role="status">正在读取运行记录…</p>
                    : runs.isError && !runs.data ? <FloatingError inline className="error-inline" role="alert">{readFailureMessage('运行记录', runs.error)}<button type="button" className="button button-small button-secondary" onClick={() => void runs.refetch()}>{readRetryLabel('运行记录')}</button></FloatingError>
                      : scheduleRuns.length ? <ScreenPagination
                        items={scheduleRuns}
                        getKey={(run) => run.id}
                        estimatedItemHeight={54}
                        height="min(24dvh, 220px)"
                        gap={8}
                        ariaLabel={`${schedule.title}运行记录`}
                        className="schedule-run-pagination"
                        renderItem={(run) => <div className="schedule-run-row"><span>{run.scheduled_at ? formatDate(run.scheduled_at) : formatDate(run.created_at)} · {runStatusLabel(run.status)}{run.skip_reason ? ` · ${skipReasonLabel(run.skip_reason)}` : ''}{run.observation && ` · ${observationLabel(run)}`}</span><span>计划版本 {run.schedule_version}{run.task_id ? ` · 任务 ${run.task_id}` : ''}{run.personal_rule && ` · 规则 ${run.personal_rule.candidate_id} v${run.personal_rule.candidate_revision} / 来源 ${run.personal_rule.source_memory_id} v${run.personal_rule.source_memory_revision}`}{run.personal_rule_validation_status === 'validated' && ` · 来源校验通过${run.personal_rule_validated_at ? ` ${formatDate(run.personal_rule_validated_at)}` : ''}`}{run.personal_rule_validation_status === 'revoked' && ` · 来源已撤销${run.personal_rule_revoked_at ? ` ${formatDate(run.personal_rule_revoked_at)}` : ''}`}</span></div>}
                      />
                      : <p>还没有运行记录。</p>}
                  {runs.isError && runs.data && <FloatingError inline className="error-inline" role="alert">{readFailureMessage('运行记录', runs.error, true)}<button type="button" className="button button-small button-secondary" onClick={() => void (runs.isFetchNextPageError ? runs.fetchNextPage() : runs.refetch())}>{readRetryLabel('运行记录', true, runs.isFetchNextPageError)}</button></FloatingError>}
                  {runs.hasNextPage && !runs.isFetchNextPageError && <button type="button" className="button button-secondary" disabled={runs.isFetchingNextPage} onClick={() => void runs.fetchNextPage()}>{runs.isFetchingNextPage ? '正在加载…' : '加载更多运行记录'}</button>}
                </div>}
              </article>;
              }}
            />}
          </>}
      {scheduleLinkID === null && schedules.hasNextPage && !schedules.isFetchNextPageError && <button type="button" className="button button-secondary schedule-load-more" disabled={schedules.isFetchingNextPage} onClick={() => void schedules.fetchNextPage()}>{schedules.isFetchingNextPage ? '正在加载…' : '加载更多计划'}</button>}
    </section>
  </section>;
}

const webhookActionEventTypes = ['external_confirmation', 'resource_changed', 'workspace_changed', 'device_online', 'connector_state_changed'] as const;
const eventTriggerInstruction = '匹配事件后，仅继续由签名载荷指定的现有等待。';

type EventTriggerEditorFields = Pick<components['schemas']['CreateEventTriggerRequest'], 'name' | 'target_conversation_id' | 'event_types' | 'protocol'> & {
  action_event_type: string;
};

function EventTriggersPanel() {
  const client = useQueryClient();
  const [createOpen, setCreateOpen] = useState(false);
  const [editingID, setEditingID] = useState<string | null>(null);
  const [deliveryTriggerID, setDeliveryTriggerID] = useState<string | null>(null);
  const [oneTimeSecret, setOneTimeSecret] = useState<{ triggerID: string; value: string } | null>(null);
  const [secretMessage, setSecretMessage] = useState('');
  const [copyMessage, setCopyMessage] = useState('');
  const triggers = useQuery({ queryKey: ['event-triggers'], queryFn: portalApi.eventTriggers, retry: false });
  const deliveries = useQuery({
    queryKey: ['event-triggers', deliveryTriggerID, 'deliveries'],
    queryFn: () => portalApi.eventTriggerDeliveries(deliveryTriggerID!),
    enabled: Boolean(deliveryTriggerID), retry: false,
  });
  const showEditor = createOpen || Boolean(editingID);
  const conversations = useInfiniteQuery({
    queryKey: ['event-trigger-conversations'],
    queryFn: ({ pageParam }) => portalApi.conversations(pageParam, 100),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
    enabled: showEditor,
  });
  const conversationItems = conversations.data?.pages.flatMap((page) => page.items) ?? [];
  const create = useMutation({
    mutationFn: (fields: EventTriggerEditorFields) => portalApi.createEventTrigger({
      ...fields, action: 'wake_wait', instruction: eventTriggerInstruction, allowed_tools: [], resource_ids: [],
    }),
    gcTime: 0,
    onSuccess: async (result) => {
      setCreateOpen(false);
      setSecretMessage(result.secret ? '' : '服务端没有返回本次密钥；请轮换密钥后再保存。');
      if (result.secret) setOneTimeSecret({ triggerID: result.trigger.id, value: result.secret });
      await client.invalidateQueries({ queryKey: ['event-triggers'] });
    },
  });
  const update = useMutation({
    mutationFn: ({ trigger, fields }: { trigger: EventTrigger; fields: EventTriggerEditorFields }) => portalApi.updateEventTrigger(trigger.id, {
      ...fields, expected_revision: trigger.revision, action: 'wake_wait', instruction: trigger.instruction,
      allowed_tools: [], resource_ids: [], ...(trigger.expires_at ? { expires_at: trigger.expires_at } : {}),
    }),
    onSuccess: async () => {
      setEditingID(null);
      await client.invalidateQueries({ queryKey: ['event-triggers'] });
    },
  });
  const action = useMutation({
    mutationFn: ({ trigger, value }: { trigger: EventTrigger; value: components['schemas']['EventTriggerActionRequest']['action'] }) =>
      portalApi.eventTriggerAction(trigger.id, { action: value, expected_revision: trigger.revision }),
    gcTime: 0,
    onSuccess: async (result, variables) => {
      if (variables.value === 'rotate_secret') {
        setOneTimeSecret(null);
        setCopyMessage('');
        if ('trigger' in result && result.secret) {
          setSecretMessage('');
          setOneTimeSecret({ triggerID: result.trigger.id, value: result.secret });
        } else setSecretMessage('服务端没有返回新密钥；当前密钥可能已失效，请重试轮换。');
      }
      await client.invalidateQueries({ queryKey: ['event-triggers'] });
    },
  });
  const triggerItems = triggers.data?.items ?? [];
  const activeEdit = triggerItems.find((trigger) => trigger.id === editingID) ?? null;

  return <section className="om-capability-page" aria-labelledby="event-triggers-title">
    <section className="connection-section">
      <div className="connection-section-heading">
        <div><h2 id="event-triggers-title">外部事件</h2><p>接收经过签名验证的事件，并继续它指定的现有等待。</p></div>
        <button type="button" className="button button-primary om-create-button" onClick={() => { setCreateOpen((open) => !open); setEditingID(null); }}>{createOpen ? '收起' : '＋ 新建事件入口'}</button>
      </div>
      <div className="om-protocol-info" role="note">
        <p><strong>来源协议：</strong>创建时选择 Morde 通用签名 JSON 或 GitHub <code>repository_dispatch</code>。协议会绑定到入口；密钥签发后不能更改。</p>
        <p><strong>迁移旧入口：</strong>旧入口已停用且旧密钥已撤销。请先编辑并选择协议、保存配置，再轮换密钥后启用。</p>
        <p><strong>事件筛选：</strong>通用方式按正文的 <code>event_type</code> 匹配；GitHub 方式固定为 <code>repository_dispatch</code>。</p>
        <p><strong>通用方式字段：</strong>请求需有 <code>event_type</code>、<code>task_id</code>、<code>task_revision</code>、<code>wait_sequence</code>，并提供 <code>X-Morde-Webhook-Timestamp</code>、<code>X-Morde-Webhook-Delivery-ID</code>、<code>X-Morde-Webhook-Signature</code>。</p>
        <p><strong>GitHub 方式字段：</strong><code>X-GitHub-Event</code> 必须是 <code>repository_dispatch</code>；<code>client_payload</code> 需包含任务 ID、修订版本和等待序号，并提供 <code>X-GitHub-Delivery</code> 与 <code>X-Hub-Signature-256</code>。</p>
        <p>此入口只支持恢复签名载荷指定的现有等待。新建任务和只发消息暂未接通；HTTP 202 只表示事件已接收，不代表等待已恢复或任务已完成。</p>
      </div>
      {secretMessage && <FloatingError inline className="om-inline-error" role="alert">{secretMessage}</FloatingError>}
      {oneTimeSecret && <div className="om-secret-reveal" role="status" aria-label="一次性 Webhook 密钥">
        <h3>请立即保存这把密钥</h3>
        <p>密钥只在创建或轮换成功后显示一次。关闭后不能再次查看，只能重新轮换。</p>
        <span>接收地址</span><code className="om-secret-endpoint">{window.location.origin}/hooks/{oneTimeSecret.triggerID}</code>
        <span>签名密钥</span><code className="om-secret-value">{oneTimeSecret.value}</code>
        <div className="om-secret-actions">
          <button type="button" className="button button-secondary" onClick={() => void copyToClipboard(oneTimeSecret.value).then((ok) => setCopyMessage(ok ? '密钥已复制。' : '复制失败，请手动保存后关闭。'))}>复制密钥</button>
          <button type="button" className="button button-secondary" onClick={() => void copyToClipboard(`${window.location.origin}/hooks/${oneTimeSecret.triggerID}`).then((ok) => setCopyMessage(ok ? '接收地址已复制。' : '复制失败，请手动复制接收地址。'))}>复制接收地址</button>
          <button type="button" className="button button-primary" onClick={() => { setOneTimeSecret(null); setCopyMessage(''); }}>我已保存，关闭</button>
        </div>
        {copyMessage && <p role="status">{copyMessage}</p>}
      </div>}
      {createOpen && <EventTriggerEditor
        conversations={conversationItems}
        conversationsLoading={conversations.isPending}
        conversationsError={conversations.isError ? conversations.error : null}
        conversationsRetryLabel={conversations.isError ? readRetryLabel('对话', Boolean(conversations.data), conversations.isFetchNextPageError) : null}
        onRetryConversations={() => void (conversations.isFetchNextPageError ? conversations.fetchNextPage() : conversations.refetch())}
        conversationsHasMore={conversations.hasNextPage}
        conversationsLoadingMore={conversations.isFetchingNextPage}
        onLoadMoreConversations={() => void conversations.fetchNextPage()}
        busy={create.isPending}
        onCancel={() => { setCreateOpen(false); create.reset(); }}
        onSubmit={(fields) => { setOneTimeSecret(null); setSecretMessage(''); create.mutate(fields); }}
      />}
      {create.error && <FloatingError inline className="om-inline-error" role="alert">无法创建事件入口：{errorDetails(create.error).message}</FloatingError>}
      {update.error && <FloatingError inline className="om-inline-error" role="alert">无法保存事件入口：{errorDetails(update.error).message}</FloatingError>}
      {action.error && <FloatingError inline className="om-inline-error" role="alert">无法更新事件入口：{errorDetails(action.error).message}</FloatingError>}
      {triggers.isPending ? <div className="loading-card" role="status">正在读取事件入口…</div>
        : triggers.isError && !triggers.data ? <FloatingError inline className="error-card" role="alert">{readFailureMessage('事件入口', triggers.error)}<button type="button" className="button button-secondary" onClick={() => void triggers.refetch()}>{readRetryLabel('事件入口')}</button></FloatingError>
          : <div className="om-event-cards">{triggerItems.length === 0 ? <div className="empty-card"><p>还没有外部事件入口。</p></div>
            : triggerItems.map((trigger) => <article className="schedule-card" key={trigger.id}>
              <div className="schedule-card-heading"><div><h3>{trigger.name}</h3><span className={`status om-status ${trigger.enabled ? 'status-running' : ''}`}>{trigger.enabled ? '已启用' : '已停用'}</span></div><span className="muted">配置版本 {trigger.revision} · 密钥版本 {trigger.secret_version}</span></div>
              <div className="om-event-meta"><span>来源协议：{eventTriggerProtocolLabel(trigger.protocol)}</span><span>事件类型：{trigger.event_types.join('、')}</span><span>动作：继续匹配的现有等待 · 对话已绑定</span><span>密钥：{trigger.has_secret ? '可用' : '不可用'}</span></div>
              {activeEdit?.id === trigger.id && <EventTriggerEditor
                key={`${trigger.id}:${trigger.revision}`}
                initial={trigger}
                conversations={conversationItems}
                conversationsLoading={conversations.isPending}
                conversationsError={conversations.isError ? conversations.error : null}
                conversationsRetryLabel={conversations.isError ? readRetryLabel('对话', Boolean(conversations.data), conversations.isFetchNextPageError) : null}
                onRetryConversations={() => void (conversations.isFetchNextPageError ? conversations.fetchNextPage() : conversations.refetch())}
                conversationsHasMore={conversations.hasNextPage}
                conversationsLoadingMore={conversations.isFetchingNextPage}
                onLoadMoreConversations={() => void conversations.fetchNextPage()}
                busy={update.isPending}
                onCancel={() => { setEditingID(null); update.reset(); }}
                onSubmit={(fields) => update.mutate({ trigger, fields })}
              />}
              <div className="schedule-actions om-control-row">
                <button type="button" className="button button-secondary" disabled={action.isPending} onClick={() => { setEditingID((current) => current === trigger.id ? null : trigger.id); setCreateOpen(false); }}>{editingID === trigger.id ? '收起编辑' : '编辑配置'}</button>
                <button type="button" className="button button-secondary" disabled={action.isPending || trigger.protocol === 'unconfigured'} onClick={() => action.mutate({ trigger, value: trigger.enabled ? 'disable' : 'enable' })}>{trigger.enabled ? '停用' : '启用'}</button>
                <button type="button" className="button button-secondary" disabled={action.isPending || trigger.protocol === 'unconfigured'} onClick={() => action.mutate({ trigger, value: 'rotate_secret' })}>轮换密钥</button>
                <button type="button" className="button button-secondary" onClick={() => setDeliveryTriggerID((current) => current === trigger.id ? null : trigger.id)}>{deliveryTriggerID === trigger.id ? '收起投递状态' : '投递状态'}</button>
              </div>
              {deliveryTriggerID === trigger.id && <div className="om-delivery-list" aria-label={`${trigger.name}投递状态`}>
                <button type="button" className="button button-small button-secondary" disabled={deliveries.isFetching} onClick={() => void deliveries.refetch()}>{deliveries.isFetching ? '正在刷新…' : '刷新投递状态'}</button>
                {deliveries.isPending && <p role="status">正在读取投递状态…</p>}
                {deliveries.isError && <FloatingError inline role="alert">{readFailureMessage('投递状态', deliveries.error, Boolean(deliveries.data))}<button type="button" className="button button-secondary" onClick={() => void deliveries.refetch()}>{readRetryLabel('投递状态', Boolean(deliveries.data))}</button></FloatingError>}
                {deliveries.data?.items.length === 0 && <p>还没有投递记录。</p>}
                {deliveries.data?.items.map((delivery) => <div className="om-delivery-row" key={delivery.receipt_id}>
                  <span>{delivery.event_type} · {eventDeliveryStatusLabel(delivery.status)}</span>
                  <span>收到：{formatDate(delivery.received_at)} · 尝试 {delivery.attempts} 次</span>
                  <span>{delivery.error_code ? eventDeliveryErrorLabel(delivery.error_code) : delivery.dispatched_at ? `完成：${formatDate(delivery.dispatched_at)}` : `更新：${formatDate(delivery.updated_at)}`}</span>
                </div>)}
                <p className="om-field-help">这里只展示事件类型、状态和时间；原始事件正文不会显示。</p>
              </div>}
            </article>)}</div>}
      {triggers.isError && triggers.data && <FloatingError inline className="error-inline" role="alert">{readFailureMessage('事件入口', triggers.error, true)}<button type="button" className="button button-secondary" onClick={() => void triggers.refetch()}>{readRetryLabel('事件入口', true)}</button></FloatingError>}
    </section>
  </section>;
}

function EventTriggerEditor({ initial, conversations, conversationsLoading, conversationsError, conversationsRetryLabel, onRetryConversations, conversationsHasMore, conversationsLoadingMore, onLoadMoreConversations, busy, onCancel, onSubmit }: {
  initial?: EventTrigger;
  conversations: Conversation[];
  conversationsLoading: boolean;
  conversationsError: unknown | null;
  conversationsRetryLabel: string | null;
  onRetryConversations: () => void;
  conversationsHasMore: boolean;
  conversationsLoadingMore: boolean;
  onLoadMoreConversations: () => void;
  busy: boolean;
  onCancel: () => void;
  onSubmit: (fields: EventTriggerEditorFields) => void;
}) {
  const [name, setName] = useState(initial?.name ?? '');
  const [protocol, setProtocol] = useState<'generic' | 'github' | ''>(initial?.protocol === 'unconfigured' ? '' : initial?.protocol ?? 'generic');
  const [conversationID, setConversationID] = useState(initial?.target_conversation_id ?? '');
  const [eventTypesText, setEventTypesText] = useState(initial?.protocol === 'github' ? 'repository_dispatch' : initial?.event_types.join('\n') ?? '');
  const [actionEventType, setActionEventType] = useState(initial?.action_event_type ?? 'external_confirmation');
  const [formError, setFormError] = useState('');
  const selectedConversationID = conversationID || conversations[0]?.id || '';
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const eventTypes = [...new Set(eventTypesText.split(/[\n,]/u).map((value) => value.trim()).filter(Boolean))];
    if (!protocol) {
      setFormError('请选择来源协议。');
      return;
    }
    if (eventTypes.length < 1 || eventTypes.length > 32 || eventTypes.some((value) => value.length > 96)) {
      setFormError('请填写 1 到 32 个事件类型，每个不超过 96 个字符。');
      return;
    }
    if (protocol === 'github' && (eventTypes.length !== 1 || eventTypes[0] !== 'repository_dispatch')) {
      setFormError('GitHub 入口只能接收 repository_dispatch。');
      return;
    }
    if (!selectedConversationID) {
      setFormError('请先创建一个对话，再绑定事件入口。');
      return;
    }
    setFormError('');
    onSubmit({ name: name.trim(), target_conversation_id: selectedConversationID, protocol, event_types: eventTypes, action_event_type: actionEventType });
  };
  return <form className="form-card form-stack om-form-card" onSubmit={submit}>
    <h3>{initial ? '编辑事件入口' : '新建外部事件入口'}</h3>
    <div className="om-form-grid">
      <label>入口名称<input value={name} maxLength={80} required onChange={(event) => setName(event.target.value)} placeholder="例如：部署完成通知" /></label>
      <label>来源协议<select value={protocol} required disabled={Boolean(initial && initial.protocol !== 'unconfigured')} onChange={(event) => { const next = event.target.value as typeof protocol; setProtocol(next); if (next === 'github') setEventTypesText('repository_dispatch'); }}>
        <option value="">请选择协议</option><option value="generic">Morde 通用签名 JSON</option><option value="github">GitHub repository_dispatch</option>
      </select><span className="om-field-help">{initial?.protocol === 'unconfigured' ? '保存所选协议后，需重新轮换密钥才能启用。' : initial ? '该入口的来源协议已绑定，不能在这里更改。' : '保存并签发密钥后不能更改来源协议；要更改时请停用入口并新建入口。'}</span></label>
      <label>接收后关联的对话<select value={selectedConversationID} required onChange={(event) => setConversationID(event.target.value)}>
        <option value="">请选择对话</option>{conversations.map((conversation) => <option key={conversation.id} value={conversation.id}>{conversation.title || '新对话'}</option>)}
      </select>{conversationsLoading && <span className="om-field-help">正在读取对话…</span>}</label>
      <label className="om-form-wide">事件类型筛选<textarea value={eventTypesText} maxLength={3072} rows={3} required disabled={protocol === 'github'} onChange={(event) => setEventTypesText(event.target.value)} placeholder={'每行一个，例如：\nrelease.published\nbuild.completed'} /><span className="om-filter-help">{protocol === 'github' ? <>GitHub 入口固定为 <code>repository_dispatch</code>。</> : <>通用方式按正文的 <code>event_type</code> 匹配。最多 32 种类型。</>}</span></label>
      <label>匹配后发出的等待事件<select value={actionEventType} onChange={(event) => setActionEventType(event.target.value)}>{webhookActionEventTypes.map((value) => <option key={value} value={value}>{webhookWaitEventLabel(value)}</option>)}</select></label>
      <label>唯一动作<select value="wake_wait" disabled><option value="wake_wait">继续已有等待</option></select><span className="om-field-help">服务端目前只接通此动作；不会新建任务或只发送消息。</span></label>
      <p className="om-protocol-info om-form-wide">事件载荷必须使用所选协议签名，并包含现有等待任务所需的标识。密钥仅在创建或轮换后显示一次。</p>
    </div>
    {conversationsError !== null && <FloatingError inline role="alert">{readFailureMessage('对话列表', conversationsError, conversations.length > 0)}<button type="button" className="button button-secondary" onClick={onRetryConversations}>{conversationsRetryLabel}</button></FloatingError>}
    {formError && <FloatingError inline role="alert">{formError}</FloatingError>}
    <div className="om-form-actions"><button type="button" className="button button-secondary" disabled={busy} onClick={onCancel}>取消</button><button type="submit" className="button button-primary" disabled={busy || conversationsLoading || conversations.length === 0}>{busy ? '保存中…' : initial ? '保存配置' : '创建入口'}</button></div>
    {conversationsHasMore && !conversationsError && <button type="button" className="button button-secondary" disabled={conversationsLoadingMore} onClick={onLoadMoreConversations}>{conversationsLoadingMore ? '正在加载…' : '加载更多对话'}</button>}
    {!conversationsLoading && !conversationsError && conversations.length === 0 && <FloatingNotice className="notice-warning">当前没有可用对话，请先在对话页创建一个对话。</FloatingNotice>}
  </form>;
}

function eventDeliveryStatusLabel(status: components['schemas']['EventTriggerDeliverySummary']['status']) {
  return ({ pending: '等待处理', ignored: '已忽略', pending_review: '等待复核', processing: '处理中', dispatched: '已发送到等待', failed: '处理失败', unknown: '状态未知' })[status];
}

function eventTriggerProtocolLabel(protocol: EventTrigger['protocol']) {
  return ({ generic: 'Morde 通用签名 JSON', github: 'GitHub repository_dispatch', unconfigured: '未配置（需重新绑定）' })[protocol];
}

function eventDeliveryErrorLabel(code: string) {
  const labels: Record<string, string> = {
    action_not_supported: '当前事件动作暂不支持', event_type_mismatch: '事件类型与筛选不一致', github_event_unsupported: 'GitHub 目前只支持 repository_dispatch',
    payload_invalid: '签名载荷缺少等待任务信息', trigger_changed: '入口已变更或停用，事件未继续', wait_event_invalid: '等待事件无效', wait_not_current: '目标等待已结束或已变化',
  };
  return labels[code] ?? '处理未成功，请检查事件入口和目标等待';
}

function webhookWaitEventLabel(value: string) {
  return ({ external_confirmation: '外部确认', resource_changed: '资源变化', workspace_changed: '工作区变化', device_online: '设备上线', connector_state_changed: '连接状态变化' })[value] ?? value;
}

async function copyToClipboard(value: string) {
  try {
    await navigator.clipboard.writeText(value);
    return true;
  } catch {
    return false;
  }
}

function MonitorsPanel() {
  const client = useQueryClient();
  const [createOpen, setCreateOpen] = useState(false);
  const [observationsMonitorID, setObservationsMonitorID] = useState<string | null>(null);
  const [controlFailures, setControlFailures] = useState<Record<string, { action: MonitorControlKind; error: unknown }>>({});
  const monitors = useInfiniteQuery({
    queryKey: ['monitors'],
    queryFn: ({ pageParam }) => portalApi.monitors(pageParam ? { cursor: pageParam, limit: 100 } : { limit: 100 }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  const conversations = useInfiniteQuery({
    queryKey: ['monitor-conversations'],
    queryFn: ({ pageParam }) => portalApi.conversations(pageParam, 100),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor || undefined,
    enabled: createOpen,
  });
  const workspaces = useQuery({ queryKey: ['monitor-workspaces'], queryFn: portalApi.workspaces, enabled: createOpen, retry: false });
  const hosts = useQuery({ queryKey: ['monitor-hosts'], queryFn: portalApi.hosts, enabled: createOpen, retry: false });
  const observations = useQuery({
    queryKey: ['monitors', observationsMonitorID, 'observations'],
    queryFn: () => portalApi.monitorObservations(observationsMonitorID!),
    enabled: Boolean(observationsMonitorID), retry: false,
  });
  const create = useMutation({
    mutationFn: (body: components['schemas']['CreateMonitorRequest']) => portalApi.createMonitor(body),
    onSuccess: async () => {
      setCreateOpen(false);
      await client.invalidateQueries({ queryKey: ['monitors'] });
    },
  });
  const control = useMutation({
    mutationFn: ({ monitor, value }: { monitor: Monitor; value: MonitorControlKind }) =>
      portalApi.monitorAction(monitor.id, { action: value, expected_version: monitor.version }),
    onSuccess: async (_updated, { monitor }) => {
      setControlFailures((current) => {
        const next = { ...current };
        delete next[monitor.id];
        return next;
      });
      await client.invalidateQueries({ queryKey: ['monitors'] });
    },
    onError: (error, { monitor, value }) => {
      setControlFailures((current) => ({ ...current, [monitor.id]: { action: value, error } }));
    },
  });
  const conversationItems = conversations.data?.pages.flatMap((page) => page.items) ?? [];
  const workspaceItems = workspaces.data?.items ?? [];
  const hostItems = hosts.data?.items ?? [];
  const monitorItems = monitors.data?.pages.flatMap((page) => page.items) ?? [];
  const monitorsUnsupported = monitors.isError && isUnsupportedCollectionRead('监控列表', monitors.error);

  return <section className="om-capability-page" aria-labelledby="monitors-title">
    <section className="connection-section">
      <div className="connection-section-heading">
        <div><h2 id="monitors-title">条件监控</h2><p>按条件观察文件或任务状态，达到条件后执行一次指定动作。</p></div>
        <div className="inline-actions">
          <button type="button" className="button button-secondary" disabled={monitors.isFetching || monitorsUnsupported}
            aria-describedby={monitorsUnsupported ? 'monitor-list-read-error' : undefined} onClick={() => void monitors.refetch()}>{monitors.isFetching ? '正在刷新…' : '刷新状态'}</button>
          <button type="button" className="button button-primary om-create-button" disabled={monitorsUnsupported}
            aria-describedby={monitorsUnsupported ? 'monitor-list-read-error' : undefined} onClick={() => setCreateOpen((open) => !open)}>{createOpen ? '收起' : '＋ 新建条件监控'}</button>
        </div>
      </div>
      <div className="notice notice-info">条件监控会按你选择的条件持续检查；定时计划和对话中的后续跟进会在设定时间提醒，不会监测条件。</div>
      {createOpen && <MonitorEditor
        conversations={conversationItems}
        conversationsLoading={conversations.isPending}
        conversationsError={conversations.isError ? conversations.error : null}
        conversationsRetryLabel={conversations.isError ? readRetryLabel('对话', Boolean(conversations.data), conversations.isFetchNextPageError) : null}
        onRetryConversations={() => void (conversations.isFetchNextPageError ? conversations.fetchNextPage() : conversations.refetch())}
        conversationsHasMore={conversations.hasNextPage}
        conversationsLoadingMore={conversations.isFetchingNextPage}
        onLoadMoreConversations={() => void conversations.fetchNextPage()}
        workspaces={workspaceItems}
        workspacesLoading={workspaces.isPending}
        workspacesError={workspaces.isError ? workspaces.error : null}
        onRetryWorkspaces={() => void workspaces.refetch()}
        hosts={hostItems}
        hostsLoading={hosts.isPending}
        hostsError={hosts.isError ? hosts.error : null}
        onRetryHosts={() => void hosts.refetch()}
        busy={create.isPending}
        creationBlocked={monitorsUnsupported}
        onCancel={() => { setCreateOpen(false); create.reset(); }}
        onSubmit={(body) => { if (!monitorsUnsupported) create.mutate(body); }}
      />}
      {create.error && <FloatingError inline className="om-inline-error" role="alert">无法创建监控：{errorDetails(create.error).message}</FloatingError>}
      {monitors.isError && monitors.data && <FloatingError id="monitor-list-read-error" inline className="error-card" role="alert">
        {readFailureMessage('监控列表', monitors.error, true)}
        {canRetryCollectionRead('监控列表', monitors.error) && <button type="button" className="button button-secondary" disabled={monitors.isFetching}
          onClick={() => void (monitors.isFetchNextPageError ? monitors.fetchNextPage() : monitors.refetch())}>
          {monitors.isFetching ? (monitors.isFetchNextPageError ? '正在加载…' : '正在刷新…') : readRetryLabel('监控', true, monitors.isFetchNextPageError)}
        </button>}
      </FloatingError>}
      {monitors.isPending && !monitors.data ? <div className="loading-card" role="status">正在读取监控…</div>
        : monitors.isError && !monitors.data ? <FloatingError id="monitor-list-read-error" inline className="error-card" role="alert">{readFailureMessage('监控列表', monitors.error)}{canRetryCollectionRead('监控列表', monitors.error) && <button type="button" className="button button-secondary" disabled={monitors.isFetching}
          onClick={() => void monitors.refetch()}>{monitors.isFetching ? '正在读取…' : readRetryLabel('监控')}</button>}</FloatingError>
          : <div className="om-monitor-cards">{monitorItems.length === 0 ? <div className="empty-card"><p>还没有条件监控。</p></div>
            : monitorItems.map((monitor) => {
              const controlFailure = controlFailures[monitor.id];
              const controlLocked = controlFailure !== undefined;
              return <article className="schedule-card" key={monitor.id}>
              <div className="schedule-card-heading"><div><h3>{monitorConditionSummary(monitor.condition)}</h3><span className={`status om-status ${monitor.status === 'enabled' ? 'status-running' : monitor.status === 'satisfied' ? 'status-ready' : ''}`}>{monitorStatusLabel(monitor.status)}</span></div><span className="muted">版本 {monitor.version}</span></div>
              <div className="om-monitor-meta"><span>{monitorPolicyLabel(monitor.policy)} · 到期：{formatDate(monitor.policy.expires_at)}</span><span>满足后：{monitorActionLabel(monitor.action)} · 对话已关联</span><span>下次检查：{monitor.next_check_at ? formatDate(monitor.next_check_at) : '暂无排定检查'}</span></div>
              {controlFailure && <FloatingError inline className="om-inline-error" role="alert">
                {monitorControlFailureMessage(controlFailure.action, controlFailure.error)}
                <button type="button" className="button button-secondary" disabled={monitors.isFetching} onClick={() => {
                  void monitors.refetch().then((result) => {
                    if (result.isError) return;
                    setControlFailures({});
                  });
                }}>{monitors.isFetching ? '正在读取状态…' : '重新读取状态'}</button>
              </FloatingError>}
              {monitor.last_observation && <p className={`notice ${monitor.last_observation.outcome === 'uncheckable' ? 'notice-warning' : monitor.last_observation.outcome === 'satisfied' ? 'notice-success' : 'notice-info'}`}>
                最近检查：{monitorOutcomeLabel(monitor.last_observation.outcome)} · {formatDate(monitor.last_observation.checked_at)}
                {monitor.last_observation.reason ? ` · ${monitorReasonLabel(monitor.last_observation.reason)}` : ''}
                {monitor.last_observation.evidence.state_code ? ` · ${monitorStateLabel(monitor.last_observation.evidence.state_code)}` : ''}
                {monitor.last_observation.evidence.response_truncated ? ' · 检查结果已截断' : ''}
              </p>}
              <div className="schedule-actions om-control-row">
                {monitor.status === 'enabled' && <button type="button" className="button button-secondary" disabled={control.isPending || monitors.isFetching || controlLocked} onClick={() => control.mutate({ monitor, value: 'pause' })}>暂停</button>}
                {monitor.status === 'paused' && <button type="button" className="button button-secondary" disabled={control.isPending || monitors.isFetching || controlLocked} onClick={() => control.mutate({ monitor, value: 'resume' })}>继续</button>}
                {['enabled', 'paused'].includes(monitor.status) && <button type="button" className="button button-danger-quiet" disabled={control.isPending || monitors.isFetching || controlLocked} onClick={() => control.mutate({ monitor, value: 'stop' })}>停止</button>}
                <button type="button" className="button button-secondary" onClick={() => setObservationsMonitorID((current) => current === monitor.id ? null : monitor.id)}>{observationsMonitorID === monitor.id ? '收起检查记录' : '检查记录'}</button>
              </div>
              {observationsMonitorID === monitor.id && <div className="om-observation-list" aria-label="监控检查记录">
                <button type="button" className="button button-small button-secondary" disabled={observations.isFetching} onClick={() => void observations.refetch()}>{observations.isFetching ? '正在刷新…' : '刷新检查记录'}</button>
                {observations.isPending && <p role="status">正在读取检查记录…</p>}
                {observations.isError && <FloatingError inline role="alert">{readFailureMessage('检查记录', observations.error, Boolean(observations.data))}<button type="button" className="button button-secondary" onClick={() => void observations.refetch()}>{readRetryLabel('检查记录', Boolean(observations.data))}</button></FloatingError>}
                {observations.data?.items.length === 0 && <p>还没有检查记录。</p>}
                {observations.data?.items.map((item, index) => <div className="om-observation-row" key={`${item.checked_at}:${index}`}>
                  <span>{monitorOutcomeLabel(item.outcome)}{item.reason ? ` · ${monitorReasonLabel(item.reason)}` : ''}</span>
                  <span>{item.evidence.state_code ? monitorStateLabel(item.evidence.state_code) : '没有更多核实信息'}</span>
                  <span>{formatDate(item.checked_at)}</span>
                </div>)}
                <p className="om-field-help">检查记录只保存有限状态与核实信息，不含文件内容、网页正文或进程输出。</p>
              </div>}
            </article>;
            })}</div>}
      {monitors.hasNextPage && !monitors.isFetchNextPageError && <button type="button" className="button button-secondary schedule-load-more" disabled={monitors.isFetchingNextPage} onClick={() => void monitors.fetchNextPage()}>{monitors.isFetchingNextPage ? '正在加载…' : '加载更多监控'}</button>}
    </section>
  </section>;
}

function MonitorEditor({ conversations, conversationsLoading, conversationsError, conversationsRetryLabel, onRetryConversations, conversationsHasMore, conversationsLoadingMore, onLoadMoreConversations,
  workspaces, workspacesLoading, workspacesError, onRetryWorkspaces, hosts, hostsLoading, hostsError, onRetryHosts, busy, creationBlocked, onCancel, onSubmit }: {
  conversations: Conversation[];
  conversationsLoading: boolean;
  conversationsError: unknown | null;
  conversationsRetryLabel: string | null;
  onRetryConversations: () => void;
  conversationsHasMore: boolean;
  conversationsLoadingMore: boolean;
  onLoadMoreConversations: () => void;
  workspaces: Workspace[];
  workspacesLoading: boolean;
  workspacesError: unknown | null;
  onRetryWorkspaces: () => void;
  hosts: Host[];
  hostsLoading: boolean;
  hostsError: unknown | null;
  onRetryHosts: () => void;
  busy: boolean;
  creationBlocked: boolean;
  onCancel: () => void;
  onSubmit: (body: components['schemas']['CreateMonitorRequest']) => void;
}) {
  const [conversationID, setConversationID] = useState('');
  const [conditionKind, setConditionKind] = useState<MonitorCondition['kind']>('file');
  const [workspaceID, setWorkspaceID] = useState('');
  const [filePath, setFilePath] = useState('');
  const [filePredicate, setFilePredicate] = useState<components['schemas']['MonitorFileCondition']['predicate']>('appears');
  const [processHostID, setProcessHostID] = useState('');
  const [processPID, setProcessPID] = useState('');
  const [processStartIdentity, setProcessStartIdentity] = useState('');
  const [processPredicate, setProcessPredicate] = useState<components['schemas']['MonitorProcessCondition']['predicate']>('exits');
  const [webURL, setWebURL] = useState('https://');
  const [webText, setWebText] = useState('');
  const [webPredicate, setWebPredicate] = useState<components['schemas']['MonitorWebCondition']['predicate']>('contains');
  const [taskID, setTaskID] = useState('');
  const [taskRevision, setTaskRevision] = useState('1');
  const [taskSubject, setTaskSubject] = useState<MonitorTaskCondition['subject']>('task');
  const [taskState, setTaskState] = useState<components['schemas']['TaskStatus']>('completed');
  const [agentSessionID, setAgentSessionID] = useState('');
  const [agentState, setAgentState] = useState<MonitorAgentState>('succeeded');
  const [policyMode, setPolicyMode] = useState<components['schemas']['MonitorPolicy']['mode']>('once');
  const [checkInterval, setCheckInterval] = useState(60);
  const [expiresAt, setExpiresAt] = useState(defaultMonitorExpiry());
  const [actionKind, setActionKind] = useState<MonitorActionKind>('notify');
  const [actionTaskID, setActionTaskID] = useState('');
  const [actionTaskRevision, setActionTaskRevision] = useState('1');
  const [actionWaitSequence, setActionWaitSequence] = useState('1');
  const [actionEventType, setActionEventType] = useState('external_confirmation');
  const [formError, setFormError] = useState('');
  const selectedConversationID = conversationID || conversations[0]?.id || '';
  const workspaceSelection = workspaceID || workspaces.find((workspace) => workspace.state === 'ready')?.id || '';
  const processHostSelection = processHostID || hosts.find((host) => host.state === 'running')?.id || '';
  const unsupportedReason = conditionKind === 'web'
    ? null
    : conditionKind === 'process'
      ? '当前服务尚未接入进程身份读取能力；保存后检查会显示“不可检查”，不会判断进程是否存在。'
      : null;
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (creationBlocked) return;
    if (!selectedConversationID) { setFormError('请先创建一个对话，再创建条件监控。'); return; }
    const expiry = new Date(expiresAt);
    if (!Number.isFinite(expiry.getTime())) { setFormError('请选择有效的到期时间。'); return; }
    let condition: MonitorCondition;
    if (conditionKind === 'file') {
      if (!workspaceSelection) { setFormError('当前没有可用工作区，无法创建文件监控。'); return; }
      condition = { kind: 'file', file: { root: { kind: 'workspace', id: workspaceSelection }, path: filePath.trim(), predicate: filePredicate } };
    } else if (conditionKind === 'process') {
      if (!processHostSelection) { setFormError('当前没有运行中的云端电脑，无法设置进程目标。'); return; }
      condition = { kind: 'process', process: { target: { kind: 'host', id: processHostSelection }, pid: Number(processPID), start_identity: processStartIdentity.trim(), predicate: processPredicate } };
    } else if (conditionKind === 'web') {
      let targetURL: URL;
      try { targetURL = new URL(webURL.trim()); }
      catch { setFormError('请输入有效的 HTTPS 网页地址。'); return; }
      if (targetURL.protocol !== 'https:' || !targetURL.hostname || targetURL.username || targetURL.password || targetURL.hash) {
        setFormError('网页条件只接受不含账号信息或片段的 HTTPS 地址。');
        return;
      }
      condition = { kind: 'web', web: { url: webURL.trim(), text: webText.trim(), predicate: webPredicate } };
    } else {
      const revision = Number(taskRevision);
      condition = { kind: 'task', task: {
        task_id: taskID.trim(), task_revision: revision, subject: taskSubject,
        ...(taskSubject === 'task' ? { expected_task_state: taskState } : { agent_session_id: agentSessionID.trim(), expected_agent_state: agentState }),
      } };
    }
    let action: MonitorAction;
    if (actionKind === 'notify') action = { kind: 'notify', conversation_id: selectedConversationID };
    else action = { kind: 'resume_wait', task_id: actionTaskID.trim(), task_revision: Number(actionTaskRevision), wait_sequence: Number(actionWaitSequence), event_type: actionEventType };
    const policy: components['schemas']['MonitorPolicy'] = policyMode === 'once'
      ? { mode: 'once', expires_at: expiry.toISOString() }
      : { mode: 'repeat', check_interval_seconds: Number(checkInterval), expires_at: expiry.toISOString() };
    setFormError('');
    onSubmit({ conversation_id: selectedConversationID, condition, policy, action });
  };
  return <form className="form-card form-stack om-form-card" onSubmit={submit}>
    <h3>新建条件监控</h3>
    <div className="om-form-grid">
      <label>关联对话<select value={selectedConversationID} required onChange={(event) => setConversationID(event.target.value)}><option value="">请选择对话</option>{conversations.map((conversation) => <option key={conversation.id} value={conversation.id}>{conversation.title || '新对话'}</option>)}</select>{conversationsLoading && <span className="om-field-help">正在读取对话…</span>}</label>
      <label>观察条件<select value={conditionKind} onChange={(event) => setConditionKind(event.target.value as MonitorCondition['kind'])}><option value="file">工作区文件</option><option value="task">任务或 Agent 状态</option><option value="web">网页文本</option><option value="process">进程状态</option></select></label>
      {conditionKind === 'file' && <>
        <label>工作区<select value={workspaceSelection} required onChange={(event) => setWorkspaceID(event.target.value)}><option value="">请选择可用工作区</option>{workspaces.filter((workspace) => workspace.state === 'ready').map((workspace) => <option key={workspace.id} value={workspace.id}>{workspace.name}</option>)}</select>{workspacesLoading && <span className="om-field-help">正在读取工作区…</span>}</label>
        <label>相对文件路径<input value={filePath} maxLength={1024} required onChange={(event) => setFilePath(event.target.value)} placeholder="reports/status.txt" /></label>
        <label>条件<select value={filePredicate} onChange={(event) => setFilePredicate(event.target.value as typeof filePredicate)}><option value="appears">文件出现</option><option value="disappears">文件消失</option><option value="changes">文件内容发生变化</option></select><span className="om-field-help">消失和变化会在创建时由服务端读取并保存基线；不会把文件内容写入检查记录。</span></label>
      </>}
      {conditionKind === 'process' && <>
        <label>云端电脑<select value={processHostSelection} required onChange={(event) => setProcessHostID(event.target.value)}><option value="">请选择运行中的电脑</option>{hosts.filter((host) => host.state === 'running').map((host) => <option key={host.id} value={host.id}>{host.name || '云端电脑'}</option>)}</select>{hostsLoading && <span className="om-field-help">正在读取云端电脑…</span>}</label>
        <label>进程 PID<input type="number" min={1} required value={processPID} onChange={(event) => setProcessPID(event.target.value)} /></label>
        <label>进程启动身份<input value={processStartIdentity} maxLength={128} required onChange={(event) => setProcessStartIdentity(event.target.value)} /></label>
        <label>条件<select value={processPredicate} onChange={(event) => setProcessPredicate(event.target.value as typeof processPredicate)}><option value="runs">进程运行中</option><option value="exits">进程已退出</option></select></label>
        {unsupportedReason && <div className="notice notice-warning om-form-wide">{unsupportedReason}</div>}
      </>}
      {conditionKind === 'web' && <>
        <label className="om-form-wide">公开网页 HTTPS 地址<input type="url" value={webURL} maxLength={2048} required onChange={(event) => setWebURL(event.target.value)} /></label>
        <label>匹配文本<input value={webText} maxLength={2048} required onChange={(event) => setWebText(event.target.value)} /></label>
        <label>条件<select value={webPredicate} onChange={(event) => setWebPredicate(event.target.value as typeof webPredicate)}><option value="contains">包含文本</option><option value="not_contains">不包含文本</option></select></label>
        <div className="notice notice-info om-form-wide">支持可访问的公开 HTTPS 网页，最多扫描 12 个页面、每页 1200 个字符。超过范围或读取失败时会显示“暂时无法检查”；检查记录不包含网页正文。</div>
      </>}
      {conditionKind === 'task' && <>
        <label>任务 ID<input value={taskID} minLength={8} maxLength={8} required onChange={(event) => setTaskID(event.target.value)} placeholder="q1234567" /></label>
        <label>任务修订版本<input type="number" min={1} required value={taskRevision} onChange={(event) => setTaskRevision(event.target.value)} /></label>
        <label>观察对象<select value={taskSubject} onChange={(event) => setTaskSubject(event.target.value as typeof taskSubject)}><option value="task">任务状态</option><option value="agent">Agent 状态</option></select></label>
        {taskSubject === 'task' ? <label>目标状态<select value={taskState} onChange={(event) => setTaskState(event.target.value as typeof taskState)}>{monitorTaskStates.map((value) => <option key={value} value={value}>{taskStateLabel(value)}</option>)}</select></label>
          : <><label>Agent 会话标识<input value={agentSessionID} maxLength={128} required onChange={(event) => setAgentSessionID(event.target.value)} /></label><label>Agent 目标状态<select value={agentState} onChange={(event) => setAgentState(event.target.value as typeof agentState)}>{monitorAgentStates.map((value) => <option key={value} value={value}>{agentStateLabel(value)}</option>)}</select></label></>}
      </>}
      <fieldset className="fieldset om-form-wide"><legend>检查频率与有效期</legend>
        <div className="om-choice-row"><label><input type="radio" name="monitor-mode" checked={policyMode === 'once'} onChange={() => setPolicyMode('once')} />检查一次</label><label><input type="radio" name="monitor-mode" checked={policyMode === 'repeat'} onChange={() => setPolicyMode('repeat')} />重复检查</label></div>
        {policyMode === 'repeat' && <label>检查间隔（秒）<input type="number" min={10} max={86400} required value={checkInterval} onChange={(event) => setCheckInterval(Number(event.target.value))} /></label>}
        <label>到期时间<input type="datetime-local" required value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} /><span className="om-field-help">监控最长有效期为 90 天。</span></label>
      </fieldset>
      <label className="om-form-wide">满足条件后<select value={actionKind} onChange={(event) => setActionKind(event.target.value as typeof actionKind)}><option value="notify">通知关联对话</option><option value="resume_wait">继续已有等待</option></select></label>
      {actionKind === 'resume_wait' && <>
        <label>等待任务 ID<input value={actionTaskID} minLength={8} maxLength={8} required onChange={(event) => setActionTaskID(event.target.value)} placeholder="q1234567" /></label>
        <label>等待任务修订版本<input type="number" min={0} required value={actionTaskRevision} onChange={(event) => setActionTaskRevision(event.target.value)} /></label>
        <label>等待序号<input type="number" min={1} required value={actionWaitSequence} onChange={(event) => setActionWaitSequence(event.target.value)} /></label>
        <label>等待事件<select value={actionEventType} onChange={(event) => setActionEventType(event.target.value)}>{webhookActionEventTypes.map((value) => <option key={value} value={value}>{webhookWaitEventLabel(value)}</option>)}</select></label>
        <p className="om-field-help om-form-wide">只会继续填写了相同任务、修订版本和等待序号的现有等待。</p>
      </>}
    </div>
    {conversationsError !== null && <FloatingError inline role="alert">{readFailureMessage('对话列表', conversationsError, conversations.length > 0)}<button type="button" className="button button-secondary" onClick={onRetryConversations}>{conversationsRetryLabel}</button></FloatingError>}
    {conditionKind === 'file' && workspacesError !== null && <FloatingError inline role="alert">{readFailureMessage('可用工作区', workspacesError, workspaces.length > 0)}<button type="button" className="button button-secondary" onClick={onRetryWorkspaces}>{readRetryLabel('可用工作区', workspaces.length > 0)}</button></FloatingError>}
    {conditionKind === 'process' && hostsError !== null && <FloatingError inline role="alert">{readFailureMessage('运行中的云端电脑', hostsError, hosts.length > 0)}<button type="button" className="button button-secondary" onClick={onRetryHosts}>{readRetryLabel('运行中的云端电脑', hosts.length > 0)}</button></FloatingError>}
    {formError && <FloatingError inline role="alert">{formError}</FloatingError>}
    <div className="om-form-actions"><button type="button" className="button button-secondary" disabled={busy} onClick={onCancel}>取消</button><button type="submit" className="button button-primary" disabled={busy || creationBlocked || conversationsLoading || (conditionKind === 'file' && workspacesLoading) || (conditionKind === 'process' && hostsLoading) || conversations.length === 0}
      aria-describedby={creationBlocked ? 'monitor-list-read-error' : undefined}>{busy ? '创建中…' : '创建监控'}</button></div>
    {conversationsHasMore && !conversationsError && <button type="button" className="button button-secondary" disabled={conversationsLoadingMore} onClick={onLoadMoreConversations}>{conversationsLoadingMore ? '正在加载…' : '加载更多对话'}</button>}
    {conversations.length === 0 && !conversationsLoading && !conversationsError && <FloatingNotice className="notice-warning">当前没有可用对话，请先在对话页创建一个对话。</FloatingNotice>}
  </form>;
}

const monitorTaskStates: components['schemas']['TaskStatus'][] = ['queued', 'running', 'waiting_user', 'pausing', 'paused', 'cancelling', 'completed', 'failed', 'cancelled'];
const monitorAgentStates: MonitorAgentState[] = ['queued', 'running', 'waiting_user', 'succeeded', 'failed', 'cancelled'];

function monitorStatusLabel(status: Monitor['status']) {
  return ({ enabled: '监控中', paused: '已暂停', satisfied: '条件已满足', expired: '已到期', stopped: '已停止' })[status];
}

function monitorOutcomeLabel(outcome: components['schemas']['MonitorObservation']['outcome']) {
  return ({ unknown: '状态未知', unsatisfied: '条件尚未满足', satisfied: '已确认条件满足', uncheckable: '暂时无法检查' })[outcome];
}

function monitorReasonLabel(reason: string) {
  const labels: Record<string, string> = {
    web_probe_unavailable: '公网网页读取器未配置或暂不可用；系统没有读取网页。',
    process_probe_unavailable: '进程检查能力尚未接入；系统没有检查进程。',
    host_file_root_unavailable: '当前没有可用的电脑文件读取能力。',
    target_unavailable: '目标当前不可用或已失去授权。',
    authorization_unavailable: '读取目标所需的授权暂不可用。',
    root_unavailable: '工作区暂时无法访问。',
    file_unavailable: '文件暂时无法访问。',
    file_absent: '目标文件目前不存在。',
    file_too_large: '目标文件超过检查大小限制。',
    file_changed_during_read: '文件在检查期间发生变化，请稍后重试。',
    baseline_missing: '未能建立文件基线。',
    baseline_unconfirmed: '文件基线尚未确认。',
    baseline_mismatch: '文件基线已变化，尚不能确认目标条件。',
    resource_probe_unavailable: '当前目标检查能力暂不可用。',
    expired: '监控已到期。',
    condition_unsupported: '当前条件暂不支持检查。',
    predicate_unsupported: '当前检查方式暂不支持。',
  };
  return labels[reason] ?? '系统暂时无法核实目标，请检查目标状态和授权。';
}

function monitorStateLabel(stateCode: string) {
  return ({ present: '文件存在', absent: '文件不存在', changed: '文件已变化', baseline_present: '基线文件仍存在' })[stateCode] ?? '已记录有限状态';
}

function monitorConditionSummary(condition: MonitorCondition) {
  if (condition.kind === 'file') return `工作区文件 · ${condition.file.path} · ${filePredicateLabel(condition.file.predicate)}`;
  if (condition.kind === 'process') return `进程状态 · ${condition.process.predicate === 'runs' ? '运行中' : '已退出'}`;
  if (condition.kind === 'web') return `网页文本 · ${condition.web.predicate === 'contains' ? '包含指定文本' : '不包含指定文本'}`;
  return condition.task.subject === 'task' ? `任务状态 · ${taskStateLabel(condition.task.expected_task_state ?? 'completed')}` : `Agent 状态 · ${agentStateLabel(condition.task.expected_agent_state ?? 'running')}`;
}

function monitorPolicyLabel(policy: Monitor['policy']) {
  return policy.mode === 'once' ? '单次检查' : `每 ${policy.check_interval_seconds ?? 0} 秒重复检查`;
}

function monitorActionLabel(action: MonitorAction) {
  if (action.kind === 'notify') return '通知关联对话';
  if (action.kind === 'resume_wait') return '继续已有等待';
  return '当前版本不支持此动作';
}

function filePredicateLabel(predicate: components['schemas']['MonitorFileCondition']['predicate']) {
  return ({ appears: '文件出现', disappears: '文件消失', changes: '内容变化' })[predicate];
}

function taskStateLabel(value: components['schemas']['TaskStatus']) {
  return ({ queued: '排队中', running: '运行中', waiting_user: '等待你输入', pausing: '正在暂停', paused: '已暂停', cancelling: '正在停止', completed: '已完成', failed: '失败', cancelled: '已取消' })[value];
}

function agentStateLabel(value: MonitorAgentState) {
  return ({ queued: '排队中', running: '运行中', waiting_user: '等待输入', succeeded: '已完成', failed: '失败', cancelled: '已取消' })[value];
}

function defaultMonitorExpiry() {
  const date = new Date(Date.now() + 24 * 60 * 60 * 1000);
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}T${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`;
}

function GoalEditorForm({ initial, createDraft, busy, locked = false, onCancel, onSubmit }: { initial?: GoalBody; createDraft?: GoalBody; busy: boolean; locked?: boolean; onCancel: () => void; onSubmit: (body: GoalBody) => void }) {
  const [title, setTitle] = useState(initial?.title ?? createDraft?.title ?? '');
  const [description, setDescription] = useState(initial?.description ?? createDraft?.description ?? '');
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (locked || busy) return;
    const body: GoalBody = initial
      ? { ...initial, title: title.trim(), description: description.trim() }
      : { title: title.trim(), description: description.trim(), status: 'active', steps: [], related_material_ids: [] };
    onSubmit(body);
  };
  return <form className="form-card form-stack schedule-editor" onSubmit={submit}>
    <h3>{initial ? '编辑云端目标' : '新建云端目标'}</h3>
    <label htmlFor="goal-title">目标名称</label><input id="goal-title" value={title} maxLength={200} required disabled={locked} onChange={(event) => setTitle(event.target.value)} />
    <label htmlFor="goal-description">说明</label><textarea id="goal-description" value={description} maxLength={8000} rows={3} disabled={locked} onChange={(event) => setDescription(event.target.value)} />
    <div className="form-actions"><button type="button" className="button button-secondary" disabled={busy || locked} onClick={onCancel}>取消</button><button type="submit" className="button button-primary" disabled={busy || locked}>{busy ? '保存中…' : '保存目标'}</button></div>
  </form>;
}

function ScheduleEditor({ initial, createDraft, hosts, defaultHost, models, personalRules, personalRulesLoading, personalRulesError, personalRulesHaveData,
  personalRulesHasMore, personalRulesLoadingMore, personalRulesNextPageError, onRetryPersonalRules, onLoadMorePersonalRules, busy, stale, onCancel, onSubmit }: {
  initial: Schedule | null;
  createDraft: ScheduleCreateRequest | null;
  hosts: Host[];
  defaultHost: Host | null;
  models: AvailableModel[];
  personalRules: ScheduleRuleOption[];
  personalRulesLoading: boolean;
  personalRulesError: unknown | null;
  personalRulesHaveData: boolean;
  personalRulesHasMore: boolean;
  personalRulesLoadingMore: boolean;
  personalRulesNextPageError: boolean;
  onRetryPersonalRules: () => void;
  onLoadMorePersonalRules: () => void;
  busy: boolean;
  stale: boolean;
  onCancel: () => void;
  onSubmit: (fields: ScheduleFields) => void;
}) {
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const initialTiming = initial?.timing ?? createDraft?.timing;
  const [hostID, setHostID] = useState(initial?.host_id ?? createDraft?.host_id ?? '');
  const [modelID, setModelID] = useState(initial?.model_id ?? createDraft?.model_id ?? models[0]?.id ?? '');
  const [objective, setObjective] = useState(initial?.objective ?? createDraft?.objective ?? '');
  const [kind, setKind] = useState<components['schemas']['ScheduleTiming']['kind']>(initialTiming?.kind ?? 'daily');
  const [runAt, setRunAt] = useState(initialTiming?.kind === 'once' ? toDateTimeLocal(initialTiming.run_at, initialTiming.time_zone) : defaultDateTimeLocal());
  const [startsOn, setStartsOn] = useState(initialTiming?.kind === 'daily' || initialTiming?.kind === 'weekly' ? initialTiming.starts_on : localDate());
  const [localTime, setLocalTime] = useState(initialTiming?.kind === 'daily' || initialTiming?.kind === 'weekly' ? initialTiming.local_time : '09:00');
  const [timeZone, setTimeZone] = useState(initialTiming?.time_zone ?? timezone);
  const [weekdays, setWeekdays] = useState<number[]>(initialTiming?.kind === 'weekly' ? initialTiming.weekdays : [1, 2, 3, 4, 5]);
  const [intervalHours, setIntervalHours] = useState(initialTiming?.kind === 'every_n_hours' ? initialTiming.interval_hours : 24);
  const [activeSeconds, setActiveSeconds] = useState(initial?.budget.active_seconds ?? createDraft?.budget.active_seconds ?? 900);
  const [toolCalls, setToolCalls] = useState(initial?.budget.tool_calls ?? createDraft?.budget.tool_calls ?? 20);
  const [modelTokens, setModelTokens] = useState(initial?.budget.model_tokens ?? createDraft?.budget.model_tokens ?? 10000);
  const [misfirePolicy, setMisfirePolicy] = useState<components['schemas']['ScheduleMisfirePolicy']>(initial?.misfire_policy ?? createDraft?.misfire_policy ?? 'skip');
  const [notificationEvents, setNotificationEvents] = useState<components['schemas']['ScheduleNotificationEvent'][]>(initial?.notification_events ?? createDraft?.notification_events ?? ['completed', 'failed', 'waiting_user']);
  const [personalRuleID, setPersonalRuleID] = useState(initial?.personal_rule?.candidate_id ?? createDraft?.personal_rule?.candidate_id ?? '');
  const [formError, setFormError] = useState('');

  const toggleWeekday = (day: number) => setWeekdays((current) => current.includes(day) ? current.filter((value) => value !== day) : [...current, day].sort((a, b) => a - b));
  const toggleNotification = (event: components['schemas']['ScheduleNotificationEvent']) => setNotificationEvents((current) => current.includes(event) ? current.filter((value) => value !== event) : [...current, event]);
  const selectedHostExists = hostID === '' ? !initial?.observation : hosts.some((host) => host.id === hostID) || initial?.host_id === hostID;
  const selectedModelExists = models.some((model) => model.id === modelID) || (initial?.model_id === modelID);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || stale) return;
    try {
      const timing: components['schemas']['ScheduleTiming'] = kind === 'once'
        ? { kind, run_at: zonedDateTimeToISO(runAt, timeZone), time_zone: timeZone }
        : kind === 'daily'
          ? { kind, starts_on: startsOn, local_time: localTime, time_zone: timeZone }
          : kind === 'weekly'
            ? { kind, starts_on: startsOn, local_time: localTime, time_zone: timeZone, weekdays }
            : {
              kind, interval_hours: Number(intervalHours), time_zone: timeZone,
              ...(initial?.timing.kind === 'every_n_hours' && initial.timing.anchor_at !== undefined ? { anchor_at: initial.timing.anchor_at } : {}),
            };
      setFormError('');
      const hostField = initial
        ? hostID === (initial.host_id ?? '') ? {} : { host_id: hostID || null }
        : { host_id: defaultHost?.id ?? null };
      const selectedRule = personalRules.find((rule) => rule.candidateID === personalRuleID);
      const initialRuleRevision = initial?.personal_rule?.candidate_id === personalRuleID
        ? initial.personal_rule.candidate_revision
        : undefined;
      const selectedRuleRevision = selectedRule?.revision ?? initialRuleRevision;
      if (personalRuleID && selectedRuleRevision === undefined) {
        setFormError('无法确认所选个人规则版本，请重试加载个人数据。');
        return;
      }
      onSubmit({
        ...hostField,
        model_id: modelID,
        objective: objective.trim(),
        file_delivery_intent: initial?.file_delivery_intent ?? 'none',
        timing,
        budget: { active_seconds: Number(activeSeconds), tool_calls: Number(toolCalls), model_tokens: Number(modelTokens) },
        misfire_policy: misfirePolicy,
        notification_events: notificationEvents,
        personal_rule: personalRuleID ? { candidate_id: personalRuleID, candidate_revision: selectedRuleRevision! } : null,
      });
    } catch (error) {
      setFormError(errorMessage(error));
    }
  };

  return <form className="form-card form-stack schedule-editor" onSubmit={submit}>
    <h3>{initial ? `编辑计划定义 · 版本 ${initial.version}` : '新建云端计划'}</h3>
    <div className="schedule-form-grid">
      {initial ? <label>主机<select value={hostID} onChange={(event) => setHostID(event.target.value)}>{!initial.observation && <option value="">仅文本计划（无主机）</option>}{initial.host_id && !hosts.some((host) => host.id === initial.host_id) && <option value={initial.host_id}>{initial.host_id}</option>}{hosts.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.state}</option>)}</select></label>
        : <p className="muted schedule-form-wide" role="note">{defaultHost
          ? `创建时固定使用默认云端电脑“${defaultHost.name || defaultHost.id}”；之后修改默认电脑不会迁移此计划。`
          : '未设置默认云端电脑，此计划仅使用模型，不会操作电脑。'}</p>}
      <label>模型<select value={modelID} required onChange={(event) => setModelID(event.target.value)}>{initial && !models.some((model) => model.id === initial.model_id) && <option value={initial.model_id}>{initial.model_id}</option>}{models.map((model) => <option key={model.id} value={model.id}>{model.name} · {model.model_name}</option>)}</select></label>
      <label className="schedule-form-wide">计划内容<textarea value={objective} maxLength={32768} rows={3} required onChange={(event) => setObjective(event.target.value)} placeholder="描述计划运行时需要完成的工作" /></label>
      <label className="schedule-form-wide">运行时继承个人规则<select value={personalRuleID} onChange={(event) => setPersonalRuleID(event.target.value)}>
        <option value="">不绑定个人规则</option>
        {initial?.personal_rule && !personalRules.some((rule) => rule.candidateID === initial.personal_rule?.candidate_id) && <option value={initial.personal_rule.candidate_id}>当前绑定：{initial.personal_rule.candidate_id} v{initial.personal_rule.candidate_revision}（当前有效列表中不可用）</option>}
        {personalRules.map((rule) => <option key={rule.candidateID} value={rule.candidateID}>{rule.label}</option>)}
      </select><span className="muted">只使用此处选定的规则及其精确来源版本。规则、来源记忆或记忆授权变更后，计划会停用并请求停止在途运行。</span></label>
      {personalRulesLoading && <p className="muted" role="status">正在读取可用个人规则…</p>}
      {personalRulesError !== null && <FloatingError inline role="alert">{readFailureMessage('个人规则', personalRulesError, personalRulesHaveData)}{initial?.personal_rule && '已有绑定会在保存时由服务端重新核验。'}<button type="button" className="button button-secondary" onClick={onRetryPersonalRules}>{readRetryLabel('个人规则', personalRulesHaveData, personalRulesNextPageError)}</button></FloatingError>}
      {personalRulesHasMore && !personalRulesNextPageError && <button type="button" className="button button-secondary" disabled={personalRulesLoadingMore} onClick={onLoadMorePersonalRules}>{personalRulesLoadingMore ? '正在加载…' : '加载更多个人规则'}</button>}
    </div>
    <fieldset className="fieldset">
      <legend>运行频率</legend>
      <div className="schedule-kind-options">
        {(['once', 'daily', 'weekly', 'every_n_hours'] as const).map((value) => <label className="radio-row" key={value}><input type="radio" name="schedule-kind" checked={kind === value} onChange={() => setKind(value)} />{({ once: '一次', daily: '每天', weekly: '每周', every_n_hours: '每 N 小时' })[value]}</label>)}
      </div>
      {kind === 'once' ? <label>运行时间<input type="datetime-local" required value={runAt} onChange={(event) => setRunAt(event.target.value)} /></label> : kind === 'every_n_hours' ? <>
        <label>间隔小时<input type="number" min={1} max={168} required value={intervalHours} onChange={(event) => setIntervalHours(Number(event.target.value))} /></label>
        {initial?.timing.kind === 'every_n_hours' && initial.timing.anchor_at && <p className="muted schedule-form-wide">调度锚点：{initial.timing.anchor_at}（编辑时保留该相位）</p>}
      </> : <div className="schedule-form-grid">
        <label>开始日期<input type="date" required value={startsOn} onChange={(event) => setStartsOn(event.target.value)} /></label>
        <label>本地时间<input type="time" required value={localTime} onChange={(event) => setLocalTime(event.target.value)} /></label>
      </div>}
      <label>IANA 时区<input value={timeZone} maxLength={64} required onChange={(event) => setTimeZone(event.target.value)} /></label>
      {kind === 'weekly' && <div className="schedule-weekdays" aria-label="每周运行日">{[['一', 1], ['二', 2], ['三', 3], ['四', 4], ['五', 5], ['六', 6], ['日', 7]].map(([label, day]) => <label className="checkbox-row" key={day}><input type="checkbox" checked={weekdays.includes(Number(day))} onChange={() => toggleWeekday(Number(day))} />周{label}</label>)}</div>}
    </fieldset>
    <fieldset className="fieldset">
      <legend>运行预算</legend>
      <div className="schedule-form-grid schedule-budget-grid">
        <label>活动秒数<input type="number" min={1} max={1800} required value={activeSeconds} onChange={(event) => setActiveSeconds(Number(event.target.value))} /></label>
        <label>工具调用次数<input type="number" min={1} max={100} required value={toolCalls} onChange={(event) => setToolCalls(Number(event.target.value))} /></label>
        <label>模型 tokens<input type="number" min={1} max={50000} required value={modelTokens} onChange={(event) => setModelTokens(Number(event.target.value))} /></label>
      </div>
    </fieldset>
    <label>错过运行时间时<select value={misfirePolicy} onChange={(event) => setMisfirePolicy(event.target.value as typeof misfirePolicy)}><option value="skip">跳过</option><option value="run_once">补运行一次</option></select></label>
    <fieldset className="fieldset"><legend>通知事件</legend>{(['completed', 'failed', 'waiting_user'] as const).map((value) => <label className="checkbox-row" key={value}><input type="checkbox" checked={notificationEvents.includes(value)} onChange={() => toggleNotification(value)} />{({ completed: '运行完成', failed: '运行失败', waiting_user: '等待用户输入' })[value]}</label>)}</fieldset>
    {!initial && <p className="notice notice-warning">提交后会创建并启用这个云端计划。请检查主机、模型和触发时间。</p>}
    {formError && <FloatingError inline>{formError}</FloatingError>}
    {stale && <FloatingError inline role="alert">计划已有更新，草稿未保存。可先复制要保留的内容，再刷新计划、重新编辑。</FloatingError>}
    <div className="form-actions"><button type="button" className="button button-secondary" disabled={busy} onClick={onCancel}>{stale ? '放弃草稿并刷新计划' : '取消'}</button><button type="submit" className="button button-primary" disabled={busy || stale || !selectedHostExists || !selectedModelExists || (kind === 'weekly' && weekdays.length === 0)}>{busy ? '保存中…' : initial ? '保存新版本' : '创建并启用'}</button></div>
  </form>;
}

function goalStepStatus(status: GoalStep['status']) {
  return ({ pending: '待处理', in_progress: '进行中', done: '已完成', blocked: '受阻', skipped: '已跳过' })[status];
}

function timingLabel(timing: components['schemas']['ScheduleTiming']) {
  if (timing.kind === 'once') return `一次 · ${formatDate(timing.run_at)} (${timing.time_zone})`;
  if (timing.kind === 'every_n_hours') return `每 ${timing.interval_hours} 小时 (${timing.time_zone})${timing.anchor_at ? ` · 锚点 ${timing.anchor_at}` : ''}`;
  if (timing.kind === 'daily') return `每天 ${timing.local_time} (${timing.time_zone})`;
  return `每周 ${timing.weekdays.map((day) => `周${({ 1: '一', 2: '二', 3: '三', 4: '四', 5: '五', 6: '六', 7: '日' } as Record<number, string>)[day]}`).join('、')} ${timing.local_time} (${timing.time_zone})`;
}

function formatDate(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

function localDate() {
  const date = new Date();
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`;
}

function defaultDateTimeLocal() {
  const date = new Date(Date.now() + 60 * 60 * 1000);
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}T${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`;
}

function toDateTimeLocal(value: string, timeZone: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return defaultDateTimeLocal();
  const parts = zonedParts(date, timeZone);
  return `${parts.year}-${parts.month}-${parts.day}T${parts.hour}:${parts.minute}`;
}

function zonedDateTimeToISO(value: string, timeZone: string) {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/.exec(value);
  if (!match) throw new Error('请选择有效的运行时间。');
  const target = match.slice(1).map(Number);
  const [year, month, day, hour, minute] = target as [number, number, number, number, number];
  const targetUTC = Date.UTC(year, month - 1, day, hour, minute);
  let timestamp = targetUTC;
  for (let attempt = 0; attempt < 4; attempt++) {
    const parts = zonedParts(new Date(timestamp), timeZone);
    const representedUTC = Date.UTC(Number(parts.year), Number(parts.month) - 1, Number(parts.day), Number(parts.hour), Number(parts.minute));
    timestamp += targetUTC - representedUTC;
  }
  const resolved = zonedParts(new Date(timestamp), timeZone);
  const expected = [year, month, day, hour, minute].map((part) => String(part).padStart(2, '0'));
  const actual = [resolved.year, resolved.month, resolved.day, resolved.hour, resolved.minute];
  if (actual.some((part, index) => part !== expected[index])) {
    throw new Error('该本地时间在所选时区不存在，可能是夏令时切换导致。请选择其他时间。');
  }
  return new Date(timestamp).toISOString();
}

function zonedParts(date: Date, timeZone: string) {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).formatToParts(date);
  return Object.fromEntries(parts.filter((part) => part.type !== 'literal').map((part) => [part.type, part.value])) as Record<'year' | 'month' | 'day' | 'hour' | 'minute', string>;
}
