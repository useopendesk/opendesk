// A contact's phone numbers (contracts/api.md "Contact phones"): phone is the primary, and the
// others sit beside it. A call or a WhatsApp message from any of them lands on the contact. They
// are saved with the rest of the form.

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "@/lib/api/endpoints";
import type { Contact } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { phoneKey } from "@/lib/phone";
import { qk } from "@/lib/queries";
import { useDebounced } from "./hooks";
import { PhoneNumber, telHref } from "./PhoneNumber";
import { MoreValues, ValueListField } from "./ValueList";

/** A contact has at most this many, the primary included. */
const MAX_PHONES = 21;

/** Every number of a contact, the primary first. */
export const phonesOf = (c: Pick<Contact, "phone" | "phones">) => (c.phone ? [c.phone, ...c.phones] : c.phones);

/** What the rows hold as the API takes it: no blanks, and a number once however it is written. */
export function cleanPhones(list: string[]): string[] {
  const seen = new Set<string>();
  return list.map((p) => p.trim()).filter((p) => p && !seen.has(phoneKey(p)) && seen.add(phoneKey(p)));
}

/** The primary number in a list row, with a quiet +2 that opens the others; each of them calls. */
export function ContactPhones({ c, className }: { c: Contact; className?: string }) {
  const { t } = useTranslation("contacts");
  if (!c.phone) return <span className="text-fg-4">–</span>;
  return (
    <span className={cn("flex min-w-0 items-center gap-1.5", className)}>
      <span className="truncate">
        <PhoneNumber phone={c.phone} inLink />
      </span>
      <MoreValues label={t("phones.others")} values={c.phones} render={(p) => <PhoneNumber phone={p} />} />
    </span>
  );
}

/** The contact form's list of numbers. */
export function ContactPhonesField({ contactId, value, onChange }: { contactId: string; value: string[]; onChange: (next: string[]) => void }) {
  const { t } = useTranslation("contacts");
  return (
    <ValueListField
      value={value}
      onChange={onChange}
      max={MAX_PHONES}
      input={{ type: "tel", maxLength: 50, placeholder: "+44 20 7946 0000" }}
      note={(p) => <AlsoOn contactId={contactId} phone={p} />}
      text={{
        label: t("phones.label"),
        hint: t("phones.hint"),
        item: t("field.phone"),
        add: t("phones.add"),
        primary: t("phones.primary"),
        makePrimary: t("phones.makePrimary"),
        remove: t("phones.remove"),
        removeLabel: (phone) => t("phones.removeLabel", { phone }),
      }}
    />
  );
}

/** Says who else has a number: people may share one, and its calls go to whoever was updated last. */
function AlsoOn({ contactId, phone }: { contactId: string; phone: string }) {
  const { t } = useTranslation("contacts");
  const number = useDebounced(phone.trim(), 400);
  const key = phoneKey(number);
  const enough = !!telHref(number) && key.length >= 6;
  const { data } = useQuery({
    queryKey: qk.of("contacts", "number", key),
    queryFn: () => api.contacts.search({ q: number, limit: 20 }),
    enabled: enough,
    staleTime: 30_000,
  });
  const others = enough ? (data?.data ?? []).filter((c) => c.id !== contactId && phonesOf(c).some((p) => phoneKey(p) === key)) : [];
  const first = others[0];
  if (!first) return null;
  return (
    <p className="pb-1 pe-3 ps-3 text-[11.5px] leading-4 text-fg-3" data-ph-mask>
      {t("phones.alsoOn", { name: (first.name || first.email || t("unnamedContact")) + (others.length > 1 ? ` +${others.length - 1}` : "") })}
    </p>
  );
}
