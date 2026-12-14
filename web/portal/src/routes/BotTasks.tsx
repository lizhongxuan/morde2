import { useContext, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient, useMutation } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ApiError } from '../api/client';
import { isTransientNetworkError } from '../api/errors';
import {
  listOpenMausBotTasks,
  listOpenMausBotDelegatedTasks,
  stopOpenMausBotDelegation,
  type OpenMausBotDelegatedTask,
  listOpenMausBots,
  openMausBotTaskFeedQueryKey,
  type OpenMausBotTask,
  type OpenMausBotTaskEvent,
  type OpenMausBotTaskPage,
} from '../app/openmausbot-api';
import { errorDetails } from '../app/api';
import { useAuth } from '../app/auth';
import { MordeIcon } from '../components/MordeIcon';
import { TaskFilterContext } from '../app/bot-workbench';
import { BotTaskTimeline, useBotTaskTimeline } from './BotTaskTimeline';
import './BotTasks.css';

type FeedVariant = 'page' | 'panel';

function taskKey(item: OpenMausBotTask) {
  return `${item.bot_id}:${item.source}:${item.id}`;
}

function taskSourceLabel(source: OpenMausBotTask['source']) {
  if (source === 'handoff') return 'Bot 委派';
  if (source === 'routine_run') return '计划运行';
  return '工作会话';
}

function taskFeedFailure(error: unknown, hasData: boolean) {
  const unsupported = error instanceof ApiError && (error.code === 'unsupported' || error.status === 404 || error.status === 501);
  const accessFailure = error instanceof ApiError && [401, 403].includes(error.status);
  let reason: string;
  if (unsupported) reason = '当前服务端版本暂不支持任务列表，请联系管理员确认服务版本。';
  else if (error instanceof ApiError && error.status === 401) reason = '登录已失效，请重新登录。';
  else if (error instanceof ApiError && error.status === 403) reason = '当前账号无权读取任务，请联系管理员。';
  else if (error instanceof TypeError && isTransientNetworkError(error)) reason = '网络连接失败，请检查网络。';
  else if (error instanceof ApiError && error.status >= 500) reason = '服务暂时不可用。';
  else reason = errorDetails(error).message.replace(/[。.!！?？]+$/u, '');
  return {
    retryable: !unsupported && !accessFailure,
    message: unsupported || accessFailure
      ? reason
      : hasData
        ? `任务列表刷新失败，仍显示上次成功读取的数据，状态可能已变化。${reason}`
        : `无法读取任务列表。${reason}`,
  };
}

function botFilterFailure(error: unknown, hasData: boolean) {
  const unsupported = error instanceof ApiError && (error.code === 'unsupported' || [404, 501].includes(error.status));
  const accessDenied = error instanceof ApiError && [401, 403].includes(error.status);
  const reason = unsupported
    ? '当前服务端版本暂不支持 Bot 筛选，请联系管理员确认服务版本。'
    : error instanceof ApiError && error.status === 401
      ? '登录已失效，请重新登录。'
      : error instanceof ApiError && error.status === 403
        ? '当前账号无权读取 Bot 列表。'
        : error instanceof ApiError && error.status >= 500
          ? '服务暂时不可用。'
        : isTransientNetworkError(error)
            ? '网络连接失败，请检查网络。'
            : errorDetails(error).message.replace(/[，,。.!！?？\s]+$/u, '');
  return {
    retryable: !unsupported && !accessDenied,
    message: accessDenied
      ? `${reason}已隐藏上次读取的 Bot 名称，仍可查看全部任务。`
      : hasData
        ? `Bot 筛选列表刷新失败，仍显示上次读取的选项；筛选结果可能已过期。${reason}`
        : `无法读取 Bot 筛选列表，仍可查看全部任务。${reason}`,
  };
}

function taskDetailLabel(item: OpenMausBotTask) {
  switch (item.status_detail) {
    case 'waiting': return '正在等待处理';
    case 'queued': return '已排队，等待执行';
    case 'claimed': return '已接手';
    case 'working':
    case 'running': return '正在执行';
    case 'failed': return '执行失败';
    case 'cancelled': return '已取消';
    case 'missed': return '错过计划';
    case 'done':
    case 'completed': return '执行记录已结束';
    case 'closed': return '会话已关闭，任务结果未确认';
    case 'archived': return '已归档，任务结果未确认';
    default: return '暂时无法确认任务状态。';
  }
}

function safeTime(value?: string, withDate = false) {
  if (!value) return '';
  const timestamp = Date.parse(value);
  if (!Number.isFinite(timestamp)) return '';
  return new Intl.DateTimeFormat(undefined, withDate
    ? { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }
    : { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(timestamp);
}

function waitingLabel(item: OpenMausBotTask) {
  if (item.waiting_on?.kind === 'bot') return `等待 ${item.waiting_on.name || '协作 Bot'} 回复`;
  if (item.waiting_on?.kind === 'person') return item.waiting_on.name ? `等待 ${item.waiting_on.name} 处理` : '等待你处理';
  return '等待处理';
}

function uniqueSortedTasks(pages: OpenMausBotTaskPage[] | undefined) {
  const unique = new Map<string, OpenMausBotTask>();
  for (const page of pages ?? []) {
    for (const item of page.items) {
      const prior = unique.get(taskKey(item));
      if (!prior || (Date.parse(item.updated_at ?? '') || 0) > (Date.parse(prior.updated_at ?? '') || 0)) unique.set(taskKey(item), item);
    }
  }
  return [...unique.values()].sort((left, right) => {
    const byStatus = Number(left.status !== 'running') - Number(right.status !== 'running');
    if (byStatus) return byStatus;
    const leftTime = Date.parse(left.updated_at ?? '') || 0;
    const rightTime = Date.parse(right.updated_at ?? '') || 0;
    return rightTime - leftTime || left.id.localeCompare(right.id) || taskKey(left).localeCompare(taskKey(right));
  });
}

function BotTaskSelector(props: { value: string; bots: Array<{ id: string; name: string }>; disabled: boolean; onChange: (value: string) => void }) {
  return <label className="bot-task-selector">
    <span>Bot</span>
    <select aria-label="按 Bot 筛选任务" value={props.value} disabled={props.disabled} onChange={(event) => props.onChange(event.currentTarget.value)}>
      <option value="">全部 Bot</option>
      {props.bots.map((bot) => <option key={bot.id} value={bot.id}>{bot.name}</option>)}
    </select>
  </label>;
}

function BotTaskFilterError({ message, retryable, fetching, onRetry }: { message: string; retryable: boolean; fetching: boolean; onRetry: () => void }) {
  return <div className="bot-task-filter-error" role="alert">
    <span>{message}</span>
    {retryable && <button type="button" disabled={fetching} onClick={onRetry}>{fetching ? '正在重试…' : '重试 Bot 列表'}</button>}
  </div>;
}

function TaskRow(props: { item: OpenMausBotTask; selected: boolean; onSelect: (item: OpenMausBotTask) => void }) {
  const { item } = props;
  const updated = safeTime(item.updated_at);

  return <li className="bot-task-row">
    <button type="button" className={`bot-task-row-button${props.selected ? ' is-selected' : ''}`}
      data-task-key={taskKey(item)} aria-pressed={props.selected} onClick={() => props.onSelect(item)}>
      <span className={`bot-task-status-dot is-${item.status}`} aria-hidden="true" />
      <span className="bot-task-row-copy">
        <strong>{item.title.trim() || '未命名任务'}</strong>
        <small>{item.bot_name || 'Bot'}{updated ? ` · ${updated}` : ''}</small>
      </span>
    </button>
  </li>;
}

function TaskList(props: {
  items: OpenMausBotTask[]; selected?: OpenMausBotTask; onSelect: (item: OpenMausBotTask) => void;
  onLoadMore: () => void; canLoadMore: boolean; loadingMore: boolean;
  pending: boolean; truncated: boolean; retrying: boolean;
  failed: boolean;
}) {
  const running = props.items.filter((item) => item.status === 'running');
  const ended = props.items.filter((item) => item.status === 'ended');
  const uncertain = props.items.filter((item) => item.status === 'unknown');
  const selectedKey = props.selected ? taskKey(props.selected) : '';

  return <div className="bot-task-list-pane" aria-label="Bot 任务列表">
    {props.truncated && <p className="bot-task-feed-warning" role="status">部分来源已达到读取上限，当前列表可能不完整。</p>}
    {props.pending && <p className="bot-task-feed-state" role="status">{props.retrying ? '正在重试读取任务…' : '正在读取任务…'}</p>}
    {!props.pending && !props.failed && props.items.length === 0 && <p className="bot-task-feed-state" role="status">暂无任务。</p>}
    {running.length > 0 && <section className="bot-task-group" aria-label="运行中">
      <h2>运行中</h2><ul>{running.map((item) => <TaskRow key={taskKey(item)} item={item} selected={selectedKey === taskKey(item)} onSelect={props.onSelect} />)}</ul>
    </section>}
    {ended.length > 0 && <section className="bot-task-group" aria-label="已结束">
      <h2>已结束</h2><ul>{ended.map((item) => <TaskRow key={taskKey(item)} item={item} selected={selectedKey === taskKey(item)} onSelect={props.onSelect} />)}</ul>
    </section>}
    {uncertain.length > 0 && <details className="bot-task-unconfirmed">
      <summary>{uncertain.length} 条记录的结果待核实</summary>
      <ul>{uncertain.map((item) => <TaskRow key={taskKey(item)} item={item} selected={false} onSelect={props.onSelect} />)}</ul>
    </details>}
    {props.canLoadMore && <button type="button" className="bot-task-load-more" disabled={props.loadingMore} onClick={props.onLoadMore}>
      {props.loadingMore ? '正在读取…' : '加载更多'}
    </button>}
  </div>;
}

function StopDelegation({ userID, mainBot, conversation, task }: {
  userID: string; mainBot: string; conversation: string; task: OpenMausBotDelegatedTask;
}) {
  const client = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const stop = useMutation({
    mutationFn: () => stopOpenMausBotDelegation(mainBot, conversation, task),
    retry: false,
    onSettled: async () => {
      await Promise.all(['openmausbot-task-feed', 'openmausbot-delegation'].map(name =>
        client.invalidateQueries({ queryKey: [name, userID] })));
    },
  });
  if (stop.isPending || stop.isSuccess) return <p role="status">{stop.isPending ? '正在停止这次委派…' : '已请求停止，请核对最新任务状态。'}</p>;
  if (stop.isError) return <p role="alert">未能确认停止结果，请刷新任务后核对。不会自动重试。</p>;
  return <div className="bot-task-detail-section">
    {confirm ? <>
      <p>仅停止 {task.collaborator_name} 的本次委派，其他任务继续执行。</p>
      <button type="button" className="button button-danger button-small" onClick={() => stop.mutate()}>确认停止委派</button>
      <button type="button" className="button button-secondary button-small" onClick={() => setConfirm(false)}>取消</button>
    </> : <button type="button" className="button button-secondary button-small" onClick={() => setConfirm(true)}>停止本次委派</button>}
  </div>;
}

function DelegationReport({ userID, item, mainBot, conversation, delegation, events }: {
  userID: string; item: OpenMausBotTask; mainBot: string; conversation: string; delegation: string;
  events?: OpenMausBotTaskEvent[];
}) {
  const query = useQuery({
    queryKey: ['openmausbot-delegation', userID, mainBot, conversation, item.bot_id, delegation, item.status_detail],
    queryFn: async () => {
      const page = await listOpenMausBotDelegatedTasks({ botID: mainBot, conversationID: conversation });
      if (page.main_bot_id !== mainBot || page.conversation_id !== conversation) return null;
      const matches = page.items.filter((row) => row.delegation_id === delegation);
      const row = matches[0];
      if (matches.length !== 1 || !row || row.collaborator_bot_id !== item.bot_id || !row.details_available ||
        !row.status_consistent || row.state !== item.status_detail) return null;
      return row;
    },
    gcTime: 0, retry: false,
    refetchInterval: (state) => item.status === 'running' && !state.state.error ? 10_000 : false,
  });
  if (query.isPending) return <p role="status" className="bot-task-detail-state">正在读取委派记录…</p>;
  if (query.isError || !query.data) {
    const denied = query.error instanceof ApiError && [401, 403, 404].includes(query.error.status);
    return <div className="bot-task-feed-error" role="status">
      <p>{denied ? '当前无法访问这条委派记录。' : '暂时无法确认这项委派的报告和回执。'}</p>
      {!denied && <button type="button" className="button button-secondary button-small" disabled={query.isFetching}
        onClick={() => void query.refetch()}>重新读取</button>}
    </div>;
  }
  const { result_report: report, evidence, evidence_truncated: truncated, state } = query.data;
  const calls = events?.filter((event) => event.kind === 'tool');
  const sameReceipts = evidence.length > 0 && calls?.length === evidence.length && evidence.every((entry, i) =>
    entry.tool_name === calls[i]?.tool_name && calls[i]?.outcome === (entry.ok ? 'ok' : 'failed'));
  return <>
    {query.data.can_stop && query.data.stop_guard && <StopDelegation key={query.data.stop_guard} userID={userID}
      mainBot={mainBot} conversation={conversation} task={query.data} />}
    {state === 'done' && <section className="bot-task-detail-section">
      <h3>Bot 报告</h3><p style={{ whiteSpace: 'pre-wrap' }}>{report.trim() || '未收到可展示的报告。'}</p>
    </section>}
    {(evidence.length > 0 || truncated) && <section className="bot-task-detail-section">
      <h3>工具回执</h3>
      {sameReceipts ? <p>{evidence.length} 条回执可在上方执行过程中查看。</p>
        : evidence.map((entry) => <p key={entry.message_id}>{entry.tool_name} · {entry.ok ? '成功' : '失败'}</p>)}
      {truncated && <p>仅显示部分记录。</p>}
    </section>}
  </>;
}

function TaskDetail(props: { userID: string; item: OpenMausBotTask; onBack?: () => void; historyWindowDays?: number }) {
  const item = props.item;
  const timeline = useBotTaskTimeline(props.userID, item);
  const detail = taskDetailLabel(item);
  const reasonHeading = item.status_detail === 'failed' || item.status_detail === 'cancelled' || item.status_detail === 'missed'
    ? '结束原因' : '任务说明';
  const main = item.source === 'handoff' && item.main_bot_id && item.main_conversation_id && item.delegation_id
    ? { mainBot: item.main_bot_id, conversation: item.main_conversation_id, delegation: item.delegation_id } : null;
  const conversation = main?.conversation ?? item.conversation_id;
  const conversationLink = conversation
    ? `/assistant?bot=${encodeURIComponent(main?.mainBot ?? item.bot_id)}&conversation=${encodeURIComponent(conversation)}`
    : '';

  return <article className="bot-task-detail" aria-label="任务详情">
    {props.onBack && <button type="button" autoFocus className="bot-task-back" onClick={props.onBack}>返回列表</button>}
    <div className="bot-task-detail-heading">
      <div>
        <p className="bot-task-source">{taskSourceLabel(item.source)}</p>
        <h2>{item.title.trim() || '未命名任务'}</h2>
        <p className="bot-task-detail-meta">{item.bot_name || 'Bot'}{safeTime(item.updated_at, true) ? ` · ${safeTime(item.updated_at, true)}` : ''}</p>
      </div>
      {item.status !== 'unknown' && <span className={`bot-task-status is-${item.status}`}>{item.status === 'running' ? '运行中' : '已结束'}</span>}
    </div>
    {item.status === 'running' && item.status_detail === 'waiting'
      ? <p className="bot-task-detail-callout">{waitingLabel(item)}。此任务仍未结束。</p>
      : <p className="bot-task-detail-state">{detail}</p>}
    {item.why && <section className="bot-task-detail-section"><h3>{reasonHeading}</h3><p>{item.why}</p></section>}
    {item.status === 'unknown' && <p className="bot-task-detail-caveat">当前没有可确认的执行结果，请稍后查看。</p>}
    {item.status === 'ended' && <p className="bot-task-detail-caveat">运行已结束，结果尚未核验。</p>}
    {item.source === 'routine_run' && props.historyWindowDays && <p className="bot-task-detail-caveat">计划运行记录仅覆盖最近 {props.historyWindowDays} 天。</p>}
    <BotTaskTimeline timeline={timeline} />
    {main && <DelegationReport userID={props.userID} item={item} {...main}
      events={timeline.data?.linked && !timeline.data.truncated ? timeline.data.items : undefined} />}
    {conversationLink && <Link className="button button-secondary button-small bot-task-conversation-link" to={conversationLink}>打开关联对话</Link>}
    {!conversationLink && <p className="bot-task-detail-caveat">没有可访问的关联对话。</p>}
  </article>;
}

export function OpenMausBotTaskFeed(props: { userID: string; variant: FeedVariant; tabs?: ReactNode; workspace?: ReactNode; onClose?: () => void; hideBotFilterError?: boolean }) {
  const { userID, variant } = props;
  const shared = useContext(TaskFilterContext);
  const local = useState({ userID: '', botID: '' });
  const [filter, setFilter] = shared ?? local;
  const root = useRef<HTMLElement>(null);
  const returnKey = useRef('');
  const [selected, setSelected] = useState<{ userID: string; key: string }>({ userID: '', key: '' });
  const [retryingFeed, setRetryingFeed] = useState(false);
  const selectedKey = selected.userID === userID ? selected.key : '';

  const bots = useQuery({
    queryKey: ['openmausbot-bots', userID], queryFn: listOpenMausBots,
    enabled: Boolean(userID), retry: false,
  });
  const botReadFailure = bots.isError ? botFilterFailure(bots.error, Boolean(bots.data)) : null;
  const botAccessDenied = bots.isError && bots.error instanceof ApiError && [401, 403].includes(bots.error.status);
  const filteredBotExists = !bots.data || bots.data.items.some((bot) => bot.id === filter.botID);
  const botID = !botAccessDenied && filter.userID === userID && filteredBotExists ? filter.botID : '';
  const feed = useInfiniteQuery({
    queryKey: openMausBotTaskFeedQueryKey(userID, botID),
    queryFn: ({ pageParam }) => listOpenMausBotTasks({ botID: botID || undefined, cursor: pageParam, limit: 50 }),
    enabled: Boolean(userID) && !props.workspace, initialPageParam: null as string | null, retry: false,
    getNextPageParam: (lastPage, pages) => {
      if (!lastPage.has_more || !lastPage.next_cursor) return undefined;
      const priorPages = pages.slice(0, -1);
      return priorPages.some((page) => page.next_cursor === lastPage.next_cursor) ? undefined : lastPage.next_cursor;
    },
    refetchInterval: (query) => query.state.error instanceof ApiError && [401, 403, 404, 501].includes(query.state.error.status)
      ? false : query.state.data?.pages.some((page) => page.items.some((item) => item.status === 'running')) ? 20_000 : 60_000,
  });
  const feedAccessDenied = feed.isError && feed.error instanceof ApiError && [401, 403].includes(feed.error.status);
  const items = useMemo(() => feedAccessDenied ? [] : uniqueSortedTasks(feed.data?.pages).filter((item) => !botID || item.bot_id === botID), [botID, feed.data, feedAccessDenied]);
  const selectedItem = items.find((item) => taskKey(item) === selectedKey);
  // Drop selections removed by a refresh or permission change before painting.
  if (selectedKey && !selectedItem && !feed.isPending) setSelected({ userID, key: '' });
  useLayoutEffect(() => {
    if (!selectedKey && returnKey.current) {
      const row = Array.from(root.current?.querySelectorAll<HTMLButtonElement>('[data-task-key]') ?? [])
        .find((button) => button.dataset.taskKey === returnKey.current);
      returnKey.current = '';
      const group = row?.closest('details');
      if (group) group.open = true;
      row?.focus();
    }
  }, [selectedKey]);
  const firstPage = feed.data?.pages[0];
  const isTruncated = Boolean(feed.data?.pages.some((page) => page.truncated));
  const historyWindowDays = firstPage?.history_window_days;

  const selectBot = (id: string) => { setSelected({ userID, key: '' }); setFilter({ userID, botID: id }); };
  const selectTask = (item: OpenMausBotTask) => setSelected({ userID, key: taskKey(item) });
  const clearSelection = () => { returnKey.current = selectedKey; setSelected({ userID, key: '' }); };
  const loadMore = () => { void feed.fetchNextPage(); };

  const botChoices = botAccessDenied ? [] : bots.data?.items.map((bot) => ({ id: bot.id, name: bot.name })) ?? [];
  const refresh = async () => {
    setRetryingFeed(true);
    try { await feed.refetch(); }
    finally { setRetryingFeed(false); }
  };
  const retryBots = () => { void bots.refetch(); };
  const showBotFilterError = !props.hideBotFilterError && bots.isError && (!feed.isError || Boolean(feed.data));
  const failure = feed.isError ? taskFeedFailure(feed.error, Boolean(feed.data)) : null;
  const selector = !props.workspace && !feedAccessDenied && !selectedItem &&
    <BotTaskSelector value={botID} bots={botChoices} disabled={botAccessDenied || (!bots.data && (bots.isPending || bots.isError))} onChange={selectBot} />;
  const content = props.workspace ?? <>
    {showBotFilterError && botReadFailure && !feedAccessDenied && <BotTaskFilterError {...botReadFailure} fetching={bots.isFetching} onRetry={retryBots} />}
    {failure && <div className="bot-task-feed-error" role="alert"><p>{failure.message}
      {!feedAccessDenied && failure.retryable && firstPage && <small>上次更新 {safeTime(firstPage.as_of, true)}</small>}</p>
      {failure.retryable && <button type="button" className="button button-secondary button-small" disabled={retryingFeed || feed.isFetching} onClick={() => void refresh()}>
        {retryingFeed ? '正在重试…' : feed.data ? '重试刷新' : '重试读取'}
      </button>}
    </div>}
    {selectedItem
      ? <TaskDetail userID={userID} item={selectedItem} onBack={clearSelection} historyWindowDays={historyWindowDays} />
      : <TaskList items={items} onSelect={selectTask} onLoadMore={loadMore} canLoadMore={!feedAccessDenied && Boolean(feed.hasNextPage)}
          loadingMore={feed.isFetchingNextPage} pending={feed.isPending} failed={feed.isError} truncated={!feedAccessDenied && isTruncated}
          retrying={retryingFeed} />}
  </>;

  if (variant === 'page') return <section ref={root} className="bot-task-feed bot-task-feed-page" aria-label="Bot 任务">
    <header className="bot-task-page-header">
      <div><h1>任务</h1>{!feedAccessDenied && historyWindowDays && <small>运行中优先，历史记录显示最近 {historyWindowDays} 天。</small>}</div>
      {selector}
    </header>
    <div className="bot-task-page-body">{content}</div>
  </section>;

  return <section ref={root} className="bot-task-feed bot-task-feed-panel" aria-label="任务动态面板">
    <header className="task-panel-heading bot-task-panel-heading">
      <h2>工作区</h2>{selector}
      {props.onClose && <button className="icon-button" type="button" aria-label="关闭任务侧栏" onClick={props.onClose}><MordeIcon name="cross" /></button>}
    </header>
    {props.tabs}
    {content}
  </section>;
}

export function BotTasks() {
  const { user } = useAuth();
  return <OpenMausBotTaskFeed userID={user?.id ?? ''} variant="page" />;
}

