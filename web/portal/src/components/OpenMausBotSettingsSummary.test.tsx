import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getOpenMausBotSettingsSummary, setBotMemoryMode, setPrivateSkillMode, type OpenMausBotSettingsSummary as SettingsSummary } from '../app/openmausbot-settings-api';
import { OpenMausBotSettingsSummary } from './OpenMausBotSettingsSummary';

vi.mock('../app/openmausbot-settings-api', () => ({ getOpenMausBotSettingsSummary: vi.fn(), setBotMemoryMode: vi.fn(), setPrivateSkillMode: vi.fn() }));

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
    expect(screen.getByText(/外部连接器未开放/u)).toBeInTheDocument();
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

it('changes only the selected Bot after confirmation and reads the actual mode back', async () => {
  vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValueOnce({ ...summary, memory_enabled: true })
    .mockResolvedValue({ ...summary, memory_enabled: false });
  renderSummary();
  fireEvent.click(await screen.findByRole('button', { name: '停用记忆' }));
  fireEvent.click(screen.getByText('保持原设置'));
  expect(setBotMemoryMode).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('停用记忆'));
  fireEvent.click(screen.getByText('确认停用记忆'));
  await waitFor(() => expect(setBotMemoryMode).toHaveBeenCalledWith(botID, false));
  expect(await screen.findByText('启用记忆')).toBeInTheDocument();
  expect(getOpenMausBotSettingsSummary).toHaveBeenCalledTimes(2);
});

it('pins pause confirmation to one reviewed private skill and its revision', async () => {
  const revision = 'a'.repeat(64);
  vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValueOnce({ ...summary, skills: [{ name: 'review', enabled: true, revision }] })
    .mockResolvedValue({ ...summary, skills: [{ name: 'review', enabled: false, revision: 'b'.repeat(64) }] });
  renderSummary();
  fireEvent.click(await screen.findByRole('button', { name: '暂停技能 review' }));
  fireEvent.click(screen.getByText('确认暂停技能'));
  expect(await screen.findByRole('button', { name: '恢复技能 review' })).toBeInTheDocument();
  expect(setPrivateSkillMode).toHaveBeenCalledWith(botID, 'review', revision, false);
});

it('distinguishes reviewed skills, read-only entries and unavailable settings without exposing revisions', async () => {
  const revision = 'c'.repeat(64);
  vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue({
    ...summary, skills: [...summary.skills, { name: 'paused', enabled: false, revision }, { name: 'pending', enabled: false }],
  });
  renderSummary();
  expect(await screen.findByText('1 个可管理，2 个只读')).toBeInTheDocument();
  expect(screen.getByText('pending · 已停用')).toBeInTheDocument();
  expect(screen.getByText('已暂停')).toBeInTheDocument();
  expect(screen.getByText(/不支持导入或编辑/u)).toBeInTheDocument();
  expect(screen.getByText(/仅可查看索引大小/u)).toBeInTheDocument();
  expect(screen.getByText(/不显示或编辑记忆正文/u)).toBeInTheDocument();
  expect(screen.getByText(/工作区文件读取需在下方单独授权/u)).toBeInTheDocument();
  expect(screen.getByText(/暂不开放写入或执行命令/u)).toBeInTheDocument();
  expect(screen.getByText(/外部连接器未开放/u)).toBeInTheDocument();
  expect(screen.getAllByRole('button')).toHaveLength(1);
  expect(screen.getByRole('button', { name: '恢复技能 paused' })).toBeInTheDocument();
  expect(screen.queryByText(/c{64}|T09|T10/u)).not.toBeInTheDocument();
});

it('retains the failed restoration notice when the refreshed skill becomes read-only', async () => {
  const revision = 'd'.repeat(64);
  vi.mocked(getOpenMausBotSettingsSummary)
    .mockResolvedValueOnce({ ...summary, skills: [{ name: 'review', enabled: false, revision }] })
    .mockResolvedValue({ ...summary, skills: [{ name: 'review', enabled: false }] });
  vi.mocked(setPrivateSkillMode).mockRejectedValueOnce(new Error('untrusted upstream message'));
  renderSummary();
  fireEvent.click(await screen.findByRole('button', { name: '恢复技能 review' }));
  fireEvent.click(screen.getByText('确认恢复技能'));
  expect(await screen.findByRole('alert')).toHaveTextContent('未能确认技能「review」的修改');
  expect(screen.getByText('review · 已停用')).toBeInTheDocument();
  expect(screen.queryByRole('button')).not.toBeInTheDocument();
  expect(screen.queryByText(/untrusted upstream message/u)).not.toBeInTheDocument();
  expect(setPrivateSkillMode).toHaveBeenCalledExactlyOnceWith(botID, 'review', revision, true);
  expect(getOpenMausBotSettingsSummary).toHaveBeenCalledTimes(2);
});

it('does not treat a write response alone as proof of a successful mode change', async () => {
  vi.mocked(getOpenMausBotSettingsSummary).mockResolvedValue({ ...summary, memory_enabled: false });
  renderSummary();
  fireEvent.click(await screen.findByRole('button', { name: '启用记忆' }));
  fireEvent.click(screen.getByText('确认启用记忆'));
  expect(await screen.findByText(/当前值与修改不一致/u)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: '启用记忆' })).toBeInTheDocument();
  expect(setBotMemoryMode).toHaveBeenCalledExactlyOnceWith(botID, true);
});
