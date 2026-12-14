const MODEL_CAPABILITY = /^morde-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;
const COORDINATION_MODEL_CAPABILITY = /^morde-coordination-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;
const ROUTINE_MODEL_CAPABILITY = /^morde-routine-model-cap-v1\.[A-Za-z0-9_-]{43}$/u;

export function validMordeModelCapability(value: unknown): value is string {
  return typeof value === "string" && (MODEL_CAPABILITY.test(value) || ROUTINE_MODEL_CAPABILITY.test(value) || COORDINATION_MODEL_CAPABILITY.test(value));
}

export function isMordeRoutineModelCapability(value: unknown): value is string {
  return typeof value === "string" && value.startsWith("morde-routine-model-cap-v1.");
}
