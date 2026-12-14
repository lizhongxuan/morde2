import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from '../api/client';
import { ProjectBotSpace } from './ProjectBotSpace';

const projectID = 'j1234567';
const actorID = 'u1234567';
const member = { project_id: projectID, user_id: actorID, role: 'member' as const, version: 1 };
const data = {
  project_id: projectID, actor_id: actorID, space_id: '00000000-0000-4000-8000-000000000003',
  role: 'member' as const, budget_configured: false, conversation_enabled: false as const,
};
const summary = (client: QueryClient, serviceID = 'one', id = projectID, actor = actorID) =>
  <QueryClientProvider client={client}><ProjectBotSpace actorID={actor} projectID={id}
    member={{ ...member, project_id: id, user_id: actor }} serviceID={serviceID} budgetVersion={1} /></QueryClientProvider>;

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe('Project Bot space', () => {
  it.each([
    { actor_id: 'u7654321' }, { project_id: 'j7654321' }, { role: 'owner' },
    { space_id: 'invalid' }, { budget_configured: 'yes' }, { conversation_enabled: true },
  ])('withholds identity and billing facts on inconsistent responses %j', async change => {
    vi.spyOn(api, 'GET').mockResolvedValue({ data: { ...data, ...change }, response: new Response() } as never);
    render(summary(new QueryClient()));
    expect(await screen.findByText(/暂时无法核对项目空间/u)).toBeInTheDocument();
    expect(screen.queryByText(/我的身份|项目预算未配置|项目预算已配置/u)).not.toBeInTheDocument();
  });

  it('drops cached facts on denied revalidation and permits a fresh explicit retry', async () => {
    const client = new QueryClient();
    const get = vi.spyOn(api, 'GET').mockResolvedValue({ data, response: new Response() });
    render(summary(client));
    await screen.findByText('项目预算未配置');
    get.mockResolvedValueOnce({ error: { message: 'private denial' }, response: new Response(null, { status: 403 }) } as never);
    await act(async () => { await client.invalidateQueries(); });
    const retry = await screen.findByRole('button', { name: '重新核对空间' });
    expect(screen.queryByText(/我的身份|项目预算未配置|private denial/u)).not.toBeInTheDocument();
    await userEvent.setup().click(retry);
    await screen.findByText('项目预算未配置');
    expect(get).toHaveBeenCalledTimes(3);
  });

  it.each([['two', projectID, actorID], ['one', 'j7654321', actorID], ['one', projectID, 'u7654321']])(
    'clears the previous result immediately after a scope change', async (service, project, actor) => {
      const client = new QueryClient();
      const get = vi.spyOn(api, 'GET').mockResolvedValueOnce({ data, response: new Response() })
        .mockImplementation(() => new Promise(() => {}));
      const view = render(summary(client));
      await screen.findByText('项目预算未配置');
      view.rerender(summary(client, service, project, actor));
      expect(get).toHaveBeenCalledTimes(2);
      expect(screen.queryByText(/我的身份|项目预算未配置/u)).not.toBeInTheDocument();
    });
});
