import { api, unwrapApiResponse } from '../api/client';
import type { components } from '../api/schema';

export type ConversationPreference = components['schemas']['OpenMausBotConversationPreference'];
export type PreferencePatch = components['schemas']['PatchOpenMausBotConversationPreferencesRequest'];

export function listConversationPreferences(botID: string) {
  return api.GET('/api/bots/{id}/conversation-preferences', { params: { path: { id: botID } } }).then(unwrapApiResponse);
}

export function saveConversationPreferences(input: { botID: string; conversationID: string; patch: PreferencePatch }) {
  return api.PATCH('/api/bots/{id}/conversations/{conversation_id}/preferences', {
    params: { path: { id: input.botID, conversation_id: input.conversationID } },
    body: input.patch,
  }).then(unwrapApiResponse);
}

export function forkConversation(input: { botID: string; conversationID: string; idempotencyKey: string }) {
  return api.POST('/api/bots/{id}/conversations/{conversation_id}/forks', {
    params: {
      path: { id: input.botID, conversation_id: input.conversationID },
      header: { 'Idempotency-Key': input.idempotencyKey },
    },
  }).then(unwrapApiResponse);
}
