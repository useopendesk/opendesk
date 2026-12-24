// The messages of an expanded conversation, one line each, under its row in the mail list
// (Outlook's conversations): who wrote, the first words, files, whether it came in, went
// out or is a draft, and when. A click opens the conversation at that message.

import { useQuery } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { Paperclip } from "lucide-react";
import { forwardRef, memo, useEffect } from "react";
import { useTranslation } from "react-i18next";
import type { MailMessage, MailThread } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { fullDate, relShort } from "@/lib/format";
import { q } from "@/lib/queries";
import { tone } from "@/lib/tones";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { rowMotion } from "@/components/tickets/motion";
import { useHeldSends } from "./outbox";

/** One line under an expanded conversation: a message in it, or a draft. */
export type MailLine = {
  /** The message's id. */
  key: string;
  kind: "received" | "sent" | "draft";
  name: string;
  preview: string;
  at: string;
  files: boolean;
};

/** A line's element id, for the list's aria-activedescendant. */
export const lineDomId = (threadId: string, key: string) => `mail-line-${threadId}-${key}`;

/** A conversation's row expands once it holds more than one message (drafts count, as in its count). */
export const threadExpandable = (t: MailThread) => t.message_count > 1;

const oneLine = (s: string) => s.split(/\s+/).filter(Boolean).join(" ");

/**
 * The lines an expanded conversation shows, newest first as in a mail client: its drafts on top,
 * then each message. A draft on hold to send is on its way out, and the AI draft the row already
 * offers under it (`skipDraftId`) is not shown twice. The list's keyboard walks the same order.
 */
export function threadLines(messages: MailMessage[] | undefined, opts: { skipDraftId?: string | null; held?: Record<string, true> } = {}): MailLine[] {
  const held = opts.held ?? {};
  const all = messages ?? [];
  const line = (m: MailMessage, kind: MailLine["kind"]): MailLine => ({
    key: m.id,
    kind,
    name: kind === "draft" ? m.drafted_by_ai || m.sent_by?.name || m.from.name || m.from.email : m.from.name || m.from.email,
    preview: oneLine(m.snippet || m.body_text),
    at: m.sent_at,
    files: m.attachments.some((a) => !a.inline),
  });
  const newest = (a: MailMessage, b: MailMessage) => Date.parse(b.sent_at) - Date.parse(a.sent_at);
  const drafts = all.filter((m) => m.draft && !held[m.draft_id ?? m.id] && !held[m.id] && (!opts.skipDraftId || m.draft_id !== opts.skipDraftId));
  const sent = all.filter((m) => !m.draft);
  return [...drafts.sort(newest).map((m) => line(m, "draft")), ...sent.sort(newest).map((m) => line(m, m.outgoing ? "sent" : "received"))];
}

// A draft is red as in the conversation (DraftRow); mail sent is blue, mail received grey.
const chipTone = { received: tone.gray.chip, sent: tone.blue.chip, draft: tone.red.chip } as const;

type Props = {
  thread: MailThread;
  compact: boolean;
  /** The AI draft its row offers under it, left out here. */
  skipDraftId?: string | null;
  /** The line whose message is open beside the list. */
  activeKey: string | null;
  /** The line the keyboard is on. */
  focusedKey: string | null;
  onOpen: (t: MailThread, line: MailLine) => void;
  /** The focused line left (a draft sent or discarded): the focus goes back to the row. */
  onLost?: (t: MailThread) => void;
};

const Lines = forwardRef<HTMLDivElement, Props>(function ThreadLines({ thread: t, compact, skipDraftId, activeKey, focusedKey, onOpen, onLost }, ref) {
  const { t: tr } = useTranslation("collab");
  const reduced = useReducedMotion();
  const detail = useQuery(q.mailThread(t.id));
  const held = useHeldSends();
  const lines = threadLines(detail.data?.messages, { skipDraftId, held });
  const lost = !!focusedKey && !detail.isPending && !lines.some((e) => e.key === focusedKey);
  useEffect(() => {
    if (lost) onLost?.(t);
  }, [lost, onLost, t]);
  const subject = t.subject || tr("list.noSubject");

  return (
    <motion.div ref={ref} role="group" aria-label={tr("conversation.label", { subject })} {...rowMotion(reduced)} className="relative z-[1] shrink-0 overflow-hidden">
      {detail.isError && !detail.data ? (
        <div className={cn("flex items-center gap-2 py-2 pr-3 text-[12.5px] text-fg-3", compact ? "mx-2 pl-[78px]" : "pl-[94px]")}>
          <span className="min-w-0 flex-1 truncate">{tr("conversation.error")}</span>
          <Button size="xs" variant="secondary" onClick={() => void detail.refetch()}>
            {tr("list.error.retry")}
          </Button>
        </div>
      ) : detail.isPending ? (
        <div className={cn("flex flex-col gap-2 py-2.5 pr-3", compact ? "mx-2 pl-[78px]" : "pl-[94px]")}>
          <Skeleton className="h-2.5 w-1/3" />
          <Skeleton className="h-2.5 w-2/3 opacity-60" />
        </div>
      ) : (
        lines.map((e) => {
          const active = e.key === activeKey;
          const focused = e.key === focusedKey;
          const name = e.name || tr("list.me");
          const preview = e.preview || tr("conversation.noText");
          const chip = <span className={cn("shrink-0 rounded-xs px-1.5 py-px text-[10.5px] font-medium", chipTone[e.kind])}>{tr(`conversation.${e.kind}`)}</span>;
          const date = (
            <span className={cn("mono shrink-0 whitespace-nowrap text-right tabular-nums text-fg-4", compact ? "text-[10.5px]" : "min-w-9 text-[11px]")} title={fullDate(e.at)}>
              {relShort(e.at)}
            </span>
          );
          return (
            <div
              key={e.key}
              role="option"
              id={lineDomId(t.id, e.key)}
              aria-selected={active}
              data-line-key={`${t.id}:${e.key}`}
              data-focused={focused || undefined}
              tabIndex={-1}
              onClick={() => onOpen(t, e)}
              className={cn(
                "group relative cursor-pointer outline-none transition-colors duration-100",
                compact ? "mx-2 rounded-lg" : "rounded-lg",
                active ? "bg-active" : focused ? "bg-sunken" : "hover:bg-sunken",
              )}
            >
              {/* The conversation's guide: the lines hang off the picture of the row above them. */}
              <span aria-hidden className={cn("absolute inset-y-0 w-px bg-line", compact ? "left-[52px]" : "left-[60px]")} />
              {compact ? (
                <div className="py-1.5 pl-[78px] pr-3">
                  <div className="flex items-center gap-1.5">
                    <span className={cn("min-w-0 flex-1 truncate text-[12.5px]", e.kind === "draft" ? tone.red.text : "text-fg-2")} data-ph-mask>
                      {name}
                    </span>
                    {e.files && <Paperclip aria-label={tr("list.attachments")} className="size-3 shrink-0 text-fg-4" />}
                    {date}
                  </div>
                  <div className="mt-0.5 flex min-w-0 items-center gap-1.5">
                    <span className="min-w-0 flex-1 truncate text-xs text-fg-4" data-ph-mask>
                      {preview}
                    </span>
                    {chip}
                  </div>
                </div>
              ) : (
                <div className="flex h-9 items-center gap-3 pl-[94px] pr-4">
                  <span className={cn("w-[180px] shrink-0 truncate text-[12.5px]", e.kind === "draft" ? tone.red.text : "text-fg-2")} data-ph-mask>
                    {name}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-[12.5px] text-fg-4" data-ph-mask>
                    {preview}
                  </span>
                  {e.files && <Paperclip aria-label={tr("list.attachments")} className="size-3 shrink-0 text-fg-4" />}
                  {chip}
                  <span className="flex min-w-[72px] shrink-0 justify-end">{date}</span>
                </div>
              )}
            </div>
          );
        })
      )}
    </motion.div>
  );
});

export const ThreadLines = memo(Lines);
