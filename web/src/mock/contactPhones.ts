// A contact's phone numbers as the server keeps them (contracts/api.md "Contact phones").

import type { Contact } from "@/lib/api/types";
import { phoneKey } from "@/lib/phone";
import { invalid } from "./router";

const has = (list: string[], phone: string) => list.some((p) => phoneKey(p) === phoneKey(phone));
const texts = (v: unknown) => (Array.isArray(v) ? v.map((p) => String(p).trim()) : []);

/** Applies a write's phone, phones, add_phones and remove_phones to the contact. */
export function writePhones(c: Pick<Contact, "phone" | "phones">, body: Record<string, unknown>) {
  let primary = c.phone;
  let others = [...c.phones];
  if ("phone" in body) {
    primary = String(body.phone ?? "").trim();
    // One of the others swaps places with the primary.
    if (primary && c.phone && phoneKey(primary) !== phoneKey(c.phone)) others = others.map((p) => (phoneKey(p) === phoneKey(primary) ? c.phone : p));
  }
  const add = texts(body.add_phones);
  if (Array.isArray(body.phones)) {
    others = [];
    add.unshift(...texts(body.phones));
  }
  const gone = texts(body.remove_phones);
  others = others.filter((p) => !has(gone, p));
  if (has(gone, primary)) primary = "";
  primary ||= others.shift() ?? "";
  for (const phone of add) {
    if (phone.replace(/\D/g, "").length < 3) throw invalid("phone is not a phone number");
    if (has([primary, ...others], phone)) continue;
    if (!primary) primary = phone;
    else others.push(phone);
  }
  if (others.length > 20) throw invalid("a contact can have at most 20 extra phone numbers");
  c.phone = primary;
  c.phones = others;
}

/** Whether a search finds the contact by one of its numbers, however it is written. */
export function phoneMatches(c: Pick<Contact, "phone" | "phones">, q: string): boolean {
  if (!q || /[^\d\s+().\-/]/.test(q)) return false;
  const typed = q.replace(/\(0\)/g, "").replace(/\D/g, "");
  const bare = typed.replace(/^0+/, "");
  const digits = bare.length >= 5 ? bare : typed;
  return digits.length >= 4 && [c.phone, ...c.phones].some((p) => phoneKey(p).includes(digits));
}
