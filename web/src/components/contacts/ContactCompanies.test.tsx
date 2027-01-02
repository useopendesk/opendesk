import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { act, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { loadAgentCatalogs } from "@/i18n";
import { TooltipProvider } from "@/components/ui/tooltip";
import { api } from "@/lib/api/endpoints";
import type { CompanyRef, Contact } from "@/lib/api/types";
import { ContactCompanies, ContactCompaniesField, type Companies } from "./ContactCompanies";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeAll(() => loadAgentCatalogs("en"));
beforeEach(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  Element.prototype.scrollIntoView ??= () => {};
  vi.spyOn(api.companies, "search").mockResolvedValue({ data: [co("a", "Acme"), co("d", "Delta")], next_cursor: null } as never);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  document.body.innerHTML = "";
  vi.restoreAllMocks();
});

const co = (id: string, name: string): CompanyRef => ({ id, name, domain: "" });
const click = (el: Element) => act(async () => el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
const button = (name: string) => [...document.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") ?? b.textContent) === name)!;

async function show(node: ReactNode) {
  const router = createRouter({ routeTree: createRootRoute({ component: () => node }), history: createMemoryHistory({ initialEntries: ["/"] }) });
  await act(async () => {
    await router.load();
    root.render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>
          <RouterProvider router={router as never} />
        </TooltipProvider>
      </QueryClientProvider>,
    );
  });
}

describe("a contact's companies", () => {
  it("show the primary in a list row, with the others one click away", async () => {
    const opened = vi.fn();
    const c = { company: co("a", "Acme"), companies: [co("b", "Beta"), co("c", "Ceta")] } as unknown as Contact;
    await show(
      <div onClick={opened}>
        <ContactCompanies c={c} />
      </div>,
    );
    expect(host.textContent).toContain("Acme");
    expect(host.textContent).not.toContain("Beta");
    await click(button("+2 Other companies"));
    expect([...document.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["/companies/b", "/companies/c"]);
    expect(opened).not.toHaveBeenCalled();
  });

  it("swap when another is made the primary, and removing the primary leaves none", async () => {
    let value: Companies = { primary: co("a", "Acme"), others: [co("b", "Beta"), co("c", "Ceta")] };
    function Form() {
      const [v, setV] = useState(value);
      value = v;
      return <ContactCompaniesField value={v} onChange={setV} />;
    }
    const names = () => [value.primary?.name ?? "-", ...value.others.map((o) => o.name)];
    await show(<Form />);
    await click([...document.querySelectorAll("button")].filter((b) => b.textContent === "Make primary")[1]!);
    expect(names()).toEqual(["Ceta", "Beta", "Acme"]);
    await click(button("Remove Ceta"));
    expect(names()).toEqual(["-", "Beta", "Acme"]);
    expect(host.textContent).toContain("Pick the one their tickets");

    // The list offers only companies they are not in yet; added beside others, it is no primary.
    await click(button("Add company"));
    await vi.waitFor(() => expect(document.querySelectorAll("[cmdk-item]").length).toBe(1));
    await click(document.querySelector("[cmdk-item]")!);
    expect(names()).toEqual(["-", "Beta", "Acme", "Delta"]);
    for (const n of ["Beta", "Acme", "Delta"]) await click(button(`Remove ${n}`));
    await click(button("Add company"));
    await vi.waitFor(() => expect(document.querySelectorAll("[cmdk-item]").length).toBe(2));
    await click(document.querySelector("[cmdk-item]")!);
    expect(names()).toEqual(["Acme"]);
  });
});
