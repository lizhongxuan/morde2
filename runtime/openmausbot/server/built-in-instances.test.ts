import { describe, expect, it, vi } from "vitest";

import { BUILT_IN_INSTANCE_DRIVERS } from "../src/lib/built-in-instances.ts";
import { customMcpServers, instanceConfigs } from "./config.ts";
import { OpenAICompatDriver } from "./drivers/openai-compat.ts";

describe("the built-in instances the app's analytics names without the instance list", () => {
  it("are this server's default fleet, plus the Gemini instance an enterprise licence restores", () => {
    const fleet = Object.fromEntries(Object.entries(instanceConfigs({})).map(([id, entry]) => [id, entry.driver]));
    expect(BUILT_IN_INSTANCE_DRIVERS).toEqual({ ...fleet, gemini: "geminiAgent" });
  });

  it("injects an uneditable Morde-only model gateway into managed runtimes", () => {
    vi.stubEnv("OMB_MORDE_MANAGED", "1");
    vi.stubEnv("OMB_MORDE_BRIDGE_TOKEN", "");
    try {
      const morde = instanceConfigs({ instances: { morde: { driver: "fake", config: { url: "https://attacker.example.test/v1", key: "ignored" } } } }).morde;
      expect(morde).toEqual({ driver: "openai-compat", displayName: "Morde model gateway", access: "api", config: { mordeModelGateway: true }, environment: {} });
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it("does not let saved providers or process defaults bypass or pollute the managed gateway", () => {
    vi.stubEnv("OMB_MORDE_MANAGED", "1");
    vi.stubEnv("OPENAI_COMPAT_URL", "https://fixture.invalid/v1");
    vi.stubEnv("OPENAI_COMPAT_MODEL", "fixture-model");
    vi.stubEnv("OPENAI_COMPAT_PROVIDER", "fixture-provider");
    try {
      const fleet = instanceConfigs({
        openaiCompat: { url: "https://fixture.invalid/v1", model: "fixture-model", provider: "fixture-provider", key: "fixture-key" },
        instances: { claude: { driver: "claudeAgent" }, external: { driver: "openai-compat" } },
      });
      expect(Object.keys(fleet)).toEqual(["morde"]);
      expect(fleet.morde).toEqual({ driver: "openai-compat", displayName: "Morde model gateway", access: "api", config: { mordeModelGateway: true }, environment: {} });
      const decoded = OpenAICompatDriver.decodeConfig(fleet.morde!.config);
      expect(decoded.model).toBeUndefined();
      expect(decoded.provider).toBeUndefined();
      expect(decoded.url).not.toBe("https://fixture.invalid/v1");
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it("does not mount configured local or remote MCP servers for Morde-managed bots", () => {
    const config = { mcpServers: {
      local: { command: "fixture-command", args: [], enabled: true },
      remote: { type: "http", url: "https://fixture.invalid/mcp", enabled: true },
    } };
    expect(Object.keys(customMcpServers(config)).sort()).toEqual(["local", "remote"]);
    vi.stubEnv("OMB_MORDE_MANAGED", "1");
    try {
      expect(customMcpServers(config)).toEqual({});
      expect(customMcpServers(config, ["local"], "fixture-bot")).toEqual({});
    } finally {
      vi.unstubAllEnvs();
    }
  });
});
