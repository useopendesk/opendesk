import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import "@/i18n";
import { ConfirmProvider } from "@/components/ui/confirm";
import { TooltipProvider } from "@/components/ui/tooltip";
import { api } from "@/lib/api/endpoints";
import type { OwnStatus, Workspace } from "@/lib/api/types";
import { qk } from "@/lib/queries";
import { useSession } from "@/lib/session";
import { FOCUS } from "@/lib/test/fixtures";
import Statuses from "./Statuses";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };

const parts: OwnStatus = { id: "s1", state: "on_hold", name: "Waiting for parts", color: "purple", position: 0 };
let host: HTMLDivElement;
let root: Root;
let qc: QueryClient;

const render = (role: "admin" | "agent") =>
  act(async () => {
    const ws = { id: FOCUS, name: "Acme", slug: "acme", settings: { status_labels: { pending: { label: "Asked" } } } } as unknown as Workspace;
    qc.setQueryData(qk.workspace, ws);
    qc.setQueryData(qk.ticketStatuses, [parts]);
    useSession.setState({ workspaceId: FOCUS, memberships: [{ workspace: ws, role }] });
    root.render(<QueryClientProvider client={qc}><TooltipProvider><ConfirmProvider><Statuses /></ConfirmProvider></TooltipProvider></QueryClientProvider>);
  });
const button = (name: string) => host.querySelector<HTMLElement>(`[aria-label="${name}"]`);
const type = (input: HTMLInputElement, value: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
const submit = () => act(async () => host.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));

beforeEach(() => {
  qc = new QueryClient({ defaultOptions: { queries: { enabled: false, retry: false } } });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  qc.clear();
  vi.restoreAllMocks();
});

it("adds a status under a step and refuses a name already used", async () => {
  const create = vi.spyOn(api.ticketStatuses, "create").mockResolvedValue({ id: "s2", state: "on_hold", name: "With the vendor", color: "violet", position: 1 });
  await render("admin");
  expect(host.textContent).toContain("Waiting for parts");
  await act(async () => button("Add a status under On hold")!.click());
  const input = button("Name of the new status") as HTMLInputElement;
  await type(input, "waiting for PARTS");
  await submit();
  expect(host.querySelector('[role="alert"]')!.textContent).toBe("Another status already has this name.");
  expect(create).not.toHaveBeenCalled();
  await type(input, "With the vendor");
  await submit();
  expect(create).toHaveBeenCalledWith({ state: "on_hold", name: "With the vendor", color: "violet" });
  expect(host.textContent).toContain("With the vendor");
});

it("keeps the form open when Escape closes the colours", async () => {
  await render("admin");
  await act(async () => button("Edit Waiting for parts")!.click());
  await act(async () => button("Colour for Waiting for parts")!.click());
  const swatch = document.querySelector<HTMLElement>('[data-radix-popper-content-wrapper] button')!;
  await act(async () => swatch.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
  expect(button("Name of Waiting for parts")).not.toBeNull();
  await act(async () => button("Name of Waiting for parts")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
  expect(button("Name of Waiting for parts")).toBeNull();
});

it("renames a built-in status and keeps the names of the others", async () => {
  const update = vi.spyOn(api.workspaces, "update").mockImplementation(async (p) => ({ ...qc.getQueryData<Workspace>(qk.workspace)!, ...p }) as Workspace);
  await render("admin");
  await act(async () => button("Edit New")!.click());
  await type(button("Name of New") as HTMLInputElement, "Inbox");
  await submit();
  expect(update.mock.calls[0][0]).toEqual({ settings: { status_labels: { pending: { label: "Asked" }, new: { label: "Inbox" } } } });
});

it("shows agents the statuses without a way to change them", async () => {
  await render("agent");
  expect(host.textContent).toContain("Asked");
  expect(button("Add a status under New")).toBeNull();
  expect(button("Edit New")).toBeNull();
});
