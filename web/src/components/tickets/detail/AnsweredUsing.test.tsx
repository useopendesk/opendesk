import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { AnsweredUsing, answeredUsing } from "./AnsweredUsing";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, params, search: _s, ...rest }: { to: string; params: { articleId: string }; search: unknown }) => <a href={to.replace("$articleId", params.articleId)} {...rest} />,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(async () => {
  await act(async () => root.unmount());
  el.remove();
});

const render = (data: Record<string, unknown>) => act(async () => root.render(<AnsweredUsing data={data} />));
const items = () => [...el.querySelectorAll("li")].map((li) => li.textContent);

describe("what an answer used", () => {
  it("names articles, procedures and tools, and opens an article", async () => {
    const article = { kind: "article", id: "a1", title: "Download invoices", url: "https://help.example.com/a" };
    await render({ sources: [article, article], procedures: [{ id: "p1", name: "Billing" }], tools: ["List invoices"], tool_use: [{ server: "Shop", name: "List invoices", calls: 2, failed: 0 }] });
    expect(items()).toEqual(["Download invoices", "Billing", "Shop: List invoices×2"]);
    expect(el.querySelector("a")?.getAttribute("href")).toBe("/kb/articles/a1");
  });

  it("says when a tool failed", async () => {
    await render({ tool_use: [{ server: "Shop", name: "Get order", calls: 1, failed: 1 }, { server: "CRM", name: "Find", calls: 3, failed: 1 }] });
    expect(items()).toEqual(["Shop: Get order· failed", "CRM: Find· 1 of 3 failed"]);
  });

  it("links a page only by its web address", async () => {
    await render({ sources: [{ kind: "page", id: "1", title: "Pricing", url: "https://example.com/pricing" }, { kind: "page", id: "2", title: "Odd", url: "javascript:alert(1)" }, { kind: "snippet", id: "3", title: "Hours", url: null }] });
    expect(items()).toEqual(["Pricing", "Odd", "Hours"]);
    expect([...el.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["https://example.com/pricing"]);
  });

  it("reads answers from before tool_use, and shows nothing when nothing was used", async () => {
    expect(answeredUsing({ tools: ["Get order", "Get order"] })).toMatchObject([{ name: "Get order", calls: 2 }]);
    expect(answeredUsing({ sources: [], tools: [1, null, ""] })).toEqual([]);
    await render({});
    expect(el.innerHTML).toBe("");
  });

  it("leaves a procedure run's steps to the run's own line", () => {
    expect(answeredUsing({ via: "procedure", procedures: [{ id: "p", name: "Refund" }], tools: ["set_priority"] })).toEqual([]);
  });
});
