const MODEL_CONNECTION_ID = /^p[a-z0-9]{7}$/u;
export const MORDE_MODEL_INSTANCE_ID = "morde";
export const MAX_MORDE_MODEL_CONNECTIONS = 512;

/** Parse the owner-scoped connection ID list supplied only by Morde's local bridge. */
export function parseMordeModelConnectionIDs(value: unknown): string[] | null {
  if (!Array.isArray(value) || value.length > MAX_MORDE_MODEL_CONNECTIONS) return null;
  const ids: string[] = [];
  const seen = new Set<string>();
  for (const item of value) {
    if (typeof item !== "string" || !MODEL_CONNECTION_ID.test(item) || seen.has(item)) return null;
    ids.push(item);
    seen.add(item);
  }
  return ids.sort();
}

export function mordeModelConnectionIDsFromEnvironment(value: string | undefined): string[] {
  if (!value) return [];
  const parsed = parseMordeModelConnectionIDs(value.split(","));
  return parsed ?? [];
}

/** Unknown, malformed, or out-of-catalog capabilities never grant access. */
export function mordeCapabilityIDsFromEnvironment(value: string | undefined, modelIDs: readonly string[]): string[] {
  const ids = mordeModelConnectionIDsFromEnvironment(value);
  const models = new Set(modelIDs);
  return ids.every((id) => models.has(id)) ? ids : [];
}

export function parseMordeCapabilityIDs(value: unknown, modelIDs: readonly string[]): string[] | null {
  // A legacy Portal sends no capability fields: preserve text, deny capabilities.
  if (value === undefined) return [];
  const ids = parseMordeModelConnectionIDs(value);
  const models = new Set(modelIDs);
  return ids && ids.every((id) => models.has(id)) ? ids : null;
}
