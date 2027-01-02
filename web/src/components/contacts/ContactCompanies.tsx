// The companies a contact belongs to (contracts/api.md "Contact companies"): company is the
// primary, the one their tickets and templates use, and the others sit beside it. Clearing the
// primary leaves a contact without one until someone picks the next. They are saved with the rest
// of the form.

import { Link } from "@tanstack/react-router";
import { Plus, X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/input";
import { Tooltip } from "@/components/ui/tooltip";
import type { CompanyRef, Contact } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { CompanyGlyph } from "./bits";
import { CompanyPicker } from "./CompanyPicker";
import { MoreValues } from "./ValueList";

/** A contact has at most this many, the primary included. */
const MAX_COMPANIES = 21;

export type Companies = { primary: CompanyRef | null; others: CompanyRef[] };

/** Every company of a contact, the primary first. */
export const companiesOf = (c: Pick<Contact, "company" | "companies">): CompanyRef[] => (c.company ? [c.company, ...c.companies] : c.companies);

function CompanyLink({ co, className }: { co: CompanyRef; className?: string }) {
  return (
    <Link
      to="/companies/{-$companyId}"
      params={{ companyId: co.id }}
      search={{ q: undefined }}
      className={cn("flex min-w-0 items-center gap-1.5 rounded-sm outline-none hover:text-fg focus-visible:shadow-[0_0_0_2px_var(--focus)]", className)}
    >
      <CompanyGlyph name={co.name} src={co.avatar_url} size="xs" />
      <span className="truncate">{co.name}</span>
    </Link>
  );
}

function More({ companies }: { companies: CompanyRef[] }) {
  const { t } = useTranslation("contacts");
  return (
    <MoreValues
      plain
      label={t("companies.others")}
      values={companies.map((co) => co.id)}
      render={(id) => <CompanyLink co={companies.find((co) => co.id === id)!} className="py-0.5" />}
    />
  );
}

/** The first company in a list row, with a quiet +2 that opens the others. */
export function ContactCompanies({ c }: { c: Contact }) {
  const [first, ...rest] = companiesOf(c);
  if (!first) return <span className="text-fg-4">–</span>;
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className="flex min-w-0 items-center gap-2">
        <CompanyGlyph name={first.name} src={first.avatar_url} size="xs" />
        <span className="truncate text-fg-2">{first.name}</span>
      </span>
      <More companies={rest} />
    </span>
  );
}

/** Links to a contact's companies: the first ones, and a +2 for the rest. */
export function ContactCompanyLinks({ c, shown = 3, className }: { c: Contact; shown?: number; className?: string }) {
  const all = companiesOf(c);
  return (
    <>
      {all.slice(0, shown).map((co, i) => {
        const link = <CompanyLink key={co.id} co={co} className={className} />;
        const last = i === shown - 1 && all.length > shown;
        return last ? (
          <span key={co.id} className="flex min-w-0 items-center gap-1.5">
            {link}
            <More companies={all.slice(shown)} />
          </span>
        ) : (
          link
        );
      })}
    </>
  );
}

/** The contact form's list of companies. */
export function ContactCompaniesField({ value, onChange }: { value: Companies; onChange: (next: Companies) => void }) {
  const { t } = useTranslation("contacts");
  const { primary, others } = value;
  const rows = primary ? [primary, ...others] : others;
  const add = (co: CompanyRef) => onChange(rows.length ? { primary, others: [...others, co] } : { primary: co, others });
  const remove = (co: CompanyRef) => onChange({ primary: primary?.id === co.id ? null : primary, others: others.filter((o) => o.id !== co.id) });
  // The one before it takes its place in the list, so neither is lost.
  const makePrimary = (co: CompanyRef) =>
    onChange({ primary: co, others: primary ? others.map((o) => (o.id === co.id ? primary : o)) : others.filter((o) => o.id !== co.id) });

  return (
    <Field label={t("companies.label")} hint={rows.length > 1 ? t(primary ? "companies.hint" : "companies.hintNone") : undefined}>
      {({ id, "aria-describedby": hint }) => (
        <div id={id} role="group" aria-label={t("companies.label")} aria-describedby={hint} className="flex flex-col items-start gap-2">
          {rows.length > 0 && (
            <ul className="flex w-full flex-col divide-y divide-line-soft rounded-md border border-line">
              {rows.map((co) => (
                <li key={co.id} className="flex min-h-9 items-center gap-2 pe-1.5 ps-2.5">
                  <CompanyGlyph name={co.name} src={co.avatar_url} size="xs" />
                  <span className="min-w-0 flex-1 truncate text-sm">
                    {co.name}
                    {co.domain && <span className="mono ms-2 text-[11.5px] text-fg-4">{co.domain}</span>}
                  </span>
                  {co.id === primary?.id ? (
                    <span className="shrink-0 px-2 text-[11.5px] text-fg-3">{t("companies.primary")}</span>
                  ) : (
                    <Button size="xs" variant="ghost" onClick={() => makePrimary(co)}>
                      {t("companies.makePrimary")}
                    </Button>
                  )}
                  <Tooltip content={t("companies.remove")}>
                    <Button size="xs" variant="ghost" square aria-label={t("companies.removeLabel", { company: co.name })} onClick={() => remove(co)}>
                      <X />
                    </Button>
                  </Tooltip>
                </li>
              ))}
            </ul>
          )}
          <CompanyPicker
            value={null}
            without={rows}
            onChange={(co) => co && add(co)}
            trigger={
              <Button icon={<Plus />} disabled={rows.length >= MAX_COMPANIES}>
                {t("companies.add")}
              </Button>
            }
          />
        </div>
      )}
    </Field>
  );
}
