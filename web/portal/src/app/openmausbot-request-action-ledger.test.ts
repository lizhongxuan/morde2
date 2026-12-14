import { IDBFactory } from 'fake-indexeddb';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  IndexedDBOpenMausBotRequestActionLedger,
  type OpenMausBotRequestActionIdentity,
} from './openmausbot-request-action-ledger';

const identity: OpenMausBotRequestActionIdentity & { messageID: string } = {
  messageID: 'message-1',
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

  it('rejects a stale second window even after the first window cleared its settled lock', async () => {
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();
    await ledger.begin(identity, 100);
    await expect(ledger.resolve({ ...identity, messageID: 'different' })).rejects.toThrow();
    expect(await ledger.read(identity)).not.toBeNull();
    await ledger.resolve(identity);
    expect(await ledger.read(identity)).toBeNull();
    const peer = new IndexedDBOpenMausBotRequestActionLedger();
    expect((await peer.begin(identity)).claimed).toBe(false);
    expect(await peer.recent(identity.scope)).toEqual([{ ...identity, at: 100 }]);
    expect(await peer.recent('another-user')).toEqual([]);
  });

  it('can release an unsent claim without creating a phantom decision', async () => {
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();
    const claim = await ledger.begin(identity, 100);
    await ledger.discardUnsent(claim.action);
    expect(await ledger.recent(identity.scope)).toEqual([]);
    expect((await ledger.begin(identity, 101)).claimed).toBe(true);
    await ledger.discardUnsent(claim.action);
    expect(await ledger.read(identity)).toMatchObject({ createdAt: 101 });
    await ledger.setState(identity, 'unknown');
    await ledger.discardUnsent({ ...claim.action, createdAt: 101 });
    expect(await ledger.read(identity)).toMatchObject({ state: 'unknown' });
  });

  it('bounds history independently of unresolved locks', async () => {
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();
    for (let i = 0; i < 23; i++) await ledger.begin({ ...identity, requestID: `request-${i}` }, i);
    const rows = await ledger.recent(identity.scope);
    expect(rows).toHaveLength(20);
    expect(rows[0]?.at).toBe(22);
    expect(rows.at(-1)?.at).toBe(3);
    expect((await ledger.begin(identity)).claimed).toBe(false);
  });

  it('fails closed when IndexedDB is unavailable', async () => {
    vi.stubGlobal('indexedDB', undefined);
    const ledger = new IndexedDBOpenMausBotRequestActionLedger();

    await expect(ledger.begin(identity)).rejects.toThrow('不支持本地请求状态存储');
    await expect(ledger.read(identity)).rejects.toThrow('不支持本地请求状态存储');
  });
});
