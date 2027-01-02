// A company's domains (contracts/api.md "Company domains"): the first is the primary, which the
// logo comes from, and the others sit beside it. Unlike a contact's addresses, they are saved
// with the rest of the form.

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Company } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { MoreValues, ValueListField } from "./ValueList";

/** A company has at most this many, the primary included. */
const MAX_DOMAINS = 21;

/** What the rows hold as the API takes it: no blanks, no repeats. */
export const cleanDomains = (list: string[]) => [...new Set(list.map((d) => d.trim().toLowerCase()).filter(Boolean))];

/** The primary domain, with a quiet +2 that opens the others. */
export function CompanyDomains({ c, className, empty }: { c: Company; className?: string; empty?: ReactNode }) {
  const { t } = useTranslation("contacts");
  return (
    <span className={cn("mono flex min-w-0 items-center gap-1.5", className)}>
      <span className="truncate">{c.domain || empty}</span>
      <MoreValues label={t("domains.others")} values={c.domains.slice(1)} />
    </span>
  );
}

/** The company form's list of domains. */
export function CompanyDomainsField({ value, onChange }: { value: string[]; onChange: (next: string[]) => void }) {
  const { t } = useTranslation("contacts");
  return (
    <ValueListField
      value={value}
      onChange={onChange}
      max={MAX_DOMAINS}
      input={{ inputMode: "url", placeholder: "customer.com" }}
      text={{
        label: t("domains.label"),
        hint: t("domains.hint"),
        item: t("field.domain"),
        add: t("domains.add"),
        primary: t("domains.primary"),
        makePrimary: t("domains.makePrimary"),
        remove: t("domains.remove"),
        removeLabel: (domain) => t("domains.removeLabel", { domain }),
      }}
    />
  );
}
