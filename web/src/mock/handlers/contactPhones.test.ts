import { beforeAll, describe, expect, it } from "vitest";
import type { Contact } from "@/lib/api/types";
import { db } from "../db";
import { installMock } from "../index";
import { dispatch } from "../router";

async function call(method: string, path: string, body?: unknown) {
  const r = await dispatch(`http://mock${path}`, {
    method,
    body: body !== undefined ? JSON.stringify(body) : undefined,
    headers: { "OD-Workspace": db.workspaces[0]!.workspace.id },
  });
  return { status: r.status, body: r.status === 204 ? null : await r.json() };
}

describe("mock contact phones", () => {
  installMock();
  let id = "";
  const set = async (body: unknown) => {
    const r = await call("PATCH", `/v1/contacts/${id}`, body);
    expect(r.status).toBe(200);
    return [r.body.phone, ...r.body.phones];
  };
  beforeAll(async () => {
    id = (await call("POST", "/v1/contacts", { name: "Jane", phone: "+32 470 12 34 56", phones: ["+1 (555) 010-0199"] })).body.id;
  });

  it("keeps a number once, and never loses one to a new primary", async () => {
    expect(await set({ add_phones: ["0032470123456", "02/555.01.00"] })).toEqual(["+32 470 12 34 56", "+1 (555) 010-0199", "02/555.01.00"]);
    expect(await set({ phone: "02/555.01.00" })).toEqual(["02/555.01.00", "+1 (555) 010-0199", "+32 470 12 34 56"]);
    expect(await set({ phone: "" })).toEqual(["+1 (555) 010-0199", "+32 470 12 34 56"]);
    expect(await set({ remove_phones: ["15550100199"] })).toEqual(["+32 470 12 34 56"]);
    expect(await set({ phone: "+32 470 12 34 56", phones: ["+1 555 010 0199"] })).toEqual(["+32 470 12 34 56", "+1 555 010 0199"]);
    expect((await call("PATCH", `/v1/contacts/${id}`, { add_phones: ["nope"] })).status).toBe(422);
  });

  it("finds the contact by any number, however it is typed", async () => {
    for (const q of ["0470 12 34", "+15550100199", "555-010"]) {
      const r = await call("GET", `/v1/contacts?q=${encodeURIComponent(q)}`);
      expect((r.body.data as Contact[]).map((c) => c.id)).toContain(id);
    }
    expect((await call("GET", "/v1/contacts?q=0470129999")).body.data).toEqual([]);
  });

  it("merges every number into the contact that stays", async () => {
    const other = (await call("POST", "/v1/contacts", { name: "Jane at work", phone: "+32 2 555 01 00", phones: ["0032 470 12 34 56"] })).body.id;
    const r = await call("POST", `/v1/contacts/${other}/merge`, { into: id });
    expect([r.body.phone, ...r.body.phones]).toEqual(["+32 470 12 34 56", "+1 555 010 0199", "+32 2 555 01 00"]);
  });
});
