import { useQuery } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { Lock, Paperclip } from "lucide-react";
import { forwardRef, memo, useEffect } from "react";
import { useTranslation } from "react-i18next";
import type { Message, ReplyDraft, Ticket, TicketDraft } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { fullDate, relShort } from "@/lib/format";
import { browserClick } from "@/lib/links";
import { q } from "@/lib/queries";
import { atLeast, useRole } from "@/lib/session";
import { tone } from "@/lib/tones";
import { Skeleton } from "@/components/ui/skeleton";
import { rowMotion } from "./motion";

/** One line under an expanded ticket: a reply in its conversation, an internal note, my own unsent reply, or its shared draft. */
export type ConversationEntry = {
  /** The message's id, "mine" for my own unsent reply, or "draft" for the shared draft. */
  key: string;
  kind: "inbound" | "outbound" | "note" | "draft";
  name: string;
  preview: string;
  at: string;
  files: boolean;
  /** The message to show in the timeline; null for a draft. */
  messageId: string | null;
  /** My own reply, waiting in the ticket's composer: named as me, and picked it goes back there. */
  mine?: boolean;
};

/**
 * A ticket's list row expands once it holds more than one message: message_count counts the
 * replies, and a ticket with a note says so by its last_note.
 */
export const expandable = (t: Ticket) => t.message_count + (t.last_note ? 1 : 0) > 1;

const oneLine = (s: string) => s.split(/\s+/).filter(Boolean).join(" ");
// A paragraph or line break ends a word, as it reads in the composer.
const htmlText = (html: string) =>
  oneLine(new DOMParser().parseFromString(html.replace(/<br\s*\/?>|<\/(p|div|li|h[1-6]|blockquote)>/gi, "$& "), "text/html").body.textContent ?? "");

function authorName(m: Message) {
  const a = m.author;
  if (m.direction === "inbound" && m.kind === "reply") return a.contact?.name || m.from_name || a.contact?.email || m.from_email;
  return a.bot?.name || a.user?.name || a.api_key?.name || m.from_name;
}

/**
 * The lines an expanded ticket shows, newest first as in a mail client's conversation: my own
 * unsent reply and the shared draft on top, then each reply and internal note. A scheduled reply
 * is no longer being written and is not listed. Activity (status, assignment, labels) stays in the
 * ticket. The list's keyboard walks the same order.
 */
export function conversationEntries(messages: Message[] | undefined, draft: TicketDraft | null | undefined, mine?: ReplyDraft | null): ConversationEntry[] {
  const out: ConversationEntry[] = [];
  if (mine && !mine.schedule) {
    const text = htmlText(mine.body_html);
    if (text || mine.attachments.length) out.push({ key: "mine", kind: "draft", name: "", preview: text, at: mine.updated_at, files: mine.attachments.length > 0, messageId: null, mine: true });
  }
  if (draft && (draft.body_text.trim() || draft.attachments.length))
    out.push({ key: "draft", kind: "draft", name: draft.by.user?.name ?? draft.by.name, preview: oneLine(draft.body_text), at: draft.updated_at, files: draft.attachments.length > 0, messageId: null });
  // A note sent as a reply is that reply now, and a removed message is gone from the conversation.
  const shown = (messages ?? []).filter((m) => !m.deleted_at && !m.sent_as_reply_id && !m.id.startsWith("tmp-"));
  shown.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  for (const m of shown)
    out.push({ key: m.id, kind: m.kind === "note" ? "note" : m.direction, name: authorName(m), preview: oneLine(m.body_text), at: m.created_at, files: m.attachments.length > 0, messageId: m.id });
  return out;
}

/** Where the list's keyboard is: a ticket's row (line null), or one of the lines under it. */
export type ListFocus = { idx: number; line: string | null };

/**
 * One step down (1) or up (-1) through the list, into and out of the lines of expanded tickets:
 * down from a row goes to its first line, up from a row to the last line of the ticket above.
 * `linesAt` gives a ticket's lines, empty while it is folded. At either end the focus stays.
 */
export function stepFocus(focus: ListFocus, d: 1 | -1, count: number, linesAt: (idx: number) => ConversationEntry[]): ListFocus {
  const lines = linesAt(focus.idx);
  const at = focus.line ? lines.findIndex((e) => e.key === focus.line) : -1;
  if (d === 1 && at < lines.length - 1) return { idx: focus.idx, line: lines[at + 1].key };
  if (d === -1 && at > 0) return { idx: focus.idx, line: lines[at - 1].key };
  if (d === -1 && at === 0) return { idx: focus.idx, line: null };
  const idx = Math.max(0, Math.min(count - 1, focus.idx + d));
  if (idx === focus.idx) return focus;
  const above = d === -1 ? linesAt(idx) : [];
  return { idx, line: above.length ? above[above.length - 1].key : null };
}

// Notes are amber across the app (the row's note line, the timeline); a draft is orange, like a mail client's.
const chipTone = { inbound: tone.gray.chip, outbound: tone.blue.chip, note: tone.amber.chip, draft: tone.orange.chip } as const;
const nameTone = { inbound: "text-fg-2", outbound: "text-fg-2", note: "text-fg-2", draft: tone.orange.text } as const;

type Props = {
  ticket: Ticket;
  compact: boolean;
  /** The line whose message is open in the ticket beside the list. */
  activeKey: string | null;
  /** The line the keyboard is on. */
  focusedKey: string | null;
  href: string;
  onOpen: (t: Ticket, e: ConversationEntry) => void;
  /** The focused line left (a draft sent or discarded, a reply removed): the focus goes back to the row. */
  onLost?: (t: Ticket) => void;
};

/** The conversation of an expanded ticket, one line per reply, anchored under its row in the list. */
const Rows = forwardRef<HTMLDivElement, Props>(function ConversationRows({ ticket: t, compact, activeKey, focusedKey, href, onOpen, onLost }, ref) {
  const { t: tr } = useTranslation("inbox");
  const reduced = useReducedMotion();
  const messages = useQuery(q.messages(t.id));
  const draft = useQuery(q.ticketDraft(t.id));
  const canEdit = atLeast(useRole(), "agent");
  const mine = useQuery({ ...q.replyDraft(t.id), enabled: canEdit });
  const entries = conversationEntries(messages.data, draft.data, canEdit ? mine.data : null);
  const lost = !!focusedKey && !messages.isPending && !entries.some((e) => e.key === focusedKey);
  useEffect(() => {
    if (lost) onLost?.(t);
  }, [lost, onLost, t]);

  return (
    <motion.div ref={ref} role="group" aria-label={tr("conversation.label", { number: t.number })} {...rowMotion(reduced)} className="relative z-[1] shrink-0 overflow-hidden">
      {messages.isPending ? (
        <div className={cn("flex flex-col gap-2 border-b border-line-soft py-3 pr-3", compact ? "pl-[46px]" : "pl-[76px]")}>
          <Skeleton className="h-2.5 w-1/3" />
          <Skeleton className="h-2.5 w-2/3 opacity-60" />
        </div>
      ) : (
        entries.map((e) => {
          const active = e.key === activeKey;
          const name = e.mine ? tr("conversation.you") : e.name || tr("row.unknown");
          const preview = e.preview || tr("conversation.noText");
          const chip = (
            <span className={cn("flex shrink-0 items-center gap-1 rounded-xs px-1.5 py-px text-[10.5px] font-medium", chipTone[e.kind])}>
              {e.kind === "note" && <Lock aria-hidden className="size-2.5" />}
              {tr(`conversation.${e.kind}`)}
            </span>
          );
          const date = (
            <span className={cn("mono shrink-0 whitespace-nowrap text-right tabular-nums", compact ? "text-[10.5px] text-fg-4" : "min-w-9 text-[11px] text-fg-3")} title={fullDate(e.at)}>
              {relShort(e.at)}
            </span>
          );
          return (
            <a
              key={e.key}
              href={href}
              role="option"
              aria-selected={active}
              data-row-key={`${t.id}:${e.key}`}
              data-focused={e.key === focusedKey || undefined}
              tabIndex={-1}
              onClick={(ev) => {
                if (browserClick(ev)) return;
                ev.preventDefault();
                onOpen(t, e);
              }}
              className={cn(
                "group relative block cursor-pointer border-b border-line-soft outline-none transition-colors duration-100",
                active ? "bg-active" : e.kind === "note" ? "bg-note/60 hover:bg-note" : "hover:bg-sunken/70",
              )}
            >
              {/* The thread's guide: the lines hang off the ticket above them. */}
              <span aria-hidden className={"absolute inset-y-0 left-[28px] w-px bg-line"} />
              {compact ? (
                <div className="py-2 pl-[46px] pr-3">
                  <div className="flex items-center gap-1.5">
                    <span className={cn("min-w-0 flex-1 truncate text-[12.5px]", nameTone[e.kind])} data-ph-mask>
                      {name}
                    </span>
                    {e.files && <Paperclip aria-label={tr("conversation.files")} className="size-3 shrink-0 text-fg-4" />}
                    {date}
                  </div>
                  <div className="mt-0.5 flex min-w-0 items-center gap-1.5">
                    <span className="min-w-0 flex-1 truncate text-xs text-fg-3" data-ph-mask>
                      {preview}
                    </span>
                    {chip}
                  </div>
                </div>
              ) : (
                <div className="flex h-9 items-center gap-3 pl-[76px] pr-4">
                  <span className={cn("w-[180px] shrink-0 truncate text-[12.5px]", nameTone[e.kind])} data-ph-mask>
                    {name}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-[12.5px] text-fg-4" data-ph-mask>
                    {preview}
                  </span>
                  {e.files && <Paperclip aria-label={tr("conversation.files")} className="size-3 shrink-0 text-fg-4" />}
                  {chip}
                  <span className="flex w-[84px] shrink-0 justify-end">{date}</span>
                </div>
              )}
            </a>
          );
        })
      )}
    </motion.div>
  );
});

export const ConversationRows = memo(Rows);
