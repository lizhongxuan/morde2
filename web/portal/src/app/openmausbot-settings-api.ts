import { ApiError, requestFetch } from '../api/client';

export type OpenMausBotSettingsSummary = {
  bot_id: string;
  display_name: string;
  model_id: string | null;
  skills: Array<{ name: string; enabled: boolean }>;
  skills_complete: boolean;
  memory_index_bytes: number;
  tools: [];
  tools_available: false;
  tools_blocked_by: Array<'T09' | 'T10'>;
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isSafeModelID(value: unknown): value is string {
  return typeof value === 'string' && /^[A-Za-z0-9][A-Za-z0-9._:/@+\u005B\u005D-]{0,199}$/.test(value) && !/^(sk|key|token|secret|api[-_]?key)[-_]/i.test(value);
}

function parseSettingsSummary(value: unknown, expectedBotID: string): OpenMausBotSettingsSummary | null {
  if (!isRecord(value) || value.bot_id !== expectedBotID || typeof value.display_name !== 'string' || !value.display_name.trim() || value.display_name.length > 80 ||
    !(value.model_id === undefined || value.model_id === null || isSafeModelID(value.model_id)) ||
    !Array.isArray(value.skills) || value.skills.length > 256 || typeof value.skills_complete !== 'boolean' ||
    !Number.isSafeInteger(value.memory_index_bytes) || (value.memory_index_bytes as number) < 0 || (value.memory_index_bytes as number) > 1_099_511_627_776 ||
    !Array.isArray(value.tools) || value.tools.length !== 0 || value.tools_available !== false ||
    !Array.isArray(value.tools_blocked_by) || value.tools_blocked_by.length === 0 ||
    !value.tools_blocked_by.every((item) => item === 'T09' || item === 'T10')) return null;
  const skills: OpenMausBotSettingsSummary['skills'] = [];
  const names = new Set<string>();
  for (const skill of value.skills) {
    if (!isRecord(skill) || typeof skill.name !== 'string' || skill.name.length > 64 || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(skill.name) ||
      typeof skill.enabled !== 'boolean' || names.has(skill.name)) return null;
    names.add(skill.name);
    skills.push({ name: skill.name, enabled: skill.enabled });
  }
  return {
    bot_id: value.bot_id,
    display_name: value.display_name,
    model_id: typeof value.model_id === 'string' ? value.model_id : null,
    skills,
    skills_complete: value.skills_complete,
    memory_index_bytes: value.memory_index_bytes as number,
    tools: [],
    tools_available: false,
    tools_blocked_by: value.tools_blocked_by as Array<'T09' | 'T10'>,
  };
}

export async function getOpenMausBotSettingsSummary(botID: string): Promise<OpenMausBotSettingsSummary> {
  const response = await requestFetch(`/api/bots/${encodeURIComponent(botID)}/settings-summary`);
  const payload: unknown = await response.json().catch(() => null);
  if (!response.ok) {
    const outer = isRecord(payload) ? payload : {};
    const raw = isRecord(outer.error) ? outer.error : {};
    throw new ApiError({
      message: typeof raw.message === 'string' ? raw.message : '暂时无法读取 OpenMausBot 设置摘要',
      code: typeof raw.code === 'string' ? raw.code : 'internal',
      status: response.status,
    });
  }
  const summary = parseSettingsSummary(payload, botID);
  if (!summary) throw new ApiError({ message: 'OpenMausBot 设置摘要与当前 Bot 不匹配', code: 'internal', status: 502 });
  return summary;
}
