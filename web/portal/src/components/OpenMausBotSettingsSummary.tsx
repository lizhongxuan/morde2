import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { getOpenMausBotSettingsSummary, setBotMemoryMode, setPrivateSkillMode } from '../app/openmausbot-settings-api';
import './OpenMausBotSettingsSummary.css';

export function OpenMausBotSettingsSummary({ userID, botID, onRetry, retrying = false }: {
  userID: string;
  botID: string;
  onRetry?: () => void;
  retrying?: boolean;
}) {
  const summary = useQuery({
    queryKey: ['openmausbot-settings-summary', userID, botID],
    queryFn: () => getOpenMausBotSettingsSummary(botID),
    enabled: Boolean(userID && botID),
    retry: false,
  });

  return <section className="omb-settings-summary" aria-labelledby="omb-settings-summary-title">
    <h3 id="omb-settings-summary-title">OpenMausBot 运行摘要</h3>
    <p>模型可在下方选择。仅展示技能名称和记忆索引大小，不显示正文。</p>
    {summary.isPending && <p role="status">正在读取后端摘要…</p>}
    {summary.isError && <div className="omb-settings-summary-error" role="alert">
      <p>暂时无法读取 OpenMausBot 摘要；Morde 中的名称和简介仍可单独修改。</p>
      {onRetry && <button type="button" className="button button-secondary" disabled={retrying} onClick={onRetry}>
        {retrying ? '正在重试…' : '重试读取模型设置'}
      </button>}
    </div>}
    {summary.isSuccess && <div className="omb-settings-summary-values" role="group" aria-label="Bot 设置摘要字段">
      <p><strong>Bot</strong><span>{summary.data.display_name || '未命名'}</span></p>
      <p><strong>模型 ID</strong><span>{summary.data.model_id ?? '未配置'}</span></p>
      {summary.data.memory_enabled !== undefined && <BotOption key={`${userID}:${botID}:${summary.data.memory_enabled}`}
        userID={userID} botID={botID} enabled={summary.data.memory_enabled} refreshing={summary.isFetching} />}
      <p><strong>Memory 索引</strong><span>{summary.data.memory_index_bytes.toLocaleString()} B</span></p>
      <div className="omb-settings-summary-row"><strong>Bot Skills</strong><span>
        {summary.data.skills.length
          ? summary.data.skills.every(skill => skill.revision) ? `${summary.data.skills.length} 个可管理技能` : summary.data.skills.filter(skill => !skill.revision).map((skill) => `${skill.name} · ${skill.enabled ? '已启用' : '已停用'}`).join('；')
          : summary.data.skills_complete ? '暂无 Bot 自有技能' : '上游未提供完整的 Bot 自有技能清单'}
        {!summary.data.skills_complete && summary.data.skills.length > 0 && <span className="omb-settings-summary-note">（列表可能不完整）</span>}
      </span></div>
      {summary.data.skills.map(skill => skill.revision && <BotOption key={`${userID}:${botID}:${skill.name}:${skill.revision}`}
        userID={userID} botID={botID} enabled={skill.enabled} refreshing={summary.isFetching} skill={{ name: skill.name, revision: skill.revision }} />)}
      <p><strong>工具与连接器</strong><span>文件读取需在下方单独授权。外部连接器未开放。</span></p>
    </div>}
  </section>;
}

function BotOption({ userID, botID, enabled, refreshing, skill }: {
  userID: string; botID: string; enabled: boolean; refreshing: boolean; skill?: { name: string; revision: string };
}) {
  const client = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const change = useMutation({
    mutationFn: () => skill ? setPrivateSkillMode(botID, skill.name, skill.revision, !enabled) : setBotMemoryMode(botID, !enabled),
    retry: false,
    onSettled: () => client.invalidateQueries({ queryKey: ['openmausbot-settings-summary', userID, botID], exact: true }),
  });
  const action = skill ? (enabled ? '暂停技能' : '恢复技能') : (enabled ? '停用记忆' : '启用记忆');
  return <div className="omb-settings-summary-row">
    <strong style={{ overflowWrap: 'anywhere' }}>{skill?.name ?? '记忆'}</strong>
    <div>
      <span>{enabled ? '已启用' : '已停用'}</span>
      {!confirm && <button type="button" className="omb-inline-action" aria-label={skill ? `${action} ${skill.name}` : action} disabled={refreshing}
        onClick={() => setConfirm(true)}>{action}</button>}
      {confirm && <>
        <p>单独生效，关闭设置不会撤销。{skill ? '只影响当前 Bot。' : enabled ? '已有记忆仍会保留。' : '后续对话可使用已有记忆。'}</p>
        <button type="button" className="omb-inline-action" disabled={change.isPending || refreshing}
          onClick={() => change.mutate()}>{change.isPending ? '正在核对…' : `确认${action}`}</button>
        <button type="button" className="omb-inline-action" disabled={change.isPending}
          onClick={() => { setConfirm(false); change.reset(); }}>保持原设置</button>
      </>}
      {change.isError && <p role="alert">未能确认修改。请在 Bot 空闲时核对当前设置后再试。</p>}
      {change.isSuccess && !refreshing && <p role="status">当前值与修改不一致，请重新核对。</p>}
    </div>
  </div>;
}
