import { spawn, type ChildProcess } from "node:child_process";
import { createServer, type Server } from "node:http";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, describe, expect, it } from "vitest";

import { removeTempDir, waitForExit } from "./testing/cleanup.ts";
import { freePortBlock } from "./testing/ports.ts";
import { isTitleCall } from "./testing/title-call.ts";

const managedChildren = new Set<ChildProcess>();
const managedHomes = new Set<string>();
const modelGateways = new Set<Server>();
type RoutineSnapshot = { routines: Array<Record<string, any>>; runs: Array<Record<string, any>> };

function parseRoutineSnapshot(body: Record<string, any>): RoutineSnapshot {
  if (!Array.isArray(body.routines) || !Array.isArray(body.runs)) {
    throw new Error("The routine endpoint returned an invalid snapshot.");
  }
  return { routines: body.routines, runs: body.runs };
}

afterAll(async () => {
  for (const child of managedChildren) await waitForExit(child, { signal: "SIGTERM", graceMs: 2_000 });
  managedChildren.clear();
  for (const gateway of modelGateways) {
    if (!gateway.listening) continue;
    gateway.closeAllConnections();
    await new Promise<void>((resolve) => gateway.close(() => resolve()));
  }
  modelGateways.clear();
  for (const home of managedHomes) await removeTempDir(home);
  managedHomes.clear();
});

describe("Morde-managed routine endpoints", () => {
  it("enforces bridge, Bot ownership and routine revision while making safe retries idempotent", async () => {
    const home = mkdtempSync(join(tmpdir(), "omb-morde-routine-"));
    managedHomes.add(home);
    const data = join(home, ".openmausbot");
    const staticDir = join(home, "static");
    mkdirSync(data, { recursive: true });
    mkdirSync(join(staticDir, "assets"), { recursive: true });
    writeFileSync(join(staticDir, "index.html"), "<!doctype html><title>managed routine fixture</title>");
    writeFileSync(join(data, "config.json"), JSON.stringify({ instances: {} }));

    const modelRequests: Array<Record<string, any>> = [];
    const modelRequestCapabilities: string[] = [];
    const routineCapabilityRequests: Array<{ body: Record<string, any>; bridgeCapability?: string }> = [];
    const issuedRoutineModelCapabilities: string[] = [];
    const bridgeToken = "morde-managed-routine-test-capability-0123456789abcdef";
    const ownerId = "u1234567";
    const modelGateway = createServer(async (request, response) => {
      if (request.method === "GET" && request.url?.endsWith("/models")) {
        response.writeHead(200, { "content-type": "application/json" });
        response.end(JSON.stringify({ data: [{ id: "p1234567" }] }));
        return;
      }
      if (request.method === "POST" && request.url?.endsWith("/openmausbot/routine-capability")) {
        let raw = "";
        for await (const chunk of request) raw += chunk;
        const body = JSON.parse(raw) as Record<string, any>;
        const header = request.headers["x-morde-openmausbot-capability"];
        const bridgeCapability = Array.isArray(header) ? header[0] : header;
        routineCapabilityRequests.push({ body, bridgeCapability });
        if (bridgeCapability !== bridgeToken || body.ownerId !== ownerId ||
          !body.botId || !body.routineId || !body.runId || !body.threadId) {
          response.writeHead(403).end();
          return;
        }
        const capability = `morde-routine-model-cap-v1.${routineCapabilityRequests.length.toString(36).padStart(43, "a")}`;
        issuedRoutineModelCapabilities.push(capability);
        response.writeHead(200, { "content-type": "application/json" });
        response.end(JSON.stringify({ capability }));
        return;
      }
      if (request.method !== "POST" || !request.url?.endsWith("/chat/completions")) {
        response.writeHead(404).end();
        return;
      }
      let raw = "";
      for await (const chunk of request) raw += chunk;
      const body = JSON.parse(raw) as Record<string, any>;
      if (isTitleCall(body)) { response.writeHead(500).end(); return; }
      modelRequests.push(body);
      const authorization = request.headers.authorization;
      modelRequestCapabilities.push(typeof authorization === "string" ? authorization : "");
      response.writeHead(200, { "content-type": "text/event-stream" });
      response.end('data: {"choices":[{"index":0,"delta":{"content":"Synthetic scheduled report complete."},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
    });
    modelGateways.add(modelGateway);
    await new Promise<void>((resolve) => modelGateway.listen(0, "127.0.0.1", resolve));
    const modelAddress = modelGateway.address();
    if (!modelAddress || typeof modelAddress === "string") throw new Error("fixture model gateway did not bind TCP");

    const port = await freePortBlock([0, 1]);
    let stderr = "";
    const spawnManagedRuntime = () => {
      const runtime = spawn(process.execPath, [join(process.cwd(), "server", "index.ts")], {
        cwd: process.cwd(),
        env: {
          ...(process.env.PATH ? { PATH: process.env.PATH } : {}),
          ...(process.env.SystemRoot ? { SystemRoot: process.env.SystemRoot } : {}),
          HOME: home,
          USERPROFILE: home,
          OMB_DATA_DIR: data,
          OMB_STATIC_DIR: staticDir,
          OMB_PORT: String(port),
          OMB_WEBHOOK_PORT: String(port + 1),
          OMB_MORDE_MANAGED: "1",
          OMB_MORDE_OWNER_ID: ownerId,
          OMB_MORDE_MODEL_GATEWAY_URL: `http://127.0.0.1:${modelAddress.port}/api/model/v1`,
          OMB_MORDE_MODEL_IDS: "p1234567",
          OMB_MORDE_TOOL_MODEL_IDS: "p1234567",
          OMB_MORDE_BRIDGE_TOKEN: bridgeToken,
        },
        stdio: ["ignore", "ignore", "pipe"],
      });
      managedChildren.add(runtime);
      runtime.stderr?.on("data", (chunk: Buffer) => { stderr += chunk.toString("utf8"); });
      return runtime;
    };
    let child = spawnManagedRuntime();

    const origin = `http://127.0.0.1:${port}`;
    const call = async (method: string, path: string, body?: unknown, capability = true) => {
      const response = await fetch(`${origin}${path}`, {
        method,
        headers: {
          ...(body === undefined ? {} : { "content-type": "application/json" }),
          ...(capability ? { "X-Morde-OpenMausBot-Capability": bridgeToken } : {}),
        },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      return { status: response.status, body: await response.json() as Record<string, any> };
    };

    const waitUntilHealthy = async (runtime: ChildProcess) => {
      const deadline = Date.now() + 20_000;
      let ready = false;
      while (Date.now() < deadline) {
        if (runtime.exitCode !== null) throw new Error(`managed OpenMausBot exited before ready: ${stderr}`);
        try {
          const response = await call("GET", "/api/health");
          if (response.status === 200) { ready = true; break; }
        } catch { /* The local runtime is still starting. */ }
        await new Promise((resolve) => setTimeout(resolve, 100));
      }
      expect(ready, `managed OpenMausBot did not become healthy: ${stderr}`).toBe(true);
    };
    await waitUntilHealthy(child);

    const createdBot = await call("POST", "/api/bots", { name: "Routine Fixture Bot", browser: false });
    expect(createdBot.status, JSON.stringify(createdBot.body)).toBe(201);
    const otherCreatedBot = await call("POST", "/api/bots", { name: "Other Routine Fixture Bot", browser: false });
    expect(otherCreatedBot.status, JSON.stringify(otherCreatedBot.body)).toBe(201);
    const botId = createdBot.body.bot.id as string;
    const otherBotId = otherCreatedBot.body.bot.id as string;

    const created = await call("POST", "/api/routines", {
      requestId: "managed-routine-paused-fixture",
      target: "bot",
      name: "Morde pause fixture",
      prompt: "Do not run during this test.",
      botId,
      enabled: false,
      schedule: { type: "once", at: Date.now() + 86_400_000 },
      durationMinutes: 15,
    });
    expect(created.status, JSON.stringify(created.body)).toBe(201);
    const routineID = created.body.routine.id as string;
    const initialUpdatedAt = created.body.routine.updatedAt as number;

    expect((await call("PATCH", `/api/routines/${routineID}`, {
      botId: otherBotId, enabled: true, expectedUpdatedAt: initialUpdatedAt,
    })).status).toBe(404);
    expect((await call("PATCH", `/api/routines/${routineID}`, {
      botId, enabled: true, expectedUpdatedAt: initialUpdatedAt, prompt: "rewrite",
    })).status).toBe(400);
    expect((await call("PATCH", `/api/routines/${routineID}`, {
      botId, enabled: true, expectedUpdatedAt: initialUpdatedAt - 1,
    })).status).toBe(409);

    const updated = await call("PATCH", `/api/routines/${routineID}`, {
      botId, enabled: true, expectedUpdatedAt: initialUpdatedAt,
    });
    expect(updated.status).toBe(200);
    expect(updated.body.routine).toMatchObject({ id: routineID, botId, target: "bot", enabled: true });
    expect(updated.body.routine.updatedAt).toBeGreaterThan(initialUpdatedAt);
    expect(Object.keys(updated.body.routine).sort()).toEqual(["botId", "enabled", "id", "nextRunAt", "target", "updatedAt"]);

    const retry = await call("PATCH", `/api/routines/${routineID}`, {
      botId, enabled: true, expectedUpdatedAt: initialUpdatedAt,
    });
    expect(retry.status).toBe(200);
    expect(retry.body.routine.updatedAt).toBe(updated.body.routine.updatedAt);

    expect((await call("PATCH", `/api/routines/${routineID}`, {
      botId, enabled: false, expectedUpdatedAt: updated.body.routine.updatedAt,
    }, false)).status).toBe(403);

    const managedCreateBody = {
      requestId: "managed-routine-create-fixture",
      botId,
      target: "bot",
      name: "Morde managed daily report",
      prompt: "Summarize the synthetic fixture only.",
      schedule: { type: "once", at: Date.now() + 86_400_000 },
      enabled: true,
    };
    const managedCreated = await call("POST", "/api/routines", managedCreateBody);
    expect(managedCreated.status, JSON.stringify(managedCreated.body)).toBe(201);
    expect(managedCreated.body.routine).toMatchObject({ botId, target: "bot", name: managedCreateBody.name, enabled: true });
    expect(managedCreated.body.routine).not.toHaveProperty("prompt");

    const managedCreateRetry = await call("POST", "/api/routines", managedCreateBody);
    expect(managedCreateRetry.status).toBe(201);
    expect(managedCreateRetry.body.routine.id).toBe(managedCreated.body.routine.id);
    expect((await call("POST", "/api/routines", { ...managedCreateBody, name: "Changed payload" })).status).toBe(409);

    const managedRoutineID = managedCreated.body.routine.id as string;
    const managedUpdatedAt = managedCreated.body.routine.updatedAt as number;
    const managedRunPath = `/api/routines/${managedRoutineID}/run`;
    expect((await call("POST", managedRunPath, {
      requestId: "managed-routine-wrong-bot",
      botId: otherBotId,
      expectedUpdatedAt: managedUpdatedAt,
    })).status).toBe(404);
    expect((await call("POST", managedRunPath, {
      requestId: "managed-routine-stale-run",
      botId,
      expectedUpdatedAt: managedUpdatedAt - 1,
    })).status).toBe(409);

    const managedRunBody = {
      requestId: "managed-routine-run-fixture",
      botId,
      expectedUpdatedAt: managedUpdatedAt,
    };
    const managedRun = await call("POST", managedRunPath, managedRunBody);
    expect(managedRun.status, JSON.stringify(managedRun.body)).toBe(201);
    expect(managedRun.body.run).toMatchObject({ routineId: managedRoutineID, botId, target: "bot" });
    const managedRunRetry = await call("POST", managedRunPath, managedRunBody);
    expect(managedRunRetry.status).toBe(201);
    expect(managedRunRetry.body.run.id).toBe(managedRun.body.run.id);
    expect((await call("POST", managedRunPath, { ...managedRunBody, expectedUpdatedAt: managedUpdatedAt + 1 })).status).toBe(409);

    const routineSnapshot = await call("GET", "/api/routines");
    expect(routineSnapshot.status).toBe(200);
    expect(routineSnapshot.body.runs.filter((run: { id: string }) => run.id === managedRun.body.run.id)).toHaveLength(1);

    const manualRunDeadline = Date.now() + 20_000;
    let manualRunStatus = "queued";
    while (Date.now() < manualRunDeadline && manualRunStatus !== "completed") {
      const snapshot = await call("GET", "/api/routines");
      manualRunStatus = snapshot.body.runs.find((run: { id: string }) => run.id === managedRun.body.run.id)?.status ?? "missing";
      if (manualRunStatus !== "completed") await new Promise((resolve) => setTimeout(resolve, 100));
    }
    expect(manualRunStatus, `manual routine was not completed; model calls: ${modelRequests.length}; runtime: ${stderr}`).toBe("completed");

    const dailyCreateBody = {
      requestId: "managed-routine-daily-restart-fixture",
      botId,
      target: "bot",
      name: "Morde daily restart report",
      prompt: "Produce the synthetic daily restart report.",
      schedule: { type: "daily", time: "23:59", weekdays: [0, 1, 2, 3, 4, 5, 6] },
      enabled: true,
    };
    const dailyCreated = await call("POST", "/api/routines", dailyCreateBody);
    expect(dailyCreated.status, JSON.stringify(dailyCreated.body)).toBe(201);
    const dailyRoutineID = dailyCreated.body.routine.id as string;

    await waitForExit(child, { signal: "SIGTERM", graceMs: 5_000 });
    managedChildren.delete(child);

    // Bring the persisted daily plan two calendar days behind inside this test's own temporary runtime profile. On
    // restart, the newest due occurrence should run once and the two older occurrences should become one missed row.
    const now = new Date();
    const latestDue = new Date(now);
    latestDue.setSeconds(0, 0);
    latestDue.setMinutes(latestDue.getMinutes() - 5);
    const firstDue = new Date(latestDue);
    firstDue.setDate(firstDue.getDate() - 2);
    const pad = (value: number) => String(value).padStart(2, "0");
    const routinesPath = join(data, "routines.json");
    const persisted = JSON.parse(readFileSync(routinesPath, "utf8")) as { routines: Array<Record<string, any>> };
    const dailyRoutine = persisted.routines.find((routine) => routine.id === dailyRoutineID);
    if (!dailyRoutine) throw new Error("The daily plan must be durable before the runtime stops.");
    Object.assign(dailyRoutine, {
      schedule: { type: "daily", time: `${pad(firstDue.getHours())}:${pad(firstDue.getMinutes())}`, weekdays: [0, 1, 2, 3, 4, 5, 6] },
      nextRunAt: firstDue.getTime(),
    });
    writeFileSync(routinesPath, JSON.stringify(persisted));

    stderr = "";
    child = spawnManagedRuntime();
    await waitUntilHealthy(child);

    let restartedSnapshot: RoutineSnapshot | undefined;
    const recoveryDeadline = Date.now() + 30_000;
    while (Date.now() < recoveryDeadline) {
      const snapshot = await call("GET", "/api/routines");
      expect(snapshot.status, JSON.stringify(snapshot.body)).toBe(200);
      const currentSnapshot = parseRoutineSnapshot(snapshot.body);
      restartedSnapshot = currentSnapshot;
      const dailyRuns = currentSnapshot.runs.filter((run) => run.routineId === dailyRoutineID);
      if (dailyRuns.some((run) => run.status === "completed") && dailyRuns.some((run) => run.status === "missed")) break;
      await new Promise((resolve) => setTimeout(resolve, 150));
    }
    if (!restartedSnapshot) throw new Error("The runtime returned no routine recovery snapshot.");
    const recoveredDailyRuns = restartedSnapshot.runs.filter((run) => run.routineId === dailyRoutineID && run.triggerSource === "schedule");
    expect(recoveredDailyRuns.filter((run) => run.status === "completed")).toHaveLength(1);
    expect(recoveredDailyRuns.filter((run) => run.status === "missed")).toHaveLength(1);
    expect(recoveredDailyRuns).toHaveLength(2);
    const recoveredDailyRoutine = restartedSnapshot.routines.find((routine) => routine.id === dailyRoutineID);
    if (!recoveredDailyRoutine || typeof recoveredDailyRoutine.nextRunAt !== "number") {
      throw new Error("The recovered daily plan must have a next run time.");
    }
    expect(recoveredDailyRoutine.nextRunAt).toBeGreaterThan(Date.now());
    expect(modelRequests.some((request) => JSON.stringify(request).includes(dailyCreateBody.prompt))).toBe(true);

    // Several reads plus another scheduler interval must not create a second run for the recovered occurrence.
    await new Promise((resolve) => setTimeout(resolve, 1_200));
    for (let read = 0; read < 3; read += 1) {
      const snapshot = await call("GET", "/api/routines");
      expect(snapshot.body.runs.filter((run: { routineId: string; triggerSource: string }) => run.routineId === dailyRoutineID && run.triggerSource === "schedule")).toHaveLength(2);
    }

    const createAfterRestart = await call("POST", "/api/routines", managedCreateBody);
    expect(createAfterRestart.status, JSON.stringify(createAfterRestart.body)).toBe(201);
    expect(createAfterRestart.body.routine.id).toBe(managedRoutineID);
    const runAfterRestart = await call("POST", managedRunPath, managedRunBody);
    expect(runAfterRestart.status, JSON.stringify(runAfterRestart.body)).toBe(201);
    expect(runAfterRestart.body.run.id).toBe(managedRun.body.run.id);

    const snapshotAfterRestart = await call("GET", "/api/routines");
    expect(snapshotAfterRestart.status).toBe(200);
    expect(snapshotAfterRestart.body.routines.filter((routine: { id: string }) => routine.id === managedRoutineID)).toHaveLength(1);
    expect(snapshotAfterRestart.body.runs.filter((run: { id: string }) => run.id === managedRun.body.run.id)).toHaveLength(1);
    expect(routineCapabilityRequests).toHaveLength(2);
    expect(routineCapabilityRequests.every(({ body, bridgeCapability }) =>
      bridgeCapability === bridgeToken && body.ownerId === ownerId && body.botId === botId &&
      (body.routineId === managedRoutineID || body.routineId === dailyRoutineID) && Boolean(body.runId && body.threadId),
    )).toBe(true);
    expect(modelRequestCapabilities).toHaveLength(modelRequests.length);
    expect(issuedRoutineModelCapabilities).toHaveLength(2);
    expect(modelRequestCapabilities.every((authorization) => issuedRoutineModelCapabilities.includes(authorization.replace(/^Bearer /u, "")))).toBe(true);
    expect(JSON.stringify(modelRequests)).not.toContain(bridgeToken);
  }, 45_000);
});
