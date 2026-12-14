import { afterEach, describe, expect, it, vi } from "vitest";

import { classifyRoutineFailure, dispatchRefusal } from "./routine-recovery.ts";
import { ROUTINE_MODEL_CAPABILITY_UNAVAILABLE, requestRoutineModelCapability, RoutineModelCapabilityUnavailableError } from "./routine-model-capability.ts";

const scope = { botId: "bot_0123456789abcdef0123456789abcdef", routineId: "routine-123", runId: "run-456", threadId: "thread-789" };
const ownerId = "u1234567";
const bridgeToken = "bridge-fixture-secret-that-must-not-leak";
const capability = `morde-routine-model-cap-v1.${"a".repeat(43)}`;
const env = {
  OMB_MORDE_OWNER_ID: ownerId,
  OMB_MORDE_BRIDGE_TOKEN: bridgeToken,
  OMB_MORDE_MODEL_GATEWAY_URL: "http://127.0.0.1:43210/api/model/v1",
};

afterEach(() => { vi.restoreAllMocks(); });

describe("Morde routine model capability acquisition", () => {
  it("posts the exact routine scope to the configured local gateway with bridge auth", async () => {
    const fetcher = vi.fn(async () => Response.json({ capability }));

    await expect(requestRoutineModelCapability(scope, { env, fetcher })).resolves.toBe(capability);

    expect(fetcher).toHaveBeenCalledTimes(1);
    const [url, init] = fetcher.mock.calls[0] as unknown as [URL, RequestInit];
    expect(url.href).toBe("http://127.0.0.1:43210/api/model/v1/openmausbot/routine-capability");
    expect(init).toMatchObject({ method: "POST", redirect: "error" });
    expect(init.headers).toEqual({
      "content-type": "application/json",
      "X-Morde-OpenMausBot-Capability": bridgeToken,
    });
    expect(JSON.parse(String(init.body))).toEqual({ ownerId, ...scope });
    expect(String(init.body)).not.toContain(bridgeToken);
  });

  it.each([
    ["owner identity is missing", { ...env, OMB_MORDE_OWNER_ID: "" }],
    ["owner identity is malformed", { ...env, OMB_MORDE_OWNER_ID: "owner-123" }],
    ["bridge credential is missing", { ...env, OMB_MORDE_BRIDGE_TOKEN: "" }],
    ["gateway is missing", { ...env, OMB_MORDE_MODEL_GATEWAY_URL: "" }],
    ["gateway is unsafe", { ...env, OMB_MORDE_MODEL_GATEWAY_URL: "http://gateway.example/api/model/v1" }],
  ])("fails closed when %s", async (_name, badEnv) => {
    const fetcher = vi.fn();
    await expect(requestRoutineModelCapability(scope, { env: badEnv, fetcher })).rejects.toThrow(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE);
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("fails closed without retrying when the gateway refuses, returns malformed JSON, or returns the wrong token", async () => {
    for (const fetcher of [
      vi.fn(async () => new Response("private refusal body", { status: 403 })),
      vi.fn(async () => new Response("invalid json", { status: 200 })),
      vi.fn(async () => Response.json({ capability: `morde-model-cap-v1.${"b".repeat(43)}` })),
      vi.fn(async () => { throw new Error(`network error ${bridgeToken}`); }),
    ]) {
      await expect(requestRoutineModelCapability(scope, { env, fetcher })).rejects.toThrow(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE);
      expect(fetcher).toHaveBeenCalledTimes(1);
    }
  });

  it("marks authorization failures as final routine refusals instead of retryable runtime errors", async () => {
    const fetcher = vi.fn(async () => new Response("private refusal body", { status: 403 }));
    let error: unknown;
    try { await requestRoutineModelCapability(scope, { env, fetcher }); }
    catch (caught) { error = caught; }

    expect(error).toBeInstanceOf(RoutineModelCapabilityUnavailableError);
    expect(dispatchRefusal(error)).toEqual({ cause: "refused" });
    expect(classifyRoutineFailure(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE, dispatchRefusal(error))).toEqual({ kind: "final" });
  });

  it("does not include bridge credentials or issued capabilities in thrown errors", async () => {
    const fetcher = vi.fn(async () => Response.json({ capability: "invalid-secret-response" }));
    let message = "";
    try { await requestRoutineModelCapability(scope, { env, fetcher }); }
    catch (error) { message = error instanceof Error ? error.message : String(error); }

    expect(message).toBe(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE);
    expect(message).not.toContain(bridgeToken);
    expect(message).not.toContain(capability);
  });
});
