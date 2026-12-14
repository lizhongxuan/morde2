// Routines and runs as routines.json holds them, read back into the shapes RoutineManager works with: anything a hand
// edit or an older version left out of range is dropped, never trusted.
import { z } from "zod";
import { createHash } from "node:crypto";

import type { RoutineRequestOperation } from "../shared/routine-request.ts";
import { ROUTINE_CHECKS, type RoutineCheck } from "../shared/routines.ts";
import { isEffortLevel, type ModelSelection } from "../shared/wire.ts";
import { isModelVariant } from "./contracts.ts";
import { ROUTINE_PARTS, type PartPair, type RoutinePart } from "./package-parts.ts";
import { loadAttachments, loadTimeoutMinutes } from "./routine-attachments.ts";
import { routineComputer } from "./routine-computer.ts";
import { cleanRoutineBots } from "./routine-lanes.ts";
import { isRoutineHoldCause } from "./routine-holds.ts";
import { MAX_DATE_MS } from "./routine-intervals.ts";
import { loadSchedule } from "./routine-schedules.ts";
import { loadSkips } from "./routine-skips.ts";
import { loadWakeRetries } from "./routine-wake-retry.ts";
import type { MordeManagedRoutineRequest, MordeManagedRoutineRequestReceipt, Routine, RoutineGoalStatus, RoutinePackageStamp, RoutineRequestCommit, RoutineRequestReceipt, RoutineRun, RoutineTarget } from "./routines.ts";

const persistedSourceThreadId = z.string().trim().min(1).optional().catch(undefined);

const HASH = /^[a-f0-9]{64}$/;
export function loadInstalledPackage(value: unknown): RoutinePackageStamp | undefined {
  if (!value || typeof value !== "object") return undefined;
  const stamp = value as Partial<RoutinePackageStamp>;
  if (typeof stamp.installId !== "string" || !/^[a-f0-9]{32}$/.test(stamp.installId) || typeof stamp.key !== "string" || !stamp.key || stamp.key.length > 80) return undefined;
  const parts = stamp.parts as Record<string, Partial<PartPair>> | undefined;
  if (!parts || typeof parts !== "object" || !ROUTINE_PARTS.every((part) => HASH.test(String(parts[part]?.r)) && HASH.test(String(parts[part]?.w)))) return undefined;
  return {
    installId: stamp.installId,
    key: stamp.key,
    parts: Object.fromEntries(ROUTINE_PARTS.map((part) => [part, { r: parts[part]!.r!, w: parts[part]!.w! }])) as Record<RoutinePart, PartPair>,
  };
}

function loadTarget(value: unknown): RoutineTarget {
  return value === "room-goal" ? "room-goal" : "bot";
}

const ROUTINE_GOAL_STATUSES = new Set<RoutineGoalStatus>([
  "completed",
  "needs-input",
  "blocked",
  "limit-reached",
  "paused",
  "stopped",
  "failed",
]);

function loadGoalStatus(value: unknown, target: RoutineTarget): RoutineGoalStatus | undefined {
  return target === "room-goal" && typeof value === "string" && ROUTINE_GOAL_STATUSES.has(value as RoutineGoalStatus)
    ? value as RoutineGoalStatus
    : undefined;
}

function loadGroupId(value: unknown, target: RoutineTarget): string | undefined {
  if (target !== "room-goal" || typeof value !== "string") return undefined;
  return value.trim() || undefined;
}

/** Known checks, each once, in their own order; undefined when none. */
export function loadChecks(value: unknown): RoutineCheck[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const checks = ROUTINE_CHECKS.filter((check) => value.includes(check));
  return checks.length ? checks : undefined;
}

/** A routine's checks, access and delivery as it may hold them; a field out of range is left out. */
export function withCheckFields<T extends Pick<Routine, "target" | "checks" | "access" | "deliver">>(routine: T): T {
  const clean = { ...routine, checks: routine.target === "bot" ? loadChecks(routine.checks) : undefined,
    access: routine.access === "read-and-draft" ? "read-and-draft" as const : undefined,
    deliver: routine.target === "bot" && routine.deliver === "brief" ? "brief" as const : undefined };
  return withoutUndefined(clean, ["checks", "access", "deliver"]);
}

const instant = (value: unknown): number | undefined =>
  Number.isSafeInteger(value) && (value as number) >= 0 && (value as number) <= MAX_DATE_MS ? value as number : undefined;

function withoutUndefined<T extends object>(record: T, keys: ReadonlyArray<keyof T>): T {
  for (const key of keys) if (record[key] === undefined) delete record[key];
  return record;
}

/** Null when its schedule cannot load: the caller keeps it on disk, unscheduled. */
export function loadModelSelection(value: unknown): ModelSelection | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const { instanceId, model, effort, variant } = value as Record<keyof ModelSelection, unknown>;
  if (typeof instanceId !== "string" || !instanceId.trim() || typeof model !== "string" || !model.trim()) return undefined;
  if (effort !== undefined && (!isEffortLevel(effort) || variant !== undefined)) return undefined;
  if (variant !== undefined && !isModelVariant(variant)) return undefined;
  return { instanceId: instanceId.trim(), model: model.trim(), ...(effort === undefined ? {} : { effort }), ...(variant === undefined ? {} : { variant }) };
}

export function loadRoutine(routine: Routine, now: number): Routine | null {
  const schedule = loadSchedule(routine.schedule, now);
  if (!schedule) return null;
  const target = loadTarget(routine.target);
  const loaded: Routine = {
    ...routine,
    schedule,
    target,
    botIds: target === "bot" ? cleanRoutineBots(routine.botId, routine.botIds) : undefined,
    groupId: loadGroupId(routine.groupId, target),
    runOn: routine.runOn ?? "maus",
    useLentComputer: routine.useLentComputer === true ? true : undefined,
    timeoutMinutes: loadTimeoutMinutes(routine.timeoutMinutes),
    attachments: loadAttachments(routine.attachments),
    sourceThreadId: persistedSourceThreadId.parse(routine.sourceThreadId),
    resultsThreadId: persistedSourceThreadId.parse(routine.resultsThreadId),
    lastReportedThreadId: persistedSourceThreadId.parse(routine.lastReportedThreadId),
    overlap: routine.overlap === "queue" ? "queue" : undefined,
    runOnStartup: routine.runOnStartup === true ? true : undefined,
    modelSelection: routine.target === "room-goal" ? undefined : loadModelSelection(routine.modelSelection),
    skippedRuns: Number.isSafeInteger(routine.skippedRuns) && routine.skippedRuns! > 0 ? routine.skippedRuns : undefined,
    lastSkippedAt: Number.isSafeInteger(routine.lastSkippedAt) && routine.lastSkippedAt! >= 0 && routine.lastSkippedAt! <= MAX_DATE_MS ? routine.lastSkippedAt : undefined,
    installedPackage: loadInstalledPackage(routine.installedPackage),
    checkedAt: instant(routine.checkedAt),
    checkTrouble: typeof routine.checkTrouble === "string" && routine.checkTrouble ? routine.checkTrouble.slice(0, 300) : undefined,
    checkTroubleCode: typeof routine.checkTrouble === "string" && routine.checkTrouble && typeof routine.checkTroubleCode === "string" ? routine.checkTroubleCode.slice(0, 80) : undefined,
    wakeAt: instant(routine.wakeAt),
    heldFor: isRoutineHoldCause(routine.heldFor) ? routine.heldFor : undefined,
    computer: routineComputer(routine.computer, { target, runOn: routine.runOn }),
  };
  delete loaded.failureStreak;
  delete loaded.noStartStreak;
  return withCheckFields(withoutUndefined(loaded, ["botIds", "timeoutMinutes", "runOnStartup", "modelSelection", "installedPackage", "checkedAt", "checkTrouble", "checkTroubleCode", "wakeAt", "heldFor", "computer", "useLentComputer"]));
}

export function loadRun(run: RoutineRun): RoutineRun {
  const target = loadTarget(run.target);
  const loaded: RoutineRun = {
    ...run,
    target,
    goalStatus: loadGoalStatus(run.goalStatus, target),
    groupId: loadGroupId(run.groupId, target),
    runOn: run.runOn ?? "maus",
    useLentComputer: run.useLentComputer === true ? true : undefined,
    timeoutMinutes: loadTimeoutMinutes(run.timeoutMinutes),
    attachments: loadAttachments(run.attachments),
    sourceThreadId: persistedSourceThreadId.parse(run.sourceThreadId),
    resultsThreadId: persistedSourceThreadId.parse(run.resultsThreadId),
    access: run.access === "read-and-draft" ? "read-and-draft" : undefined,
    deliver: run.deliver === "brief" ? "brief" : undefined,
    computer: routineComputer(run.computer, { target, runOn: run.runOn }),
    laneId: typeof run.laneId === "string" && run.laneId.startsWith(run.routineId) && run.laneId.length <= run.routineId.length + 17 ? run.laneId : undefined,
    checkKey: typeof run.checkKey === "string" && /^[\w-]{1,128}$/.test(run.checkKey) ? run.checkKey : undefined,
    busyMs: instant(run.busyMs),
    workedMs: instant(run.workedMs),
    skipped: loadSkips(run.skipped),
    wakeRetries: loadWakeRetries(run.wakeRetries),
    wakeRetryUntil: instant(run.wakeRetryUntil),
  };
  return withoutUndefined(loaded, ["laneId", "timeoutMinutes", "access", "deliver", "computer", "checkKey", "busyMs", "workedMs", "skipped", "wakeRetries", "wakeRetryUntil", "useLentComputer"]);
}

const REQUEST_ACTIONS = new Set<RoutineRequestOperation["action"]>(["create", "update", "pause", "resume", "run_now", "delete"]);

/** The applied routine-request receipts routines.json holds, each whole: one with a field out of shape is dropped. */
export function loadRequestReceipts(value: unknown): RoutineRequestReceipt[] {
  if (!Array.isArray(value)) return [];
  return value.filter((receipt): receipt is RoutineRequestReceipt =>
    typeof receipt?.requestId === "string" &&
    typeof receipt?.messageId === "string" &&
    typeof receipt?.botId === "string" &&
    typeof receipt?.threadId === "string" &&
    REQUEST_ACTIONS.has(receipt?.action) &&
    receipt?.fingerprintVersion === 1 &&
    typeof receipt?.fingerprint === "string" && /^[a-f0-9]{64}$/.test(receipt.fingerprint) &&
    typeof receipt?.resultId === "string" &&
    Number.isFinite(receipt?.appliedAt));
}

/** The receipt of a request already applied; null when there is none. One that names another card throws. */
export function matchingRequestReceipt(receipts: readonly RoutineRequestReceipt[], request: RoutineRequestCommit): RoutineRequestReceipt | null {
  const receipt = receipts.find((candidate) => candidate.requestId === request.requestId);
  if (!receipt) return null;
  if (
    receipt.action !== request.action ||
    receipt.messageId !== request.messageId ||
    receipt.botId !== request.botId ||
    receipt.threadId !== request.threadId ||
    receipt.fingerprintVersion !== request.fingerprintVersion ||
    receipt.fingerprint !== request.fingerprint
  ) {
    throw new Error("Routine request receipt does not match this confirmation card");
  }
  return receipt;
}

/** Keeps the receipt of a request just applied, newest first; applied before with another result, it throws. */
export function rememberRequest(receipts: RoutineRequestReceipt[], request: RoutineRequestCommit, resultId: string, appliedAt: number): void {
  const existing = matchingRequestReceipt(receipts, request);
  if (existing) {
    if (existing.resultId !== resultId) throw new Error("Routine request receipt has another result");
    return;
  }
  receipts.unshift({ ...request, resultId, appliedAt });
}

const MANAGED_ROUTINE_ACTIONS = new Set<MordeManagedRoutineRequest["action"]>(["create", "run_now"]);
const MANAGED_REQUEST_ID = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;
const MANAGED_ROUTINE_RECEIPT_LIMIT = 50_000;

const managedRoutineReceiptSchema = z.object({
  requestId: z.string().regex(MANAGED_REQUEST_ID),
  botId: z.string().min(1).max(128),
  action: z.enum(["create", "run_now"]),
  fingerprintVersion: z.literal(1),
  fingerprint: z.string().regex(HASH),
  resultId: z.string().min(1).max(128),
  appliedAt: z.number().int().min(0).max(MAX_DATE_MS),
}).strict();

/** The managed API's durable receipts are deliberately distinct from chat-card receipts. A malformed list is an error,
 * never a partially loaded empty list that could let a replay perform the mutation again. */
export function loadMordeManagedRoutineRequestReceipts(value: unknown): MordeManagedRoutineRequestReceipt[] {
  if (value === undefined) return [];
  const parsed = z.array(managedRoutineReceiptSchema).max(MANAGED_ROUTINE_RECEIPT_LIMIT).safeParse(value);
  if (!parsed.success) throw new Error("Invalid Morde managed routine request receipts");
  const requestIds = new Set<string>();
  for (const receipt of parsed.data) {
    if (!MANAGED_ROUTINE_ACTIONS.has(receipt.action) || requestIds.has(receipt.requestId)) {
      throw new Error("Invalid Morde managed routine request receipts");
    }
    requestIds.add(receipt.requestId);
  }
  return parsed.data;
}

function stableJson(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(stableJson).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${stableJson((value as Record<string, unknown>)[key])}`).join(",")}}`;
  }
  const json = JSON.stringify(value);
  if (json === undefined) throw new Error("Managed routine request is not JSON serializable");
  return json;
}

export function mordeManagedRoutineFingerprint(request: Pick<MordeManagedRoutineRequest, "action" | "botId">, payload: unknown): string {
  return createHash("sha256").update(stableJson({ version: 1, action: request.action, botId: request.botId, payload })).digest("hex");
}

/** A reused key must name the same managed bot, action and normalized request payload. */
export function matchingMordeManagedRoutineRequest(
  receipts: readonly MordeManagedRoutineRequestReceipt[],
  request: MordeManagedRoutineRequest,
): MordeManagedRoutineRequestReceipt | null {
  const receipt = receipts.find((candidate) => candidate.requestId === request.requestId);
  if (!receipt) return null;
  if (receipt.botId !== request.botId || receipt.action !== request.action ||
      receipt.fingerprintVersion !== request.fingerprintVersion || receipt.fingerprint !== request.fingerprint) {
    throw Object.assign(new Error("requestId was already used for a different managed routine request"), { status: 409 });
  }
  return receipt;
}

export function rememberMordeManagedRoutineRequest(
  receipts: MordeManagedRoutineRequestReceipt[],
  request: MordeManagedRoutineRequest,
  resultId: string,
  appliedAt: number,
): void {
  const existing = matchingMordeManagedRoutineRequest(receipts, request);
  if (existing) {
    if (existing.resultId !== resultId) throw Object.assign(new Error("Managed routine request receipt has another result"), { status: 409 });
    return;
  }
  if (receipts.length >= MANAGED_ROUTINE_RECEIPT_LIMIT) {
    throw Object.assign(new Error("Managed routine request history is full; try again after repairing its receipt file"), { status: 429 });
  }
  receipts.unshift({ ...request, resultId, appliedAt });
}
