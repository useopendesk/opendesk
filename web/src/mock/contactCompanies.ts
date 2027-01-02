// A contact's companies as the server keeps them (contracts/api.md "Contact companies"): company is
// the primary and companies the others. Clearing the primary never makes another one the primary.

import type { Company, CompanyRef, Contact } from "@/lib/api/types";
import type { WsData } from "./db";
import { invalid } from "./router";

type InCompanies = Pick<Contact, "company" | "companies">;

export const companyRef = (co: Company): CompanyRef => ({ id: co.id, name: co.name, domain: co.domain, avatar_url: co.avatar_url });

/** Every company of a contact, the primary first. */
export const companiesOf = (c: InCompanies): CompanyRef[] => (c.company ? [c.company, ...c.companies] : c.companies);

/** Whether a list filtered by company keeps the contact: any of theirs, or "none" for people without one. */
export const inCompany = (c: InCompanies, filter: unknown) => !filter || (filter === "none" ? companiesOf(c).length === 0 : companiesOf(c).some((co) => co.id === filter));

/** Sets the primary; one of the others swaps places with it. */
export function setPrimary(c: InCompanies, co: CompanyRef | null) {
  const before = c.company;
  if (co && before?.id !== co.id) c.companies = c.companies.flatMap((o) => (o.id !== co.id ? [o] : before ? [before] : []));
  c.company = co;
}

/** Applies a write's company_id, company_ids, add_company_ids and remove_company_ids to the contact. */
export function writeCompanies(ws: WsData, c: InCompanies, body: Record<string, unknown>) {
  const refs = (v: unknown) =>
    (Array.isArray(v) ? v : []).map((id) => {
      const co = ws.companies.find((x) => x.id === id);
      if (!co) throw invalid("Unknown company");
      return companyRef(co);
    });
  const others = Array.isArray(body.company_ids) ? refs(body.company_ids) : null;
  const add = refs(body.add_company_ids);
  const gone = new Set(refs(body.remove_company_ids).map((co) => co.id));
  const named = "company_id" in body;
  if (named) setPrimary(c, body.company_id ? refs([body.company_id])[0]! : null);
  if (others) c.companies = others.filter((co, i) => co.id !== c.company?.id && others.findIndex((o) => o.id === co.id) === i);
  leaveCompanies(c, gone);
  for (const co of add) {
    if (companiesOf(c).some((x) => x.id === co.id)) continue;
    if (!named && companiesOf(c).length === 0) c.company = co;
    else c.companies = [...c.companies, co];
  }
  if (c.companies.length > 20) throw invalid("a contact can have at most 20 companies beside its primary one");
}

/** Takes the contact out of companies, the primary too. */
export function leaveCompanies(c: InCompanies, gone: Set<string>) {
  if (c.company && gone.has(c.company.id)) c.company = null;
  c.companies = c.companies.filter((co) => !gone.has(co.id));
}

/** Brings a company's new name, domain or logo to the contacts in it. */
export function syncCompany(ws: WsData, co: Company) {
  for (const c of ws.contacts) {
    if (c.company?.id === co.id) c.company = companyRef(co);
    c.companies = c.companies.map((o) => (o.id === co.id ? companyRef(co) : o));
  }
}
