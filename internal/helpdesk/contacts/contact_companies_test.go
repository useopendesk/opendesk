package contacts_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/contacts"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/ids"
	"github.com/useopendesk/opendesk/migrations"
)

type companyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type withCompanies struct {
	contact
	Company   *companyRef  `json:"company"`
	Companies []companyRef `json:"companies"`
}

// in is the contact's companies, the primary first ("-" when there is none).
func (c withCompanies) in() []string {
	out := []string{"-"}
	if c.Company != nil {
		out[0] = c.Company.Name
	}
	for _, o := range c.Companies {
		out = append(out, o.Name)
	}
	return out
}

// namedCompanies adds companies to a workspace and returns their ids by name.
func namedCompanies(e *hdtest.Env, ws hdtest.WS, names ...string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		id := ids.New()
		e.Exec(`INSERT INTO companies (id, workspace_id, name) VALUES ($1, $2, $3)`, id, ws.ID, n)
		out[n] = id.String()
	}
	return out
}

func TestContactCompanies(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws, elsewhere := e.NewWorkspace(), e.NewWorkspace()
	a := ws.Agent.As(ws)
	co := namedCompanies(e, ws, "A", "B", "C", "D")
	foreign := namedCompanies(e, elsewhere, "X")["X"]
	type body = map[string]any

	var jane withCompanies
	e.Do("POST", "/v1/contacts", a, body{"name": "Jane"}).Want(t, 201).JSON(t, &jane)
	if jane.Companies == nil || len(jane.Companies) != 0 || jane.Company != nil {
		t.Fatalf("a new contact is in %v", jane.in())
	}
	self := "/v1/contacts/" + jane.ID
	// set patches her and checks the companies she is in after, the primary first.
	set := func(b body, want ...string) {
		t.Helper()
		jane = withCompanies{}
		e.Do("PATCH", self, a, b).Want(t, 200).JSON(t, &jane)
		if !slices.Equal(jane.in(), want) {
			t.Fatalf("after %v: %v, want %v", b, jane.in(), want)
		}
	}
	list := func(names ...string) []string {
		out := []string{}
		for _, n := range names {
			out = append(out, co[n])
		}
		return out
	}

	// The first company is the primary, the next ones sit beside it, each once.
	_, seq := e.Events(ws.ID, 0)
	set(body{"add_company_ids": list("A")}, "A")
	set(body{"add_company_ids": list("B", "A", "C", "B")}, "A", "B", "C")
	if evs, _ := e.Events(ws.ID, seq); !slices.Equal(evs, []string{"contact.updated", "contact.updated"}) {
		t.Fatalf("events %v", evs)
	}

	// Another one set as the primary swaps places with it, so neither is lost.
	set(body{"company_id": co["C"]}, "C", "B", "A")
	set(body{"company_id": co["C"]}, "C", "B", "A")
	set(body{"name": "Jane D."}, "C", "B", "A")
	set(body{"company_id": co["D"]}, "D", "B", "A")

	// Clearing, removing or replacing the primary never makes another one the primary.
	set(body{"company_id": nil}, "-", "B", "A")
	set(body{"add_company_ids": list("C")}, "-", "B", "A", "C")
	set(body{"company_id": co["A"]}, "A", "B", "C")
	set(body{"remove_company_ids": list("A", "D")}, "-", "B", "C")
	set(body{"company_id": nil, "company_ids": list(), "add_company_ids": list("A")}, "-", "A")

	// The list beside the primary is replaced as a whole, also together with the primary.
	set(body{"company_id": co["D"], "company_ids": list("C", "D", "B")}, "D", "C", "B")
	set(body{"company_ids": list("A")}, "D", "A")
	set(body{"company_ids": list("B"), "add_company_ids": list("C"), "remove_company_ids": list("B")}, "D", "C")
	set(body{"company_ids": list()}, "D")

	// Only companies of the workspace, and nothing changes when one is refused.
	for _, bad := range []string{foreign, uuid.NewString(), "nope"} {
		for _, key := range []string{"company_ids", "add_company_ids", "remove_company_ids"} {
			e.Do("PATCH", self, a, body{key: []string{co["A"], bad}}).Want(t, 422)
		}
		e.Do("POST", "/v1/contacts", a, body{"name": "No", "company_ids": []string{bad}}).Want(t, 422)
	}
	set(body{"name": "Jane"}, "D")

	// A new contact can come with all of them.
	var bob withCompanies
	e.Do("POST", "/v1/contacts", a, body{"name": "Bob", "company_id": co["B"], "company_ids": list("A", "B")}).Want(t, 201).JSON(t, &bob)
	if !slices.Equal(bob.in(), []string{"B", "A"}) {
		t.Fatalf("created in %v", bob.in())
	}

	// At most 20 beside the primary.
	var many []string
	for i := range domain.MaxContactCompanies + 1 {
		many = append(many, hdtest.Fmt("M%02d", i))
	}
	more := namedCompanies(e, ws, many...)
	var moreIDs []string
	for _, n := range many {
		moreIDs = append(moreIDs, more[n])
	}
	set(body{"company_ids": moreIDs[:20]}, append([]string{"D"}, many[:20]...)...)
	e.Do("PATCH", self, a, body{"add_company_ids": moreIDs[20:]}).Want(t, 422)
	e.Do("PATCH", self, a, body{"company_ids": moreIDs}).Want(t, 422)
	set(body{"company_id": more["M00"]}, append([]string{"M00", "D"}, many[1:20]...)...)

	// Viewers read only; another workspace's contact is not found.
	e.Do("PATCH", self, ws.Viewer.As(ws), body{"add_company_ids": list("A")}).Want(t, 403)
	e.Do("PATCH", self, elsewhere.Agent.As(elsewhere), body{"add_company_ids": []string{foreign}}).Want(t, 404)
}

// People are found by any of their companies and counted in each, and a deleted company leaves them
// in their others.
func TestContactsByCompany(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	co := namedCompanies(e, ws, "A", "B", "Empty")
	add := func(name string, b map[string]any) {
		b["name"] = name
		e.Do("POST", "/v1/contacts", a, b).Want(t, 201)
	}
	add("Both", map[string]any{"company_id": co["A"], "company_ids": []string{co["B"]}})
	add("Beside", map[string]any{"company_id": nil, "company_ids": []string{co["B"]}})
	add("Only", map[string]any{"company_id": co["B"]})
	add("None", map[string]any{})
	people := func(company string, want ...string) {
		t.Helper()
		var got page[contact]
		e.Do("GET", "/v1/contacts?sort=name&company_id="+company, a, nil).Want(t, 200).JSON(t, &got)
		names := []string{}
		for _, c := range got.Data {
			names = append(names, c.Name)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("company %s: %v, want %v", company, names, want)
		}
	}
	people(co["A"], "Both")
	people(co["B"], "Beside", "Both", "Only")
	people("none", "None")

	var list page[struct {
		Name         string `json:"name"`
		ContactCount int    `json:"contact_count"`
	}]
	e.Do("GET", "/v1/companies?sort=-contacts", a, nil).Want(t, 200).JSON(t, &list)
	if len(list.Data) != 3 || list.Data[0].Name != "B" || list.Data[0].ContactCount != 3 || list.Data[1].ContactCount != 1 || list.Data[2].ContactCount != 0 {
		t.Fatalf("companies by people: %+v", list.Data)
	}

	// In bulk, by the filter and by id.
	bulk := func(patch map[string]any, company string, updated int) {
		t.Helper()
		var out bulkOut
		e.Do("POST", "/v1/contacts/bulk", a, map[string]any{"query": map[string]any{"company_id": company}, "patch": patch}).Want(t, 200).JSON(t, &out)
		if out.Updated != updated {
			t.Fatalf("bulk %v updated %d, want %d", patch, out.Updated, updated)
		}
	}
	bulk(map[string]any{"add_company_ids": []string{co["Empty"]}}, co["B"], 3)
	people(co["Empty"], "Beside", "Both", "Only")
	bulk(map[string]any{"remove_company_ids": []string{co["Empty"], co["A"]}}, co["Empty"], 3)
	people(co["Empty"])
	people(co["A"])
	bulk(map[string]any{"company_id": co["A"]}, co["B"], 3)
	people(co["B"], "Beside", "Both")
	e.Do("POST", "/v1/contacts/bulk", a, map[string]any{"query": map[string]any{}, "patch": map[string]any{"add_company_ids": []string{uuid.NewString()}}}).Want(t, 422)

	e.Do("DELETE", "/v1/companies/"+co["A"], a, nil).Want(t, 204)
	people("none", "None", "Only")
	people(co["B"], "Beside", "Both")
}

// Merging keeps every company of both contacts, and the staying contact's primary.
func TestMergeContactCompanies(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a, admin := ws.Agent.As(ws), ws.Admin.As(ws)
	co := namedCompanies(e, ws, "A", "B", "C", "D")
	merge := func(from, into map[string]any, want ...string) {
		t.Helper()
		var src, dst, got withCompanies
		from["name"], into["name"] = "From", "Into"
		e.Do("POST", "/v1/contacts", a, from).Want(t, 201).JSON(t, &src)
		e.Do("POST", "/v1/contacts", a, into).Want(t, 201).JSON(t, &dst)
		e.Do("POST", "/v1/contacts/"+src.ID+"/merge", admin, map[string]any{"into": dst.ID}).Want(t, 200).JSON(t, &got)
		if !slices.Equal(got.in(), want) {
			t.Fatalf("merged into %v, want %v", got.in(), want)
		}
	}
	type body = map[string]any
	merge(body{"company_id": co["A"], "company_ids": []string{co["B"], co["C"]}}, body{"company_id": co["C"], "company_ids": []string{co["D"]}}, "C", "D", "A", "B")
	merge(body{"company_id": co["A"]}, body{}, "A")
	merge(body{"company_id": co["A"]}, body{"company_id": nil, "company_ids": []string{co["A"], co["B"]}}, "A", "B")
	merge(body{}, body{"company_id": co["A"]}, "A")
}

// A file brings more companies than one, and an export brings them back.
func TestContactImportOtherCompanies(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)
	co := namedCompanies(e, ws, "Ours", "Acme, Inc.")
	e.Do("POST", "/v1/contacts", a, map[string]any{"name": "Ann", "email": "ann@example.com", "company_id": co["Ours"]}).Want(t, 201)
	file := "Name,Email,Company,Other companies\n" +
		"Ann,ann@example.com,New Co,\"acme, inc.; Beta | ours\"\n" +
		"Bob,bob@example.com,,Beta;Gamma\n" +
		"Cy,cy@example.com,Gamma,\n"
	var up struct {
		Suggested map[string]any `json:"suggested"`
	}
	e.Upload("/v1/contacts/import/upload", a, "people.csv", []byte(file)).Want(t, 201).JSON(t, &up)
	if up.Suggested["company"] != "Company" || up.Suggested["other_companies"] != "Other companies" {
		t.Fatalf("suggested %v", up.Suggested)
	}
	check := func(want map[string][]string) {
		t.Helper()
		for email, in := range want {
			var found page[withCompanies]
			e.Do("GET", "/v1/contacts?q="+email, a, nil).Want(t, 200).JSON(t, &found)
			if len(found.Data) != 1 || !slices.Equal(found.Data[0].in(), in) {
				t.Fatalf("%s: %+v, want %v", email, found.Data, in)
			}
		}
	}
	// Ann keeps her primary while only gaps are filled.
	if x := runImport(t, e, ws, a, file, "fill", up.Suggested); x.Created != 2 || x.Updated != 1 || x.Failed != 0 {
		t.Fatalf("run %+v", x)
	}
	want := map[string][]string{"ann@example.com": {"Ours", "Acme, Inc.", "Beta"}, "bob@example.com": {"Beta", "Gamma"}, "cy@example.com": {"Gamma"}}
	check(want)

	r := e.Do("POST", "/v1/contacts/export", a, map[string]any{"query": map[string]any{}}).Want(t, 200)
	if !strings.Contains(string(r.Body), "Company,Other companies,") || !strings.Contains(string(r.Body), `"Acme, Inc.; Beta"`) {
		t.Fatalf("export:\n%s", r.Body)
	}
	if x := runImport(t, e, ws, a, string(r.Body), "overwrite", up.Suggested); x.Updated != 3 || x.Failed != 0 {
		t.Fatalf("round trip %+v", x)
	}
	check(want)
	if n := count(e, `SELECT count(*) FROM companies WHERE workspace_id = $1`, ws.ID); n != 4 {
		t.Fatalf("%d companies, want 4", n)
	}
}

// The migration goes back and forth without touching anyone's primary company. It runs in a schema
// of its own, so it holds no lock other tests wait for.
func TestContactCompaniesMigration(t *testing.T) {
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
	in := func(want string) {
		t.Helper()
		var got string
		if err := tx.QueryRow(e.Ctx, `SELECT COALESCE((SELECT co.name FROM contacts c JOIN companies co ON co.id = c.company_id), '-')`).Scan(&got); err != nil || got != want {
			t.Fatalf("primary %q, want %q (%v)", got, want, err)
		}
	}
	exec(`CREATE SCHEMA contact_companies_migration`)
	exec(`SET LOCAL search_path = contact_companies_migration, public`)
	for _, table := range []string{"workspaces", "companies", "contacts"} {
		exec(`CREATE TABLE ` + table + ` (LIKE public.` + table + ` INCLUDING ALL)`)
	}
	exec(`INSERT INTO workspaces SELECT * FROM public.workspaces WHERE id = $1`, ws.ID)
	exec(`INSERT INTO companies (workspace_id, name) VALUES ($1, 'A'), ($1, 'B')`, ws.ID)
	exec(`INSERT INTO contacts (workspace_id, name, company_id) SELECT $1, 'Jane', id FROM companies WHERE name = 'A'`, ws.ID)

	for range 2 {
		file("000831_contact_companies.up.sql")
		in("A")
		exec(`INSERT INTO contact_companies (workspace_id, contact_id, company_id) SELECT $1, c.id, co.id FROM contacts c, companies co WHERE co.name = 'B'`, ws.ID)
		exec(`UPDATE contacts SET company_id = (SELECT id FROM companies WHERE name = 'B')`)
		in("B")
		var other string
		if err := tx.QueryRow(e.Ctx, `SELECT co.name FROM contact_companies x JOIN companies co ON co.id = x.company_id`).Scan(&other); err != nil || other != "A" {
			t.Fatalf("beside the primary: %q, want A (%v)", other, err)
		}

		file("000831_contact_companies.down.sql")
		in("B")
		exec(`UPDATE contacts SET company_id = (SELECT id FROM companies WHERE name = 'A')`)
		in("A")
	}
}
