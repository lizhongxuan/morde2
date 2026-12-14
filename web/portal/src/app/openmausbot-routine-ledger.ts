export type OpenMausBotRoutineScheduleInput =
  | { type: 'once'; at: number }
  | { type: 'daily'; time: string; weekdays: number[] };

export type OpenMausBotRoutineOperationInput =
  | {
    scope: string;
    requestID: string;
    kind: 'create';
    botID: string;
    name: string;
    prompt: string;
    schedule: OpenMausBotRoutineScheduleInput;
  }
  | {
    scope: string;
    requestID: string;
    kind: 'run';
    botID: string;
    routineID: string;
    expectedUpdatedAt: number;
  };

export type OpenMausBotRoutineOperation = OpenMausBotRoutineOperationInput & {
  key: string;
  state: 'dispatching' | 'unknown';
  createdAt: number;
  updatedAt: number;
};

export interface OpenMausBotRoutineLedger {
  list(scope: string): Promise<OpenMausBotRoutineOperation[]>;
  begin(input: OpenMausBotRoutineOperationInput, now?: number): Promise<{ claimed: boolean; operation: OpenMausBotRoutineOperation }>;
  setState(scope: string, requestID: string, state: OpenMausBotRoutineOperation['state'], now?: number): Promise<OpenMausBotRoutineOperation | null>;
  resolve(scope: string, requestID: string): Promise<void>;
}

const databaseName = 'morde-openmausbot-routine-operations-v1';
const storeName = 'unresolved-operations';

function operationKey(scope: string, requestID: string) {
  return JSON.stringify([scope, requestID]);
}

function stableJSON(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(stableJSON).join(',')}]`;
  if (value && typeof value === 'object') {
    return `{${Object.entries(value).sort(([left], [right]) => left.localeCompare(right))
      .map(([key, nested]) => `${JSON.stringify(key)}:${stableJSON(nested)}`).join(',')}}`;
  }
  return JSON.stringify(value);
}

function validSchedule(value: unknown): value is OpenMausBotRoutineScheduleInput {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const row = value as Record<string, unknown>;
  if (row.type === 'once') {
    return Object.keys(row).length === 2 && Number.isSafeInteger(row.at) && Number(row.at) > 0;
  }
  return row.type === 'daily' && Object.keys(row).length === 3 && typeof row.time === 'string' &&
    /^([01]\d|2[0-3]):[0-5]\d$/.test(row.time) && Array.isArray(row.weekdays) && row.weekdays.length === 7 &&
    row.weekdays.every((day, index) => day === index);
}

function isOperationInput(value: unknown): value is OpenMausBotRoutineOperationInput {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const row = value as Partial<OpenMausBotRoutineOperationInput>;
  if (typeof row.scope !== 'string' || row.scope.length < 1 || row.scope.length > 512 ||
    typeof row.requestID !== 'string' || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(row.requestID) ||
    typeof row.botID !== 'string' || !/^bot_[a-f0-9]{32}$/.test(row.botID)) return false;
  if (row.kind === 'create') {
    return typeof row.name === 'string' && row.name.trim().length > 0 && row.name.length <= 120 &&
      typeof row.prompt === 'string' && row.prompt.trim().length > 0 && row.prompt.length <= 20_000 && validSchedule(row.schedule);
  }
  return row.kind === 'run' && typeof row.routineID === 'string' && /^[A-Za-z0-9_.:-]{1,128}$/.test(row.routineID) &&
    Number.isSafeInteger(row.expectedUpdatedAt) && Number(row.expectedUpdatedAt) > 0;
}

function parseOperation(value: unknown): OpenMausBotRoutineOperation | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const row = value as Partial<OpenMausBotRoutineOperation>;
  const { key, state, createdAt, updatedAt, ...input } = row;
  if (!isOperationInput(input) || key !== operationKey(input.scope, input.requestID) ||
    (state !== 'dispatching' && state !== 'unknown') || !Number.isSafeInteger(createdAt) || !Number.isSafeInteger(updatedAt)) return null;
  return row as OpenMausBotRoutineOperation;
}

function openDatabase(): Promise<IDBDatabase> {
  if (typeof indexedDB === 'undefined') return Promise.reject(new Error('此设备不支持本地请求状态存储，计划操作尚未提交。'));
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(databaseName, 1);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains(storeName)) {
        const store = request.result.createObjectStore(storeName, { keyPath: 'key' });
        store.createIndex('scope', 'scope', { unique: false });
      }
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error('无法打开本地计划请求状态。'));
    request.onblocked = () => reject(new Error('本地计划请求状态正被其他窗口占用，请关闭其他 Morde 窗口后重试。'));
  });
}

export class IndexedDBOpenMausBotRoutineLedger implements OpenMausBotRoutineLedger {
  async list(scope: string) {
    const db = await openDatabase();
    try {
      return await new Promise<OpenMausBotRoutineOperation[]>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readonly');
        const request = transaction.objectStore(storeName).index('scope').getAll(scope);
        let items: OpenMausBotRoutineOperation[] = [];
        request.onsuccess = () => {
          const rows = request.result as unknown[];
          if (rows.some((row) => !parseOperation(row))) {
            reject(new Error('本地存在无法核对的计划请求，操作仍未确认。'));
            return;
          }
          items = rows.map((row) => parseOperation(row)!).sort((left, right) => left.createdAt - right.createdAt);
        };
        request.onerror = () => reject(request.error ?? new Error('无法读取本地计划请求状态。'));
        transaction.oncomplete = () => resolve(items);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法读取本地计划请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法读取本地计划请求状态。'));
      });
    } finally { db.close(); }
  }

  async begin(input: OpenMausBotRoutineOperationInput, now = Date.now()) {
    if (!isOperationInput(input)) throw new Error('计划操作请求无效，尚未提交。');
    const db = await openDatabase();
    try {
      return await new Promise<{ claimed: boolean; operation: OpenMausBotRoutineOperation }>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        const store = transaction.objectStore(storeName);
        const request = store.get(operationKey(input.scope, input.requestID));
        let result: { claimed: boolean; operation: OpenMausBotRoutineOperation } | null = null;
        request.onsuccess = () => {
          if (request.result !== undefined) {
            const existing = parseOperation(request.result);
            if (!existing || stableJSON(existing) !== stableJSON({ ...input, key: operationKey(input.scope, input.requestID), state: existing.state,
              createdAt: existing.createdAt, updatedAt: existing.updatedAt })) {
              reject(new Error('此请求编号已用于其他计划操作，请先核对原操作结果。'));
              transaction.abort();
              return;
            }
            result = { claimed: false, operation: existing };
            return;
          }
          const operation: OpenMausBotRoutineOperation = {
            ...input, key: operationKey(input.scope, input.requestID), state: 'dispatching', createdAt: now, updatedAt: now,
          };
          store.add(operation);
          result = { claimed: true, operation };
        };
        request.onerror = () => reject(request.error ?? new Error('无法检查本地计划请求状态。'));
        transaction.oncomplete = () => result ? resolve(result) : reject(new Error('无法保存本地计划请求状态。'));
        transaction.onerror = () => reject(transaction.error ?? new Error('无法保存本地计划请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法保存本地计划请求状态。'));
      });
    } finally { db.close(); }
  }

  async setState(scope: string, requestID: string, state: OpenMausBotRoutineOperation['state'], now = Date.now()) {
    const db = await openDatabase();
    try {
      return await new Promise<OpenMausBotRoutineOperation | null>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        const store = transaction.objectStore(storeName);
        const key = operationKey(scope, requestID);
        const request = store.get(key);
        let operation: OpenMausBotRoutineOperation | null = null;
        request.onsuccess = () => {
          if (request.result === undefined) return;
          const existing = parseOperation(request.result);
          if (!existing) {
            reject(new Error('本地计划请求状态无法核对，操作仍未确认。'));
            transaction.abort();
            return;
          }
          operation = { ...existing, state, updatedAt: now };
          store.put(operation);
        };
        request.onerror = () => reject(request.error ?? new Error('无法读取本地计划请求状态。'));
        transaction.oncomplete = () => resolve(operation);
        transaction.onerror = () => reject(transaction.error ?? new Error('无法更新本地计划请求状态。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法更新本地计划请求状态。'));
      });
    } finally { db.close(); }
  }

  async resolve(scope: string, requestID: string) {
    const db = await openDatabase();
    try {
      await new Promise<void>((resolve, reject) => {
        const transaction = db.transaction(storeName, 'readwrite');
        transaction.objectStore(storeName).delete(operationKey(scope, requestID));
        transaction.oncomplete = () => resolve();
        transaction.onerror = () => reject(transaction.error ?? new Error('无法清除已核对的计划请求。'));
        transaction.onabort = () => reject(transaction.error ?? new Error('无法清除已核对的计划请求。'));
      });
    } finally { db.close(); }
  }
}

export const openMausBotRoutineLedger: OpenMausBotRoutineLedger = new IndexedDBOpenMausBotRoutineLedger();
