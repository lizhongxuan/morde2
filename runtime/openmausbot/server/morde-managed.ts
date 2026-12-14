import { parseToolScope, type ToolScope } from "../shared/tool-scope.ts";

/** Whether this runtime was started and scoped by Morde's per-user manager. */
export function isMordeManagedRuntime(env: NodeJS.ProcessEnv = process.env): boolean {
  return env.OMB_MORDE_MANAGED === "1" || Boolean(env.OMB_MORDE_BRIDGE_TOKEN?.trim());
}

/** Skill Burger's internal run/edit tools are not part of a Morde-managed OpenMausBot runtime. */
export function skillBurgerToolsEnabled(cfg: { features?: { skillBurger?: boolean } }, env: NodeJS.ProcessEnv = process.env): boolean {
  return !isMordeManagedRuntime(env) && cfg.features?.skillBurger !== false;
}

export const MORDE_NATIVE_RESOURCE_TOOLS_BLOCKED =
  "This OpenMausBot native resource tool is disabled until it is connected to a Morde-authorized resource grant.";

/**
 * A managed turn may use only the question tool and the per-turn Morde resource adapter.
 * Provider-native file/shell tools and runtime-owned integrations have no Morde Host/Workspace
 * grant, revoke fence, or per-operation audit trail. Intersect the bot's saved selection with
 * that small surface so an old or permissive provider session cannot inherit wider access.
 */
export function mordeManagedToolScope(value: unknown): ToolScope {
  const parsed = parseToolScope(value);
  if (!parsed.ok) throw new Error(parsed.error);

  const scope = parsed.scope;
  const allow = scope?.allow === undefined
    ? ["native:ask_user", "mcp:morde:*"]
    : scope.allow.flatMap((selector) => {
      if (selector === "native:*") return ["native:ask_user"];
      if (selector === "native:ask_user" || selector.startsWith("mcp:morde:")) return [selector];
      return [];
    });
  const deny = scope?.deny?.filter((selector) => selector === "native:*" || selector === "native:ask_user" || selector.startsWith("mcp:morde:"));

  return {
    allow: [...new Set(allow)],
    ...(deny?.length ? { deny } : {}),
  };
}

const NATIVE_RESOURCE_ROUTES = new Map<string, ReadonlySet<string>>([
  ["/api/internal/browser/mcp", new Set(["POST"])],
  ["/api/internal/computer-asks", new Set(["POST"])],
  ["/api/internal/computer/mcp", new Set(["POST"])],
  ["/api/internal/computer-control", new Set(["GET"])],
  ["/api/internal/computer/journal", new Set(["POST"])],
  ["/api/internal/computer/select", new Set(["GET", "POST"])],
  ["/api/internal/attach-file", new Set(["POST"])],
  ["/api/internal/vm-exec", new Set(["POST"])],
  ["/api/internal/email/mcp", new Set(["POST"])],
  ["/api/internal/device/mcp", new Set(["POST"])],
  ["/api/internal/phone/claim", new Set(["POST"])],
  ["/api/internal/connectors/mcp", new Set(["POST"])],
  ["/api/internal/connectors/request", new Set(["POST"])],
  ["/api/internal/shared-computers", new Set(["GET", "POST"])],
  ["/api/internal/mcp-servers", new Set(["POST"])],
  ["/api/internal/fill-login", new Set(["POST"])],
  ["/api/internal/request-credential", new Set(["POST"])],
  ["/api/internal/request-sign-in", new Set(["POST"])],
  ["/api/internal/apps/publish", new Set(["POST"])],
  ["/api/internal/pages/publish", new Set(["POST"])],
  ["/api/internal/pages/unpublish", new Set(["POST"])],
  ["/api/internal/share", new Set(["POST"])],
  ["/api/internal/skill-burgers/run", new Set(["POST"])],
  ["/api/internal/skill-burgers/resume", new Set(["POST"])],
  ["/api/internal/skill-burgers/edit", new Set(["POST"])],
  ["/api/internal/skill-burgers/undo", new Set(["POST"])],
  ["/api/internal/skills/stage", new Set(["POST"])],
]);

/** Native OpenMausBot resource routes stay closed until each has a Morde grant, revoke fence and audit trail. */
export function mordeManagedNativeResourceRoute(method: string, path: string): boolean {
  return NATIVE_RESOURCE_ROUTES.get(path)?.has(method) === true;
}
