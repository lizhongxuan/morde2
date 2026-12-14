import { isLoopback } from "./provider-key-check.ts";

import { currentMordeBridgeToken } from "./morde-bridge-rotation.ts";
import { validMordeModelCapability } from "./morde-model-capability.ts";

export const ROUTINE_MODEL_CAPABILITY_UNAVAILABLE = "This planned run could not start because Morde could not authorize its model request. Check the Morde connection and try again.";

export class RoutineModelCapabilityUnavailableError extends Error {
  readonly status = 403;
  readonly code = "morde_routine_model_capability_unavailable";

  constructor() {
    super(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE);
    this.name = "RoutineModelCapabilityUnavailableError";
  }
}

const OWNER_ID = /^u[a-z0-9]{7}$/u;
const IDENTIFIER = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,255}$/u;
const REQUEST_TIMEOUT_MS = 10_000;

export interface RoutineModelCapabilityScope {
  botId: string;
  routineId: string;
  runId: string;
  threadId: string;
}

export interface RoutineModelCapabilityRequestOptions {
  env?: NodeJS.ProcessEnv;
  fetcher?: typeof fetch;
}

function capabilityEndpoint(env: NodeJS.ProcessEnv): URL {
  const raw = env.OMB_MORDE_MODEL_GATEWAY_URL?.trim();
  if (!raw) throw new RoutineModelCapabilityUnavailableError();

  let url: URL;
  try { url = new URL(raw); }
  catch { throw new RoutineModelCapabilityUnavailableError(); }

  const basePath = url.pathname.replace(/\/+$/u, "");
  const localHttp = url.protocol === "http:" && isLoopback(url.hostname);
  if ((!localHttp && url.protocol !== "https:") || !basePath.endsWith("/api/model/v1") || url.username || url.password || url.search || url.hash) {
    throw new RoutineModelCapabilityUnavailableError();
  }
  url.pathname = `${basePath}/openmausbot/routine-capability`;
  return url;
}

export async function requestRoutineModelCapability(
  scope: RoutineModelCapabilityScope,
  options: RoutineModelCapabilityRequestOptions = {},
): Promise<string> {
  const env = options.env ?? process.env;
  const ownerId = env.OMB_MORDE_OWNER_ID?.trim();
  const bridgeToken = currentMordeBridgeToken(env)?.trim();
  if (!ownerId || !OWNER_ID.test(ownerId) || !bridgeToken || bridgeToken.length > 8_192 || !IDENTIFIER.test(scope.botId) ||
    !IDENTIFIER.test(scope.routineId) || !IDENTIFIER.test(scope.runId) || !IDENTIFIER.test(scope.threadId)) {
    throw new RoutineModelCapabilityUnavailableError();
  }

  const endpoint = capabilityEndpoint(env);
  let response: Response;
  try {
    response = await (options.fetcher ?? fetch)(endpoint, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "X-Morde-OpenMausBot-Capability": bridgeToken,
      },
      body: JSON.stringify({ ownerId, ...scope }),
      redirect: "error",
      signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    });
  } catch {
    throw new Error(ROUTINE_MODEL_CAPABILITY_UNAVAILABLE);
  }

  if (!response.ok) throw new RoutineModelCapabilityUnavailableError();
  let body: unknown;
  try { body = await response.json(); }
  catch { throw new RoutineModelCapabilityUnavailableError(); }

  const capability = body && typeof body === "object" && !Array.isArray(body)
    ? (body as { capability?: unknown }).capability : undefined;
  if (!validMordeModelCapability(capability) || !capability.startsWith("morde-routine-model-cap-v1.")) {
    throw new RoutineModelCapabilityUnavailableError();
  }
  return capability;
}
