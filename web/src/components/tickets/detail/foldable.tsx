import { ChevronDown, ChevronUp } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";

/** Plain text of a draft's HTML, on one line. */
export function foldedText(html: string): string {
  // A space after each block and line break, so paragraphs do not run together.
  const spaced = html.replace(/<br\s*\/?>|<\/(?:p|div|li|h[1-6]|blockquote|pre)>/gi, "$& ");
  return (new DOMParser().parseFromString(spaced, "text/html").body.textContent ?? "").replace(/\s+/g, " ").trim();
}

/**
 * A draft that can be folded to one line so the thread above it stays readable. It opens again
 * when the draft is changed from outside, emptied, or the mode changes. `reveal` opens it and
 * then focuses the editor once it is visible: every action that means "write now" goes through it.
 */
export function useFoldable(html: string, mode: string, focus: () => void) {
  const [collapsed, setCollapsed] = useState(false);
  const folded = useRef(html);
  const pending = useRef(false);
  const focusRef = useRef(focus);
  focusRef.current = focus;
  const collapsedRef = useRef(collapsed);
  collapsedRef.current = collapsed;

  useEffect(() => {
    if (!collapsed) folded.current = html;
    else if (!html || html !== folded.current) setCollapsed(false);
  }, [collapsed, html]);
  useEffect(() => setCollapsed(false), [mode]);
  // The editor is focusable only after the commit that shows it.
  useEffect(() => {
    if (collapsed || !pending.current) return;
    pending.current = false;
    focusRef.current();
  }, [collapsed]);

  const reveal = useCallback(() => {
    if (collapsedRef.current) {
      pending.current = true;
      setCollapsed(false);
    } else setTimeout(() => focusRef.current(), 0);
  }, []);
  /** Opens it without moving focus, for fields that take focus themselves. */
  const open = useCallback(() => setCollapsed(false), []);
  const toggle = useCallback(() => setCollapsed((c) => !c), []);
  const text = useMemo(() => (collapsed ? foldedText(html) : ""), [collapsed, html]);
  return { collapsed, toggle, open, reveal, text };
}

/** The header's fold button; it stays visible, so it keeps keyboard focus when it opens the draft. */
export function FoldToggle({ collapsed, onToggle, end }: { collapsed: boolean; onToggle: () => void; end?: boolean }) {
  const { t } = useTranslation("inbox");
  const label = collapsed ? t("composer.expand") : t("composer.collapse");
  return (
    <Tooltip content={label}>
      <button
        type="button"
        aria-label={label}
        aria-expanded={!collapsed}
        onClick={onToggle}
        className={cn("flex size-6 shrink-0 items-center justify-center rounded-sm text-fg-3 transition-colors hover:bg-hover hover:text-fg", end && "ml-auto")}
      >
        {collapsed ? <ChevronUp className="size-3.5" /> : <ChevronDown className="size-3.5" />}
      </button>
    </Tooltip>
  );
}

/** The one line that stands for a folded draft; clicking it opens the draft and writes on. */
export function FoldedLine({ text, onOpen }: { text: string; onOpen: () => void }) {
  const { t } = useTranslation("inbox");
  return (
    <button
      type="button"
      onClick={onOpen}
      title={t("composer.collapsedHint")}
      className="block w-full truncate px-3 py-2.5 text-left text-[12.5px] text-fg-3 hover:text-fg"
      data-ph-mask
    >
      {text || t("composer.collapsedHint")}
    </button>
  );
}
