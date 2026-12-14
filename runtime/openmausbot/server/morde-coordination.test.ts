import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { coordinationCapability, coordinationTool } from "./morde-coordination.ts";

const id = "bot_0123456789abcdef0123456789abcdef";
const bridge = "synthetic-bridge";
const executionId = "generation-1";

beforeEach(() => {
  vi.stubEnv("OMB_MORDE_OWNER_ID", "u1234567");
  vi.stubEnv("OMB_MORDE_MODEL_GATEWAY_URL", "http://127.0.0.1:1234/api/model/v1");
});
afterEach(() => { vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

describe("Morde managed coordination", () => {
  it("offers no model-controlled arguments and dispatches only once to the selected users", async () => {
    const fetcher = vi.fn(async () => Response.json({ botIds: [id] }));
    vi.stubGlobal("fetch", fetcher);
    const dispatch = vi.fn(async () => true);
    const tool = coordinationTool({ executionId, current: () => true, bridge: () => bridge, dispatch });
    const call = (args = {}) => tool.execute("coordinate_bots", args, "call", new AbortController().signal);
    expect((await call({ message: "override", botIds: [id] })).ok).toBe(false);
    expect(fetcher).not.toHaveBeenCalled();
    const results = await Promise.all([call(), call()]);
    expect(results.map(r => r.ok)).toEqual([true, false]);
    expect(dispatch).toHaveBeenCalledExactlyOnceWith([id], expect.any(AbortSignal));
    expect(fetcher).toHaveBeenCalledTimes(1);
    const [url, init] = fetcher.mock.calls[0] as unknown as [URL, RequestInit];
    expect(url.href).toBe("http://127.0.0.1:1234/api/model/v1/openmausbot/coordination-capability");
    expect(init.redirect).toBe("error");
    expect(init.headers).toMatchObject({ "X-Morde-OpenMausBot-Capability": bridge });
    expect(JSON.parse(String(init.body))).toEqual({ ownerId: "u1234567", executionId });
  });

  it("refuses an expired execution or a duplicate selection", async () => {
    for (const revoke of [true, false]) {
      let active = true;
      vi.stubGlobal("fetch", async () => {
        active = !revoke;
        return Response.json({ botIds: revoke ? [id] : [id, id] });
      });
      const dispatch = vi.fn(async () => true);
      const tool = coordinationTool({ executionId, current: () => active, bridge: () => bridge, dispatch });
      expect((await tool.execute("coordinate_bots", {}, "call", new AbortController().signal)).ok).toBe(false);
      expect(dispatch).not.toHaveBeenCalled();
    }
  });

  it("requires an independent child capability and rejects nonlocal gateways", async () => {
    for (const prefix of ["morde-model-cap-v1.", "morde-routine-model-cap-v1."]) {
      vi.stubGlobal("fetch", async () => Response.json({ capability: prefix + "a".repeat(43) }));
      await expect(coordinationCapability(executionId, bridge)).rejects.toThrow();
    }
    const capability = "morde-coordination-model-cap-v1." + "a".repeat(43);
    const fetcher = vi.fn(async () => Response.json({ capability }));
    vi.stubGlobal("fetch", fetcher);
    await expect(coordinationCapability(executionId, bridge)).resolves.toBe(capability);
    vi.stubEnv("OMB_MORDE_MODEL_GATEWAY_URL", "https://model.example/api/model/v1");
    await expect(coordinationCapability(executionId, bridge)).rejects.toThrow();
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});
