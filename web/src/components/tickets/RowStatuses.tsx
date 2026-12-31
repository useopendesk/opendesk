// Under a sidebar row that mixes statuses (My tickets, Unassigned, and those of one inbox): how
// many of its tickets are in each. Folded, as it starts, one line of status marks with their
// numbers; the chevron before the row opens it into a row per status. Either way a status opens
// the list with it picked. The fold is the member's, per row and place, in this browser. The rail
// shows the row alone.

import { useQuery } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { useId, useState, type ReactElement } from "react";
import { useTranslation } from "react-i18next";
import { Count, givesWay, Label, litLink, markOpener, rowBase, rowIdle, rowShape, useOpener } from "@/app/sidebarParts";
import { cn } from "@/lib/cn";
import type { FolderId, InboxSearch } from "@/lib/folders";
import { q } from "@/lib/queries";
import { useSession } from "@/lib/session";
import { readFolded, writeFolded } from "@/lib/viewSections";
import { StatusIcon } from "./bits";
import { Tooltip } from "@/components/ui/tooltip";
import { AnimatedNumber } from "@/components/motion";
import { useDisplay } from "./fields";
import { useStatusAbout } from "./StatusFilter";

/** Whether a member's rows of this folder can be broken down by status (contracts/api.md, `states`). */
export const hasStatuses = (folder: FolderId) => folder === "mine" || folder === "unassigned";

/** Unfolded or not. Storage keeps the unfolded rows. */
function useUnfolded(key: string): [boolean, () => void] {
  const wid = useSession((s) => s.workspaceId) ?? "";
  const uid = useSession((s) => s.user?.id) ?? "";
  const id = `${wid}:${uid}:${key}`;
  const read = () => readFolded(wid, uid, "statuses").has(key);
  const [state, setState] = useState(() => ({ id, open: read() }));
  const open = state.id === id ? state.open : read();
  if (state.id !== id) setState({ id, open });
  const toggle = () => {
    // Read again: other rows keep theirs in the same place.
    const unfolded = readFolded(wid, uid, "statuses");
    if (!unfolded.delete(key)) unfolded.add(key);
    writeFolded(wid, uid, unfolded, "statuses");
    setState({ id, open: !open });
  };
  return [open, toggle];
}

export function RowStatuses({ folder, mailbox, place, rail, name, children }: {
  folder: FolderId;
  mailbox?: string;
  /** Where the row sits ("inbox", "favorites"), as litLink names it. */
  place: string;
  rail: boolean;
  name: string;
  /** The row itself; `yields` while one of its statuses is the one open, and lights up instead. */
  children: (yields: boolean) => ReactElement;
}) {
  const { t } = useTranslation("collab");
  const listId = useId();
  const row = mailbox ? `mailbox:${mailbox}:${folder}` : `ticket_folder:${folder}`;
  const [open, toggle] = useUnfolded(`${place}|${row}`);
  const who = useOpener();
  const about = useStatusAbout();
  const { data: counts } = useQuery({ ...q.counts(), enabled: hasStatuses(folder) && !rail });
  const display = useDisplay();
  // The status picked on this very list, when it is one alone.
  const picked = useRouterState({
    select: (s) => {
      const p = s.location.pathname.split("/");
      const search = s.location.search as InboxSearch;
      return p[1] === "inbox" && p[2] === folder && search.mailbox === mailbox ? search.state : undefined;
    },
  });
  const by = counts?.states?.[row];
  const shown = rail || !by ? [] : display.allChoices.filter((c) => (by[c.value] ?? 0) > 0 || c.value === picked);
  if (!shown.length || !hasStatuses(folder)) return children(false);
  const target = (value: string) => `${row}:${value}`;
  const yields = open && shown.some((c) => c.value === picked && !givesWay(who, target(c.value), place));
  return (
    <>
      <div className="relative">
        {children(yields)}
        <button
          type="button"
          aria-expanded={open}
          aria-controls={listId}
          aria-label={t(open ? "customize.collapse" : "customize.expand", { name })}
          onClick={toggle}
          className="absolute start-0 top-0 flex h-7 w-[17px] items-center justify-end rounded text-fg-4 outline-none transition-colors hover:text-fg focus-visible:shadow-[0_0_0_2px_var(--focus)]"
        >
          <ChevronRight className={cn("size-3 transition-transform duration-150 motion-reduce:transition-none", open ? "rotate-90" : "rtl:rotate-180")} />
        </button>
      </div>
      <div id={listId} role="group" aria-label={name} className={open ? "flex flex-col gap-px" : "ms-[37px] me-3 flex flex-wrap gap-x-0.5 pb-1"}>
        {shown.map((c) => {
          const to = {
            to: "/inbox/$folder/{-$ticketId}",
            params: { folder, ticketId: undefined },
            search: { mailbox, state: c.value },
            activeOptions: { explicitUndefined: true },
          } as const;
          if (!open)
            return (
              <Tooltip key={c.value} content={c.label}>
                <Link
                  {...to}
                  aria-label={`${c.label} ${by![c.value] ?? 0}`}
                  onClick={() => markOpener(row, place)}
                  activeProps={{ className: "bg-chrome-active text-fg" }}
                  className="flex h-5 items-center gap-1 rounded px-1 text-fg-3 outline-none transition-colors hover:bg-chrome-hover hover:text-fg focus-visible:shadow-[0_0_0_2px_var(--focus)] [&_svg]:size-3"
                >
                  <StatusIcon status={c.state} label={c.label} hue={c.tone} />
                  <AnimatedNumber value={by![c.value] ?? 0} flash className="mono text-[10.5px]" />
                </Link>
              </Tooltip>
            );
          return (
            <Link
              key={c.value}
              {...to}
              title={about(c)}
              className={cn(rowBase, rowShape(false), rowIdle, "ps-[26px]")}
              {...litLink(who, target(c.value), place, <>
                <StatusIcon status={c.state} label={c.label} hue={c.tone} />
                <Label rail={false}>{c.label}</Label>
                <Count n={by![c.value] ?? 0} rail={false} strong={c.value === "new"} />
              </>)}
            />
          );
        })}
      </div>
    </>
  );
}
