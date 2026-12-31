import type { QueryClient } from "@tanstack/react-query";
import { q } from "./queries";

/** The longest a team inbox waits for the counts that pick its first tab. */
export const COUNTS_WAIT_MS = 400;

/**
 * The tab a team inbox opens on when none was picked: Unassigned while something is, else New
 * or In progress, whichever has tickets. The counts are usually here already, for the sidebar;
 * when they are slow or fail, the page opens on Unassigned without them.
 */
export async function openingTab(qc: QueryClient, teamId: string, waitMs = COUNTS_WAIT_MS): Promise<"unassigned" | "new" | "in_progress"> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const counts = await Promise.race([
    qc.ensureQueryData(q.counts()).catch(() => null),
    new Promise<null>((resolve) => (timer = setTimeout(() => resolve(null), waitMs))),
  ]);
  clearTimeout(timer);
  const team = teamId === "mine" ? counts?.my_teams : counts?.teams?.[teamId];
  if (!team || team.unassigned || !team.open) return "unassigned";
  return team.new ? "new" : "in_progress";
}
