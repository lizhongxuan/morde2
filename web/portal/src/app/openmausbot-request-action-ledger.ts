export type OpenMausBotRequestActionState = 'dispatching' | 'submitted' | 'unknown';

export type OpenMausBotRequestAction = {
  key: string;
  scope: string;
  botID: string;
  conversationID: string;
  requestID: string;
  messageID?: string;
  state: OpenMausBotRequestActionState;
  createdAt: number;
  updatedAt: number;
};

export type OpenMausBotRequestActionIdentity = Pick<OpenMausBotRequestAction,
  'scope' | 'botID' | 'conversationID' | 'requestID'>;

export type RequestReference = OpenMausBotRequestActionIdentity & { messageID: string; at: number };

export interface OpenMausBotRequestActionLedger {
  recent(scope: string): Promise<RequestReference[]>;
  read(input: OpenMausBotRequestActionIdentity): Promise<OpenMausBotRequestAction | null>;
  begin(input: OpenMausBotRequestActionIdentity & { messageID: string }, now?: number): Promise<{ claimed: boolean; action: OpenMausBotRequestAction }>;
  setState(input: OpenMausBotRequestActionIdentity, state: OpenMausBotRequestActionState, now?: number): Promise<OpenMausBotRequestAction | null>;
  resolve(input: OpenMausBotRequestActionIdentity & { messageID: string }): Promise<void>;
  discardUnsent(action: OpenMausBotRequestAction): Promise<void>;
}

const databaseName = 'morde-openmausbot-request-actions-v1';
const storeName = 'unresolved-actions';
const recentStore = 'recent-references';

// Keep only bounded identifiers. Titles, targets and answers must always come
// from a fresh, authorized server read, including after a lost response.
function references(value: unknown, scope: string): RequestReference[] {
  if (!Array.isArray(value)) return [];
  return value.filter((row) => row?.scope === scope && Number.isSafeInteger(row.at) &&
    [row.botID, row.conversationID, row.requestID, row.messageID].every((id) =>
      typeof id === 'string' && /^[A-Za-z0-9_.:-]{1,128}$/u.test(id))).slice(0, 20);
}

function actionKey(input: OpenMausBotRequestActionIdentity) {
  return JSON.stringify([input.scope, input.botID, input.conversationID, input.requestID]);
}

function fallbackAction(input: OpenMausBotRequestActionIdentity): OpenMausBotRequestAction {
  const key = actionKey(input);
  return { ...input, key, state: 'unknown', createdAt: 0, updatedAt: 0 };
}

function parseAction(value: unknown, input: OpenMausBotRequestActionIdentity): OpenMausBotRequestAction | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const row = value as Partial<OpenMausBotRequestAction>;
  if (row.key !== actionKey(input)) return null;
  if (row.scope !== input.scope || row.botID !== input.botID || row.conversationID !== input.conversationID || row.requestID !== input.requestID) {
    return fallbackAction(input);
  }
  if (row.state !== 'dispatching' && row.state !== 'submitted' && row.state !== 'unknown') return fallbackAction(input);
  if (!Number.isSafeInteger(row.createdAt) || !Number.isSafeInteger(row.updatedAt)) return fallbackAction(input);
  return row as OpenMausBotRequestAction;
}

function openDatabase(): Promise<IDBDatabase> {
  if (typeof indexedDB === 'undefined') return Promise.reject(new Error('此设备不支持本地请求状态存储，操作尚未提交。'));
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(databaseName, 2);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains(recentStore)) request.result.createObjectStore(recentStore);
      if (!request.result.objectStoreNames.contains(storeName)) request.result.createObjectStore(storeName, { keyPath: 'key' });
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error('无法打开本地请求状态存储。'));
    request.onblocked = () => reject(new Error('本地请求状态存储正被其他窗口占用，请关闭其他 Morde 窗口后重试。'));
  });
}

export class IndexedDBOpenMausBotRequestActionLedger implements OpenMausBotRequestActionLedger {
  async recent(scope: string) {
    const db = await openDatabase();
    try {
      return await new Promise<RequestReference[]>((resolve, reject) => {
        const request = db.transaction(recentStore).objectStore(recentStore).get(scope);
        request.onsuccess = () => resolve(references(request.result, scope));
        request.onerror = () => reject(request.error);
      });
    } finally { db.close(); }
  }

  async read(input: OpenMausBotRequestActionIdentity) {
    const db = await openDatabase();
    try {
      return await new Promise<OpenMausBotRequestAction | null>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readonly');
        const request = transaction.objectStore(storeName).get(actionKey(input));
        let result: OpenMausBotRequestAction | null = null;
        request.onsuccess = () => {
          result = request.result === undefined ? null : parseAction(request.result, input) ?? fallbackAction(input);
        };
        request.onerror = () => reject(request.error ?? new Error('无法读取本地请求状态。'));
        transaction.oncomplete = () => resolve(result);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法读取本地请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法读取本地请求状态。'));
      });
    } finally { db.close(); }
  }

  async begin(input: OpenMausBotRequestActionIdentity & { messageID: string }, now = Date.now()) {
    const db = await openDatabase();
    try {
      return await new Promise<{ claimed: boolean; action: OpenMausBotRequestAction }>((resolve, reject) => {
        const transaction = db.transaction([storeName, recentStore], 'readwrite');
        const store = transaction.objectStore(storeName);
        const request = store.get(actionKey(input));
        let result: { claimed: boolean; action: OpenMausBotRequestAction } | null = null;
        request.onsuccess = () => {
          const existing = request.result === undefined ? null : parseAction(request.result, input) ?? fallbackAction(input);
          if (existing) {
            result = { claimed: false, action: existing };
            return;
          }
          const action: OpenMausBotRequestAction = { ...input, key: actionKey(input), state: 'dispatching', createdAt: now, updatedAt: now };
          const { scope, botID, conversationID, requestID, messageID } = input;
          const recent = transaction.objectStore(recentStore);
          const lookup = recent.get(scope);
          lookup.onsuccess = () => {
            const previous = references(lookup.result, scope);
            // The peer may have already reconciled and removed its lock
            // between our preflight GET and this transaction.
            if (previous.some((ref) => actionKey(ref) === action.key && ref.messageID === messageID)) {
              result = { claimed: false, action: fallbackAction(input) };
              return;
            }
            store.add(action);
            recent.put([{ scope, botID, conversationID, requestID, messageID, at: now }, ...previous.slice(0, 19)], scope);
            result = { claimed: true, action };
          };
        };
        request.onerror = () => reject(request.error ?? new Error('无法检查本地请求状态。'));
        transaction.oncomplete = () => result ? resolve(result) : reject(new Error('无法保存本地请求状态。'));
        transaction.onerror = () => reject(transaction.error ?? new Error('无法保存本地请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法保存本地请求状态。'));
      });
    } finally { db.close(); }
  }

  async setState(input: OpenMausBotRequestActionIdentity, state: OpenMausBotRequestActionState, now = Date.now()) {
    const db = await openDatabase();
    try {
      return await new Promise<OpenMausBotRequestAction | null>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        const store = transaction.objectStore(storeName);
        const request = store.get(actionKey(input));
        let result: OpenMausBotRequestAction | null = null;
        request.onsuccess = () => {
          const existing = request.result === undefined ? null : parseAction(request.result, input) ?? fallbackAction(input);
          if (!existing) return;
          result = { ...existing, state, updatedAt: now };
          store.put(result);
        };
        request.onerror = () => reject(request.error ?? new Error('无法读取本地请求状态。'));
        transaction.oncomplete = () => resolve(result);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法保存本地请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法保存本地请求状态。'));
      });
    } finally { db.close(); }
  }

  async resolve(input: OpenMausBotRequestActionIdentity & { messageID: string }) {
    return this.remove(input, undefined);
  }

  async discardUnsent(action: OpenMausBotRequestAction) {
    return this.remove(action, action.createdAt);
  }

  private async remove(input: OpenMausBotRequestActionIdentity & { messageID?: string }, unsentAt: number | undefined) {
    const db = await openDatabase();
    try {
      await new Promise<void>((resolve, reject) => {
        const transaction = db.transaction([storeName, recentStore], 'readwrite');
        const store = transaction.objectStore(storeName);
        const read = store.get(actionKey(input));
        read.onsuccess = () => {
          if (read.result === undefined) return;
          const row = parseAction(read.result, input);
          if (!row || (row.messageID && row.messageID !== input.messageID)) {
            transaction.abort();
            return;
          }
          if (unsentAt !== undefined) {
            if (row.createdAt !== unsentAt || row.state !== 'dispatching') return;
            const recent = transaction.objectStore(recentStore);
            const lookup = recent.get(input.scope);
            lookup.onsuccess = () => recent.put(references(lookup.result, input.scope)
              .filter((ref) => actionKey(ref) !== row.key || ref.at !== unsentAt), input.scope);
          }
          store.delete(row.key);
        };
        transaction.oncomplete = () => resolve();
        transaction.onerror = () => reject(transaction.error ?? new Error('无法清除已核对的本地请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法清除已核对的本地请求状态。'));
      });
    } finally { db.close(); }
  }
}

export const openMausBotRequestActionLedger: OpenMausBotRequestActionLedger = new IndexedDBOpenMausBotRequestActionLedger();
