import { useQuery } from '@tanstack/react-query';
import { api } from '../api/client';
import type { ProjectMember } from '../app/project-api';
import { MordeIcon } from '../components/MordeIcon';

type Props = {
  serviceID: string;
  actorID: string;
  projectID: string;
  member: ProjectMember;
  budgetVersion: number;
};

const roleNames = { owner: '负责人', member: '成员', viewer: '只读成员' } as const;
const spaceID = /^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/u;

// Project identity is resolved by the authenticated service. The renderer
// never supplies a speaker, role, space, or billing account to the endpoint.
export function ProjectBotSpace({ serviceID, actorID, projectID, member, budgetVersion }: Props) {
  const validMember = Boolean(serviceID && actorID && projectID && member.project_id === projectID &&
    member.user_id === actorID && Object.hasOwn(roleNames, member.role) && member.version > 0);
  const summary = useQuery({
    queryKey: ['openmausbot-project-space', serviceID, actorID, projectID, member.role, member.version, budgetVersion],
    enabled: validMember,
    gcTime: 0, retry: false, refetchOnMount: 'always', refetchOnWindowFocus: 'always', refetchInterval: 30_000,
    queryFn: async ({ signal }) => {
      const { data, response } = await api.GET('/api/projects/{id}/openmausbot/space', {
        params: { path: { id: projectID } }, signal, cache: 'no-store',
      });
      if (response.status !== 200 || !data || data.project_id !== projectID || data.actor_id !== actorID ||
          !spaceID.test(data.space_id) || data.role !== member.role || data.conversation_enabled !== false ||
          typeof data.budget_configured !== 'boolean') {
        throw new Error('无法核对项目 Bot 空间。');
      }
      // Do not store the raw response, membership identifier or budget amount.
      return { role: roleNames[data.role], budgetConfigured: data.budget_configured };
    },
  });
  if (!validMember) return null;
  const current = summary.isSuccess && !summary.isFetching && !summary.isPlaceholderData && !summary.isPaused;
  return <section className="project-bot-space" aria-label="项目 Bot 空间">
    <div className="project-bot-space-title"><MordeIcon name="users" /><strong>项目 Bot 空间</strong></div>
    {current ? <>
      <span>我的身份 · {summary.data.role}</span>
      <span>{summary.data.budgetConfigured ? '项目预算已配置' : '项目预算未配置'}</span>
      <span className="project-bot-space-state">Bot 共享对话未开通</span>
    </> : summary.isPending || summary.isFetching ? <span>正在核对成员身份和项目预算…</span>
      : <><span>暂时无法核对项目空间。请确认你仍是项目成员。</span>
        <button type="button" className="button button-small button-secondary" onClick={() => void summary.refetch()}>重新核对空间</button></>}
  </section>;
}
