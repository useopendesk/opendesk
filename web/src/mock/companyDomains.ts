// A company's domains as the server keeps them (contracts/api.md "Company domains").

import type { Company, CompanyRef } from "@/lib/api/types";
import type { WsData } from "./db";
import { HttpError, invalid } from "./router";

/** Email providers anyone can sign up to (internal/domain/public_mail.go). */
export const PUBLIC_MAIL = new Set(["gmail.com", "googlemail.com", "outlook.com", "hotmail.com", "live.com", "msn.com", "yahoo.com", "ymail.com", "icloud.com", "me.com", "mac.com", "aol.com", "proton.me", "protonmail.com", "pm.me", "gmx.com", "gmx.net", "mail.com", "yandex.com", "yandex.ru", "zoho.com", "fastmail.com"]);

const clean = (v: unknown) =>
  String(v ?? "")
    .trim()
    .toLowerCase()
    .replace(/^https?:\/\//, "")
    .replace(/^www\./, "")
    .replace(/\/$/, "");

/** Applies a write's domain and domains to the company. */
export function writeDomains(ws: WsData, c: Company, body: Record<string, unknown>) {
  const primary = clean(body.domain);
  let next = [...c.domains];
  if (Array.isArray(body.domains)) {
    next = [...new Set(body.domains.map(clean).filter(Boolean))];
    if ("domain" in body && primary !== (next[0] ?? "")) throw invalid("domain must be the first of domains, or leave one of them out");
  } else if (!("domain" in body)) return;
  else if (!primary) next.shift();
  else {
    const at = next.indexOf(primary);
    if (at > 0) next[at] = next[0]!;
    next[0] = primary;
  }
  for (const d of next) {
    if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(d)) throw invalid(`domains must be domain names like example.com, and "${d}" is not one`);
    if (PUBLIC_MAIL.has(d) && !c.domains.includes(d)) throw invalid(`${d} is a public email provider, so it can't be a company's domain`);
    if (ws.companies.some((x) => x.id !== c.id && x.domains.includes(d))) throw new HttpError(409, "conflict", `A company with the domain ${d} already exists.`);
  }
  if (next.length > 21) throw invalid("a company can have at most 20 domains beside its primary one");
  c.domains = next;
  c.domain = next[0] ?? "";
}

/** The company a new contact with this address joins when nobody said which. */
export function companyForEmail(ws: WsData, email: string | null): CompanyRef | null {
  const domain = email?.split("@").pop()?.toLowerCase() ?? "";
  const co = domain && !PUBLIC_MAIL.has(domain) ? ws.companies.find((c) => c.domains.includes(domain)) : undefined;
  return co ? { id: co.id, name: co.name, domain: co.domain, avatar_url: co.avatar_url } : null;
}
