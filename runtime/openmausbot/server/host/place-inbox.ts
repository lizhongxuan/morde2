// The inbox of a place that is no team's: this computer, or a Cloud of one person. There is one person here, so nothing is
// copied and nothing routed. An ask is the open card itself, read where it was asked, so one tap answers the one card
// however many surfaces show it, and whatever was waiting before this inbox existed is listed. What a bot sent the person
// is a line of its conversation, and a reply there is an ordinary line of theirs. Work one bot handed another files no line
// when it finishes: that is the asking bot's news, and its own answer to the person is what lands here.
// Security: a guest's conversation stays out of the owner's lines, and the owner's stays out of a guest's. An ask is listed
// only for someone who may answer it, so a guest's questions reach the owner labelled with who asked, never as their own.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import { z } from "zod";

import { liveStepLabel } from "../../shared/live-approval.ts";
import type { InboxItem, InboxRow, InboxView } from "../../shared/inbox.ts";
import { countsForYou } from "../../shared/inbox-reason.ts";
import type { Notification } from "../../shared/notification.ts";
import { overtakenQuestions, personWait, type PersonWait } from "../../shared/person-wait.ts";
import type { OptionCardData } from "../../shared/wire.ts";
import { ASK_NOTIFICATIONS } from "../ask-routing.ts";
import { writeFileAtomic } from "../atomic.ts";
import type { RequestAuth } from "../request-auth.ts";
import { PASS, type RouteHandler } from "../routes/table.ts";
import { conversationLanguage, serverLine } from "../server-lines.ts";
import type { Message, Store, StoreChange } from "../store.ts";
import { clip, oneLine } from "./text-clip.ts";

export const PLACE_INBOX_FILE = "place-inbox.json";
const MAX_LINES = 2_000;
const MAX_SEEN_ASKS = 2_000;
const KEEP_MS = 30 * 24 * 60 * 60_000;
const VIEW_ROWS = 200;
const ROW_TEXT_MAX = 4_000;
const NOTICE_TEXT_MAX = 2_000;
const HOUR_MS = 60 * 60_000;
/** Messages from one conversation in an hour: enough for real news, too few for a loop to bury the person. */
export const PLACE_MESSAGES_HOURLY = 10;

const id = z.string().min(1).max(512);
const lineSchema = z.object({
  id, botId: id, threadId: id, groupId: id.optional(), kind: z.enum(["message", "result", "notice"]),
  from: z.string().max(200), workingFor: z.object({ botId: id, name: z.string().max(200) }).optional(),
  /** The guest whose conversation this is: it is theirs, not the owner's. */
  guest: id.optional(),
  text: z.string().max(NOTICE_TEXT_MAX), at: z.number(), seen: z.boolean().optional(), done: z.boolean().optional(),
  /** The conversation this result is news for: its next unread result replaces this line, so one job keeps one row. */
  job: id.optional(),
  /** A message posted in a room: only a reply to it (or Done) answers it, not the person's other talk there. */
  untilReply: z.boolean().optional(),
});
const fileSchema = z.object({ version: z.literal(1), lines: z.array(lineSchema).max(MAX_LINES), seenAsks: z.array(id).max(MAX_SEEN_ASKS) });
type Line = z.infer<typeof lineSchema>;

const pendingRequestKinds = ["permission", "question"] as const;
const pendingCursorSchema = z.object({
  version: z.literal(1), scope: z.string().length(43), filter: z.string().length(43), limit: z.number().int().min(1).max(100), as_of: z.number().int().nonnegative(),
  after: z.object({ at: z.number().int().nonnegative(), botId: id, threadId: id, requestId: id, messageId: id }).strict(),
}).strict();
const PENDING_CURSOR_MAX = 4_096;
const PENDING_REQUESTS_MAX = 100;

export interface PendingRequestItem {
  botId: string;
  threadId: string;
  requestId: string;
  messageId: string;
  kind: (typeof pendingRequestKinds)[number];
  title: string;
  summary: string;
  tool?: string;
  options: string[];
  createdAt: number;
}

export interface PendingRequestsPage {
  items: PendingRequestItem[];
  pending_count: number;
  next_cursor: string | null;
  has_more: boolean;
  as_of: number;
}

export interface PendingRequestsOptions {
  limit?: number;
  cursor?: string;
  /** Omitted means every bot the viewer may answer for; an empty array means no bot is in scope. */
  botIds?: readonly string[];
}

class InvalidPendingRequestsInput extends Error {}

const digest = (value: string): string => createHash("sha256").update(value).digest("base64url");
const safeText = (value: unknown, max: number): string => oneLine(typeof value === "string" ? value.replace(/\p{Cc}/gu, " ") : "", max);

function normalizePendingBotIds(botIds: readonly string[] | undefined): string[] | undefined {
  if (botIds === undefined) return undefined;
  if (botIds.length > PENDING_REQUESTS_MAX || botIds.some((one) => typeof one !== "string" || !one.length || one.length > 512)) {
    throw new InvalidPendingRequestsInput("Invalid bot allowlist.");
  }
  return [...new Set(botIds)].sort();
}

function pendingCursorSignature(payload: string, secret: Buffer): Buffer {
  return createHmac("sha256", secret).update(payload).digest();
}

function encodePendingCursor(payload: z.infer<typeof pendingCursorSchema>, secret: Buffer): string {
  const encoded = Buffer.from(JSON.stringify(payload)).toString("base64url");
  return `${encoded}.${pendingCursorSignature(encoded, secret).toString("base64url")}`;
}

function decodePendingCursor(cursor: string, secret: Buffer): z.infer<typeof pendingCursorSchema> {
  if (!cursor || cursor.length > PENDING_CURSOR_MAX) throw new InvalidPendingRequestsInput("Invalid cursor.");
  const [encoded, signature, extra] = cursor.split(".");
  if (!encoded || !signature || extra !== undefined) throw new InvalidPendingRequestsInput("Invalid cursor.");
  let decodedSignature: Buffer;
  try { decodedSignature = Buffer.from(signature, "base64url"); } catch { throw new InvalidPendingRequestsInput("Invalid cursor."); }
  if (decodedSignature.toString("base64url") !== signature || decodedSignature.length !== 32) throw new InvalidPendingRequestsInput("Invalid cursor.");
  const expected = pendingCursorSignature(encoded, secret);
  if (!timingSafeEqual(decodedSignature, expected)) throw new InvalidPendingRequestsInput("Invalid cursor.");
  let parsed: unknown;
  try {
    const bytes = Buffer.from(encoded, "base64url");
    if (bytes.toString("base64url") !== encoded) throw new Error("Non-canonical cursor.");
    parsed = JSON.parse(bytes.toString("utf8"));
  } catch { throw new InvalidPendingRequestsInput("Invalid cursor."); }
  const result = pendingCursorSchema.safeParse(parsed);
  if (!result.success) throw new InvalidPendingRequestsInput("Invalid cursor.");
  return result.data;
}

type PendingRequestPosition = z.infer<typeof pendingCursorSchema>["after"];
const compareText = (a: string, b: string): number => a < b ? -1 : a > b ? 1 : 0;
function comparePendingRequests(a: PendingRequestPosition, b: PendingRequestPosition): number {
  return b.at - a.at || compareText(a.botId, b.botId) || compareText(a.threadId, b.threadId) ||
    compareText(a.requestId, b.requestId) || compareText(a.messageId, b.messageId);
}

const pendingRequestPosition = (item: PendingRequestItem): PendingRequestPosition => ({
  at: item.createdAt, botId: item.botId, threadId: item.threadId, requestId: item.requestId, messageId: item.messageId,
});

/** An open card as the messages table holds it; `copyOf` names the original card when this one is an automation's copy of
 * it in the run's Results chat. */
export interface OpenCardRow { threadId: string; id: string; at: number; card: string | null; fromBotId: string | null; copyOf?: string | null }

/** An inbox row plus, for a Results-chat copy of a question, the id of the original card (never sent to clients). */
type AskRow = InboxRow & { copyOf?: string | null; sourceBotId?: string | null };

/** Who is asking for the inbox: its owner (on a server with members, a member), a guest on someone's Cloud, or nobody it
 * belongs to (a bot's shell on a Cloud, a local service). */
export type InboxViewer = { kind: "owner" } | { kind: "guest"; key: string } | { kind: "nobody" };

/** Who is asking on this server. Security: on someone's Cloud loopback is a bot's shell, never its owner, and a session that
 * isn't the owner's is a guest; a local service is nobody's either. */
export function placeInboxViewer(auth: RequestAuth, cloud: { personal: boolean; owner(auth: RequestAuth): boolean; personOf(session: Extract<RequestAuth, { kind: "session" }>["session"]): string }): InboxViewer {
  if (cloud.personal && !cloud.owner(auth)) return auth.kind === "session" ? { kind: "guest", key: cloud.personOf(auth.session) } : { kind: "nobody" };
  return auth.kind === "loopback" && auth.trust === "service" ? { kind: "nobody" } : { kind: "owner" };
}

export interface PlaceInboxDeps {
  dataDir: string;
  store: Pick<Store, "bot" | "botByThread" | "taskByThread" | "groupByThread" | "appendMessage" | "patchTask" | "patchGroup" | "messagesFor" | "newestMessageId" | "activePath" | "onChange">;
  openCards(): OpenCardRow[];
  /** A running turn waits on this card's answer. */
  live(threadId: string, requestId: string): boolean;
  viewer(auth: RequestAuth): InboxViewer;
  sees(auth: RequestAuth, threadId: string): boolean;
  /** Whose answer counts on this card; decided where cards are answered, so a row never offers what the answer would refuse. */
  mayAnswer(auth: RequestAuth, threadId: string, requestId: string): boolean;
  /** The guest this conversation is for; null for the owner's own, and for work no guest asked for. */
  guestOf(threadId: string): string | null;
  /** The name the guest wrote under in this conversation. */
  guestName(threadId: string): string | undefined;
  /** The bot that handed this conversation's work on. */
  handedBy(threadId: string): string | null;
  /** Sends a notification as it is. */
  send(notification: Notification): void;
  /** Conversations resting on the person for a card a running turn does not hold open: a password, a sign-in, an app to
   * connect, or an ask left open after its turn ended. */
  waiting?(): Array<PersonWait & { threadId: string }>;
  now?: () => number;
}


export function createPlaceInbox(deps: PlaceInboxDeps) {
  const { store } = deps;
  const now = deps.now ?? Date.now;
  const cursorSecret = randomBytes(32);
  const file = join(deps.dataDir, PLACE_INBOX_FILE);
  let lines: Line[] = [];
  let seenAsks = new Set<string>();
  try {
    const parsed = fileSchema.safeParse(JSON.parse(readFileSync(file, "utf8")));
    // A hand-off result filed before hand-offs stopped filing lines (its job is the asking conversation, not its own) goes.
    if (parsed.success) { lines = parsed.data.lines.filter((line) => !(line.kind === "result" && line.workingFor && line.job && line.job !== line.threadId)); seenAsks = new Set(parsed.data.seenAsks); }
    else console.warn(`place inbox: ${file} is not an inbox file; starting fresh`);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") console.warn(`place inbox: ${file} is unreadable; starting fresh`);
  }
  const save = () => {
    lines = lines.filter((line) => now() - line.at < KEEP_MS).slice(-MAX_LINES);
    try {
      writeFileAtomic(file, `${JSON.stringify({ version: 1, lines, seenAsks: [...seenAsks].slice(-MAX_SEEN_ASKS) })}\n`, { mode: 0o600 });
    } catch (error) {
      console.warn(`place inbox: could not save ${file}: ${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const workingFor = (threadId: string): { botId: string; name: string } | undefined => {
    const botId = deps.handedBy(threadId);
    const bot = botId ? store.bot(botId) : undefined;
    return bot ? { botId: bot.id, name: bot.name } : undefined;
  };

  const titleOf = (botId: string, threadId: string): string => store.groupByThread(threadId)?.name ?? store.taskByThread(botId, threadId)?.title ?? store.bot(botId)?.name ?? "";

  /** The person wrote in the conversation after a bot's message reached them: that is their answer. In a room they keep
   * talking to the others, so there only a reply to that very line answers it (or Done in the Inbox). */
  function answeredThere(line: Line): boolean {
    if (line.kind !== "message") return false;
    const said = store.messagesFor(line.threadId);
    for (let index = said.length - 1; index >= 0 && said[index]!.at >= line.at; index--) {
      const one = said[index]!;
      if (one.role === "user" && !one.peerAsk && !one.relayed && one.via !== "api" && (!line.untilReply || one.replyToId === line.id)) return true;
    }
    return false;
  }

  /** Finished work the person has read needs nothing more from them: it leaves the inbox. */
  const readWork = (line: Line): boolean => line.kind === "result" && line.seen === true;
  const lineTab = (line: Line): InboxRow["tab"] => (line.done || answeredThere(line) || readWork(line) ? "done" : "info");
  const lineFor = (auth: RequestAuth, line: Line): boolean => {
    const viewer = deps.viewer(auth);
    if (viewer.kind === "nobody" || !deps.sees(auth, line.threadId)) return false;
    return viewer.kind === "guest" ? line.guest === viewer.key : line.guest === undefined;
  };

  function askRows(auth: RequestAuth): AskRow[] {
    if (deps.viewer(auth).kind === "nobody") return [];
    const rows = new Map<string, AskRow>();
    const passed = new Map<string, Set<string>>();
    const overtaken = (threadId: string, messageId: string): boolean => {
      let questions = passed.get(threadId);
      if (!questions) passed.set(threadId, questions = overtakenQuestions(store.activePath(threadId), Boolean(store.groupByThread(threadId))));
      return questions.has(messageId);
    };
    for (const row of deps.openCards()) {
      let card: OptionCardData | null = null;
      try { card = row.card ? JSON.parse(row.card) as OptionCardData : null; } catch { continue; }
      if (!card || !personWait({ id: row.id, at: row.at, kind: "options", card }) || !deps.sees(auth, row.threadId) || !deps.mayAnswer(auth, row.threadId, card.requestId!)) continue;
      if (overtaken(row.threadId, row.id) && !deps.live(row.threadId, card.requestId!)) continue;
      const owner = store.botByThread(row.threadId);
      if (owner && store.taskByThread(owner.id, row.threadId)?.closedBy) continue;
      const bot = (row.fromBotId ? store.bot(row.fromBotId) : undefined) ?? owner;
      if (!bot) continue;
      const group = store.groupByThread(row.threadId);
      const guest = deps.guestOf(row.threadId);
      const handed = workingFor(row.threadId);
      rows.set(`${row.threadId}\u0000${card.requestId}`, {
        id: row.id, kind: "ask", tab: "needs-you", from: { name: bot.name, botId: bot.id }, ...(row.copyOf ? { copyOf: row.copyOf } : {}), sourceBotId: row.fromBotId,
        ...(handed ? { workingFor: handed } : {}), ...(guest ? { askedBy: { name: deps.guestName(row.threadId) ?? "" } } : {}),
        origin: { botId: bot.id, threadId: row.threadId, title: titleOf(bot.id, row.threadId), ...(group ? { groupId: group.id } : {}), messageId: row.id },
        text: clip(card.subtitle || card.title || "", ROW_TEXT_MAX), at: row.at, unread: !seenAsks.has(row.id), card,
      });
    }
    const listed = new Set([...rows.values()].map((row) => row.id));
    const viewer = deps.viewer(auth);
    for (const wait of deps.waiting?.() ?? []) {
      if (listed.has(wait.messageId) || !deps.sees(auth, wait.threadId)) continue;
      const guest = deps.guestOf(wait.threadId);
      if (viewer.kind === "guest" ? guest !== viewer.key : guest !== null) continue;
      const said = store.messagesFor(wait.threadId).find((one) => one.id === wait.messageId);
      const bot = (wait.botId ? store.bot(wait.botId) : undefined) ?? store.botByThread(wait.threadId);
      if (!said || !bot) continue;
      const card = said.kind === "options" ? said.card : undefined;
      if (card && !(card.requestId && deps.mayAnswer(auth, wait.threadId, card.requestId))) continue;
      const group = store.groupByThread(wait.threadId);
      const handed = workingFor(wait.threadId);
      rows.set(wait.messageId, {
        id: wait.messageId, kind: "ask", tab: "needs-you", from: { name: bot.name, botId: bot.id }, ...(handed ? { workingFor: handed } : {}),
        origin: { botId: bot.id, threadId: wait.threadId, title: titleOf(bot.id, wait.threadId), ...(group ? { groupId: group.id } : {}), messageId: wait.messageId },
        text: clip(wait.label, ROW_TEXT_MAX), at: wait.at, unread: !seenAsks.has(wait.messageId),
        ...(card ? { card } : {}), ...(said.secret ? { secret: said.secret } : {}), ...(said.signIn ? { signIn: said.signIn } : {}), ...(said.connector ? { connector: said.connector } : {}),
      });
    }
    return [...rows.values()];
  }

  /** The message a line points at: its own message, or the newest one in the conversation it came from, so a client
   * can put the person at it. */
  const focusOf = (line: Line): string | undefined => line.kind === "message" ? line.id : store.newestMessageId(line.threadId);

  function pendingRequests(auth: RequestAuth, options: PendingRequestsOptions = {}): PendingRequestsPage {
    const limit = options.limit ?? 50;
    if (!Number.isInteger(limit) || limit < 1 || limit > PENDING_REQUESTS_MAX) throw new InvalidPendingRequestsInput("Invalid limit.");
    const botIds = normalizePendingBotIds(options.botIds);
    const viewer = deps.viewer(auth);
    const scope = digest(viewer.kind === "owner" ? "owner" : viewer.kind === "guest" ? `guest\u0000${viewer.key}` : "nobody");
    const filter = digest(botIds === undefined ? "all-bots" : JSON.stringify(botIds));
    let asOf = now();
    let after: PendingRequestPosition | undefined;
    if (options.cursor !== undefined) {
      const cursor = decodePendingCursor(options.cursor, cursorSecret);
      if (cursor.scope !== scope || cursor.filter !== filter || cursor.limit !== limit) throw new InvalidPendingRequestsInput("Invalid cursor.");
      asOf = cursor.as_of;
      after = cursor.after;
    }

    if (viewer.kind !== "owner") return { items: [], pending_count: 0, next_cursor: null, has_more: false, as_of: asOf };
    const allowed = botIds === undefined ? null : new Set(botIds);
    const asks = askRows(auth).filter((row) => {
      const card = row.card;
      const botId = row.from.botId;
      if (!card || typeof card.requestId !== "string" || !id.safeParse(card.requestId).success || !row.origin || !botId ||
        !id.safeParse(row.id).success || !id.safeParse(row.origin.threadId).success || !id.safeParse(botId).success || !Number.isSafeInteger(row.at) || row.at < 0) return false;
      const wait = personWait({ id: row.id, at: row.at, kind: "options", card });
      if (wait?.kind !== "approval" && wait?.kind !== "question") return false;
      if (allowed && !allowed.has(botId)) return false;
      if (row.sourceBotId != null && !store.bot(row.sourceBotId)) return false;
      return store.bot(botId) !== undefined;
    });
    const originalIds = new Set(asks.map((row) => row.id));
    const items: PendingRequestItem[] = asks
      .filter((row) => !(row.copyOf && originalIds.has(row.copyOf)))
      .map((row) => {
        const card = row.card!;
        const wait = personWait({ id: row.id, at: row.at, kind: "options", card })!;
        const kind: PendingRequestItem["kind"] = wait.kind === "approval" ? "permission" : "question";
        const tool = kind === "permission" ? safeText(liveStepLabel({ name: typeof card.tool === "string" ? card.tool : "tool" }), 80) : undefined;
        const options = kind === "permission"
          ? ["Allow", "Deny"]
          : (Array.isArray(card.options) ? card.options : []).filter((one): one is string => typeof one === "string").slice(0, 8).map((one) => safeText(one, 80));
        return {
          botId: row.from.botId!, threadId: row.origin!.threadId, requestId: card.requestId!, messageId: row.id, kind,
          title: safeText(row.origin!.title || row.from.name, 160) || "Bot request",
          summary: kind === "permission" ? `Requests permission to ${tool || "take an action"}.` : safeText(card.subtitle || card.title || "", 240),
          ...(tool ? { tool } : {}), options, createdAt: row.at,
        };
      })
      .sort((a, b) => comparePendingRequests(pendingRequestPosition(a), pendingRequestPosition(b)));
    const remaining = after ? items.filter((item) => comparePendingRequests(pendingRequestPosition(item), after!) > 0) : items;
    const page = remaining.slice(0, limit);
    const hasMore = remaining.length > page.length;
    const last = page.at(-1);
    const nextCursor = hasMore && last ? encodePendingCursor({
      version: 1, scope, filter, limit, as_of: asOf, after: pendingRequestPosition(last),
    }, cursorSecret) : null;
    return { items: page, pending_count: items.length, next_cursor: nextCursor, has_more: hasMore, as_of: asOf };
  }

  const lineRow = (line: Line): InboxRow => {
    const focus = focusOf(line);
    return {
      id: line.id, kind: line.kind, tab: lineTab(line), from: { name: line.from, botId: line.botId }, ...(line.workingFor ? { workingFor: line.workingFor } : {}),
      origin: { botId: line.botId, threadId: line.threadId, title: titleOf(line.botId, line.threadId), ...(line.groupId ? { groupId: line.groupId } : {}), ...(focus ? { messageId: focus } : {}) },
      text: clip(line.text, ROW_TEXT_MAX), at: line.at, unread: !line.seen, ...(line.kind === "message" ? { replies: true as const } : {}),
    };
  };

  function view(auth: RequestAuth): InboxView {
    const visible: AskRow[] = [...askRows(auth), ...lines.filter((line) => lineFor(auth, line)).map(lineRow)].sort((a, b) => b.at - a.at);
    // What is still active comes first, so settled lines never push it out of the view; settled ones fill the rest.
    const kept = [...visible.filter((row) => row.tab !== "done"), ...visible.filter((row) => row.tab === "done")].slice(0, VIEW_ROWS);
    // An automation's question shows once: its Results-chat copy drops out when the original made it into the view.
    const shown = new Set(kept.map((row) => row.id));
    const rows = kept.filter((row) => !(row.copyOf && shown.has(row.copyOf))).map(({ copyOf: _copyOf, sourceBotId: _sourceBotId, ...row }) => row);
    return { botId: null, threadId: null, rows, anchor: null };
  }

  function addLine(line: Line): Line {
    // A job's next unread result replaces its last one, so one job keeps one row; a line already read stays for Finished.
    if (line.job) lines = lines.filter((one) => one.job !== line.job || one.seen || one.done);
    lines.push(line);
    save();
    return line;
  }

  const sent = new Map<string, number[]>();
  const recent = (threadId: string) => (sent.get(threadId) ?? []).filter((at) => now() - at < HOUR_MS);

  /** message_person with no team: one line in the conversation that sent it, one row, and one notification. */
  function message(botId: string, threadId: string, text: string): { status: number; text: string } {
    const bot = store.bot(botId);
    if (!bot) return { status: 403, text: "This conversation isn't one you speak in." };
    const group = store.groupByThread(threadId);
    if (bot.threadId !== threadId && !store.taskByThread(botId, threadId) && !group?.memberIds.includes(botId)) return { status: 403, text: "This conversation isn't one you speak in." };
    if (recent(threadId).length >= PLACE_MESSAGES_HOURLY) return { status: 429, text: `You have sent ${PLACE_MESSAGES_HOURLY} messages from this conversation in the last hour, the most allowed. Don't retry: put it in your reply.` };
    sent.set(threadId, [...recent(threadId), now()]);
    const handed = workingFor(threadId);
    const guest = deps.guestOf(threadId);
    const wire: InboxItem = { kind: "message", from: { name: bot.name, botId: bot.id }, replies: true };
    const posted = store.appendMessage(threadId, { role: "bot", kind: "text", text, inbox: wire, ...(group ? { from: { botId: bot.id, name: bot.name, color: bot.color } } : {}) });
    addLine({ id: posted.id, botId: bot.id, threadId, ...(group ? { groupId: group.id } : {}), kind: "message", from: bot.name.slice(0, 200), ...(handed ? { workingFor: handed } : {}),
      ...(guest ? { guest } : {}), ...(group ? { untilReply: true } : {}), text: clip(text, NOTICE_TEXT_MAX), at: now() });
    if (group) store.patchGroup(group.id, { unread: true });
    else store.patchTask(bot.id, threadId, { unread: true });
    if (!guest && bot.notifications !== false) {
      deps.send({ kind: "mention", botId: bot.id, botName: bot.name, threadId, title: handed ? serverLine(conversationLanguage(threadId), "server.notify.workingFor", { who: bot.name, other: handed.name }) : serverLine(conversationLanguage(threadId), "server.notify.message", { who: bot.name }), body: oneLine(text, 200),
        ...(group ? { groupId: group.id } : {}), ...(bot.avatarUrl ? { avatarUrl: bot.avatarUrl } : {}) });
    }
    return { status: 200, text: group
      ? "It is posted in this room and in their Inbox, and they were notified; it stays open there until they reply to it or mark it done. Their answer comes back here, and you carry on from it."
      : "It is in their Inbox and they were notified. Their answer comes back here, and you carry on from it." };
  }

  /** A routine's report, the answer that sums up work handed out, or a failure of work nobody is watching gets a line; the
   * notification about it goes out as it is. */
  function route(notification: Notification, how: { routine?: boolean; summary?: boolean } = {}): Notification {
    const { kind, botId, threadId } = notification;
    const result = (kind === "done" && (how.routine === true || how.summary === true)) || (kind === "delegation-settled" && how.summary === true);
    const notice = ASK_NOTIFICATIONS.has(kind) && kind !== "approval" && kind !== "question" && (how.routine === true || deps.handedBy(threadId) !== null);
    const bot = result || notice ? store.bot(botId) : undefined;
    if (bot) {
      const handed = workingFor(threadId);
      const guest = deps.guestOf(threadId);
      addLine({ id: crypto.randomUUID(), botId: bot.id, threadId, ...(notification.groupId ? { groupId: notification.groupId } : {}), kind: result ? "result" : "notice", from: bot.name.slice(0, 200),
        ...(handed ? { workingFor: handed } : {}), ...(guest ? { guest } : {}), text: clip(notification.body || notification.title, NOTICE_TEXT_MAX), at: now(), ...(how.summary ? { job: threadId } : {}) });
    }
    return notification;
  }

  const unsubscribe = store.onChange((change: StoreChange) => {
    if (change.type !== "thread.deleted") return;
    const before = lines.length;
    lines = lines.filter((line) => line.threadId !== change.threadId);
    if (lines.length !== before) save();
  });

  return {
    view,
    pendingRequests,
    message,
    route,
    /** What waits on this viewer in For you: open asks and unread news, never Activity (finished or shared). */
    count(auth: RequestAuth): number {
      return view(auth).rows.filter(countsForYou).length;
    },
    /** The viewer read a line or an open ask, or marked it unread again. */
    markRead(auth: RequestAuth, lineId: string, read = true): boolean {
      const line = lines.find((one) => one.id === lineId && lineFor(auth, one));
      if (line) {
        if (Boolean(line.seen) !== read) { line.seen = read; save(); }
        return true;
      }
      if (!askRows(auth).some((row) => row.id === lineId)) return false;
      if (seenAsks.has(lineId) !== read) { if (read) seenAsks.add(lineId); else seenAsks.delete(lineId); save(); }
      return true;
    },
    /** Every line and open ask this viewer lists is read; an ask is only marked read, never answered. */
    markAllRead(auth: RequestAuth): number {
      let changed = 0;
      for (const line of lines) if (!line.seen && lineFor(auth, line)) { line.seen = true; changed++; }
      for (const row of askRows(auth)) if (!seenAsks.has(row.id)) { seenAsks.add(row.id); changed++; }
      if (changed) save();
      return changed;
    },
    markDone(auth: RequestAuth, lineId: string): "done" | "unknown" | "an ask" {
      const line = lines.find((one) => one.id === lineId && lineFor(auth, one));
      if (line) {
        if (!line.done) { line.done = true; line.seen = true; save(); }
        return "done";
      }
      return askRows(auth).some((row) => row.id === lineId) ? "an ask" : "unknown";
    },
    /** The person opened this conversation: what waited there for them is read. */
    seen(auth: RequestAuth, threadId: string): void {
      let changed = false;
      for (const line of lines) if (line.threadId === threadId && !line.seen && lineFor(auth, line)) { line.seen = true; changed = true; }
      if (changed) save();
    },
    stop: unsubscribe,
  };
}

export type PlaceInbox = ReturnType<typeof createPlaceInbox>;

/** Read-only owner reminder projection: GET /api/inbox?projection=pending-requests&bot_id=<id>&limit=50&cursor=<token>.
 * Omit bot_id for every visible bot, repeat it for an allowlist, or pass one empty bot_id for an empty allowlist. Limit is
 * 1–100 (default 50). Pages return `{items, pending_count, next_cursor, has_more, as_of}`; item timestamps and `as_of` are
 * Unix epoch milliseconds, and options is always a string array. Permission options are fixed to Allow/Deny; question
 * choices are clipped. The cursor is HMAC-bound to this service instance, owner, sorted bot allowlist and limit, and keeps
 * the first page's `as_of` for every subsequent page. Items contain no raw card, secret, command arguments or notices. */
export function createPlacePendingRequestsRoute(place: PlaceInbox | null): RouteHandler {
  return async ({ res, path, method, url, auth, json }) => {
    if (path !== "/api/inbox" || !url.searchParams.has("projection")) return PASS;
    const badRequest = (error: string) => json(res, 400, { error });
    const projection = url.searchParams.getAll("projection");
    if (projection.length !== 1 || projection[0] !== "pending-requests") return badRequest("Invalid projection.");
    if (method !== "GET") return json(res, 405, { error: "method not allowed" });
    for (const key of url.searchParams.keys()) {
      if (!new Set(["projection", "bot_id", "limit", "cursor"]).has(key)) return badRequest("Invalid query parameter.");
    }
    const limitValues = url.searchParams.getAll("limit");
    if (limitValues.length > 1 || (limitValues.length === 1 && !/^(?:[1-9]\d{0,2})$/.test(limitValues[0]!))) return badRequest("Invalid limit.");
    const limit = limitValues.length ? Number(limitValues[0]) : 50;
    if (limit > PENDING_REQUESTS_MAX) return badRequest("Invalid limit.");
    const cursors = url.searchParams.getAll("cursor");
    if (cursors.length > 1 || (cursors[0]?.length ?? 0) > PENDING_CURSOR_MAX) return badRequest("Invalid cursor.");
    const rawBotIds = url.searchParams.getAll("bot_id");
    if (rawBotIds.some((id) => !id) && !(rawBotIds.length === 1 && rawBotIds[0] === "")) return badRequest("Invalid bot allowlist.");
    const botIds = rawBotIds.length === 1 && rawBotIds[0] === "" ? [] : rawBotIds.length ? rawBotIds : undefined;
    if (!place) return json(res, 404, { error: "There is no personal inbox here." });
    res.setHeader("Cache-Control", "no-store");
    try {
      const result = place.pendingRequests(auth, { limit, ...(cursors[0] !== undefined ? { cursor: cursors[0] } : {}), ...(botIds !== undefined ? { botIds } : {}) });
      return json(res, 200, result);
    } catch (error) {
      if (error instanceof InvalidPendingRequestsInput) return badRequest(error.message);
      throw error;
    }
  };
}

/** The name a guest wrote under last in a conversation. */
export const guestNameIn = (lines: readonly Pick<Message, "role" | "peerAsk" | "sender">[]): string | undefined =>
  lines.findLast((line) => line.role === "user" && !line.peerAsk && line.sender?.name)?.sender?.name;
