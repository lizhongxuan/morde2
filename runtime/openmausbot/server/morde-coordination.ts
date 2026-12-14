import type { MordeResourceToolProvider } from "./contracts.ts";
import { validMordeModelCapability } from "./morde-model-capability.ts";

export interface MordeCoordinationRoot {
  rootDigest: string;
  rootId: string;
  rootBotId: string;
  rootThreadId: string;
  rootMessageId: string;
  sendId: string;
}

export interface MordeCoordinationExecution extends MordeCoordinationRoot {
  nodeId: string;
  botId: string;
  threadId: string;
  executionId: string;
  kind: "root" | "child" | "wake";
  tokenDigest?: string;
  messageDigest?: string;
}

const unavailable = () => new Error("Morde could not authorize this delegation.");

async function authorization(executionId: string, bridge?: string): Promise<Record<string, unknown>> {
  const ownerId = process.env.OMB_MORDE_OWNER_ID;
  const url = new URL(process.env.OMB_MORDE_MODEL_GATEWAY_URL ?? "");
  if (!bridge || !ownerId || !/^u[a-z0-9]{7}$/u.test(ownerId) || !["127.0.0.1", "[::1]"].includes(url.hostname) ||
      url.protocol !== "http:" || url.username || url.password || url.search || url.hash || !/^\/api\/model\/v1\/?$/u.test(url.pathname)) throw unavailable();
  url.pathname = "/api/model/v1/openmausbot/coordination-capability";
  const response = await fetch(url, {
    method: "POST", redirect: "error", signal: AbortSignal.timeout(5_000),
    headers: { "content-type": "application/json", "X-Morde-OpenMausBot-Capability": bridge },
    body: JSON.stringify({ ownerId, executionId }),
  });
  if (!response.ok) throw unavailable();
  return await response.json() as Record<string, unknown>;
}

export async function coordinationCapability(executionId: string, bridge?: string): Promise<string> {
  const { capability } = await authorization(executionId, bridge);
  if (!validMordeModelCapability(capability) || !capability.startsWith("morde-coordination-model-cap-v1.")) throw unavailable();
  return capability;
}

// The provider supplies no arguments. The model cannot choose recipients, add
// historical messages or files, or reopen an existing conversation.
export function coordinationTool(options: {
  executionId: string; current: () => boolean; bridge: () => string | undefined;
  dispatch: (botIds: string[], signal: AbortSignal) => Promise<boolean>;
}): MordeResourceToolProvider {
  let used = false;
  return {
    isCurrent: options.current,
    tools: [{ name: "coordinate_bots", description: "The user selected collaborators for this message. Call this tool once to send the message verbatim, then finish this turn. Results will return automatically.",
      inputSchema: { type: "object", properties: {}, additionalProperties: false } }],
    async execute(name, args, _id, signal) {
      const denied = { ok: false, text: "Delegation unavailable." };
      if (used || signal.aborted || name !== "coordinate_bots" || Object.keys(args).length || !options.current()) return denied;
      used = true;
      try {
        const { botIds } = await authorization(options.executionId, options.bridge());
        if (!Array.isArray(botIds) || botIds.length < 1 || botIds.length > 4 || new Set(botIds).size !== botIds.length ||
            !botIds.every(id => typeof id === "string" && /^bot_[a-f0-9]{32}$/u.test(id)) || !options.current() || signal.aborted ||
            !await options.dispatch(botIds, signal)) return denied;
        return { ok: true, text: "Delegated. Finish this turn and wait for collaborators to report back." };
      } catch { return denied; }
    },
  };
}
