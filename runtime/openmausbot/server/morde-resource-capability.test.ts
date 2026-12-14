import { describe, expect, it } from "vitest";

import { MordeResourceCapabilityBindings, validMordeResourceCapability } from "./morde-resource-capability.ts";

describe("Morde resource capability turn bindings", () => {
  it("accepts only the versioned opaque bearer shape", () => {
    expect(validMordeResourceCapability(`morde-resource-cap-v1.${"a".repeat(43)}`)).toBe(true);
    expect(validMordeResourceCapability("morde-resource-cap-v1.short")).toBe(false);
    expect(validMordeResourceCapability(`morde-model-cap-v1.${"a".repeat(43)}`)).toBe(false);
    expect(validMordeResourceCapability(`morde-resource-cap-v1.${"a".repeat(42)}.`)).toBe(false);
  });

  it("isolates capabilities by generation and drops them on turn revocation", () => {
    const bindings = new MordeResourceCapabilityBindings();
    const first = `morde-resource-cap-v1.${"a".repeat(43)}`;
    const second = `morde-resource-cap-v1.${"b".repeat(43)}`;
    bindings.bind("turn-one", first);
    bindings.bind("turn-two", second);
    expect(bindings.forGeneration("turn-one")).toBe(first);
    expect(bindings.forGeneration("turn-two")).toBe(second);
    bindings.revoke("turn-one");
    expect(bindings.forGeneration("turn-one")).toBeUndefined();
    expect(bindings.forGeneration("turn-two")).toBe(second);
  });

  it("does not serialize or enumerate the secret binding map", () => {
    const bindings = new MordeResourceCapabilityBindings();
    const capability = `morde-resource-cap-v1.${"c".repeat(43)}`;
    bindings.bind("turn", capability);
    expect(JSON.stringify(bindings)).not.toContain(capability);
  });
});
