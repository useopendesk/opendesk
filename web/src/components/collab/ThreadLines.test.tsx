import { act } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { i18n } from "@/i18n";
import { api } from "@/lib/api/endpoints";
import type { MailMessage, MailThread, MailThreadDetail } from "@/lib/api/types";
import { stepFocus } from "@/lib/listFocus";
import { qk } from "@/lib/queries";
import { ThreadLines, threadExpandable, threadLines, type MailLine } from "./ThreadLines";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(async () => {
  await i18n.changeLanguage("en");
});

let n = 0;
function msg(p: Partial<MailMessage> = {}): MailMessage {
  n++;
  return {
    id: `m${n}`,
    thread_id: "t1",
    account_id: "a1",
    message_id: `m${n}@example.test`,
    from: { name: "Dana Reyes", email: "dana@example.test" },
    to: [],
    cc: [],
    bcc: [],
    reply_to: [],
    subject: "Order update",
    snippet: "Hello\n\n  there",
    body_html: "",
    body_text: "Hello there",
    sent_at: new Date(2026, 10, 10, 9, n).toISOString(),
    unread: false,
    starred: false,
    draft: false,
    folder_ids: [],
    attachments: [],
    sent_by: null,
    outgoing: false,
    ...p,
  };
}

const thread = (p: Partial<MailThread> = {}) => ({ id: "t1", subject: "Order update", message_count: 3, ai_draft: null, ...p }) as MailThread;

describe("threadLines", () => {
  it("lists messages newest first with drafts on top, and names who wrote each", () => {
    const first = msg();
    const answer = msg({ outgoing: true, from: { name: "", email: "support@example.test" }, attachments: [{ id: "f1", inline: false } as MailMessage["attachments"][number]] });
    const inline = msg({ attachments: [{ id: "f2", inline: true } as MailMessage["attachments"][number]] });
    const draft = msg({ draft: true, draft_id: "d1", sent_by: { id: "u1", name: "Maya Chen", email: "maya@example.test", avatar_url: null } });
    const out = threadLines([first, answer, draft, inline]);
    expect(out.map((e) => [e.key, e.kind, e.name])).toEqual([
      [draft.id, "draft", "Maya Chen"],
      [inline.id, "received", "Dana Reyes"],
      [answer.id, "sent", "support@example.test"],
      [first.id, "received", "Dana Reyes"],
    ]);
    expect(out[1].preview).toBe("Hello there");
    expect(out[1].files).toBe(false);
    expect(out[2].files).toBe(true);
  });

  it("leaves out a draft on hold to send and the AI draft its row already offers", () => {
    const held = msg({ draft: true, draft_id: "d1" });
    const ai = msg({ draft: true, draft_id: "d2", drafted_by_ai: "Ollie" });
    const other = msg({ draft: true, draft_id: "d3", drafted_by_ai: "Ollie" });
    const out = threadLines([held, ai, other], { skipDraftId: "d2", held: { d1: true } });
    expect(out.map((e) => [e.key, e.name])).toEqual([[other.id, "Ollie"]]);
  });

  it("expands a conversation of more than one message", () => {
    expect(threadExpandable(thread({ message_count: 1 }))).toBe(false);
    expect(threadExpandable(thread({ message_count: 2 }))).toBe(true);
  });
});

describe("stepFocus", () => {
  const lines: Record<number, MailLine[]> = { 1: [{ key: "a" }, { key: "b" }] as MailLine[] };
  const at = (i: number) => lines[i] ?? [];
  it("walks into an expanded row's lines and out again", () => {
    expect(stepFocus({ idx: 0, line: null }, 1, 3, at)).toEqual({ idx: 1, line: null });
    expect(stepFocus({ idx: 1, line: null }, 1, 3, at)).toEqual({ idx: 1, line: "a" });
    expect(stepFocus({ idx: 1, line: "b" }, 1, 3, at)).toEqual({ idx: 2, line: null });
    expect(stepFocus({ idx: 2, line: null }, -1, 3, at)).toEqual({ idx: 1, line: "b" });
    expect(stepFocus({ idx: 1, line: "a" }, -1, 3, at)).toEqual({ idx: 1, line: null });
  });
  it("stays at either end, and steps on from a line that is gone", () => {
    const top = { idx: 0, line: null };
    expect(stepFocus(top, -1, 3, at)).toBe(top);
    const bottom = { idx: 2, line: null };
    expect(stepFocus(bottom, 1, 3, at)).toBe(bottom);
    expect(stepFocus({ idx: 1, line: "gone" }, 1, 3, at)).toEqual({ idx: 1, line: "a" });
  });
});

describe("ThreadLines", () => {
  let host: HTMLDivElement | null = null;
  afterEach(() => {
    host?.remove();
    host = null;
  });

  async function render(focus: string | null | ((m: { newer: MailMessage }) => string) = null, onLost = vi.fn()) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    const older = msg();
    const newer = msg({ outgoing: true, from: { name: "Maya Chen", email: "maya@example.test" } });
    const draft = msg({ draft: true, draft_id: "d1", from: { name: "Maya Chen", email: "maya@example.test" } });
    qc.setQueryData(qk.mailThread("t1"), { messages: [older, newer, draft] } as MailThreadDetail);
    host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const onOpen = vi.fn();
    const view = (key: string | null) => (
      <QueryClientProvider client={qc}>
        <ThreadLines thread={thread()} compact={false} activeKey={newer.id} focusedKey={key} onOpen={onOpen} onLost={onLost} />
      </QueryClientProvider>
    );
    const focusedKey = typeof focus === "function" ? focus({ newer }) : focus;
    await act(async () => root.render(view(focusedKey)));
    return { qc, root, view, onOpen, older, newer, draft };
  }

  it("shows one option per message under the conversation's label, the open one selected", async () => {
    const { newer, draft, older } = await render();
    const group = host!.querySelector('[role="group"]')!;
    expect(group.getAttribute("aria-label")).toBe("Messages in Order update");
    const options = [...group.querySelectorAll('[role="option"]')];
    expect(options.map((o) => o.getAttribute("data-line-key"))).toEqual([`t1:${draft.id}`, `t1:${newer.id}`, `t1:${older.id}`]);
    expect(options.map((o) => o.getAttribute("aria-selected"))).toEqual(["false", "true", "false"]);
    expect(options.map((o) => o.textContent)).toEqual([expect.stringContaining("Draft"), expect.stringContaining("Sent"), expect.stringContaining("Received")]);
  });

  it("opens the conversation at the line clicked", async () => {
    const { onOpen, older } = await render();
    await act(async () => host!.querySelector<HTMLElement>(`[data-line-key="t1:${older.id}"]`)!.click());
    expect(onOpen).toHaveBeenCalledWith(expect.objectContaining({ id: "t1" }), expect.objectContaining({ key: older.id, kind: "received" }));
  });

  it("gives the focus back when the focused line leaves", async () => {
    const onLost = vi.fn();
    await render("gone", onLost);
    // The focused key is not among the lines: it left.
    expect(onLost).toHaveBeenCalledTimes(1);
    onLost.mockClear();
    const kept = await render((m) => m.newer.id, onLost);
    expect(onLost).not.toHaveBeenCalled();
    await act(async () => {
      kept.qc.setQueryData(qk.mailThread("t1"), { messages: [kept.older] } as MailThreadDetail);
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(onLost).toHaveBeenCalledWith(expect.objectContaining({ id: "t1" }));
  });

  it("says when the messages could not load, and tries again on request", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const fetcher = vi.spyOn(api.collab.threads, "get").mockRejectedValueOnce(new Error("down")).mockResolvedValue({ messages: [msg()] } as MailThreadDetail);
    host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <ThreadLines thread={thread()} compact activeKey={null} focusedKey={null} onOpen={vi.fn()} />
        </QueryClientProvider>,
      );
    });
    await vi.waitFor(() => expect(host!.textContent).toContain("Couldn't load the messages."), { timeout: 1000 });
    await act(async () => {
      [...host!.querySelectorAll("button")].find((b) => b.textContent === "Try again")!.click();
    });
    await vi.waitFor(() => expect(host!.querySelectorAll('[role="option"]').length).toBe(1), { timeout: 1000 });
    expect(fetcher).toHaveBeenCalledTimes(2);
    fetcher.mockRestore();
  });
});
