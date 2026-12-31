// A list by status, above its rows: how many of its tickets are in each, the workspace's own
// statuses included, and a click lists that status alone. The numbers are the whole list's
// with its other filters on (GET /v1/tickets/summary), so they add up to All.

import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { AnimatedNumber } from "@/components/motion";
import { Tooltip } from "@/components/ui/tooltip";
import type { StatusCounts } from "@/lib/api/types";
import type { InboxSearch } from "@/lib/folders";
import { cn } from "@/lib/cn";
import { StatusIcon } from "./bits";
import { useDisplay, type StatusChoice } from "./fields";

/** The statuses a list is filtered by. */
export const pickedStatuses = (search: InboxSearch): string[] => search.state?.split(",").filter(Boolean) ?? [];

/** The filters with one status added or taken away. */
export function toggleStatus(search: InboxSearch, value: string): InboxSearch {
  const picked = pickedStatuses(search);
  const next = picked.includes(value) ? picked.filter((x) => x !== value) : [...picked, value];
  return { ...search, state: next.length ? next.join(",") : undefined };
}

/** What a built-in status means, on hover; one of the workspace's own explains itself. */
export function useStatusAbout(): (c: StatusChoice) => string | undefined {
  const { t } = useTranslation("settings");
  return (c) => (c.own ? undefined : t(`statuses.about.${c.state}`));
}

const chip =
  "inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md border px-2 text-xs outline-none transition-colors focus-visible:shadow-[0_0_0_2px_var(--focus)] active:scale-[0.985] [&_svg]:size-3.5";
const idle = "border-line text-fg-2 hover:bg-hover hover:text-fg";
const on = "border-line-strong bg-hover font-medium text-fg";

export function StatusFilter({ counts, total, search, onSearch }: { counts: StatusCounts | undefined; total: number | undefined; search: InboxSearch; onSearch: (s: InboxSearch) => void }) {
  const { t } = useTranslation("inbox");
  const display = useDisplay();
  const about = useStatusAbout();
  const picked = pickedStatuses(search);
  const shown = display.allChoices.filter((c) => (counts?.[c.value] ?? 0) > 0 || picked.includes(c.value));
  // One line that scrolls: the picked status stays in sight.
  const line = useRef<HTMLDivElement>(null);
  useEffect(() => {
    line.current?.querySelector('[aria-pressed="true"]')?.scrollIntoView?.({ inline: "nearest", block: "nearest" });
  }, [search.state]);
  // One status has nothing to choose between.
  if (!picked.length && shown.length < 2) return null;
  return (
    <div
      ref={line}
      role="group"
      aria-label={t("props.status")}
      className="flex items-center gap-1 overflow-x-auto scroll-px-8 ps-4 pe-8 pb-2.5 [scrollbar-width:none] [mask-image:linear-gradient(to_right,black_calc(100%-32px),transparent)] rtl:[mask-image:linear-gradient(to_left,black_calc(100%-32px),transparent)]"
    >
      <button type="button" aria-pressed={!picked.length} onClick={() => onSearch({ ...search, state: undefined })} className={cn(chip, picked.length ? idle : on)}>
        {t("teams.tab.all")}
        {total !== undefined && <AnimatedNumber value={total} flash className="mono text-[11px] text-fg-3" />}
      </button>
      {shown.map((c) => {
        const active = picked.includes(c.value);
        return (
          <Tooltip key={c.value} content={about(c)}>
            <button
              type="button"
              aria-pressed={active}
              onClick={() => onSearch({ ...search, state: active && picked.length === 1 ? undefined : c.value })}
              className={cn(chip, active ? on : idle)}
            >
              <StatusIcon status={c.state} label={c.label} hue={c.tone} />
              <span className="max-w-[160px] truncate">{c.label}</span>
              {counts && <AnimatedNumber value={counts[c.value] ?? 0} flash className="mono text-[11px] text-fg-3" />}
            </button>
          </Tooltip>
        );
      })}
    </div>
  );
}
