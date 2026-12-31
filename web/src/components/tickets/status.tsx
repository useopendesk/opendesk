// A ticket's status as the app shows it everywhere: the workspace's own status
// when it is in one, else its state's name and colour (contracts/api.md "Ticket statuses").

import type { Ticket } from "@/lib/api/types";
import type { PickerItem } from "@/components/ui/picker";
import { StatusIcon, StatusPill } from "./bits";
import { useDisplay, type StatusChoice } from "./fields";

type InStatus = Pick<Ticket, "status" | "progress" | "custom_status">;

export function TicketStatusIcon({ ticket, className }: { ticket: InStatus; className?: string }) {
  const s = useDisplay().of(ticket);
  return <StatusIcon status={s.state} label={s.label} hue={s.tone} className={className} />;
}

export function TicketStatusPill({ ticket, className }: { ticket: InStatus; className?: string }) {
  const s = useDisplay().of(ticket);
  return <StatusPill status={s.state} label={s.label} hue={s.tone} className={className} />;
}

/** Statuses as picker items; the workspace's own sit under the one they belong with. */
export const statusPickerItems = (choices: StatusChoice[]): PickerItem[] =>
  choices.map((c) => ({ value: c.value, label: c.label, icon: <StatusIcon status={c.state} label={c.label} hue={c.tone} /> }));
