import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import "@/i18n";
import type { Integration, IntegrationProvider } from "@/lib/api/types";
import { ConnectDialog } from "./integrations";

const create = vi.fn();
const authorize = vi.fn();
vi.mock("@/lib/api/endpoints", () => ({ api: { integrations: { create: (...a: unknown[]) => create(...a), authorize: (...a: unknown[]) => authorize(...a) } } }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let unmount = () => {};
afterEach(async () => {
  await act(async () => unmount());
  document.body.innerHTML = "";
  create.mockReset();
  authorize.mockReset();
});

const createUrl = "https://api.slack.com/apps?new_app=1&manifest_json=%7B%7D";
const slack: IntegrationProvider = { key: "slack", name: "Slack", category: "chat", description: "Post.", url: "https://mcp.slack.com/mcp", auth: "oauth", own_app: { create_url: createUrl }, starters: [] };

async function mount(provider: IntegrationProvider, again?: Integration) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  unmount = () => root.unmount();
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <ConnectDialog provider={provider} again={again} onClose={() => {}} onConnected={() => {}} />
      </QueryClientProvider>,
    ),
  );
}

async function type(i: number, value: string) {
  const el = document.querySelectorAll<HTMLInputElement>("[role=dialog] input")[i]!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
const go = () => act(async () => [...document.querySelectorAll("button")].find((b) => b.textContent === "Continue to Slack")!.click());

it("opens the product's filled-in page and signs in with the pasted app", async () => {
  create.mockReturnValue(new Promise(() => {}));
  await mount(slack);
  expect(document.querySelector<HTMLAnchorElement>("[role=dialog] a")!.href).toBe(createUrl);
  await type(0, " 1.2 ");
  await go();
  expect(create).not.toHaveBeenCalled();
  expect(document.body.textContent).toContain("Paste the app’s client ID and client secret.");
  await type(1, "shh");
  await go();
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ provider: "slack", client_id: "1.2", client_secret: "shh" }));
});

it("gives an existing connection another app instead of adding a second one", async () => {
  authorize.mockReturnValue(new Promise(() => {}));
  await mount(slack, { id: "i1" } as Integration);
  await type(0, "3.4");
  await type(1, "new");
  await go();
  expect(authorize).toHaveBeenCalledWith("i1", { client_id: "3.4", client_secret: "new" });
  expect(create).not.toHaveBeenCalled();
});

it("asks for no app where the instance has one", async () => {
  await mount({ ...slack, own_app: undefined });
  expect(document.querySelectorAll("[role=dialog] input")).toHaveLength(0);
});
