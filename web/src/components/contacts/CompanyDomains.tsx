// A company's domains (contracts/api.md "Company domains"): the first is the primary, which the
// logo comes from, and the others sit beside it. Unlike a contact's addresses, they are saved
// with the rest of the form.

import { Plus, X } from "lucide-react";
import { useEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/input";
import { Popover } from "@/components/ui/popover";
import { Tooltip } from "@/components/ui/tooltip";
import type { Company } from "@/lib/api/types";
import { cn } from "@/lib/cn";

/** A company has at most this many, the primary included. */
const MAX_DOMAINS = 21;

/** What the rows hold as the API takes it: no blanks, no repeats. */
export const cleanDomains = (list: string[]) => [...new Set(list.map((d) => d.trim().toLowerCase()).filter(Boolean))];

/** The primary domain, with a quiet +2 that opens the others. */
export function CompanyDomains({ c, className, empty }: { c: Company; className?: string; empty?: ReactNode }) {
  const { t } = useTranslation("contacts");
  const others = c.domains.slice(1);
  return (
    <span className={cn("mono flex min-w-0 items-center gap-1.5", className)}>
      <span className="truncate">{c.domain || empty}</span>
      {others.length > 0 && (
        // Inside a list row's link: opening the others never opens the company.
        <span
          className="flex shrink-0"
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
          }}
        >
          <Popover
            className="max-w-72 p-1.5"
            trigger={
              <button
                type="button"
                aria-label={`+${others.length} ${t("domains.others")}`}
                className="relative rounded px-1 text-[10.5px] leading-5 text-fg-4 outline-none transition-colors hover:bg-hover hover:text-fg-2 focus-visible:shadow-[0_0_0_3px_var(--focus)] data-[state=open]:bg-hover data-[state=open]:text-fg-2 after:absolute after:-inset-1.5"
              >
                <span dir="ltr">+{others.length}</span>
              </button>
            }
          >
            <div className="label-caps px-2 pb-1 pt-0.5">{t("domains.others")}</div>
            <ul className="max-h-60 overflow-y-auto">
              {others.map((d) => (
                <li key={d} className="mono break-all px-2 py-1 text-xs text-fg-2">
                  {d}
                </li>
              ))}
            </ul>
          </Popover>
        </span>
      )}
    </span>
  );
}

/** The company form's list: one input a domain, the primary first, and always at least one row. */
export function CompanyDomainsField({ value, onChange }: { value: string[]; onChange: (next: string[]) => void }) {
  const { t } = useTranslation("contacts");
  const rows = value.length ? value : [""];
  const list = useRef<HTMLUListElement>(null);
  const focusRow = useRef<number | null>(null);
  useEffect(() => {
    if (focusRow.current === null) return;
    list.current?.querySelectorAll("input")[focusRow.current]?.focus();
    focusRow.current = null;
  });

  const write = (next: string[], focus: number) => {
    focusRow.current = focus;
    onChange(next);
  };
  // An empty row is used before another one is added.
  const add = () => {
    const blank = rows.findIndex((d) => !d.trim());
    if (blank >= 0) write([...rows], blank);
    else if (rows.length < MAX_DOMAINS) write([...rows, ""], rows.length);
  };
  const remove = (i: number) => write(rows.filter((_, x) => x !== i), Math.min(i, Math.max(rows.length - 2, 0)));
  const makePrimary = (i: number) => {
    const next = [...rows];
    [next[0], next[i]] = [next[i]!, next[0]!];
    write(next, 0);
  };

  return (
    <Field label={t("domains.label")} hint={t("domains.hint")}>
      {({ id, "aria-describedby": hint }) => (
        <div className="flex flex-col items-start gap-2">
          <ul ref={list} className="flex w-full flex-col divide-y divide-line-soft rounded-md border border-line">
            {rows.map((d, i) => (
              <li
                key={i}
                className="flex min-h-9 items-center gap-2 py-1 pe-1.5 transition-shadow duration-150 first:rounded-t-[5px] last:rounded-b-[5px] has-[input:focus]:shadow-[0_0_0_3px_var(--focus)]"
              >
                <input
                  id={i === 0 ? id : undefined}
                  aria-label={i === 0 ? undefined : `${t("field.domain")} ${i + 1}`}
                  aria-describedby={i === 0 ? hint : undefined}
                  dir="ltr"
                  inputMode="url"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  className="mono h-7 min-w-0 flex-1 bg-transparent ps-3 text-[12.5px] text-fg outline-none placeholder:text-fg-4"
                  placeholder="customer.com"
                  value={d}
                  onChange={(e) => onChange(rows.map((x, n) => (n === i ? e.target.value : x)))}
                  onKeyDown={(e) => {
                    // Enter goes on to the next domain here, and does not save the form.
                    if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      if (d.trim()) add();
                    }
                  }}
                />
                {i === 0 ? (
                  d.trim() && <span className="shrink-0 px-2 text-[11.5px] text-fg-3">{t("domains.primary")}</span>
                ) : (
                  <Button size="xs" variant="ghost" disabled={!d.trim()} onClick={() => makePrimary(i)}>
                    {t("domains.makePrimary")}
                  </Button>
                )}
                {(rows.length > 1 || d) && (
                  <Tooltip content={t("domains.remove")}>
                    <Button size="xs" variant="ghost" square aria-label={d.trim() ? t("domains.removeLabel", { domain: d.trim() }) : t("domains.remove")} onClick={() => remove(i)}>
                      <X />
                    </Button>
                  </Tooltip>
                )}
              </li>
            ))}
          </ul>
          <Button icon={<Plus />} disabled={rows.length >= MAX_DOMAINS} onClick={add}>
            {t("domains.add")}
          </Button>
        </div>
      )}
    </Field>
  );
}
