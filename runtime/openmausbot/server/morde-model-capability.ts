import { currentMordeBridgeToken } from "./morde-bridge-rotation.ts";

const MODEL_CAPABILITY = /^morde-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;
const COORDINATION_MODEL_CAPABILITY = /^morde-coordination-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;
const ROUTINE_MODEL_CAPABILITY = /^morde-routine-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;

export function validMordeModelCapability(value: unknown): value is string {
  return typeof value === "string" && (MODEL_CAPABILITY.test(value) || ROUTINE_MODEL_CAPABILITY.test(value) || COORDINATION_MODEL_CAPABILITY.test(value));
}

export function isMordeRoutineModelCapability(value: unknown): value is string {
  return typeof value === "string" && value.startsWith("morde-routine-model-cap-v1.");
}

// Only a personal direct send may renew. Runtime credentials never enter model
// payloads or transcripts, and rotation is serialized with chat completions.
export function createMordeModelLease(initial: string, signal: AbortSignal, mask: (token: string) => void) {
  let token = initial;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let pending: Promise<void> | undefined;
  let busy = false;
  let closed = false;
  const eligible = MODEL_CAPABILITY.test(initial) && process.env.OMB_MORDE_MANAGED === "1";
  const schedule = (delay: number) => {
    if (closed || signal.aborted || !eligible) return;
    timer = setTimeout(() => {
      if (busy) { schedule(5_000); return; }
      pending = renew().then(() => schedule(21 * 60_000), () => schedule(60_000)).finally(() => { pending = undefined; });
    }, delay);
    timer.unref();
  };
  const renew = async () => {
    const bridge = currentMordeBridgeToken(process.env);
    const url = new URL(process.env.OMB_MORDE_MODEL_GATEWAY_URL ?? "");
    if (!bridge || url.protocol !== "http:" || !["127.0.0.1", "[::1]"].includes(url.hostname) ||
        url.username || url.password || url.search || url.hash || !/^\/api\/model\/v1\/?$/u.test(url.pathname)) throw new Error("Renewal unavailable");
    url.pathname = "/api/model/v1/openmausbot/renew-capability";
    const result = await fetch(url, {
      method: "POST", redirect: "error", signal: AbortSignal.any([signal, AbortSignal.timeout(5_000)]),
      headers: { "X-Morde-OpenMausBot-Capability": bridge, "X-Morde-Model-Capability": token },
    });
    if (!result.ok) throw new Error("Renewal unavailable");
    const data = await result.json() as { capability?: unknown };
    if (closed || signal.aborted || typeof data.capability !== "string" || !MODEL_CAPABILITY.test(data.capability) ||
        data.capability === token) throw new Error("Renewal unavailable");
    token = data.capability;
    mask(token);
  };
  const close = () => {
    closed = true;
    clearTimeout(timer);
    signal.removeEventListener("abort", close);
  };
  signal.addEventListener("abort", close, { once: true });
  schedule(21 * 60_000);
  return {
    async begin() {
      busy = true;
      await pending;
      signal.throwIfAborted();
      if (closed) throw new Error("Model turn ended");
      return token;
    },
    end() { busy = false; },
    close,
  };
}
