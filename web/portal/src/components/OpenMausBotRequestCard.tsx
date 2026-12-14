import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError } from '../api/client';
import { messageQueryKey } from '../app/bot-workbench';
import { getOpenMausBotConversationRequest, respondOpenMausBotConversationRequest } from '../app/openmausbot-api';
import { openMausBotOutboxScope } from '../app/openmausbot-message-outbox';
import { openMausBotRequestActionLedger, type OpenMausBotRequestAction } from '../app/openmausbot-request-action-ledger';

export function settledLabel(answer: string) {
  switch (answer.toLowerCase()) {
    case 'allow': case 'allowed': return '已允许';
    case 'deny': case 'denied': return '已拒绝';
    case 'answer': case 'answered': return '已答复';
    default: return '状态已变化';
  }
}

function requestQueryKey(userID: string, botID: string, conversationID: string, requestID: string) {
  return ['openmausbot-request', userID, botID, conversationID, requestID] as const;
}

export function OpenMausBotRequestCard(props: {
  userID: string; botID: string; conversationID: string; requestID: string; previewTitle?: string;
  expected?: { message_id: string; kind: string };
}) {
  const { userID, botID, conversationID, requestID } = props;
  const client = useQueryClient();
  const [answer, setAnswer] = useState('');
  const submitting = useRef(false);
  const active = useRef(false);
  useLayoutEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);
  const actionIdentity = useMemo(() => ({ scope: openMausBotOutboxScope(userID), botID, conversationID, requestID }),
    [botID, conversationID, requestID, userID]);
  const actionIdentityKey = JSON.stringify([actionIdentity.scope, botID, conversationID, requestID]);
  const [actionView, setActionView] = useState<{
    key: string; ready: boolean; record: OpenMausBotRequestAction | null; storageError: string; message: string;
  }>({ key: '', ready: false, record: null, storageError: '', message: '' });
  const [retryingActionLedger, setRetryingActionLedger] = useState(false);
  const currentActionView = actionView.key === actionIdentityKey ? actionView : {
    key: actionIdentityKey, ready: false, record: null, storageError: '', message: '',
  };
  const { ready: actionReady, record: actionRecord, storageError: actionStorageError, message: actionMessage } = currentActionView;
  const updateActionView = useCallback((update: Partial<Omit<typeof currentActionView, 'key'>>) => {
    setActionView((current) => ({
      key: actionIdentityKey,
      ready: current.key === actionIdentityKey ? current.ready : false,
      record: current.key === actionIdentityKey ? current.record : null,
      storageError: current.key === actionIdentityKey ? current.storageError : '',
      message: current.key === actionIdentityKey ? current.message : '',
      ...update,
    }));
  }, [actionIdentityKey]);
  const queryKey = requestQueryKey(userID, botID, conversationID, requestID);
  useEffect(() => {
    let active = true;
    void openMausBotRequestActionLedger.read(actionIdentity).then((stored) => {
      if (!active) return;
      const safeStored = stored?.state === 'dispatching' ? { ...stored, state: 'unknown' as const } : stored;
      setActionView({ key: actionIdentityKey, ready: true, record: safeStored, storageError: '', message: '' });
    }).catch(() => {
      if (!active) return;
      setActionView({ key: actionIdentityKey, ready: true, record: null,
        storageError: '无法读取本地操作记录，处理按钮已停用。可重新读取记录后再处理。', message: '' });
    });
    return () => { active = false; };
  }, [actionIdentity, actionIdentityKey]);
  const request = useQuery({
    queryKey,
    queryFn: () => getOpenMausBotConversationRequest({ botID, conversationID, requestID }),
    enabled: Boolean(userID && botID && conversationID && requestID),
    retry: false,
    refetchOnWindowFocus: false,
  });
  const refreshConversation = async () => {
    const result = await request.refetch();
    if (result.isSuccess && result.data.state === 'settled' && result.data.bot_id === botID &&
        result.data.conversation_id === conversationID && result.data.request_id === requestID &&
        result.data.message_id === request.data?.message_id) {
      // The inbox refresh can unmount the card before its effect runs.
      await openMausBotRequestActionLedger.resolve({ ...actionIdentity, messageID: result.data.message_id }).catch(() => undefined);
    }
    await Promise.all([
      client.invalidateQueries({ queryKey: ['openmausbot-recent-actions', userID] }),
      client.invalidateQueries({ queryKey: ['openmausbot-task-feed', userID] }),
      client.invalidateQueries({ queryKey: ['openmausbot-pending', userID] }),
      client.invalidateQueries({ queryKey: messageQueryKey(userID, botID, conversationID) }),
    ]);
  };
  const persistActionState = async (state: 'submitted' | 'unknown') => {
    try {
      const saved = await openMausBotRequestActionLedger.setState(actionIdentity, state);
      if (saved) updateActionView({ record: saved });
      else updateActionView({ record: {
        ...actionIdentity,
        key: actionIdentityKey,
        state: 'unknown', createdAt: 0, updatedAt: 0,
      } });
    } catch {
      // The original dispatching marker is deliberately retained after a write failure.
      updateActionView({ record: actionRecord ?? {
        ...actionIdentity,
        key: actionIdentityKey,
        state: 'unknown', createdAt: 0, updatedAt: 0,
      }, storageError: '本地操作状态暂未更新。为避免重复提交，处理按钮保持锁定；请重新读取状态。' });
    }
  };
  const expectedMessageID = props.expected?.message_id;
  useEffect(() => {
    if (!actionReady || !actionRecord || request.data?.bot_id !== botID || request.data.conversation_id !== conversationID ||
      request.data.request_id !== requestID || request.data.state !== 'settled' || !request.isSuccess || request.isFetching ||
      (expectedMessageID !== undefined && request.data.message_id !== expectedMessageID)) return;
    let active = true;
    void openMausBotRequestActionLedger.resolve({ ...actionIdentity, messageID: request.data.message_id }).then(() => {
      if (!active) return;
      updateActionView({ record: null, storageError: '', message: '已从服务端核对请求结束状态。' });
    }).catch(() => {
      if (!active) return;
      updateActionView({ storageError: '服务端已显示请求结束，但本地操作记录未能清除。重新读取后可再次核对。' });
    });
    return () => { active = false; };
  }, [actionIdentity, actionReady, actionRecord, botID, conversationID, expectedMessageID, request.data, request.isFetching, request.isSuccess, requestID, updateActionView]);
  const response = useMutation({
    mutationFn: respondOpenMausBotConversationRequest,
    retry: false,
    networkMode: 'always',
    onSuccess: async (receipt) => {
      await persistActionState(receipt.state === 'unknown' ? 'unknown' : 'submitted');
      if (receipt.state === 'unknown') {
        updateActionView({ message: '操作结果待核对；请先刷新会话状态，再决定是否继续。' });
      } else if (receipt.state === 'already_settled') {
        updateActionView({ message: '此请求已处理，正在同步会话状态。' });
      } else {
        updateActionView({ message: '操作已提交，等待 Bot 返回结果。' });
      }
      await refreshConversation();
    },
    onError: async (error) => {
      await persistActionState('unknown');
      updateActionView({ message: error instanceof ApiError && error.status === 409
        ? '请求状态已变化，正在重新核对。'
        : '操作结果暂不确定，正在重新读取会话。' });
      await refreshConversation();
    },
  });
  const value = request.isSuccess ? request.data : undefined;
  const expected = props.expected;
  // Inbox titles are thread names and summaries are localized and truncated.
  // Only the exact detail card is actionable. Its revision is rechecked on POST.
  const matchesScope = value?.bot_id === botID && value.conversation_id === conversationID && value.request_id === requestID &&
    (!expected || (expected.message_id === value.message_id && (value.state === 'read_only' || expected.kind === value.kind)));
  const canRespond = Boolean(!request.isFetching && matchesScope && value?.state === 'pending' &&
    actionReady && !actionStorageError && !actionRecord &&
    ((value.kind === 'permission' && value.options.length === 2 && value.options.includes('Allow') && value.options.includes('Deny')) || value.kind === 'question'));
  const submit = async (behavior: 'allow' | 'deny' | 'answer', message?: string) => {
    if (!canRespond || !value || response.isPending || submitting.current) return;
    submitting.current = true;
    updateActionView({ message: '正在核对最新请求…' });
    try {
      const fresh = await request.refetch();
      if (!active.current) return;
      const current = fresh.data;
      if (!fresh.isSuccess || !current || current.state !== 'pending' || current.revision !== value.revision ||
          current.bot_id !== botID || current.conversation_id !== conversationID ||
          current.request_id !== requestID || current.message_id !== value.message_id) {
        setAnswer('');
        updateActionView({ message: '请求已变化或暂时无法核对。本次操作未提交，请重新查看。' });
        await client.invalidateQueries({ queryKey: ['openmausbot-pending', userID] });
        return;
      }
      const claim = await openMausBotRequestActionLedger.begin({ ...actionIdentity, messageID: value.message_id });
      if (!claim.claimed) {
        const safeAction = claim.action.state === 'dispatching' ? { ...claim.action, state: 'unknown' as const } : claim.action;
        updateActionView({ record: safeAction, message: '此请求已有操作记录，正在核对状态；不会重复提交。' });
        await refreshConversation();
        return;
      }
      if (!active.current) {
        // Only this claimant can reach here, and no POST has been dispatched.
        await openMausBotRequestActionLedger.discardUnsent(claim.action);
        return;
      }
      updateActionView({ record: claim.action, message: '操作已发出，正在核对状态…' });
      response.mutate({ botID, conversationID, requestID, revision: value.revision, behavior, ...(message ? { message } : {}) });
    } catch {
      updateActionView({ storageError: '无法安全保存本地操作记录，尚未提交请求。请重新读取本地记录后再处理。', message: '' });
    } finally {
      submitting.current = false;
    }
  };
  const retryReadActionLedger = useCallback(async () => {
    if (retryingActionLedger) return;
    setRetryingActionLedger(true);
    updateActionView({ storageError: '正在重新读取本地操作记录…', message: '' });
    try {
      const stored = await openMausBotRequestActionLedger.read(actionIdentity);
      const safeStored = stored?.state === 'dispatching' ? { ...stored, state: 'unknown' as const } : stored;
      updateActionView({ ready: true, record: safeStored, storageError: '',
        message: safeStored ? '发现未完成的操作记录，请先核对服务端状态。' : '未发现已提交的操作记录，可以继续处理。' });
    } catch {
      updateActionView({ ready: true, storageError: '仍无法读取本地操作记录，处理按钮继续锁定。请检查浏览器本地存储后重试。', message: '' });
    } finally {
      setRetryingActionLedger(false);
    }
  }, [actionIdentity, retryingActionLedger, updateActionView]);

  return <section className="omb-request-card" aria-label="Bot 请求">
    <h3>{matchesScope && value.title ? value.title : props.previewTitle || 'Bot 请求'}</h3>
    {request.isPending && <p className="muted" role="status">正在核对请求状态…</p>}
    {actionStorageError && <div role="alert"><p>{actionStorageError}</p><button type="button" className="button button-secondary button-small"
      disabled={retryingActionLedger} onClick={() => void retryReadActionLedger()}>{retryingActionLedger ? '正在读取…' : '重试读取本地记录'}</button></div>}
    {request.isError && <div role="alert"><p>无法核对此请求，暂不提供处理按钮。</p>
      {!(request.error instanceof ApiError && [401, 403, 404].includes(request.error.status)) &&
        <button type="button" className="button button-secondary button-small" onClick={() => void request.refetch()}>重新读取请求</button>}</div>}
    {request.isSuccess && !matchesScope && <p role="alert">请求信息与当前会话不匹配，已停用操作。</p>}
    {request.isSuccess && matchesScope && <>
      {value.summary && <p>{value.summary}</p>}
      {value.tool && <p className="muted">操作：{value.tool}</p>}
      {value.state === 'read_only' && <p className="muted" role="status">此类请求暂不支持通过 Morde 处理。请在原会话中核对请求。</p>}
      {value.state === 'settled' && <p className="muted" role="status">此请求已结束：{settledLabel(value.answered)}{value.answered_text ? ` · ${value.answered_text}` : ''}</p>}
      {canRespond && value.kind === 'permission' && <div className="omb-request-actions">
        <button type="button" className="button button-primary button-small" disabled={response.isPending || !actionReady}
          onClick={() => void submit('allow')}>{response.isPending ? '正在提交…' : '允许'}</button>
        <button type="button" className="button button-secondary button-small" disabled={response.isPending || !actionReady}
          onClick={() => void submit('deny')}>拒绝</button>
      </div>}
      {canRespond && value.kind === 'question' && <form className="omb-request-answer" onSubmit={(event) => { event.preventDefault(); void submit('answer', answer.trim()); }}>
        {value.options.length > 0 && <div className="omb-request-actions">{[...new Set(value.options)].map((option) =>
          <button key={option} className="button button-secondary button-small" type="button" aria-pressed={answer === option}
            disabled={response.isPending} onClick={() => setAnswer(option)}>{option}</button>)}</div>}
        <label><span>回复 Bot</span><textarea maxLength={8000} rows={2} value={answer} onChange={(event) => setAnswer(event.currentTarget.value)} /></label>
        <button type="submit" className="button button-primary button-small" disabled={response.isPending || !actionReady || !answer.trim()}>{response.isPending ? '正在提交…' : '提交答复'}</button>
      </form>}
      {actionRecord && value.state === 'pending' && !actionMessage && <p className="muted" role="status">此请求已有提交记录，暂不重复提交；等待上游更新后再核对。</p>}
      {actionRecord && <button type="button" className="button button-secondary button-small" onClick={() => {
        updateActionView({ message: '正在重新核对请求和会话…' });
        void request.refetch().then(async (result) => {
          await client.invalidateQueries({ queryKey: messageQueryKey(userID, botID, conversationID) });
          if (result.isSuccess && result.data?.bot_id === botID && result.data.conversation_id === conversationID && result.data.request_id === requestID &&
              (expectedMessageID === undefined || result.data.message_id === expectedMessageID)) {
            if (result.data.state !== 'settled') {
              updateActionView({ message: result.data.state === 'pending'
                ? '重新读取后请求仍待处理。操作继续锁定，避免重复提交。'
                : '无法确认操作结果。已保留提交记录，请稍后重新核对。' });
            }
          } else {
            updateActionView({ message: '仍无法确认请求状态，请稍后重新读取。' });
          }
        });
      }}>重新核对状态</button>}
      {actionMessage && <p role="status">{actionMessage}</p>}
    </>}
  </section>;
}
