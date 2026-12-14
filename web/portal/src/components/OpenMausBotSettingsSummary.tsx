import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { getOpenMausBotSettingsSummary, setBotMemoryMode, setPrivateSkillMode, type OpenMausBotSettingsSummary as SettingsSummary } from '../app/openmausbot-settings-api';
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
    <p>服务支持切换时，模型可在下方选择。技能和记忆开关需单独确认。</p>
    {summary.isPending && <p role="status">正在读取后端摘要…</p>}
    {summary.isError && <div className="omb-settings-summary-error" role="alert">
      <p>暂时无法读取 OpenMausBot 摘要。名称和简介仍可单独修改。</p>
      {onRetry && <button type="button" className="button button-secondary" disabled={retrying} onClick={onRetry}>
        {retrying ? '正在重试…' : '重试读取模型设置'}
      </button>}
    </div>}
    {summary.isSuccess && <SettingsValues key={`${userID}:${botID}`} userID={userID} data={summary.data} refreshing={summary.isFetching} />}
  </section>;
}

type Option = { enabled: boolean; skill?: { name: string; revision: string } };

function SettingsValues({ userID, data, refreshing }: { userID: string; data: SettingsSummary; refreshing: boolean }) {
  const client = useQueryClient();
  const botID = data.bot_id;
  const change = useMutation({
    mutationFn: ({ skill, enabled }: Option) => skill
      ? setPrivateSkillMode(botID, skill.name, skill.revision, enabled)
      : setBotMemoryMode(botID, enabled),
    retry: false,
    onSettled: () => client.invalidateQueries({ queryKey: ['openmausbot-settings-summary', userID, botID], exact: true }),
  });
  const pending = refreshing || change.isPending;
  const editable = data.skills.filter(skill => skill.revision).length;
  const changed = change.variables;
  const current = changed?.skill ? data.skills.find(skill => skill.name === changed.skill?.name)?.enabled : data.memory_enabled;
  return <div className="omb-settings-summary-values" role="group" aria-label="Bot 设置摘要字段">
    <p><strong>Bot</strong><span>{data.display_name || '未命名'}</span></p>
    <p><strong>模型 ID</strong><span>{data.model_id ?? '未配置'}</span></p>
    {data.memory_enabled === undefined
      ? <p><strong>记忆</strong><span>未返回启停状态，仅可查看索引大小。</span></p>
      : <BotOption key={`memory:${data.memory_enabled}`} enabled={data.memory_enabled} pending={pending} onChange={change.mutate} />}
    <p><strong>记忆索引</strong><span><span>{data.memory_index_bytes.toLocaleString()} B</span>
      <span className="omb-settings-summary-note">不显示或编辑记忆正文。停用记忆会保留已有内容。</span>
    </span></p>
    <p><strong>私有技能</strong><span>
      {data.skills.length
        ? `${editable} 个可管理，${data.skills.length - editable} 个只读`
        : data.skills_complete ? '暂无私有技能' : '未取得技能清单'}
      {!data.skills_complete && data.skills.length > 0 && <span className="omb-settings-summary-note">列表可能不完整</span>}
      <span className="omb-settings-summary-note">仅可恢复在此暂停且审核后未变更的技能。不支持导入或编辑。</span>
    </span></p>
    {data.skills.map(skill => skill.revision
      ? <BotOption key={`${skill.name}:${skill.revision}`} enabled={skill.enabled} pending={pending} onChange={change.mutate}
          skill={{ name: skill.name, revision: skill.revision }} />
      : <p key={skill.name}><strong>只读</strong><span>{skill.name} · {skill.enabled ? '已启用' : '已停用'}</span></p>)}
    {change.isPending && <p className="omb-settings-summary-notice" role="status">正在核对设置…</p>}
    {change.isError && <p className="omb-settings-summary-notice" role="alert">
      未能确认{changed?.skill ? `技能「${changed.skill.name}」` : '记忆'}的修改。请核对当前状态，在 Bot 空闲时再试。
    </p>}
    {change.isSuccess && !refreshing && changed && current !== changed.enabled &&
      <p className="omb-settings-summary-notice" role="status">当前值与修改不一致，请重新核对。</p>}
    <p><strong>工具</strong><span>工作区文件读取需在下方单独授权。暂不开放写入或执行命令。</span></p>
    <p><strong>连接器</strong><span>外部连接器未开放，无法添加或授权。</span></p>
  </div>;
}

function BotOption({ enabled, pending, skill, onChange }: Option & { pending: boolean; onChange: (option: Option) => void }) {
  const [confirm, setConfirm] = useState(false);
  const action = skill ? (enabled ? '暂停技能' : '恢复技能') : (enabled ? '停用记忆' : '启用记忆');
  return <div className="omb-settings-summary-row">
    <strong>{skill?.name ?? '记忆'}</strong>
    <div>
      <span>{enabled ? '已启用' : skill ? '已暂停' : '已停用'}</span>
      {!confirm && <button type="button" className="omb-inline-action" aria-label={skill ? `${action} ${skill.name}` : action} disabled={pending}
        onClick={() => setConfirm(true)}>{action}</button>}
      {confirm && <>
        <p>单独生效，关闭设置不会撤销。{skill ? '只影响当前 Bot。' : enabled ? '已有记忆仍会保留。' : '后续对话可使用已有记忆。'}</p>
        <button type="button" className="omb-inline-action" disabled={pending}
          onClick={() => { setConfirm(false); onChange({ enabled: !enabled, skill }); }}>{pending ? '正在核对…' : `确认${action}`}</button>
        <button type="button" className="omb-inline-action" disabled={pending}
          onClick={() => setConfirm(false)}>保持原设置</button>
      </>}
    </div>
  </div>;
}
