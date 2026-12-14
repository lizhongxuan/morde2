export type OpenMausBotOutboxState = 'pending' | 'sending' | 'accepted' | 'queued' | 'unknown' | 'queue_full' | 'rejected';

export type OpenMausBotOutboxEntry = {
  botID: string;
  conversationID: string;
  clientMessageID: string;
  idempotencyKey: string;
  text: string;
  delegated_bot_ids?: string[];
  workspace_file?: import('./openmausbot-attachment').WorkspaceReference;
  state: OpenMausBotOutboxState;
  createdAt: number;
  sendingAt?: number;
  attemptID?: string;
  error?: string;
};

export interface OpenMausBotOutboxStorage {
  read(scope: string): Promise<OpenMausBotOutboxEntry[]>;
  update(scope: string, change: (items: OpenMausBotOutboxEntry[]) => OpenMausBotOutboxEntry[]): Promise<OpenMausBotOutboxEntry[]>;
}

const databaseName = 'morde-openmausbot-message-outbox-v1';
const storeName = 'account-state';
const staleSendingAfterMs = 2 * 60 * 1000;

function openDatabase(): Promise<IDBDatabase> {
  if (typeof indexedDB === 'undefined') return Promise.reject(new Error('此设备不支持离线消息存储，消息尚未发送。'));
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(databaseName, 1);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains(storeName)) request.result.createObjectStore(storeName);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error('无法打开本地待发送消息。'));
    request.onblocked = () => reject(new Error('本地消息存储正在升级，请关闭其他 Morde 窗口后重试。'));
  });
}

export class IndexedDBOpenMausBotOutbox implements OpenMausBotOutboxStorage {
  async read(scope: string): Promise<OpenMausBotOutboxEntry[]> {
    const db = await openDatabase();
    try {
      return await new Promise((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        const store = transaction.objectStore(storeName);
        const request = store.get(scope);
        let result: OpenMausBotOutboxEntry[] = [];
        request.onsuccess = () => {
          const stored = Array.isArray(request.result) ? request.result as OpenMausBotOutboxEntry[] : [];
          result = recoverStaleOpenMausBotSendingEntries(stored, Date.now());
          if (result !== stored) store.put(result, scope);
        };
        request.onerror = () => reject(request.error ?? new Error('无法读取本地待发送消息。'));
        transaction.oncomplete = () => resolve(result);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法读取本地待发送消息。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法读取本地待发送消息。'));
      });
    } finally { db.close(); }
  }

  async update(scope: string, change: (items: OpenMausBotOutboxEntry[]) => OpenMausBotOutboxEntry[]): Promise<OpenMausBotOutboxEntry[]> {
    const db = await openDatabase();
    try {
      return await new Promise((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        const store = transaction.objectStore(storeName);
        const request = store.get(scope);
        let result: OpenMausBotOutboxEntry[] = [];
        request.onsuccess = () => {
          try {
            result = change((request.result as OpenMausBotOutboxEntry[] | undefined) ?? []);
            store.put(result, scope);
          } catch (error) {
            transaction.abort();
            reject(error);
          }
        };
        request.onerror = () => reject(request.error ?? new Error('无法保存本地待发送消息。'));
        transaction.oncomplete = () => resolve(result);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法保存本地待发送消息。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法保存本地待发送消息。'));
      });
    } finally { db.close(); }
  }
}

export function recoverStaleOpenMausBotSendingEntries(entries: OpenMausBotOutboxEntry[], now: number): OpenMausBotOutboxEntry[] {
  let changed = false;
  const recovered = entries.map((entry) => {
    const startedAt = entry.sendingAt ?? entry.createdAt;
    if (entry.state !== 'sending' || !Number.isFinite(startedAt) || now - startedAt < staleSendingAfterMs) return entry;
    changed = true;
    const recoveredEntry = { ...entry, state: 'unknown' as const };
    delete recoveredEntry.sendingAt;
    delete recoveredEntry.attemptID;
    return recoveredEntry;
  });
  return changed ? recovered : entries;
}

// Recheck only while an active transmission could become stale. Reading the
// queue may release an expired claim but never starts a network request.
export function nextOutboxRecovery(entries: OpenMausBotOutboxEntry[] | undefined): number | false {
  let next = Infinity;
  for (const entry of entries ?? []) {
    if (entry.state !== 'sending') continue;
    const started = entry.sendingAt ?? entry.createdAt;
    if (Number.isFinite(started)) next = Math.min(next, started + staleSendingAfterMs);
  }
  return Number.isFinite(next) ? Math.max(100, next - Date.now()) : false;
}

export const openMausBotMessageOutbox: OpenMausBotOutboxStorage = new IndexedDBOpenMausBotOutbox();

export function openMausBotOutboxScope(userID: string): string {
  return JSON.stringify([window.location.origin, userID]);
}
