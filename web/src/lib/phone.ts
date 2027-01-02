/** What makes two written numbers the same one, as the server tells (phone_key, migration 000829). */
export function phoneKey(raw: string): string {
  return raw.replace(/\(0\)/g, "").replace(/\D/g, "").replace(/^00/, "") || raw.trim().toLowerCase();
}
