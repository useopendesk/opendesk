// The workspace's own ticket statuses (/v1/ticket-statuses, contracts/api.md "Ticket
// statuses"): each belongs to one state for good. Admins manage them.

import { isState, stateOrder } from "@/components/indicators";
import type { LabelColor, OwnStatus, TicketState } from "@/lib/api/types";
import { LABEL_COLORS } from "@/lib/api/types";
import { statusTone } from "@/lib/tones";
import { db, type WsData } from "../db";
import { publish } from "../gateway";
import { HttpError, del, forbidden, get, invalid, notFound, patch, post, respond, strArr, type Ctx } from "../router";
import { uuid } from "../util";

const MAX = 60;

function requireAdmin(ws: WsData) {
  const r = ws.members.find((m) => m.user_id === db.meId)?.role;
  if (r !== "owner" && r !== "admin") throw forbidden("Only admins can change ticket statuses");
}

function name(ws: WsData, v: unknown, id?: string): string {
  const n = typeof v === "string" ? v.split(/\s+/).filter(Boolean).join(" ") : "";
  if (!n || [...n].length > 40 || /[<>`]/.test(n)) throw invalid("name must be 1 to 40 characters, without markup");
  if (ws.statuses.some((s) => s.id !== id && s.name.toLowerCase() === n.toLowerCase())) throw new HttpError(409, "conflict", "A status with this name already exists.");
  return n;
}

function color(v: unknown): string {
  if (!LABEL_COLORS.includes(v as LabelColor)) throw invalid("Unknown colour");
  return v as string;
}

const sorted = (ws: WsData) => ws.statuses.slice().sort((a, b) => stateOrder.indexOf(a.state) - stateOrder.indexOf(b.state) || a.position - b.position);

function find(ctx: Ctx): OwnStatus {
  const s = ctx.ws.statuses.find((x) => x.id === ctx.params.id);
  if (!s) throw notFound("Status");
  return s;
}

export function registerTicketStatuses() {
  get("/v1/ticket-statuses", (ctx) => ({ data: sorted(ctx.ws), next_cursor: null }));
  post("/v1/ticket-statuses/reorder", (ctx) => {
    requireAdmin(ctx.ws);
    const ids = strArr(ctx.body.ids) ?? [];
    for (const s of ctx.ws.statuses) {
      if (s.state !== ctx.body.state || !ids.includes(s.id)) continue;
      s.position = ids.indexOf(s.id);
      publish(ctx.ws, "ticket_status.updated", { ticket_status: s });
    }
    return respond(200, { data: sorted(ctx.ws), next_cursor: null });
  });
  post("/v1/ticket-statuses", (ctx) => {
    requireAdmin(ctx.ws);
    if (!isState(ctx.body.state)) throw invalid(`state must be one of ${stateOrder.join(", ")}`);
    if (ctx.ws.statuses.length >= MAX) throw invalid(`a workspace can have at most ${MAX} statuses of its own`);
    const state: TicketState = ctx.body.state;
    const s: OwnStatus = {
      id: uuid(),
      state,
      name: name(ctx.ws, ctx.body.name),
      color: ctx.body.color === undefined ? statusTone[state] : color(ctx.body.color),
      position: ctx.ws.statuses.filter((x) => x.state === state).length,
    };
    ctx.ws.statuses.push(s);
    publish(ctx.ws, "ticket_status.created", { ticket_status: s });
    return respond(201, s);
  });
  patch("/v1/ticket-statuses/:id", (ctx) => {
    requireAdmin(ctx.ws);
    const s = find(ctx);
    if (ctx.body.name !== undefined) s.name = name(ctx.ws, ctx.body.name, s.id);
    if (ctx.body.color !== undefined) s.color = color(ctx.body.color);
    for (const t of ctx.ws.tickets) if (t.custom_status?.id === s.id) t.custom_status = { id: s.id, name: s.name, color: s.color };
    publish(ctx.ws, "ticket_status.updated", { ticket_status: s });
    return s;
  });
  del("/v1/ticket-statuses/:id", (ctx) => {
    requireAdmin(ctx.ws);
    const s = find(ctx);
    for (const t of ctx.ws.tickets) if (t.custom_status?.id === s.id) t.custom_status = null;
    for (const v of ctx.ws.views) if (v.filters.state?.includes(s.id)) v.filters = { ...v.filters, state: [...new Set(v.filters.state.map((x) => (x === s.id ? s.state : x)))] };
    ctx.ws.statuses = ctx.ws.statuses.filter((x) => x !== s);
    publish(ctx.ws, "ticket_status.deleted", { ticket_status_id: s.id });
    return respond(204);
  });
}
