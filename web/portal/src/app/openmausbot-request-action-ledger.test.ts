import { IDBFactory } from 'fake-indexeddb';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  IndexedDBOpenMausBotRequestActionLedger,
  type OpenMausBotRequestActionIdentity,
} from './openmausbot-request-action-ledger';

const identity: OpenMausBotRequestActionIdentity = {
  scope: JSON.stringify(['https://morde.test', 'user-1']),
  botID: 'bot-1',
  conversationID: 'conversation-1',
  requestID: 'request-1',
};

describe('OpenMausBot request action ledger', () => {
  beforeEach(() => {
    vi.stubGlobal('indexedDB', new IDBFactory());
  });

  it('atomically claims a request once across concurrent windows', async () => {
    const firstWindow = new IndexedDBOpenMausBotRequestActionLedger();
    const secondWindow = new IndexedDBOpenMausBotRequestActionLedger();

    const claims = await Promise.all([
      firstWindow.begin(identity, 100),
      secondWindow.begin(identity, 101),
    ]);

    expect(claims.filter((claim) => claim.claimed)).toHaveLength(1);
    expect(claims.filter((claim) => !claim.claimed)).toHaveLength(1);
    expect(await firstWindow.read(identity)).toMatchObject({ ...identity, state: 'dispatching' });
  });

  it('persists the lock across ledger instances and scopes it to the account and request', async () => {
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();
    await ledger.begin(identity, 100);
    await ledger.setState(identity, 'unknown', 110);

    const restartedClient = new IndexedDBOpenMausBotRequestActionLedger();
    expect(await restartedClient.read(identity)).toMatchObject({ ...identity, state: 'unknown', updatedAt: 110 });
    expect(await restartedClient.read({ ...identity, scope: JSON.stringify(['https://morde.test', 'user-2']) })).toBeNull();
    expect(await restartedClient.read({ ...identity, requestID: 'request-2' })).toBeNull();
  });

  it('fails closed when IndexedDB is unavailable', async () => {
    vi.stubGlobal('indexedDB', undefined);
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();

    await expect(ledger.begin(identity)).rejects.toThrow('不支持本地请求状态存储');
    await expect(ledger.read(identity)).rejects.toThrow('不支持本地请求状态存储');
  });
});
