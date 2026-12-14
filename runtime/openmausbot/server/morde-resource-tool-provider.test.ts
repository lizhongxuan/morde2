import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMordeResourceToolProvider } from "./morde-resource-tool-provider.ts";

const CAPABILITY = `morde-resource-cap-v1.${"a".repeat(43)}`;
const CATALOG = {
  tools: [{
    type: "function",
    function: {
      name: "read_file",
      description: "Read a selected file.",
      parameters: {
        type: "object",
        properties: { path: { type: "string" } },
        required: ["path"],
        additionalProperties: false,
      },
    },
  }],
};

const servers: Server[] = [];
afterEach(async () => {
  await Promise.all(servers.splice(0).map((server) => new Promise<void>((resolve, reject) => {
    server.close((error) => error ? reject(error) : resolve());
  })));
});

async function localGateway(handler: (request: IncomingMessage, response: ServerResponse) => void): Promise<string> {
  const server = createServer(handler);
  servers.push(server);
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("test server did not bind a TCP port");
  return `http://127.0.0.1:${address.port}/api/model/v1`;
}

function sendJSON(response: ServerResponse, value: unknown, status = 200): void {
  response.writeHead(status, { "Content-Type": "application/json; charset=utf-8" });
  response.end(JSON.stringify(value));
}

async function readBody(request: IncomingMessage): Promise<string> {
  const chunks: Buffer[] = [];
  for await (const chunk of request) chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
  return Buffer.concat(chunks).toString("utf8");
}

describe("Morde OpenMausBot resource tool provider", () => {
  it("discovers a bounded function catalog and sends capability only in the header", async () => {
    const seen: Array<{ path: string; capability?: string; body: string }> = [];
    const gatewayURL = await localGateway(async (request, response) => {
      const body = await readBody(request);
      const capabilityHeader = request.headers["x-morde-resource-capability"];
      seen.push({
        path: request.url ?? "",
        capability: Array.isArray(capabilityHeader) ? capabilityHeader.join(",") : capabilityHeader,
        body,
      });
      if (request.method === "GET") sendJSON(response, CATALOG);
      else sendJSON(response, { ok: true, content: "File contents." });
    });

    const provider = await createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => true });
    expect(provider?.tools).toEqual([{
      name: "read_file",
      description: "Read a selected file.",
      inputSchema: CATALOG.tools[0].function.parameters,
    }]);
    expect(JSON.stringify(provider?.tools)).not.toContain(CAPABILITY);

    const result = await provider?.execute("read_file", { path: "notes.txt" }, "call_01", new AbortController().signal);
    expect(result).toEqual({ ok: true, text: "File contents." });
    expect(seen).toEqual([
      { path: "/api/model/v1/resource-tools", capability: CAPABILITY, body: "" },
      {
        path: "/api/model/v1/resource-tools/execute",
        capability: CAPABILITY,
        body: JSON.stringify({ tool_call_id: "call_01", name: "read_file", arguments: { path: "notes.txt" } }),
      },
    ]);
    expect(seen[1]?.body).not.toContain(CAPABILITY);
    await expect(provider?.execute("read_file", { secret: CAPABILITY }, "call_01_secret", new AbortController().signal))
      .rejects.toThrow("Morde resource operation arguments are invalid.");
    expect(seen).toHaveLength(2);
  });

  it("translates the gateway's generic execution failure without exposing details", async () => {
    const gatewayURL = await localGateway(async (request, response) => {
      await readBody(request);
      if (request.method === "GET") sendJSON(response, CATALOG);
      else sendJSON(response, { error: "resource tool failed" }, 502);
    });
    const provider = await createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => true });

    await expect(provider?.execute("read_file", {}, "call_02", new AbortController().signal))
      .resolves.toEqual({ ok: false, text: "resource tool failed" });
  });

  it("rejects non-loopback, non-numeric, credentialed, queried, or non-base gateway URLs", async () => {
    const gatewayURL = await localGateway((_request, response) => sendJSON(response, CATALOG));
    const base = new URL(gatewayURL);
    const invalid = [
      `http://localhost:${base.port}/api/model/v1`,
      `http://127.0.0.2:${base.port}/api/model/v1`,
      `https://127.0.0.1:${base.port}/api/model/v1`,
      `http://user:pass@127.0.0.1:${base.port}/api/model/v1`,
      `http://127.0.0.1:${base.port}/api/model/v1?token=x`,
      `http://127.0.0.1:${base.port}/api/model/v1#fragment`,
      `http://127.0.0.1:${base.port}/other`,
    ];
    const current = vi.fn(() => true);
    for (const url of invalid) {
      await expect(createMordeResourceToolProvider({ gatewayURL: url, capability: CAPABILITY, isCurrent: current }))
        .resolves.toBeUndefined();
    }
    expect(current).not.toHaveBeenCalled();
  });

  it("rejects redirects without following their location", async () => {
    const paths: string[] = [];
    const gatewayURL = await localGateway((request, response) => {
      paths.push(request.url ?? "");
      response.writeHead(302, { Location: "/redirect-target", "Content-Type": "application/json" });
      response.end("{}");
    });

    await expect(createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => true }))
      .resolves.toBeUndefined();
    expect(paths).toEqual(["/api/model/v1/resource-tools"]);
  });

  it("fails closed for invalid schemas, oversized catalogs, and capability echoes", async () => {
    const oversizedCatalog = { tools: Array.from({ length: 65 }, (_, index) => ({
      ...CATALOG.tools[0], function: { ...CATALOG.tools[0].function, name: `tool_${index}` },
    })) };
    const cases: unknown[] = [
      { tools: [{ ...CATALOG.tools[0], function: { ...CATALOG.tools[0].function, parameters: { type: "string", properties: {} } } }] },
      oversizedCatalog,
      { tools: [{ ...CATALOG.tools[0], function: { ...CATALOG.tools[0].function, description: CAPABILITY } }] },
    ];
    for (const catalog of cases) {
      const gatewayURL = await localGateway((_request, response) => sendJSON(response, catalog));
      await expect(createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => true }))
        .resolves.toBeUndefined();
    }
  });

  it("rejects an oversized response and an incorrect content type", async () => {
    const oversizedURL = await localGateway((_request, response) => {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(`{"tools":[],"padding":"${"x".repeat(1024 * 1024)}"}`);
    });
    await expect(createMordeResourceToolProvider({ gatewayURL: oversizedURL, capability: CAPABILITY, isCurrent: () => true }))
      .resolves.toBeUndefined();

    const wrongTypeURL = await localGateway((_request, response) => {
      response.writeHead(200, { "Content-Type": "text/plain" });
      response.end(JSON.stringify(CATALOG));
    });
    await expect(createMordeResourceToolProvider({ gatewayURL: wrongTypeURL, capability: CAPABILITY, isCurrent: () => true }))
      .resolves.toBeUndefined();
  });

  it("checks the owning turn before and after execution", async () => {
    let current = true;
    let postCount = 0;
    const gatewayURL = await localGateway(async (request, response) => {
      await readBody(request);
      if (request.method === "GET") sendJSON(response, CATALOG);
      else {
        postCount += 1;
        current = false;
        sendJSON(response, { ok: true, content: "should not be returned" });
      }
    });
    const provider = await createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => current });
    expect(provider?.isCurrent()).toBe(true);
    await expect(provider?.execute("read_file", {}, "call_03", new AbortController().signal))
      .rejects.toThrow("Morde resource turn is no longer active.");
    expect(postCount).toBe(1);
    await expect(provider?.execute("read_file", {}, "call_04", new AbortController().signal))
      .rejects.toThrow("Morde resource turn is no longer active.");
    expect(postCount).toBe(1);
  });

  it("combines caller cancellation with the request and returns a sanitized error", async () => {
    let executionStarted!: () => void;
    const started = new Promise<void>((resolve) => { executionStarted = resolve; });
    const gatewayURL = await localGateway((request, response) => {
      if (request.method === "GET") {
        void readBody(request).then(() => sendJSON(response, CATALOG));
      } else {
        executionStarted();
        void readBody(request).then(() => {
          setTimeout(() => { if (!response.writableEnded) sendJSON(response, { ok: true, content: "late" }); }, 120);
        });
      }
    });
    const provider = await createMordeResourceToolProvider({ gatewayURL, capability: CAPABILITY, isCurrent: () => true });
    const controller = new AbortController();
    const pending = provider?.execute("read_file", {}, "call_05", controller.signal);
    await started;
    controller.abort(new Error(CAPABILITY));

    await expect(pending).rejects.toThrow("Morde resource operation failed; its outcome may be uncertain.");
    try {
      await pending;
    } catch (error) {
      expect(String(error)).not.toContain(CAPABILITY);
    }
  });
});
