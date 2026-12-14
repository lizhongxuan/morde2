import { BotAssistantFiles } from './BotAssistantFiles';
import { fileMessageIdentity, type WorkspaceReference } from '../app/openmausbot-attachment';
import { BotAssistantCollaboration, ConfirmBotDelegation } from './BotAssistantCollaboration';
import { forkConversation, listConversationPreferences, saveConversationPreferences, type ConversationPreference, type PreferencePatch } from '../app/openmausbot-conversation-actions';
import { useConversationLayout } from '../app/use-conversation-layout';
import { ConversationDraftContext, type ConversationDraft } from '../app/bot-workbench';
import { useContext, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useLocation, useNavigate } from 'react-router';
import { ApiError, api, consumeServerSentEvents, unwrapApiResponse } from '../api/client';
import type { components } from '../api/schema';
import { newIdempotencyKey, portalApi } from '../app/api';
import { useAuth } from '../app/auth';
import { getOpenMausBotSettingsSummary } from '../app/openmausbot-settings-api';
import { ChatMarkdown } from '../components/ChatMarkdown';
import { Modal } from '../components/Modal';
import { MordeIcon } from '../components/MordeIcon';
import { AssistantVoiceInput } from '../components/AssistantVoiceInput';
import { OpenMausBotSettingsSummary } from '../components/OpenMausBotSettingsSummary';
import { useToast } from '../app/toast';
import { OpenMausBotTaskFeed } from './BotTasks';
import { messageQueryKey } from '../app/bot-workbench';
import { OpenMausBotRequestCard } from '../components/OpenMausBotRequestCard';
import {
  createOpenMausBot,
  createOpenMausBotConversation,
  isOpenMausBotQueueFullError,
  listOpenMausBotConversations,
  listOpenMausBotMessages,
  listOpenMausBots,
  openOpenMausBotConversationEvents,
  readOpenMausBotStreamEvent,
  sendOpenMausBotMessage,
  stopOpenMausBotMessage,
  updateOpenMausBot,
  updateOpenMausBotModel,
  updateOpenMausBotConversation,
  type OpenMausBot,
  type OpenMausBotDeliveryState,
  type OpenMausBotMessageDelivery,
} from '../app/openmausbot-api';
import {
  nextOutboxRecovery,
  openMausBotMessageOutbox,
  openMausBotOutboxScope,
  type OpenMausBotOutboxEntry,
} from '../app/openmausbot-message-outbox';
import './AssistantSidebar.css';
import './OpenMausAssistant.css';

// These runtime records belong to the task timeline, even when they repeat
// the assistant's final text. Keep the original page for receipts and cursors.
const executionRecordKinds = new Set(['activity', 'digest', 'routine.run', 'goal.run', 'compaction']);

type DisplayMessage = {
  id: string;
  role: string;
  kind: string;
  text?: string;
  text_truncated?: boolean;
  workspace_file?: WorkspaceReference;
  client_message_id?: string;
  content?: unknown;
  card?: { requestId?: unknown; title?: unknown; subtitle?: unknown; requestType?: unknown };
  at?: unknown;
  delivery_state?: OpenMausBotDeliveryState | OpenMausBotOutboxEntry['state'];
  outbox?: OpenMausBotOutboxEntry;
};

type ConversationStreamState = 'connecting' | 'connected' | 'reconnecting' | 'unavailable';
type AssistantRouteSelection = { userID: string; botID: string; conversationID: string; requestID?: string };

function assistantRouteSelection(state: unknown): AssistantRouteSelection | null {
  if (!state || typeof state !== 'object' || Array.isArray(state)) return null;
  const selection = (state as { mordeAssistantSelection?: unknown }).mordeAssistantSelection;
  if (!selection || typeof selection !== 'object' || Array.isArray(selection)) return null;
  const value = selection as Record<string, unknown>;
  return typeof value.userID === 'string' && typeof value.botID === 'string' && typeof value.conversationID === 'string'
    ? { userID: value.userID, botID: value.botID, conversationID: value.conversationID,
      ...(typeof value.requestID === 'string' && value.requestID ? { requestID: value.requestID } : {}) }
    : null;
}

function withAssistantRouteSelection(state: unknown, selection?: AssistantRouteSelection) {
  const current = state && typeof state === 'object' && !Array.isArray(state) ? state as Record<string, unknown> : {};
  const rest = { ...current };
  delete rest.mordeAssistantSelection;
  return selection ? { ...rest, mordeAssistantSelection: selection } : Object.keys(rest).length ? rest : null;
}

function selectedStorageKey(userID: string, botID?: string) {
  return `morde:openmausbot-selection:v1:${userID}:${botID ?? 'default'}`;
}

function readSelectedID(key: string) {
  try { return localStorage.getItem(key) ?? ''; } catch { return ''; }
}

function saveSelectedID(key: string, value: string) {
  try { if (value) localStorage.setItem(key, value); else localStorage.removeItem(key); } catch { /* Keep the current view usable without local storage. */ }
}

function messageText(message: { text?: string; content?: unknown }) {
  if (typeof message.text === 'string') return message.text;
  const content = message.content;
  if (typeof content === 'string') return content;
  if (Array.isArray(content)) {
    const parts = content.flatMap((part) => {
      if (!part || typeof part !== 'object' || Array.isArray(part)) return [];
      const record = part as Record<string, unknown>;
      return typeof record.text === 'string' ? [record.text] : [];
    });
    if (parts.length) return parts.join('\n');
  }
  return '';
}

function deliveryLabel(state: OpenMausBotDeliveryState | OpenMausBotOutboxEntry['state']) {
  switch (state) {
    case 'sending': return '发送中或待核对';
    case 'accepted': return '已提交';
    case 'queued': return '排队中';
    case 'unknown': return '结果待核对';
    case 'queue_full': return '未受理，可手动重试';
    case 'rejected': return '未受理';
    default: return '等待发送';
  }
}

function safeMessageTimestamp(message: { at?: unknown }) {
  const value = message.at;
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  if (typeof value === 'string') {
    const parsed = Date.parse(value);
    if (Number.isFinite(parsed)) return parsed;
  }
  return 0;
}

function isDefiniteRefusal(error: unknown) {
  return error instanceof ApiError && error.status >= 400 && error.status < 500 && error.status !== 408 && error.status !== 429;
}

function safeActionFailureMessage(error: unknown, action: string) {
  const label = action.endsWith('Bot') ? `${action} ` : action;
  if (error instanceof ApiError) {
    if (error.status === 401) return `${label}失败：登录状态已失效，请重新登录后重试。`;
    if (error.status === 403) return `${label}失败：当前账号没有执行权限，请检查 Bot 或资源权限。`;
    if (error.status === 404) return `${label}失败：目标已不存在，请刷新列表后重新选择。`;
    if (error.status === 409) return `${label}失败：状态已变化，系统正在重新读取。请核对当前状态后再操作。`;
    if (error.status === 413) return `${label}失败：内容过大，请缩短后重试。`;
    if (error.status === 429) return `${label}失败：请求过于频繁，请稍后重试。`;
    if (error.status >= 500) return `${label}失败：结果暂未确认，系统正在重新读取当前状态。核对前请勿重复提交。`;
    if (error.status >= 400) return `${label}失败：请检查填写内容或权限后重试。`;
  }
  return `${label}失败：结果暂未确认，系统正在重新读取当前状态。核对前请勿重复提交。`;
}

function safeMessageFailureMessage(error: unknown, definitelyRefused: boolean) {
  if (!definitelyRefused) {
    if (error instanceof ApiError && (error.status === 502 || error.status === 503)) {
      return '消息服务暂时不可用，尚未确认是否收到。恢复后请先核对会话，必要时用原消息重试。';
    }
    return '消息结果尚未确认。请核对当前会话；如仍需尝试，使用“用原消息重试”，系统会沿用原消息编号。';
  }
  if (error instanceof ApiError) {
    if (error.status === 401) return '消息未受理：登录状态已失效。重新登录后请重新输入并发送。';
    if (error.status === 403) return '消息未受理：当前账号无权发送到此会话。请检查 Bot 权限后重新输入发送。';
    if (error.status === 404) return '消息未受理：Bot 或会话已不存在。刷新后选择有效会话，再重新输入发送。';
    if (error.status === 409) return '消息未受理：消息编号或状态发生冲突。请重新输入内容发送，系统会使用新的消息编号。';
    if (error.status === 413) return '消息未受理：内容过长。请缩短后重新输入发送。';
    if (error.status === 400 || error.status === 422) return '消息未受理：内容不符合服务端要求。请检查后重新输入发送。';
  }
  return '消息未受理：服务端拒绝了这条消息。请检查内容后重新输入发送。';
}

function safeReadFailureMessage(error: unknown, subject: string) {
  if (error instanceof ApiError && error.status === 401) return `登录状态已失效，无法${subject}。请重新登录后重试。`;
  if (error instanceof ApiError && error.status === 403) return `当前账号没有权限${subject}。请检查账号权限后重试。`;
  if (error instanceof ApiError && error.status === 404) return `${subject}失败：对应的会话或记录已不存在。`;
  return `暂时无法${subject}；已载入的对话保持不变，点击“查看更早的消息”可重试。`;
}

function safeCollectionReadFailureMessage(error: unknown, subject: string, hasData = false) {
  const label = subject === 'Bot 列表' ? ' Bot 列表' : subject;
  if (error instanceof ApiError) {
    if (error.status === 401) return '无法读取' + label + '：登录已失效，请重新登录。';
    if (error.status === 403) return '无法读取' + label + '：当前账号无权访问，请联系管理员。';
    if (error.code === 'unsupported' || error.status === 404 || error.status === 501) {
      return '当前服务版本暂不支持读取' + label + '，请联系管理员确认。';
    }
    if (error.status >= 500) return hasData
      ? `${subject}刷新失败，仍显示上次成功读取的数据，可能已过期。服务暂不可用。`
      : '无法读取' + label + '：服务暂不可用。';
    if (error.code === 'network_error' || error.status === 0) return hasData
      ? `${subject}刷新失败，仍显示上次成功读取的数据，可能已过期。网络连接中断，请检查网络。`
      : '无法读取' + label + '：网络连接中断，请检查网络。';
  }
  if (error instanceof TypeError) return hasData
    ? `${subject}刷新失败，仍显示上次成功读取的数据，可能已过期。网络连接中断，请检查网络。`
    : '无法读取' + label + '：网络连接中断，请检查网络。';
  return hasData
    ? `${subject}刷新失败，仍显示上次成功读取的数据，可能已过期。`
    : '无法读取' + label + '：服务暂不可用。';
}

function canRetryCollectionRead(error: unknown) {
  return !(error instanceof ApiError && (error.code === 'unsupported' || error.status === 401 || error.status === 403 || error.status === 404 || error.status === 501));
}

function collectionAccessDenied(error: unknown) {
  return error instanceof ApiError && (error.status === 401 || error.status === 403);
}

function botQueryKey(userID: string) { return ['openmausbot-bots', userID] as const; }
function conversationQueryKey(userID: string, botID: string) { return ['openmausbot-conversations', userID, botID] as const; }
function outboxQueryKey(scope: string) { return ['openmausbot-message-outbox', scope] as const; }

function sameOutboxMessage(left: OpenMausBotOutboxEntry, right: OpenMausBotOutboxEntry) {
  return left.botID === right.botID && left.conversationID === right.conversationID && left.clientMessageID === right.clientMessageID;
}

function StopOpenMausBotMessage(props: { userID: string; botID: string; conversationID: string; clientMessageID: string }) {
  const client = useQueryClient();
  const [message, setMessage] = useState('');
  const [actionLocked, setActionLocked] = useState(false);
  const mutation = useMutation({
    mutationFn: stopOpenMausBotMessage,
    retry: false,
    networkMode: 'always',
    onSettled: () => Promise.all([
      client.invalidateQueries({ queryKey: messageQueryKey(props.userID, props.botID, props.conversationID) }),
      client.invalidateQueries({ queryKey: ['openmausbot-pending', props.userID] }),
      client.invalidateQueries({ queryKey: ['openmausbot-task-feed', props.userID] }),
    ]),
    onSuccess: async (receipt) => {
      setActionLocked(true);
      setMessage(receipt.state === 'unknown' ? '停止结果待核对，正在刷新会话。'
        : receipt.state === 'already_stopped' ? '上游已确认该任务停止，正在同步会话。'
          : '已请求停止，正在等待上游状态确认。');
    },
    onError: async () => {
      setActionLocked(true);
      setMessage('停止结果暂不确定，正在重新读取会话。');
    },
  });
  return <div className="omb-stop-action">
    <button type="button" className="button button-secondary button-small" disabled={mutation.isPending || actionLocked}
      onClick={() => mutation.mutate({ botID: props.botID, conversationID: props.conversationID, clientMessageID: props.clientMessageID })}>
      {mutation.isPending ? '正在请求停止…' : '停止此任务'}
    </button>
    {message && <p role="status">{message}</p>}
  </div>;
}

type ResourcePermission = components['schemas']['OpenMausBotResourcePermission'];
type ResourceGrant = components['schemas']['OpenMausBotResourceGrant'];
type ResourceGrantTarget = {
  key: string;
  hostID: string;
  workspaceID: string;
  label: string;
  available: boolean;
};

const resourcePermissionOptions: Array<{ value: ResourcePermission; label: string }> = [
  { value: 'read', label: '读取' },
  { value: 'write', label: '写入' },
  { value: 'terminal', label: '终端' },
  { value: 'ui', label: '界面操作' },
];

function resourceGrantTargetKey(hostID: string, workspaceID: string) {
  return JSON.stringify([hostID, workspaceID]);
}

function samePermissions(left: ResourcePermission[], right: ResourcePermission[]) {
  return left.length === right.length && left.every((permission) => right.includes(permission));
}

function OpenMausBotResourcePolicy(props: { userID: string; botID: string }) {
  const client = useQueryClient();
  const queryKey = ['openmausbot-resource-grants', props.userID, props.botID] as const;
  const grants = useQuery({
    queryKey,
    queryFn: async () => unwrapApiResponse(await api.GET('/api/bots/{id}/resource-grants', { params: { path: { id: props.botID } } })),
    enabled: Boolean(props.userID && props.botID),
    retry: false,
  });
  const hosts = useQuery({
    queryKey: ['hosts'],
    queryFn: portalApi.hosts,
    enabled: Boolean(props.userID && props.botID),
    retry: false,
  });
  const targets = useMemo(() => {
    if (collectionAccessDenied(grants.error)) return [];
    const currentGrants = grants.data?.items.filter(item => item.bot_id === props.botID) ?? [];
    const grantByKey = new Map(currentGrants.map((grant) => [resourceGrantTargetKey(grant.host_id, grant.workspace_id), grant]));
    const result: Array<ResourceGrantTarget & { grant?: ResourceGrant }> = [];
    const seen = new Set<string>();
    for (const host of collectionAccessDenied(hosts.error) ? [] : hosts.data?.items ?? []) {
      for (const binding of host.workspaces ?? []) {
        if (binding.state !== 'active' || binding.workspace.state !== 'ready') continue;
        const key = resourceGrantTargetKey(host.id, binding.workspace.id);
        seen.add(key);
        result.push({ key, hostID: host.id, workspaceID: binding.workspace.id,
          label: `${host.name} · ${binding.workspace.name}`, available: true, grant: grantByKey.get(key) });
      }
    }
    for (const grant of currentGrants) {
      const key = resourceGrantTargetKey(grant.host_id, grant.workspace_id);
      if (hosts.isPending || seen.has(key) || grant.revoked_at || !grant.permissions.length) continue;
      result.push({ key, hostID: grant.host_id, workspaceID: grant.workspace_id,
        label: `Host ${grant.host_id} · Workspace ${grant.workspace_id}（仅可撤销）`, available: false, grant });
    }
    return result;
  }, [grants.data?.items, grants.error, hosts.data?.items, hosts.error, hosts.isPending, props.botID]);
  const [targetOverrideKey, setTargetOverrideKey] = useState('');
  const defaultTarget = targets.find((target) => target.available) ??
    targets.find((target) => target.grant && !target.grant.revoked_at && target.grant.permissions.length > 0);
  const selectedTargetKey = targets.some((target) => target.key === targetOverrideKey) ? targetOverrideKey : defaultTarget?.key ?? '';
  const selectedTarget = targets.find((target) => target.key === selectedTargetKey);
  const selectedGrant = selectedTarget?.grant;
  const activeGrant = selectedGrant && !selectedGrant.revoked_at && selectedGrant.permissions.length ? selectedGrant : undefined;
  const [permissionDraft, setPermissionDraft] = useState<{ targetKey: string; permissions: ResourcePermission[] }>({ targetKey: '', permissions: [] });
  const draftPermissions = permissionDraft.targetKey === selectedTargetKey ? permissionDraft.permissions : activeGrant?.permissions ?? [];
  const [notice, setNotice] = useState('');

  const saveGrant = useMutation({
    mutationFn: async (input: { target: ResourceGrantTarget; permissions: ResourcePermission[]; expectedVersion: number }) => unwrapApiResponse(await api.PUT(
      '/api/bots/{id}/resource-grants/{host_id}/{workspace_id}', {
        params: { path: { id: props.botID, host_id: input.target.hostID, workspace_id: input.target.workspaceID } },
        body: { permissions: input.permissions, expected_version: input.expectedVersion },
      })),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey });
      setPermissionDraft({ targetKey: '', permissions: [] });
      setNotice('授权已保存。');
    },
    onError: async (error) => {
      setNotice(error instanceof ApiError && error.status === 409
        ? '授权状态已变化，正在重新读取。请核对当前权限后再操作。'
        : safeActionFailureMessage(error, '保存授权'));
      if (error instanceof ApiError && error.status === 409) {
        setPermissionDraft({ targetKey: '', permissions: [] });
      }
      await client.invalidateQueries({ queryKey });
    },
  });
  const revokeGrant = useMutation({
    mutationFn: async (input: { target: ResourceGrantTarget; grant: ResourceGrant }) => unwrapApiResponse(await api.DELETE(
      '/api/bots/{id}/resource-grants/{host_id}/{workspace_id}', {
        params: { path: { id: props.botID, host_id: input.target.hostID, workspace_id: input.target.workspaceID },
          query: { expected_version: input.grant.version } },
      })),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey });
      setPermissionDraft({ targetKey: '', permissions: [] });
      setNotice('授权已撤销。');
    },
    onError: async (error) => {
      setNotice(error instanceof ApiError && error.status === 409
        ? '授权状态已变化，正在重新读取。请核对当前权限后再操作。'
        : safeActionFailureMessage(error, '撤销授权'));
      if (error instanceof ApiError && error.status === 409) {
        setPermissionDraft({ targetKey: '', permissions: [] });
      }
      await client.invalidateQueries({ queryKey });
    },
  });
  const saving = saveGrant.isPending || revokeGrant.isPending;
  const draftIsUnchanged = samePermissions(draftPermissions, activeGrant?.permissions ?? []);
  const canSave = Boolean(grants.isSuccess && hosts.isSuccess && selectedTarget?.available && draftPermissions.length === 1 && draftPermissions[0] === 'read' && !draftIsUnchanged && !saving);

  return <section className="omb-resource-policy" aria-labelledby="omb-resource-policy-title">
    <div className="omb-resource-policy-heading"><h3 id="omb-resource-policy-title">资源访问权限</h3>
      <span className={activeGrant ? 'is-granted' : ''}>{grants.isPending ? '读取中' : grants.isError ? '状态未知' : activeGrant ? '已授权' : '未授权'}</span></div>
    <p className="omb-resource-policy-note">默认无权限。当前只支持读取。写入、终端和界面操作暂不可授权。</p>
    {grants.isPending && <p className="muted" role="status">正在读取资源授权…</p>}
    {grants.isError && <p className="omb-dialog-error" role="alert">{collectionAccessDenied(grants.error) ? '当前账号无法访问资源授权。' : <>资源授权读取失败。<button type="button" className="omb-inline-action" onClick={() => void grants.refetch()}>重试</button></>}</p>}
    {hosts.isPending && <p className="muted" role="status">正在读取可授权资源…</p>}
    {hosts.isError && <p className="omb-dialog-error" role="alert">Host / Workspace 列表读取失败，现有授权仍可撤销。<button type="button" className="omb-inline-action" onClick={() => void hosts.refetch()}>重试</button></p>}
    {hosts.isSuccess && grants.isSuccess && !targets.length && <p className="omb-resource-hint">没有可授权的 Host / Workspace。<Link to="/hosts">管理资源</Link></p>}
    <label className="omb-resource-target"><span>Host / Workspace</span>
      <select aria-label="Bot 可访问资源" value={selectedTargetKey} disabled={targets.length === 0}
        onChange={(event) => { setTargetOverrideKey(event.currentTarget.value); setNotice(''); }}>
        {!targets.length && <option value="">暂无可用资源</option>}
        {targets.map((target) => <option value={target.key} key={target.key}>{target.label}</option>)}
      </select>
    </label>
    {selectedTarget && <>
      {activeGrant?.permissions.some((permission) => permission !== 'read') && <p className="omb-resource-warning">已有策略包含当前未开放的权限。如需更改，请先撤销，再单独授予读取权限。</p>}
      {!selectedTarget.available && <p className="omb-resource-warning" role="status">此资源当前不可选择；只能撤销已有授权。</p>}
      <div className="omb-resource-permissions" role="group" aria-label="资源权限">
        {resourcePermissionOptions.map((permission) => <label className="omb-resource-permission" key={permission.value}>
          <input type="checkbox" checked={draftPermissions.includes(permission.value)} disabled={!selectedTarget.available || saving || !grants.isSuccess || !hosts.isSuccess || permission.value !== 'read'}
            onChange={(event) => {
              const checked = event.currentTarget.checked;
              const currentPermissions = permissionDraft.targetKey === selectedTargetKey
                ? permissionDraft.permissions : activeGrant?.permissions ?? [];
              setPermissionDraft({ targetKey: selectedTargetKey, permissions: checked
                ? [...currentPermissions, permission.value] : currentPermissions.filter((item) => item !== permission.value) });
              setNotice('');
            }} />{permission.label}
        </label>)}
      </div>
      <div className="omb-resource-actions">
        {activeGrant && <button type="button" className="button button-secondary button-small" disabled={!grants.isSuccess || saving}
          onClick={() => revokeGrant.mutate({ target: selectedTarget, grant: activeGrant })}>撤销授权</button>}
        <button type="button" className="button button-primary button-small" disabled={!canSave}
        onClick={() => selectedTarget && saveGrant.mutate({ target: selectedTarget, permissions: draftPermissions, expectedVersion: selectedGrant?.version ?? 0 })}>保存授权</button>
      </div>
      {activeGrant && !draftPermissions.length && <p className="omb-resource-hint">清空权限后，请使用“撤销授权”移除当前授权。</p>}
    </>}
    {notice && <p className={notice.includes('失败') ? 'omb-dialog-error' : 'omb-resource-hint'} role={notice.includes('失败') ? 'alert' : 'status'}>{notice}</p>}
  </section>;
}

export function BotAssistant() {
  const { user } = useAuth();
  const { notify } = useToast();
  const client = useQueryClient();
  const location = useLocation();
  const navigate = useNavigate();
  const userID = user?.id ?? '';
  const directory = new URLSearchParams(location.search).get('view') === 'bots';
  const [filesDialog, setFilesDialog] = useState<{ key: string; file?: WorkspaceReference } | null>(null);
  const [workspaceTab, setWorkspaceTab] = useState<'任务' | '文件' | '电脑'>('任务');
  const [rename, setRename] = useState<{ key: string; title: string } | null>(null);
  const linkedBotID = new URLSearchParams(location.search).get('bot') ?? '';
  const linkedConversationIDFromSearch = new URLSearchParams(location.search).get('conversation') ?? '';
  const linkedRequestID = new URLSearchParams(location.search).get('request') ?? '';
  const taskDeepLink = linkedBotID && linkedConversationIDFromSearch ? `${userID}:${linkedBotID}:${linkedConversationIDFromSearch}:${linkedRequestID}` : '';
  const handledTaskDeepLink = useRef('');
  const routeSelection = assistantRouteSelection(location.state);
  const scope = useMemo(() => userID ? openMausBotOutboxScope(userID) : '', [userID]);
  const bots = useQuery({ queryKey: botQueryKey(userID), queryFn: listOpenMausBots, enabled: Boolean(userID), retry: false });
  const [botSelection, setBotSelection] = useState({ userID: '', id: '' });
  const [conversationSelection, setConversationSelection] = useState({ userID: '', botID: '', id: '' });
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [taskPanelOpen, setTaskPanelOpen] = useState(() => typeof window === 'undefined' || window.innerWidth > 980);
  const [conversationSearch, setConversationSearch] = useState('');
  const [messageSearch, setMessageSearch] = useState({ key: '', text: '' });
  const menu = useRef<HTMLDetailsElement>(null);
  const closeMenu = () => {
    if (menu.current) {
      menu.current.open = false;
      menu.current.querySelector('summary')?.focus();
    }
  };
  const [botMenuOpen, setBotMenuOpen] = useState(false);
  const botID = useMemo(() => {
    const items = bots.data?.items ?? [];
    if (!userID || !bots.data || collectionAccessDenied(bots.error)) return '';
    const isAvailable = (id: string) => items.some((item) => item.id === id);
    if (taskDeepLink && isAvailable(linkedBotID)) return linkedBotID;
    if (routeSelection?.userID === userID && isAvailable(routeSelection.botID)) return routeSelection.botID;
    if (botSelection.userID === userID && isAvailable(botSelection.id)) return botSelection.id;
    const storedBotID = readSelectedID(selectedStorageKey(userID));
    return isAvailable(storedBotID) ? storedBotID : items[0]?.id ?? '';
  }, [botSelection, bots.data, bots.error, linkedBotID, routeSelection, taskDeepLink, userID]);
  const setBotID = useCallback((id: string) => {
    navigate({ pathname: location.pathname, search: location.search, hash: location.hash }, {
      replace: true, state: withAssistantRouteSelection(location.state),
    });
    setBotSelection({ userID, id });
    setConversationSearch('');
    setMessageSearch({ key: '', text: '' });
    setRename(null);
  }, [location.hash, location.pathname, location.search, location.state, navigate, userID]);
  const setConversationID = useCallback((id: string) => {
    navigate({ pathname: location.pathname, search: location.search, hash: location.hash }, {
      replace: true, state: withAssistantRouteSelection(location.state),
    });
    setConversationSelection({ userID, botID, id });
    setMessageSearch({ key: '', text: '' });
    setRename(null);
  }, [botID, location.hash, location.pathname, location.search, location.state, navigate, userID]);
  const localDrafts = useState<Record<string, ConversationDraft>>({});
  const [drafts, setDrafts] = useContext(ConversationDraftContext) ?? localDrafts;
  const [outboxActionIssue, setOutboxActionIssue] = useState<{ scope: string; message: string } | null>(null);
  const [pendingDrafts, setPendingDrafts] = useState<Set<ConversationDraft>>(() => new Set());
  const [streamStatus, setStreamStatus] = useState<{ key: string; state: ConversationStreamState }>({ key: '', state: 'connecting' });
  const [createBotDialogOpen, setCreateBotDialogOpen] = useState(false);
  const [botSettingsOpen, setBotSettingsOpen] = useState(false);
  const [createBotName, setCreateBotName] = useState('');
  const [createBotDescription, setCreateBotDescription] = useState('');
  const [settingsName, setSettingsName] = useState('');
  const [settingsDescription, setSettingsDescription] = useState('');
  const [settingsModelID, setSettingsModelID] = useState('');
  const [settingsModelTouched, setSettingsModelTouched] = useState(false);
  const [settingsModelError, setSettingsModelError] = useState('');
  const [conversationTitle, setConversationTitle] = useState('新会话');
  const [olderPageErrorState, setOlderPageErrorState] = useState<{ conversationKey: string; message: string } | null>(null);
  useEffect(() => {
    let wide = window.innerWidth > 980;
    const resize = () => {
      if (window.innerWidth > 720) setSidebarOpen(false);
      const next = window.innerWidth > 980;
      if (wide !== next) setTaskPanelOpen(next);
      wide = next;
    };
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, []);
  const messageView = useRef<HTMLDivElement>(null);
  const activeConversationKeyRef = useRef('');
  const olderPageScrollRef = useRef<{ conversationKey: string; pageCount: number; scrollTop: number; scrollHeight: number } | null>(null);
  const followConversationTailRef = useRef(true);
  const messageScrollStateRef = useRef({ conversationKey: '', pageCount: 0, messageCount: 0, lastMessageID: '' });
  const textarea = useRef<HTMLTextAreaElement>(null);
  const activeAccount = useRef<{ scope: string } | null>(null);
  const submittingDrafts = useRef(new Set<ConversationDraft>());

  useLayoutEffect(() => {
    if (!scope) return undefined;
    const account = { scope };
    activeAccount.current = account;
    return () => { if (activeAccount.current === account) activeAccount.current = null; };
  }, [scope]);

  const botSettingsSummary = useQuery({
    queryKey: ['openmausbot-settings-summary', userID, botID],
    queryFn: () => getOpenMausBotSettingsSummary(botID),
    enabled: Boolean(userID && botID), retry: false,
  });
  const availableModels = useQuery({
    queryKey: ['available-models', userID], queryFn: portalApi.availableModels,
    enabled: Boolean(userID && (botID || createBotDialogOpen)), retry: false,
  });
  const selectableModels = availableModels.data?.items.filter((model) => model.capabilities.text) ?? [];
  const composerModelID = botSettingsSummary.data?.bot_id === botID ? botSettingsSummary.data.model_id ?? '' : '';
  const composerModelKnown = selectableModels.some((model) => model.id === composerModelID);

  const bot = bots.data?.items.find((item) => item.id === botID);
  const conversations = useQuery({
    queryKey: conversationQueryKey(userID, botID),
    queryFn: () => listOpenMausBotConversations(botID),
    enabled: Boolean(userID && botID), retry: false,
  });
  const botsAccessDenied = collectionAccessDenied(bots.error);
  const conversationsAccessDenied = collectionAccessDenied(conversations.error);
  const conversationID = useMemo(() => {
    const items = conversations.data?.items.filter((item) => item.bot_id === botID) ?? [];
    if (!userID || !botID || !conversations.data || conversationsAccessDenied) return '';
    const isAvailable = (id: string) => items.some((item) => item.id === id);
    const linkedConversationID = taskDeepLink && linkedBotID === botID ? linkedConversationIDFromSearch : '';
    if (isAvailable(linkedConversationID)) return linkedConversationID;
    if (routeSelection?.userID === userID && routeSelection.botID === botID && isAvailable(routeSelection.conversationID)) {
      return routeSelection.conversationID;
    }
    if (conversationSelection.userID === userID && conversationSelection.botID === botID && isAvailable(conversationSelection.id)) {
      return conversationSelection.id;
    }
    const storedConversationID = readSelectedID(selectedStorageKey(userID, botID));
    return isAvailable(storedConversationID) ? storedConversationID : items[0]?.id ?? '';
  }, [botID, conversationSelection, conversations.data, conversationsAccessDenied, linkedBotID, linkedConversationIDFromSearch, routeSelection, taskDeepLink, userID]);
  const activeConversationKey = JSON.stringify([scope, botID, conversationID]);
  const olderPageError = olderPageErrorState?.conversationKey === activeConversationKey ? olderPageErrorState.message : null;
  useLayoutEffect(() => { activeConversationKeyRef.current = activeConversationKey; }, [activeConversationKey]);
  const streamKey = activeConversationKey;
  const streamState = streamStatus.key === streamKey ? streamStatus.state : 'connecting';
  const settingsModelValue = settingsModelTouched ? settingsModelID : botSettingsSummary.data?.model_id ?? '';
  const selectedConversation = conversations.data?.items.find((item) => item.id === conversationID && item.bot_id === botID);
  const localLayout = useConversationLayout(scope, botID);
  const preferenceKey = ['openmausbot-conversation-preferences', scope, botID] as const;
  const preferences = useQuery({
    queryKey: preferenceKey, queryFn: () => listConversationPreferences(botID),
    enabled: Boolean(scope && botID && !directory && !conversationsAccessDenied), retry: false,
    refetchInterval: 30000, refetchOnWindowFocus: 'always',
  });
  const marks = new Map(localLayout.marks);
  for (const item of preferences.data?.items ?? []) {
    if (item.mark === 'none') marks.delete(item.conversation_id);
    else marks.set(item.conversation_id, item.mark);
  }
  const layout = { ...localLayout, marks };
  const [teamKey, setTeamKey] = useState('');
  const [delegateDraft, setDelegateDraft] = useState<{ key: string; draft: ConversationDraft } | null>(null);
  const [archiveKey, setArchiveKey] = useState('');
  const [forkIssue, setForkIssue] = useState<{ key: string; message: string } | null>(null);
  const cursors = useRef(new Map<string, string>());
  const readingPositions = useRef(new Map<string, number>());
  const mark = layout.marks.get(conversationID);
  const searchOpen = messageSearch.key === activeConversationKey && !!selectedConversation;
  const needle = searchOpen ? messageSearch.text.trim().toLocaleLowerCase() : '';
  const visibleConversations = (botsAccessDenied || conversationsAccessDenied ? [] : conversations.data?.items ?? []).filter((item) =>
    item.bot_id === botID && (layout.marks.get(item.id) === 'archived') === layout.archived &&
    item.title.toLocaleLowerCase().includes(conversationSearch.trim().toLocaleLowerCase()))
    .sort((a, b) => Number(layout.marks.get(b.id) === 'pinned') - Number(layout.marks.get(a.id) === 'pinned'));
  const draftKey = scope && bot && selectedConversation ? JSON.stringify([scope, botID, conversationID]) : '';
  const currentDraft: (ConversationDraft & { workspace_file?: WorkspaceReference }) | undefined = draftKey ? drafts[draftKey] : undefined;
  const selectFile = (file?: WorkspaceReference) => {
    if (!draftKey) return;
    setDrafts(current => ({ ...current, [draftKey]: { text: current[draftKey]?.text ?? '', workspace_file: file } }));
    setFilesDialog(null);
  };
  const content = currentDraft?.text ?? '';

  const closeFocusedRequest = useCallback(() => {
    const selection = routeSelection ? { userID: routeSelection.userID, botID: routeSelection.botID, conversationID: routeSelection.conversationID } : undefined;
    navigate({ pathname: location.pathname, search: location.search, hash: location.hash }, {
      replace: true, state: withAssistantRouteSelection(location.state, selection),
    });
  }, [location.hash, location.pathname, location.search, location.state, navigate, routeSelection]);

  useEffect(() => {
    if (!taskDeepLink) { handledTaskDeepLink.current = ''; return; }
    if (!bots.data || botsAccessDenied || handledTaskDeepLink.current === taskDeepLink) return;
    let nextSelection: AssistantRouteSelection | undefined;
    if (!bots.data.items.some((item) => item.id === linkedBotID)) {
      handledTaskDeepLink.current = taskDeepLink;
    } else if (conversationsAccessDenied) {
      handledTaskDeepLink.current = taskDeepLink;
    } else if (!conversations.data) {
      return;
    } else {
      const linkedConversation = conversations.data.items.find((item) => item.id === linkedConversationIDFromSearch && item.bot_id === linkedBotID);
      if (linkedConversation) {
        nextSelection = { userID, botID: linkedBotID, conversationID: linkedConversation.id,
          ...(linkedRequestID ? { requestID: linkedRequestID } : {}) };
      }
      handledTaskDeepLink.current = taskDeepLink;
    }
    if (!nextSelection) notify('无法打开关联对话。请检查当前账号和会话访问权限。', 'error');
    const search = new URLSearchParams(location.search);
    search.delete('bot');
    search.delete('conversation');
    search.delete('request');
    navigate({ pathname: location.pathname, search: search.size ? `?${search.toString()}` : '', hash: location.hash }, {
      replace: true, state: withAssistantRouteSelection(location.state, nextSelection),
    });
  }, [bots.data, botsAccessDenied, conversations.data, conversationsAccessDenied, notify, linkedBotID, linkedConversationIDFromSearch, linkedRequestID, location.hash, location.pathname, location.search, location.state, navigate, taskDeepLink, userID]);

  useEffect(() => { if (userID && bot) saveSelectedID(selectedStorageKey(userID), bot.id); }, [bot, userID]);
  useEffect(() => {
    if (userID && botID && selectedConversation) saveSelectedID(selectedStorageKey(userID, botID), selectedConversation.id);
  }, [botID, selectedConversation, userID]);

  const messages = useInfiniteQuery({
    queryKey: messageQueryKey(userID, botID, conversationID),
    initialPageParam: '' as string,
    queryFn: ({ pageParam }) => listOpenMausBotMessages({ botID, conversationID, limit: 100, before: pageParam || undefined }),
    enabled: Boolean(userID && botID && conversationID), retry: false,
    getNextPageParam: (page) => page.has_more ? page.items[0]?.id : undefined,
  });

  const messagesDenied = collectionAccessDenied(messages.error);
  const outbox = useQuery({
    queryKey: outboxQueryKey(scope), queryFn: () => openMausBotMessageOutbox.read(scope),
    enabled: Boolean(scope), retry: false,
    refetchInterval: query => query.state.status === 'success' ? nextOutboxRecovery(query.state.data) : false,
  });
  const outboxActionIssueMessage = outboxActionIssue?.scope === scope ? outboxActionIssue.message : '';
  const outboxUnavailable = !outbox.isSuccess || outbox.isError || Boolean(outboxActionIssueMessage);
  const refreshOutbox = async () => {
    const result = await outbox.refetch();
    if (result.isSuccess) setOutboxActionIssue((current) => current?.scope === scope ? null : current);
  };

  const currentBotOutbox = (outbox.data ?? []).filter((item) => item.botID === botID && item.conversationID === conversationID);
  const loadedMessages = useMemo(() => {
    const pages = messages.data?.pages ?? [];
    return pages.flatMap((page) => page.items).filter((item, index, all) => all.findIndex((candidate) => candidate.id === item.id) === index);
  }, [messages.data]);
  const deliveries = useMemo(() => {
    const map = new Map<string, OpenMausBotMessageDelivery>();
    for (const page of messages.data?.pages ?? []) {
      for (const delivery of page.deliveries) map.set(delivery.client_message_id, delivery);
    }
    return map;
  }, [messages.data]);
  const submittedText = useMemo(() => {
    const texts = new Map<string, string | null>();
    for (const message of loadedMessages) {
      if (message.role !== 'user' || !message.client_message_id) continue;
      texts.set(message.client_message_id, message.text_truncated ? null : fileMessageIdentity(messageText(message), message.workspace_file));
    }
    return texts;
  }, [loadedMessages]);
  const visibleMessages = useMemo<DisplayMessage[]>(() => {
    const localIDs = new Set<string>();
    const local = currentBotOutbox.filter((item) => {
      if (localIDs.has(item.clientMessageID) || submittedText.get(item.clientMessageID) === fileMessageIdentity(item.text, item.workspace_file)) return false;
      localIDs.add(item.clientMessageID);
      return true;
    }).map((item): DisplayMessage => {
      const original = submittedText.get(item.clientMessageID);
      const state = original === null ? 'unknown' : original !== undefined ? 'rejected'
        : item.state === 'rejected' ? item.state : deliveries.get(item.clientMessageID)?.state ?? item.state;
      const error = original === null ? '原消息正文不完整，无法核对本地内容。请先检查原会话。'
        : original !== undefined ? '消息编号相同但内容不同。已保留本地内容，请核对原消息后再决定是否另发。'
          : state === item.state ? item.error : undefined;
      return {
        id: item.clientMessageID, at: item.createdAt, role: 'user', kind: 'text', text: item.text, workspace_file: item.workspace_file,
        client_message_id: original === undefined ? item.clientMessageID : undefined,
        delivery_state: state, outbox: { ...item, state, error },
      };
    });
    // Bot activity is task state, not conversation content; the task list owns it.
    const upstream: DisplayMessage[] = loadedMessages.filter((item) => {
      const requestID = (item as DisplayMessage).card?.requestId;
      const isRequestCard = typeof requestID === 'string' && requestID.trim().length > 0;
      return !executionRecordKinds.has(item.kind) && !isRequestCard;
    }).map((item) => ({ ...item }));
    return [...upstream, ...local].sort((left, right) => safeMessageTimestamp(left) - safeMessageTimestamp(right));
  }, [currentBotOutbox, deliveries, loadedMessages, submittedText]);
  const messagePageCount = messages.data?.pages.length ?? 0;
  const lastVisibleMessageID = visibleMessages[visibleMessages.length - 1]?.id ?? '';

  useEffect(() => {
    if (!scope || !botID || !conversationID || !loadedMessages.length || !outbox.data?.length) return;
    // A matching ID alone does not prove delivery of this exact draft.
    const delivered = (item: OpenMausBotOutboxEntry) => item.botID === botID &&
      item.conversationID === conversationID && submittedText.get(item.clientMessageID) === fileMessageIdentity(item.text, item.workspace_file);
    if (!outbox.data.some(delivered)) return;
    void openMausBotMessageOutbox.update(scope, (items) => items.filter((item) => !delivered(item)))
      .then(() => client.invalidateQueries({ queryKey: outboxQueryKey(scope) }))
      .catch(() => {
        if (activeAccount.current?.scope === scope) setOutboxActionIssue({ scope,
          message: '已收到消息，本地队列暂时无法清理。请重新读取，避免重复发送。' });
      });
  }, [botID, client, conversationID, loadedMessages, outbox.data, scope, submittedText]);

  useEffect(() => {
    if (directory || !botID || !conversationID || messagesDenied) return undefined;
    let cursor = cursors.current.get(streamKey) ?? '';
    let closed = false;
    const controller = new AbortController();
    const wait = (ms: number) => new Promise<void>((resolve) => window.setTimeout(resolve, ms));
    const run = async () => {
      while (!closed) {
        try {
          const response = await openOpenMausBotConversationEvents({ botID, conversationID, since: cursor, signal: controller.signal });
          if (closed) return;
          setStreamStatus({ key: streamKey, state: 'connected' });
          await consumeServerSentEvents(response, (rawEvent) => {
            if (closed) return;
            const event = readOpenMausBotStreamEvent(rawEvent);
            const data = event.dataValue;
            if (typeof data?.cursor === 'string') cursor = data.cursor;
            else if (event.id) cursor = event.id;
            if (cursor) cursors.current.set(streamKey, cursor);
            if (event.event === 'changed' || data?.resync === true) {
              void client.invalidateQueries({ queryKey: messageQueryKey(userID, botID, conversationID) });
              void client.invalidateQueries({ queryKey: conversationQueryKey(userID, botID) });
              void client.invalidateQueries({ queryKey: ['openmausbot-task-feed', userID] });
              void client.invalidateQueries({ queryKey: ['openmausbot-pending', userID] });
              void client.invalidateQueries({ queryKey: ['openmausbot-request', userID, botID, conversationID] });
            }
          }, controller.signal);
        } catch (error) {
          if (closed || controller.signal.aborted) return;
          if (!canRetryCollectionRead(error)) {
            setStreamStatus({ key: streamKey, state: 'unavailable' });
            void client.invalidateQueries({ queryKey: messageQueryKey(userID, botID, conversationID) });
            return;
          }
        }
        if (!closed) {
          setStreamStatus({ key: streamKey, state: 'reconnecting' });
          void client.invalidateQueries({ queryKey: messageQueryKey(userID, botID, conversationID) });
          void client.invalidateQueries({ queryKey: ['openmausbot-task-feed', userID] });
          await wait(1200);
        }
      }
    };
    void run();
    const disconnect = () => { closed = true; controller.abort(); };
    window.addEventListener('pagehide', disconnect);
    return () => { window.removeEventListener('pagehide', disconnect); disconnect(); };
  }, [botID, client, conversationID, directory, messagesDenied, streamKey, userID]);

  useLayoutEffect(() => {
    const element = messageView.current;
    if (!element) return;
    const previous = messageScrollStateRef.current;
    const next = { conversationKey: activeConversationKey, pageCount: messagePageCount,
      messageCount: visibleMessages.length, lastMessageID: lastVisibleMessageID };
    const olderPage = olderPageScrollRef.current;
    if (previous.conversationKey !== activeConversationKey) {
      olderPageScrollRef.current = null;
      const position = readingPositions.current.get(activeConversationKey);
      element.scrollTop = position ?? element.scrollHeight;
      followConversationTailRef.current = position === undefined;
    } else if (olderPage?.conversationKey === activeConversationKey && messagePageCount > olderPage.pageCount) {
      const addedHeight = element.scrollHeight - olderPage.scrollHeight;
      element.scrollTop = Math.max(0, olderPage.scrollTop + addedHeight);
      olderPageScrollRef.current = null;
    } else if ((visibleMessages.length > previous.messageCount || lastVisibleMessageID !== previous.lastMessageID) && followConversationTailRef.current) {
      element.scrollTop = element.scrollHeight;
    }
    messageScrollStateRef.current = next;
  }, [activeConversationKey, lastVisibleMessageID, messagePageCount, visibleMessages.length]);

  const handleMessageScroll = () => {
    const element = messageView.current;
    if (!element) return;
    followConversationTailRef.current = element.scrollHeight - element.scrollTop - element.clientHeight <= 80;
    if (followConversationTailRef.current) readingPositions.current.delete(activeConversationKey);
    else readingPositions.current.set(activeConversationKey, element.scrollTop);
    const olderPage = olderPageScrollRef.current;
    if (olderPage?.conversationKey === activeConversationKeyRef.current) olderPage.scrollTop = element.scrollTop;
  };

  const loadOlderMessages = () => {
    const element = messageView.current;
    if (!element || !activeConversationKey || !messages.hasNextPage || messages.isFetchingNextPage) return;
    const requestConversationKey = activeConversationKey;
    olderPageScrollRef.current = { conversationKey: requestConversationKey, pageCount: messagePageCount,
      scrollTop: element.scrollTop, scrollHeight: element.scrollHeight };
    setOlderPageErrorState(null);
    void messages.fetchNextPage().then((result) => {
      if (!result.isError) return;
      if (olderPageScrollRef.current?.conversationKey === requestConversationKey) olderPageScrollRef.current = null;
      if (activeConversationKeyRef.current === requestConversationKey) setOlderPageErrorState({
        conversationKey: requestConversationKey, message: safeReadFailureMessage(result.error, '读取更早的消息'),
      });
    }).catch((error: unknown) => {
      if (olderPageScrollRef.current?.conversationKey === requestConversationKey) olderPageScrollRef.current = null;
      if (activeConversationKeyRef.current === requestConversationKey) setOlderPageErrorState({
        conversationKey: requestConversationKey, message: safeReadFailureMessage(error, '读取更早的消息'),
      });
    });
  };

  const createBotMutation = useMutation({
    mutationFn: createOpenMausBot,
    onSuccess: async (created) => {
      await client.invalidateQueries({ queryKey: botQueryKey(userID) });
      setBotID(created.id);
      setConversationID('');
      setCreateBotDialogOpen(false);
      setCreateBotName('');
      setCreateBotDescription('');
    },
    onError: async () => { await client.invalidateQueries({ queryKey: botQueryKey(userID) }); },
  });
  const createBotOutcomeUnknown = createBotMutation.isError && !isDefiniteRefusal(createBotMutation.error);

  const needsCreationModel = !createBotOutcomeUnknown && (
    (availableModels.isSuccess && selectableModels.length === 0) ||
    (createBotMutation.error instanceof ApiError && createBotMutation.error.details?.reason === 'bot_text_model_required'));
  const checkingCreationModel = !createBotOutcomeUnknown && !availableModels.isSuccess;
  const updateBotMutation = useMutation({
    mutationFn: updateOpenMausBot,
    onSuccess: async (updated) => {
      await client.setQueryData<{ items: OpenMausBot[] }>(botQueryKey(userID), (current) => current && ({
        items: current.items.map((item) => item.id === updated.id ? updated : item),
      }));
      setBotSettingsOpen(false);
      notify('Bot 设置已保存。', 'success');
    },
    onError: async (error) => {
      notify(safeActionFailureMessage(error, '保存 Bot 设置'), 'error');
      await client.invalidateQueries({ queryKey: botQueryKey(userID) });
    },
  });

  // A readable model catalog alone does not authorize changing a Bot's binding.
  const capabilities = useQuery({
    queryKey: ['service-capabilities'], queryFn: portalApi.capabilities,
    enabled: Boolean(userID), staleTime: 300000, retry: false,
  });
  const canDelegate = capabilities.isSuccess && capabilities.data?.supported_features?.includes('openmausbot_delegation_write') === true;
  const savedParticipants = preferences.data?.items.find(item => item.conversation_id === conversationID)?.participant_bot_ids ?? [];
  const collaborators = canDelegate && preferences.isSuccess
    ? (bots.data?.items ?? []).filter(item => item.id !== botID && item.state === 'active' && savedParticipants.includes(item.id))
    : [];
  const modelWritable = capabilities.isSuccess && capabilities.data?.supported_features?.includes('openmausbot_model_write') === true;
  const updateBotModelMutation = useMutation({
    mutationFn: ({ id, modelID }: { id: string; modelID: string; surface: 'composer' | 'settings' }) =>
      updateOpenMausBotModel({ id, modelID }),
    onSettled: async (_result, _error, variables) => {
      await client.invalidateQueries({ queryKey: ['openmausbot-settings-summary', userID, variables.id] });
    },
  });
  const modelError = updateBotModelMutation.isError && updateBotModelMutation.variables.id === botID
    ? safeActionFailureMessage(updateBotModelMutation.error, '保存 Bot 模型') : '';
  const composerModelPendingForBot = updateBotModelMutation.isPending && updateBotModelMutation.variables?.id === botID;
  const composerModelSelectionDisabled = !modelWritable || !botID || !botSettingsSummary.isSuccess || !availableModels.isSuccess ||
    selectableModels.length === 0 || updateBotModelMutation.isPending;
  const composerDisplayedModelID = composerModelPendingForBot
    ? updateBotModelMutation.variables?.modelID ?? composerModelID
    : composerModelID;
  const composerModelStatus = composerModelPendingForBot ? '保存模型中…'
    : botSettingsSummary.isError ? 'Bot 模型不可用'
      : availableModels.isError ? '模型列表不可用'
        : availableModels.isSuccess && selectableModels.length === 0 ? '无已验证模型' : '';

  const createConversationMutation = useMutation({
    mutationFn: createOpenMausBotConversation,
    onSuccess: async (created, input) => {
      conversationCreateKeys.current.delete(JSON.stringify([scope, input.botID]));
      await client.invalidateQueries({ queryKey: conversationQueryKey(userID, input.botID) });
      if (created.bot_id !== input.botID || currentBotRef.current !== input.botID) return;
      layout.showArchive(false);
      setConversationSearch('');
      setConversationID(created.id);
      setConversationTitle('新会话');
    },
    onError: async (error, input) => {
      if (currentBotRef.current === input.botID) notify(safeActionFailureMessage(error, '新建会话'), 'error');
      await client.invalidateQueries({ queryKey: conversationQueryKey(userID, input.botID) });
    },
  });

  const renameConversationMutation = useMutation({
    mutationFn: updateOpenMausBotConversation,
    onSuccess: async (updated) => {
      await client.invalidateQueries({ queryKey: conversationQueryKey(userID, botID) });
      notify(`已将会话重命名为「${updated.title}」。`, 'success');
    },
    onError: async (error) => {
      notify(safeActionFailureMessage(error, '重命名会话'), 'error');
      await client.invalidateQueries({ queryKey: conversationQueryKey(userID, botID) });
    },
  });

  const sendOne = useCallback(async (entry: OpenMausBotOutboxEntry, account: { scope: string }) => {
    if (!scope || account.scope !== scope || activeAccount.current !== account) return;
    if (client.getQueryState(outboxQueryKey(scope))?.status !== 'success' || outboxActionIssue?.scope === scope) return;
    const entryConversationKey = JSON.stringify([scope, entry.botID, entry.conversationID]);
    const entryIsVisible = () => activeConversationKeyRef.current === entryConversationKey;
    const attemptID = newIdempotencyKey();
    const ownsAttempt = (item: OpenMausBotOutboxEntry) =>
      sameOutboxMessage(item, entry) && item.state === 'sending' && item.attemptID === attemptID;
    let eligible = false;
    try {
      await openMausBotMessageOutbox.update(scope, (items) => {
        const matches = items.filter((item) => sameOutboxMessage(item, entry));
        const saved = matches.length === 1 ? matches[0] : undefined;
        if (!saved || !['pending', 'unknown', 'queue_full'].includes(saved.state) || saved.idempotencyKey !== entry.idempotencyKey ||
          JSON.stringify(saved.delegated_bot_ids) !== JSON.stringify(entry.delegated_bot_ids) || fileMessageIdentity(saved.text, saved.workspace_file) !== fileMessageIdentity(entry.text, entry.workspace_file)) return items;
        eligible = true;
        return items.map((item) => item === saved ? { ...item, state: 'sending', attemptID, sendingAt: Date.now(), error: undefined } : item);
      });
    } catch {
      if (activeAccount.current === account) setOutboxActionIssue({ scope,
        message: '本地发送状态无法更新，本次没有发起发送。消息仍保留在队列中；重新读取后可用原消息编号重试。' });
      return;
    }
    await client.invalidateQueries({ queryKey: outboxQueryKey(scope) });
    if (!eligible) {
      if (activeAccount.current === account) notify('消息状态已变化，请核对后再操作。', 'info');
      return;
    }
    if (activeAccount.current !== account) return;
    try {
      let state: OpenMausBotOutboxEntry['state'] = 'unknown';
      let errorMessage: string | undefined;
      try {
        const receipt = await sendOpenMausBotMessage(entry);
        if (receipt?.client_message_id === entry.clientMessageID &&
          ['accepted', 'queued', 'unknown'].includes(receipt.state) && typeof receipt.queued === 'boolean' &&
          (receipt.state === 'queued') === receipt.queued) {
          state = receipt.state;
        }
        if (state === 'unknown') errorMessage = safeMessageFailureMessage(null, false);
      } catch (error) {
        const queueFull = isOpenMausBotQueueFullError(error);
        const refused = isDefiniteRefusal(error) && !queueFull;
        state = queueFull ? 'queue_full' : refused ? 'rejected' : 'unknown';
        errorMessage = queueFull
          ? '对话队列已满，服务端未受理此消息。队列空出后可手动重试，原消息编号和内容会保留。'
          : entry.workspace_file && refused && error instanceof ApiError && [400, 403, 409, 413].includes(error.status)
            ? '文件引用未受理，请检查读取权限、文件版本和大小后重新选择。'
            : safeMessageFailureMessage(error, refused);
      }
      // Another window can reconcile the transcript or reclaim a stale send.
      // The stable server key is shared, the local attempt identity is not.
      let applied = false;
      await openMausBotMessageOutbox.update(scope, (items) => items.map((item) => {
        if (!ownsAttempt(item)) return item;
        applied = true;
        const updated = { ...item, state, error: errorMessage };
        delete updated.sendingAt;
        delete updated.attemptID;
        return updated;
      }));
      if (applied && errorMessage && activeAccount.current === account && !entryIsVisible()) {
        if (state === 'queue_full') notify('对话队列已满，消息未受理。打开原会话可用原消息手动重试。', 'info');
        else if (state === 'rejected') notify('消息未受理。打开原会话查看原因；重新发送需作为新消息提交。', 'error');
        else notify('消息结果尚未确认。打开原会话可核对，并用原消息编号重试。', 'info');
      }
    } catch {
      if (activeAccount.current === account) setOutboxActionIssue({ scope,
        message: '消息已发出，本地回执保存失败。请重新读取并核对会话，避免重复发送。' });
    } finally {
      await client.invalidateQueries({ queryKey: outboxQueryKey(scope) });
      await client.invalidateQueries({ queryKey: messageQueryKey(userID, entry.botID, entry.conversationID) });
    }
  }, [client, notify, outboxActionIssue, scope, userID]);

  const submitDraft = async (delegates?: string[]) => {
    if (delegates && (!canDelegate || currentDraft?.workspace_file || delegateDraft?.draft !== currentDraft || delegateDraft?.key !== draftKey ||
      !delegates.length || delegates.length > 4 || !delegates.every(id => collaborators.some(bot => bot.id === id)))) return;
    const text = content.trim();
    const account = activeAccount.current;
    const draft = drafts[draftKey];
    if (mark === 'archived' || composerModelPendingForBot || !text || !draftKey || !scope || !botID || !conversationID || !account || account.scope !== scope || outboxUnavailable || !draft || submittingDrafts.current.has(draft)) return;
    setDelegateDraft(null);
    submittingDrafts.current.add(draft);
    setPendingDrafts((current) => new Set(current).add(draft));
    const entry: OpenMausBotOutboxEntry = {
      botID, conversationID, clientMessageID: newIdempotencyKey(), idempotencyKey: newIdempotencyKey(),
      text, state: 'pending', createdAt: Date.now(), ...(delegates && { delegated_bot_ids: delegates }),
      ...(currentDraft?.workspace_file && { workspace_file: currentDraft.workspace_file }),
    };
    try {
      try {
        await openMausBotMessageOutbox.update(scope, (items) => [...items, entry]);
      } catch {
        if (activeAccount.current === account) {
          setOutboxActionIssue({ scope, message: '消息未写入本地发送队列，因此没有发送。草稿仍保留在输入框；本地存储恢复后可继续。' });
          textarea.current?.focus();
        }
        return;
      }
      setDrafts((current) => {
        if (current[draftKey] !== draft) return current;
        const next = { ...current };
        delete next[draftKey];
        return next;
      });
      try {
        await client.invalidateQueries({ queryKey: outboxQueryKey(scope) });
        if (activeAccount.current === account) await sendOne(entry, account);
      } catch {
        if (activeAccount.current === account) notify('消息已保存在本地，发送状态待核对。', 'info');
      }
    } finally {
      submittingDrafts.current.delete(draft);
      setPendingDrafts((current) => { const next = new Set(current); next.delete(draft); return next; });
    }
  };

  const retryMessage = async (entry: OpenMausBotOutboxEntry) => {
    const account = activeAccount.current;
    if (outboxUnavailable || !['pending', 'unknown', 'queue_full'].includes(entry.state) || !account || account.scope !== scope) return;
    await sendOne(entry, account);
  };

  const openCreateBot = () => { setCreateBotName(''); setCreateBotDescription(''); setCreateBotDialogOpen(true); };
  const openBotSettings = (target = bot) => {
    if (!target) return;
    if (target.id !== botID) setBotID(target.id);
    setSettingsName(target.name);
    setSettingsDescription(target.description);
    setSettingsModelID('');
    setSettingsModelTouched(false);
    setSettingsModelError('');
    if (updateBotModelMutation.isError) updateBotModelMutation.reset();
    setBotSettingsOpen(true);
  };
  const createBotKey = useRef(newIdempotencyKey());
  const conversationCreateKeys = useRef(new Map<string, string>());
  const submitCreateBot = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const name = createBotName.trim();
    if (!name || needsCreationModel || checkingCreationModel || createBotMutation.isPending) return;
    createBotMutation.mutate({ name, description: createBotDescription.trim(), idempotencyKey: createBotKey.current });
  };
  const beginBotCreate = () => {
    createBotKey.current = newIdempotencyKey();
    createBotMutation.reset();
    openCreateBot();
  };
  const updateCreateBotField = (field: 'name' | 'description', value: string) => {
    if (createBotOutcomeUnknown) return;
    if (createBotMutation.isError) {
      createBotKey.current = newIdempotencyKey();
      createBotMutation.reset();
    }
    if (field === 'name') setCreateBotName(value);
    else setCreateBotDescription(value);
  };
  const submitBotSettings = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!bot) return;
    const currentModelID = botSettingsSummary.data?.model_id ?? '';
    if (settingsModelTouched && settingsModelID !== currentModelID) {
      if (!modelWritable) {
        setSettingsModelError('当前服务未开放模型切换。请重新打开设置后修改基本资料。');
        return;
      }
      if (!settingsModelID) {
        setSettingsModelError('请选择一个模型连接；模型不能留空。');
        return;
      }
      if (!botSettingsSummary.isSuccess) {
        setSettingsModelError('当前模型设置尚未读取成功，暂时不能保存模型变更。');
        return;
      }
      if (!availableModels.isSuccess || !selectableModels.some((model) => model.id === settingsModelID)) {
        setSettingsModelError('所选模型当前不可用或尚未验证文字能力，请重新加载模型列表后选择。');
        return;
      }
      setSettingsModelError('');
      try {
        await updateBotModelMutation.mutateAsync({ id: bot.id, modelID: settingsModelID, surface: 'settings' });
      } catch {
        return;
      }
    }
    updateBotMutation.mutate({ id: bot.id, name: settingsName.trim(), description: settingsDescription.trim() });
  };
  const currentBotRef = useRef(botID);
  useLayoutEffect(() => { currentBotRef.current = botID; }, [botID]);
  const createConversation = () => {
    if (!botID || createConversationMutation.isPending) return;
    const key = JSON.stringify([scope, botID]);
    const idempotencyKey = conversationCreateKeys.current.get(key) ?? newIdempotencyKey();
    conversationCreateKeys.current.set(key, idempotencyKey);
    createConversationMutation.mutate({ botID, title: conversationTitle.trim() || '新会话', idempotencyKey });
  };

  const matchedMessages = needle ? visibleMessages.filter(item => messageText(item).toLocaleLowerCase().includes(needle)) : visibleMessages;
  const savePreferences = useMutation({
    mutationFn: saveConversationPreferences,
    onSuccess: async (value, input) => {
      const key = ['openmausbot-conversation-preferences', scope, input.botID];
      await client.cancelQueries({ queryKey: key });
      client.setQueryData<{ items: ConversationPreference[] }>(key, current => ({
        items: [...(current?.items ?? []).filter(item => item.conversation_id !== value.conversation_id), value],
      }));
    },
    onError: (_error, input) => {
      void client.invalidateQueries({ queryKey: ['openmausbot-conversation-preferences', scope, input.botID] });
      if (activeAccount.current?.scope === scope) notify('对话设置保存结果未确认，请重新读取后核对。', 'error');
    },
  });
  const updatePreferences = (patch: PreferencePatch, draft?: string) => {
    if (!preferences.isSuccess || savePreferences.isPending) return;
    savePreferences.mutate({ botID, conversationID, patch }, { onSuccess: (value) => {
      if (activeConversationKeyRef.current !== activeConversationKey || value.conversation_id !== conversationID) return;
      if (patch.mark) {
        layout.showArchive(value.mark === 'archived');
        setArchiveKey('');
      } else {
        setTeamKey('');
        if (draft && draftKey && value.mark !== 'archived') {
          setDrafts(current => ({ ...current, [draftKey]: { ...current[draftKey], text: [current[draftKey]?.text, draft].filter(Boolean).join('\n') } }));
          textarea.current?.focus();
        } else notify('已保存协作名单。', 'success');
      }
    } });
  };
  const markConversation = (choice: 'pinned' | 'archived') => {
    closeMenu();
    if (choice === 'archived' && mark !== 'archived') setArchiveKey(activeConversationKey);
    else updatePreferences({ mark: mark === choice ? 'none' : choice });
  };
  const fork = useMutation({ mutationFn: forkConversation, retry: false });
  const createFork = () => {
    closeMenu();
    if (fork.isPending) return;
    const key = 'morde:conversation-fork:v1:' + activeConversationKey;
    let idempotencyKey: string;
    try {
      idempotencyKey = localStorage.getItem(key) || newIdempotencyKey();
      localStorage.setItem(key, idempotencyKey);
    } catch {
      setForkIssue({ key: activeConversationKey, message: '本机无法记录分支请求，尚未创建。请检查存储空间。' });
      return;
    }
    const clear = () => {
      try { if (localStorage.getItem(key) === idempotencyKey) localStorage.removeItem(key); } catch { /* Replays use the same identity. */ }
    };
    setForkIssue(null);
    fork.mutate({ botID, conversationID, idempotencyKey }, {
      onSuccess: async (created) => {
        await client.invalidateQueries({ queryKey: conversationQueryKey(userID, botID) });
        if (created.bot_id !== botID || created.id === conversationID || activeConversationKeyRef.current !== activeConversationKey) return;
        clear();
        layout.showArchive(false);
        setConversationSearch('');
        setConversationID(created.id);
      },
      onError: error => {
        if (isDefiniteRefusal(error)) clear();
        if (activeConversationKeyRef.current !== activeConversationKey) return;
        setForkIssue({ key: activeConversationKey, message: error instanceof ApiError && error.status === 409
          ? '目前无法创建分支。请等对话空闲且有已完成的文字消息后重试。'
          : isDefiniteRefusal(error) ? safeActionFailureMessage(error, '创建分支')
            : '分支是否已创建暂时无法确认。重试会使用同一请求核对结果。' });
      },
    });
  };
  const firstPage = messagesDenied ? undefined : messages.data?.pages[0];
  const activeClientMessageID = firstPage?.active_client_message_id ?? null;
  const activeMessageVisible = activeClientMessageID !== null && visibleMessages.some((message) => message.role === 'user' && message.client_message_id === activeClientMessageID);
  const activeFocusedRequest = !directory && !messagesDenied && routeSelection?.userID === userID && routeSelection.botID === botID &&
    routeSelection.conversationID === conversationID && routeSelection.requestID
    ? { requestID: routeSelection.requestID } : null;
  const headerStatus = streamState === 'unavailable' ? '实时更新不可用' : streamState === 'connected' ? '实时更新已连接' : streamState === 'reconnecting' ? '正在重新连接，消息仍可核对' : '正在连接实时更新';

  const conversationError = <>
        {conversations.isError && <div className="omb-sidebar-error-item"><span>{safeCollectionReadFailureMessage(conversations.error, '会话列表', Boolean(conversations.data))}</span>
          {canRetryCollectionRead(conversations.error) && <button type="button" onClick={() => void conversations.refetch()}>重试读取会话</button>}</div>}
  </>;
  const botError = <>
        {bots.isError && <div className="omb-sidebar-error-item"><span>{safeCollectionReadFailureMessage(bots.error, 'Bot 列表', Boolean(bots.data))}</span>
          {canRetryCollectionRead(bots.error) && <button type="button" onClick={() => void bots.refetch()}>重试读取 Bot</button>}</div>}
  </>;
  return <section className="assistant-page openmaus-assistant" aria-label={directory ? 'Bot 管理' : 'Morde 对话'}>
    {directory ? <div className="omb-directory">
      <header><h1>我的 Bot</h1><button type="button" className="button button-primary button-small" disabled={botsAccessDenied} onClick={beginBotCreate}>创建 Bot</button></header>
      {bots.isError && <div className="omb-sidebar-state is-error" role="alert">{botError}</div>}
      {bots.isPending && <p role="status">正在读取 Bot…</p>}
      {bots.isSuccess && !bots.data.items.length && <p>还没有 Bot。创建后即可开始对话。</p>}
      {!botsAccessDenied && bots.data?.items.map((item) => <article key={item.id}>
        <span className="omb-bot-avatar" aria-hidden="true">{item.name.slice(0, 1)}</span>
        <div className="omb-directory-copy"><strong>{item.name}</strong>
          <p>{item.state === 'active' ? item.description || '可用' : '暂不可用'}</p></div>
        <button type="button" className="icon-button" aria-label={`设置 ${item.name}`} onClick={() => openBotSettings(item)}><MordeIcon name="settings" /></button>
        <Link className="button button-secondary button-small" to="/assistant" state={withAssistantRouteSelection(location.state, { userID, botID: item.id, conversationID: '' })}
          aria-label={`打开 ${item.name} 的对话`}>进入对话</Link>
      </article>)}
    </div> : <div className={`omb-workbench${sidebarOpen ? ' is-sidebar-open' : ''}${taskPanelOpen ? ' is-task-panel-open' : ''}`}
      onKeyDown={(event) => {
        if (event.key !== 'Escape' || event.defaultPrevented || botMenuOpen) return;
        const selector = sidebarOpen ? '.omb-sidebar-toggle' : taskPanelOpen && window.innerWidth <= 980 ? '.omb-task-toggle' : '';
        if (!selector) return;
        if (sidebarOpen) setSidebarOpen(false);
        else setTaskPanelOpen(false);
        event.currentTarget.querySelector<HTMLButtonElement>(selector)?.focus();
      }}>
    <button type="button" className="omb-drawer-scrim" aria-label="关闭会话列表" onClick={() => setSidebarOpen(false)} />
    {taskPanelOpen && <button type="button" className="omb-task-panel-scrim" aria-label="关闭任务动态侧栏" onClick={() => setTaskPanelOpen(false)} />}
    <aside id="omb-conversation-sidebar" className="omb-sidebar" aria-label="会话">
      <div className="omb-sidebar-heading"><strong>对话</strong>
        {bot && <button className="icon-button" type="button" aria-label="创建 Bot" title="创建 Bot" onClick={beginBotCreate}><MordeIcon name="plus" /></button>}
      </div>
      <label className="omb-side-search"><MordeIcon name="search" /><input aria-label="搜索对话名称" placeholder="搜索对话名称" value={conversationSearch} onChange={(event) => setConversationSearch(event.currentTarget.value)} /></label>
      <div className="omb-side-section-title"><span>当前 Bot</span><button type="button" className="icon-button" aria-label="Bot 设置" title="Bot 设置" disabled={!bot} onClick={() => openBotSettings()}><MordeIcon name="settings" /></button></div>
      {bots.isError && <div className="omb-sidebar-state is-error" role="alert">{botError}{conversationError}</div>}
      {(!bots.isError || bot) && <div className="omb-bot-picker" onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setBotMenuOpen(false);
      }}>
      <button type="button" className="omb-bot-trigger" aria-label="选择 Bot" aria-controls={botMenuOpen ? 'omb-bot-list' : undefined} aria-expanded={botMenuOpen}
          disabled={!bots.data?.items.length || botsAccessDenied} onClick={() => setBotMenuOpen((open) => !open)}
          onKeyDown={(event) => { if (event.key === 'Escape') setBotMenuOpen(false); }}>
          <span className="omb-bot-avatar" aria-hidden="true">{bot?.name.slice(0, 1) ?? 'B'}</span>
          <span className="omb-bot-trigger-copy"><strong>{bot?.name ?? (bots.isPending ? '正在读取 Bot…' : botsAccessDenied ? '无权访问 Bot' : '暂无 Bot')}</strong>
            <small>{bot?.state === 'active' ? 'OpenMausBot · 已连接' : bot ? 'OpenMausBot · 暂不可用' : botsAccessDenied ? '请联系管理员核对权限' : '选择一个 Bot'}</small></span>
          <MordeIcon name="chevronRight" />
        </button>
        {botMenuOpen && !botsAccessDenied && <div className="omb-bot-menu" id="omb-bot-list" role="group" aria-label="Bot 列表">
          {bots.data?.items.map((item) => <button type="button" aria-pressed={item.id === botID} key={item.id}
            className={`omb-bot-option${item.id === botID ? ' is-selected' : ''}`}
            onClick={() => { setBotID(item.id); setConversationID(''); setBotMenuOpen(false); }}>
            <span className="omb-bot-avatar" aria-hidden="true">{item.name.slice(0, 1)}</span>
            <span className="omb-bot-option-copy"><strong>{item.name}</strong><small>{item.state === 'active' ? 'OpenMausBot' : '暂不可用'}</small></span>
            {item.id === botID && <span className="omb-bot-option-current">当前</span>}
          </button>)}
        </div>}
      </div>}
      {bot && <div className="omb-conversation-heading"><h2>{layout.archived ? '已归档' : '最近对话'}</h2><span>{visibleConversations.length}</span></div>}
      {!bots.isError && conversations.isError && <div className="omb-sidebar-state is-error" role="alert">{conversationError}</div>}
      {conversations.isPending && botID && <p className="muted omb-sidebar-state" role="status">正在读取会话…</p>}
      <div className="omb-conversation-list" aria-label="会话列表">
        {visibleConversations.map((item) => <button key={item.id} type="button" className={`omb-conversation-item${conversationID === item.id ? ' is-selected' : ''}`}
          aria-current={conversationID === item.id ? 'page' : undefined} onClick={() => { setConversationID(item.id); setSidebarOpen(false); }}>
          <span className="omb-conversation-item-icon"><MordeIcon name="chat" /></span><span className="omb-conversation-item-text"><strong>{layout.marks.get(item.id) === 'pinned' && '置顶 · '}{item.title || '新会话'}</strong><small>{new Date(item.updated_at).toLocaleDateString()}</small></span>
        </button>)}
        {bot && layout.archived && !conversationSearch && !visibleConversations.length && <p className="omb-empty-sessions">暂无归档。</p>}
        {bot && conversations.isSuccess && !visibleConversations.length && conversationSearch.trim() && <p className="omb-empty-sessions">没有匹配的对话。</p>}
      </div>
      {bot && conversationID && <footer className="omb-sidebar-footer">
        <button type="button" className="omb-archive-toggle" title="切换归档列表" aria-pressed={layout.archived}
          onClick={() => { layout.showArchive(!layout.archived); setConversationSearch(''); }}>{layout.archived ? '最近对话' : '已归档'}</button>
        <button className="button button-secondary button-small" type="button" disabled={createConversationMutation.isPending || bot.state !== 'active'} onClick={createConversation}><MordeIcon name="plus" />新建会话</button>
      </footer>}
    </aside>

    <main className="assistant-main omb-chat-main">
      <header className="omb-chat-heading">
        <button className="icon-button omb-sidebar-toggle" type="button" aria-label={sidebarOpen ? '关闭会话列表' : '打开会话列表'} aria-expanded={sidebarOpen}
          aria-controls="omb-conversation-sidebar" onClick={() => { setTaskPanelOpen(false); setSidebarOpen((open) => !open); }}><MordeIcon name="chat" /></button>
        <div className="omb-chat-title">{rename?.key === activeConversationKey && selectedConversation ? <form className="omb-rename"
          onSubmit={(event) => {
            event.preventDefault();
            const title = rename.title.trim();
            if (!title || renameConversationMutation.isPending) return;
            renameConversationMutation.mutate({ botID, conversationID, title }, { onSuccess: () => setRename(null) });
          }} onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); setRename(null); } }}>
          <input aria-label="会话名称" autoFocus maxLength={80} value={rename.title} onChange={(event) => setRename({ ...rename, title: event.currentTarget.value })} />
          <button type="submit" className="button button-primary button-small" disabled={!rename.title.trim() || renameConversationMutation.isPending}>保存</button>
          <button type="button" className="button button-secondary button-small" onClick={() => setRename(null)}>取消</button>
        </form> : <><h1>{selectedConversation?.title || (botsAccessDenied ? '无权访问 Bot' : bots.isError || conversations.isError ? '对话' : '开始一次新对话')}</h1><p>{bot?.name ? `与 ${bot.name} 对话` : bots.isSuccess ? '选择或创建一个 Bot 开始对话' : ''}</p></>}</div>
        <div className="omb-chat-heading-actions"><span className={`omb-stream-status is-${streamState}`} role="status" hidden={!conversationID || messagesDenied}><i aria-hidden="true" />{headerStatus}</span>
          {selectedConversation && !messagesDenied && mark !== 'archived' &&
            <button className="icon-button" type="button" aria-label="Bot 协作" title="Bot 协作"
              disabled={!preferences.isSuccess || savePreferences.isPending} onClick={() => setTeamKey(activeConversationKey)}><MordeIcon name="users" /></button>}
          <button className={`icon-button omb-task-toggle${taskPanelOpen ? ' is-active' : ''}`} type="button"
            aria-label={taskPanelOpen ? '隐藏任务侧栏' : '显示任务侧栏'} aria-controls="omb-task-panel" aria-expanded={taskPanelOpen}
            title={taskPanelOpen ? '隐藏任务侧栏' : '显示任务侧栏'} onClick={() => {
              if (!taskPanelOpen && window.innerWidth <= 980) setSidebarOpen(false);
              setTaskPanelOpen((open) => !open);
            }}><MordeIcon name="tasks" /></button>
          {selectedConversation && !messagesDenied && rename?.key !== activeConversationKey &&
            <details key={activeConversationKey} className="omb-actions-menu" ref={menu}
              onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false; }}
              onKeyDown={(event) => { if (event.key === 'Escape' && event.currentTarget.open) { event.preventDefault(); closeMenu(); } }}>
              <summary className="icon-button" aria-label="更多对话操作" title="更多对话操作">•••</summary>
              <div role="group" aria-label="对话操作">
                <button type="button" onClick={() => { closeMenu(); setMessageSearch({ key: activeConversationKey, text: '' }); }}>搜索对话内容</button>
                <button type="button" onClick={() => { closeMenu(); setRename({ key: activeConversationKey, title: selectedConversation.title }); }}>重命名会话</button>
                <button type="button" disabled={fork.isPending} onClick={createFork}>{fork.isPending ? '正在创建分支…' : '从最新消息创建分支'}</button>
                {mark !== 'archived' && <button type="button" disabled={!preferences.isSuccess || savePreferences.isPending} onClick={() => markConversation('pinned')}>{mark === 'pinned' ? '取消置顶' : '置顶对话'}</button>}
                <button type="button" disabled={!preferences.isSuccess || savePreferences.isPending} onClick={() => markConversation('archived')}>{mark === 'archived' ? '取消归档' : '归档对话'}</button>
                {preferences.isError && <button type="button" onClick={() => void preferences.refetch()}>重新读取对话设置</button>}
              </div>
            </details>}
          {activeClientMessageID && !activeMessageVisible && botID && conversationID && <StopOpenMausBotMessage key={JSON.stringify([userID, botID, conversationID, activeClientMessageID])} userID={userID} botID={botID}
            conversationID={conversationID} clientMessageID={activeClientMessageID} />}
        </div>
      </header>
      {forkIssue?.key === activeConversationKey && !messagesDenied && <div className="omb-outbox-error" role="alert">
        <p>{forkIssue.message}</p>
        <button type="button" className="omb-inline-action" onClick={createFork}>重试创建分支</button>
        <button type="button" className="omb-inline-action" onClick={() => setForkIssue(null)}>关闭</button>
      </div>}
      {searchOpen && !messagesDenied && <div className="omb-text-search" role="search">
        <input autoFocus aria-label="搜索对话内容" placeholder="搜索已加载的消息" value={messageSearch.text}
          onChange={(event) => setMessageSearch({ key: activeConversationKey, text: event.currentTarget.value })}
          onKeyDown={(event) => { if (event.key === 'Escape') { event.preventDefault(); setMessageSearch({ key: '', text: '' }); } }} />
        <small role="status">{matchedMessages.length} 条</small>
        <button type="button" className="icon-button" aria-label="关闭消息搜索" onClick={() => setMessageSearch({ key: '', text: '' })}><MordeIcon name="cross" /></button>
      </div>}
      <div ref={messageView} className="omb-message-list" role="log" aria-live="polite" aria-relevant="additions text" onScroll={handleMessageScroll}>
        {!botID && bots.isSuccess && <div className="omb-welcome"><span className="omb-welcome-mark" aria-hidden="true">M</span><h2>创建你的第一个 Bot</h2><p>Bot 由 OpenMausBot 后端执行，Morde 管理账号、会话和消息记录。</p><button className="button button-primary" type="button" onClick={beginBotCreate}>创建 Bot</button></div>}
        {botID && !conversationID && conversations.isSuccess && <div className="omb-welcome"><span className="omb-welcome-mark" aria-hidden="true">M</span><h2>还没有会话。</h2><p>每个 Bot 可以有多个独立会话。</p><button className="button button-primary" type="button" disabled={createConversationMutation.isPending || bot?.state !== 'active'} onClick={createConversation}>新建会话</button></div>}
        {messages.isPending && conversationID && <p className="muted omb-message-state" role="status">正在读取消息…</p>}
        {messages.isError && !messages.isFetchNextPageError && conversationID && <div className="omb-message-state" role="alert">
          <p>{safeCollectionReadFailureMessage(messages.error, '会话消息', Boolean(messages.data))}</p>
          {canRetryCollectionRead(messages.error) && <button className="button button-secondary button-small" type="button" disabled={messages.isFetching} onClick={() => void messages.refetch()}>重新读取</button>}
        </div>}
        {!messagesDenied && <>
        {messages.data && messages.hasNextPage && <div className="omb-load-older"><button type="button" className="button button-secondary button-small" disabled={messages.isFetchingNextPage}
          onClick={loadOlderMessages}>
          {messages.isFetchingNextPage ? '正在读取…' : '查看更早的消息'}</button>{olderPageError && <p role="alert">{olderPageError}</p>}</div>}
        {needle && !matchedMessages.length && <p className="omb-message-state">已加载的消息中没有匹配内容。</p>}
        {matchedMessages.map((message) => {
          const text = messageText(message);
          const messageTimestamp = safeMessageTimestamp(message);
          const isUser = message.role === 'user';
          const state = typeof message.delivery_state === 'string' ? message.delivery_state as OpenMausBotDeliveryState | OpenMausBotOutboxEntry['state'] : undefined;
          const localEntry = 'outbox' in message ? message.outbox : undefined;
          return <article className={`chat-message-row ${isUser ? 'chat-message-row-user' : 'chat-message-row-assistant'} omb-message-row`} key={localEntry ? `local:${message.id}` : `remote:${message.id}`}>
            {!isUser && <span className="assistant-logo assistant-logo-message" aria-hidden="true" />}
            <div className={`chat-message chat-message-${isUser ? 'user' : 'assistant'} omb-message-bubble`}>
              <div className="chat-message-body"><div className="chat-message-meta"><strong className="chat-message-author">{isUser ? '我' : bot?.name ?? 'Bot'}</strong>
                {state && <span className={`omb-delivery-state is-${state}`} role="status">{deliveryLabel(state)}</span>}</div>
                {message.text_truncated ? <p className="muted" role="status">正文超过当前显示上限，已省略。</p>
                  : text ? <ChatMarkdown content={text} /> : <p className="muted">这条消息暂时没有可显示的文字内容。</p>}
                {message.workspace_file && <div className="omb-file-reference"><button type="button" className="button button-secondary button-small"
                  onClick={() => setFilesDialog({ key: activeConversationKey, file: message.workspace_file })}>
                  <MordeIcon name="file" />查看引用 · {message.workspace_file.path}</button></div>}
                {localEntry?.workspace_file && state === 'rejected' && <button className="omb-inline-action" type="button"
                  disabled={Boolean(content || currentDraft?.workspace_file) || mark === 'archived'}
                  onClick={() => setDrafts(current => current[draftKey]?.text ? current : { ...current, [draftKey]: { text: localEntry.text } })}>恢复文字到草稿</button>}
                {localEntry?.error && <p className="omb-message-error" role="alert">{localEntry.error}</p>}
                {localEntry && message.client_message_id && ['unknown', 'pending', 'queue_full'].includes(localEntry.state) && <button className="button button-secondary button-small omb-message-retry" type="button" disabled={outboxUnavailable} onClick={() => void retryMessage(localEntry)}>用原消息重试</button>}
                {isUser && message.client_message_id === activeClientMessageID && typeof message.client_message_id === 'string' && botID && conversationID && state &&
                  ['sending', 'accepted', 'queued', 'unknown'].includes(state) && <StopOpenMausBotMessage userID={userID} botID={botID}
                    conversationID={conversationID} clientMessageID={message.client_message_id} />}
                {messageTimestamp > 0 && <small className="omb-message-time">{new Date(messageTimestamp).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</small>}
              </div>
            </div>
            {isUser && <span className="omb-user-mark" aria-hidden="true">{user?.name.slice(0, 1) || '我'}</span>}
          </article>;
        })}
        {!needle && messages.data && outbox.isSuccess && !visibleMessages.length && conversationID && <div className="omb-empty-thread"><h2>向 {bot?.name ?? 'Bot'} 说点什么</h2><p>你的消息和 Bot 回复会保存在这个会话中。</p></div>}
        </>}
      </div>
      {conversationID && !messagesDenied && mark === 'archived' && <div className="omb-composer" role="status">
        此对话已归档，恢复后可以继续交流。
        <button type="button" className="omb-inline-action" disabled={!preferences.isSuccess || savePreferences.isPending}
          onClick={() => updatePreferences({ mark: 'none' })}>恢复对话</button>
      </div>}
      {conversationID && !messagesDenied && mark !== 'archived' && <section className="assistant-composer omb-composer" aria-label="发送对话消息">
        <form onSubmit={(event) => { event.preventDefault(); void submitDraft(); }}>
          {outbox.isPending && <p className="omb-outbox-status" role="status">正在检查本地发送队列…</p>}
          {(outbox.isError || outboxActionIssueMessage) && <div className="omb-outbox-error" role="alert">
            <p>{outbox.isError
              ? '无法读取本地发送队列，待确认消息暂时不可见。为避免重复提交，发送和重试已暂停；输入框草稿会保留。'
              : outboxActionIssueMessage}</p>
            <button className="button button-secondary button-small" type="button" disabled={outbox.isFetching} onClick={() => void refreshOutbox()}>
              {outbox.isFetching ? '正在读取…' : '重新读取'}
            </button>
          </div>}
          {modelError && updateBotModelMutation.variables?.surface === 'composer' && <div className="omb-outbox-error" role="alert">
            <p>{modelError}</p>
            <button type="button" className="omb-inline-action" onClick={() => updateBotModelMutation.reset()}>知道了</button>
          </div>}
          {currentDraft?.workspace_file && <div className="omb-file-reference">
            <button className="button button-secondary button-small" type="button" onClick={() => setFilesDialog({ key: activeConversationKey, file: currentDraft.workspace_file })}>
              <MordeIcon name="file" />引用 · {currentDraft.workspace_file.path}</button>
            <button type="button" className="icon-button" aria-label="移除文件引用" onClick={() => selectFile()}><MordeIcon name="cross" /></button>
          </div>}
          <label className="sr-only" htmlFor="openmausbot-message">消息内容</label>
          <textarea ref={textarea} id="openmausbot-message" value={content} disabled={!draftKey} onChange={(event) => {
            const text = event.currentTarget.value;
            if (draftKey) setDrafts((current) => ({ ...current, [draftKey]: { ...current[draftKey], text } }));
          }}
            onKeyDown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing && event.nativeEvent.keyCode !== 229) { event.preventDefault(); event.currentTarget.form?.requestSubmit(); } }}
            placeholder={`给 ${bot?.name ?? 'Bot'} 发消息…`} rows={3} />
          <div className="omb-composer-footer">
            <div className="omb-composer-tools" aria-label="输入工具">
              <button type="button" className="icon-button" aria-label="引用工作区文件" title="引用工作区文件" disabled={!draftKey}
                onClick={() => setFilesDialog({ key: activeConversationKey })}><MordeIcon name="paperclip" /></button>
              <AssistantVoiceInput requireNative key={`${userID}:${botID}:${conversationID}`} compact disabled={!draftKey}
                onTranscript={(transcript) => {
                  if (!draftKey || !transcript.trim()) return;
                  const spoken = transcript.trim();
                  setDrafts((items) => {
                    const current = items[draftKey]?.text ?? '';
                    const next = current.trim() ? `${current.trimEnd()} ${spoken}` : spoken;
                    return { ...items, [draftKey]: { ...items[draftKey], text: next } };
                  });
                }} />
              <label className="omb-composer-model" title="选择会更新当前 Bot 的默认模型，不只是本条消息。">
                <span className="omb-model-label" aria-hidden="true">Bot 默认</span>
                <select aria-label="Bot 默认模型" title={modelWritable ? '修改后续请求的模型' : '当前服务未开放模型切换'} value={composerDisplayedModelID} disabled={composerModelSelectionDisabled}
                  onChange={(event) => {
                    const modelID = event.currentTarget.value;
                    if (modelWritable && modelID && modelID !== composerModelID && selectableModels.some((model) => model.id === modelID)) {
                      updateBotModelMutation.mutate({ id: botID, modelID, surface: 'composer' });
                    }
                  }}>
                  {!botSettingsSummary.isSuccess && <option value="">{botSettingsSummary.isError ? 'Bot 模型状态未知' : '读取 Bot 模型…'}</option>}
                  {botSettingsSummary.isSuccess && !composerModelID && <option value="">Bot 未配置模型</option>}
                  {botSettingsSummary.isSuccess && composerModelID && !composerModelKnown &&
                    <option value={composerModelID}>{composerModelID} · 当前模型未验证</option>}
                  {selectableModels.map((model) => <option key={model.id} value={model.id}>
                    {model.name} · {model.model_name}{model.capabilities.tools ? '' : ' · 不支持工具调用'}
                  </option>)}
                </select>
              </label>
              {composerModelStatus && <span className="omb-model-status" role="status">{composerModelStatus}</span>}
            </div>
            <span className="omb-composer-shortcut">Enter 发送 · Shift + Enter 换行</span>
            {collaborators.length > 0 && !currentDraft?.workspace_file && <button type="button" className="button button-secondary button-small"
              disabled={!currentDraft || !content.trim() || outboxUnavailable || composerModelPendingForBot || pendingDrafts.has(currentDraft)}
              onClick={() => { if (currentDraft) setDelegateDraft({ key: draftKey, draft: currentDraft }); }}>协作发送</button>}
            <button className="button button-primary assistant-send" type="submit" disabled={composerModelPendingForBot || !draftKey || outboxUnavailable || !content.trim() || Boolean(currentDraft && pendingDrafts.has(currentDraft))}>
              发送 <MordeIcon name="spark" />
            </button>
          </div>
        </form>
      </section>}
    </main>

    <aside id="omb-task-panel" className="omb-task-panel" aria-label="任务动态工作区" hidden={!taskPanelOpen}>
      {taskPanelOpen && <>
        <OpenMausBotTaskFeed userID={userID} variant="panel" hideBotFilterError={bots.isError} onClose={() => setTaskPanelOpen(false)}
          tabs={<nav aria-label="工作区分类" className="omb-workspace-tabs">{(['任务', '文件', '电脑'] as const).map((name) =>
            <button type="button" key={name} aria-pressed={workspaceTab === name} onClick={() => setWorkspaceTab(name)}>{name}</button>)}</nav>}
          workspace={workspaceTab === '任务' ? undefined : <div className="omb-resource-link">
            {workspaceTab === '文件' ? <><p>查看已同步的文件和目录。文件同步不会自动授予 Bot 访问权限。</p>
              {selectedConversation && !messagesDenied && <button className="button button-secondary button-small" type="button" onClick={() => setFilesDialog({ key: activeConversationKey })}>查看工作区文件与产物</button>}
              <Link to="/hosts?sync=1">打开文件同步</Link></>
              : <><p>在资源中查看已连接的电脑和工作区。</p><Link to="/hosts">查看云端电脑</Link></>}
          </div>} />
        {workspaceTab === '任务' && <footer className="omb-task-panel-footer"><Link to="/bot-tasks">打开完整任务列表 <MordeIcon name="chevronRight" /></Link></footer>}
      </>}
    </aside>

    </div>}

    {activeFocusedRequest && <Modal title="待处理事项" onClose={closeFocusedRequest}>
      <section className="omb-dialog omb-dialog-request">
        <OpenMausBotRequestCard key={JSON.stringify([userID, botID, conversationID, activeFocusedRequest.requestID])} userID={userID} botID={botID} conversationID={conversationID} requestID={activeFocusedRequest.requestID} />
        <div className="omb-dialog-actions"><button type="button" className="button button-secondary" onClick={closeFocusedRequest}>返回对话</button></div>
      </section>
    </Modal>}

    {createBotDialogOpen && <Modal title="创建 Bot" focusFirstField closeDisabled={createBotMutation.isPending} onClose={() => setCreateBotDialogOpen(false)}>
      <form className="omb-dialog" onSubmit={submitCreateBot}>
        {!createBotOutcomeUnknown && availableModels.isPending && <p role="status">正在检查可用模型…</p>}
        {(needsCreationModel || (!createBotOutcomeUnknown && availableModels.isError)) && <div className="omb-dialog-error" role="alert">
          {availableModels.isError ? '暂时无法读取模型列表。已保留填写内容。' : <>
            创建 Bot 前，请先<Link to="/connections">配置并验证文本模型</Link>。
          </>}
          <button type="button" className="omb-inline-action" disabled={availableModels.isFetching} onClick={() => {
            if (createBotMutation.isError) createBotMutation.reset();
            void availableModels.refetch();
          }}>{availableModels.isFetching ? '正在检查…' : '重新检查'}</button>
        </div>}
        <label>名称<input maxLength={80} value={createBotName} disabled={createBotMutation.isPending || createBotOutcomeUnknown}
          onChange={(event) => updateCreateBotField('name', event.currentTarget.value)} required /></label>
        <label>简介<textarea maxLength={1000} rows={3} value={createBotDescription} disabled={createBotMutation.isPending || createBotOutcomeUnknown}
          onChange={(event) => updateCreateBotField('description', event.currentTarget.value)} /></label>
        <div className="omb-dialog-actions"><button className="button button-secondary" type="button" disabled={createBotMutation.isPending} onClick={() => setCreateBotDialogOpen(false)}>取消</button>
          <button className="button button-primary" type="submit" disabled={createBotMutation.isPending || needsCreationModel || checkingCreationModel || !createBotName.trim()}>{createBotMutation.isPending ? '正在创建…' : '创建'}</button></div>
        {createBotMutation.isError && !needsCreationModel && !checkingCreationModel && <p className="omb-dialog-error" role="alert">{createBotOutcomeUnknown
          ? '创建结果尚未确认。可再次点击“创建”以原请求编号重试；若暂不重试，请关闭窗口并核对 Bot 列表。'
          : safeActionFailureMessage(createBotMutation.error, '创建 Bot')}</p>}
      </form>
    </Modal>}

    {delegateDraft && delegateDraft.key === draftKey && delegateDraft.draft === currentDraft && !messagesDenied &&
      mark !== 'archived' && collaborators.length > 0 && !currentDraft.workspace_file &&
      <ConfirmBotDelegation candidates={collaborators} text={content.trim()} onClose={() => setDelegateDraft(null)}
        supportsTools={selectableModels.find(model => model.id === composerModelID)?.capabilities.tools}
        disabled={outboxUnavailable || composerModelPendingForBot || pendingDrafts.has(currentDraft)}
        onConfirm={ids => void submitDraft(ids)} />}
    {filesDialog?.key === activeConversationKey && selectedConversation && !messagesDenied &&
      <BotAssistantFiles key={activeConversationKey} botID={botID} userID={userID} conversationID={conversationID}
        initial={filesDialog.file} onClose={() => setFilesDialog(null)} onAttach={mark === 'archived' ? undefined : selectFile} />}
    {archiveKey === activeConversationKey && selectedConversation && !messagesDenied && <Modal title="归档对话" onClose={() => setArchiveKey('')} closeDisabled={savePreferences.isPending}>
      <div className="omb-dialog">
        <p>归档后，「{selectedConversation.title}」将移到已归档列表。历史记录会保留，已受理的任务会继续。恢复后可继续发送消息。</p>
        {savedParticipants.length > 0 && <p>归档会撤销旧消息的委派授权。取消归档也不会恢复旧授权。</p>}
        <div className="omb-dialog-actions">
          <button type="button" className="button button-secondary" disabled={savePreferences.isPending} onClick={() => setArchiveKey('')}>取消</button>
          <button type="button" className="button button-primary" disabled={!preferences.isSuccess || savePreferences.isPending} onClick={() => updatePreferences({ mark: 'archived' })}>确认归档</button>
        </div>
      </div>
    </Modal>}
    {teamKey === activeConversationKey && bot && selectedConversation && !messagesDenied && mark !== 'archived' && preferences.isSuccess &&
      <BotAssistantCollaboration key={activeConversationKey} bots={bots.data?.items ?? []} primary={bot}
        saved={savedParticipants}
        pending={savePreferences.isPending} onClose={() => setTeamKey('')}
        onSave={(ids, draft) => updatePreferences({ participant_bot_ids: ids }, draft)} />}
    {botSettingsOpen && bot && <Modal title="Bot 设置" focusFirstField closeDisabled={updateBotMutation.isPending || updateBotModelMutation.isPending} onClose={() => setBotSettingsOpen(false)}>
      <form className="omb-dialog omb-dialog-settings" onSubmit={submitBotSettings}>
        <p>修改 Morde 中显示的名称和简介。</p>
        <OpenMausBotSettingsSummary userID={userID} botID={bot.id} retrying={botSettingsSummary.isFetching}
          onRetry={() => { void botSettingsSummary.refetch(); }} />
        <label>名称<input maxLength={80} value={settingsName} onChange={(event) => setSettingsName(event.currentTarget.value)} required /></label>
        <label>简介<textarea maxLength={1000} rows={3} value={settingsDescription} onChange={(event) => setSettingsDescription(event.currentTarget.value)} /></label>
        {botSettingsSummary.isSuccess && <label>模型
          <select aria-label="Bot 模型" disabled={!modelWritable || updateBotModelMutation.isPending} value={settingsModelValue} onChange={(event) => { updateBotModelMutation.reset(); setSettingsModelID(event.currentTarget.value); setSettingsModelTouched(true); setSettingsModelError(''); }}>
            <option value="" disabled>{botSettingsSummary.data.model_id ? '选择新模型…' : '请选择模型…'}</option>
            {botSettingsSummary.data.model_id && !selectableModels.some((model) => model.id === botSettingsSummary.data.model_id) &&
              <option value={botSettingsSummary.data.model_id} disabled>{botSettingsSummary.data.model_id} · 当前模型不可用</option>}
            {selectableModels.map((model) => <option key={model.id} value={model.id}>{model.name} · {model.model_name}{model.capabilities.tools ? '' : ' · 不支持工具调用'}</option>)}
          </select>
        </label>}
        {!modelWritable && botSettingsSummary.isSuccess && <p className="muted">当前服务未开放模型切换。名称和简介仍可修改。</p>}
        {availableModels.isPending && botSettingsSummary.isSuccess && <p className="muted" role="status">正在读取已验证的模型连接…</p>}
        {availableModels.isError && <p className="omb-dialog-error" role="alert">模型列表暂时无法读取，切换已停用；名称和简介仍可单独保存。<button type="button"
          className="omb-inline-action" disabled={availableModels.isFetching} onClick={() => void availableModels.refetch()}>
          {availableModels.isFetching ? '正在重试…' : '重试读取模型列表'}</button></p>}
        {availableModels.isSuccess && selectableModels.length === 0 && <p className="muted" role="status">当前没有已验证且支持文字的模型连接。请先<Link to="/connections">管理模型连接</Link>。</p>}
        {settingsModelError && <p className="omb-dialog-error" role="alert">{settingsModelError}</p>}
        {modelError && updateBotModelMutation.variables?.surface === 'settings' && <p className="omb-dialog-error" role="alert">{modelError}名称和简介尚未提交。</p>}
        <OpenMausBotResourcePolicy key={bot.id} userID={userID} botID={bot.id} />
        <div className="omb-dialog-actions"><button className="button button-secondary" type="button" disabled={updateBotMutation.isPending || updateBotModelMutation.isPending} onClick={() => setBotSettingsOpen(false)}>取消</button>
          <button className="button button-primary" type="submit" disabled={updateBotMutation.isPending || updateBotModelMutation.isPending || !settingsName.trim()}>
            {updateBotMutation.isPending || updateBotModelMutation.isPending ? '正在保存…' : '保存'}
          </button></div>
      </form>
    </Modal>}
  </section>;
}
