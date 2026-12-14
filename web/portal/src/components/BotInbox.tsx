import { useEffect, useState } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ApiError } from '../api/client';
import { getOpenMausBotConversationRequest, listOpenMausBotPendingRequests } from '../app/openmausbot-api';
import { openMausBotOutboxScope } from '../app/openmausbot-message-outbox';
import { openMausBotRequestActionLedger, type RequestReference } from '../app/openmausbot-request-action-ledger';
import { OpenMausBotRequestCard, settledLabel } from './OpenMausBotRequestCard';

function permanent(error: unknown) {
  return error instanceof ApiError && [401, 403, 404, 501].includes(error.status);
}

export function useBotInbox(userID: string, poll: boolean) {
  return useInfiniteQuery({
    queryKey: ['openmausbot-pending', userID],
    initialPageParam: '',
    queryFn: ({ pageParam, signal }) => listOpenMausBotPendingRequests(pageParam, signal),
    enabled: Boolean(userID), retry: false, staleTime: 5000,
    refetchInterval: (query) => poll && !permanent(query.state.error) ? 30000 : false,
    getNextPageParam: (last, _pages, _param, params) =>
      last.has_more && !params.includes(last.next_cursor) ? last.next_cursor : undefined,
  });
}

function RecentDecision({ item }: { item: RequestReference }) {
  const { scope, botID, conversationID, requestID, messageID } = item;
  const result = useQuery({
    queryKey: ['openmausbot-recent-detail', scope, botID, conversationID, requestID, messageID],
    queryFn: () => getOpenMausBotConversationRequest({ botID, conversationID, requestID }),
    retry: false, gcTime: 0,
  });
  const card = result.isSuccess && !result.isFetching && result.data.bot_id === botID &&
    result.data.conversation_id === conversationID && result.data.request_id === requestID &&
    result.data.message_id === messageID ? result.data : null;
  const settled = card?.state === 'settled';
  useEffect(() => {
    if (settled) void openMausBotRequestActionLedger.resolve(item).catch(() => undefined);
  }, [item, settled]);

  if (result.isFetching) return <p role="status">正在核对处理结果…</p>;
  if (!card || !settled) return <p>{new Date(item.at).toLocaleString()} · {permanent(result.error)
    ? '记录已失效或无权查看。' : <>处理结果尚未确认。 <button className="button button-secondary button-small" type="button"
      onClick={() => void result.refetch()}>重新核对</button></>}</p>;
  const url = new URLSearchParams({ bot: botID, conversation: conversationID });
  return <article className="omb-inbox-line">
    <span className="omb-inbox-kind">{settledLabel(card.answered)}</span>
    <div><strong>{card.title}</strong><small>{new Date(item.at).toLocaleString()} · {card.answered_text || card.summary || card.tool}</small></div>
    <Link to={`/assistant?${url}`}>原对话</Link>
  </article>;
}

function RecentDecisions({ userID }: { userID: string }) {
  const [limit, setLimit] = useState(5);
  const refs = useQuery({
    queryKey: ['openmausbot-recent-actions', userID],
    queryFn: () => openMausBotRequestActionLedger.recent(openMausBotOutboxScope(userID)),
    retry: false, gcTime: 0,
  });
  if (refs.isError) return <p role="alert">无法读取本机处理记录。 <button type="button" className="button button-secondary button-small"
    onClick={() => void refs.refetch()}>重试</button></p>;
  if (refs.isPending) return <p role="status">正在读取本机处理记录…</p>;
  if (!refs.data.length) return <p>本机还没有处理记录。</p>;
  return <>
    {refs.data.slice(0, limit).map((item) => <RecentDecision key={JSON.stringify(item)} item={item} />)}
    {limit < refs.data.length && <button className="button button-secondary button-small" type="button"
      onClick={() => setLimit(limit + 5)}>更多记录</button>}
  </>;
}

export function BotInbox({ userID }: { userID: string }) {
  const feed = useBotInbox(userID, false);
  const [selected, setSelected] = useState('');
  const [recent, setRecent] = useState(false);
  const blocked = permanent(feed.error);
  const pages = blocked ? [] : feed.data?.pages ?? [];
  const count = pages[0]?.pending_count;
  const rows = new Map(pages.flatMap((page) => page.items.map((item) =>
    [JSON.stringify([userID, item.bot_id, item.conversation_id, item.request_id]), item] as const)));
  const incomplete = feed.isSuccess && !feed.hasNextPage &&
    (pages.at(-1)?.has_more || rows.size !== count);
  return <section className="omb-inbox" aria-label="Bot 待处理">
    <header><h2>Bot 请求{feed.isSuccess && count !== undefined ? ` · ${count}` : ''}</h2>
      {!blocked && <button className="button button-secondary button-small" type="button" disabled={feed.isFetching}
        onClick={() => void feed.refetch()}>{feed.isFetching ? '刷新中…' : '刷新请求'}</button>}
    </header>
    {feed.isPending && <p role="status">正在读取 Bot 请求…</p>}
    {feed.isError && <p role="alert">{blocked ? '当前账号或服务无法访问 Bot 请求。' :
      '无法刷新 Bot 请求，请重试。刷新成功前暂停处理。'}</p>}
    {incomplete && <p role="alert">列表已变化，请刷新请求核对剩余事项。</p>}
    {feed.isSuccess && !incomplete && count === 0 && <p>暂无 Bot 请求。</p>}
    {Array.from(rows, ([key, item]) => {
      const selection = JSON.stringify([key, item.message_id, item.kind, item.title, item.summary, item.tool, item.options]);
      const expanded = selected === selection && feed.isSuccess && !incomplete;
      const url = new URLSearchParams({ bot: item.bot_id, conversation: item.conversation_id });
      return <article key={key}>
        <div className="omb-inbox-line">
          <span className="omb-inbox-kind">{item.kind === 'question' ? '追问' : '授权'}</span>
          <div><strong>{item.title}</strong><small>{item.bot_name} · {new Date(item.at).toLocaleString()}</small></div>
          <Link to={`/assistant?${url}`}>原对话</Link>
          <button type="button" className="button button-secondary button-small" aria-expanded={expanded}
            disabled={!feed.isSuccess || incomplete} onClick={() => setSelected(expanded ? '' : selection)}>{expanded ? '收起' : '处理'}</button>
        </div>
        {expanded && <OpenMausBotRequestCard userID={userID} botID={item.bot_id} conversationID={item.conversation_id}
          requestID={item.request_id} expected={item} previewTitle={item.title} />}
      </article>;
    })}
    {feed.hasNextPage && !blocked && <button className="button button-secondary button-small" type="button"
      disabled={feed.isFetching} onClick={() => void feed.fetchNextPage()}>更多请求</button>}
    {feed.isSuccess && <details className="omb-recent" open={recent} onToggle={(event) => setRecent(event.currentTarget.open)}>
      <summary>已处理 · 本机最近 20 条</summary>
      {recent && <RecentDecisions key={userID} userID={userID} />}
    </details>}
  </section>;
}
