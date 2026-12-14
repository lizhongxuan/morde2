const RESOURCE_CAPABILITY = /^morde-resource-cap-v1\.[A-Za-z0-9_-]{43}$/u;

export function validMordeResourceCapability(value: string): boolean {
  return RESOURCE_CAPABILITY.test(value);
}

/** In-memory association only; callers must revoke it when the turn ends. */
export class MordeResourceCapabilityBindings {
  private readonly byGeneration = new Map<string, string>();

  bind(generation: string, capability: string): void {
    if (!generation || !validMordeResourceCapability(capability)) throw new Error("invalid Morde resource capability binding");
    this.byGeneration.set(generation, capability);
  }

  forGeneration(generation: string): string | undefined {
    return this.byGeneration.get(generation);
  }

  revoke(generation: string): void {
    this.byGeneration.delete(generation);
  }
}
