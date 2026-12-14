import { describe, expect, it } from "vitest";

import { allowsTool } from "../shared/tool-scope.ts";
import { assertToolScopeSupported, TOOL_SCOPE_SUPPORT } from "../shared/tool-scope-support.ts";
import { MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED, mordeManagedNativeResourceRoute, mordeManagedToolScope } from "./morde-managed.ts";

describe("Morde-managed native resource routes", () => {
  it("blocks native resource side effects before the route reads a body", () => {
    const blocked = [
      ["POST", "/api/internal/browser/mcp"],
      ["POST", "/api/internal/computer-asks"],
      ["POST", "/api/internal/computer/mcp"],
      ["GET", "/api/internal/computer-control"],
      ["POST", "/api/internal/computer/journal"],
      ["GET", "/api/internal/computer/select"],
      ["POST", "/api/internal/computer/select"],
      ["POST", "/api/internal/attach-file"],
      ["POST", "/api/internal/vm-exec"],
      ["POST", "/api/internal/email/mcp"],
      ["POST", "/api/internal/device/mcp"],
      ["POST", "/api/internal/phone/claim"],
      ["POST", "/api/internal/connectors/mcp"],
      ["POST", "/api/internal/connectors/request"],
      ["GET", "/api/internal/shared-computers"],
      ["POST", "/api/internal/shared-computers"],
      ["POST", "/api/internal/mcp-servers"],
      ["POST", "/api/internal/fill-login"],
      ["POST", "/api/internal/request-credential"],
      ["POST", "/api/internal/request-sign-in"],
      ["POST", "/api/internal/apps/publish"],
      ["POST", "/api/internal/pages/publish"],
      ["POST", "/api/internal/pages/unpublish"],
      ["POST", "/api/internal/share"],
      ["POST", "/api/internal/skill-burgers/run"],
      ["POST", "/api/internal/skill-burgers/resume"],
      ["POST", "/api/internal/skill-burgers/edit"],
      ["POST", "/api/internal/skill-burgers/undo"],
      ["POST", "/api/internal/skills/stage"],
    ] as const;
    for (const [method, path] of blocked) expect(mordeManagedNativeResourceRoute(method, path), `${method} ${path}`).toBe(true);
    expect(MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED).toContain("Morde-authorized resource grant");
  });

  it("does not block unrelated or read-only internal routes", () => {
    for (const [method, path] of [
      ["GET", "/api/internal/skills"],
      ["POST", "/api/internal/memory"],
      ["GET", "/api/internal/agents"],
      ["GET", "/api/internal/shared-computers".concat("/status")],
      ["POST", "/api/internal/browser/mcp".concat("/preview")],
    ]) expect(mordeManagedNativeResourceRoute(method, path), `${method} ${path}`).toBe(false);
  });
});

describe("Morde-managed turn tool scope", () => {
  it("keeps only questions and the per-turn Morde resource adapter by default", () => {
    const scope = mordeManagedToolScope(undefined);
    expect(scope).toEqual({ allow: ["native:ask_user", "mcp:morde:*"] });
    expect(allowsTool(scope, { kind: "native", name: "ask_user" })).toBe(true);
    for (const name of ["Bash", "Read", "Write", "computer", "browser", "image_gen"]) {
      expect(allowsTool(scope, { kind: "native", name }), name).toBe(false);
    }
    expect(allowsTool(scope, { kind: "mcp", server: "morde", name: "read_workspace" })).toBe(true);
    expect(allowsTool(scope, { kind: "mcp", server: "computer", name: "click" })).toBe(false);
    expect(allowsTool(scope, { kind: "mcp", server: "fixture", name: "read_notes" })).toBe(false);
  });

  it("intersects with an explicit bot scope and keeps its denies", () => {
    const scope = mordeManagedToolScope({
      allow: ["native:*", "mcp:morde:read_workspace", "mcp:fixture:read_notes"],
      deny: ["native:ask_user", "mcp:morde:read_workspace", "mcp:fixture:read_notes"],
    });
    expect(scope).toEqual({
      allow: ["native:ask_user", "mcp:morde:read_workspace"],
      deny: ["native:ask_user", "mcp:morde:read_workspace"],
    });
    expect(allowsTool(scope, { kind: "native", name: "ask_user" })).toBe(false);
    expect(allowsTool(scope, { kind: "mcp", server: "morde", name: "read_workspace" })).toBe(false);
    expect(allowsTool(scope, { kind: "mcp", server: "morde", name: "write_workspace" })).toBe(false);
    expect(allowsTool(scope, { kind: "mcp", server: "fixture", name: "read_notes" })).toBe(false);
  });

  it("does not widen an empty scope and rejects malformed scopes", () => {
    expect(mordeManagedToolScope({ allow: [] })).toEqual({ allow: [] });
    expect(() => mordeManagedToolScope({ allow: "native:*" })).toThrow(/tool selection/i);
  });

  it("refuses managed dispatch on providers without verified native tool narrowing", () => {
    const scope = mordeManagedToolScope(undefined);
    for (const [engine, support] of Object.entries(TOOL_SCOPE_SUPPORT)) {
      if (support === "native-and-mcp") {
        expect(assertToolScopeSupported(engine, scope), engine).toEqual(scope);
      } else {
        expect(() => assertToolScopeSupported(engine, scope), engine).toThrow(/native tool selection.*not supported|tool selection is not supported/i);
      }
    }
  });
});
