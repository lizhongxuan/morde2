import { describe, expect, it } from "vitest";
import { mordeCapabilityIDsFromEnvironment, mordeModelConnectionIDsFromEnvironment, parseMordeCapabilityIDs, parseMordeModelConnectionIDs } from "./morde-model-catalog.ts";

describe("Morde model catalog", () => {
  it("accepts only unique owner-scoped Morde model connection IDs", () => {
    expect(parseMordeModelConnectionIDs(["p7654321", "p1234567"])).toEqual(["p1234567", "p7654321"]);
    expect(parseMordeModelConnectionIDs([])).toEqual([]);
    expect(parseMordeModelConnectionIDs(["openrouter/model"])).toBeNull();
    expect(parseMordeModelConnectionIDs(["p1234567", "p1234567"])).toBeNull();
    expect(parseMordeModelConnectionIDs("p1234567")).toBeNull();
  });

  it("fails closed on malformed startup environment", () => {
    expect(mordeModelConnectionIDsFromEnvironment("p7654321,p1234567")).toEqual(["p1234567", "p7654321"]);
    expect(mordeModelConnectionIDsFromEnvironment("p1234567,not-a-connection")).toEqual([]);
    expect(mordeModelConnectionIDsFromEnvironment(undefined)).toEqual([]);
  });

  it("does not inherit unknown capabilities from legacy or malformed catalogs", () => {
    const ids = ["p1234567"];
    expect(parseMordeCapabilityIDs(undefined, ids)).toEqual([]);
    expect(parseMordeCapabilityIDs(["p1234567"], ids)).toEqual(ids);
    expect(parseMordeCapabilityIDs(["p7654321"], ids)).toBeNull();
    expect(parseMordeCapabilityIDs(null, ids)).toBeNull();
    expect(mordeCapabilityIDsFromEnvironment(undefined, ids)).toEqual([]);
    expect(mordeCapabilityIDsFromEnvironment("p1234567,bad", ids)).toEqual([]);
    expect(mordeCapabilityIDsFromEnvironment("p1234567,p7654321", ids)).toEqual([]);
  });
});
