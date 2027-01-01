import { afterEach, describe, expect, it, vi } from "vitest";
import type { Mailbox, MailboxHistoryState } from "@/lib/api/types";
import { installMock } from "../index";
import { dispatch } from "../router";
import { db } from "../db";

async function call(method: string, path: string, body?: unknown) {
  const ws = db.workspaces[0]?.workspace.id;
  const r = await dispatch(`http://mock${path}`, { method, body: body ? JSON.stringify(body) : undefined, headers: ws ? { "OD-Workspace": ws } : {} });
  return { status: r.status, body: r.status === 204 ? null : await r.json() };
}

describe("mock older email", () => {
  installMock();
  afterEach(() => vi.useRealTimers());
  const boxes = async () => (await call("GET", "/v1/mailboxes")).body.data as Mailbox[];

  it("is offered only where opendesk reads the inbox", async () => {
    const all = await boxes();
    const fwd = all.find((m) => m.inbound_kind === "forwarding")!;
    expect((await call("GET", `/v1/mailboxes/${fwd.id}/history`)).body).toMatchObject({ available: false, history: null });
    expect((await call("PUT", `/v1/mailboxes/${fwd.id}/history`, { since: null })).status).toBe(422);
    const imap = all.find((m) => m.inbound_kind === "imap")!;
    expect((await call("GET", `/v1/mailboxes/${imap.id}/history`)).body).toMatchObject({ folders: ["INBOX", "Support.Partners"], history: { status: "done" } });
  });

  it("runs, pauses, goes on, ends and can be undone", async () => {
    vi.useFakeTimers();
    const imap = (await boxes()).find((m) => m.inbound_kind === "imap")!;
    db.workspaces[0].mailboxes.find((m) => m.id === imap.id)!.status = "active";
    const url = `/v1/mailboxes/${imap.id}/history`;
    const now = async () => ((await call("GET", url)).body as MailboxHistoryState).history!;
    expect((await call("PUT", url, { since: null, folders: ["Private"] })).status).toBe(422);
    expect((await call("PUT", url, { since: null, folders: ["INBOX"] })).body.history).toMatchObject({ status: "waiting", phase: "listing", folders: ["INBOX"] });
    expect((await call("POST", `${url}/undo`)).status).toBe(409);
    vi.advanceTimersByTime(6_000);
    const running = await now();
    expect(running).toMatchObject({ status: "running", phase: "importing" });
    expect((await call("PATCH", url, { paused: true })).body.history.status).toBe("paused");
    vi.advanceTimersByTime(30_000);
    expect((await now()).read).toBe(running.read);
    await call("PATCH", url, { paused: false });
    vi.advanceTimersByTime(60_000);
    const done = await now();
    expect(done).toMatchObject({ status: "done", can_undo: true });
    expect(done.read).toBe(done.total);
    expect((await call("PATCH", url, { paused: true })).status).toBe(422);
    expect((await call("POST", `${url}/undo`)).body.history.status).toBe("undoing");
    vi.advanceTimersByTime(3_000);
    expect(await now()).toMatchObject({ status: "undone", conversations: 0, can_undo: false });
  });
});
