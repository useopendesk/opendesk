import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { TooltipProvider } from "@/components/ui/tooltip";
import { api } from "@/lib/api/endpoints";
import type { Contact, Page } from "@/lib/api/types";
import { cleanPhones, ContactPhones, ContactPhonesField } from "./ContactPhones";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  vi.spyOn(api.phone, "connections").mockResolvedValue({ data: [] } as never);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  document.body.innerHTML = "";
  vi.restoreAllMocks();
});

const show = (node: ReactNode) =>
  act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>{node}</TooltipProvider>
      </QueryClientProvider>,
    ),
  );
const person = (id: string, name: string, phone: string, phones: string[] = []) => ({ id, name, email: null, emails: [], phone, phones }) as unknown as Contact;

describe("a contact's phone numbers", () => {
  it("are saved without blanks, and a number once however it is written", () => {
    expect(cleanPhones([" +32 470 12 34 56 ", "", "0032 (0)470 12 34 56", "+1 555 0100", "ask reception", "Ask reception"])).toEqual(["+32 470 12 34 56", "+1 555 0100", "ask reception"]);
  });

  it("show the primary in a list row, with the others one click away to call", async () => {
    const opened = vi.fn();
    await show(
      <div onClick={opened}>
        <ContactPhones c={person("c1", "Jane", "+32 470 12 34 56", ["+1 555 0100", "02/555.01.00"])} />
      </div>,
    );
    expect(host.textContent).toBe("+32 470 12 34 56+2");
    await act(async () => host.querySelector("button")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
    expect([...document.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["tel:+15550100", "tel:025550100"]);
    expect(opened).not.toHaveBeenCalled();
  });

  it("say in the form who else has a number", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const search = vi.spyOn(api.contacts, "search").mockResolvedValue({
      data: [person("me", "Me", "+1 628 555 0160"), person("c2", "Kofi", "+49 30 1", ["001 628 555 0160"]), person("c3", "Close", "+1 628 555 01601")],
    } as unknown as Page<Contact>);
    function Form() {
      const [value, setValue] = useState(["+1 628 555 0160", ""]);
      return <ContactPhonesField contactId="me" value={value} onChange={setValue} />;
    }
    await show(<Form />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(600);
    });
    vi.useRealTimers();
    await vi.waitFor(() => expect(host.textContent).toContain("Also on Kofi"));
    expect(host.textContent).not.toContain("Close");
    expect(search).toHaveBeenCalledTimes(1); // nothing is looked up for the empty row
  });
});
