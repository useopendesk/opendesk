import { act } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Message, ReplyDraft, Ticket, TicketDraft } from "@/lib/api/types";
import { qk } from "@/lib/queries";
import { ticket } from "@/lib/test/fixtures";
import { ConversationRows, conversationEntries, expandable, stepFocus, type ConversationEntry } from "./ConversationRows";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let n = 0;
function msg(p: Partial<Message> = {}): Message {
  n++;
  return {
    id: `m${n}`,
    ticket_id: "t1",
    kind: "reply",
    direction: "inbound",
    author: { type: "contact", user: null, contact: { id: "c1", email: "dana@example.test", name: "Dana Reyes", avatar_url: null } },
    body_text: "Hello\n\n  there",
    from_email: "dana@example.test",
    from_name: "",
    attachments: [],
    deleted_at: null,
    created_at: new Date(2026, 10, 10, 9, n).toISOString(),
    ...p,
  } as Message;
}

const agent = { type: "user" as const, user: { id: "u1", name: "Maya Chen", email: "maya@example.test", avatar_url: null }, contact: null };

function draft(p: Partial<TicketDraft> = {}): TicketDraft {
  return { ticket_id: "t1", body_html: "<p>Thanks</p>", body_text: "Thanks, we will", attachments: [], by: { type: "user", name: "Maya Chen" }, updated_at: "2026-11-10T10:00:00Z", version: 1, ...p };
}

describe("conversationEntries", () => {
  it("lists replies and notes newest first with the shared draft on top, and leaves removed, sent-on and unsent ones out", () => {
    const first = msg();
    const answer = msg({ direction: "outbound", author: agent, attachments: [{ id: "f1" } as Message["attachments"][number]] });
    const note = msg({ kind: "note", author: agent });
    const removed = msg({ deleted_at: "2026-11-10T11:00:00Z" });
    const sentOn = msg({ kind: "note", author: agent, sent_as_reply_id: "m-reply" });
    const sending = msg({ id: "tmp-1", direction: "outbound", author: agent });
    const latest = msg();
    const out = conversationEntries([first, answer, note, removed, sentOn, sending, latest], draft());
    expect(out.map((e) => [e.key, e.kind, e.name])).toEqual([
      ["draft", "draft", "Maya Chen"],
      [latest.id, "inbound", "Dana Reyes"],
      [note.id, "note", "Maya Chen"],
      [answer.id, "outbound", "Maya Chen"],
      [first.id, "inbound", "Dana Reyes"],
    ]);
    expect(out[1].preview).toBe("Hello there");
    expect(out[3].files).toBe(true);
    expect(out[0].messageId).toBeNull();
  });

  it("shows no draft line for an empty draft, and names a sender by address when nothing else is known", () => {
    const anon = msg({ author: { type: "contact", user: null, contact: null }, from_email: "who@example.test" });
    expect(conversationEntries([anon], draft({ body_text: "  " })).map((e) => e.name)).toEqual(["who@example.test"]);
    expect(conversationEntries(undefined, null)).toEqual([]);
  });

  it("lists my own unsent reply on top, as me, until it is scheduled or empty", () => {
    const mine = (patch: Partial<ReplyDraft> = {}) =>
      ({ ticket_id: "t1", body_html: "<p>Hi Dana,</p><p>on it</p>", attachments: [], updated_at: "2026-11-10T12:00:00Z", ...patch }) as ReplyDraft;
    const latest = msg();
    const out = conversationEntries([latest], draft(), mine());
    expect(out.map((e) => [e.key, e.kind, !!e.mine])).toEqual([
      ["mine", "draft", true],
      ["draft", "draft", false],
      [latest.id, "inbound", false],
    ]);
    expect(out[0].preview).toBe("Hi Dana, on it");
    expect(out[0].messageId).toBeNull();
    const scheduled = mine({ schedule: { send_at: "2026-11-11T08:00:00Z", cc: [], bcc: [], status: null, mailbox_id: "mb1" } });
    expect(conversationEntries([latest], null, scheduled).map((e) => e.key)).toEqual([latest.id]);
    expect(conversationEntries([latest], null, mine({ body_html: "<p> </p>" })).map((e) => e.key)).toEqual([latest.id]);
    expect(conversationEntries([latest], null, mine({ body_html: "", attachments: [{ id: "f1" } as ReplyDraft["attachments"][number]] }))[0]).toMatchObject({ key: "mine", files: true });
  });

  it("expands only a ticket with more than one message, a note counted", () => {
    const lastNote = { id: "n1", preview: "Checked", created_at: "2026-11-10T10:00:00Z", edited_at: null, author: { type: "user", name: "Maya Chen" } } as Ticket["last_note"];
    expect(expandable(ticket({ message_count: 1, last_note: null }))).toBe(false);
    expect(expandable(ticket({ message_count: 2, last_note: null }))).toBe(true);
    expect(expandable(ticket({ message_count: 1, last_note: lastNote }))).toBe(true);
  });
});

describe("stepFocus", () => {
  const line = (key: string) => ({ key }) as ConversationEntry;
  // Three tickets; the middle one is expanded with two lines.
  const linesAt = (i: number) => (i === 1 ? [line("x"), line("y")] : []);

  it("walks down into an expanded ticket's lines and on to the next row", () => {
    let f = { idx: 0, line: null as string | null };
    const path = [];
    for (let i = 0; i < 4; i++) path.push((f = stepFocus(f, 1, 3, linesAt)));
    expect(path).toEqual([
      { idx: 1, line: null },
      { idx: 1, line: "x" },
      { idx: 1, line: "y" },
      { idx: 2, line: null },
    ]);
  });

  it("walks up into the last line of the ticket above, then to its row", () => {
    let f = { idx: 2, line: null as string | null };
    const path = [];
    for (let i = 0; i < 4; i++) path.push((f = stepFocus(f, -1, 3, linesAt)));
    expect(path).toEqual([
      { idx: 1, line: "y" },
      { idx: 1, line: "x" },
      { idx: 1, line: null },
      { idx: 0, line: null },
    ]);
  });

  it("stays put at either end", () => {
    const top = { idx: 0, line: null };
    expect(stepFocus(top, -1, 3, linesAt)).toBe(top);
    const bottom = { idx: 2, line: null };
    expect(stepFocus(bottom, 1, 3, linesAt)).toBe(bottom);
  });

  it("treats a line that is gone as the row", () => {
    expect(stepFocus({ idx: 1, line: "gone" }, 1, 3, linesAt)).toEqual({ idx: 1, line: "x" });
  });
});

describe("ConversationRows", () => {
  const cleanups: (() => void)[] = [];
  afterEach(() => cleanups.splice(0).forEach((c) => c()));

  async function render(onOpen = vi.fn()) {
    const t = ticket({ id: "t1", number: 42, message_count: 2 });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    const asked = msg({ body_text: "Printer is down" });
    const sent = msg({ direction: "outbound", author: agent, body_text: "We are on it" });
    qc.setQueryData(qk.messages("t1"), [asked, sent]);
    qc.setQueryData(qk.ticketDraft("t1"), null);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    cleanups.push(() => {
      act(() => root.unmount());
      host.remove();
    });
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ConversationRows ticket={t} compact activeKey={sent.id} focusedKey={null} href="/inbox/open/t1" onOpen={onOpen} />
        </QueryClientProvider>,
      );
    });
    return { host, sent, asked, onOpen };
  }

  it("shows each reply as a line under the ticket, newest first, the open one selected", async () => {
    const { host, sent, asked } = await render();
    const lines = Array.from(host.querySelectorAll<HTMLAnchorElement>("[role=option]"));
    expect(lines.map((l) => l.getAttribute("data-row-key"))).toEqual([`t1:${sent.id}`, `t1:${asked.id}`]);
    expect(lines[0].textContent).toContain("We are on it");
    expect(lines[0].getAttribute("aria-selected")).toBe("true");
    expect(lines[1].textContent).toContain("Printer is down");
    expect(lines[1].getAttribute("aria-selected")).toBe("false");
  });

  it("gives the focus back to the row when the focused line leaves", async () => {
    const t = ticket({ id: "t1", number: 42, message_count: 2 });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    qc.setQueryData(qk.messages("t1"), [msg(), msg()]);
    qc.setQueryData(qk.ticketDraft("t1"), draft());
    const onLost = vi.fn();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    cleanups.push(() => {
      act(() => root.unmount());
      host.remove();
    });
    const view = <QueryClientProvider client={qc}><ConversationRows ticket={t} compact={false} activeKey={null} focusedKey="draft" href="/inbox/open/t1" onOpen={vi.fn()} onLost={onLost} /></QueryClientProvider>;
    await act(async () => root.render(view));
    expect(onLost).not.toHaveBeenCalled();
    // The draft was sent: it leaves, and the focus with it.
    await act(async () => {
      qc.setQueryData(qk.ticketDraft("t1"), null);
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(onLost).toHaveBeenCalledWith(t);
  });

  it("opens the ticket at the clicked reply, and leaves a new-tab click to the browser", async () => {
    const { host, sent, onOpen } = await render();
    const first = host.querySelector<HTMLAnchorElement>("[role=option]")!;
    await act(async () => first.click());
    expect(onOpen).toHaveBeenCalledWith(expect.objectContaining({ id: "t1" }), expect.objectContaining({ key: sent.id, messageId: sent.id }));
    onOpen.mockClear();
    await act(async () => first.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ctrlKey: true })));
    expect(onOpen).not.toHaveBeenCalled();
  });
});
