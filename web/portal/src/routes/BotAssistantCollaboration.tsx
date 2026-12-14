import { useState } from 'react';
import type { OpenMausBot } from '../app/openmausbot-api';
import { Modal } from '../components/Modal';

export function BotAssistantCollaboration({ bots, primary, saved, pending, onSave, onClose }: {
  bots: OpenMausBot[]; primary: OpenMausBot; saved: string[]; pending: boolean;
  onSave: (ids: string[], draft?: string) => void; onClose: () => void;
}) {
  const [selected, setSelected] = useState(saved);
  const candidates = bots.filter(bot => bot.state === 'active' && bot.id !== primary.id);
  const chosen = candidates.filter(bot => selected.includes(bot.id));
  const missing = chosen.length !== selected.length;
  const ambiguous = chosen.some(bot => bots.filter(other => other.name.trim() === bot.name.trim()).length > 1);
  const prompt = chosen.map(bot => JSON.stringify(bot.name)).join('、');
  return <Modal title="Bot 协作" onClose={onClose} closeDisabled={pending}>
    <div className="omb-dialog">
      <p>由 {primary.name} 主持对话。选择常用协作者后，可以把协作请求加入草稿，检查后再发送。</p>
      <p>保存名单不会共享历史或授予权限。实际委派和结果可在任务中查看。</p>
      {saved.some(id => !selected.includes(id)) && <p role="alert">移除成员会撤销包含该成员的旧消息委派授权。重新添加成员也不会恢复旧授权。</p>}
      {!candidates.length && <p>暂无其他可用 Bot。可以先去 Bot 页面创建。</p>}
      {candidates.map(bot => <label key={bot.id} className="omb-resource-permission">
        <input type="checkbox" disabled={pending || (!selected.includes(bot.id) && selected.length >= 16)}
          checked={selected.includes(bot.id)} onChange={event => setSelected(event.target.checked
            ? [...selected, bot.id] : selected.filter(id => id !== bot.id))} />
        <span>{bot.name}{bot.description && <small> · {bot.description}</small>}</span>
      </label>)}
      {ambiguous && <p role="alert">存在同名 Bot。请先修改名称，以免请求指向错误的协作者。</p>}
      {missing && <p role="alert">部分已选 Bot 暂不可用。
        <button type="button" className="omb-inline-action" disabled={pending}
          onClick={() => setSelected(chosen.map(bot => bot.id))}>移除不可用的 Bot</button></p>}
      <div className="omb-dialog-actions">
        <button type="button" className="button button-secondary" disabled={pending || missing}
          onClick={() => onSave(selected)}>保存名单</button>
        <button type="button" className="button button-primary" disabled={pending || !chosen.length || missing || ambiguous}
          onClick={() => onSave(selected, `请在授权范围内邀请 ${prompt} 协作，核对各自的结果后汇总回复。`)}>保存并加入草稿</button>
      </div>
    </div>
  </Modal>;
}

export function ConfirmBotDelegation({ candidates, text, disabled, supportsTools, onConfirm, onClose }: {
  candidates: OpenMausBot[]; text: string; disabled: boolean; supportsTools?: boolean;
  onConfirm: (ids: string[]) => void; onClose: () => void;
}) {
  const [selected, setSelected] = useState<string[]>([]);
  const current = selected.filter(id => candidates.some(bot => bot.id === id));
  return <Modal title="委派本条消息" onClose={onClose}>
    <div className="omb-dialog omb-files-dialog">
      <p>从已保存名单中选择 1 至 4 个 Bot。仅共享本次委派内容，不开放对话历史或工作区文件。授权只对这条消息有效。</p>
      {supportsTools === false
        ? <p role="alert">主 Bot 当前模型不支持工具调用，无法发起委派。请取消并切换到支持工具调用的模型。</p>
        : <p>主 Bot 的模型须支持工具调用。只有主 Bot 调用协作工具后才会发起委派。</p>}
      <pre className="omb-file-preview">{text}</pre>
      {candidates.map(bot => <label className="omb-resource-permission" key={bot.id}>
        <input type="checkbox" checked={current.includes(bot.id)}
          disabled={current.length >= 4 && !current.includes(bot.id)}
          onChange={event => setSelected(event.target.checked ? [...current, bot.id] : current.filter(id => id !== bot.id))} />
        <span>{bot.name}{bot.description && <small> · {bot.description}</small>}</span>
      </label>)}
      <p>是否实际委派、执行进展和结果请在任务区核对。</p>
      <div className="omb-dialog-actions">
        <button className="button button-secondary" type="button" onClick={onClose}>取消</button>
        <button className="button button-primary" type="button" disabled={disabled || supportsTools === false || !current.length || current.length !== selected.length}
          onClick={() => onConfirm(current)}>确认授权并发送</button>
      </div>
    </div>
  </Modal>;
}
