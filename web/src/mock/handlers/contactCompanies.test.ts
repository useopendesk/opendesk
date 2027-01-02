import { beforeAll, describe, expect, it } from "vitest";
import type { Company, Contact } from "@/lib/api/types";
import { companiesOf } from "../contactCompanies";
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

describe("mock contact companies", () => {
  installMock();
  let id = "";
  let [a, b, c] = ["", "", ""];
  const names = (x: Contact) => [x.company?.name ?? "-", ...x.companies.map((co) => co.name)];
  const set = async (body: unknown) => {
    const r = await call("PATCH", `/v1/contacts/${id}`, body);
    expect(r.status).toBe(200);
    return names(r.body);
  };
  const people = async (company: string) => ((await call("GET", `/v1/contacts?limit=100&company_id=${company}`)).body.data as Contact[]).map((x) => x.id);
  beforeAll(async () => {
    [a, b, c] = (await Promise.all(["A", "B", "C"].map(async (name) => ((await call("POST", "/v1/companies", { name })).body as Company).id))) as [string, string, string];
    id = (await call("POST", "/v1/contacts", { name: "Jane", company_id: a, company_ids: [b] })).body.id;
  });

  it("swaps the primary with another, and clearing it makes no other one the primary", async () => {
    expect(await set({ add_company_ids: [c, a, b] })).toEqual(["A", "B", "C"]);
    expect(await set({ company_id: c })).toEqual(["C", "B", "A"]);
    expect(await set({ company_id: null })).toEqual(["-", "B", "A"]);
    expect(await set({ add_company_ids: [c] })).toEqual(["-", "B", "A", "C"]);
    expect(await set({ company_id: a, company_ids: [b, a] })).toEqual(["A", "B"]);
    expect(await set({ remove_company_ids: [a, b] })).toEqual(["-"]);
    expect(await set({ add_company_ids: [a, b] })).toEqual(["A", "B"]);
    expect((await call("PATCH", `/v1/contacts/${id}`, { add_company_ids: ["nope"] })).status).toBe(422);
  });

  it("finds and counts the contact in each of their companies", async () => {
    expect(await people(a)).toEqual([id]);
    expect(await people(b)).toEqual([id]);
    expect(await people("none")).not.toContain(id);
    expect((await call("GET", `/v1/companies/${b}`)).body.contact_count).toBe(1);
    await call("POST", "/v1/contacts/bulk", { query: { company_id: b }, patch: { add_company_ids: [c] } });
    expect(await people(c)).toEqual([id]);
  });

  it("merges both contacts' companies, and a deleted one leaves the others", async () => {
    const other = (await call("POST", "/v1/contacts", { name: "Jane at work", company_id: c })).body.id;
    await set({ company_id: a, company_ids: [b] });
    expect(names((await call("POST", `/v1/contacts/${other}/merge`, { into: id })).body)).toEqual(["A", "B", "C"]);
    await call("PATCH", `/v1/companies/${b}`, { name: "B2" });
    await call("DELETE", `/v1/companies/${a}`);
    const jane = (await call("GET", `/v1/contacts/${id}`)).body as Contact;
    expect(names(jane)).toEqual(["-", "B2", "C"]);
    expect(companiesOf(jane)).toHaveLength(2);
  });
});
