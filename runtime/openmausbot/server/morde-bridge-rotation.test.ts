import { createHash } from "node:crypto";
import { chmodSync, mkdirSync, mkdtempSync, realpathSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test } from "vitest";

import { createMordeBridgeRotation, currentMordeBridgeToken } from "./morde-bridge-rotation.ts";

test("only a committed owner-bound rotation changes managed request and routine credentials", () => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "morde-rotation-")));
  const state = join(root, "instance.json");
  const journal = join(root, "instance.next");
  const first = "a".repeat(43);
  const second = "b".repeat(43);
  const env: NodeJS.ProcessEnv = {
    OMB_MORDE_MANAGED: "1", OMB_MORDE_BRIDGE_ROTATION: "1", OMB_MORDE_BRIDGE_TOKEN: first,
    HOME: join(root, "home"), OMB_DATA_DIR: join(root, "data"), OMB_PORT: "11000", OMB_WEBHOOK_PORT: "11001",
  };
  const prepare = (capability: string) => {
    writeFileSync(journal, JSON.stringify({ version: 1, port: 11000, webhook_port: 11001, capability }), { mode: 0o600 });
  };
  const marker = (role: string, capability: string) => {
    const dir = join(root, role);
    const hash = createHash("sha256").update(["morde2-openmausbot-owner-v1", role, dir, capability, 11000, 11001].join("\0"));
    writeFileSync(join(dir, ".morde2-openmausbot-owner"), hash.digest("hex") + "\n", { mode: 0o600 });
  };
  let bridge: ReturnType<typeof createMordeBridgeRotation>;
  try {
    for (const role of ["home", "data"]) {
      mkdirSync(join(root, role), { mode: 0o700 });
      marker(role, first);
    }
    prepare(first);
    renameSync(journal, state);
    const managed: NodeJS.ProcessEnv = { ...env, OMB_MORDE_BRIDGE_DIGEST: createHash("sha256").update(first).digest("hex") };
    delete managed.OMB_MORDE_BRIDGE_TOKEN;
    expect(() => createMordeBridgeRotation({ ...managed, OMB_MORDE_BRIDGE_DIGEST: "0".repeat(64) })).toThrow();
    const privateBridge = createMordeBridgeRotation(managed);
    expect(currentMordeBridgeToken(managed)).toBe(first);
    expect(currentMordeBridgeToken({ ...managed })).toBeUndefined();
    expect(JSON.stringify(managed)).not.toContain(first);
    bridge = createMordeBridgeRotation(env);
    prepare(second);
    marker("data", second);
    expect(bridge?.current()).toBe(first);
    marker("home", second);
    expect(bridge?.current()).toBe(first);
    renameSync(journal, state);
    expect(bridge?.current()).toBe(second);
    expect(env.OMB_MORDE_BRIDGE_TOKEN).toBe(second);
    expect(currentMordeBridgeToken(managed)).toBe(second);
    expect(JSON.stringify(managed)).not.toContain(second);
    privateBridge?.close();
    expect(currentMordeBridgeToken(managed)).toBeUndefined();
    prepare(first);
    marker("data", first);
    renameSync(journal, state);
    expect(bridge?.current()).toBe("");
    marker("home", first);
    expect(bridge?.current()).toBe("");
    expect(env.OMB_MORDE_BRIDGE_TOKEN).toBe("");
    chmodSync(state, 0o644);
    expect(() => createMordeBridgeRotation({ ...env, OMB_MORDE_BRIDGE_TOKEN: first })).toThrow();
  } finally {
    bridge?.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test("standalone instances do not load manager state", () => {
  expect(createMordeBridgeRotation({ OMB_MORDE_BRIDGE_TOKEN: "a".repeat(43) })).toBeUndefined();
});
