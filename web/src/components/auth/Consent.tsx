// The approval page every request for access shares: apps that sign in with OAuth
// (/oauth/consent) and AI agents that ask for a key (/connect). Who asks is on the left
// over the painting, what they get and the decision on the right.

import { Outlet } from "@tanstack/react-router";
import { motion, useReducedMotion } from "motion/react";
import { Archive, Check, FilePen, Minus, Send, ShieldAlert } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { AgentMark } from "@/components/aiClients/AgentLogos";
import { MEADOW } from "@/components/auth/PaintingPanel";
import { Lockup, Mark } from "@/components/brand";
import { Checkbox } from "@/components/ui/checkbox";
import { Select } from "@/components/ui/select";
import type { ConnectableMailAccount } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { springs } from "@/lib/motion";
import { tone } from "@/lib/tones";

/** The page around the card. In the desktop app the strip above is the title bar. */
export function ConsentLayout() {
  return (
    <div className="flex min-h-dvh flex-col bg-frame">
      <header aria-hidden className="window-drag hidden h-10 shrink-0 desktop:block" />
      <main className="flex flex-1 items-start justify-center px-3.5 py-5 sm:items-center sm:p-8">
        <Outlet />
      </main>
    </div>
  );
}

/** Two panes on wide screens, one column on a phone. */
export function ConsentCard({ identity, children }: { identity: ReactNode; children: ReactNode }) {
  return (
    <article className="grid w-full max-w-[460px] animate-rise-in overflow-clip rounded-2xl border border-line bg-surface shadow-float motion-reduce:animate-none md:max-w-[880px] md:grid-cols-[38%_minmax(0,1fr)]">
      {identity}
      <div className="flex min-w-0 flex-col gap-5 px-5 pt-5 pb-6 sm:px-8 sm:py-8">{children}</div>
    </article>
  );
}

/** Who asks: their mark beside ours, the question, and where the request came from. */
export function ConsentIdentity({ name, title, children }: { name: string; title: string; children?: ReactNode }) {
  const { t: a } = useTranslation("auth");
  return (
    <header className="relative isolate min-w-0 overflow-hidden border-b border-line-soft bg-sunken px-5 pt-5 pb-6 sm:px-8 sm:pt-8 md:border-e md:border-b-0 md:pb-60">
      <a href="/" aria-label={a("opendeskHome")} className="-m-1 inline-block rounded-md p-1 text-fg outline-none focus-visible:shadow-[0_0_0_3px_var(--focus)]">
        <Lockup className="h-4" />
      </a>
      <div aria-hidden className="mt-6 flex items-center md:mt-12">
        <AgentMark name={name} size="lg" className="shadow-[inset_0_0_0_1px_rgb(0_0_0/0.09),var(--shadow-xs)]" />
        <span className="mx-2 flex gap-1">
          {[0, 1, 2].map((i) => (
            <span key={i} className="size-1 animate-pulse-soft rounded-full bg-fg-4 motion-reduce:animate-none" style={{ animationDelay: `${i * 220}ms` }} />
          ))}
        </span>
        <span className="grid size-12 place-items-center rounded-xl bg-inverse text-inverse-fg">
          <Mark className="size-6" />
        </span>
      </div>
      <h1 className="mt-5 text-balance text-[24px] font-semibold leading-[29px] tracking-[-0.035em] text-fg [overflow-wrap:anywhere] md:text-[27px] md:leading-[32px]">{title}</h1>
      {children && <div className="mt-2.5 text-[13px] leading-5 text-fg-3 [overflow-wrap:anywhere]">{children}</div>}
      <div
        aria-hidden
        className="absolute inset-x-0 bottom-0 -z-10 hidden h-[54%] bg-cover bg-[72%_100%] [mask-image:linear-gradient(to_top,black_45%,transparent)] md:block dark:brightness-[0.7] dark:saturate-[0.9]"
        style={{ backgroundImage: `url(${MEADOW})` }}
      />
    </header>
  );
}

/** What nobody but the reader can check. */
export function ConsentWarning({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className={cn("flex gap-2.5 rounded-lg border px-3 py-2.5 text-[12.5px] leading-[19px] text-fg-2", tone.amber.soft, tone.amber.line)}>
      <ShieldAlert aria-hidden className={cn("mt-0.5 size-4 shrink-0", tone.amber.text)} />
      <div className="min-w-0">
        <p className="font-medium text-fg">{title}</p>
        <p>{children}</p>
      </div>
    </div>
  );
}

export function WorkspacePicker({ value, workspaces, onChange }: { value: string | undefined; workspaces: { id: string; name: string }[]; onChange: (id: string) => void }) {
  const { t } = useTranslation("aiSetup");
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-[12.5px] font-medium text-fg" id={id}>
        {t("consent.workspace")}
      </span>
      {workspaces.length > 1 ? (
        <Select aria-label={t("consent.workspace")} className="h-9" value={value} onChange={onChange} options={workspaces.map((w) => ({ value: w.id, label: w.name }))} />
      ) : (
        <div className="flex h-9 items-center rounded-md border border-line bg-sunken px-2.5 text-[13px] text-fg" aria-labelledby={id}>
          <span className="truncate">{workspaces[0]?.name}</span>
        </div>
      )}
    </div>
  );
}

const MAIL_SCOPES = [
  { scope: "collab:draft", icon: FilePen, text: "consent.mail.draft" },
  { scope: "collab:organize", icon: Archive, text: "consent.mail.organize" },
  { scope: "collab:send", icon: Send, text: "consent.mail.send" },
] as const;

const isMailScope = (s: string) => MAIL_SCOPES.some((m) => m.scope === s);

/** The mail accounts picked for the client: none until the person ticks one, and none kept from another workspace. */
export function useMailPick(asked: string[], workspace: { id: string; mail_accounts: ConnectableMailAccount[] } | undefined) {
  const [pick, setPick] = useState<{ wid?: string; ids: string[] }>({ ids: [] });
  const accounts = asked.some(isMailScope) ? (workspace?.mail_accounts ?? []) : [];
  const ids = pick.wid === workspace?.id ? pick.ids : [];
  return {
    accounts,
    ids,
    set: (next: string[]) => setPick({ wid: workspace?.id, ids: next }),
    /** Mail is all this client can get here, so it needs an account. */
    required: accounts.length > 0 && asked.every(isMailScope),
  };
}

/** The person's mail accounts, each off until they tick it, and what the client may do in those they do. */
export function MailPicker({ name, asked, mail }: { name: string; asked: string[]; mail: ReturnType<typeof useMailPick> }) {
  const { t } = useTranslation("aiSetup");
  const id = useId();
  const { accounts, ids, set } = mail;
  if (!accounts.length) return null;
  const all = ids.length === accounts.length;
  return (
    <section className="flex flex-col gap-1.5" aria-labelledby={id}>
      <div className="flex items-baseline justify-between gap-3">
        <h2 id={id} className="text-[12.5px] font-medium text-fg">
          {t("consent.mail.title")}
        </h2>
        {accounts.length > 1 && (
          <button
            type="button"
            className="shrink-0 rounded-sm text-[12px] text-fg-3 outline-none hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)]"
            onClick={() => set(all ? [] : accounts.map((a) => a.id))}
          >
            {t(all ? "consent.mail.none" : "consent.mail.all")}
          </button>
        )}
      </div>
      <p className="text-[12px] leading-[18px] text-fg-3">{t("consent.mail.hint", { name })}</p>
      <div className="overflow-hidden rounded-lg border border-line">
        <ul className="max-h-[228px] overflow-y-auto">
          {accounts.map((a) => (
            <li key={a.id} className="border-b border-line-soft last:border-0">
              <label className="flex cursor-pointer items-center gap-2.5 px-3 py-2 transition-colors hover:bg-hover">
                <Checkbox checked={ids.includes(a.id)} onCheckedChange={(on) => set(on ? [...ids, a.id] : ids.filter((x) => x !== a.id))} />
                <span dir="ltr" className="min-w-0 flex-1 truncate text-start text-[12.5px] text-fg">
                  {a.email}
                </span>
                <span className="shrink-0 text-[11.5px] text-fg-4">{t(a.shared ? "consent.mail.shared" : "consent.mail.private")}</span>
              </label>
            </li>
          ))}
        </ul>
        <ul className="flex flex-col gap-1.5 border-t border-line bg-sunken px-3 py-2.5" aria-label={t("consent.mail.access")}>
          {MAIL_SCOPES.filter((m) => asked.includes(m.scope)).map(({ scope, icon: Icon, text }) => (
            <li key={scope} data-scope={scope} className={cn("flex items-start gap-2.5 text-[12px] leading-[17px] transition-colors", ids.length ? "text-fg-2" : "text-fg-4")}>
              <Icon aria-hidden className="mt-0.5 size-3.5 shrink-0" />
              <span>{t(text)}</span>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}

/** What is asked for, in words. Anything the person's role can't give is marked. Mail is MailPicker's. */
export function ScopeList({ scopes, granted }: { scopes: string[]; granted: ReadonlySet<string> }) {
  const { t } = useTranslation("aiSetup");
  const reduce = useReducedMotion();
  const listed = scopes.filter((s) => !isMailScope(s));
  if (!listed.length) return null;
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-[12.5px] font-medium text-fg">{t("consent.access")}</span>
      <ul className="overflow-hidden rounded-lg border border-line" aria-label={t("consent.access")}>
        {listed.map((s, i) => {
          const on = granted.has(s);
          return (
            <motion.li
              key={s}
              className="flex items-start gap-2.5 border-b border-line-soft px-3 py-2 last:border-0"
              initial={reduce ? false : { opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              transition={reduce ? { duration: 0 } : { ...springs.row, delay: i * 0.03 }}
              data-scope={s}
              data-granted={on || undefined}
            >
              <span className={cn("mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full", on ? "bg-tone-green-solid text-white" : "bg-hover text-fg-4")} aria-hidden>
                {on ? <Check className="size-2.5" strokeWidth={3} /> : <Minus className="size-2.5" strokeWidth={3} />}
              </span>
              <span className="min-w-0 flex-1">
                <span className={cn("block text-[12.5px]", on ? "text-fg" : "text-fg-3")}>{t(`scopes.${s}` as "scopes.tickets:read", { defaultValue: s, nsSeparator: false })}</span>
                {!on && <span className="block text-[11.5px] text-fg-4">{t("consent.notIncluded")}</span>}
              </span>
              <span className="mono shrink-0 pt-px text-[10.5px] text-fg-4 max-[420px]:hidden">{s}</span>
            </motion.li>
          );
        })}
      </ul>
    </div>
  );
}

/** The small card for everything that is not the request itself: loading, ended, answered. */
export function ConsentStatus({ mark, title, body, children }: { mark?: ReactNode; title: string; body?: ReactNode; children?: ReactNode }) {
  return (
    <div role="status" className="w-full max-w-[420px] animate-rise-in rounded-2xl border border-line bg-surface px-6 py-8 text-center shadow-float motion-reduce:animate-none sm:px-9 sm:py-10">
      <div className="mb-5 flex justify-center">{mark ?? <Mark className="size-9 text-fg" />}</div>
      <h1 className="text-balance text-[21px] font-semibold leading-[27px] tracking-[-0.03em] text-fg [overflow-wrap:anywhere]">{title}</h1>
      {body && <p className="mt-2 text-balance text-[13px] leading-5 text-fg-3">{body}</p>}
      {children && <div className="mt-6 flex flex-col gap-2 text-start">{children}</div>}
    </div>
  );
}
