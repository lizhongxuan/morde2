import { IDBFactory } from 'fake-indexeddb';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  IndexedDBOpenMausBotRoutineLedger,
  type OpenMausBotRoutineOperationInput,
} from './openmausbot-routine-ledger';

const createInput: OpenMausBotRoutineOperationInput = {
  scope: JSON.stringify(['https://morde.test', 'user-1']),
  requestID: '9c74ad46-7e9c-4c89-b815-67364fa57e31',
  kind: 'create',
  botID: 'bot_0123456789abcdef0123456789abcdef',
  name: '每日整理',
  prompt: '整理今天的待办',
  schedule: { type: 'daily', time: '09:00', weekdays: [0, 1, 2, 3, 4, 5, 6] },
};

describe('OpenMausBot routine operation ledger', () => {
  beforeEach(() => {
    vi.stubGlobal('indexedDB', new IDBFactory());
  });

  it('atomically claims one identical create across windows and preserves the request for recovery', async () => {
    const first = new IndexedDBOpenMausBotRoutineLedger();
    const second = new IndexedDBOpenMausBotRoutineLedger();
    const claims = await Promise.all([first.begin(createInput, 100), second.begin(createInput, 101)]);

    expect(claims.filter((claim) => claim.claimed)).toHaveLength(1);
    expect(claims.filter((claim) => !claim.claimed)).toHaveLength(1);
    const restarted = new IndexedDBOpenMausBotRoutineLedger();
    expect(await restarted.list(createInput.scope)).toMatchObject([{ ...createInput, state: 'dispatching', createdAt: 100 }]);
    await restarted.setState(createInput.scope, createInput.requestID, 'unknown', 110);
    expect(await first.list(createInput.scope)).toMatchObject([{ ...createInput, state: 'unknown', updatedAt: 110 }]);
  });

  it('rejects reuse of an operation ID with a different payload', async () => {
    const ledger = new IndexedDBOpenMausBotRoutineLedger();
    await ledger.begin(createInput, 100);

    await expect(ledger.begin({ ...createInput, prompt: '运行不同的计划' }, 101)).rejects.toThrow('已用于其他计划操作');
  });

  it('keeps create and run identities separate by request ID and account scope', async () => {
    const ledger = new IndexedDBOpenMausBotRoutineLedger();
    await ledger.begin(createInput, 100);
    await ledger.begin({ ...createInput, scope: JSON.stringify(['https://morde.test', 'user-2']) }, 101);
    await ledger.begin({ scope: createInput.scope, requestID: '6ddac43c-8594-4d0b-a626-9ec50f5d1177', kind: 'run',
      botID: createInput.botID, routineID: 'routine_a', expectedUpdatedAt: 1765000000000 }, 102);

    expect(await ledger.list(createInput.scope)).toHaveLength(2);
    expect(await ledger.list(JSON.stringify(['https://morde.test', 'user-2']))).toHaveLength(1);
  });

  it('fails closed when IndexedDB is unavailable', async () => {
    vi.stubGlobal('indexedDB', undefined);
    const ledger = new IndexedDBOpenMausBotRoutineLedger();

    await expect(ledger.begin(createInput)).rejects.toThrow('操作尚未提交');
    await expect(ledger.list(createInput.scope)).rejects.toThrow('操作尚未提交');
  });
});
