// Every emoji Unicode lists, in its groups and order, with Unicode's English name and
// keywords (CLDR) as search words. The data (emojibase-data) is a chunk of its own, fetched
// the first time a picker opens. Skin tones and the bare components (hair, tones, lone
// regional letters) are left out: a picked emoji is the default one.

export const UNICODE_GROUPS = ["smileys", "people", "nature", "food", "travel", "activities", "objects", "symbols", "flags"] as const;
export type UnicodeGroup = { id: (typeof UNICODE_GROUPS)[number]; emoji: [emoji: string, words: string, name: string][] };

/** One entry of emojibase-data's compact set, as far as the picker reads it. */
export type EmojibaseEntry = { unicode: string; label: string; tags?: string[]; group?: number; order?: number };

// emojibase's group numbers; 2 is the components.
const BY_NUMBER: (UnicodeGroup["id"] | null)[] = ["smileys", "people", null, "nature", "food", "travel", "activities", "objects", "symbols", "flags"];

export function unicodeGroups(data: EmojibaseEntry[]): UnicodeGroup[] {
  const groups = UNICODE_GROUPS.map((id): UnicodeGroup => ({ id, emoji: [] }));
  const sorted = [...data].sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
  for (const e of sorted) {
    const id = e.group === undefined ? null : BY_NUMBER[e.group];
    if (!id) continue;
    const words = new Set(`${e.label} ${(e.tags ?? []).join(" ")}`.toLowerCase().split(/[\s:,.()“”"!]+/).filter(Boolean));
    groups[UNICODE_GROUPS.indexOf(id)].emoji.push([e.unicode, [...words].join(" "), e.label]);
  }
  return groups;
}

let loaded: UnicodeGroup[] | null = null;
let loading: Promise<UnicodeGroup[]> | null = null;

/** Unicode's emoji once they are here, else null. */
export const loadedEmoji = () => loaded;

/** Fetches Unicode's emoji, once; a failure is tried again on the next call. */
export function loadEmoji(): Promise<UnicodeGroup[]> {
  loading ??= import("emojibase-data/en/compact.json").then(
    (m) => (loaded = unicodeGroups(m.default as EmojibaseEntry[])),
    (err: unknown) => {
      loading = null;
      throw err;
    },
  );
  return loading;
}
