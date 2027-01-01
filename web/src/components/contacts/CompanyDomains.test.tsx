import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { TooltipProvider } from "@/components/ui/tooltip";
import type { Company } from "@/lib/api/types";
import { cleanDomains, CompanyDomains, CompanyDomainsField } from "./CompanyDomains";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  document.body.innerHTML = "";
});

const inputs = () => [...host.querySelectorAll("input")];
const button = (name: string) => [...host.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") ?? b.textContent) === name);
const click = (b: Element | undefined) => act(async () => b!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
const type = (el: HTMLInputElement, text: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });

describe("the company form's domains", () => {
  const submitted = vi.fn();
  async function mount(start: string[]) {
    submitted.mockClear();
    const seen = { now: start };
    function Harness() {
      const [value, setValue] = useState(start);
      seen.now = value;
      return (
        <TooltipProvider>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              submitted();
            }}
          >
            <CompanyDomainsField value={value} onChange={setValue} />
          </form>
        </TooltipProvider>
      );
    }
    await act(async () => root.render(<Harness />));
    return seen;
  }

  it("shows one empty row for a company without a domain, with nothing to remove", async () => {
    const list = await mount([]);
    expect(inputs().map((i) => i.value)).toEqual([""]);
    expect(button("Remove")).toBeUndefined();
    await type(inputs()[0]!, "acme.com");
    expect(list.now).toEqual(["acme.com"]);
    expect(host.textContent).toContain("Primary");
  });

  it("adds a row with the button or Enter, and uses an empty one first", async () => {
    await mount(["acme.com"]);
    await click(button("Add domain"));
    expect(inputs()).toHaveLength(2);
    expect(document.activeElement).toBe(inputs()[1]);
    await click(button("Add domain"));
    expect(inputs()).toHaveLength(2);

    await type(inputs()[1]!, "acme.io");
    await act(async () => inputs()[1]!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    expect(inputs()).toHaveLength(3);
    expect(document.activeElement).toBe(inputs()[2]);
    expect(submitted).not.toHaveBeenCalled();
  });

  it("makes another domain the primary by swapping the two, and removes any row", async () => {
    const list = await mount(["acme.com", "acme.io", "acme.dev"]);
    await click([...host.querySelectorAll("button")].filter((b) => b.textContent === "Make primary")[1]);
    expect(list.now).toEqual(["acme.dev", "acme.io", "acme.com"]);
    await click(button("Remove acme.dev"));
    expect(list.now).toEqual(["acme.io", "acme.com"]);
    await click(button("Remove acme.com"));
    await click(button("Remove acme.io"));
    expect(inputs().map((i) => i.value)).toEqual([""]);
  });

  it("stops at 21", async () => {
    await mount(Array.from({ length: 21 }, (_, i) => `d${i}.com`));
    expect((button("Add domain") as HTMLButtonElement).disabled).toBe(true);
  });

  it("saves no blanks and no repeats", () => {
    expect(cleanDomains([" Acme.com ", "", "acme.com", "acme.io"])).toEqual(["acme.com", "acme.io"]);
  });
});

describe("a company's domains in a list row", () => {
  it("shows the primary, and opens the others without opening the company", async () => {
    const opened = vi.fn();
    const c = { domain: "acme.com", domains: ["acme.com", "acme.io", "acme.dev"] } as Company;
    await act(async () =>
      root.render(
        <div onClick={opened}>
          <CompanyDomains c={c} />
        </div>,
      ),
    );
    expect(host.textContent).toBe("acme.com+2");
    expect(document.body.textContent).not.toContain("acme.io");
    await click(host.querySelector("button")!);
    expect(document.body.textContent).toContain("acme.io");
    expect(document.body.textContent).toContain("acme.dev");
    expect(opened).not.toHaveBeenCalled();
  });

  it("has nothing to open for one domain", async () => {
    await act(async () => root.render(<CompanyDomains c={{ domain: "acme.com", domains: ["acme.com"] } as Company} />));
    expect(host.querySelector("button")).toBeNull();
  });
});
