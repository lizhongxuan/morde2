import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getOpenMausBotSettingsSummary, type OpenMausBotSettingsSummary as SettingsSummary } from '../app/openmausbot-settings-api';
import { OpenMausBotSettingsSummary } from './OpenMausBotSettingsSummary';

vi.mock('../app/openmausbot-settings-api', () => ({ getOpenMausBotSettingsSummary: vi.fn() }));

const botID = 'bot_0123456789abcdef0123456789abcdef';
const summary: SettingsSummary = {
  bot_id: botID, display_name: '需求助手', model_id: 'p1234567', skills: [{ name: 'release-notes', enabled: true }],
  skills_complete: true, memory_index_bytes: 2048, tools: [], tools_available: false, tools_blocked_by: ['T09', 'T10'],
};

function renderSummary() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  return render(<QueryClientProvider client={client}><OpenMausBotSettingsSummary userID="u1234567" botID={botID} /></QueryClientProvider>);
}

beforeEach(() => { vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue(summary); });
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('OpenMausBot settings summary', () => {
  it('shows the model and read-only Bot skill and memory index summary', async () => {
    renderSummary();
    expect(await screen.findByText('p1234567')).toBeInTheDocument();
    expect(screen.getByText(/模型可在下方选择/u)).toBeInTheDocument();
    expect(screen.getByText('release-notes · 已启用')).toBeInTheDocument();
    expect(screen.getByText('2,048 B')).toBeInTheDocument();
    expect(screen.getByText(/尚未接入（依赖 T09\/T10 权限边界）/u)).toBeInTheDocument();
    expect(screen.queryByText(/MEMORY\.md|提示词|API key|secret/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(getOpenMausBotSettingsSummary).toHaveBeenCalledWith(botID);
  });

  it('explains that a partial skills list is incomplete', async () => {
    vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue({ ...summary, skills_complete: false });
    renderSummary();
    expect(await screen.findByText(/列表可能不完整/u)).toBeInTheDocument();
  });

  it('does not present the summary when the upstream request fails', async () => {
    vi.mocked(getOpenMausBotSettingsSummary).mockRejectedValue(new Error('offline'));
    renderSummary();
    expect(await screen.findByRole('alert')).toHaveTextContent('暂时无法读取 OpenMausBot 摘要');
    expect(screen.queryByText('p1234567')).not.toBeInTheDocument();
  });
});
