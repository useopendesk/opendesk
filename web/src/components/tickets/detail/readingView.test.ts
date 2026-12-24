import { expect, it } from "vitest";
import type { Message } from "@/lib/api/types";
import { readingOf } from "./TicketDetail";

const msg = (id: string) => ({ id }) as Message;

it("shows a message picked in the list alone, or in the whole ticket at the member's choice", () => {
  const all = [msg("m1"), msg("n1"), msg("m2")];
  expect(readingOf(all, "n1", "message")).toEqual({ picked: all[1], solo: all[1] });
  expect(readingOf(all, "n1", "conversation")).toEqual({ picked: all[1], solo: undefined });
  // Opened from its row, at its draft line, at a message that is gone, or with only one message: the whole ticket, no switch.
  for (const picked of [null, "draft", "gone"]) expect(readingOf(all, picked, "message")).toEqual({ picked: undefined, solo: undefined });
  expect(readingOf([msg("m1")], "m1", "message")).toEqual({ picked: undefined, solo: undefined });
  expect(readingOf(undefined, "m1", "message")).toEqual({ picked: undefined, solo: undefined });
});
