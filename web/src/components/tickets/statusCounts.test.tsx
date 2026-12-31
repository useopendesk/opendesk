import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "@/components/ui/tooltip";
import { i18n, loadAgentCatalogs } from "@/i18n";
import type { TicketCounts } from "@/lib/api/types";
import { filterableStates, folderById, listQuery, parseInboxSearch, type InboxSearch } from "@/lib/folders";
import { qk } from "@/lib/queries";
import { useSession } from "@/lib/session";
import { stateMatches } from "@/lib/ticketCache";
import { RowStatuses } from "./RowStatuses";
import { StatusFilter, toggleStatus } from "./StatusFilter";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const own = { id: "look", name: "Needs a second look", color: "pink", state: "in_progress" as const, position: 0 };
const cleanups: (() => Promise<void>)[] = [];

beforeAll(() => loadAgentCatalogs("en"));
beforeEach(async () => {
  await i18n.changeLanguage("en");
  localStorage.clear();
  vi.stubGlobal("scrollTo", () => {});
  useSession.setState({ workspaceId: "w1", user: { id: "u1" } as never });
});
afterEach(async () => {
  for (const c of cleanups.splice(0)) await c();
  vi.unstubAllGlobals();
  useSession.setState({ workspaceId: null, user: null });
});

async function render(node: ReactNode, path = "/inbox/open", counts?: Partial<TicketCounts>) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(qk.ticketStatuses, [own]);
  qc.setQueryData(qk.workspace, { settings: {} } as never);
  qc.setQueryData(qk.counts, counts as TicketCounts);
  const rootRoute = createRootRoute({ component: () => <>{node}<Outlet /></> });
  const inbox = createRoute({ getParentRoute: () => rootRoute, path: "/inbox/$folder/{-$ticketId}", validateSearch: parseInboxSearch, component: () => null });
  const router = createRouter({ routeTree: rootRoute.addChildren([inbox]), history: createMemoryHistory({ initialEntries: [path] }) });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  cleanups.push(async () => {
    await act(async () => root.unmount());
    host.remove();
  });
  await router.load();
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <TooltipProvider>
          <RouterProvider router={router} />
        </TooltipProvider>
      </QueryClientProvider>,
    ),
  );
  return { host, router };
}

const counts = { states: { "ticket_folder:mine": { pending: 2, new: 1, look: 1, in_progress: 3 }, "ticket_folder:unassigned": { new: 4 } } };
const row = (folder: "mine" | "unassigned" | "open") => (
  <RowStatuses folder={folder} place="inbox" rail={false} name="My tickets">
    {(yields) => <span data-yields={yields}>My tickets</span>}
  </RowStatuses>
);
const links = (host: HTMLElement) => [...host.querySelectorAll("a")].map((a) => [a.textContent, a.getAttribute("href")]);

const unfold = (host: HTMLElement) => act(async () => host.querySelector<HTMLButtonElement>("button[aria-expanded]")!.click());

it("My tickets unfolds into its statuses with their counts in menu order, each a link to that list", async () => {
  const { host, router } = await render(row("mine"), "/inbox/mine", counts);
  await unfold(host);
  expect(links(host)).toEqual([
    ["New1", "/inbox/mine?state=new"],
    ["In progress3", "/inbox/mine?state=in_progress"],
    ["Needs a second look1", "/inbox/mine?state=look"],
    ["Pending2", "/inbox/mine?state=pending"],
  ]);
  expect(host.querySelector("[data-yields]")?.getAttribute("data-yields")).toBe("false");
  await act(async () => host.querySelectorAll("a")[3].click());
  expect(router.state.location.search).toEqual({ state: "pending" });
  // The status open lights up in place of the row.
  expect(host.querySelector("[data-yields]")?.getAttribute("data-yields")).toBe("true");
  expect(host.querySelector('a[data-status="active"]')?.textContent).toBe("Pending2");
});

it("starts folded with a number per status, and remembers being unfolded; other folders have none", async () => {
  const expanded = (host: HTMLElement) => host.querySelector("button[aria-expanded]")?.getAttribute("aria-expanded");
  const first = await render(row("mine"), "/inbox/mine", counts);
  expect(expanded(first.host)).toBe("false");
  expect([...first.host.querySelectorAll("a")].map((a) => [a.getAttribute("aria-label"), a.textContent])).toEqual([["New 1", "1"], ["In progress 3", "3"], ["Needs a second look 1", "1"], ["Pending 2", "2"]]);
  await act(async () => first.host.querySelectorAll("a")[3].click());
  expect(first.router.state.location.search).toEqual({ state: "pending" });
  // Folded, the row keeps its light.
  expect(first.host.querySelector("[data-yields]")?.getAttribute("data-yields")).toBe("false");
  await unfold(first.host);
  expect(expanded((await render(row("mine"), "/inbox/mine", counts)).host)).toBe("true");
  expect(expanded((await render(row("unassigned"), "/inbox/mine", counts)).host)).toBe("false");
  expect((await render(row("open"), "/inbox/mine", counts)).host.querySelector("button")).toBeNull();
});

async function filter(search: InboxSearch, by: Record<string, number> | undefined, total?: number) {
  const onSearch = vi.fn();
  const { host } = await render(<StatusFilter counts={by} total={total} search={search} onSearch={onSearch} />);
  return { onSearch, buttons: [...host.querySelectorAll("button")] };
}

it("offers a list's statuses with their counts, and picks one or all of them", async () => {
  const { buttons, onSearch } = await filter({ tag: "vip", state: "pending" }, { pending: 2, new: 1 }, 3);
  expect(buttons.map((b) => [b.textContent, b.getAttribute("aria-pressed")])).toEqual([["All3", "false"], ["New1", "false"], ["Pending2", "true"]]);
  await act(async () => buttons[1].click());
  expect(onSearch).toHaveBeenLastCalledWith({ tag: "vip", state: "new" });
  await act(async () => buttons[0].click());
  expect(onSearch).toHaveBeenLastCalledWith({ tag: "vip", state: undefined });
  await act(async () => buttons[2].click());
  expect(onSearch).toHaveBeenLastCalledWith({ tag: "vip", state: undefined });
});

it("shows no statuses where there is one, unless one is picked", async () => {
  expect((await filter({}, { new: 4 }, 4)).buttons).toHaveLength(0);
  expect((await filter({}, undefined)).buttons).toHaveLength(0);
  // A picked status with no ticket left still shows, to take it off.
  expect((await filter({ state: "look" }, { new: 4 }, 4)).buttons.map((b) => b.textContent)).toEqual(["All4", "New4", "Needs a second look0"]);
});

it("filters by the status alone, without the workspace's own in it", () => {
  const mine = folderById("mine")!.query;
  expect(listQuery(mine, { state: "in_progress,look" })).toEqual({ assignee: "me", state: ["only:in_progress", "look"] });
  // Solved tickets of mine can be asked for; a folder of one status keeps to it.
  expect(filterableStates(mine)).toContain("solved");
  expect(filterableStates(folderById("pending")!.query)).toEqual(["pending", "on_hold"]);
  expect(filterableStates(folderById("new")!.query)).toEqual(["new"]);
  expect(listQuery(folderById("pending")!.query, { state: "on_hold" })).toEqual({ status: ["pending", "on_hold"], state: ["only:on_hold"] });

  const t = { status: "open", progress: "in_progress", custom_status: null } as const;
  const inOwn = { ...t, custom_status: { id: "look", name: "Needs a second look", color: "pink" } };
  expect([stateMatches(["only:in_progress"], t), stateMatches(["only:in_progress"], inOwn), stateMatches(["in_progress"], inOwn), stateMatches(["look"], inOwn)]).toEqual([true, false, true, true]);
  expect(toggleStatus({ state: "new" }, "look").state).toBe("new,look");
  expect(toggleStatus({ state: "new" }, "new").state).toBeUndefined();
});
