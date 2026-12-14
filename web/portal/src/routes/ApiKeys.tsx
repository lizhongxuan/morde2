import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { errorDetails, portalApi } from '../app/api';
import { formatDate } from '../app/format';
import { useToast } from '../app/toast';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { Modal } from '../components/Modal';
import { OnceSecretDialog } from '../components/OnceSecretDialog';
import { ScreenPagination } from '../components/ScreenPagination';
import { FloatingError } from '../components/FloatingError';
import { isTransientNetworkError } from '../api/errors';

type ApiKey = {
  id: string;
  name: string;
  expires_at: string;
  last_used_at: string | null;
  revoked: boolean;
  created_at: string;
};

const apiKeyGridColumns = 'minmax(140px, 1.2fr) repeat(5, minmax(88px, 1fr)) auto';

export function ApiKeys() {
  const client = useQueryClient();
  const { notify } = useToast();
  const keys = useQuery({
    queryKey: ['apikeys'],
    queryFn: async () => await portalApi.apiKeys() as unknown as { items: ApiKey[] },
  });
  const [name, setName] = useState('');
  const [ttl, setTtl] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const [secret, setSecret] = useState<{ key: string; expires_at: string } | null>(null);
  const [removing, setRemoving] = useState<ApiKey | null>(null);
  const [createFailure, setCreateFailure] = useState<string | null>(null);
  const [uncertainCreate, setUncertainCreate] = useState<{
    name: string; existingIDs: string[]; candidateIDs: string[]; verifiedNoCandidate: boolean; checking: boolean; checkError: string | null;
  } | null>(null);
  const [removeFailure, setRemoveFailure] = useState<{ id: string; message: string; needsCheck: boolean; checking: boolean } | null>(null);
  const [clipboardFailure, setClipboardFailure] = useState<string | null>(null);
  const createAttempt = useRef<{ name: string; existingIDs: string[] } | null>(null);
  const [now, setNow] = useState(0);
  useEffect(() => {
    const update = () => setNow(Date.now());
    update();
    const timer = window.setInterval(update, 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const create = useMutation({
    mutationFn: async (body: Parameters<typeof portalApi.createApiKey>[0]) => {
      const result = await portalApi.createApiKey(body);
      setShowCreate(false);
      setSecret({ key: result.key, expires_at: result.expires_at });
    },
    onSuccess: () => {
      setCreateFailure(null);
      setUncertainCreate(null);
      setName('');
      setTtl('');
      void client.invalidateQueries({ queryKey: ['apikeys'] });
    },
    onError: (error, body) => {
      if (isTransientNetworkError(error)) {
        setUncertainCreate({ name: body.name, existingIDs: createAttempt.current?.existingIDs ?? [], candidateIDs: [], verifiedNoCandidate: false, checking: false, checkError: null });
        setCreateFailure(null);
      } else {
        setCreateFailure(`创建 API Key「${body.name}」失败；服务端未接受此次请求。${errorDetails(error).message}`);
      }
    },
  });
  const remove = useMutation({
    mutationFn: portalApi.deleteApiKey,
    onSuccess: () => {
      setRemoving(null);
      setRemoveFailure(null);
      notify('API Key 已吊销。', 'success');
      void client.invalidateQueries({ queryKey: ['apikeys'] });
    },
    onError: (error, id) => setRemoveFailure({
      id,
      message: isTransientNetworkError(error)
        ? `吊销 API Key「${removing?.id === id ? removing.name || id : id}」未确认完成；该密钥可能仍有效。刷新列表核对状态后再决定是否重试。${errorDetails(error).message}`
        : `服务端拒绝吊销 API Key「${removing?.id === id ? removing.name || id : id}」；该密钥仍按列表显示状态处理。${errorDetails(error).message}修正权限或状态后可重试。`,
      needsCheck: isTransientNetworkError(error),
      checking: false,
    }),
  });
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const seconds = ttl ? Number(ttl) * 86400 : undefined;
    setCreateFailure(null);
    createAttempt.current = { name: name.trim(), existingIDs: keys.data?.items.map((key) => key.id) ?? [] };
    create.mutate({ name: name.trim(), ...(seconds ? { ttl_seconds: seconds } : {}) });
  };
  const cancelCreate = () => {
    if (create.isPending) return;
    setShowCreate(false);
    setName('');
    setTtl('');
    setCreateFailure(null);
    create.reset();
  };
  const verifyUncertainCreate = async () => {
    if (!uncertainCreate || uncertainCreate.checking) return;
    setUncertainCreate((current) => current ? { ...current, checking: true, checkError: null } : current);
    const result = await keys.refetch();
    if (!result.isSuccess) {
      setUncertainCreate((current) => current ? { ...current, checking: false, checkError: `密钥列表仍无法读取，暂不能安全重试。${errorDetails(result.error).message}` } : current);
      return;
    }
    const candidateIDs = result.data.items
      .filter((key) => key.name === uncertainCreate.name && !uncertainCreate.existingIDs.includes(key.id) && !key.revoked)
      .map((key) => key.id);
    setUncertainCreate((current) => current ? { ...current, candidateIDs, verifiedNoCandidate: candidateIDs.length === 0, checking: false, checkError: null } : current);
  };
  const verifyRemoval = async () => {
    if (!removeFailure?.needsCheck || removeFailure.checking) return;
    const target = keys.data?.items.find((key) => key.id === removeFailure.id);
    if (!target) return;
    setRemoveFailure((current) => current ? { ...current, checking: true } : current);
    const result = await keys.refetch();
    if (!result.isSuccess) {
      setRemoveFailure((current) => current ? { ...current, checking: false, message: `无法核对「${target.name || target.id}」的吊销状态；请先恢复列表读取，再决定是否重试。${errorDetails(result.error).message}` } : current);
      return;
    }
    const latest = result.data.items.find((key) => key.id === target.id);
    if (!latest || latest.revoked) {
      setRemoving(null);
      setRemoveFailure(null);
      notify('列表已确认该 API Key 不再有效。', 'success');
      return;
    }
    setRemoveFailure({ id: target.id, message: `列表已刷新，「${target.name || target.id}」仍为有效状态；未确认服务端已吊销，可以再次提交。`, needsCheck: false, checking: false });
  };
  const mcpURL = `${document.querySelector<HTMLMetaElement>('meta[name="morde-service-origin"]')?.content || window.location.origin}/mcp`;
  const copyEndpoint = async () => {
    try { await navigator.clipboard.writeText(mcpURL); setClipboardFailure(null); notify('MCP 地址已复制。', 'success'); }
    catch { setClipboardFailure('MCP 地址未复制；浏览器未授予剪贴板权限。请手动选择并复制上方地址。'); }
  };

  return <section>
    <section className="connection-section mcp-connection-section" aria-labelledby="mcp-connection-title">
      <div className="connection-section-heading"><div><h2 id="mcp-connection-title">连接 AI 对话工具</h2><p className="muted">接入后，AI 可以在你的账号权限范围内使用云端电脑。</p></div></div>
      <div className="mcp-endpoint"><div><span>本实例 MCP 地址</span><code>{mcpURL}</code></div><button type="button" className="button button-secondary" onClick={() => void copyEndpoint()}>复制地址</button></div>
      {clipboardFailure && <FloatingError inline className="error-inline" role="alert">{clipboardFailure}<button type="button" className="button button-small button-secondary" onClick={() => void copyEndpoint()}>重试复制</button></FloatingError>}
      <p className="mcp-setup-summary">创建 API Key 后，在 AI 客户端配置地址和密钥。权限随账号授权变化；密钥仅创建时显示，吊销后后续请求会被拒绝。</p>
    </section>
    <section className="design-panel" aria-labelledby="api-key-list-title">
    <div className="design-panel-header"><div><h2 id="api-key-list-title">我的密钥</h2><p>创建后自动获得当前账号可用的权限。</p></div><button type="button" className="button button-primary" aria-haspopup="dialog" onClick={() => setShowCreate(true)}>＋ 创建 API Key</button></div>
    {removeFailure && removing?.id !== removeFailure.id && <FloatingError inline className="error-card" role="alert">{removeFailure.message}{removeFailure.needsCheck && <button type="button" className="button button-secondary" disabled={removeFailure.checking} onClick={() => void verifyRemoval()}>{removeFailure.checking ? '正在核对…' : '刷新列表并核对'}</button>}</FloatingError>}
    {showCreate && <Modal title="创建 API Key" onClose={cancelCreate}><form className="apikey-form" onSubmit={submit}>
      {createFailure && <FloatingError inline className="error-inline" role="alert">{createFailure}</FloatingError>}
      {!keys.data && <p className="muted" role="status">需先成功读取当前密钥列表，才能安全创建或重试。</p>}
      {uncertainCreate && <FloatingError inline className="error-card" role="alert">
        {uncertainCreate.candidateIDs.length
          ? <>无法确认「{uncertainCreate.name}」的创建结果。刷新列表发现同名新密钥（{uncertainCreate.candidateIDs.join('、')}），但无法判断是否由本次请求创建。请关闭此窗口人工核对；若确认这些同名项都与本次请求无关，再明确允许重试。</>
          : uncertainCreate.verifiedNoCandidate
            ? <>「{uncertainCreate.name}」的创建结果曾不确定，已刷新列表且未发现新建的同名密钥。确认后才可再次提交，以避免重复创建。</>
            : <>未能确认「{uncertainCreate.name}」是否已创建；为避免生成重复密钥，暂时锁定重试。先刷新密钥列表核对结果。</>}
        {uncertainCreate.checkError && <span> {uncertainCreate.checkError}</span>}
        {!uncertainCreate.candidateIDs.length && !uncertainCreate.verifiedNoCandidate && <button className="button button-secondary" type="button" disabled={uncertainCreate.checking} onClick={() => void verifyUncertainCreate()}>{uncertainCreate.checking ? '正在核对…' : '刷新列表并核对'}</button>}
        {uncertainCreate.candidateIDs.length > 0 && <button className="button button-secondary" type="button" onClick={() => setUncertainCreate(null)}>我已核对，同名密钥与本次无关</button>}
        {uncertainCreate.verifiedNoCandidate && <button className="button button-secondary" type="button" onClick={() => setUncertainCreate(null)}>确认后允许重试</button>}
      </FloatingError>}
      <div className="inline-form">
        <div><label htmlFor="apikey-name">名称</label><input id="apikey-name" required maxLength={100} value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：个人自动化" /></div>
        <div><label htmlFor="apikey-ttl">有效期（天，可选）</label><input id="apikey-ttl" type="number" min={1} max={365} value={ttl} onChange={(event) => setTtl(event.target.value)} placeholder="最长 365 天" /></div>
      </div>
      <div className="form-actions">
        <button type="button" className="button button-secondary" disabled={create.isPending} onClick={cancelCreate}>取消</button>
        <button className="button button-primary" type="submit" disabled={!name.trim() || create.isPending || !keys.data || keys.isError || keys.isFetching || Boolean(uncertainCreate)}>
          {create.isPending ? '创建中…' : !keys.data || keys.isError || keys.isFetching ? '读取列表后创建' : '创建 API Key'}
        </button>
      </div>
    </form></Modal>}

    {keys.isError && keys.data && <FloatingError inline className="error-card" role="alert">API Key 列表刷新失败，当前显示最近一次确认的数据。{errorDetails(keys.error).message}<button className="button button-secondary" type="button" onClick={() => void keys.refetch()}>重试</button></FloatingError>}
    {keys.isPending && !keys.data ? <div className="loading-card" role="status">正在加载…</div>
      : keys.isError && !keys.data ? <FloatingError inline className="error-card" role="alert">无法读取 API Key 列表：{errorDetails(keys.error).message}。当前没有显示已确认的密钥信息。<button className="button button-secondary" type="button" onClick={() => void keys.refetch()}>重试读取</button></FloatingError>
        : keys.data && !keys.data.items.length ? <div className="empty-card compact"><p>尚未创建 API Key。</p></div> : keys.data ? <div className="table-wrap" style={{ padding: '0 10px' }}>
      <div aria-hidden="true" style={{ display: 'grid', gridTemplateColumns: apiKeyGridColumns, gap: 12, minWidth: 850, padding: '10px 8px', borderBottom: '1px solid #e9edf2', color: '#8793a4', background: '#fafbfc', fontSize: 10, fontWeight: 700 }}>
        <span>名称</span><span>权限</span><span>创建时间</span><span>最近使用</span><span>过期时间</span><span>状态</span><span>操作</span>
      </div>
      <ScreenPagination
        items={keys.data.items}
        getKey={(key) => key.id}
        estimatedItemHeight={60}
        height="min(22dvh, 160px)"
        gap={0}
        ariaLabel="API Key 列表"
        renderItem={(key) => {
          const expired = now > 0 && Date.parse(key.expires_at) <= now;
          return <article aria-label={`API Key ${key.name || key.id}`} style={{ display: 'grid', gridTemplateColumns: apiKeyGridColumns, gap: 12, alignItems: 'center', minWidth: 850, minHeight: 60, padding: '8px', borderBottom: '1px solid #e9edf2', fontSize: 12 }}>
            <div><span className="sr-only">名称 </span><strong>{key.name || '未命名'}</strong><small className="table-sub mono"><span className="sr-only">ID </span>{key.id}</small></div>
            <span><span className="sr-only">权限 </span>账号当前可用权限</span>
            <span><span className="sr-only">创建时间 </span>{formatDate(key.created_at)}</span>
            <span><span className="sr-only">最近使用 </span>{formatDate(key.last_used_at)}</span>
            <span><span className="sr-only">过期时间 </span>{formatDate(key.expires_at)}</span>
            <span><span className="sr-only">状态 </span>{key.revoked ? '已吊销' : expired ? '已过期' : '有效'}</span>
            <span><span className="sr-only">操作 </span>{key.revoked ? '—' : <button type="button" className="button button-danger-quiet button-small" aria-label={`吊销 API Key ${key.name || key.id}`} disabled={Boolean(removeFailure?.needsCheck)} onClick={() => { setRemoving(key); if (removeFailure?.id !== key.id) setRemoveFailure(null); }}>吊销</button>}</span>
          </article>;
        }}
      />
    </div> : <div className="loading-card" role="status">正在加载…</div>}
    </section>
    {removing && <ConfirmDialog title="吊销 API Key" description={`“${removing.name || removing.id}”吊销后，后续请求会被拒绝；已经发出的外部操作仍可能完成。此操作不可撤销。`} confirmLabel="吊销 Key" danger busy={remove.isPending} confirmDisabled={removeFailure?.id === removing.id && removeFailure.needsCheck} onClose={() => setRemoving(null)} onConfirm={() => { setRemoveFailure(null); remove.mutate(removing.id); }}>
      {removeFailure?.id === removing.id && <FloatingError inline className="error-inline" role="alert">{removeFailure.message}{removeFailure.needsCheck && <button type="button" className="button button-small button-secondary" disabled={removeFailure.checking} onClick={() => void verifyRemoval()}>{removeFailure.checking ? '正在核对…' : '刷新列表并核对'}</button>}</FloatingError>}
    </ConfirmDialog>}
    {secret && <OnceSecretDialog title="API Key 已创建" secret={secret.key} expiresAt={formatDate(secret.expires_at)} onClose={() => { setSecret(null); create.reset(); }} />}
  </section>;
}
