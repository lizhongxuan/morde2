import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { mcpCommandEnvironment, writableCache } from "./mcp-environment.ts";

describe("the npm cache an MCP command gets", () => {
  it("swaps a cache the server cannot write for its own, whatever the variable's case", () => {
    const env = mcpCommandEnvironment({ NPM_CONFIG_CACHE: "/data/.npm", PATH: "/bin" }, {}, () => false);
    expect(env.NPM_CONFIG_CACHE).toBeUndefined();
    expect(env.npm_config_cache).toContain("openmausbot-mcp-npm-");
    expect(env.PATH).toBe("/bin");
    expect(mcpCommandEnvironment({ HOME: "/data", LOCALAPPDATA: "C:\\data" }, {}, () => false).npm_config_cache).toContain("openmausbot-mcp-npm-");
  });

  it("keeps a cache that works, and a server's own setting always wins", () => {
    expect(mcpCommandEnvironment({ npm_config_cache: "/home/me/.npm" }, {}, () => true).npm_config_cache).toBe("/home/me/.npm");
    expect(mcpCommandEnvironment({ npm_config_cache: "/data/.npm" }, { npm_config_cache: "/srv/cache" }, () => false).npm_config_cache).toBe("/srv/cache");
  });

  it.each([true, false])("removes Morde control credentials after merging explicit MCP settings (cache writable=%s)", (cacheWritable) => {
    const base = {
      PATH: "/bin", npm_config_cache: "/base-cache", omb_morde_bridge_token: "synthetic",
      OMB_COMMS_TOKEN: "turn-synthetic", OMB_BOT_ID: "bot-synthetic",
    };
    const configured = {
      OMB_MORDE_BRIDGE_TOKEN: "synthetic", MoRdE_OpenMausBot_Bridge_Token: "synthetic",
      OMB_MCP_TOKEN_AGENTS: "turn-synthetic", ORDINARY_SETTING: "kept",
      OMB_CLOUD_EXPLICIT: "server-owned",
    };
    const env = mcpCommandEnvironment(base, configured, () => cacheWritable);
    for (const name of ["omb_morde_bridge_token", "OMB_MORDE_BRIDGE_TOKEN", "MoRdE_OpenMausBot_Bridge_Token"]) {
      expect(env).not.toHaveProperty(name);
    }
    expect(env).toMatchObject({ PATH: "/bin", OMB_COMMS_TOKEN: "turn-synthetic", OMB_MCP_TOKEN_AGENTS: "turn-synthetic", OMB_BOT_ID: "bot-synthetic", ORDINARY_SETTING: "kept", OMB_CLOUD_EXPLICIT: "server-owned" });
    expect(base).toHaveProperty("omb_morde_bridge_token");
    expect(configured).toHaveProperty("OMB_MORDE_BRIDGE_TOKEN");
  });

  it("counts a cache that does not exist yet as writable when its nearest folder is", () => {
    const home = mkdtempSync(join(tmpdir(), "omb-npm-home-"));
    try {
      expect(writableCache(join(home, ".npm"))).toBe(true);
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  });
});
