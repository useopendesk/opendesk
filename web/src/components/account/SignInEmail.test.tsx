import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import "@/i18n";
import { ApiError } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { EmailChange, User } from "@/lib/api/types";
import { useSession } from "@/lib/session";
import { SignInEmail } from "./SignInEmail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };

vi.mock("@tanstack/react-router", async (load) => ({ ...await load<typeof import("@tanstack/react-router")>(), useNavigate: () => () => {} }));

const user = { id: "u1", email: "maya@old.example", name: "Maya", email_verified: true, totp_enabled: false } as User;
const waiting = (pending: string | null): EmailChange => ({ email: user.email, pending_email: pending, expires_at: null });

let unmount = () => {};
async function render(u: User = user) {
  useSession.setState({ user: u });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => root.render(<QueryClientProvider client={qc}><SignInEmail /></QueryClientProvider>));
  await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
  unmount = () => act(() => { root.unmount(); host.remove(); qc.clear(); });
}
const button = (label: string) => [...document.querySelectorAll("button")].find((b) => b.textContent === label);
const click = (label: string) => act(async () => { button(label)!.click(); await new Promise((r) => setTimeout(r, 0)); });
function type(selector: string, value: string) {
  const el = document.querySelector<HTMLInputElement>(selector)!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
  return act(async () => { el.dispatchEvent(new Event("input", { bubbles: true })); });
}

beforeEach(() => { vi.spyOn(api.me, "email").mockResolvedValue(waiting(null)); });
afterEach(() => { unmount(); vi.restoreAllMocks(); });

it("asks for the password, shows the address that waits, and cancels it", async () => {
  const change = vi.spyOn(api.me, "changeEmail").mockResolvedValue(waiting("maya@new.example"));
  const cancel = vi.spyOn(api.me, "cancelEmailChange").mockResolvedValue(undefined);
  await render();
  await click("Change");
  await type('input[type="email"]', " maya@new.example ");
  await type('input[type="password"]', "correct horse");
  await click("Send the link");
  expect(change).toHaveBeenCalledWith({ email: "maya@new.example", password: "correct horse", code: undefined });
  expect(document.body.textContent).toContain("Waiting for you to open the link we sent to maya@new.example.");
  expect(document.body.textContent).toContain("maya@old.example");
  await click("Cancel the change");
  expect(cancel).toHaveBeenCalledOnce();
  expect(button("Change")).toBeTruthy();
});

it("needs a code with two-factor authentication on, and keeps the dialog open when it is wrong", async () => {
  const change = vi.spyOn(api.me, "changeEmail").mockRejectedValue(new ApiError({ status: 401, code: "invalid_code", detail: "no" } as never));
  await render({ ...user, totp_enabled: true });
  await click("Change");
  await type('input[type="email"]', "maya@new.example");
  await type('input[type="password"]', "correct horse");
  expect((button("Send the link") as HTMLButtonElement).disabled).toBe(true);
  await type('input[autocomplete="one-time-code"]', "123456");
  await click("Send the link");
  expect(change.mock.calls[0][0].code).toBe("123456");
  expect(document.body.textContent).toContain("That password or code is not right.");
});

it("takes over the new address once its link was opened elsewhere", async () => {
  vi.mocked(api.me.email).mockResolvedValue({ email: "maya@new.example", pending_email: null, expires_at: null });
  vi.spyOn(api.me, "get").mockResolvedValue({ user: { ...user, email: "maya@new.example" }, memberships: [] });
  await render();
  expect(useSession.getState().user?.email).toBe("maya@new.example");
});
