// A mailbox's older email (contracts/api.md "Older email"): how far back to bring it over,
// how it is going, pause, resume, stop and undo. Progress arrives with
// mailbox_history.updated; nothing here polls.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { History, Pause, Play, Square, Undo2 } from "lucide-react";
import { motion, useReducedMotion } from "motion/react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Row, Section } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { useConfirm } from "@/components/ui/confirm";
import { DateField, formatDay, parseDay } from "@/components/ui/date-picker";
import { Select } from "@/components/ui/select";
import { toast } from "@/components/ui/toast";
import { errorMessage } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { Mailbox, MailboxHistory, MailboxHistoryState } from "@/lib/api/types";
import { longDate, monthYear, number, percent, relLong } from "@/lib/format";
import { springs } from "@/lib/motion";
import { qk } from "@/lib/queries";

export type OlderScope = "30d" | "90d" | "6m" | "1y" | "date" | "all";
export const OLDER_SCOPES: OlderScope[] = ["30d", "90d", "6m", "1y", "date", "all"];

/** The RFC 3339 start of a scope: null for everything, undefined while a date is still to be picked. */
export function olderSince(scope: OlderScope, day: string, now = new Date()): string | null | undefined {
  if (scope === "all") return null;
  if (scope === "date") return parseDay(day)?.toISOString();
  const d = new Date(now);
  if (scope === "30d" || scope === "90d") d.setUTCDate(d.getUTCDate() - Number(scope.slice(0, -1)));
  else {
    // The last day of a shorter month, never the first days of the next one.
    const dayOfMonth = d.getUTCDate();
    d.setUTCMonth(d.getUTCMonth() - (scope === "6m" ? 6 : 12), 1);
    d.setUTCDate(Math.min(dayOfMonth, new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0)).getUTCDate()));
  }
  return d.toISOString();
}

/** An import (or undo) that has work left to do by itself. */
const working = (h: MailboxHistory) => h.status === "waiting" || h.status === "running" || h.status === "undoing";

/** How much of what it found an import has looked at, 0..1; null while it still looks for email. */
export function olderProgress(h: MailboxHistory): number | null {
  if (h.status === "undoing" || h.phase === "listing" || h.total <= 0) return null;
  return Math.min(1, h.read / h.total);
}

function useStartOlderEmail(mailboxId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: { since: string | null; folders?: string[] }) => api.mailboxes.startHistory(mailboxId, b),
    onSuccess: (s) => qc.setQueryData(qk.mailboxHistory(mailboxId), s),
    onError: (e) => toast.error(errorMessage(e)),
  });
}

function ScopeFields({
  id,
  scope,
  day,
  onScope,
  onDay,
}: {
  id: string;
  scope: OlderScope;
  day: string;
  onScope: (s: OlderScope) => void;
  onDay: (d: string) => void;
}) {
  const { t } = useTranslation("settingsChannels");
  return (
    <>
      <Select<OlderScope>
        id={id}
        className="w-[160px]"
        size="sm"
        aria-label={t("history.scope")}
        value={scope}
        onChange={onScope}
        options={OLDER_SCOPES.map((s) => ({ value: s, label: t(`history.scopes.${s}`) }))}
      />
      {scope === "date" && <DateField className="w-[150px]" size="sm" value={day} onChange={onDay} min="1990-01-01" max={formatDay(new Date())} aria-label={t("history.date")} />}
    </>
  );
}

function ProgressBar({ value, label }: { value: number | null; label: string }) {
  const reduce = useReducedMotion();
  return (
    <div
      className="h-1 w-full overflow-hidden rounded-xs bg-hover"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={value === null ? undefined : Math.round(value * 100)}
      aria-label={label}
    >
      {value === null ? (
        <div className="h-full w-1/3 animate-[pending-bar_1.4s_ease-in-out_infinite] rounded-xs bg-fg-4 motion-reduce:hidden" />
      ) : (
        <motion.div
          className="h-full rounded-xs bg-inverse"
          initial={false}
          animate={{ width: `${value * 100}%` }}
          transition={reduce ? { duration: 0 } : springs.glide}
        />
      )}
    </div>
  );
}

/** "Conversations: 312 · Emails read: 1,204 of 3,800 · Skipped: 40", without the counts that are zero. */
function useCounts() {
  const { t } = useTranslation("settingsChannels");
  return (h: MailboxHistory) =>
    [
      t("history.counts.conversations", { n: number(h.conversations) }),
      h.total > 0 && t("history.counts.read", { n: number(h.read), total: number(h.total) }),
      h.present > 0 && t("history.counts.present", { n: number(h.present) }),
      h.skipped > 0 && t("history.counts.skipped", { n: number(h.skipped) }),
      h.too_large > 0 && t("history.counts.tooLarge", { n: number(h.too_large) }),
      h.unreadable > 0 && t("history.counts.unreadable", { n: number(h.unreadable) }),
    ]
      .filter(Boolean)
      .join(" · ");
}

/** "Older email" in a mailbox's settings; nothing for a mailbox opendesk cannot read back. */
export function OlderEmailSection({ mailbox }: { mailbox: Mailbox }) {
  const { data } = useQuery({
    queryKey: qk.mailboxHistory(mailbox.id),
    queryFn: () => api.mailboxes.history(mailbox.id),
    enabled: mailbox.inbound_kind !== "forwarding",
  });
  if (mailbox.inbound_kind === "forwarding" || !data?.available) return null;
  return <OlderEmail mailboxId={mailbox.id} state={data} />;
}

function OlderEmail({ mailboxId, state }: { mailboxId: string; state: MailboxHistoryState }) {
  const { t } = useTranslation("settingsChannels");
  const qc = useQueryClient();
  const confirm = useConfirm();
  const counts = useCounts();
  const h = state.history;
  const [scope, setScope] = useState<OlderScope>(h ? "all" : "1y");
  const [day, setDay] = useState("");
  // Folders left out of the next import; one the mailbox starts to read is in.
  const [without, setWithout] = useState<string[]>([]);
  const folders = state.folders.filter((f) => !without.includes(f));

  const done = (s: MailboxHistoryState) => qc.setQueryData(qk.mailboxHistory(mailboxId), s);
  const start = useStartOlderEmail(mailboxId);
  const pause = useMutation({
    mutationFn: (paused: boolean) => api.mailboxes.pauseHistory(mailboxId, paused),
    onSuccess: (s, paused) => {
      done(s);
      toast.success(paused ? t("history.pausedToast") : t("history.resumedToast"));
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const stop = () =>
    confirm.show(
      t("history.stopText"),
      async () => {
        done(await api.mailboxes.stopHistory(mailboxId));
        toast.success(t("history.stoppedToast"));
      },
      { title: t("history.stopTitle"), confirmLabel: t("history.stop") },
    );
  const undo = () => confirm.show(t("history.undoText"), async () => void done(await api.mailboxes.undoHistory(mailboxId)), { title: t("history.undoTitle"), confirmLabel: t("history.undo"), danger: true });

  const since = olderSince(scope, day);
  const live = !!h && (working(h) || h.status === "paused");
  // All of it, from every folder: nothing is left to go back to.
  const allDone = h?.status === "done" && h.since === null && state.folders.every((f) => h.folders.includes(f) && !h.skipped_folders.includes(f));
  const progress = h ? olderProgress(h) : null;
  const folderName = (f: string) => (f === "INBOX" ? t("folders.inbox") : f);
  const notes = h
    ? [
        h.skipped_folders.length > 0 && t("history.foldersSkipped", { folders: h.skipped_folders.map(folderName).join(", ") }),
        h.status === "done" && !h.sent_folder && t("history.noSent"),
        h.files_left_out > 0 && t("history.filesLeftOut", { n: number(h.files_left_out) }),
      ].filter((x): x is string => !!x)
    : [];
  const undoButton = h?.can_undo && (
    <Button size="sm" icon={<Undo2 />} onClick={undo}>
      {t("history.undo")}
    </Button>
  );

  return (
    <Section title={t("history.title")} description={t("history.description")}>
      {h && (
        <Row
          label={<span role="status">{t(`history.status.${h.status}`)}</span>}
          description={
            <>
              {h.since ? t("history.scopeOf.since", { date: longDate(h.since) }) : t("history.scopeOf.all")}
              {h.folders.length < state.folders.length && <> · {h.folders.map(folderName).join(", ")}</>}
              {h.requested_by && <> · {t("history.requestedBy", { name: h.requested_by.name, when: relLong(h.started_at) })}</>}
            </>
          }
          stack
        >
          <div className="flex flex-col gap-2">
            {working(h) && <ProgressBar value={progress} label={progress === null ? t(`history.status.${h.status}`) : t("history.progressLabel", { percent: percent(progress) })} />}
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
              <p className="min-w-0 text-[12px] text-fg-2 tabular-nums">
                {h.status === "undoing" ? (
                  t("history.undoingHint")
                ) : h.status === "undone" ? (
                  h.conversations > 0 ? t("history.kept", { n: number(h.conversations) }) : t("history.undoneHint")
                ) : live && h.phase === "listing" && h.conversations === 0 ? (
                  t("history.listing", { n: number(h.total) })
                ) : (
                  <>
                    {counts(h)}
                    {live && h.reached && <span className="text-fg-4"> · {t("history.reached", { date: monthYear(h.reached) })}</span>}
                  </>
                )}
              </p>
              <div className="flex items-center gap-1.5 empty:hidden">
                {(h.status === "running" || h.status === "waiting") && (
                  <Button size="sm" icon={<Pause />} loading={pause.isPending} onClick={() => pause.mutate(true)}>
                    {t("history.pause")}
                  </Button>
                )}
                {(h.status === "paused" || h.status === "failed") && (
                  <Button size="sm" icon={<Play />} loading={pause.isPending} onClick={() => pause.mutate(false)}>
                    {h.status === "failed" ? t("history.retry") : t("history.resume")}
                  </Button>
                )}
                {live && h.status !== "undoing" && (
                  <Button size="sm" icon={<Square />} onClick={stop}>
                    {t("history.stop")}
                  </Button>
                )}
                {undoButton}
              </div>
            </div>
            {h.last_error && <p className="mono break-words text-[11.5px] text-fg-3">{h.status === "waiting" ? t("history.retrying", { error: h.last_error }) : h.last_error}</p>}
            {notes.map((n) => (
              <p key={n} className="text-[12px] leading-[18px] text-fg-3">
                {n}
              </p>
            ))}
          </div>
        </Row>
      )}

      {!live && !allDone && (
        <>
          {state.folders.length > 1 && (
            <Row label={t("history.folders")} description={t("history.foldersHint")}>
              <ul className="flex max-w-full flex-col gap-1.5" aria-label={t("history.folders")}>
                {state.folders.map((f) => {
                  const on = !without.includes(f);
                  const id = `older-folder-${f}`;
                  return (
                    <li key={f}>
                      <label htmlFor={id} className="flex cursor-pointer items-center gap-2 text-[12.5px]">
                        <Checkbox id={id} checked={on} disabled={on && folders.length === 1} onCheckedChange={(v) => setWithout((w) => (v ? w.filter((x) => x !== f) : [...w, f]))} />
                        <span className="mono min-w-0 truncate">{folderName(f)}</span>
                      </label>
                    </li>
                  );
                })}
              </ul>
            </Row>
          )}
          <Row label={h ? t("history.startAgain") : t("history.scope")} description={h ? t("history.startAgainHint") : t("history.scopeHint")} htmlFor="older-scope">
            <ScopeFields id="older-scope" scope={scope} day={day} onScope={setScope} onDay={setDay} />
            <Button
              size="sm"
              variant="primary"
              icon={<History />}
              disabled={since === undefined}
              loading={start.isPending}
              onClick={() => since !== undefined && start.mutate({ since, folders: folders.length < state.folders.length ? folders : [] })}
            >
              {t("history.start")}
            </Button>
          </Row>
        </>
      )}
    </Section>
  );
}

/** One line after connecting a mailbox that reads its inbox: its older email can come too. */
export function OlderEmailOffer({ mailboxId }: { mailboxId: string }) {
  const { t } = useTranslation("settingsChannels");
  const [scope, setScope] = useState<OlderScope>("1y");
  const [day, setDay] = useState("");
  const start = useStartOlderEmail(mailboxId);
  const since = olderSince(scope, day);
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-md border border-line px-3 py-2.5">
      {start.isSuccess ? (
        <p className="text-[12.5px] text-fg-2" role="status">
          {t("history.offerStarted")}
        </p>
      ) : (
        <>
          <p className="min-w-0 text-[12.5px] text-fg-2">{t("history.offer")}</p>
          <div className="flex flex-wrap items-center gap-2">
            <ScopeFields id="older-offer-scope" scope={scope} day={day} onScope={setScope} onDay={setDay} />
            <Button size="sm" disabled={since === undefined} loading={start.isPending} onClick={() => since !== undefined && start.mutate({ since })}>
              {t("history.start")}
            </Button>
          </div>
        </>
      )}
    </div>
  );
}
