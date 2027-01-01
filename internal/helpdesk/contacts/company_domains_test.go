package contacts_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/contacts"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/migrations"
)

type withDomains struct {
	company
	Domains []string `json:"domains"`
}

// has checks the whole list and that domain is its first entry.
func (c withDomains) has(t *testing.T, want ...string) {
	t.Helper()
	primary := ""
	if len(want) > 0 {
		primary = want[0]
	}
	if c.Domains == nil || !slices.Equal(c.Domains, want) || c.Domain != primary {
		t.Fatalf("company has domain %q, domains %v; want %v", c.Domain, c.Domains, want)
	}
}

func TestCompanyDomains(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	create := func(body map[string]any) (c withDomains) {
		t.Helper()
		e.Do("POST", "/v1/companies", a, body).Want(t, 201).JSON(t, &c)
		return c
	}
	var acme withDomains
	patch := func(body map[string]any) withDomains {
		t.Helper()
		acme = withDomains{}
		var id string
		e.Scalar(`SELECT id::text FROM companies WHERE workspace_id = $1 AND name = 'Acme'`, &id, ws.ID)
		e.Do("PATCH", "/v1/companies/"+id, a, body).Want(t, 200).JSON(t, &acme)
		// What a write answers is what a read does.
		var got withDomains
		e.Do("GET", "/v1/companies/"+id, a, nil).Want(t, 200).JSON(t, &got)
		if !slices.Equal(got.Domains, acme.Domains) || got.Domain != acme.Domain {
			t.Fatalf("read %v after writing %v", got.Domains, acme.Domains)
		}
		return acme
	}

	create(map[string]any{"name": "None"}).has(t)
	create(map[string]any{"name": "One", "domain": "One.example"}).has(t, "one.example")
	create(map[string]any{"name": "Acme", "domains": []string{"https://www.Acme.example/", "acme.test", "", "ACME.test", "acme.co.uk"}}).
		has(t, "acme.example", "acme.test", "acme.co.uk")

	// domain alone: an extra swaps places with the primary, a new one replaces it.
	patch(map[string]any{"domain": "acme.co.uk"}).has(t, "acme.co.uk", "acme.test", "acme.example")
	patch(map[string]any{"domain": "acme.dev"}).has(t, "acme.dev", "acme.test", "acme.example")
	patch(map[string]any{"domain": "ACME.dev"}).has(t, "acme.dev", "acme.test", "acme.example")
	// Anything else leaves the list alone.
	patch(map[string]any{"notes": "Hello"}).has(t, "acme.dev", "acme.test", "acme.example")
	// Cleared, the first extra takes its place, until none is left.
	patch(map[string]any{"domain": ""}).has(t, "acme.test", "acme.example")
	patch(map[string]any{"domain": nil}).has(t, "acme.example")
	patch(map[string]any{"domain": ""}).has(t)
	patch(map[string]any{"domain": ""}).has(t)
	patch(map[string]any{"domain": "acme.example"}).has(t, "acme.example")

	// domains replaces the list; with domain too, domain has to be the first.
	patch(map[string]any{"domains": []string{"acme.test", "acme.example"}}).has(t, "acme.test", "acme.example")
	patch(map[string]any{"domains": []string{"acme.example", "acme.test"}, "domain": "www.acme.example"}).has(t, "acme.example", "acme.test")
	path := "/v1/companies/" + acme.ID
	e.Do("PATCH", path, a, map[string]any{"domains": []string{"acme.example", "acme.test"}, "domain": "acme.test"}).Want(t, 422)
	e.Do("PATCH", path, a, map[string]any{"domains": []string{"acme.example"}, "domain": ""}).Want(t, 422)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Two", "domains": []string{"two.example"}, "domain": "three.example"}).Want(t, 422)
	r := e.Do("PATCH", path, a, map[string]any{"domains": []string{"acme.example", "not a domain"}}).Want(t, 422)
	if !strings.Contains(string(r.Body), "not a domain") {
		t.Fatalf("the refusal does not name the entry: %s", r.Body)
	}
	patch(map[string]any{"domains": []string{}}).has(t)

	// At most 20 beside the primary.
	full := make([]string, domain.MaxCompanyDomains+2)
	for i := range full {
		full[i] = hdtest.Fmt("d%d.example", i)
	}
	e.Do("PATCH", path, a, map[string]any{"domains": full}).Want(t, 422)
	patch(map[string]any{"domains": full[:len(full)-1]}).has(t, full[:len(full)-1]...)

	// Viewers read only, and another workspace's company is not found.
	e.Do("PATCH", path, ws.Viewer.As(ws), map[string]any{"domains": []string{"v.example"}}).Want(t, 403)
	foreign := e.NewWorkspace()
	e.Do("PATCH", path, foreign.Agent.As(foreign), map[string]any{"domains": []string{"v.example"}}).Want(t, 404)
}

// A domain belongs to one company in a workspace, as a primary or an extra, and the refusal
// names it. Another workspace may have the same one.
func TestCompanyDomainOneOwner(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws, foreign := e.NewWorkspace(), e.NewWorkspace()
	a := ws.Agent.As(ws)
	var acme, other withDomains
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Acme", "domains": []string{"acme.example", "acme.test"}}).Want(t, 201).JSON(t, &acme)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Other", "domains": []string{"other.example", "other.test"}}).Want(t, 201).JSON(t, &other)

	refused := func(method, path string, body map[string]any, names string) {
		t.Helper()
		r := e.Do(method, path, a, body).Want(t, 409)
		if !strings.Contains(string(r.Body), names) {
			t.Fatalf("%v: the refusal does not name %s: %s", body, names, r.Body)
		}
	}
	for _, d := range []string{"acme.example", "acme.test"} {
		refused("POST", "/v1/companies", map[string]any{"name": "New", "domain": strings.ToUpper(d)}, d)
		refused("POST", "/v1/companies", map[string]any{"name": "New", "domains": []string{"new.example", d}}, d)
		refused("PATCH", "/v1/companies/"+other.ID, map[string]any{"domain": d}, d)
		refused("PATCH", "/v1/companies/"+other.ID, map[string]any{"domains": []string{"other.example", d}}, d)
	}
	e.Do("GET", "/v1/companies/"+other.ID, a, nil).Want(t, 200).JSON(t, &other)
	other.has(t, "other.example", "other.test")
	if n := count(e, `SELECT count(*) FROM companies WHERE workspace_id = $1 AND name = 'New'`, ws.ID); n != 0 {
		t.Fatalf("%d companies left by refused creates", n)
	}

	// The database holds it for a writer that goes around the API, both ways round.
	for _, q := range []string{
		`INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Raw', 'ACME.test')`,
		`UPDATE companies SET domain = 'acme.test' WHERE workspace_id = $1 AND name = 'Other'`,
		`INSERT INTO company_domains (workspace_id, company_id, domain) SELECT $1, id, 'Acme.Example' FROM companies WHERE workspace_id = $1 AND name = 'Other'`,
		`UPDATE company_domains SET domain = 'acme.example' WHERE workspace_id = $1 AND domain = 'other.test'`,
	} {
		if _, err := e.D.DB.Pool.Exec(e.Ctx, q, ws.ID); !db.IsUniqueViolation(err, "companies_ws_domain_uq") {
			t.Errorf("%s: %v", q, err)
		}
	}

	// The same domains in another workspace are free.
	e.Do("POST", "/v1/companies", foreign.Agent.As(foreign), map[string]any{"name": "Acme", "domains": []string{"acme.test", "acme.example"}}).Want(t, 201)

	// Given up, or gone with its company, a domain is free again.
	e.Do("PATCH", "/v1/companies/"+acme.ID, a, map[string]any{"domains": []string{"acme.example"}}).Want(t, 200)
	e.Do("PATCH", "/v1/companies/"+other.ID, a, map[string]any{"domains": []string{"acme.test", "other.example"}}).Want(t, 200)
	e.Do("DELETE", "/v1/companies/"+other.ID, ws.Admin.As(ws), nil).Want(t, 204)
	e.Do("PATCH", "/v1/companies/"+acme.ID, a, map[string]any{"domains": []string{"other.example", "acme.test"}}).Want(t, 200).JSON(t, &acme)
	acme.has(t, "other.example", "acme.test")
}

// Writers racing for a domain, as a primary and as an extra and in opposite orders, leave it
// with exactly one company, and every other one gets the 409.
func TestCompanyDomainConcurrentWriters(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	for round := range 6 {
		x, y := hdtest.Fmt("x%d.example", round), hdtest.Fmt("y%d.example", round)
		bodies := []map[string]any{
			{"domain": x},
			{"domains": []string{x, y}},
			{"domains": []string{y, x}},
			{"domains": []string{hdtest.Fmt("own%d.example", round), y, x}},
			{"domains": []string{hdtest.Fmt("mine%d.example", round), x}},
		}
		codes := make([]int, len(bodies))
		var wg sync.WaitGroup
		for i, b := range bodies {
			b["name"] = hdtest.Fmt("Co %d %d", round, i)
			wg.Go(func() { codes[i] = e.Do("POST", "/v1/companies", a, b).Status })
		}
		wg.Wait()
		won := 0
		for _, c := range codes {
			switch c {
			case http.StatusCreated:
				won++
			case http.StatusConflict:
			default:
				t.Fatalf("round %d: %v", round, codes)
			}
		}
		owners := count(e, `SELECT (SELECT count(*) FROM companies WHERE workspace_id = $1 AND domain = $2)
			+ (SELECT count(*) FROM company_domains WHERE workspace_id = $1 AND domain = $2)`, ws.ID, x)
		if won != 1 || owners != 1 {
			t.Fatalf("round %d: %d created, %s has %d owners (%v)", round, won, x, owners, codes)
		}
	}
}

// gmail.com and the like are nobody's company domain when newly set; a company that has one
// from before keeps it and can still be changed.
func TestCompanyDomainPublicProvider(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "New", "domain": "Gmail.com"}).Want(t, 422)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "New", "domains": []string{"new.example", "outlook.com"}}).Want(t, 422)

	id := uuid.New()
	e.Exec(`INSERT INTO companies (id, workspace_id, name, domain) VALUES ($1, $2, 'Old', 'gmail.com')`, id, ws.ID)
	path := "/v1/companies/" + id.String()
	var c withDomains
	e.Do("PATCH", path, a, map[string]any{"name": "Older"}).Want(t, 200).JSON(t, &c)
	e.Do("PATCH", path, a, map[string]any{"name": "Oldest", "domain": "gmail.com"}).Want(t, 200).JSON(t, &c)
	c.has(t, "gmail.com")
	e.Do("PATCH", path, a, map[string]any{"domain": "old.example", "domains": []string{"old.example", "gmail.com"}}).Want(t, 200).JSON(t, &c)
	c.has(t, "old.example", "gmail.com")
	e.Do("PATCH", path, a, map[string]any{"domains": []string{"old.example", "yahoo.com"}}).Want(t, 422)
	e.Do("PATCH", path, a, map[string]any{"domains": []string{"old.example"}}).Want(t, 200)
	e.Do("PATCH", path, a, map[string]any{"domain": "gmail.com"}).Want(t, 422)
}

func TestCompanySearchByAnyDomain(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Acme", "domains": []string{"acme.example", "initech.test"}}).Want(t, 201)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Other", "domain": "other.example"}).Want(t, 201)
	for _, q := range []string{"acme.ex", "initech"} {
		var found page[withDomains]
		e.Do("GET", "/v1/companies?q="+q, a, nil).Want(t, 200).JSON(t, &found)
		if len(found.Data) != 1 || found.Data[0].Name != "Acme" {
			t.Fatalf("search %q: %+v", q, found.Data)
		}
		found.Data[0].has(t, "acme.example", "initech.test")
	}
}

// A contact created with an address and no company joins the company that has exactly the
// address's domain.
func TestNewContactJoinsCompanyByDomain(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws, foreign := e.NewWorkspace(), e.NewWorkspace()
	a := ws.Agent.As(ws)
	var acme, other withDomains
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Acme", "domains": []string{"acme.example", "acme.test"}}).Want(t, 201).JSON(t, &acme)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Other"}).Want(t, 201).JSON(t, &other)
	e.Do("POST", "/v1/companies", foreign.Agent.As(foreign), map[string]any{"name": "Foreign", "domain": "foreign.example"}).Want(t, 201)
	e.Exec(`INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Mail', 'gmail.com')`, ws.ID)

	for _, c := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"primary domain", map[string]any{"email": "a@acme.example"}, "Acme"},
		{"extra domain, any case", map[string]any{"email": "B@ACME.test"}, "Acme"},
		{"subdomain", map[string]any{"email": "c@mail.acme.example"}, ""},
		{"longer domain", map[string]any{"email": "c@notacme.example"}, ""},
		{"public provider", map[string]any{"email": "d@gmail.com"}, ""},
		{"another workspace's company", map[string]any{"email": "e@foreign.example"}, ""},
		{"no address", map[string]any{"name": "Nobody"}, ""},
		{"the caller's company", map[string]any{"email": "f@acme.example", "company_id": other.ID}, "Other"},
		{"the caller's null", map[string]any{"email": "g@acme.example", "company_id": nil}, ""},
	} {
		var ct contact
		e.Do("POST", "/v1/contacts", a, c.body).Want(t, 201).JSON(t, &ct)
		got := ""
		if ct.Company != nil {
			got = ct.Company.Name
		}
		if got != c.want {
			t.Errorf("%s: company %q, want %q", c.name, got, c.want)
		}
	}

	// A contact there already is left alone: by a change of address, and by mail from it.
	var old contact
	e.Do("POST", "/v1/contacts", a, map[string]any{"email": "old@nowhere.example"}).Want(t, 201).JSON(t, &old)
	e.Do("PATCH", "/v1/contacts/"+old.ID, a, map[string]any{"email": "old@acme.example"}).Want(t, 200).JSON(t, &old)
	upsert := func(email string) (company *uuid.UUID) {
		t.Helper()
		if err := e.D.DB.Tx(e.Ctx, func(tx pgx.Tx) error {
			_, _, err := domain.UpsertContactByEmail(context.Background(), tx, ws.ID, email, "")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		e.Scalar(`SELECT company_id FROM contacts WHERE workspace_id = $1 AND email = $2`, &company, ws.ID, email)
		return company
	}
	if got := upsert("old@acme.example"); old.Company != nil || got != nil {
		t.Fatalf("an existing contact joined a company: %v %v", old.Company, got)
	}
	if got := upsert("new@acme.test"); got == nil || got.String() != acme.ID {
		t.Fatalf("a contact made by mail joined %v", got)
	}
}

// Rows without a company cell join by the address; a company named in the file wins.
func TestContactImportJoinsCompanyByDomain(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	e.Do("POST", "/v1/companies", a, map[string]any{"name": "Acme", "domains": []string{"acme.example", "acme.test"}}).Want(t, 201)
	e.Exec(`INSERT INTO contacts (workspace_id, name, email) VALUES ($1, 'Old', 'old@acme.test')`, ws.ID)

	x := runImport(t, e, ws, a, "Name,Email,Company\nAnn,ann@acme.test,\nBob,bob@acme.example,Bobco\nOld,old@acme.test,\nCy,cy@gmail.com,\n", "overwrite",
		map[string]any{"name": "Name", "email": "Email", "company": "Company"})
	if x.Created != 3 || x.Updated+x.Skipped != 1 || x.Failed != 0 {
		t.Fatalf("import %+v", x)
	}
	for email, want := range map[string]string{"ann@acme.test": "Acme", "bob@acme.example": "Bobco", "old@acme.test": "", "cy@gmail.com": ""} {
		var got string
		e.Scalar(`SELECT COALESCE(co.name, '') FROM contacts c LEFT JOIN companies co ON co.id = c.company_id WHERE c.workspace_id = $1 AND c.email = $2`, &got, ws.ID, email)
		if got != want {
			t.Errorf("%s is in %q, want %q", email, got, want)
		}
	}
}

// The migration sets up and takes back on tables that hold companies already. It runs on copies
// in a schema of its own, inside a transaction that is rolled back.
func TestCompanyDomainsMigration(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	tx, err := e.D.DB.Pool.Begin(e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(e.Ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	file := func(name string) {
		t.Helper()
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
	}
	refused := func(sql string, args ...any) {
		t.Helper()
		err := pgx.BeginFunc(e.Ctx, tx, func(sp pgx.Tx) error {
			_, err := sp.Exec(e.Ctx, sql, args...)
			return err
		})
		if !db.IsUniqueViolation(err, "companies_ws_domain_uq") {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`CREATE SCHEMA company_domains_migration`)
	exec(`SET LOCAL search_path = company_domains_migration, public`)
	exec(`CREATE TABLE workspaces (LIKE public.workspaces INCLUDING ALL)`)
	exec(`CREATE TABLE companies (LIKE public.companies INCLUDING ALL)`)
	exec(`INSERT INTO workspaces SELECT * FROM public.workspaces WHERE id = $1`, ws.ID)
	exec(`INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Acme', 'acme.example'), ($1, 'Mail', 'gmail.com'), ($1, 'None', ''), ($1, 'None too', '')`, ws.ID)

	for range 2 {
		file("000827_company_domains.up.sql")
		exec(`INSERT INTO company_domains (workspace_id, company_id, domain) SELECT $1, id, 'acme.test' FROM companies WHERE name = 'Acme'`, ws.ID)
		refused(`INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Other', 'acme.test')`, ws.ID)
		refused(`INSERT INTO company_domains (workspace_id, company_id, domain) SELECT $1, id, 'acme.example' FROM companies WHERE name = 'None'`, ws.ID)

		file("000827_company_domains.down.sql")
		var left string
		if err := tx.QueryRow(e.Ctx, `SELECT COALESCE(to_regclass('company_domains_migration.company_domains')::text, '') || (SELECT string_agg(name || '=' || domain, ' ' ORDER BY name) FROM companies)`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != "Acme=acme.example Mail=gmail.com None= None too=" {
			t.Fatalf("after down: %q", left)
		}
		exec(`INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Other', 'acme.test')`, ws.ID)
		exec(`DELETE FROM companies WHERE name = 'Other'`)
	}
}
