import { describe, expect, it } from "vitest";
import { installMock } from "../index";
import { dispatch } from "../router";
import { db } from "../db";

async function call(method: string, path: string, body?: unknown) {
  const ws = db.workspaces[0]?.workspace.id;
  const r = await dispatch(`http://mock${path}`, {
    method,
    body: body !== undefined ? JSON.stringify(body) : undefined,
    headers: ws ? { "OD-Workspace": ws } : {},
  });
  return { status: r.status, body: r.status === 204 ? null : await r.json() };
}

describe("mock company domains", () => {
  installMock();

  it("keeps the primary first, swaps and promotes, and a domain belongs to one company", async () => {
    const made = await call("POST", "/v1/companies", { name: "Acme", domains: ["acme.example", "acme.test"] });
    expect(made.body).toMatchObject({ domain: "acme.example", domains: ["acme.example", "acme.test"] });
    const path = `/v1/companies/${made.body.id}`;

    expect((await call("PATCH", path, { domain: "acme.test" })).body.domains).toEqual(["acme.test", "acme.example"]);
    expect((await call("PATCH", path, { domain: "acme.dev" })).body.domains).toEqual(["acme.dev", "acme.example"]);
    expect((await call("PATCH", path, { domain: "" })).body).toMatchObject({ domain: "acme.example", domains: ["acme.example"] });
    expect((await call("PATCH", path, { notes: "Hi" })).body.domains).toEqual(["acme.example"]);

    expect((await call("PATCH", path, { domain: "a.example", domains: ["b.example"] })).status).toBe(422);
    expect((await call("PATCH", path, { domains: ["gmail.com"] })).status).toBe(422);
    const taken = await call("POST", "/v1/companies", { name: "Copy", domains: ["copy.example", "acme.example"] });
    expect(taken.status).toBe(409);
    expect(taken.body.detail).toContain("acme.example");
  });

  it("finds a company by any domain, and a new contact joins it by theirs", async () => {
    const northwind = db.workspaces[0]!.companies.find((c) => c.domains.length > 2)!;
    const extra = northwind.domains[1]!;
    const found = await call("GET", `/v1/companies?q=${extra}`);
    expect(found.body.data.map((c: { id: string }) => c.id)).toEqual([northwind.id]);

    expect((await call("POST", "/v1/contacts", { email: `new@${extra}` })).body.company?.id).toBe(northwind.id);
    expect((await call("POST", "/v1/contacts", { email: `none@${extra}`, company_id: null })).body.company).toBeNull();
    expect((await call("POST", "/v1/contacts", { email: `sub@mail.${extra}` })).body.company).toBeNull();
  });
});
