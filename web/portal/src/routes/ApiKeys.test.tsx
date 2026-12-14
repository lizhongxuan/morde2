import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { portalApi } from '../app/api';
import { ToastNoticeCenter, ToastProvider } from '../app/toast';
import { ApiKeys } from './ApiKeys';

const renderPage = () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const rendered = render(<QueryClientProvider client={client}><ToastProvider><ToastNoticeCenter autoOpenErrors overlay /><MemoryRouter><ApiKeys /></MemoryRouter></ToastProvider></QueryClientProvider>);
  return { client, ...rendered };
};

describe('ApiKeys', () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks(); });

  it('uses the Morde service origin for the MCP address in the desktop client', async () => {
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [] });
    const user = userEvent.setup();
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    const meta = document.createElement('meta');
    meta.name = 'morde-service-origin';
    meta.content = 'https://morde.example';
    document.head.append(meta);

    try {
      renderPage();
      expect(await screen.findByText('https://morde.example/mcp')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: '复制地址' }));
      expect(writeText).toHaveBeenCalledWith('https://morde.example/mcp');
    } finally {
      meta.remove();
      if (originalClipboard) Object.defineProperty(navigator, 'clipboard', originalClipboard);
      else Reflect.deleteProperty(navigator, 'clipboard');
    }
  });

  it('creates a full-access key without host or permission selection', async () => {
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [] });
    const create = vi.spyOn(portalApi, 'createApiKey').mockResolvedValue({ id: 't1234567', key: 'chk_one-time-secret', expires_at: new Date(Date.now() + 86400000).toISOString() });
    const user = userEvent.setup();
    const { client } = renderPage();

    const open = await screen.findByRole('button', { name: '＋ 创建 API Key' });
    expect(open).toHaveAttribute('aria-haspopup', 'dialog');
    await user.click(open);
    const dialog = screen.getByRole('dialog', { name: '创建 API Key' });
    const submit = within(dialog).getByRole('button', { name: '创建 API Key' });
    expect(submit).toBeDisabled();
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    await user.type(within(dialog).getByLabelText('名称'), '我的 MCP');
    expect(submit).toBeEnabled();
    await user.click(submit);

    await waitFor(() => expect(create.mock.calls[0]?.[0]).toEqual({ name: '我的 MCP' }));
    expect(await screen.findByRole('dialog', { name: 'API Key 已创建' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog', { name: '创建 API Key' })).not.toBeInTheDocument();
    expect(await screen.findByText('chk_one-time-secret')).toBeInTheDocument();
    expect(screen.getByLabelText('凭证')).toHaveValue('chk_one-time-secret');
    expect(JSON.stringify(client.getMutationCache().getAll().map((mutation) => mutation.state))).not.toContain('chk_one-time-secret');
    await user.click(screen.getByRole('button', { name: '关闭并清除' }));
    expect(screen.queryByLabelText('凭证')).not.toBeInTheDocument();
    expect(screen.queryByText('chk_one-time-secret')).not.toBeInTheDocument();
  });

  it('clears a cancelled API Key draft and returns focus to the create button', async () => {
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [] });
    const user = userEvent.setup();
    renderPage();

    const open = await screen.findByRole('button', { name: '＋ 创建 API Key' });
    await user.click(open);
    const dialog = screen.getByRole('dialog', { name: '创建 API Key' });
    await user.type(within(dialog).getByLabelText('名称'), '待取消的密钥');
    await user.type(within(dialog).getByLabelText('有效期（天，可选）'), '30');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: '创建 API Key' })).not.toBeInTheDocument();
    expect(open).toHaveFocus();
    await user.click(open);
    expect(screen.getByLabelText('名称')).toHaveValue('');
    expect(screen.getByLabelText('有效期（天，可选）')).toHaveValue(null);
  });

  it('keeps the creation dialog open until the one-time key is returned', async () => {
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [] });
    let finishCreate!: (result: Awaited<ReturnType<typeof portalApi.createApiKey>>) => void;
    const create = vi.spyOn(portalApi, 'createApiKey').mockReturnValue(new Promise((resolve) => { finishCreate = resolve; }));
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 创建 API Key' }));
    const dialog = screen.getByRole('dialog', { name: '创建 API Key' });
    await user.type(within(dialog).getByLabelText('名称'), '本地测试');
    await user.type(within(dialog).getByLabelText('有效期（天，可选）'), '30');
    await user.click(within(dialog).getByRole('button', { name: '创建 API Key' }));
    expect(create).toHaveBeenCalledWith({ name: '本地测试', ttl_seconds: 30 * 86400 });
    expect(within(dialog).getByRole('button', { name: '创建中…' })).toBeDisabled();
    await user.keyboard('{Escape}');
    expect(screen.getByRole('dialog', { name: '创建 API Key' })).toBeInTheDocument();

    finishCreate({ id: 't1234567', key: 'chk_synthetic', expires_at: new Date(Date.now() + 86400000).toISOString() });
    expect(await screen.findByRole('dialog', { name: 'API Key 已创建' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog', { name: '创建 API Key' })).not.toBeInTheDocument();
  });

  it('shows revoked state and explains that already-issued external actions may finish', async () => {
    const key = {
      id: 't1234567', name: '已吊销密钥',
      expires_at: new Date(Date.now() + 86400000).toISOString(), last_used_at: null, revoked: false, created_at: '',
    };
    vi.spyOn(portalApi, 'apiKeys')
      .mockResolvedValueOnce({ items: [key] } as Awaited<ReturnType<typeof portalApi.apiKeys>>)
      .mockResolvedValue({ items: [{ ...key, revoked: true }] } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    const revoke = vi.spyOn(portalApi, 'deleteApiKey').mockResolvedValue(undefined);
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '吊销 API Key 已吊销密钥' }));
    expect(screen.getByText(/已经发出的外部操作仍可能完成/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '吊销 Key' }));
    await waitFor(() => expect(revoke.mock.calls[0]?.[0]).toBe('t1234567'));
    expect(await screen.findByText('已吊销')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '吊销 API Key 已吊销密钥' })).not.toBeInTheDocument();
  });

  it('paginates key metadata without exposing key secrets in the list', async () => {
    const items = ['key-one', 'key-two', 'key-three'].map((id) => ({
      id, name: id, expires_at: '2027-10-22T08:00:00Z', last_used_at: null,
      revoked: false, created_at: '2026-10-22T08:00:00Z',
    })).map((item, index) => ({ ...item, ...(index === 0 ? { key: 'chk_hidden_secret' } : {}) }));
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    renderPage();

    expect(await screen.findByRole('article', { name: 'API Key key-one' })).toBeInTheDocument();
    expect(screen.queryByRole('article', { name: 'API Key key-two' })).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain('chk_hidden_secret');

    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: '下一页' }));
    expect(await screen.findByRole('article', { name: 'API Key key-two' })).toBeInTheDocument();
    expect(screen.queryByRole('article', { name: 'API Key key-one' })).not.toBeInTheDocument();
    expect(screen.queryByRole('article', { name: 'API Key key-three' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '吊销 API Key key-two' }));
    expect(screen.getByRole('dialog')).toHaveTextContent('吊销后，后续请求会被拒绝');
  });

  it('retries loading key metadata after a denied request without exposing cached keys', async () => {
    const key = { id: 't1234567', name: '私密密钥', expires_at: '2027-10-22T08:00:00Z', last_used_at: null, revoked: false, created_at: '2026-10-22T08:00:00Z' };
    const list = vi.spyOn(portalApi, 'apiKeys')
      .mockRejectedValueOnce(Object.assign(new Error('当前账号无权读取 API Key'), { status: 403 }))
      .mockResolvedValue({ items: [key] } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole('alert')).toHaveTextContent('当前账号无权读取 API Key');
    expect(screen.queryByRole('article', { name: 'API Key 私密密钥' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '重试读取' }));
    expect(await screen.findByRole('article', { name: 'API Key 私密密钥' })).toBeInTheDocument();
    expect(list).toHaveBeenCalledTimes(2);
  });

  it('keeps confirmed key metadata visible and retryable after a transient refresh failure', async () => {
    const key = { id: 't1234567', name: '我的密钥', expires_at: '2027-10-22T08:00:00Z', last_used_at: null, revoked: false, created_at: '2026-10-22T08:00:00Z' };
    const list = vi.spyOn(portalApi, 'apiKeys')
      .mockResolvedValueOnce({ items: [key] } as Awaited<ReturnType<typeof portalApi.apiKeys>>)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [key] } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    const { client } = renderPage();
    expect(await screen.findByRole('article', { name: 'API Key 我的密钥' })).toBeInTheDocument();

    await client.invalidateQueries({ queryKey: ['apikeys'] });

    await screen.findByText(/API Key 列表刷新失败/);
    expect(document.querySelector('.error-notice-overlay .toast-notice')).not.toBeInTheDocument();
    expect(screen.getByRole('article', { name: 'API Key 我的密钥' })).toBeInTheDocument();
    const pageError = screen.getAllByRole('alert').find((alert) => alert.closest('.design-panel'))!;
    expect(pageError).toHaveTextContent('最近一次确认的数据');
    await userEvent.setup().click(within(pageError).getByRole('button', { name: '重试' }));
    await waitFor(() => expect(list).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
  });

  it('checks the key list before allowing a retry after an uncertain create result', async () => {
    const created = { id: 't7654321', name: '不确定密钥', expires_at: '2027-10-22T08:00:00Z', last_used_at: null, revoked: false, created_at: '2026-12-14T00:00:00Z' };
    vi.spyOn(portalApi, 'apiKeys')
      .mockResolvedValueOnce({ items: [] })
      .mockResolvedValue({ items: [created] } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    const create = vi.spyOn(portalApi, 'createApiKey').mockRejectedValueOnce(new TypeError('Failed to fetch'));
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 创建 API Key' }));
    const dialog = screen.getByRole('dialog', { name: '创建 API Key' });
    await user.type(within(dialog).getByLabelText('名称'), '不确定密钥');
    await user.click(within(dialog).getByRole('button', { name: '创建 API Key' }));

    const warning = await within(dialog).findByRole('alert');
    expect(warning).toHaveTextContent('未能确认');
    expect(warning).toHaveTextContent('暂时锁定重试');
    expect(document.querySelector('.error-notice-overlay .toast-notice')).not.toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: '创建 API Key' })).toBeDisabled();
    await user.click(within(warning).getByRole('button', { name: '刷新列表并核对' }));

    expect(await within(dialog).findByText(/无法判断是否由本次请求创建/)).toBeInTheDocument();
    expect(create).toHaveBeenCalledTimes(1);
    expect(within(dialog).getByRole('button', { name: '创建 API Key' })).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: '我已核对，同名密钥与本次无关' }));
    expect(within(dialog).getByRole('button', { name: '创建 API Key' })).toBeEnabled();
  });

  it('reports a definitive API Key create rejection without treating it as an unknown result', async () => {
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [] });
    vi.spyOn(portalApi, 'createApiKey').mockRejectedValueOnce(Object.assign(new Error('没有执行此操作的权限'), { status: 403 }));
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '＋ 创建 API Key' }));
    const dialog = screen.getByRole('dialog', { name: '创建 API Key' });
    await user.type(within(dialog).getByLabelText('名称'), '权限受限的密钥');
    await user.click(within(dialog).getByRole('button', { name: '创建 API Key' }));

    const warning = await within(dialog).findByRole('alert');
    expect(warning).toHaveTextContent('服务端未接受此次请求');
    expect(warning).toHaveTextContent('没有执行此操作的权限');
    expect(warning).not.toHaveTextContent('未能确认');
    expect(within(dialog).getByRole('button', { name: '创建 API Key' })).toBeEnabled();
    expect(document.querySelector('.error-notice-overlay .toast-notice')).not.toBeInTheDocument();
  });

  it('requires a refreshed status before retrying a failed key revoke', async () => {
    const key = { id: 't1234567', name: '需核对密钥', expires_at: '2027-10-22T08:00:00Z', last_used_at: null, revoked: false, created_at: '2026-10-22T08:00:00Z' };
    vi.spyOn(portalApi, 'apiKeys').mockResolvedValue({ items: [key] } as Awaited<ReturnType<typeof portalApi.apiKeys>>);
    const revoke = vi.spyOn(portalApi, 'deleteApiKey').mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(undefined);
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole('button', { name: '吊销 API Key 需核对密钥' }));
    const dialog = screen.getByRole('dialog', { name: '吊销 API Key' });
    await user.click(within(dialog).getByRole('button', { name: '吊销 Key' }));
    const warning = await within(dialog).findByRole('alert');
    expect(warning).toHaveTextContent('可能仍有效');
    expect(within(dialog).getByRole('button', { name: '吊销 Key' })).toBeDisabled();
    expect(document.querySelector('.error-notice-overlay .toast-notice')).not.toBeInTheDocument();

    await user.click(within(warning).getByRole('button', { name: '刷新列表并核对' }));
    expect(await within(dialog).findByText(/仍为有效状态/)).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: '吊销 Key' })).toBeEnabled();
    expect(revoke).toHaveBeenCalledTimes(1);
  });
});
