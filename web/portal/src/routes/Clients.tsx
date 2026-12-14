import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { errorDetails, portalApi } from '../app/api';
import { formatDate } from '../app/format';
import { useToast } from '../app/toast';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ScreenPagination } from '../components/ScreenPagination';
import { Link } from 'react-router';
import { FloatingError } from '../components/FloatingError';
import { isTransientNetworkError } from '../api/errors';

type Client = Awaited<ReturnType<typeof portalApi.clients>>['items'][number];
const platformName: Record<string, string> = { desktop: '电脑', android: 'Android', ios: 'iOS' };

function ClientCard({ client, refresh }: { client: Client; refresh: () => Promise<Client[] | undefined> }) {
  const { notify } = useToast();
  const [confirmRevoke, setConfirmRevoke] = useState(false);
  const [revokeFailure, setRevokeFailure] = useState<{ message: string; needsCheck: boolean; checking: boolean } | null>(null);
  const [renderedAt] = useState(Date.now);
  const revoke = useMutation({
    mutationFn: portalApi.revokeClient,
    onSuccess: () => { setRevokeFailure(null); setConfirmRevoke(false); notify('客户端已撤销。', 'success'); void refresh(); },
    onError: (error) => setRevokeFailure({
      message: isTransientNetworkError(error)
        ? `撤销客户端「${client.display_name || client.id}」未确认完成；此客户端可能仍可访问。刷新设备列表核对状态后再决定是否重试。${errorDetails(error).message}`
        : `服务端拒绝撤销客户端「${client.display_name || client.id}」；此客户端仍按列表显示状态处理。${errorDetails(error).message}修正权限或状态后可重试。`,
      needsCheck: isTransientNetworkError(error),
      checking: false,
    }),
  });
  const verifyRevoke = async () => {
    if (!revokeFailure?.needsCheck || revokeFailure.checking) return;
    setRevokeFailure((current) => current ? { ...current, checking: true } : current);
    const items = await refresh();
    if (!items) {
      setRevokeFailure((current) => current ? { ...current, checking: false, message: `无法核对「${client.display_name || client.id}」的撤销状态；请先恢复设备列表读取，再决定是否重试。` } : current);
      return;
    }
    const current = items?.find((item) => item.id === client.id);
    if (!current || current.revoked) {
      setRevokeFailure(null);
      setConfirmRevoke(false);
      notify('设备列表已确认该客户端已撤销。', 'success');
      return;
    }
    setRevokeFailure({ message: `设备列表已刷新，「${client.display_name || client.id}」仍为有效状态；未确认撤销成功，可以再次提交。`, needsCheck: false, checking: false });
  };
  const remaining = Date.parse(client.expires_at) - renderedAt;
  const expired = remaining <= 0;
  const expiresSoon = remaining > 0 && remaining <= 7 * 24 * 60 * 60 * 1000;
  return <article className="device-manager-card">
    <div className="host-card-heading"><div><h2>{client.display_name || '未命名客户端'}</h2><p className="muted mono">{client.id}</p></div><span className={`status ${client.revoked || expired ? 'status-stopped' : expiresSoon ? 'status-expiring' : 'status-ready'}`}>{client.revoked ? '已撤销' : expired ? '已过期' : expiresSoon ? '即将到期' : '有效'}</span></div>
    <p className="device-manager-meta">{platformName[client.platform] ?? client.platform} · 创建于 {formatDate(client.created_at)} · 到期于 {formatDate(client.expires_at)}</p>
    {expiresSoon && !client.revoked && <p className="muted" role="status">登录状态将在 7 天内到期，届时请在此客户端重新登录。</p>}
    {!client.revoked && <div className="device-manager-actions"><button type="button" className="button button-danger-quiet" onClick={() => setConfirmRevoke(true)}>撤销客户端</button></div>}
    {confirmRevoke && <ConfirmDialog title="撤销客户端" description={`撤销“${client.display_name || client.id}”后，这个安装的云端电脑和文件同步权限都会失效。本机文件不会删除。`} confirmLabel="撤销客户端" danger busy={revoke.isPending} confirmDisabled={revokeFailure?.needsCheck ?? false} onClose={() => setConfirmRevoke(false)} onConfirm={() => { setRevokeFailure(null); revoke.mutate(client.id); }}>
      {revokeFailure && <FloatingError inline className="error-inline" role="alert">{revokeFailure.message}{revokeFailure.needsCheck && <button type="button" className="button button-small button-secondary" disabled={revokeFailure.checking} onClick={() => void verifyRevoke()}>{revokeFailure.checking ? '正在核对…' : '刷新列表并核对'}</button>}</FloatingError>}
    </ConfirmDialog>}
  </article>;
}

export function Clients() {
  const queryClient = useQueryClient();
  const clients = useQuery({ queryKey: ['clients'], queryFn: portalApi.clients });
  const refresh = async () => {
    try { return (await queryClient.fetchQuery({ queryKey: ['clients'], queryFn: portalApi.clients, staleTime: 0 })).items; }
    catch { return undefined; }
  };
  return <section className="design-panel">
    <div className="design-panel-header"><div><h2>已登录设备</h2><p>管理已登录的电脑和手机。</p></div><Link className="button button-secondary" to="/download">下载客户端</Link></div>
    {clients.isError && clients.data && <FloatingError inline className="error-card" role="alert">客户端列表刷新失败，当前显示最近一次确认的数据。{errorDetails(clients.error).message}<button className="button button-secondary" type="button" onClick={() => void clients.refetch()}>重试读取</button></FloatingError>}
    {clients.isPending && !clients.data ? <div className="loading-card" role="status">正在加载客户端…</div>
      : clients.isError && !clients.data ? <FloatingError inline className="error-card" role="alert">无法读取已登录客户端列表：{errorDetails(clients.error).message}。当前没有展示已确认的设备信息。<button className="button button-secondary" type="button" onClick={() => void clients.refetch()}>重试读取</button></FloatingError>
        : clients.data && !clients.data.items.length ? <div className="empty-card compact"><p>还没有已登录的客户端。请在 Morde 电脑或手机应用使用账号密码登录。</p></div>
          : clients.data ? <ScreenPagination
            items={clients.data.items}
            getKey={(client) => client.id}
            estimatedItemHeight={148}
            height="min(56dvh, 560px)"
            ariaLabel="已登录客户端"
            renderItem={(client) => <ClientCard client={client} refresh={refresh} />}
          /> : <div className="loading-card" role="status">正在加载客户端…</div>}
  </section>;
}
