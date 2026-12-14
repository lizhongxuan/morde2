import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router';
import type { components } from '../../api/schema';
import { portalApi } from '../../app/api';
import { ToastNoticeCenter, ToastProvider } from '../../app/toast';
import { AdminHosts } from './AdminHosts';

const host: components['schemas']['Host'] = {
  id: 'h1234567', owner_id: 'u1234567', name: '测试电脑', template_id: 'standard', isolation: 'container', state: 'running',
  state_reason: '', runtime_generation: 1, control_version: 0, control_state: 'ai', url: 'https://h1234567.example.test',
  resources: { cpu_milli: 1000, mem_mib: 2048, cpu_limit_milli: 1000, mem_limit_mib: 2048 }, workspaces: [],
  expires_at: null, last_active_at: null, created_at: '2026-12-14T00:00:00Z',
};

describe('admin hosts', () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks(); });

  it('shows one contextual inline retry after a transient initial list failure', async () => {
    const user = userEvent.setup();
    const request = vi.spyOn(portalApi, 'adminHosts')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValue({ items: [host] });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><ToastProvider><ToastNoticeCenter autoOpenErrors overlay /><MemoryRouter><AdminHosts /></MemoryRouter></ToastProvider></QueryClientProvider>);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('无法读取主机列表');
    expect(alert.closest('.error-notice-overlay')).not.toBeInTheDocument();
    await user.click(within(alert).getByRole('button', { name: '重试' }));
    expect(await screen.findByText('测试电脑')).toBeInTheDocument();
    expect(request).toHaveBeenCalledTimes(2);
  });
});
