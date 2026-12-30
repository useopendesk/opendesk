// What an AI answer came from, on the ticket's timeline: the articles and pages it cited, the
// procedures it read and the connected tools it called (contracts/agent.md "Output and posting").

import { Link } from "@tanstack/react-router";
import { BookOpen, FileText, Globe, ListChecks, MessageSquareQuote, Wrench } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/cn";
import { tone } from "@/lib/tones";

type Kind = "article" | "page" | "file" | "snippet" | "procedure" | "tool";
export type Used = { kind: Kind; id: string; name: string; url?: string; calls: number; failed: number };

const ICON: Record<Kind, typeof Globe> = { article: BookOpen, page: Globe, file: FileText, snippet: MessageSquareQuote, procedure: ListChecks, tool: Wrench };

const records = (v: unknown) => (Array.isArray(v) ? v : []).filter((x): x is Record<string, unknown> => !!x && typeof x === "object");
const text = (v: unknown) => (typeof v === "string" ? v : "");
const count = (v: unknown) => (typeof v === "number" ? v : 0);

/** An activity's data in the order the line names it, each thing once. A procedure run lists its own steps, so its reply names none. */
export function answeredUsing(d: Record<string, unknown>): Used[] {
  if (d.via === "procedure") return [];
  const all: Used[] = [
    ...records(d.sources).map((s) => {
      const kind = text(s.kind);
      const url = text(s.url);
      return { kind: kind === "page" || kind === "file" || kind === "snippet" ? kind : "article", id: text(s.id), name: text(s.title), url: /^https?:\/\//i.test(url) ? url : undefined, calls: 1, failed: 0 } satisfies Used;
    }),
    ...records(d.procedures).map((p) => ({ kind: "procedure", id: text(p.id), name: text(p.name), calls: 1, failed: 0 }) satisfies Used),
    ...tools(d),
  ];
  return all.filter((u, i) => u.name && all.findIndex((o) => o.kind === u.kind && o.id === u.id) === i);
}

function tools(d: Record<string, unknown>): Used[] {
  if (Array.isArray(d.tool_use))
    return records(d.tool_use).map((u) => {
      const name = [text(u.server), text(u.name)].filter(Boolean).join(": ");
      return { kind: "tool", id: name, name, calls: count(u.calls), failed: count(u.failed) };
    });
  // Older answers kept only the name of each call.
  const names = (Array.isArray(d.tools) ? d.tools : []).map(text);
  return [...new Set(names)].map((name) => ({ kind: "tool", id: name, name, calls: names.filter((n) => n === name).length, failed: 0 }));
}

export function AnsweredUsing({ data }: { data: Record<string, unknown> }) {
  const used = answeredUsing(data);
  if (!used.length) return null;
  return (
    <ul className="flex min-w-0 flex-wrap items-center gap-1">
      {used.map((u) => (
        <li key={u.kind + u.id} className="flex min-w-0 max-w-full">
          <Chip used={u} />
        </li>
      ))}
    </ul>
  );
}

function Chip({ used: u }: { used: Used }) {
  const { t } = useTranslation("inbox");
  const Icon = ICON[u.kind];
  const box = cn("flex h-5 min-w-0 max-w-[260px] items-center gap-1 rounded-sm border px-1.5 text-[11.5px]", u.failed ? cn(tone.amber.soft, tone.amber.line, tone.amber.text) : "border-line bg-surface text-fg-2");
  const link = cn(box, "outline-none transition-colors hover:border-line-strong hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)]");
  const inside = (
    <>
      <Icon aria-hidden className={cn("size-3 shrink-0", !u.failed && "text-fg-4")} />
      <span className="truncate" title={u.name}>
        {u.name}
      </span>
      {u.failed > 0 ? (
        <span className="shrink-0">· {u.failed < u.calls ? t("activity.toolSomeFailed", { failed: u.failed, calls: u.calls }) : t("activity.toolFailed")}</span>
      ) : (
        u.calls > 1 && <span className="shrink-0 text-fg-4">×{u.calls}</span>
      )}
    </>
  );
  if (u.kind === "article" && u.id)
    return (
      <Link to="/kb/articles/$articleId" params={{ articleId: u.id }} search={{ collection: undefined }} className={link}>
        {inside}
      </Link>
    );
  if (u.url)
    return (
      <a href={u.url} target="_blank" rel="noopener noreferrer" className={link}>
        {inside}
      </a>
    );
  return <span className={box}>{inside}</span>;
}
