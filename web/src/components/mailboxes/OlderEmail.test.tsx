// Older email in a mailbox's settings: what it offers, what it asks the server for, and how a
// run, its end and its undo read.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { ConfirmProvider } from "@/components/ui/confirm";
import { TooltipProvider } from "@/components/ui/tooltip";
import { api } from "@/lib/api/endpoints";
import type { Envelope, Mailbox, MailboxHistory, MailboxHistoryState } from "@/lib/api/types";
import { qk } from "@/lib/queries";
import { applyEnvelope } from "@/lib/realtime/apply";
import { OlderEmailOffer, OlderEmailSection, olderProgress, olderSince } from "./OlderEmail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const box = (p: Partial<Mailbox> = {}) => ({ id: "m1", inbound_kind: "imap", ...p }) as Mailbox;
const history = (p: Partial<MailboxHistory> = {}): MailboxHistory => ({
  status: "running",
  phase: "importing",
  since: null,
  folders: ["INBOX"],
  sent_folder: "Sent",
  skipped_folders: [],
  requested_by: null,
  started_at: "2026-12-01T00:00:00Z",
  finished_at: null,
  reached: null,
  conversations: 12,
  imported: 40,
  read: 50,
  total: 200,
  present: 0,
  skipped: 10,
  too_large: 0,
  unreadable: 0,
  files_left_out: 0,
  last_error: "",
  can_undo: false,
  ...p,
});
const state = (h: MailboxHistory | null, folders = ["INBOX"]): MailboxHistoryState => ({ available: true, folders, history: h });

const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((c) => c());
  vi.restoreAllMocks();
});

async function render(node: React.ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <TooltipProvider>
          <ConfirmProvider>{node}</ConfirmProvider>
        </TooltipProvider>
      </QueryClientProvider>,
    ),
  );
  await act(async () => {
    await new Promise((r) => setTimeout(r, 10));
  });
  cleanups.push(() => {
    act(() => root.unmount());
    host.remove();
  });
  return { host, qc };
}
const button = (name: string, root: ParentNode = document) => Array.from(root.querySelectorAll("button")).find((b) => b.textContent?.trim() === name);
const click = (b: HTMLElement | undefined) =>
  act(async () => {
    b!.click();
    await new Promise((r) => setTimeout(r, 10));
  });

describe("olderSince", () => {
  const now = new Date("2026-08-31T12:00:00Z");
  it("counts back from now, and stays in a shorter month", () => {
    expect(olderSince("30d", "", now)).toBe("2026-08-01T12:00:00.000Z");
    expect(olderSince("6m", "", now)).toBe("2026-02-28T12:00:00.000Z");
    expect(olderSince("1y", "", now)).toBe("2025-08-31T12:00:00.000Z");
  });
  it("has no start for everything, and none yet without a date", () => {
    expect(olderSince("all", "", now)).toBeNull();
    expect(olderSince("date", "", now)).toBeUndefined();
    expect(olderSince("date", "2024-03-14", now)).toBe(new Date(2024, 2, 14).toISOString());
  });
});

it("knows how far it is only once it stopped looking for email", () => {
  expect(olderProgress(history({ phase: "listing" }))).toBeNull();
  expect(olderProgress(history())).toBe(0.25);
});

it("shows nothing for a mailbox opendesk cannot read back", async () => {
  const get = vi.spyOn(api.mailboxes, "history").mockResolvedValue({ available: false, folders: [], history: null });
  expect((await render(<OlderEmailSection mailbox={box({ inbound_kind: "forwarding" })} />)).host.textContent).toBe("");
  expect(get).not.toHaveBeenCalled();
  expect((await render(<OlderEmailSection mailbox={box()} />)).host.textContent).toBe("");
});

it("starts from the folders chosen", async () => {
  vi.spyOn(api.mailboxes, "history").mockResolvedValue(state(null, ["INBOX", "Billing"]));
  const start = vi.spyOn(api.mailboxes, "startHistory").mockResolvedValue(state(history({ status: "waiting", phase: "listing", total: 0, conversations: 0 }), ["INBOX", "Billing"]));
  const { host } = await render(<OlderEmailSection mailbox={box()} />);
  expect(host.textContent).toContain("Old conversations come in as closed tickets. Nobody is notified and nothing is sent.");
  await click(host.querySelector<HTMLElement>("#older-folder-Billing")!);
  // One folder stays chosen.
  expect(host.querySelector<HTMLButtonElement>("#older-folder-INBOX")!.disabled).toBe(true);
  await click(button("Bring over", host));
  expect(start).toHaveBeenCalledWith("m1", { since: expect.any(String), folders: ["INBOX"] });
  expect(host.textContent).toContain("Waiting");
  expect(button("Bring over", host)).toBeUndefined();
});

it("follows a run from its events, and pauses it", async () => {
  vi.spyOn(api.mailboxes, "history").mockResolvedValue(state(history()));
  const pause = vi.spyOn(api.mailboxes, "pauseHistory").mockResolvedValue(state(history({ status: "paused" })));
  const { host, qc } = await render(<OlderEmailSection mailbox={box()} />);
  expect(host.querySelector('[role="progressbar"]')!.getAttribute("aria-valuenow")).toBe("25");
  expect(host.textContent).toContain("Conversations: 12 · Emails read: 50 of 200 · Skipped: 10");
  const env = { id: "e1", seq: 1, workspace_id: "", type: "mailbox_history.updated", visibility: "private", topics: ["user:u1"], data: { mailbox_id: "m1", history: history({ read: 100, conversations: 24 }) }, occurred_at: "2026-12-01T00:01:00Z" } as unknown as Envelope;
  await act(async () => {
    applyEnvelope(qc, env, { me: "u1" });
    await new Promise((r) => setTimeout(r, 10));
  });
  expect(qc.getQueryData<MailboxHistoryState>(qk.mailboxHistory("m1"))!.history!.read).toBe(100);
  expect(host.textContent).toContain("Conversations: 24");
  await click(button("Pause", host));
  expect(pause).toHaveBeenCalledWith("m1", true);
  expect(button("Resume", host)).toBeTruthy();
});

it("says what went wrong and tries again", async () => {
  vi.spyOn(api.mailboxes, "history").mockResolvedValue(state(history({ status: "failed", last_error: "The mail server refused the login.", skipped_folders: ["Gone"] })));
  const again = vi.spyOn(api.mailboxes, "pauseHistory").mockResolvedValue(state(history({ status: "waiting" })));
  const { host } = await render(<OlderEmailSection mailbox={box()} />);
  expect(host.textContent).toContain("The mail server refused the login.");
  expect(host.textContent).toContain("Gone");
  await click(button("Try again", host));
  expect(again).toHaveBeenCalledWith("m1", false);
});

it("asks before an undo, and offers nothing further back once everything is here", async () => {
  vi.spyOn(api.mailboxes, "history").mockResolvedValue(state(history({ status: "done", can_undo: true })));
  const undo = vi.spyOn(api.mailboxes, "undoHistory").mockResolvedValue(state(history({ status: "undoing" })));
  const { host } = await render(<OlderEmailSection mailbox={box()} />);
  expect(button("Bring over", host)).toBeUndefined();
  await click(button("Undo", host));
  expect(undo).not.toHaveBeenCalled();
  await click(button("Undo", document.querySelector('[role="alertdialog"], [role="dialog"]')!));
  expect(undo).toHaveBeenCalledWith("m1");
});

it("is one line after connecting", async () => {
  const start = vi.spyOn(api.mailboxes, "startHistory").mockResolvedValue(state(history({ status: "waiting" })));
  const { host } = await render(<OlderEmailOffer mailboxId="m1" />);
  await click(button("Bring over", host));
  expect(start).toHaveBeenCalledWith("m1", { since: expect.any(String) });
  expect(host.textContent).toContain("Older email is on its way.");
});
