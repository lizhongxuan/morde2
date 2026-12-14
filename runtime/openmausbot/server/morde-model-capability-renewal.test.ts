import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMordeModelLease } from "./morde-model-capability.ts";

const old = "morde-model-cap-v1." + "a".repeat(43), next = "morde-model-cap-v1." + "b".repeat(43);
const interval = 21 * 60_000;
beforeEach(() => {
  vi.useFakeTimers();
  vi.stubEnv("OMB_MORDE_MANAGED", "1");
  vi.stubEnv("OMB_MORDE_BRIDGE_TOKEN", "synthetic-old");
  vi.stubEnv("OMB_MORDE_MODEL_GATEWAY_URL", "http://127.0.0.1:2345/api/model/v1");
});
afterEach(() => { vi.useRealTimers(); vi.unstubAllEnvs(); vi.unstubAllGlobals(); });

describe("personal managed model lease", () => {
  it("waits for active calls, uses the rotated bridge and releases its timer", async () => {
    const fetcher = vi.fn(async () => Response.json({ capability: next }));
    vi.stubGlobal("fetch", fetcher);
    const mask = vi.fn();
    const controller = new AbortController();
    const lease = createMordeModelLease(old, controller.signal, mask);
    expect(await lease.begin()).toBe(old);
    await vi.advanceTimersByTimeAsync(interval);
    expect(fetcher).not.toHaveBeenCalled();
    vi.stubEnv("OMB_MORDE_BRIDGE_TOKEN", "synthetic-new");
    lease.end();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(await lease.begin()).toBe(next);
    lease.end();
    expect(mask).toHaveBeenCalledExactlyOnceWith(next);
    expect(fetcher).toHaveBeenCalledExactlyOnceWith(new URL("http://127.0.0.1:2345/api/model/v1/openmausbot/renew-capability"),
      expect.objectContaining({ method: "POST", redirect: "error", headers: {
        "X-Morde-OpenMausBot-Capability": "synthetic-new", "X-Morde-Model-Capability": old,
      } }));
    controller.abort();
    await vi.advanceTimersByTimeAsync(interval);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("does not transfer delegation or routine credentials, or send personal tokens off-host", async () => {
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    for (const prefix of ["morde-routine-model-cap-v1.", "morde-coordination-model-cap-v1."]) {
      const lease = createMordeModelLease(prefix + "a".repeat(43), new AbortController().signal, vi.fn());
      await vi.advanceTimersByTimeAsync(interval);
      lease.close();
    }
    vi.stubEnv("OMB_MORDE_MODEL_GATEWAY_URL", "https://model.example/api/model/v1");
    const lease = createMordeModelLease(old, new AbortController().signal, vi.fn());
    await vi.advanceTimersByTimeAsync(interval);
    lease.close();
    expect(fetcher).not.toHaveBeenCalled();
  });
});
