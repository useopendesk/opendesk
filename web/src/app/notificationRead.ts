// Marking notifications read, optimistically in the cache the bell reads. Opening
// a ticket, a mail conversation or a wiki page marks its notifications read, so nobody
// is emailed about, or keeps a badge for, what they are already looking at. The server
// reads those of a ticket taken care of without being opened (contracts/api.md).

import { useMutation, useQueries, useQuery, useQueryClient, type Query } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { inWorkspace } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { Membership, Notification } from "@/lib/api/types";
import { isDesktop } from "@/lib/desktop";
import { productsOf } from "@/lib/products";
import { keyBody, keyWorkspace, q, qk } from "@/lib/queries";
import { useRealtime } from "@/lib/realtime/store";
import { useSession } from "@/lib/session";
import { mergeByActivity, useWorkspaces, type Tagged } from "@/lib/workspaces";

export type ReadBody = { ids?: string[]; all?: boolean };

/** The list with the given notifications (or all of them) read; read ones keep their time. */
export function withRead(list: Notification[], b: ReadBody, now: string): Notification[] {
  const ids = new Set(b.ids ?? []);
  return list.map((n) => (!n.read_at && (b.all || ids.has(n.id)) ? { ...n, read_at: now } : n));
}

/** What a notification can be about: a ticket, a mail conversation or a wiki page. */
export type Subject = "ticket" | "thread" | "page";

function subjectId(n: Notification, kind: Subject): unknown {
  if (kind === "ticket") return n.ticket?.id;
  if (kind === "page") return n.data.page_id;
  // A side conversation's or a wiki comment's thread_id is not a mail conversation's.
  return n.type === "collab_assigned" || n.type === "collab_mention" ? n.data.thread_id : undefined;
}

/** The unread notifications about one ticket, conversation or page. */
export function unreadAbout(list: Notification[] | undefined, kind: Subject, id: string): string[] {
  if (!list || !id) return [];
  return list.filter((n) => !n.read_at && subjectId(n, kind) === id).map((n) => n.id);
}

/** POST /v1/notifications/read, applied to the cache first and rolled back on failure. */
export function useMarkNotificationsRead() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (b: ReadBody) => api.notifications.read(b),
    onMutate: async (b) => {
      await qc.cancelQueries({ queryKey: qk.notifications });
      const prev = qc.getQueryData<Notification[]>(qk.notifications);
      if (prev) qc.setQueryData<Notification[]>(qk.notifications, withRead(prev, b, new Date().toISOString()));
      return { prev };
    },
    onError: (_e, _b, ctx) => {
      if (ctx?.prev) qc.setQueryData(qk.notifications, ctx.prev);
    },
  });
}

/**
 * What the bell lists, newest first: every row but a ticket notification of a workspace with
 * Tickets off, which opens nothing. The bell's unread count and the desktop badge count these
 * rows alone, so the badge never shows a number the bell has nothing behind.
 */
export function bellItems(lists: { workspaceId: string; rows: Notification[] }[], memberships: Membership[]): Tagged<Notification>[] {
  const ws = (wid: string) => memberships.find((m) => m.workspace.id === wid)?.workspace;
  const listed = lists.map((l) => {
    const tickets = productsOf(ws(l.workspaceId)).tickets;
    return { workspaceId: l.workspaceId, rows: tickets ? l.rows : l.rows.filter((n) => !n.ticket) };
  });
  return mergeByActivity(listed, (n) => n.created_at);
}

export const unreadCount = (items: Tagged<Notification>[]) => items.filter((x) => !x.row.read_at).length;

/**
 * The bell's notifications: every shown workspace's for someone in several, newest first, each
 * tagged with its workspace; the focus workspace's alone otherwise. One request per
 * workspace, each with that workspace's own access rules. The desktop app refetches them
 * every few minutes, even in the background, since its badge shows while the window is hidden.
 */
export function useBellNotifications() {
  const wids = useBellWorkspaces();
  const memberships = useSession((s) => s.memberships);
  const results = useQueries({
    queries: wids.map((wid) => ({
      ...inWorkspace(wid, () => q.notifications()),
      refetchInterval: isDesktop ? BACKGROUND_REFRESH_MS : (false as const),
      refetchIntervalInBackground: isDesktop,
    })),
  });
  const items = bellItems(
    wids.map((wid, i) => ({ workspaceId: wid, rows: results[i]?.data ?? [] })),
    memberships,
  );
  return {
    several: wids.length > 1,
    items,
    isLoading: results.some((r) => r.isLoading),
    unread: unreadCount(items),
    hasAny: items.length > 0,
  };
}

const BACKGROUND_REFRESH_MS = 5 * 60_000;
/** A list fetched this recently is current enough for a focus or a reconnect. */
const RESYNC_AFTER_MS = 10_000;

/** The workspaces whose notifications the bell shows. */
function useBellWorkspaces(): string[] {
  const { several, shown, focus } = useWorkspaces();
  const wids = several ? shown.filter((m) => !m.suspended && !m.two_factor_required).map((m) => m.workspace.id) : focus ? [focus] : [];
  const key = wids.join(",");
  // eslint-disable-next-line react-hooks/exhaustive-deps -- `key` stands for `wids`
  return useMemo(() => wids, [key]);
}

/** Whether a cached query is one of the bell's lists, for `wids`, older than `now - RESYNC_AFTER_MS`. */
export function needsResync(query: Pick<Query, "queryKey" | "state">, wids: string[], now: number): boolean {
  const wid = keyWorkspace(query.queryKey);
  const body = keyBody(query.queryKey);
  return !!wid && wids.includes(wid) && body.length === 1 && body[0] === "notifications" && query.state.dataUpdatedAt < now - RESYNC_AFTER_MS;
}

/**
 * Keeps the bell and the desktop badge equal to the server's: their lists are fetched again
 * when the window gets the focus, when the page shows again, when the network comes back
 * (after sleep, too) and when the realtime connection is live again, so an event missed while
 * away never leaves a count behind. Mounted once, with the shell.
 */
export function useBellResync() {
  const qc = useQueryClient();
  const wids = useBellWorkspaces();
  useEffect(() => {
    const resync = () => {
      const now = Date.now();
      void qc.invalidateQueries({ predicate: (query) => needsResync(query, wids, now) });
    };
    const onVisible = () => {
      if (document.visibilityState === "visible") resync();
    };
    window.addEventListener("focus", resync);
    window.addEventListener("online", resync);
    document.addEventListener("visibilitychange", onVisible);
    const unsubscribe = useRealtime.subscribe((s, prev) => {
      if (s.status === "live" && prev.status !== "live") resync();
    });
    return () => {
      window.removeEventListener("focus", resync);
      window.removeEventListener("online", resync);
      document.removeEventListener("visibilitychange", onVisible);
      unsubscribe();
    };
  }, [qc, wids]);
}

/** Mark read in workspace `wid`, whichever has the focus; applied first, rolled back on failure. */
export function useMarkReadIn() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ wid, body }: { wid: string; body: ReadBody }) => inWorkspace(wid, () => api.notifications.read(body)),
    onMutate: async ({ wid, body }) => {
      const key = inWorkspace(wid, () => qk.notifications);
      await qc.cancelQueries({ queryKey: key });
      const prev = qc.getQueryData<Notification[]>(key);
      if (prev) qc.setQueryData<Notification[]>(key, withRead(prev, body, new Date().toISOString()));
      return { prev, key };
    },
    onError: (_e, _b, ctx) => {
      if (ctx?.prev) qc.setQueryData(ctx.key, ctx.prev);
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.overview }),
  });
}

function subscribeVisibility(cb: () => void) {
  document.addEventListener("visibilitychange", cb);
  return () => document.removeEventListener("visibilitychange", cb);
}

/**
 * While a ticket, conversation or page is open in a visible tab, its unread notifications
 * are marked read: the ones there when it opens and any that arrive while it stays open.
 * Each id is tried once per open, so a failed request never loops.
 */
export function useMarkNotificationsReadOnOpen(kind: Subject, id: string) {
  const { data } = useQuery(q.notifications());
  const visible = useSyncExternalStore(subscribeVisibility, () => document.visibilityState !== "hidden", () => true);
  const markRead = useMarkNotificationsRead();
  const tried = useRef(new Set<string>());
  const ids = useMemo(() => unreadAbout(data, kind, id), [data, kind, id]);
  const key = ids.join(",");

  useEffect(() => {
    tried.current = new Set();
  }, [kind, id]);

  useEffect(() => {
    if (!visible) return;
    const todo = ids.filter((id) => !tried.current.has(id));
    if (!todo.length) return;
    todo.forEach((id) => tried.current.add(id));
    markRead.mutate({ ids: todo });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- `key` stands for `ids`
  }, [key, visible]);
}
