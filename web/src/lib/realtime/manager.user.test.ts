import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Envelope, Notification } from "../api/types";

vi.mock("../api/endpoints", () => ({
  api: {
    realtimeToken: () => Promise.resolve({ token: `x.${btoa(JSON.stringify({ wid: "w1" }))}.y`, url: "", expires_at: "" }),
    events: () => Promise.resolve({ data: [], latest_seq: 0, resync: false }),
    tickets: { typing: () => Promise.resolve() },
  },
}));
vi.mock(import("../api/client"), async (importOriginal) => ({ ...(await importOriginal()), getWorkspaceId: () => "w1" }));

import { inWorkspace } from "../api/client";
import { qk } from "../queries";
import { RealtimeManager } from "./manager";
import { setSocketFactory, type RtChannel, type RtSocket } from "./transport";

const handlers = new Map<string, (p: unknown) => void>();

function fakeSocket(): RtSocket {
  const reply = { receive: () => reply };
  return {
    connect: () => undefined,
    disconnect: () => undefined,
    onOpen: () => undefined,
    onClose: () => undefined,
    onError: () => undefined,
    isConnected: () => true,
    channel: (topic: string): RtChannel => ({
      join: () => reply,
      leave: () => reply,
      on: (event, cb) => {
        handlers.set(`${topic}/${event}`, cb);
        return 0;
      },
      off: () => undefined,
      push: () => reply,
      onError: () => undefined,
      onClose: () => undefined,
    }),
  };
}

const note = (id: string, read_at: string | null = null): Notification =>
  ({ id, type: "customer_replied", ticket: null, data: {}, read_at, created_at: "2026-12-16T09:00:00Z" }) as Notification;

// The gateway pushes envelopes without `topics` (contracts/realtime.md): the user channel is what says they are the user's.
const userEvent = (id: string, type: string, data: object): Envelope =>
  ({ id, seq: 0, workspace_id: "w1", type, visibility: "private", data, occurred_at: "2026-12-16T10:00:00Z" }) as unknown as Envelope;

describe("RealtimeManager user channel", () => {
  let m: RealtimeManager;
  let qc: QueryClient;
  const key = () => inWorkspace("w1", () => qk.notifications);
  const unread = () => qc.getQueryData<Notification[]>(key())?.filter((n) => !n.read_at).map((n) => n.id);

  beforeEach(async () => {
    handlers.clear();
    setSocketFactory(() => fakeSocket());
    qc = new QueryClient();
    qc.setQueryData(key(), [note("n1"), note("n2"), note("n3")]);
    m = new RealtimeManager({ qc, workspaceId: "w1", userId: "u1" });
    await m.start();
  });
  afterEach(() => m.stop());

  const push = (env: Envelope) => handlers.get("user:u1/event")!(env);

  it("lowers the bell and the badge when notifications are read in another window or on another device", () => {
    push(userEvent("e1", "notification.read", { ids: ["n1"], read_at: "2026-12-16T10:00:00Z" }));
    expect(unread()).toEqual(["n2", "n3"]);
  });

  it("drops notifications removed elsewhere", () => {
    push(userEvent("e2", "notification.deleted", { ids: ["n2"] }));
    expect(qc.getQueryData<Notification[]>(key())?.map((n) => n.id)).toEqual(["n1", "n3"]);
  });
});
