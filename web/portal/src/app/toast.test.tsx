import { useState } from 'react';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Link, MemoryRouter, useLocation } from 'react-router';
import { ToastNoticeCenter, ToastProvider, ToastRouteBoundary, useToast } from './toast';
import { FloatingNotice } from '../components/FloatingError';
import { Modal } from '../components/Modal';

function TriggerActionToast({ action }: { action: () => void }) {
  const { notify } = useToast();
  return <button type="button" onClick={() => notify('网络暂不可用', 'error', { label: '重试', onClick: action })}>显示错误</button>;
}

function ModalWithNotice({ retry = () => {} }: { retry?: () => void } = {}) {
  const [open, setOpen] = useState(false);
  return <><TriggerActionToast action={retry} /><button type="button" onClick={() => setOpen(true)}>打开弹窗</button>
    {open && <Modal title="测试弹窗" onClose={() => setOpen(false)}><p>弹窗内容</p></Modal>}
  </>;
}

function RouteScopedError() {
  const { notify } = useToast();
  const location = useLocation();
  return <><button type="button" onClick={() => notify('当前页面读取失败', 'error')}>显示页面错误</button>
    <Link to="/goals?view=monitors">条件监控</Link><span>{location.pathname}</span></>;
}

describe('ToastProvider', () => {
  afterEach(cleanup);

  it('shows one global error in a reserved banner with its recovery action', async () => {
    const user = userEvent.setup();
    const retry = vi.fn();
    render(<ToastProvider><ToastNoticeCenter autoOpenErrors /><main data-testid="page-layout"><TriggerActionToast action={retry} /></main></ToastProvider>);

    await user.click(screen.getByRole('button', { name: '显示错误' }));

    const alert = await screen.findByRole('alert');
    expect(alert.closest('.error-notice-region')).toBeInTheDocument();
    expect(alert.closest('.error-notice-overlay')).not.toBeInTheDocument();
    expect(screen.getByTestId('page-layout')).not.toContainElement(alert);
    await user.click(within(alert).getByRole('button', { name: '重试' }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it('keeps the latest error in the reserved banner and page notices inline', async () => {
    const user = userEvent.setup();
    const retry = vi.fn();
    render(<ToastProvider><ToastNoticeCenter /><main data-testid="page-layout"><TriggerActionToast action={retry} /><FloatingNotice>云端状态待确认</FloatingNotice></main></ToastProvider>);

    await user.click(screen.getByRole('button', { name: '显示错误' }));
    const alert = screen.getByRole('alert');
    expect(alert.closest('.error-notice-region')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('云端状态待确认');
    expect(screen.getByTestId('page-layout')).toContainElement(screen.getByRole('status'));
    expect(document.querySelector('.toast-region')).toBeNull();
    expect(screen.getByTestId('page-layout')).not.toContainElement(alert);
    await user.click(within(alert).getByRole('button', { name: '重试' }));
    expect(retry).toHaveBeenCalledOnce();
    expect(screen.getByRole('alert')).toHaveTextContent('网络暂不可用');
  });

  it('moves the global error and its recovery action into the active modal', async () => {
    const user = userEvent.setup();
    const retry = vi.fn();
    render(<ToastProvider><ToastNoticeCenter autoOpenErrors /><ModalWithNotice retry={retry} /></ToastProvider>);
    await user.click(screen.getByRole('button', { name: '显示错误' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('网络暂不可用');

    await user.click(screen.getByRole('button', { name: '打开弹窗' }));
    const dialog = screen.getByRole('dialog', { name: '测试弹窗' });
    const alert = within(dialog).getByRole('alert');
    expect(alert.closest('.error-notice-region')).toBeInTheDocument();
    expect(dialog).toContainElement(alert);
    await user.click(within(alert).getByRole('button', { name: '重试' }));
    expect(retry).toHaveBeenCalledOnce();
    await user.click(within(screen.getByRole('dialog', { name: '测试弹窗' })).getByRole('button', { name: '关闭' }));
    await user.click(screen.getByRole('button', { name: '关闭错误提示' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('clears a page-scoped error when navigation changes the page', async () => {
    const user = userEvent.setup();
    render(<MemoryRouter initialEntries={['/assistant']}><ToastProvider><ToastRouteBoundary /><ToastNoticeCenter />
      <RouteScopedError />
    </ToastProvider></MemoryRouter>);

    await user.click(screen.getByRole('button', { name: '显示页面错误' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('当前页面读取失败');

    await user.click(screen.getByRole('link', { name: '条件监控' }));
    expect(await screen.findByText('/goals')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
