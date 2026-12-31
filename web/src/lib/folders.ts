import { useTranslation } from "react-i18next";
import type { TicketListQuery } from "./api/endpoints";
import type { FieldFilter, TeamCount, TicketCounts, TicketState, WorkspaceSettings } from "./api/types";
import { stateOrder, stateStatus } from "@/components/indicators";
import { useWorkspace } from "./session";

export type FolderId = "unassigned" | "mine" | "open" | "new" | "in_progress" | "pending" | "solved" | "spam" | "snoozed" | "all";

export type Folder = { id: FolderId; labelKey: `folders.${FolderId}`; query: TicketListQuery; count: (c: TicketCounts) => number | null };

const active = ["open", "pending", "on_hold"] as TicketListQuery["status"];

export const folders: Folder[] = [
  { id: "unassigned", labelKey: "folders.unassigned", query: { status: active, assignee: "none" }, count: (c) => c.unassigned },
  { id: "mine", labelKey: "folders.mine", query: { status: active, assignee: "me" }, count: (c) => c.mine },
  { id: "open", labelKey: "folders.open", query: { status: ["open"] }, count: (c) => c.open },
  { id: "new", labelKey: "folders.new", query: { state: ["new"] }, count: (c) => c.new },
  { id: "in_progress", labelKey: "folders.in_progress", query: { state: ["in_progress"] }, count: (c) => c.in_progress },
  { id: "pending", labelKey: "folders.pending", query: { status: ["pending", "on_hold"] }, count: (c) => c.pending + c.on_hold },
  { id: "solved", labelKey: "folders.solved", query: { status: ["solved", "closed"] }, count: () => null },
  { id: "spam", labelKey: "folders.spam", query: { spam: true }, count: (c) => c.spam },
];

/**
 * Every ticket but spam, whatever its status: where search's "See all" lists what it found
 * (?q=). Not a sidebar folder.
 */
export const allFolder: Folder = { id: "all", labelKey: "folders.all", query: { snoozed: "any" }, count: () => null };

/**
 * Snoozed tickets: with settings.snooze_hides they leave every other list
 * until they wake, as in Gmail, and wait here.
 */
export const snoozedFolder: Folder = { id: "snoozed", labelKey: "folders.snoozed", query: { snoozed: true }, count: (c) => c.snoozed ?? 0 };

/** The sidebar's ticket folders: Snoozed follows Pending when the workspace hides snoozed tickets. */
export function ticketFolders(snoozeHides: boolean | undefined): Folder[] {
  if (!snoozeHides) return folders;
  const i = folders.findIndex((f) => f.id === "pending") + 1;
  return [...folders.slice(0, i), snoozedFolder, ...folders.slice(i)];
}

export function useTicketFolders(): Folder[] {
  return ticketFolders(useWorkspace()?.settings?.snooze_hides);
}

/** New and In progress go by the names the workspace gave those statuses. */
const renamed = (id: string, labels: WorkspaceSettings["status_labels"]) => (id === "new" || id === "in_progress" ? labels?.[id]?.label : undefined);

/** A folder's name in the reader's language, or the workspace's own for the status it lists. */
export function useFolderName(): (f: Pick<Folder, "id" | "labelKey">) => string {
  const { t } = useTranslation("navigation");
  const labels = useWorkspace()?.settings?.status_labels;
  return (f) => renamed(f.id, labels) || t(f.labelKey);
}

/** A team inbox tab's name, as useFolderName. */
export function useTeamTabName(): (tab: TeamTab) => string {
  const { t } = useTranslation("inbox");
  const labels = useWorkspace()?.settings?.status_labels;
  return (tab) => renamed(tab, labels) || t(`teams.tab.${tab}`);
}

export function folderById(id: string): Folder | undefined {
  if (id === snoozedFolder.id) return snoozedFolder;
  return id === allFolder.id ? allFolder : folders.find((f) => f.id === id);
}

/** A team inbox's tabs (/teams/$teamId, where teamId may be "mine" for every team of the caller's). */
export type TeamTab = "unassigned" | "new" | "in_progress" | "open" | "pending" | "all";
/** The tabs on show; open (new and in progress together) stays for the links that name it. */
export const teamTabs: TeamTab[] = ["unassigned", "new", "in_progress", "pending", "all"];
const knownTabs: TeamTab[] = [...teamTabs, "open"];

export function teamQuery(teamId: string, tab: TeamTab | undefined): TicketListQuery {
  const team_id = teamId;
  switch (tab ?? "unassigned") {
    case "open":
      return { team_id, status: ["open"] };
    case "new":
    case "in_progress":
      return { team_id, state: [tab as "new" | "in_progress"] };
    case "pending":
      return { team_id, status: ["pending", "on_hold"] };
    case "all":
      return { team_id, snoozed: "any" };
    default:
      return { team_id, status: ["open", "pending"], assignee: "none" };
  }
}

/** How many tickets a team inbox's tab lists, where the counts say. */
export function teamTabCount(c: TeamCount, tab: TeamTab): number | null {
  return tab === "all" ? null : (c[tab] ?? null);
}

export type InboxSearch = {
  sort?: TicketListQuery["sort"];
  order?: TicketListQuery["order"];
  /** Statuses, comma separated: a state's built-in one by its name, the workspace's own by id. */
  state?: string;
  priority?: string;
  severity?: string;
  channel?: string;
  tag?: string;
  mailbox?: string;
  /** The address a ticket was written to (a mailbox's address or an alias). */
  to?: string;
  /** Team filter: ids, "mine" and "none", joined by ",". */
  team?: string;
  brand?: string;
  /** The tab of a team inbox. */
  tab?: TeamTab;
  q?: string;
  /** Custom field filters, "key:op:value" joined by "|" (contracts/api.md field.<key>[op]=v). */
  fields?: string;
};

export type { FieldFilter } from "./api/types";
export function parseFieldFilters(s: string | undefined): FieldFilter[] {
  if (!s) return [];
  return s.split("|").flatMap((part) => {
    const [key, op, ...rest] = part.split(":");
    return key && op ? [{ key, op: op as FieldFilter["op"], value: rest.join(":") }] : [];
  });
}
export function encodeFieldFilters(f: FieldFilter[]): string | undefined {
  return f.length ? f.map((x) => `${x.key}:${x.op}:${x.value}`).join("|") : undefined;
}

/** Before a state in the API's `state` filter: its built-in status alone, without the workspace's own in it. */
export const ONLY_STATE = "only:";

/** A list of both open and waiting tickets, such as My tickets: a status picked on it replaces its own. */
const mixesStatuses = (base: TicketListQuery) => !base.state?.length && (!base.status?.length || (base.status.includes("open") && base.status.includes("pending")));

/** The states a list can be narrowed to: every one where it mixes statuses, else its own. */
export function filterableStates(base: TicketListQuery): TicketState[] {
  if (mixesStatuses(base)) return stateOrder;
  return stateOrder.filter((s) => (base.state?.length ? base.state.includes(s) : base.status!.includes(stateStatus(s))));
}

/** The list query for a folder or view plus the user's filters and sort. */
export function listQuery(base: TicketListQuery, s: InboxSearch): TicketListQuery {
  const q: TicketListQuery = { ...base };
  if (s.state) {
    q.state = s.state.split(",").map((v) => (stateOrder.includes(v as TicketState) ? ONLY_STATE + v : v));
    if (mixesStatuses(base)) delete q.status;
  }
  if (s.sort) q.sort = s.sort;
  if (s.order) q.order = s.order;
  if (s.priority) q.priority = s.priority.split(",") as TicketListQuery["priority"];
  if (s.severity) q.severity = s.severity.split(",") as TicketListQuery["severity"];
  if (s.channel) q.channel = s.channel as TicketListQuery["channel"];
  if (s.tag) q.tag = s.tag;
  if (s.mailbox) q.mailbox_id = s.mailbox;
  if (s.to) q.received_at = s.to;
  // A team inbox is already one team (or the caller's teams).
  if (s.team && !base.team_id) q.team_id = s.team;
  if (s.brand) q.brand_id = s.brand;
  if (s.q) q.q = s.q;
  const ff = parseFieldFilters(s.fields);
  if (ff.length) q.fields = ff;
  return q;
}

export function parseInboxSearch(raw: Record<string, unknown>): InboxSearch {
  const str = (v: unknown) => (typeof v === "string" && v ? v : undefined);
  const sort = str(raw.sort);
  const order = str(raw.order);
  return {
    sort: sort === "created_at" || sort === "priority" || sort === "severity" || sort === "due" || sort === "last_message_at" ? sort : sort && /^field\.[a-z][a-z0-9_]{0,39}$/.test(sort) ? (sort as `field.${string}`) : undefined,
    order: order === "asc" || order === "desc" ? order : undefined,
    state: str(raw.state),
    priority: str(raw.priority),
    severity: str(raw.severity),
    channel: str(raw.channel),
    tag: str(raw.tag),
    mailbox: str(raw.mailbox),
    to: str(raw.to),
    team: str(raw.team),
    brand: str(raw.brand),
    tab: knownTabs.includes(raw.tab as TeamTab) ? (raw.tab as TeamTab) : undefined,
    q: str(raw.q),
    fields: str(raw.fields),
  };
}
