import { createContext, type Dispatch, type SetStateAction } from 'react';

type TaskFilter = { userID: string; botID: string };
export const TaskFilterContext = createContext<[TaskFilter, Dispatch<SetStateAction<TaskFilter>>] | null>(null);

export type ConversationDraft = { text: string };
type Drafts = Record<string, ConversationDraft>;
export const ConversationDraftContext = createContext<[Drafts, Dispatch<SetStateAction<Drafts>>] | null>(null);

export function messageQueryKey(userID: string, botID: string, conversationID: string) { return ['openmausbot-messages', userID, botID, conversationID] as const; }
