import { EventEmitter } from "node:events";
import type { ChildProcess } from "node:child_process";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const observed = vi.hoisted(() => ({ ps: [] as string[][], taskkill: [] as string[][], fakeTaskkill: false }));

vi.mock("node:child_process", async (importOriginal) => {
  const actual = await importOriginal<typeof import("node:child_process")>();
  const execFile = actual.execFile as unknown as (...args: unknown[]) => unknown;
  const execFileSync = actual.execFileSync as unknown as (...args: unknown[]) => unknown;
  return {
    ...actual,
    execFile: (...args: unknown[]) => {
      if (args[0] === "taskkill" && observed.fakeTaskkill) {
        const options = args[2] as { env?: NodeJS.ProcessEnv };
        observed.taskkill.push(Object.keys(options.env ?? process.env).map((name) => name.toUpperCase()));
        queueMicrotask(() => (args[3] as (error: Error) => void)(new Error("simulated taskkill failure")));
        return {};
      }
      return execFile(...args);
    },
    execFileSync: (...args: unknown[]) => {
      if (args[0] === "/bin/ps") {
        const options = args[2] as { env?: NodeJS.ProcessEnv };
        observed.ps.push(Object.keys(options.env ?? process.env).map((name) => name.toUpperCase()));
      }
      return execFileSync(...args);
    },
  };
});

const { execCli, killCliTree, spawnCli } = await import("./procs.ts");
const { botBox } = await import("./bot-box/box.ts");
const FORBIDDEN = ["OMB_MORDE_BRIDGE_TOKEN", "MORDE_OPENMAUSBOT_BRIDGE_TOKEN"];
const REQUIRED = ["OMB_MORDE_MANAGED", "OMB_COMMS_TOKEN", "OMB_CONTROL_TOKEN", "OMB_BOT_ID", "OMB_THREAD_ID", "OMB_MCP_TOKEN_AGENTS", "ORDINARY_SETTING"];
const report = (requireManaged = true) => `
  const names = Object.keys(process.env).map((name) => name.toUpperCase());
  const forbidden = ${JSON.stringify(FORBIDDEN)}.filter((name) => names.includes(name));
  const missing = ${JSON.stringify(requireManaged ? REQUIRED : REQUIRED.filter((name) => name !== "OMB_MORDE_MANAGED"))}.filter((name) => !names.includes(name));
  process.stdout.write(JSON.stringify({ forbidden, missing }));
`;

function configureParent() {
  for (const [name, value] of Object.entries({
    OMB_MORDE_BRIDGE_TOKEN: "synthetic", morde_openmausbot_bridge_token: "synthetic",
    OMB_MORDE_MANAGED: "1", OMB_COMMS_TOKEN: "turn", OMB_CONTROL_TOKEN: "turn",
    OMB_BOT_ID: "bot", OMB_THREAD_ID: "thread", OMB_MCP_TOKEN_AGENTS: "turn", ORDINARY_SETTING: "kept",
  })) vi.stubEnv(name, value);
}

async function spawnReport(env?: NodeJS.ProcessEnv, owner: "bot" | "openmausbot" = "openmausbot", boxed = false, requireManaged = true) {
  const child = spawnCli(process.execPath, ["-e", report(requireManaged)], { stdio: ["pipe", "pipe", "pipe"], box: boxed, ...(env ? { env } : {}) }, owner);
  child.stdin.end();
  let output = "";
  child.stdout.setEncoding("utf8");
  child.stdout.on("data", (part: string) => { output += part; });
  const status = await new Promise<number | null>((resolve, reject) => {
    child.once("error", reject);
    child.once("close", resolve);
  });
  expect(status).toBe(0);
  return JSON.parse(output);
}

function execReport(env?: NodeJS.ProcessEnv) {
  return new Promise<string>((resolve, reject) => execCli(process.execPath, ["-e", report()], { ...(env ? { env } : {}), timeout: 5_000 }, (error, stdout) => {
    if (error) reject(error); else resolve(stdout);
  }));
}

describe("Morde bridge credentials at process launch", () => {
  beforeEach(() => { configureParent(); observed.ps = []; observed.taskkill = []; });
  afterEach(() => { vi.unstubAllEnvs(); vi.restoreAllMocks(); observed.fakeTaskkill = false; });

  it.each(["openmausbot", "bot"] as const)("filters inherited spawnCli environments for %s", async (owner) => {
    expect(await spawnReport(undefined, owner)).toEqual({ forbidden: [], missing: [] });
    expect(Object.hasOwn(process.env, "OMB_MORDE_BRIDGE_TOKEN")).toBe(true);
  });

  it("filters explicit spawnCli environments without mutating them", async () => {
    const env = { ...process.env };
    expect(await spawnReport(env)).toEqual({ forbidden: [], missing: [] });
    expect(Object.hasOwn(env, "OMB_MORDE_BRIDGE_TOKEN")).toBe(true);
  });

  it.each(["0", undefined])("filters spawnCli regardless of the managed marker (%s)", async (managed) => {
    const env = { ...process.env };
    if (managed === undefined) delete env.OMB_MORDE_MANAGED;
    else env.OMB_MORDE_MANAGED = managed;
    expect(await spawnReport(env, "bot", false, managed !== undefined)).toEqual({ forbidden: [], missing: [] });
  });

  it("filters both before and after a boxed environment is prepared", async () => {
    let received: string[] = [];
    vi.spyOn(botBox, "wrap").mockImplementation((request) => {
      received = Object.keys(request.env).map((name) => name.toUpperCase()).filter((name) => FORBIDDEN.includes(name));
      return {
        command: request.command, args: request.args,
        env: { ...request.env, OMB_MORDE_BRIDGE_TOKEN: "synthetic", morde_openmausbot_bridge_token: "synthetic" },
        extraFds: [], token: null, release: () => {}, unbrokered: [], plan: {},
      } as unknown as NonNullable<ReturnType<typeof botBox.wrap>>;
    });
    expect(await spawnReport(undefined, "bot", true)).toEqual({ forbidden: [], missing: [] });
    expect(received).toEqual([]);
  });

  it.each(["inherited", "explicit"] as const)("filters %s execCli environments", async (mode) => {
    const env = mode === "explicit" ? { ...process.env } : undefined;
    expect(JSON.parse(await execReport(env))).toEqual({ forbidden: [], missing: [] });
  });

  it.skipIf(process.platform !== "darwin")("filters the macOS process-table helper environment", async () => {
    await spawnReport();
    expect(observed.ps.length).toBeGreaterThan(0);
    for (const names of observed.ps) expect(names.filter((name) => FORBIDDEN.includes(name))).toEqual([]);
  });

  it("filters the Windows taskkill helper environment", async () => {
    const platform = process.platform;
    const raw = Object.assign(new EventEmitter(), { pid: 4300, exitCode: null as number | null, signalCode: null });
    const child = Object.assign(raw, {
      kill() { raw.exitCode = 1; raw.emit("exit", 1, null); return true; },
    }) as unknown as ChildProcess;
    observed.fakeTaskkill = true;
    Object.defineProperty(process, "platform", { value: "win32", configurable: true });
    try {
      expect(await killCliTree(child, 1_000)).toBe(true);
      expect(observed.taskkill).toHaveLength(1);
      expect(observed.taskkill[0]!.filter((name) => FORBIDDEN.includes(name))).toEqual([]);
    } finally {
      Object.defineProperty(process, "platform", { value: platform, configurable: true });
    }
  });
});
