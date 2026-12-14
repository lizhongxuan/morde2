import { api, unwrapApiResponse } from '../api/client';
import type { components } from '../api/schema';

export type WorkspaceReference = components['schemas']['OpenMausBotWorkspaceFileReference'];
export type WorkspaceFilePage = components['schemas']['OpenMausBotWorkspaceFilePage'];

export function fileMessageIdentity(text: string, file?: WorkspaceReference) {
  return JSON.stringify([text, file?.host_id, file?.workspace_id, file?.revision, file?.path, file?.size_bytes, file?.sha256]);
}

export function readWorkspaceFiles(botID: string, conversationID: string, signal: AbortSignal, body: {
  host_id: string; workspace_id: string; after?: string; revision?: number; file?: WorkspaceReference;
}) {
  return api.POST('/api/bots/{id}/conversations/{conversation_id}/workspace-files', {
    params: { path: { id: botID, conversation_id: conversationID } }, signal, body,
  }).then(unwrapApiResponse);
}
