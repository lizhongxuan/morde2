import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Link } from 'react-router';
import { ApiError } from '../api/client';
import { errorMessage } from '../api/errors';
import { openMausBotTaskFeedQueryKey } from '../app/openmausbot-api';
import {
  createOpenMausBotRoutine, listOpenMausBotRoutines, listOpenMausBots, runOpenMausBotRoutine, setOpenMausBotRoutineEnabled,
} from '../app/openmausbot-api';
import type { OpenMausBotRoutineRunSummary } from '../app/openmausbot-api';
import {
  openMausBotRoutineLedger, type OpenMausBotRoutineOperation, type OpenMausBotRoutineOperationInput,
  type OpenMausBotRoutineScheduleInput,
} from '../app/openmausbot-routine-ledger';
import { Modal } from './Modal';
import './OpenMausBotRoutines.css';

function routineTime(value?: string) {
  if (!value) return '';
  const time = Date.parse(value);
  return Number.isFinite(time) ? new Date(time).toLocaleString() : '';
}

function routineRunStatus(status: OpenMausBotRoutineRunSummary['status']) {
  return ({ queued: '排队中', running: '运行中', waiting: '等待中', completed: '已结束', failed: '失败', cancelled: '已取消', missed: '错过', unknown: '状态未知' })[status];
}

function scheduleTypeLabel(value: string) {
  return ({ once: '单次', daily: '每天', interval: '间隔', cron: '按规则', limit_reset: '额度恢复触发', unknown: '计划类型未知' } as Record<string, string>)[value] ?? '计划类型未知';
}

function ReadError({ message, retryLabel, fetching, onRetry }: { message: string; retryLabel: string; fetching: boolean; onRetry: () => void }) {
  return <div className="omb-routines-error" role="alert"><span>{message}</span>
    <button type="button" className="button button-secondary button-small" disabled={fetching} onClick={onRetry}>
      {fetching ? '正在重试…' : retryLabel}
    </button>
  </div>;
}

function currentTime() { return Date.now(); }

function isDefinitiveRoutineRejection(error: unknown) {
  return error instanceof ApiError && error.status >= 400 && error.status < 500 &&
    ![408, 409, 429].includes(error.status);
}

function actionErrorText(error: unknown) {
  if (error instanceof ApiError && error.status === 403) return '当前账号没有管理此 Bot 计划的权限。';
  if (error instanceof ApiError && error.status === 404) return 'Bot 或计划已不存在，请刷新后重试。';
  if (error instanceof ApiError && error.status === 409) return '计划版本或操作回执冲突；请先刷新列表，再使用同一请求核对结果。';
  if (error instanceof ApiError && error.status === 400) return '计划内容不符合要求，请检查表单后重试。';
  return '服务暂时没有确认结果。已保留本次请求，重试会复用同一编号，不会重复创建或触发。';
}

export function OpenMausBotRoutines({ userID, enabled = true }: { userID: string; enabled?: boolean }) {
  const queryClient = useQueryClient();
  const [createOpen, setCreateOpen] = useState(false);
  const [scheduleType, setScheduleType] = useState<'once' | 'daily'>('daily');
  const [formError, setFormError] = useState('');
  const [operationError, setOperationError] = useState('');
  const [successMessage, setSuccessMessage] = useState('');
  const [busyRequestID, setBusyRequestID] = useState('');
  const [pendingOperations, setPendingOperations] = useState<OpenMausBotRoutineOperation[]>([]);
  const [ledgerError, setLedgerError] = useState('');
  const [ledgerReadyScope, setLedgerReadyScope] = useState('');
  const busyRef = useRef(false);
  const scope = typeof window === 'undefined' || !userID ? '' : JSON.stringify([window.location.origin, userID]);

  const bots = useQuery({
    queryKey: ['openmausbot-bots', userID],
    queryFn: listOpenMausBots,
    enabled: Boolean(userID) && enabled,
    retry: false,
  });
  const botList = (bots.data?.items ?? []).filter((bot) => bot.state === 'active');
  const routinePages = useQueries({ queries: botList.map((bot) => ({
    queryKey: ['openmausbot-routines', userID, bot.id],
    queryFn: () => listOpenMausBotRoutines(bot.id),
    enabled: Boolean(userID) && enabled,
    retry: false,
  })) });
  const setEnabled = useMutation({
    mutationFn: setOpenMausBotRoutineEnabled,
    onSuccess: (state, input) => {
      const key = ['openmausbot-routines', userID, input.botID] as const;
      queryClient.setQueryData<Awaited<ReturnType<typeof listOpenMausBotRoutines>>>(key, (page) => page && ({
        ...page, as_of: new Date().toISOString(),
        items: page.items.map((item) => item.id === state.id ? {
          ...item, enabled: state.enabled, updated_at: new Date(state.updated_at).toISOString(),
          ...(state.next_run_at === null ? { next_run_at: undefined } : { next_run_at: new Date(state.next_run_at).toISOString() }),
        } : item),
      }));
    },
    onError: (_error, input) => {
      void queryClient.invalidateQueries({ queryKey: ['openmausbot-routines', userID, input.botID] });
    },
  });
  const activeMutation = setEnabled.variables;

  const refreshLedger = useCallback(async () => {
    if (!scope) {
      setPendingOperations([]);
      setLedgerReadyScope('');
      return;
    }
    try {
      const items = await openMausBotRoutineLedger.list(scope);
      setPendingOperations(items);
      setLedgerError('');
      setLedgerReadyScope(scope);
    } catch {
      setLedgerReadyScope('');
      setLedgerError('无法读取本机未确认的计划操作；为避免重复执行，计划写入已暂停。');
    }
  }, [scope]);

  useEffect(() => {
    if (!scope) return;
    let active = true;
    openMausBotRoutineLedger.list(scope).then((items) => {
      if (!active) return;
      setPendingOperations(items);
      setLedgerError('');
      setLedgerReadyScope(scope);
    }).catch(() => {
      if (!active) return;
      setLedgerReadyScope('');
      setLedgerError('无法读取本机未确认的计划操作；为避免重复执行，计划写入已暂停。');
    });
    return () => { active = false; };
  }, [scope]);

  const confirmSuccess = async (operation: OpenMausBotRoutineOperation) => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ['openmausbot-routines', userID, operation.botID] }),
      queryClient.invalidateQueries({ queryKey: openMausBotTaskFeedQueryKey(userID) }),
    ]);
    try {
      await openMausBotRoutineLedger.resolve(operation.scope, operation.requestID);
      setOperationError('');
      setSuccessMessage(operation.kind === 'create'
        ? '计划已创建。'
        : '运行已受理；执行记录会出现在任务页。');
      if (operation.kind === 'create') setCreateOpen(false);
    } catch {
      setOperationError('服务端已确认操作，但本机暂时无法清除防重记录。请刷新列表后使用同一请求核对。');
    }
    await refreshLedger();
  };

  const dispatchOperation = async (operation: OpenMausBotRoutineOperation) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusyRequestID(operation.requestID);
    setOperationError('');
    setSuccessMessage('');
    await openMausBotRoutineLedger.setState(operation.scope, operation.requestID, 'dispatching').catch(() => null);
    try {
      if (operation.kind === 'create') {
        await createOpenMausBotRoutine({ botID: operation.botID, requestID: operation.requestID, name: operation.name,
          prompt: operation.prompt, schedule: operation.schedule });
      } else {
        await runOpenMausBotRoutine({ botID: operation.botID, routineID: operation.routineID,
          requestID: operation.requestID, expectedUpdatedAt: operation.expectedUpdatedAt });
      }
      await confirmSuccess(operation);
    } catch (error) {
      if (isDefinitiveRoutineRejection(error)) {
        await openMausBotRoutineLedger.resolve(operation.scope, operation.requestID).catch(() => {});
        setOperationError(actionErrorText(error));
      } else {
        await openMausBotRoutineLedger.setState(operation.scope, operation.requestID, 'unknown').catch(() => null);
        setOperationError(actionErrorText(error));
      }
      await refreshLedger();
    } finally {
      busyRef.current = false;
      setBusyRequestID('');
    }
  };

  const startOperation = async (input: OpenMausBotRoutineOperationInput) => {
    setOperationError('');
    setSuccessMessage('');
    try {
      const claim = await openMausBotRoutineLedger.begin(input);
      setPendingOperations((current) => current.some((item) => item.key === claim.operation.key)
        ? current : [...current, claim.operation]);
      await dispatchOperation(claim.operation);
    } catch (error) {
      const reason = errorMessage(error);
      setOperationError(reason === '操作未能完成，请检查状态后重试'
        ? '无法保存本机请求状态，计划尚未提交。'
        : `${reason} 计划尚未提交。`);
      await refreshLedger();
    }
  };

  const submitCreate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setFormError('');
    const data = new FormData(event.currentTarget);
    const botID = String(data.get('bot_id') ?? '');
    const name = String(data.get('name') ?? '').trim();
    const prompt = String(data.get('prompt') ?? '').trim();
    if (!botList.some((bot) => bot.id === botID)) return setFormError('请选择当前可用的 Bot。');
    if (!name || name.length > 120) return setFormError('计划名称需为 1–120 个字符。');
    if (!prompt || prompt.length > 20_000) return setFormError('执行内容需为 1–20,000 个字符。');
    let schedule: OpenMausBotRoutineScheduleInput;
    if (scheduleType === 'daily') {
      const time = String(data.get('daily_time') ?? '');
      if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(time)) return setFormError('请选择有效的每日执行时间。');
      schedule = { type: 'daily', time, weekdays: [0, 1, 2, 3, 4, 5, 6] };
    } else {
      const localTime = String(data.get('once_at') ?? '');
      const at = Date.parse(localTime);
      if (!Number.isSafeInteger(at) || at <= currentTime()) return setFormError('单次执行时间必须晚于当前时间。');
      schedule = { type: 'once', at };
    }
    if (typeof crypto === 'undefined' || typeof crypto.randomUUID !== 'function') return setFormError('当前环境无法安全生成请求编号，计划尚未提交。');
    const operation: OpenMausBotRoutineOperationInput = {
      scope, requestID: crypto.randomUUID(), kind: 'create', botID, name, prompt, schedule,
    };
    await startOperation(operation);
  };

  const runRoutine = async (botID: string, routineID: string, expectedUpdatedAt: number) => {
    if (!Number.isFinite(expectedUpdatedAt)) return setOperationError('计划版本不可用，请先刷新列表。');
    if (typeof crypto === 'undefined' || typeof crypto.randomUUID !== 'function') return setOperationError('当前环境无法安全生成请求编号，计划尚未触发。');
    await startOperation({ scope, requestID: crypto.randomUUID(), kind: 'run', botID, routineID, expectedUpdatedAt });
  };

  const scopedPendingOperations = pendingOperations.filter((operation) => operation.scope === scope);
  const canWrite = ledgerReadyScope === scope && Boolean(scope) && !ledgerError && scopedPendingOperations.length === 0 && !busyRequestID && bots.isSuccess;

  return <section className="omb-routines-panel" aria-labelledby="omb-routines-title">
    <div className="omb-routines-heading">
      <div>
        <h3 id="omb-routines-title">OpenMausBot 定时计划</h3>
        <p>由 OpenMausBot 执行。运行记录统一显示在任务列表。</p>
      </div>
      <button type="button" className="button button-secondary button-small" disabled={!canWrite || botList.length === 0}
        onClick={() => { setFormError(''); setSuccessMessage(''); setCreateOpen(true); }}>新建计划</button>
    </div>
    {ledgerError && <ReadError message={ledgerError} retryLabel="重新读取本机状态" fetching={ledgerReadyScope === scope} onRetry={() => void refreshLedger()} />}
    {scopedPendingOperations.length > 0 && <div className="omb-routines-pending" role="alert" aria-label="待核对的计划操作">
      <strong>有一项计划操作尚未确认</strong>
      {scopedPendingOperations.map((operation) => <div className="omb-routines-pending-row" key={operation.key}>
        <span>{operation.kind === 'create' ? `创建「${operation.name}」` : '立即运行计划'} · {bots.data?.items.find((bot) => bot.id === operation.botID)?.name ?? 'Bot'}</span>
        <button type="button" className="button button-secondary button-small" disabled={Boolean(busyRequestID)}
          onClick={() => void dispatchOperation(operation)}>
          {busyRequestID === operation.requestID ? '正在核对…' : '使用同一请求重试'}
        </button>
      </div>)}
      <p>请先核对这项操作；完成前不会创建新请求。</p>
    </div>}
    {operationError && <p className="omb-routines-operation-error" role="alert">{operationError}</p>}
    {successMessage && <p className="omb-routines-operation-success" role="status">{successMessage}{successMessage.includes('任务页') && <> <Link to="/bot-tasks">打开任务列表</Link></>}</p>}
    {bots.isPending && <p role="status">正在读取 Bot…</p>}
    {bots.isError && <ReadError
      message={bots.data ? 'Bot 列表刷新失败，仍显示上次读取的计划。' : '无法读取 Bot 列表，暂时无法加载定时计划。'}
      retryLabel="重试读取 Bot 列表" fetching={bots.isFetching} onRetry={() => void bots.refetch()}
    />}
    {bots.isSuccess && botList.length === 0 && <p role="status">还没有可查看计划的 Bot。</p>}
    {botList.map((bot, index) => {
      const query = routinePages[index];
      const page = query?.data;
      const scopeMatches = page?.bot_id === bot.id;
      return <section className="omb-routines-bot" key={bot.id} aria-label={`${bot.name} 的计划`}>
        <h4>{bot.name}</h4>
        {query?.isPending && <p role="status">正在读取计划…</p>}
        {query?.isError && <ReadError
          message={page ? '计划列表刷新失败，仍显示最近一次读取的计划。' : '无法读取此 Bot 的定时计划。'}
          retryLabel={`重试读取 ${bot.name} 的计划`} fetching={query.isFetching} onRetry={() => void query.refetch()}
        />}
        {page && !scopeMatches && <p role="alert">计划数据与当前 Bot 不匹配，已停用显示。</p>}
        {page && scopeMatches && <>
          {routineTime(page.as_of) && <p className="omb-routines-as-of">读取时间：{routineTime(page.as_of)}</p>}
          {page.items.length === 0 && <p role="status">此 Bot 暂无定时计划。</p>}
          {page.items.length > 0 && <ul className="omb-routines-list">
            {page.items.map((routine) => {
              const expectedUpdatedAt = Date.parse(routine.updated_at);
              const pending = setEnabled.isPending && activeMutation?.botID === bot.id && activeMutation.routineID === routine.id;
              return <li key={routine.id}>
                <div className="omb-routines-item-heading">
                  <strong>{routine.name || '未命名计划'}</strong>
                  <span className={routine.enabled ? 'is-enabled' : 'is-disabled'}>{routine.enabled ? '已启用' : '已停用'}</span>
                </div>
                <p>{scheduleTypeLabel(routine.schedule_type)}{routine.next_run_at ? ` · 下次运行：${routineTime(routine.next_run_at) || '时间未知'}` : ''}</p>
                <div className="omb-routines-item-actions">
                  <button type="button" className="omb-routines-toggle" disabled={setEnabled.isPending || !Number.isFinite(expectedUpdatedAt)}
                    aria-label={`${routine.enabled ? '暂停' : '启用'} ${routine.name}`}
                    onClick={() => setEnabled.mutate({ botID: bot.id, routineID: routine.id, enabled: !routine.enabled, expectedUpdatedAt })}>
                    {pending ? '正在保存…' : routine.enabled ? '暂停' : '启用'}
                  </button>
                  <button type="button" className="omb-routines-run" disabled={!canWrite || !Number.isFinite(expectedUpdatedAt)}
                    onClick={() => void runRoutine(bot.id, routine.id, expectedUpdatedAt)}>立即运行</button>
                </div>
                {routine.last_runs.length > 0 && <ul className="omb-routine-runs" aria-label={`${routine.name} 的最近运行`}>
                  {routine.last_runs.map((run) => <li key={run.id}>
                    <span>{routineRunStatus(run.status)}</span><span>{routineTime(run.scheduled_at) || '运行时间未知'}</span>
                  </li>)}
                </ul>}
              </li>;
            })}
          </ul>}
          {setEnabled.isError && activeMutation?.botID === bot.id && <p role="alert">计划状态没有确认。可能已有其他改动；已刷新当前状态，请核对后再试。</p>}
          {setEnabled.isSuccess && activeMutation?.botID === bot.id && <p role="status">计划状态已保存。</p>}
          {page.truncated && <p className="omb-routines-as-of" role="status">运行记录只显示部分内容。</p>}
        </>}
      </section>;
    })}
    {createOpen && <Modal title="新建定时计划" focusFirstField onClose={() => setCreateOpen(false)}>
      <form className="omb-routines-form" onSubmit={(event) => void submitCreate(event)}>
        <label>执行 Bot
          <select name="bot_id" defaultValue={botList[0]?.id ?? ''} required>
            {botList.map((bot) => <option key={bot.id} value={bot.id}>{bot.name}</option>)}
          </select>
        </label>
        <label>计划名称
          <input name="name" maxLength={120} required placeholder="例如：每日整理" />
        </label>
        <label>执行内容
          <textarea name="prompt" maxLength={20_000} rows={4} required placeholder="描述 Bot 每次需要完成的工作" />
        </label>
        <div className="omb-routines-form-row">
          <label>执行频率
            <select value={scheduleType} onChange={(event) => setScheduleType(event.currentTarget.value as 'once' | 'daily')}>
              <option value="daily">每天</option>
              <option value="once">单次</option>
            </select>
          </label>
          {scheduleType === 'daily'
            ? <label>执行时间
              <input type="time" name="daily_time" defaultValue="09:00" required />
              <small>使用此 OpenMausBot 实例的时区。</small>
            </label>
            : <label>执行时间
              <input type="datetime-local" name="once_at" required />
              <small>按本机时区选择。</small>
            </label>}
        </div>
        {formError && <p className="omb-routines-form-error" role="alert">{formError}</p>}
        <footer className="omb-routines-form-actions">
          <button type="button" className="button button-secondary" onClick={() => setCreateOpen(false)}>取消</button>
          <button type="submit" className="button button-primary" disabled={!canWrite || !scope}>{busyRequestID ? '正在提交…' : '创建计划'}</button>
        </footer>
      </form>
    </Modal>}
  </section>;
}
