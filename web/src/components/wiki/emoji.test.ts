import { describe, expect, it } from "vitest";
import { isOneEmoji } from "@/components/tickets/ViewIcon";
import { searchEmoji } from "./emoji";
import { loadEmoji, unicodeGroups, type EmojibaseEntry } from "./unicodeEmoji";

describe("searchEmoji", () => {
  const groups = [
    { emoji: [["🌭", "hot dog sausage", "hot dog"] as const, ["🦴", "bone dog", "bone"] as const] },
    { emoji: [["🐶", "dog face pet", "dog face"] as const, ["🐕", "dog pet", "dog"] as const, ["🐩", "poodle dog", "poodle"] as const, ["🐶", "puppy"] as const] },
  ];

  it("puts the emoji q names first, then those it partly names, then by keyword, then by prefix", () => {
    expect(searchEmoji("dog", groups)).toEqual(["🐕", "🌭", "🐶", "🦴", "🐩"]);
    expect(searchEmoji("do", groups)).toEqual(["🌭", "🦴", "🐶", "🐕", "🐩"]);
    expect(searchEmoji("dog f", groups)).toEqual(["🐶"]);
    expect(searchEmoji("  ", groups)).toEqual([]);
  });

  it("finds an emoji in two sets by either's words, and lists it once", () => {
    expect(searchEmoji("puppy", groups)).toEqual(["🐶"]);
    expect(searchEmoji("pet", groups)).toEqual(["🐶", "🐕"]);
  });
});

describe("unicodeGroups", () => {
  it("keeps Unicode's groups and order, drops components and lone letters, and searches by name and keywords", () => {
    const data: EmojibaseEntry[] = [
      { unicode: "🐕", label: "dog", tags: ["pet"], group: 3, order: 20 },
      { unicode: "😀", label: "grinning face", tags: ["face", "grin"], group: 0, order: 1 },
      { unicode: "🐶", label: "dog face", tags: ["dog", "face"], group: 3, order: 10 },
      { unicode: "🏻", label: "light skin tone", group: 2, order: 5 },
      { unicode: "🇦", label: "regional indicator A" },
      { unicode: "🇧🇪", label: "flag: Belgium", tags: ["BE"], group: 9, order: 30 },
    ];
    const g = unicodeGroups(data);
    expect(g.map((x) => x.id)).toEqual(["smileys", "people", "nature", "food", "travel", "activities", "objects", "symbols", "flags"]);
    expect(g.find((x) => x.id === "nature")!.emoji).toEqual([
      ["🐶", "dog face", "dog face"],
      ["🐕", "dog pet", "dog"],
    ]);
    expect(g.find((x) => x.id === "flags")!.emoji).toEqual([["🇧🇪", "flag belgium be", "flag: Belgium"]]);
    expect(g.flatMap((x) => x.emoji).map(([e]) => e)).toEqual(["😀", "🐶", "🐕", "🇧🇪"]);
  });
});

describe("the full set", () => {
  it("has every Unicode emoji, each one the API takes, found by its English words", async () => {
    const groups = await loadEmoji();
    const all = groups.flatMap((g) => g.emoji.map(([e]) => e));
    expect(all.length).toBeGreaterThan(1800);
    expect(new Set(all).size).toBe(all.length);
    expect(all.filter((e) => !isOneEmoji(e))).toEqual([]);
    expect(searchEmoji("flamingo", groups)).toEqual(["🦩"]);
    expect(searchEmoji("dog", groups)[0]).toBe("🐕");
    expect(searchEmoji("belgium", groups)).toEqual(["🇧🇪"]);
  });
});
