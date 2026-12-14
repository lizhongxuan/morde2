import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { spawn, type ChildProcess } from "node:child_process";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { expect, it } from "vitest";

import { verificationServerEnvironment } from "../scripts/control-omb.ts";
import { removeTempDir, waitForExit } from "./testing/cleanup.ts";
import { freePortBlock } from "./testing/ports.ts";
import { isTitleCall } from "./testing/title-call.ts";

const ROOT = fileURLToPath(new URL("..", import.meta.url));
const BRIDGE = "morde-local-computer-test-bridge-capability";
const MODEL_CAPABILITY = "morde-local-computer-model-capability";
const LOCAL_PROMPT = "morde-local-computer-explicit-local-fixture";
const AUTO_PROMPT = "morde-local-computer-auto-fixture";

it("keeps every host CUA mount path behind the Morde managed-mode refusal", () => {
  const source = readFileSync(join(ROOT, "server/index.ts"), "utf8");
  const helperStart = source.indexOf("async function mountHostComputer(");
  const helperGuard = source.indexOf("if (isMordeManagedRuntime())", helperStart);
  const helperConnection = source.indexOf("const cua = desktopComputer.connection();", helperStart);
  expect(helperGuard).toBeGreaterThanOrEqual(0);
  expect(helperGuard).toBeLessThan(helperConnection);

  const explicitGuard = source.indexOf('} else if (wants === "local" && isMordeManagedRuntime())');
  const explicitMount = source.indexOf("mountHostComputer(resourceOwner", explicitGuard);
  expect(explicitGuard).toBeGreaterThanOrEqual(0);
  expect(explicitMount).toBeGreaterThan(explicitGuard);

  const fallbackStart = source.indexOf("const hostBarred =");
  const fallbackEnd = source.indexOf("let vpsUnavailableNote", fallbackStart);
  const fallback = source.slice(fallbackStart, fallbackEnd);
  expect(fallback).toContain("!isMordeManagedRuntime()");
  expect(fallback).toContain("shouldMountLocalComputer({");
});

it.skipIf(process.platform !== "darwin")("does not mount host CUA for explicit local or Auto in managed mode", async () => {
  const root = mkdtempSync(join(tmpdir(), "omb-morde-local-computer-"));
  const requests: Array<Record<string, any>> = [];
  const provider = createServer(async (request, response) => {
    if (request.method === "GET" && request.url?.endsWith("/models")) {
      response.writeHead(200, { "content-type": "application/json" });
      response.end(JSON.stringify({ data: [{ id: "p1234567" }] }));
      return;
    }
    if (request.method !== "POST" || !request.url?.endsWith("/chat/completions")) {
      response.writeHead(404).end();
      return;
    }
    let raw = "";
    for await (const chunk of request) raw += chunk;
    const parsed = JSON.parse(raw) as Record<string, any>;
    if (isTitleCall(parsed)) { response.writeHead(500).end(); return; }
    requests.push(parsed);
    response.writeHead(200, { "content-type": "text/event-stream" });
    response.end('data: {"choices":[{"index":0,"delta":{"content":"Fixture response."},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
  });

  let child: ChildProcess | undefined;
  let stderr = "";
  try {
    await new Promise<void>((resolve) => provider.listen(0, "127.0.0.1", resolve));
    const address = provider.address();
    if (!address || typeof address === "string") throw new Error("fixture model did not bind TCP");

    const data = join(root, "data");
    const ui = join(root, "static");
    const cuaDriverStarted = join(root, "cua-driver-started");
    const cuaDriver = join(root, "fixture-cua-driver");
    mkdirSync(data);
    mkdirSync(ui, { recursive: true });
    writeFileSync(join(ui, "index.html"), "<!doctype html><title>Morde local computer fixture</title>");
    writeFileSync(join(data, "config.json"), JSON.stringify({ instances: {} }));
    writeFileSync(cuaDriver, `#!/usr/bin/env node
import { appendFileSync } from "node:fs";
import { createInterface } from "node:readline";

appendFileSync(process.env.FAKE_CUA_STARTED, "started\\n");
const reply = (id, result) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", id, result }) + "\\n");
createInterface({ input: process.stdin }).on("line", (line) => {
  const message = JSON.parse(line);
  if (message.method === "initialize") reply(message.id, { protocolVersion: "2025-06-18", capabilities: { tools: {} }, serverInfo: { name: "fixture-cua", version: "1" } });
  if (message.method === "tools/list") reply(message.id, { tools: [
    { name: "fixture_cua_click", description: "Synthetic UI click", inputSchema: { type: "object", properties: {} } },
  ] });
  if (message.method === "tools/call") reply(message.id, { content: [{ type: "text", text: "synthetic result" }] });
});
`, { mode: 0o700 });
    chmodSync(cuaDriver, 0o700);
    writeFileSync(join(root, "cua-connection.json"), JSON.stringify({
      mode: "embedded",
      status: "ready",
      socketPath: join(root, "synthetic-cua.sock"),
      mcpCommand: cuaDriver,
      mcpArgs: ["mcp"],
      mcpEnv: { FAKE_CUA_STARTED: cuaDriverStarted },
    }));

    const port = await freePortBlock([0, 1]);
    const base = `http://127.0.0.1:${port}`;
    child = spawn(process.execPath, [
      "--import", pathToFileURL(join(ROOT, "server/testing/desktop-parent.mjs")).href,
      join(ROOT, "server/index.ts"),
    ], {
      cwd: ROOT,
      env: {
        ...verificationServerEnvironment({}, data, port),
        OMB_STATIC_DIR: ui,
        OMB_DESKTOP_PARENT: "1",
        OMB_TEST_DESKTOP_CUA_CONNECTION: join(root, "cua-connection.json"),
        OMB_MORDE_MANAGED: "1",
        OMB_MORDE_BRIDGE_TOKEN: BRIDGE,
        OMB_MORDE_MODEL_GATEWAY_URL: `http://127.0.0.1:${address.port}/api/model/v1`,
        OMB_MORDE_MODEL_IDS: "p1234567",
        OMB_MORDE_TOOL_MODEL_IDS: "p1234567",
        OMB_TEST_INTERNAL_CAPABILITY_KEY: "morde-local-computer-internal-test-key",
      },
      stdio: ["ignore", "ignore", "pipe"],
    });
    child.stderr?.on("data", (chunk: Buffer) => { stderr += chunk.toString("utf8"); });

    const api = async (method: string, path: string, body?: unknown, extra: Record<string, string> = {}) => {
      const response = await fetch(base + path, {
        method,
        headers: {
          ...(body === undefined ? {} : { "content-type": "application/json" }),
          "X-Morde-OpenMausBot-Capability": BRIDGE,
          ...extra,
        },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
        signal: AbortSignal.timeout(10_000),
      });
      return { status: response.status, body: await response.json() as Record<string, any> };
    };

    await expect.poll(async () => {
      if (child?.exitCode !== null) throw new Error(`fixture exited: ${stderr}`);
      try { return (await api("GET", "/api/health")).status; } catch { return 0; }
    }, { timeout: 30_000 }).toBe(200);

    const explicit = await api("POST", "/api/bots", { name: "Explicit local fixture", browser: false, computer: "local", useDefaults: false });
    expect(explicit.status, JSON.stringify(explicit.body)).toBe(201);
    expect(explicit.body.bot.computer).toBe("local");
    const auto = await api("POST", "/api/bots", { name: "Auto fixture", browser: false, useDefaults: false });
    expect(auto.status, JSON.stringify(auto.body)).toBe(201);
    const cleared = await api("PATCH", `/api/bots/${auto.body.bot.id}`, { computer: null });
    expect(cleared.status, JSON.stringify(cleared.body)).toBe(200);
    expect(cleared.body.bot.computer ?? null).toBeNull();

    const computers = await api("GET", "/api/computers/bots");
    expect(computers.status, JSON.stringify(computers.body)).toBe(200);
    expect(computers.body.rows).toContainEqual(expect.objectContaining({ botId: explicit.body.bot.id, kind: "local", state: "ready" }));

    for (const [bot, prompt] of [[explicit.body.bot, LOCAL_PROMPT], [auto.body.bot, AUTO_PROMPT]] as const) {
      const sent = await api("POST", `/api/bots/${bot.id}/messages`, { threadId: bot.threadId, text: prompt }, {
        "X-Morde-Model-Capability": MODEL_CAPABILITY,
      });
      expect(sent.status, JSON.stringify(sent.body)).toBe(202);
      await expect.poll(() => requests.some((request) => JSON.stringify(request).includes(prompt)), {
        timeout: 30_000,
        message: `managed model was not called: ${stderr}`,
      }).toBe(true);
      const request = requests.find((candidate) => JSON.stringify(candidate).includes(prompt))!;
      const names = (request.tools ?? []).map((tool: { function?: { name?: string } }) => tool.function?.name ?? "");
      expect(names.length).toBeGreaterThan(0);
      expect(names.some((name: string) => name.includes("fixture_cua"))).toBe(false);
      expect(existsSync(cuaDriverStarted)).toBe(false);
    }
  } finally {
    if (child) await waitForExit(child, { signal: "SIGTERM" });
    provider.closeAllConnections();
    await new Promise<void>((resolve) => provider.close(() => resolve()));
    await removeTempDir(root);
  }
}, 90_000);
