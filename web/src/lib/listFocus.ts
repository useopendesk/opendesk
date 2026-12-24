/** Where a list's keyboard is: a row (line null), or one of the lines expanded under it. */
export type ListFocus = { idx: number; line: string | null };

/**
 * One step down (1) or up (-1) through a list, into and out of the lines expanded under its rows:
 * down from a row goes to its first line, up from a row to the last line of the row above.
 * `linesAt` gives a row's lines, empty while it is folded. At either end the focus stays.
 */
export function stepFocus(focus: ListFocus, d: 1 | -1, count: number, linesAt: (idx: number) => readonly { key: string }[]): ListFocus {
  const lines = linesAt(focus.idx);
  const at = focus.line ? lines.findIndex((e) => e.key === focus.line) : -1;
  if (d === 1 && at < lines.length - 1) return { idx: focus.idx, line: lines[at + 1].key };
  if (d === -1 && at > 0) return { idx: focus.idx, line: lines[at - 1].key };
  if (d === -1 && at === 0) return { idx: focus.idx, line: null };
  const idx = Math.max(0, Math.min(count - 1, focus.idx + d));
  if (idx === focus.idx) return focus;
  const above = d === -1 ? linesAt(idx) : [];
  return { idx, line: above.length ? above[above.length - 1].key : null };
}
