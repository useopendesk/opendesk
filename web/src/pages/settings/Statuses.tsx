// Settings > Statuses: every status a ticket can be in, under the step it counts as. The
// built-in one of each step can be renamed, recoloured and hidden (settings.status_labels);
// a workspace adds its own beside it (contracts/api.md "Ticket statuses").

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Eye, EyeOff, MoreHorizontal, Pencil, Plus, RotateCcw, Trash2 } from "lucide-react";
import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { SettingsPage } from "@/components/layout";
import { ColorSwatchPicker } from "@/components/settings2/ColorSwatchPicker";
import { ListSkeleton } from "@/components/settings2/bits";
import { SortableList } from "@/components/settings2/Sortable";
import { StatusIcon, stateOrder, statusLabel } from "@/components/tickets/bits";
import { useDisplay, type StatusChoice } from "@/components/tickets/fields";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/confirm";
import { TextInput } from "@/components/ui/input";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/components/ui/menu";
import { Popover } from "@/components/ui/popover";
import { toast } from "@/components/ui/toast";
import { Tooltip } from "@/components/ui/tooltip";
import { errorMessage } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { OwnStatus, TicketState, Workspace, WorkspaceSettings } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { q, qk } from "@/lib/queries";
import { atLeast, updateWorkspace, useRole } from "@/lib/session";
import { statusTone, type Tone } from "@/lib/tones";

/** The built-in statuses every ticket passes through stay in the menus (contracts/api.md "Ticket statuses"). */
const HIDEABLE: TicketState[] = ["pending", "on_hold", "closed"];

type Draft = { name: string; color: Tone };
/** What is being edited: a status by its value (state or id), or a new one under a state. */
type Editing = { value: string } | { add: TicketState } | null;

export default function Statuses() {
  const { t } = useTranslation("settings");
  const { t: tn } = useTranslation("navigation");
  const canEdit = atLeast(useRole(), "admin");
  const ws = useQuery(q.workspace());
  const own = useQuery(q.ticketStatuses());
  const { data: counts } = useQuery(q.counts());
  const display = useDisplay();
  const write = useStatusWrites();
  const confirm = useConfirm();
  const [editing, setEditing] = useState<Editing>(null);
  const labels = ws.data?.settings.status_labels ?? {};

  const taken = (name: string, id?: string) => (own.data ?? []).some((s) => s.id !== id && s.name.toLowerCase() === name.toLowerCase());

  const remove = (c: StatusChoice) => {
    const count = counts?.custom?.[c.value] ?? 0;
    const to = display.status(c.state);
    confirm.show(count ? t("statuses.delete.moves", { count, to }) : t("statuses.delete.none", { to }), () => write.remove(c.own!), {
      title: t("statuses.delete.title", { name: c.label }),
      confirmLabel: t("statuses.delete.confirm"),
      danger: true,
    });
  };

  const row = (c: StatusChoice, handle?: ReactNode) =>
    editing && "value" in editing && editing.value === c.value ? (
      <Editor
        key={c.value}
        state={c.state}
        start={{ name: c.label, color: c.tone }}
        label={t("statuses.nameOf", { name: c.label })}
        problem={(name) => (c.own && taken(name, c.own.id) ? t("statuses.duplicate") : null)}
        onClose={() => setEditing(null)}
        onSave={async (d) => {
          await (c.own ? write.update(c.own, d) : write.builtIn(c.state, { label: d.name === statusLabel(c.state) ? undefined : d.name, color: d.color === statusTone[c.state] ? undefined : d.color }));
          toast.success(t("statuses.saved"));
        }}
      />
    ) : (
      <StatusRow
        choice={c}
        handle={handle}
        canEdit={canEdit}
        hidden={!c.own && !!labels[c.state]?.hidden}
        changed={!c.own && !!(labels[c.state]?.label || labels[c.state]?.color)}
        count={c.own ? counts?.custom?.[c.value] ?? 0 : undefined}
        onEdit={() => setEditing({ value: c.value })}
        onHide={(hidden) => void write.builtIn(c.state, { hidden: hidden || undefined }).catch((e) => toast.error(e))}
        onReset={() => void write.builtIn(c.state, { label: undefined, color: undefined }).catch((e) => toast.error(e))}
        onDelete={() => remove(c)}
      />
    );

  return (
    <SettingsPage title={tn("titles.statuses")} description={t("statuses.description")}>
      {ws.isLoading || own.isLoading ? (
        <div className="overflow-hidden rounded-lg border border-line bg-surface shadow-xs">
          <ListSkeleton rows={6} />
        </div>
      ) : (
        <div className="animate-rise-in overflow-hidden rounded-lg border border-line bg-surface shadow-xs">
          {stateOrder.map((state) => {
            const here = display.allChoices.filter((c) => c.state === state);
            const mine = here.filter((c) => c.own);
            const adding = !!editing && "add" in editing && editing.add === state;
            return (
              <section key={state} data-find aria-label={statusLabel(state)} className="border-b border-line-soft last:border-0">
                <header className="flex min-h-9 items-center gap-2 border-b border-line-soft bg-sunken py-1 pe-3 ps-4">
                  <h2 data-find-label className="shrink-0 text-[12px] font-semibold tracking-[-0.01em] text-fg-2">
                    {statusLabel(state)}
                  </h2>
                  <p className="min-w-0 flex-1 truncate text-[12px] text-fg-3 max-sm:whitespace-normal">{t(`statuses.about.${state}`)}</p>
                  {canEdit && (
                    <Tooltip content={t("statuses.addTo", { name: display.status(state) })}>
                      <Button size="sm" variant="ghost" square aria-label={t("statuses.addTo", { name: display.status(state) })} onClick={() => setEditing({ add: state })}>
                        <Plus className="size-3.5" />
                      </Button>
                    </Tooltip>
                  )}
                </header>
                {row(here[0])}
                {mine.length > 0 && (
                  <div className="border-t border-line-soft">
                    {canEdit && mine.length > 1 ? (
                      <SortableList
                        items={mine.map((c) => ({ ...c, id: c.value }))}
                        onReorder={(ids) => void write.reorder(state, ids)}
                        handleLabel={(c) => t("fields.reorderAria", { name: c.label })}
                        renderRow={(c, handle) => row(c, handle)}
                      />
                    ) : (
                      mine.map((c) => <div key={c.value} className="border-b border-line-soft last:border-0">{row(c)}</div>)
                    )}
                  </div>
                )}
                {adding && (
                  <div className="border-t border-line-soft">
                    <Editor
                      state={state}
                      start={{ name: "", color: statusTone[state] }}
                      label={t("statuses.newName")}
                      submit={t("statuses.add")}
                      problem={(name) => (taken(name) ? t("statuses.duplicate") : null)}
                      onClose={() => setEditing(null)}
                      onSave={async (d) => {
                        await write.create(state, d);
                        toast.success(t("statuses.created", { name: d.name }));
                      }}
                    />
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}
    </SettingsPage>
  );
}

function StatusRow({
  choice: c,
  handle,
  canEdit,
  hidden,
  changed,
  count,
  onEdit,
  onHide,
  onReset,
  onDelete,
}: {
  choice: StatusChoice;
  handle?: ReactNode;
  canEdit: boolean;
  hidden: boolean;
  /** A built-in one with a name or colour of the workspace's. */
  changed: boolean;
  /** Tickets in it now; only the workspace's own are counted here. */
  count?: number;
  onEdit: () => void;
  onHide: (hidden: boolean) => void;
  onReset: () => void;
  onDelete: () => void;
}) {
  const { t } = useTranslation("settings");
  return (
    <div
      role={canEdit ? "button" : undefined}
      tabIndex={canEdit ? 0 : undefined}
      aria-label={canEdit ? t("statuses.editAria", { name: c.label }) : undefined}
      onClick={canEdit ? onEdit : undefined}
      onKeyDown={(e) => {
        if (canEdit && e.key === "Enter" && e.target === e.currentTarget) onEdit();
      }}
      className={cn("group flex min-h-11 items-center gap-2.5 bg-surface py-1.5 pe-3 ps-4 outline-none focus-visible:bg-hover", canEdit && "cursor-pointer transition-colors hover:bg-hover")}
    >
      <StatusIcon status={c.state} label={c.label} hue={c.tone} className={cn("size-4", hidden && "opacity-50")} />
      <span className={cn("min-w-0 truncate text-[13px] font-medium", hidden && "text-fg-3")}>{c.label}</span>
      {!c.own && (
        <Tooltip content={t("statuses.builtInHint")}>
          <span>
            <Badge tone="outline" className="h-[18px] font-normal">
              {t("statuses.builtIn")}
            </Badge>
          </span>
        </Tooltip>
      )}
      {hidden && <span className="truncate text-[12px] text-fg-3">{t("statuses.hidden")}</span>}
      <span className="ms-auto flex shrink-0 items-center gap-1">
        {!!count && <span className="me-1 text-[12px] tabular-nums text-fg-3">{t("statuses.count", { count })}</span>}
        {handle}
        {canEdit && (
          <Menu>
            <MenuTrigger asChild>
              <Button
                size="sm"
                variant="ghost"
                square
                aria-label={t("fields.actionsAria", { name: c.label })}
                onClick={(e) => e.stopPropagation()}
                className="data-[state=open]:opacity-100 md:opacity-0 md:focus-visible:opacity-100 md:group-hover:opacity-100"
              >
                <MoreHorizontal className="size-4" />
              </Button>
            </MenuTrigger>
            <MenuContent>
              <MenuItem icon={<Pencil />} onSelect={onEdit}>
                {t("statuses.menu.edit")}
              </MenuItem>
              {!c.own && HIDEABLE.includes(c.state) && (
                <MenuItem icon={hidden ? <Eye /> : <EyeOff />} onSelect={() => onHide(!hidden)}>
                  {hidden ? t("statuses.menu.show") : t("statuses.menu.hide")}
                </MenuItem>
              )}
              {changed && (
                <MenuItem icon={<RotateCcw />} onSelect={onReset}>
                  {t("statuses.menu.reset")}
                </MenuItem>
              )}
              {c.own && (
                <>
                  <MenuSeparator />
                  <MenuItem danger icon={<Trash2 />} onSelect={onDelete}>
                    {t("statuses.menu.delete")}
                  </MenuItem>
                </>
              )}
            </MenuContent>
          </Menu>
        )}
      </span>
    </div>
  );
}

/** A status's name and colour in place of its row: Enter saves, Escape leaves it as it was. */
function Editor({
  state,
  start,
  label,
  submit,
  problem,
  onSave,
  onClose,
}: {
  state: TicketState;
  start: Draft;
  label: string;
  submit?: string;
  problem: (name: string) => string | null;
  onSave: (d: Draft) => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useTranslation("settings");
  const { t: tc } = useTranslation("common");
  const [draft, setDraft] = useState(start);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const name = draft.name.trim();
  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (!name || busy) return;
    const wrong = problem(name);
    if (wrong) return setError(wrong);
    if (name === start.name && draft.color === start.color) return onClose();
    setBusy(true);
    try {
      await onSave({ name, color: draft.color });
      onClose();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <form
      onSubmit={(e) => void save(e)}
      onKeyDown={(e) => {
        // The colour popover renders elsewhere in the page: its Escape closes only itself.
        if (e.key !== "Escape" || !e.currentTarget.contains(e.target as Node)) return;
        e.stopPropagation();
        onClose();
      }}
      className="bg-hover py-2 pe-3 ps-2"
    >
      <div className="flex items-center gap-2">
        <Popover
          className="p-2.5"
          trigger={
            <button
              type="button"
              aria-label={name ? t("display.colourFor", { name }) : t("labels.dialog.colour")}
              className="flex size-8 shrink-0 items-center justify-center rounded-md border border-line bg-surface transition-colors hover:border-line-strong"
            >
              <StatusIcon status={state} hue={draft.color} className="size-4" />
            </button>
          }
        >
          <ColorSwatchPicker value={draft.color} onChange={(color) => setDraft((d) => ({ ...d, color }))} size="sm" className="w-[124px]" />
        </Popover>
        <TextInput
          autoFocus
          onFocus={(e) => e.target.select()}
          value={draft.name}
          maxLength={40}
          placeholder={t("statuses.placeholder")}
          aria-label={label}
          invalid={!!error}
          onChange={(e) => {
            setDraft((d) => ({ ...d, name: e.target.value }));
            setError(null);
          }}
          className="min-w-0 max-w-[320px] flex-1"
        />
        <Button type="button" variant="ghost" onClick={onClose}>
          {tc("actions.cancel")}
        </Button>
        <Button type="submit" variant="primary" disabled={!name} loading={busy}>
          {submit ?? tc("actions.save")}
        </Button>
      </div>
      {error && (
        <p role="alert" className="ms-10 mt-1.5 text-[12px] text-danger-fg">
          {error}
        </p>
      )}
    </form>
  );
}

function useStatusWrites() {
  const { t } = useTranslation("settings");
  const qc = useQueryClient();
  const set = (f: (rows: OwnStatus[]) => OwnStatus[]) => qc.setQueryData<OwnStatus[]>(qk.ticketStatuses, (rows) => (rows ? f(rows) : rows));
  // Tickets carry their status's name and colour.
  const refreshTickets = () => {
    void qc.invalidateQueries({ queryKey: qk.of("tickets") });
    void qc.invalidateQueries({ queryKey: qk.counts });
  };
  return {
    create: async (state: TicketState, d: Draft) => {
      const s = await api.ticketStatuses.create({ state, ...d });
      set((rows) => [...rows.filter((r) => r.id !== s.id), s]);
    },
    update: async (own: OwnStatus, d: Draft) => {
      const s = await api.ticketStatuses.update(own.id, d);
      set((rows) => rows.map((r) => (r.id === s.id ? s : r)));
      refreshTickets();
    },
    remove: async (own: OwnStatus) => {
      await api.ticketStatuses.remove(own.id);
      set((rows) => rows.filter((r) => r.id !== own.id));
      refreshTickets();
      // Views and automations that named it name its step now.
      void qc.invalidateQueries({ queryKey: qk.views });
      void qc.invalidateQueries({ queryKey: qk.automations });
      toast.success(t("statuses.deleted", { name: own.name }));
    },
    reorder: async (state: TicketState, ids: string[]) => {
      const prev = qc.getQueryData<OwnStatus[]>(qk.ticketStatuses);
      const at = new Map(ids.map((id, i) => [id, i]));
      set((rows) => rows.map((r) => ({ ...r, position: at.get(r.id) ?? r.position })));
      try {
        await api.ticketStatuses.reorder(state, ids);
      } catch (e) {
        qc.setQueryData(qk.ticketStatuses, prev);
        toast.error(e);
      }
    },
    /** The workspace's name, colour and visibility for a built-in status; undefined goes back to the default. */
    builtIn: async (state: TicketState, change: { label?: string; color?: Tone; hidden?: true }) => {
      const now = qc.getQueryData<Workspace>(qk.workspace)?.settings.status_labels ?? {};
      const next = { ...now, [state]: { ...now[state], ...change } };
      const w = await api.workspaces.update({ settings: { status_labels: next } satisfies WorkspaceSettings });
      qc.setQueryData(qk.workspace, w);
      updateWorkspace(w);
    },
  };
}
