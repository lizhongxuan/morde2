import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter, Route, Routes } from 'react-router';
import type { components } from '../../api/schema';
import { portalApi } from '../../app/api';
import { ToastNoticeCenter, ToastProvider } from '../../app/toast';
import { AdminHostDetail } from './AdminHostDetail';

const owner: components['schemas']['AdminUser'] = {
  id: 'u1234567', name: 'alice', role: 'user', status: 'approved',
  quota: { hosts: 2, cpu_milli: 4000, mem_mib: 8192 }, usage: { hosts: 1, cpu_milli: 2000, mem_mib: 4096 },
  default_host_resources: { cpu_milli: 2000, mem_mib: 4096 }, created_at: '2026-10-22T00:00:00Z',
};

const failedHost: components['schemas']['Host'] = {
  id: 'h1234567', owner_id: owner.id, name: '默认电脑', template_id: 'standard', isolation: 'container',
  state: 'failed', state_reason: 'lost', runtime_generation: 5,
  control_version: 0, control_state: 'ai', url: 'https://h1234567.example.test',
  resources: { cpu_milli: 2000, mem_mib: 4096, cpu_limit_milli: 2000, mem_limit_mib: 4096 }, workspaces: [],
  expires_at: '2026-12-22T00:00:00Z', last_active_at: null, created_at: '2026-10-22T00:00:00Z',
};

function renderPage(host: components['schemas']['Host'] = failedHost, failInitialUsersRead = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const hosts = vi.spyOn(portalApi, 'adminHosts').mockResolvedValue({ items: [host] });
  const users = vi.spyOn(portalApi, 'adminUsers');
  if (failInitialUsersRead) {
    users.mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [owner], total: 1, limit: 50, offset: 0 });
  } else {
    users.mockResolvedValue({ items: [owner], total: 1, limit: 50, offset: 0 });
  }
  const resources = vi.spyOn(portalApi, 'adminHostResources').mockResolvedValue({
    host_id: host.id, state: host.state, resources: { cpu_milli: 2000, mem_mib: 4096 }, version: 1, update_state: 'idle',
  });
  const rendered = render(<QueryClientProvider client={client}><ToastProvider><ToastNoticeCenter autoOpenErrors overlay /><MemoryRouter initialEntries={[`/admin/hosts/${host.id}`]}><Routes>
    <Route path="/admin/hosts/:id" element={<AdminHostDetail />} />
  </Routes></MemoryRouter></ToastProvider></QueryClientProvider>);
  return { client, hosts, users, resources, ...rendered };
}

describe('admin Host recovery', () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks(); });

  it('requires explicit confirmation before recovering a failed Host and sends its exact generation', async () => {
    const user = userEvent.setup();
    const recover = vi.spyOn(portalApi, 'adminRecoverHost').mockResolvedValue({
      host_id: failedHost.id, runtime_generation: 6, action: 'retry_create', sandbox_count: 0,
    });
    renderPage();

    expect(await screen.findByRole('heading', { name: '异常恢复' })).toBeInTheDocument();
    expect(screen.getByText(/失败的沙箱会在确认后移除并创建新代/)).toBeInTheDocument();
    const confirmation = screen.getByRole('checkbox', { name: /我已修复外部问题/ });
    const action = screen.getByRole('button', { name: '检查并恢复' });
    expect(confirmation).not.toBeChecked();
    expect(action).toBeDisabled();
    expect(recover).not.toHaveBeenCalled();

    await user.click(confirmation);
    expect(action).toBeEnabled();
    await user.click(action);

    expect(recover).toHaveBeenCalledTimes(1);
    expect(recover).toHaveBeenCalledWith(failedHost.id, { runtime_generation: 5, confirm_retry: true });
    expect(await screen.findByText('已确认并重新创建电脑，电脑数据目录已保留。')).toBeInTheDocument();
  });

  it('explains that an unknown restore is checked before retrying', async () => {
    const restoreUnknown: components['schemas']['Host'] = {
      ...failedHost, state: 'creating', state_reason: 'restore_unknown', runtime_generation: 4,
    };
    renderPage(restoreUnknown);

    expect(await screen.findByRole('heading', { name: '异常恢复' })).toBeInTheDocument();
    expect(screen.getByText(/上次恢复结果不确定，系统已暂停自动重试/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '检查并恢复' })).toBeDisabled();
  });

  it('keeps host details visible and retries only the failed user lookup', async () => {
    const user = userEvent.setup();
    const { client, hosts, users } = renderPage();
    expect(await screen.findByRole('heading', { name: '默认电脑' })).toBeInTheDocument();
    users.mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [owner], total: 1, limit: 50, offset: 0 });

    await client.invalidateQueries({ queryKey: ['admin', 'users'] });

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('用户列表刷新失败');
    expect(alert.closest('.error-notice-overlay')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '默认电脑' })).toBeInTheDocument();
    await user.click(within(alert).getByRole('button', { name: '重试失败项' }));
    await waitFor(() => expect(users).toHaveBeenCalledTimes(3));
    expect(hosts).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps host details visible when the initial user lookup fails', async () => {
    const user = userEvent.setup();
    const { hosts, users } = renderPage(failedHost, true);

    expect(await screen.findByRole('heading', { name: '默认电脑' })).toBeInTheDocument();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('用户列表读取失败');
    expect(alert.closest('.error-notice-overlay')).not.toBeInTheDocument();
    expect(screen.getByText(failedHost.owner_id)).toBeInTheDocument();

    await user.click(within(alert).getByRole('button', { name: '重试失败项' }));
    await waitFor(() => expect(users).toHaveBeenCalledTimes(2));
    expect(hosts).toHaveBeenCalledOnce();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps the last confirmed host specification visible and retries it in place', async () => {
    const user = userEvent.setup();
    const { client, resources } = renderPage({ ...failedHost, state: 'running' });
    expect(await screen.findByLabelText('CPU（毫核）')).toHaveValue(2000);
    resources.mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ host_id: failedHost.id, state: 'running', resources: { cpu_milli: 1800, mem_mib: 3072 }, version: 2, update_state: 'idle' });

    await client.invalidateQueries({ queryKey: ['admin', 'host-resources', failedHost.id] });

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('电脑规格刷新失败，仍显示最近一次确认的数据');
    expect(alert.closest('.error-notice-overlay')).not.toBeInTheDocument();
    expect(screen.getByLabelText('CPU（毫核）')).toHaveValue(2000);
    await user.click(within(alert).getByRole('button', { name: '重试读取规格' }));
    await waitFor(() => expect(resources).toHaveBeenCalledTimes(3));
    expect(screen.getByLabelText('CPU（毫核）')).toHaveValue(1800);
  });
});
