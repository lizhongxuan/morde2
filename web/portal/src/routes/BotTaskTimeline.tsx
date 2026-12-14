import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ApiError } from '../api/client';
import {
  getOpenMausBotTaskTimeline, type OpenMausBotTask, type OpenMausBotTaskEvent,
} from '../app/openmausbot-api';

function timelineBlock(error: unknown) {
  if (!(error instanceof ApiError)) return '';
  if (error.status === 401) return '登录已失效，请重新登录。';
  if (error.status === 403) return '当前账号无权查看执行过程。';
  if (error.status === 404 || error.status === 501) return '当前无法访问这项任务的执行过程。';
  if (error.code === 'task_mismatch') return '记录与当前任务不匹配，已隐藏执行过程。';
  return '';
}

export function useBotTaskTimeline(userID: string, item: OpenMausBotTask) {
  const query = useQuery({
    // A transition out of running needs a final read even after polling stops.
    queryKey: ['openmausbot-task-timeline', userID, item.bot_id, item.source, item.id, item.status],
    queryFn: ({ signal }) => getOpenMausBotTaskTimeline({ botID: item.bot_id, taskID: item.id, signal }),
    enabled: Boolean(userID),
    gcTime: 0, retry: false,
    refetchInterval: (query) => item.status === 'running' && !timelineBlock(query.state.error) ? 10_000 : false,
  });
  const blocked = timelineBlock(query.error);
  return {
    data: query.isSuccess ? query.data : undefined,
    pending: query.isPending,
    refreshing: query.isFetching,
    error: blocked || (query.isError ? '暂时无法读取执行过程，请稍后刷新。' : ''),
    refresh: blocked ? undefined : () => void query.refetch(),
  };
}

const recentCount = 12;
const outcomes = { ok: '成功', failed: '失败', cancelled: '已取消', pending: '待处理', unknown: '结果未知' };
const timeFormat = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });

function TimelineEvent({ event }: { event: OpenMausBotTaskEvent }) {
  const { at, title, tool_name: name, detail, input_size: input, output_size: output, clipped } = event;
  const outcome = event.outcome ?? (event.kind === 'tool' ? 'unknown' : undefined);
  const date = at ? new Date(at) : undefined;
  const expandable = Boolean(detail || date || clipped || input !== undefined || output !== undefined);
  const line = <span className="bot-task-event-line">
    <span className="bot-task-event-title">{title}{name && !title.includes(name) && <> <bdi>{name}</bdi></>}</span>
    {outcome && <span className={`bot-task-outcome is-${outcome}`}>{outcomes[outcome]}</span>}
    {clipped && <span className="bot-task-event-clip">已截断</span>}
    {date && <time dateTime={at} title={dateFormat.format(date)}>{timeFormat.format(date)}</time>}
  </span>;

  return <li className={`bot-task-event is-${event.kind}`}>
    {expandable ? <details>
      <summary>{line}</summary>
      <div className="bot-task-event-info">
        {detail && <p>{detail}</p>}
        {date && <span>{dateFormat.format(date)}</span>}
        {input !== undefined && <span>输入片段 {input} 字节</span>}
        {output !== undefined && <span>输出片段 {output} 字节</span>}
      </div>
    </details> : line}
  </li>;
}

export function BotTaskTimeline({ timeline }: { timeline: ReturnType<typeof useBotTaskTimeline> }) {
  const [onlyTools, setOnlyTools] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const { data, pending, refreshing, error, refresh } = timeline;
  // Number before filtering so repeated calls stay distinct, including ties in the same second.
  const rows = (data?.items ?? []).map((event, index) => ({ event, index }));
  const tools = rows.filter(({ event }) => event.kind === 'tool');
  const selected = onlyTools ? tools : rows;
  const older = selected.length - recentCount;
  const visible = showAll ? selected : selected.slice(-recentCount);

  return <section className="bot-task-detail-section bot-task-timeline" aria-label="执行过程">
    <div className="bot-task-timeline-header">
      <h3>执行过程</h3>
      {data && rows.length > 0 && <div role="group" aria-label="筛选执行过程">
        <button type="button" aria-pressed={!onlyTools} onClick={() => setOnlyTools(false)}>全部</button>
        <button type="button" aria-pressed={onlyTools} onClick={() => setOnlyTools(true)}>仅看工具 · {tools.length}</button>
      </div>}
      {refresh && <button type="button" aria-label="刷新执行过程" disabled={refreshing} onClick={refresh}>
        {refreshing ? '刷新中…' : '刷新'}
      </button>}
    </div>
    {pending && <p role="status">正在读取执行过程…</p>}
    {error && <p role="status" className="bot-task-timeline-note">{error}</p>}
    {data && <>
      {!data.linked && <p className="bot-task-timeline-note">未关联执行会话，仅能查看任务本身的记录。</p>}
      {data.truncated && <p className="bot-task-timeline-note">仅显示部分执行记录，工具次数按可见记录统计。</p>}
      {rows.length === 0 && <p>暂无执行记录。</p>}
      {onlyTools && rows.length > 0 && tools.length === 0 && <p>当前记录中没有工具调用。</p>}
      {older > 0 && <button type="button" className="bot-task-event-more" aria-expanded={showAll}
        onClick={() => setShowAll(!showAll)}>{showAll ? '收起较早记录' : `查看更早的 ${older} 条`}</button>}
      {visible.length > 0 && <ol className="bot-task-events" aria-label={onlyTools ? '工具调用' : '执行记录'}>
        {visible.map(({ event, index }) => <TimelineEvent
          key={JSON.stringify([index, event.kind, event.at, event.title, event.tool_name])} event={event} />)}
      </ol>}
    </>}
  </section>;
}
