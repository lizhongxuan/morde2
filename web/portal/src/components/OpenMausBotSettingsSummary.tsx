import { useQuery } from '@tanstack/react-query';
import { getOpenMausBotSettingsSummary } from '../app/openmausbot-settings-api';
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
    <p>摘要内容来自 Bot 后端。模型可在下方选择；技能和 Memory 正文仍只读且不会展示。</p>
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
      <p><strong>Memory 索引</strong><span>{summary.data.memory_index_bytes.toLocaleString()} B</span></p>
      <div className="omb-settings-summary-row"><strong>Bot Skills</strong><span>
        {summary.data.skills.length
          ? summary.data.skills.map((skill) => `${skill.name} · ${skill.enabled ? '已启用' : '已停用'}`).join('；')
          : summary.data.skills_complete ? '暂无 Bot 自有技能' : '上游未提供完整的 Bot 自有技能清单'}
        {!summary.data.skills_complete && summary.data.skills.length > 0 && <span className="omb-settings-summary-note">（列表可能不完整）</span>}
      </span></div>
      <p><strong>工具与连接器</strong><span>尚未接入（依赖 T09/T10 权限边界）</span></p>
    </div>}
  </section>;
}
