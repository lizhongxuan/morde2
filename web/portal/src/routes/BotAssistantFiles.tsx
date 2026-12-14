import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api, ApiError, unwrapApiResponse } from '../api/client';
import { portalApi } from '../app/api';
import { fileMessageIdentity, readWorkspaceFiles, type WorkspaceFilePage, type WorkspaceReference } from '../app/openmausbot-attachment';
import { Modal } from '../components/Modal';
import { MordeIcon } from '../components/MordeIcon';
import './BotAssistantFiles.css';

function fileReadError(error: unknown) {
  if (error instanceof ApiError) {
    if ([401, 403, 404].includes(error.status)) return '无法访问此文件。请检查登录状态、Bot 的读取权限和工作区连接。';
    if (error.status === 409) return '工作区或文件已变化。请重新选择文件，确认后再引用。';
    if (error.status === 413) return '文件超过 40 KiB，无法完整预览或引用。';
    if (error.status === 400) return '仅支持完整可读的 UTF-8 文本文件，无法预览此文件。';
  }
  return '暂时无法读取。请检查电脑和工作区连接后重试。';
}

type Folder = { host_id: string; workspace_id: string; after?: string; revision?: number };

async function verifiedPreview(page: WorkspaceFilePage, file: WorkspaceReference) {
  if (page.revision !== file.revision || page.items.length !== 1 || typeof page.preview !== 'string' ||
    fileMessageIdentity('', page.items[0]) !== fileMessageIdentity('', file) || file.size_bytes > 40960) return false;
  const bytes = new TextEncoder().encode(page.preview);
  if (bytes.length !== file.size_bytes || !globalThis.crypto?.subtle) return false;
  const digest = await crypto.subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('') === file.sha256;
}

function FileView({ botID, conversationID, folder, file, onSelect, onNext, onAttach }: {
  botID: string; conversationID: string; folder: Folder; file?: WorkspaceReference;
  onSelect: (ref: WorkspaceReference) => void; onNext: (next: Folder) => void;
  onAttach?: (ref: WorkspaceReference) => void;
}) {
  const [page, setPage] = useState<WorkspaceFilePage>();
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  const { host_id, workspace_id, after, revision } = folder;
  // Preview content belongs to this open dialog only. It never enters the query cache or outbox.
  useEffect(() => {
    const controller = new AbortController();
    const body = file ? { host_id, workspace_id, file } : { host_id, workspace_id, after, revision };
    void readWorkspaceFiles(botID, conversationID, controller.signal, body).then(async value => {
      if (controller.signal.aborted) return;
      const verified = file ? await verifiedPreview(value, file) :
        (revision === undefined || revision === value.revision) &&
        value.items.every(item => item.host_id === host_id && item.workspace_id === workspace_id && item.revision === value.revision) &&
        (!value.next_after || (value.next_after !== after && value.next_after === value.items.at(-1)?.path));
      if (controller.signal.aborted) return;
      if (!verified) {
        setError(file ? '未能确认完整文件，未显示预览。' : '文件列表与当前工作区版本不符，请返回工作区列表重新选择。');
        return;
      }
      setPage(value);
    }).catch(reason => { if (!controller.signal.aborted) setError(fileReadError(reason)); });
    return () => controller.abort();
  }, [botID, conversationID, host_id, workspace_id, after, revision, file, attempt]);
  if (error) return <p className="omb-dialog-error" role="alert">{error}
    <button type="button" className="omb-inline-action" onClick={() => { setError(''); setAttempt(n => n + 1); }}>重试读取</button></p>;
  if (!page) return <p role="status">正在核对权限和文件版本…</p>;
  if (file) return <>
    <strong>{file.path}</strong>
    <p>版本 {file.revision} · {file.size_bytes} 字节</p>
    <pre className="omb-file-preview">{page.preview || '（空文件）'}</pre>
    {onAttach && <button type="button" className="button button-primary" onClick={() => onAttach(file)}>引用到草稿</button>}
  </>;
  return <div className="omb-file-picker">
    {!page.items.length && <p>此版本暂无可引用的文件。</p>}
    {page.items.map(ref => <button type="button" key={ref.path} disabled={ref.size_bytes > 40960} onClick={() => onSelect(ref)}>
      <MordeIcon name="file" /><span>{ref.path}</span><small>{ref.size_bytes > 40960 ? '超过 40 KiB' : `${ref.size_bytes} B`}</small>
    </button>)}
    {page.next_after && <button type="button" onClick={() => onNext({ host_id, workspace_id, after: page.next_after, revision: page.revision })}>下一页</button>}
  </div>;
}

export function BotAssistantFiles({ userID, botID, conversationID, initial, onClose, onAttach }: {
  userID: string; botID: string; conversationID: string; initial?: WorkspaceReference; onClose: () => void;
  onAttach?: (ref: WorkspaceReference) => void;
}) {
  const [folder, setFolder] = useState<Folder | undefined>(initial);
  const [file, setFile] = useState(initial);
  const [previous, setPrevious] = useState<Folder[]>([]);
  const grants = useQuery({
    queryKey: ['openmausbot-resource-grants', userID, botID],
    queryFn: () => api.GET('/api/bots/{id}/resource-grants', { params: { path: { id: botID } } }).then(unwrapApiResponse),
    retry: false, enabled: !initial, refetchOnMount: 'always',
  });
  const hosts = useQuery({ queryKey: ['hosts'], queryFn: portalApi.hosts, retry: false, enabled: !initial });
  const targets = (hosts.data?.items ?? []).flatMap(host => (host.workspaces ?? []).filter(binding =>
    binding.state === 'active' && binding.workspace.state === 'ready' && grants.data?.items.some(grant =>
      grant.bot_id === botID && grant.host_id === host.id && grant.workspace_id === binding.workspace.id &&
      !grant.revoked_at && grant.permissions.includes('read'))).map(binding => ({
    host_id: host.id, workspace_id: binding.workspace.id, name: host.name + ' · ' + binding.workspace.name,
  })));
  return <Modal title={initial ? '查看引用文件' : '工作区文件与产物'} onClose={onClose}>
    <div className="omb-dialog omb-files-dialog">
      <p>只显示已授权工作区的文件。可预览并引用不超过 40 KiB 的 UTF-8 文本。发送引用后，Bot 需按当前权限读取文件。</p>
      {!folder && (grants.isError || hosts.isError ? <p role="alert">无法读取工作区授权。
        <button type="button" className="omb-inline-action" onClick={() => { void grants.refetch(); void hosts.refetch(); }}>重新读取</button></p>
        : grants.isPending || hosts.isPending ? <p role="status">正在读取工作区…</p>
          : !targets.length ? <p role="status">暂无可读的工作区。请在 Bot 设置中为已连接的工作区授权读取。</p>
            : targets.map(target => <button type="button" className="button button-secondary" key={target.host_id + target.workspace_id}
              onClick={() => setFolder(target)}><MordeIcon name="folder" />{target.name}</button>))}
      {folder && <>
        {!initial && <button type="button" className="omb-inline-action" onClick={() => {
          if (file) setFile(undefined); else { setFolder(undefined); setPrevious([]); }
        }}>{file ? '返回文件列表' : '返回工作区列表'}</button>}
        {!file && previous.length > 0 && <button type="button" className="omb-inline-action" onClick={() => {
          setFolder(previous.at(-1));
          setPrevious(previous.slice(0, -1));
        }}>上一页</button>}
        <FileView key={JSON.stringify([folder, file])} botID={botID} conversationID={conversationID}
          file={file} folder={folder} onSelect={setFile} onNext={next => {
            setPrevious([...previous, { ...folder, revision: next.revision }]);
            setFolder(next);
          }} onAttach={onAttach} />
      </>}
      <div className="omb-dialog-actions"><button className="button button-secondary" type="button" onClick={onClose}>关闭窗口</button></div>
    </div>
  </Modal>;
}
