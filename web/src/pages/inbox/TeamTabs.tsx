// The tabs of a team inbox: Unassigned, New, In progress, Pending, All. Arrow keys move
// between them; the underline glides (or jumps, with reduced motion).

import { LayoutGroup, motion, useReducedMotion } from "motion/react";
import { useId, useRef } from "react";
import { useTranslation } from "react-i18next";
import { teamTabCount, teamTabs, useTeamTabName, type TeamTab } from "@/lib/folders";
import type { TeamCount } from "@/lib/api/types";
import { springs } from "@/lib/motion";
import { cn } from "@/lib/cn";
import { tone } from "@/lib/tones";

export function TeamTabs({
  tab,
  counts,
  onTab,
}: {
  tab: TeamTab;
  counts?: TeamCount;
  onTab: (t: TeamTab) => void;
}) {
  const { t } = useTranslation("inbox");
  const tabName = useTeamTabName();
  const reduce = useReducedMotion();
  const id = useId();
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  // A link to Open (new and in progress together) shows the tab it names.
  const tabs: TeamTab[] = teamTabs.includes(tab) ? teamTabs : ["unassigned", tab, ...teamTabs.slice(1)];
  return (
    <LayoutGroup id={id}>
      <div role="tablist" aria-label={t("teams.tabs")} className="flex h-9 items-end overflow-x-auto px-2.5 [scrollbar-width:none]">
        {tabs.map((x, i) => {
          const active = x === tab;
          const n = counts ? teamTabCount(counts, x) : null;
          return (
            <button
              key={x}
              ref={(el) => {
                refs.current[i] = el;
              }}
              type="button"
              role="tab"
              aria-selected={active}
              tabIndex={active ? 0 : -1}
              onClick={() => onTab(x)}
              onKeyDown={(e) => {
                const d = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
                if (!d) return;
                e.preventDefault();
                const next = (i + d + tabs.length) % tabs.length;
                refs.current[next]?.focus();
                onTab(tabs[next]);
              }}
              className={cn(
                "relative flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-t-sm px-1.5 text-[12.5px] outline-none transition-colors focus-visible:shadow-[0_0_0_2px_var(--focus)]",
                active ? "font-medium text-fg" : "text-fg-3 hover:text-fg",
              )}
            >
              {tabName(x)}
              {!!n && <span className={cn("mono text-[10.5px] tabular-nums", x === "new" ? cn("rounded-full px-1.5 leading-4 font-medium", tone.blue.chip) : "text-fg-4")}>{n}</span>}
              {active && (
                <motion.span
                  layoutId={reduce ? undefined : "team-tab"}
                  transition={springs.glide}
                  className="absolute inset-x-1.5 bottom-0 h-[1.5px] rounded-full bg-fg"
                />
              )}
            </button>
          );
        })}
      </div>
    </LayoutGroup>
  );
}
