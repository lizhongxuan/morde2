import { request as httpRequest, type IncomingMessage, type RequestOptions } from "node:http";
import { isIP } from "node:net";
import type { MordeResourceToolProvider } from "./contracts.ts";
import { validMordeResourceCapability } from "./morde-resource-capability.ts";

const RESOURCE_CAPABILITY_HEADER = "X-Morde-Resource-Capability";
const RESOURCE_TOOL_PATH = "/resource-tools";
const RESOURCE_EXECUTE_PATH = "/resource-tools/execute";
const CATALOG_MAX_BYTES = 1024 * 1024;
const EXECUTION_MAX_BYTES = 64 * 1024;
const REQUEST_MAX_BYTES = 64 * 1024;
const TOOL_COUNT_MAX = 64;
const TOOL_NAME_MAX = 64;
const SCHEMA_MAX_BYTES = 64 * 1024;
const RESULT_TEXT_MAX_BYTES = 50 * 1024;
const DEFAULT_REQUEST_TIMEOUT_MS = 30_000;

type ResourceToolDefinition = MordeResourceToolProvider["tools"][number];

export interface MordeResourceToolProviderOptions {
  gatewayURL: string;
  capability: string;
  isCurrent: () => boolean;
  requestTimeoutMs?: number;
}

/**
 * Creates a trusted, in-process provider for one Morde resource capability.
 * The capability remains in this closure and is sent only in the dedicated
 * local API header. The returned value is undefined when discovery fails.
 */
export async function createMordeResourceToolProvider(
  options: MordeResourceToolProviderOptions,
): Promise<MordeResourceToolProvider | undefined> {
  const base = resourceGatewayBase(options.gatewayURL);
  const timeoutMs = options.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS;
  if (!base || !validMordeResourceCapability(options.capability) || typeof options.isCurrent !== "function" ||
      !Number.isSafeInteger(timeoutMs) || timeoutMs < 100 || timeoutMs > 120_000 || !isCurrent(options.isCurrent)) return undefined;

  let definitions: ResourceToolDefinition[];
  try {
    const response = await requestJSON(base, RESOURCE_TOOL_PATH, options.capability, undefined, CATALOG_MAX_BYTES,
      timeoutMs, undefined);
    if (!isCurrent(options.isCurrent) || response.statusCode !== 200 || jsonContainsCapability(response.body, options.capability)) return undefined;
    definitions = parseCatalog(response.body);
  } catch {
    return undefined;
  }

  const toolNames = new Set(definitions.map((tool) => tool.name));
  const provider: MordeResourceToolProvider = {
    tools: Object.freeze(definitions.map((tool) => Object.freeze(tool))),
    isCurrent: () => isCurrent(options.isCurrent),
    execute: async (name, args, toolCallId, signal) => {
      if (!isCurrent(options.isCurrent) || !toolNames.has(name) || !validToolCallId(toolCallId) ||
          !isPlainObject(args) || signal.aborted) throw new Error("Morde resource turn is no longer active.");
      if (signal.aborted) throw new Error("Morde resource turn is no longer active.");

      let serializedArguments: string;
      let safeArguments: Record<string, unknown>;
      try {
        const serialized = JSON.stringify(args);
        if (typeof serialized !== "string") throw new Error("invalid arguments");
        serializedArguments = serialized;
        const cloned: unknown = JSON.parse(serialized);
        if (!isPlainObject(cloned) || jsonContainsCapability(cloned, options.capability)) throw new Error("invalid arguments");
        safeArguments = cloned;
      } catch {
        throw new Error("Morde resource operation arguments are invalid.");
      }
      if (Buffer.byteLength(serializedArguments) > REQUEST_MAX_BYTES) {
        throw new Error("Morde resource operation arguments are too large.");
      }

      const body = JSON.stringify({ tool_call_id: toolCallId, name, arguments: safeArguments });
      if (Buffer.byteLength(body) > REQUEST_MAX_BYTES) throw new Error("Morde resource operation arguments are too large.");
      if (!isCurrent(options.isCurrent)) throw new Error("Morde resource turn is no longer active.");
      let response: JSONResponse;
      try {
        response = await requestJSON(base, RESOURCE_EXECUTE_PATH, options.capability, body, EXECUTION_MAX_BYTES,
          timeoutMs, signal, true);
      } catch {
        throw new Error("Morde resource operation failed; its outcome may be uncertain.");
      }
      if (!isCurrent(options.isCurrent)) throw new Error("Morde resource turn is no longer active.");
      let result: { text: string; ok: boolean };
      try {
        result = parseExecutionResult(response, options.capability);
      } catch {
        throw new Error("Morde resource operation failed; its outcome may be uncertain.");
      }
      return result;
    },
  };
  return provider;
}

function resourceGatewayBase(value: string): URL | undefined {
  try {
    const url = new URL(value);
    const hostname = url.hostname.replace(/^\[|\]$/gu, "");
    if (url.protocol !== "http:" || url.username !== "" || url.password !== "" || url.search !== "" || url.hash !== "" ||
        url.pathname !== "/api/model/v1" || !isIP(hostname) || (hostname !== "127.0.0.1" && hostname !== "::1")) return undefined;
    return url;
  } catch {
    return undefined;
  }
}

function isCurrent(check: () => boolean): boolean {
  try { return check() === true; } catch { return false; }
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return false;
  try {
    const prototype = Object.getPrototypeOf(value);
    return prototype === Object.prototype || prototype === null;
  } catch {
    return false;
  }
}

function validToolCallId(value: string): boolean {
  return typeof value === "string" && value.length > 0 && value.length <= 128 && /^[A-Za-z0-9_-]+$/u.test(value);
}

function jsonContainsCapability(value: unknown, capability: string): boolean {
  try { return JSON.stringify(value).includes(capability); } catch { return true; }
}

function parseCatalog(value: unknown): ResourceToolDefinition[] {
  if (!isPlainObject(value) || !Array.isArray(value.tools) || value.tools.length > TOOL_COUNT_MAX) {
    throw new Error("invalid resource catalog");
  }
  const names = new Set<string>();
  const tools: ResourceToolDefinition[] = [];
  for (const entry of value.tools) {
    if (!isPlainObject(entry) || entry.type !== "function" || !isPlainObject(entry.function)) throw new Error("invalid resource catalog");
    const { name, description, parameters } = entry.function;
    if (typeof name !== "string" || name.length < 1 || name.length > TOOL_NAME_MAX || !/^[A-Za-z0-9_-]+$/u.test(name) ||
        names.has(name) || typeof description !== "string" || description.trim().length === 0 || description.length > 2048 ||
        !isPlainObject(parameters) || parameters.type !== "object" || !isPlainObject(parameters.properties) ||
        Buffer.byteLength(JSON.stringify(parameters)) > SCHEMA_MAX_BYTES) {
      throw new Error("invalid resource catalog");
    }
    names.add(name);
    tools.push({ name, description, inputSchema: structuredClone(parameters) });
  }
  return tools;
}

function parseExecutionResult(response: JSONResponse, capability: string): { text: string; ok: boolean } {
  const { statusCode, body } = response;
  if (!isPlainObject(body) || jsonContainsCapability(body, capability)) throw new Error("invalid resource result");
  if (statusCode === 200 && body.ok === true && Object.keys(body).length === 2 &&
      Object.keys(body).every((key) => key === "ok" || key === "content") && typeof body.content === "string" &&
      Buffer.byteLength(body.content) <= RESULT_TEXT_MAX_BYTES) {
    return { ok: true, text: body.content };
  }
  if (statusCode >= 400 && statusCode < 600 && Object.keys(body).length === 1 && body.error === "resource tool failed") {
    return { ok: false, text: "resource tool failed" };
  }
  throw new Error("invalid resource result");
}

interface JSONResponse {
  statusCode: number;
  body: unknown;
}

function requestJSON(base: URL, path: string, capability: string, body: string | undefined, maxResponseBytes: number,
  timeoutMs: number, externalSignal: AbortSignal | undefined, allowErrorStatus = false): Promise<JSONResponse> {
  const url = new URL(`${base.pathname}${path}`, base.origin);
  const payload = body === undefined ? undefined : Buffer.from(body, "utf8");
  if (payload && payload.length > REQUEST_MAX_BYTES) return Promise.reject(new Error("Morde resource request is too large."));
  const timeoutSignal = AbortSignal.timeout(timeoutMs);
  const signal = externalSignal ? AbortSignal.any([externalSignal, timeoutSignal]) : timeoutSignal;
  if (signal.aborted) return Promise.reject(new Error("Morde resource request was cancelled."));

  const requestOptions: RequestOptions = {
    protocol: "http:", hostname: base.hostname.replace(/^\[|\]$/gu, ""), port: base.port,
    method: body === undefined ? "GET" : "POST", path: url.pathname,
    agent: false, signal, maxHeaderSize: 8 * 1024,
    headers: {
      Accept: "application/json",
      "Cache-Control": "no-store",
      Connection: "close",
      [RESOURCE_CAPABILITY_HEADER]: capability,
      ...(payload ? { "Content-Type": "application/json", "Content-Length": String(payload.length) } : {}),
    },
  };

  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (error?: Error, value?: JSONResponse) => {
      if (settled) return;
      settled = true;
      signal.removeEventListener("abort", onAbort);
      if (error) reject(error);
      else if (value) resolve(value);
      else reject(new Error("Morde resource API response is invalid."));
    };
    const onAbort = () => {
      request.destroy();
      finish(new Error("Morde resource request was cancelled."));
    };
    const request = httpRequest(requestOptions, (response: IncomingMessage) => {
      const validStatus = response.statusCode === 200 || (allowErrorStatus && response.statusCode !== undefined &&
        response.statusCode >= 400 && response.statusCode < 600);
      if (!validStatus || response.headers["content-type"]?.split(";", 1)[0]?.trim().toLowerCase() !== "application/json" ||
          response.headers.location !== undefined) {
        response.resume();
        finish(new Error("Morde resource API request failed."));
        return;
      }
      const chunks: Buffer[] = [];
      let size = 0;
      response.on("data", (chunk: Buffer | string) => {
        if (settled) return;
        const bytes = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
        size += bytes.length;
        if (size > maxResponseBytes) {
          request.destroy();
          finish(new Error("Morde resource API response is too large."));
          return;
        }
        chunks.push(bytes);
      });
      response.on("error", () => finish(new Error("Morde resource API request failed.")));
      response.on("end", () => {
        if (settled) return;
        try {
          const raw = Buffer.concat(chunks).toString("utf8");
          const value: unknown = JSON.parse(raw);
          if (jsonContainsCapability(value, capability)) throw new Error("resource capability must not be echoed");
          finish(undefined, { statusCode: response.statusCode ?? 0, body: value });
        } catch {
          finish(new Error("Morde resource API response is invalid."));
        }
      });
    });
    signal.addEventListener("abort", onAbort, { once: true });
    request.setTimeout(timeoutMs, () => {
      request.destroy();
      finish(new Error("Morde resource API request timed out."));
    });
    request.on("error", () => finish(new Error("Morde resource API request failed.")));
    request.end(payload);
  });
}
