import { useState } from 'react';
import { useInfiniteQuery } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ApiError } from '../api/client';
import { listOpenMausBotPendingRequests } from '../app/openmausbot-api';
import { OpenMausBotRequestCard } from './OpenMausBotRequestCard';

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

export function BotInbox({ userID }: { userID: string }) {
  const feed = useBotInbox(userID, false);
  const [selected, setSelected] = useState('');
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
      const expanded = selected === key && feed.isSuccess && !incomplete;
      const url = new URLSearchParams({ bot: item.bot_id, conversation: item.conversation_id });
      return <article key={key}>
        <div className="omb-inbox-line">
          <span className="omb-inbox-kind">{item.kind === 'question' ? '追问' : '授权'}</span>
          <div><strong>{item.title}</strong><small>{item.bot_name} · {new Date(item.at).toLocaleString()}</small></div>
          <Link to={`/assistant?${url}`}>原对话</Link>
          <button type="button" className="button button-secondary button-small" aria-expanded={expanded}
            disabled={!feed.isSuccess || incomplete} onClick={() => setSelected(expanded ? '' : key)}>{expanded ? '收起' : '处理'}</button>
        </div>
        {expanded && <OpenMausBotRequestCard userID={userID} botID={item.bot_id} conversationID={item.conversation_id}
          requestID={item.request_id} expected={item} previewTitle={item.title} />}
      </article>;
    })}
    {feed.hasNextPage && !blocked && <button className="button button-secondary button-small" type="button"
      disabled={feed.isFetching} onClick={() => void feed.fetchNextPage()}>更多请求</button>}
  </section>;
}
