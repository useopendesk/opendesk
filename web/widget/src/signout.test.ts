// The visitor signs out from the widget's home screen: their session ends on the server, this
// browser forgets it, and the widget starts over as a new visitor with nothing of the old one.
// A visitor the host page signed in (user_id) is signed out by the page, never here.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Controller } from "./controller";
import { createMock, demoConfig } from "./mock";

describe("sign out", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  const setup = async (o: { lazyContact?: boolean } = {}) => {
    const mock = createMock({ seed: "empty", latency: 5, ...o });
    const c = new Controller({ base: "https://mock.invalid", key: "wk_demo", fetcher: mock.fetch, socketFactory: mock.socket, persist: false });
    return { mock, c };
  };
  const boot = async (c: Controller) => {
    const b = c.boot(demoConfig("wk_demo"));
    await vi.advanceTimersByTimeAsync(100);
    await b;
  };

  it("ends the session and starts over as a new visitor", async () => {
    const { mock, c } = await setup();
    await boot(c);
    const sent = c.captureEmail("Ada", "ada@example.com");
    await vi.advanceTimersByTimeAsync(100);
    await sent;
    c.newConversation();
    const msg = c.send("Where is my order?", []);
    await vi.advanceTimersByTimeAsync(100);
    await msg;
    const before = c.store.get().session!;
    expect(c.store.get().conversations).toHaveLength(1);
    expect(c.canSignOut()).toBe(true);
    const said: string[] = [];
    c.announce = (text) => said.push(text);

    const out = c.signOut();
    await vi.advanceTimersByTimeAsync(100);
    await out;
    const s = c.store.get();
    expect(mock.sessionsEnded).toBe(1);
    expect(s.session?.contact?.id).not.toBe(before.contact?.id);
    expect(s.session?.contact?.email).toBeNull();
    expect(s.view).toBe("home");
    expect(s.active).toBeNull();
    expect(s.conversations).toEqual([]);
    expect(s.messages).toEqual({});
    expect(said).toEqual(["You're signed out"]);
    mock.dispose();
    c.stop();
  });

  it("is not offered before the visitor has a contact", async () => {
    const { mock, c } = await setup({ lazyContact: true });
    await boot(c);
    expect(c.store.get().session?.contact).toBeNull();
    expect(c.canSignOut()).toBe(false);
    await c.signOut();
    expect(mock.sessionsEnded).toBe(0);
    mock.dispose();
    c.stop();
  });

  it("leaves a visitor the host page signed in to the page's shutdown", async () => {
    const { mock, c } = await setup();
    const who = c.identify({ user_id: "u_1", user_hash: "00" });
    await who;
    await boot(c);
    expect(c.store.get().session?.contact).not.toBeNull();
    expect(c.canSignOut()).toBe(false);
    await c.signOut();
    expect(mock.sessionsEnded).toBe(0);
    mock.dispose();
    c.stop();
  });
});
