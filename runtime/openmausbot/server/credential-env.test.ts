import { describe, expect, it } from "vitest";
import { PROVIDER_CREDENTIAL_ENV, stripControlPlaneEnv, stripCredentialEnv, stripWorkspaceCredentialEnv } from "./credential-env.ts";

describe("credential env strippers", () => {
  it("drop a secret in every spelling a copied Windows environment can keep", () => {
    const env: Record<string, string | undefined> = { openai_api_key: "a", Anthropic_Api_Key: "b", ANTHROPIC_API_KEY: "c", PATH: "/bin", openai_api_key_hint: "kept" };
    stripCredentialEnv(env, PROVIDER_CREDENTIAL_ENV);
    expect(env).toEqual({ PATH: "/bin", openai_api_key_hint: "kept" });
  });

  it("keep only the exact spelling of an allowed name", () => {
    const env: Record<string, string | undefined> = { GEMINI_API_KEY: "own", gemini_api_key: "inherited", xai_api_key: "x" };
    stripCredentialEnv(env, ["GEMINI_API_KEY", "XAI_API_KEY"], new Set(["GEMINI_API_KEY"]));
    expect(env).toEqual({ GEMINI_API_KEY: "own" });
  });

  it("workspace credentials go in any casing, control-plane ones as before", () => {
    const env: Record<string, string | undefined> = { Xai_Api_Key: "x", omb_openrouter_api_key: "o", omb_cloud_ai_token: "t", HOME: "/h" };
    stripWorkspaceCredentialEnv(env);
    expect(env).toEqual({ HOME: "/h" });
  });

  it.each(["1", "0"])("keeps Morde instance credentials out of child environments (managed=%s)", (managed) => {
    const env: Record<string, string | undefined> = {
      OMB_MORDE_MANAGED: managed,
      OMB_MORDE_BRIDGE_TOKEN_HINT: "ordinary-setting",
      OMB_MORDE_BRIDGE_TOKEN: "synthetic",
      omb_morde_bridge_token: "synthetic",
      MoRdE_OpenMausBot_Bridge_Token: "synthetic",
      OMB_COMMS_TOKEN: "turn-synthetic",
      OMB_MCP_TOKEN_AGENTS: "turn-synthetic",
      OMB_BOT_ID: "bot-synthetic",
      OMB_THREAD_ID: "thread-synthetic",
      PATH: "/bin",
    };
    stripControlPlaneEnv(env);
    expect(Object.keys(env).sort()).toEqual([
      "OMB_BOT_ID", "OMB_COMMS_TOKEN", "OMB_MCP_TOKEN_AGENTS", "OMB_MORDE_BRIDGE_TOKEN_HINT", "OMB_MORDE_MANAGED", "OMB_THREAD_ID", "PATH",
    ]);
    const workspace = { ...env, OMB_MORDE_BRIDGE_TOKEN: "synthetic" };
    stripWorkspaceCredentialEnv(workspace);
    expect(workspace).not.toHaveProperty("OMB_MORDE_BRIDGE_TOKEN");
    expect(workspace).toHaveProperty("OMB_COMMS_TOKEN");
  });
});
