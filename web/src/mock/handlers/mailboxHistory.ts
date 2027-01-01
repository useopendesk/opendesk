// A mailbox's older email in the demo (contracts/api.md "Older email"): the same states the
// server goes through, a batch every second and a half while it works.

import type { Mailbox, MailboxHistory, MailboxHistoryState } from "@/lib/api/types";
import { db, userRef, type WsData } from "../db";
import { publish } from "../gateway";
import { del, forbidden, get, HttpError, invalid, notFound, patch, post, put, type Ctx } from "../router";
import { isAdmin } from "../teams";
import { nowIso } from "../util";

const TICK = 1_500;
const DAY = 24 * 60 * 60 * 1000;

type Run = { history: MailboxHistory | null; timer?: ReturnType<typeof setInterval> };
const runs = new Map<string, Run>();

const readsDirectly = (m: Mailbox) => m.config.oauth_grant === "api";
const foldersOf = (m: Mailbox) => (m.inbound_kind === "forwarding" ? [] : readsDirectly(m) || !m.imap_folders?.length ? ["INBOX"] : m.imap_folders);

/** The demo's partners mailbox went back half a year when it was connected. */
function seeded(ws: WsData, m: Mailbox): MailboxHistory | null {
  if (m.email !== "partners@margin.app") return null;
  const started = new Date(new Date(m.created_at).getTime() + 2 * 60 * 60 * 1000);
  const since = new Date(started.getTime() - 182 * DAY).toISOString();
  return {
    status: "done",
    phase: "importing",
    since,
    folders: foldersOf(m),
    sent_folder: "Sent",
    skipped_folders: [],
    requested_by: userRef(ws.members[0]?.user_id ?? db.meId),
    started_at: started.toISOString(),
    finished_at: new Date(started.getTime() + 14 * 60 * 1000).toISOString(),
    reached: since,
    conversations: 412,
    imported: 1_630,
    read: 1_874,
    total: 1_874,
    present: 36,
    skipped: 207,
    too_large: 1,
    unreadable: 0,
    files_left_out: 0,
    last_error: "",
    can_undo: true,
  };
}

function runOf(ws: WsData, m: Mailbox): Run {
  let r = runs.get(m.id);
  if (!r) {
    r = { history: seeded(ws, m) };
    runs.set(m.id, r);
  }
  return r;
}

const state = (ws: WsData, m: Mailbox): MailboxHistoryState => ({ available: m.inbound_kind !== "forwarding" && m.receiving !== "imap_off", folders: foldersOf(m), history: runOf(ws, m).history });

function tell(ws: WsData, m: Mailbox) {
  publish(ws, "mailbox_history.updated", { mailbox_id: m.id, history: runOf(ws, m).history }, { topics: [`user:${db.meId}`] });
}

function settle(r: Run) {
  clearInterval(r.timer);
  r.timer = undefined;
}

function tick(ws: WsData, m: Mailbox) {
  const r = runOf(ws, m);
  const h = r.history;
  if (!h || !ws.mailboxes.includes(m)) return settle(r);
  if (h.status === "undoing") {
    Object.assign(h, { status: "undone", conversations: 0, imported: 0, read: 0, total: 0, present: 0, skipped: 0, too_large: 0, finished_at: nowIso() });
    settle(r);
  } else if (m.status === "error") {
    Object.assign(h, { status: "failed", last_error: m.last_error, finished_at: nowIso() });
    settle(r);
  } else if (h.phase === "listing") {
    h.status = "running";
    const all = h.since ? Math.round(((Date.now() - new Date(h.since).getTime()) / DAY) * 10) : 9_400;
    h.total = Math.min(Math.max(all, h.total), h.total + Math.ceil(all / 2));
    h.sent_folder = "Sent";
    if (h.total >= all) h.phase = "importing";
  } else {
    const n = Math.min(h.total - h.read, Math.max(40, Math.round(h.total / 12)));
    const skipped = Math.round(n * 0.11);
    h.read += n;
    h.skipped += skipped;
    h.imported += n - skipped;
    h.conversations += Math.round((n - skipped) / 4);
    const floor = h.since ? new Date(h.since).getTime() : Date.now() - 4 * 365 * DAY;
    h.reached = new Date(Date.now() - (Date.now() - floor) * (h.read / h.total)).toISOString();
    if (h.read >= h.total) {
      h.status = "done";
      h.finished_at = nowIso();
      settle(r);
    }
  }
  h.can_undo = h.imported > 0 && !r.timer;
  tell(ws, m);
}

function work(ws: WsData, m: Mailbox) {
  const r = runOf(ws, m);
  settle(r);
  const s = r.history?.status;
  if (s === "waiting" || s === "running" || s === "undoing") r.timer = setInterval(() => tick(ws, m), TICK);
  if (r.history) r.history.can_undo = r.history.imported > 0 && !r.timer;
  tell(ws, m);
}

export function registerMailboxHistory() {
  const mailbox = (ctx: Ctx): Mailbox => {
    if (!isAdmin(ctx.ws, db.meId)) throw forbidden("Only admins see a mailbox's older email");
    const m = ctx.ws.mailboxes.find((x) => x.id === ctx.params.id);
    if (!m) throw notFound("Mailbox");
    return m;
  };
  const history = (ctx: Ctx, m: Mailbox): MailboxHistory => {
    const h = runOf(ctx.ws, m).history;
    if (!h) throw notFound("Older email import");
    return h;
  };

  get("/v1/mailboxes/:id/history", (ctx) => state(ctx.ws, mailbox(ctx)));

  put("/v1/mailboxes/:id/history", (ctx) => {
    const m = mailbox(ctx);
    const now = state(ctx.ws, m);
    if (!now.available) throw new HttpError(422, "history_unavailable", "opendesk can only bring over older email of a mailbox whose inbox it reads.");
    const at = ctx.body.since == null ? null : new Date(String(ctx.body.since));
    if (at && !(at.getTime() < Date.now())) throw invalid("Choose a date in the past.");
    const asked = Array.isArray(ctx.body.folders) ? ctx.body.folders.map(String) : [];
    if (asked.some((f) => !now.folders.includes(f))) throw invalid("Choose from the folders this mailbox takes email from.");
    const r = runOf(ctx.ws, m);
    if (r.history?.status === "undoing") throw new HttpError(409, "conflict", "The last import is still being undone. Try again when it is done.");
    const before = r.history;
    r.history = {
      status: "waiting",
      phase: "listing",
      since: at?.toISOString() ?? null,
      folders: asked.length ? now.folders.filter((f) => asked.includes(f)) : now.folders,
      sent_folder: null,
      skipped_folders: [],
      requested_by: userRef(db.meId),
      started_at: nowIso(),
      finished_at: null,
      reached: null,
      // What is over already goes on counting.
      conversations: before?.conversations ?? 0,
      imported: before?.imported ?? 0,
      read: before?.read ?? 0,
      total: before?.total ?? 0,
      present: before?.present ?? 0,
      skipped: before?.skipped ?? 0,
      too_large: before?.too_large ?? 0,
      unreadable: 0,
      files_left_out: 0,
      last_error: "",
      can_undo: false,
    };
    work(ctx.ws, m);
    return state(ctx.ws, m);
  });

  patch("/v1/mailboxes/:id/history", (ctx) => {
    const m = mailbox(ctx);
    const h = history(ctx, m);
    const paused = ctx.body.paused === true;
    if (["done", "canceled", "undoing", "undone"].includes(h.status) || (paused && h.status === "failed")) throw invalid("This import has ended. Start it again instead.");
    if (paused !== (h.status === "paused") || h.status === "failed") Object.assign(h, { status: paused ? "paused" : "waiting", last_error: "", finished_at: null });
    work(ctx.ws, m);
    return state(ctx.ws, m);
  });

  del("/v1/mailboxes/:id/history", (ctx) => {
    const m = mailbox(ctx);
    const h = history(ctx, m);
    if (["waiting", "running", "paused", "failed"].includes(h.status)) Object.assign(h, { status: "canceled", last_error: "", finished_at: nowIso() });
    work(ctx.ws, m);
    return state(ctx.ws, m);
  });

  post("/v1/mailboxes/:id/history/undo", (ctx) => {
    const m = mailbox(ctx);
    const h = history(ctx, m);
    if (["waiting", "running", "undoing"].includes(h.status)) throw new HttpError(409, "conflict", "Pause or stop the import first.");
    if (!h.imported) throw invalid("There is nothing to undo.");
    Object.assign(h, { status: "undoing", finished_at: null });
    work(ctx.ws, m);
    return state(ctx.ws, m);
  });
}
