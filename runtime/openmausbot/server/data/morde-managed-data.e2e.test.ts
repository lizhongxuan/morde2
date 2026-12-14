import { spawn, type ChildProcess } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, it } from "vitest";
import { verificationServerEnvironment } from "../../scripts/control-omb.ts";
import { DATA_TOOL_NAMES } from "../../shared/data-surface.ts";
import { MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED } from "../morde-managed.ts";
import { removeTempDir, waitForExit } from "../testing/cleanup.ts";
import { freePortBlock } from "../testing/ports.ts";
import { isTitleCall } from "../testing/title-call.ts";

const ROOT = fileURLToPath(new URL("../..", import.meta.url));
const BRIDGE = "morde-data-test-bridge-capability-0123456789";
const TEST_KEY = "morde-data-test-internal-capability-key";
const MODEL_CAPABILITY = "morde-model-fixture-capability-0123456789";
const PROMPT = "Inspect available tools in this synthetic fixture.";

it.each([{ mode: "managed", managed: true }, { mode: "unmanaged", managed: false }])("enforces Data tool access in $mode mode", async ({ managed }) => {
  const root = mkdtempSync(join(tmpdir(), "omb-morde-data-"));
  const requests: Array<{ tools?: Array<{ function: { name: string } }> }> = [];
  const provider = createServer(async (request, response) => {
    if (request.method === "GET" && request.url?.endsWith("/models")) {
      response.writeHead(200, { "content-type": "application/json" });
      response.end(JSON.stringify({ data: [{ id: "fixture-model" }] }));
      return;
    }
    if (request.method !== "POST" || !request.url?.endsWith("/chat/completions")) {
      response.writeHead(404).end();
      return;
    }
    let raw = "";
    for await (const chunk of request) raw += chunk;
    const parsed = JSON.parse(raw);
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
    mkdirSync(data);
    mkdirSync(join(data, "tmp"));
    mkdirSync(join(ui, "assets"), { recursive: true });
    writeFileSync(join(ui, "index.html"), "<!doctype html><title>Data fixture</title>");
    writeFileSync(join(data, "config.json"), JSON.stringify({
      openaiCompat: { key: "fixture-key", url: `http://127.0.0.1:${address.port}/v1`, model: "fixture-model" },
      instances: managed ? { external: { driver: "openai-compat" } } : {},
      mcpServers: { fixture: { command: process.execPath, args: ["--experimental-strip-types", join(ROOT, "server", "testing", "fake-mcp-server.ts")], enabled: true } },
    }));
    const source = join(data, "synthetic.csv");
    writeFileSync(source, "id,amount\n1,12\n2,25\n");
    const port = await freePortBlock([0, 1]);
    const base = `http://127.0.0.1:${port}`;
    child = spawn(process.execPath, ["--experimental-strip-types", join(ROOT, "server", "index.ts")], {
      cwd: ROOT,
      env: {
        ...verificationServerEnvironment({}, data, port),
        OMB_STATIC_DIR: ui,
        OMB_TEST_INTERNAL_CAPABILITY_KEY: TEST_KEY,
        OMB_OFF_THE_GRID: "1",
        OMB_TELEMETRY: "0",
        OMB_DAILY_CHECKIN: "0",
        OMB_AGENTS_TOOL_BRIDGE: "0",
        ...(managed ? {
          OMB_MORDE_MANAGED: "1",
          OMB_MORDE_BRIDGE_TOKEN: BRIDGE,
          OMB_MORDE_MODEL_GATEWAY_URL: `http://127.0.0.1:${address.port}/api/model/v1`,
          OMB_MORDE_MODEL_IDS: "p1234567",
          OPENAI_COMPAT_URL: `http://127.0.0.1:${address.port}/v1`,
          OPENAI_COMPAT_MODEL: "fixture-model",
        } : {}),
      },
      stdio: ["ignore", "ignore", "pipe"],
    });
    child.stderr?.on("data", (chunk: Buffer) => { stderr += chunk.toString("utf8"); });
    const api = async (path: string, body?: unknown, extra: Record<string, string> = {}, rawBody?: string, methodOverride?: "GET" | "POST") => {
      const response = await fetch(base + path, {
        method: methodOverride ?? (body === undefined && rawBody === undefined ? "GET" : "POST"),
        headers: { "content-type": "application/json", ...(managed ? { "X-Morde-OpenMausBot-Capability": BRIDGE } : {}), ...extra },
        ...(body !== undefined || rawBody !== undefined ? { body: rawBody ?? JSON.stringify(body) } : {}),
        signal: AbortSignal.timeout(10_000),
      });
      return { status: response.status, body: await response.json() as Record<string, any> };
    };
    await expect.poll(async () => {
      if (child?.exitCode !== null) throw new Error(`fixture exited: ${stderr}`);
      try { return (await api("/api/health")).status; } catch { return 0; }
    }, { timeout: 30_000 }).toBe(200);

    const created = await api("/api/bots", { name: "Synthetic Data bot", browser: false, computer: "off", useDefaults: false,
      settings: { mcpServers: ["fixture"], ...(managed ? { toolScope: { allow: ["native:*", "mcp:fixture:*"] } } : {}) },
      ...(!managed ? { modelSelection: { instanceId: "openaiCompat", model: "fixture-model" } } : {}) });
    expect(created.status, JSON.stringify(created.body)).toBe(201);
    const bot = created.body.bot as { id: string; threadId: string };
    const minted = await api("/api/testing/internal-capability", { botId: bot.id, threadId: bot.threadId, kind: "data" }, { "x-openmausbot-test-capability": TEST_KEY });
    expect(minted.status, JSON.stringify(minted.body)).toBe(201);
    const auth = { authorization: `Bearer ${minted.body.token}` };
    const listed = await api("/api/internal/data/mcp", { method: "tools/list" }, auth);
    const loaded = await api("/api/internal/data/mcp", { method: "tools/call", params: { name: "data_load", arguments: { source, name: "fixture_data" } } }, auth);
    if (managed) {
      expect(listed.status).toBe(403);
      expect(loaded.status).toBe(403);
      expect(listed.body.error).toBe(MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED);
      expect(loaded.body.error).toBe(MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED);
      const malformed = await api("/api/internal/data/mcp", undefined, auth, "{broken json");
      expect(malformed).toEqual({ status: 403, body: { error: MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED } });
      expect(existsSync(join(data, "bots", bot.id, "data.duckdb"))).toBe(false);
    } else {
      expect(listed.status, JSON.stringify(listed.body)).toBe(200);
      expect(listed.body.result.tools.map((tool: { name: string }) => tool.name)).toEqual([...DATA_TOOL_NAMES]);
      expect(loaded.status, JSON.stringify(loaded.body)).toBe(200);
      expect(loaded.body.result.isError, JSON.stringify(loaded.body)).not.toBe(true);
      expect(loaded.body.result.structuredContent.tables[0]).toMatchObject({ name: "fixture_data", rowCount: 2 });
    }

    const sent = await api(`/api/bots/${bot.id}/messages`, { threadId: bot.threadId, text: PROMPT },
      managed ? { "X-Morde-Model-Capability": MODEL_CAPABILITY } : {});
    expect(sent.status, JSON.stringify(sent.body)).toBe(202);
    await expect.poll(() => requests.some((request) => JSON.stringify(request).includes(PROMPT)), { timeout: 30_000, message: `fixture model was not called: ${stderr}` }).toBe(true);
    const names = (requests.find((request) => JSON.stringify(request).includes(PROMPT))?.tools ?? []).map((tool) => tool.function.name);
    if (managed) expect(names).toEqual([]);
    else expect(names.length).toBeGreaterThan(0);
    const dataNames = names.filter((name) => DATA_TOOL_NAMES.some((tool) => name === tool || name.endsWith(`_${tool}`)));
    const nativeResourceNames = ["attach_file", "vm_exec", "select_computer", "reset_cloud_computer", "list_shared_computers", "shared_computer", "mcp_server", "skill_manage",
      "ask_for_computer", "fill_login", "request_credential", "request_sign_in", "publish_app", "check_app_hosting", "publish_page", "unpublish_page", "share"];
    const leakedNativeTools = names.filter((name) => nativeResourceNames.some((tool) => name === tool || name.endsWith(`_${tool}`)));
    if (managed) expect(dataNames).toEqual([]);
    else expect(dataNames.length).toBeGreaterThan(0);
    if (managed) expect(leakedNativeTools).toEqual([]);
    const customNames = names.filter((name) => name.includes("read_notes"));
    if (managed) expect(customNames).toEqual([]);
    else expect(customNames.length).toBeGreaterThan(0);

    if (managed) {
      for (const [kind, path, method] of [
        ["agents", "/api/internal/attach-file", "POST"],
        ["agents", "/api/internal/vm-exec", "POST"],
        ["agents", "/api/internal/mcp-servers", "POST"],
        ["agents", "/api/internal/skills/stage", "POST"],
        ["agents", "/api/internal/shared-computers", "GET"],
        ["agents", "/api/internal/shared-computers", "POST"],
        ["agents", "/api/internal/computer-asks", "POST"],
        ["agents", "/api/internal/computer/select", "GET"],
        ["agents", "/api/internal/computer/select", "POST"],
        ["agents", "/api/internal/fill-login", "POST"],
        ["agents", "/api/internal/request-credential", "POST"],
        ["agents", "/api/internal/request-sign-in", "POST"],
        ["agents", "/api/internal/apps/publish", "POST"],
        ["agents", "/api/internal/pages/publish", "POST"],
        ["agents", "/api/internal/pages/unpublish", "POST"],
        ["agents", "/api/internal/share", "POST"],
        ["agents", "/api/internal/skill-burgers/run", "POST"],
        ["agents", "/api/internal/skill-burgers/resume", "POST"],
        ["agents", "/api/internal/skill-burgers/edit", "POST"],
        ["agents", "/api/internal/skill-burgers/undo", "POST"],
        ["browser", "/api/internal/browser/mcp", "POST"],
        ["computer", "/api/internal/computer/mcp", "POST"],
        ["computer", "/api/internal/computer-control", "GET"],
        ["computer", "/api/internal/computer/journal", "POST"],
        ["connectors", "/api/internal/connectors/mcp", "POST"],
        ["connectors", "/api/internal/connectors/request", "POST"],
        ["email", "/api/internal/email/mcp", "POST"],
        ["device", "/api/internal/device/mcp", "POST"],
        ["phone", "/api/internal/phone/claim", "POST"],
      ] as const) {
        const native = await api("/api/testing/internal-capability", { botId: bot.id, threadId: bot.threadId, kind }, { "x-openmausbot-test-capability": TEST_KEY });
        expect(native.status, `${kind} capability: ${JSON.stringify(native.body)}`).toBe(201);
        const denied = await api(path, undefined, { authorization: `Bearer ${native.body.token}` }, method === "POST" ? "{malformed body" : undefined, method);
        expect(denied, `${path} must refuse before body parsing`).toEqual({ status: 403, body: { error: MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED } });
      }
    }
  } finally {
    if (child) await waitForExit(child, { signal: "SIGTERM" });
    provider.closeAllConnections();
    await new Promise<void>((resolve) => provider.close(() => resolve()));
    await removeTempDir(root);
  }
}, 90_000);
