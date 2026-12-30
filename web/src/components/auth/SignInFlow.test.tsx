import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@/i18n";
import { installMock } from "@/mock";
import { db } from "@/mock/db";
import { api } from "@/lib/api/endpoints";
import type { AuthConfig } from "@/lib/api/types";
import { awaitEmailSignIn, awaitingEmailSignIn, onEmailSignInDone } from "@/lib/emailSignIn";
import { q } from "@/lib/queries";
import { finishedSignIn, lastSignIn, rememberSignIn, startedSignIn } from "@/lib/signInMethod";
import { SignInFlow } from "./SignInFlow";

vi.mock("@tanstack/react-router", async (real) => ({ ...(await real<object>()), useRouter: () => ({ history: { push: () => {} } }) }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The code boxes look for a password manager's badge over them; jsdom has no layout to look at.
document.elementFromPoint ??= () => null;

describe("sign-in flow", () => {
  installMock();
  let root: Root;
  let el: HTMLDivElement;
  const onDone = vi.fn(async () => {});

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    onDone.mockClear();
    el = document.createElement("div");
    document.body.appendChild(el);
    root = createRoot(el);
  });
  afterEach(() => {
    act(() => root.unmount());
    el.remove();
    vi.restoreAllMocks();
  });

  const mount = async (cfg: Partial<AuthConfig> = {}, props: { email?: string; mode?: "login" | "register" } = {}) => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(q.authConfig().queryKey, { ...(await api.auth.config()), ...cfg });
    await act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <SignInFlow mode={props.mode ?? "login"} title="Log in" subtitle="" email={props.email} onDone={onDone} passwordForm={() => <p>password form</p>} />
        </QueryClientProvider>,
      ),
    );
  };
  const button = (label: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.includes(label));
  const click = (label: string) => act(async () => button(label)!.click());
  const type = (value: string) =>
    act(async () => {
      const input = el.querySelector("input")!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const submit = () => act(async () => el.querySelector("form")!.requestSubmit());
  const see = (text: string) => vi.waitFor(() => expect(el.textContent).toContain(text), { timeout: 2000 });

  it("signs an address with an account in with the emailed code", async () => {
    await mount();
    await click("Continue with email");
    await type(db.users[0].email);
    await submit();
    await see("Check your email");
    expect(awaitingEmailSignIn()).toBe(true);
    await type("123456");
    await vi.waitFor(() => expect(onDone).toHaveBeenCalledTimes(1), { timeout: 2000 });
    expect(onDone.mock.calls[0]).toMatchObject([{ user: { email: db.users[0].email } }, "email", false]);
    expect(lastSignIn()).toBe("email");
    expect(awaitingEmailSignIn()).toBe(false);
  });

  it("asks a new address for a name, then opens the account", async () => {
    await mount({}, { email: "someone.new@example.com" });
    await submit();
    await see("Check your email");
    await type("123456");
    await see("What's your name?");
    await submit();
    await see("Tell us your name.");
    await type("Ada");
    await submit();
    await vi.waitFor(() => expect(onDone).toHaveBeenCalledTimes(1), { timeout: 2000 });
    expect(onDone.mock.calls[0]).toMatchObject([{ user: { name: "Ada", email: "someone.new@example.com" } }, "email", true]);
  });

  it("says when a code is wrong or too late and stays on the step", async () => {
    await mount({}, { email: "ada@example.com" });
    await submit();
    await see("Check your email");
    await type("000000");
    await see("That code isn't right.");
    await type("999999");
    await see("That code has expired.");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("follows with the second factor", async () => {
    await mount({}, { email: "mfa@example.com" });
    await submit();
    await see("Check your email");
    await type("123456");
    await see("Two-factor authentication");
  });

  it("refuses an address that can't be one", async () => {
    await mount({}, { email: "nope" });
    await submit();
    await see("Enter a valid email address.");
  });

  it("offers the way used last first, marked", async () => {
    rememberSignIn("google");
    await mount();
    expect(el.querySelector("button")!.textContent).toBe("Continue with GoogleLast used");
  });

  it("goes straight to the password when that was used last", async () => {
    rememberSignIn("password");
    await mount();
    expect(el.textContent).toContain("password form");
  });

  it("asks for a password where the server sends no codes", async () => {
    await mount({ email_code: false, providers: [] });
    expect(el.textContent).toContain("password form");
    expect(button("Email me a code")).toBeUndefined();
  });
});

describe("what this browser remembers", () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  it("remembers a provider only once it signed in", () => {
    startedSignIn("github");
    expect(lastSignIn()).toBeNull();
    finishedSignIn();
    expect(lastSignIn()).toBe("github");
  });

  it("waits for a sign-in email for ten minutes and keeps no secret", () => {
    awaitEmailSignIn("ada@example.com");
    expect(awaitingEmailSignIn()).toBe(true);
    expect(awaitingEmailSignIn(Date.now() + 11 * 60_000)).toBe(false);
    expect(Object.keys(JSON.parse(localStorage.getItem("od-email-sign-in")!))).toEqual(["email", "at"]);
  });

  it("hears another tab finish, not another tab starting", () => {
    const done = vi.fn();
    const stop = onEmailSignInDone(done);
    window.dispatchEvent(new StorageEvent("storage", { key: "od-email-sign-in", oldValue: null, newValue: "{}" }));
    expect(done).not.toHaveBeenCalled();
    window.dispatchEvent(new StorageEvent("storage", { key: "od-email-sign-in", oldValue: "{}", newValue: null }));
    expect(done).toHaveBeenCalledTimes(1);
    stop();
  });
});
