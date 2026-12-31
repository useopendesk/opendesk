package tickets_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/helpdesk/resources"
	"github.com/useopendesk/opendesk/internal/helpdesk/tickets"
)

// newTicket is a customer's request nobody on the team has touched.
func newTicket(t *testing.T, e *hdtest.Env, ws hdtest.WS, body map[string]any) domain.Ticket {
	t.Helper()
	b := map[string]any{"contact": map[string]any{"email": "customer@example.com"}, "direction": "inbound"}
	for k, v := range body {
		b[k] = v
	}
	return createTicket(t, e, ws, b)
}

func progressOf(t *testing.T, e *hdtest.Env, ws hdtest.WS, id uuid.UUID) string {
	t.Helper()
	tk := getTicket(t, e, ws, id)
	if tk.Progress == nil {
		return tk.Status
	}
	return *tk.Progress
}

func TestProgressStartsWithAPerson(t *testing.T) {
	e, ws := newEnv(t)
	agent := ws.Agent.As(ws)
	key := hdtest.Auth{Bearer: e.APIKey(ws, auth.ScopeTicketsRead, auth.ScopeTicketsWrite)}
	me, other := ws.Agent.ID.String(), ws.Admin.ID.String()
	patch := func(a hdtest.Auth, body map[string]any) func(uuid.UUID) {
		return func(id uuid.UUID) { e.Do("PATCH", "/v1/tickets/"+id.String(), a, body).Want(t, 200) }
	}
	post := func(a hdtest.Auth, body map[string]any) func(uuid.UUID) {
		return func(id uuid.UUID) { e.Do("POST", "/v1/tickets/"+id.String()+"/messages", a, body).Want(t, 201) }
	}
	for _, c := range []struct {
		name string
		do   func(uuid.UUID)
		want string
	}{
		{"nothing happened", func(uuid.UUID) {}, "new"},
		{"the customer writes again", func(id uuid.UUID) { inbound(t, e, ws, id, "Anyone?") }, "new"},
		{"a teammate opens it", func(id uuid.UUID) { getTicket(t, e, ws, id) }, "new"},
		{"a teammate leaves a note", post(agent, map[string]any{"kind": "note", "body_html": "<p>Looks odd</p>"}), "new"},
		{"a teammate replies", post(agent, map[string]any{"kind": "reply", "body_html": "<p>On it</p>"}), "in_progress"},
		{"an API key replies", post(key, map[string]any{"kind": "reply", "body_html": "<p>We got it</p>"}), "new"},
		{"a teammate takes it", patch(agent, map[string]any{"assignee_id": me}), "in_progress"},
		{"a teammate gives it to someone else", patch(agent, map[string]any{"assignee_id": other}), "new"},
		{"an API key assigns it", patch(key, map[string]any{"assignee_id": me}), "new"},
		{"a teammate marks it", patch(agent, map[string]any{"progress": "in_progress"}), "in_progress"},
		{"a teammate changes its priority", patch(agent, map[string]any{"priority": "high"}), "new"},
		{"a teammate sets it pending", patch(agent, map[string]any{"status": "pending"}), "pending"},
	} {
		tk := newTicket(t, e, ws, nil)
		if got := progressOf(t, e, ws, tk.ID); got != "new" {
			t.Fatalf("%s: arrives as %s, want new", c.name, got)
		}
		c.do(tk.ID)
		if got := progressOf(t, e, ws, tk.ID); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}

	if tk := newTicket(t, e, ws, map[string]any{"assignee_id": me}); progressOf(t, e, ws, tk.ID) != "in_progress" {
		t.Error("a ticket created for oneself is in progress")
	}
	if tk := newTicket(t, e, ws, map[string]any{"assignee_id": other}); progressOf(t, e, ws, tk.ID) != "new" {
		t.Error("a ticket created for a teammate is new")
	}
}

func TestProgressAutoAssignedStaysNew(t *testing.T) {
	e, ws := newEnv(t)
	e.SetSettings(ws, map[string]any{"auto_assign": "round_robin"})
	tk := newTicket(t, e, ws, nil)
	runTriggers(t, e, ws.ID)
	if getTicket(t, e, ws, tk.ID).Assignee == nil {
		t.Fatal("not assigned")
	}
	if got := progressOf(t, e, ws, tk.ID); got != "new" {
		t.Errorf("auto-assigned ticket is %s, want new", got)
	}
}

func TestProgressAfterReopening(t *testing.T) {
	e, ws := newEnv(t)
	agent := ws.Agent.As(ws)
	path := func(id uuid.UUID) string { return "/v1/tickets/" + id.String() }

	// A solved ticket the customer writes back on is in progress, even one no person answered.
	solved := newTicket(t, e, ws, nil)
	e.Exec(`UPDATE tickets SET status = 'solved', solved_at = now() WHERE id = $1`, solved.ID)
	inbound(t, e, ws, solved.ID, "Still broken")
	if got := progressOf(t, e, ws, solved.ID); got != "in_progress" {
		t.Errorf("reopened: %s, want in_progress", got)
	}

	// Ollie answered and waits: nobody on the team has looked, so it comes back new.
	waiting := newTicket(t, e, ws, nil)
	if err := e.D.DB.Tx(e.Ctx, func(tx pgx.Tx) error {
		pending := domain.StatusPending
		_, err := tickets.ApplyAIPatch(e.Ctx, tx, e.D, ws.ID, waiting.ID, map[string]any{"via": "procedure"}, tickets.Patch{Status: &pending})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	inbound(t, e, ws, waiting.ID, "I want a person")
	if got := progressOf(t, e, ws, waiting.ID); got != "new" {
		t.Errorf("after Ollie: %s, want new", got)
	}

	// Marking progress opens a ticket, and only an open one has it.
	done := newTicket(t, e, ws, nil)
	e.Do("PATCH", path(done.ID), agent, map[string]any{"status": "solved"}).Want(t, 200)
	if tk := getTicket(t, e, ws, done.ID); tk.Progress != nil {
		t.Errorf("solved ticket has progress %s", *tk.Progress)
	}
	e.Do("PATCH", path(done.ID), agent, map[string]any{"progress": "new"}).Want(t, 200)
	if got := progressOf(t, e, ws, done.ID); got != "new" {
		t.Errorf("marked new: %s", got)
	}
	// A second answer starts it again, though it was answered before.
	e.Do("POST", path(done.ID)+"/messages", agent, map[string]any{"kind": "reply", "body_html": "<p>One</p>"}).Want(t, 201)
	e.Do("PATCH", path(done.ID), agent, map[string]any{"progress": "new"}).Want(t, 200)
	e.Do("POST", path(done.ID)+"/messages", agent, map[string]any{"kind": "reply", "body_html": "<p>Two</p>"}).Want(t, 201)
	if got := progressOf(t, e, ws, done.ID); got != "in_progress" {
		t.Errorf("answered again: %s, want in_progress", got)
	}
	e.Do("PATCH", path(done.ID), agent, map[string]any{"progress": "new", "status": "pending"}).Want(t, 422)
	e.Do("PATCH", path(done.ID), agent, map[string]any{"progress": "half"}).Want(t, 422)
}

func TestProgressTimeline(t *testing.T) {
	e, ws := newEnv(t)
	agent := ws.Agent.As(ws)
	tk := newTicket(t, e, ws, nil)
	for _, p := range []string{"in_progress", "in_progress", "new"} {
		e.Do("PATCH", "/v1/tickets/"+tk.ID.String(), agent, map[string]any{"progress": p}).Want(t, 200)
	}
	// Taking it shows as the assignment alone.
	e.Do("PATCH", "/v1/tickets/"+tk.ID.String(), agent, map[string]any{"assignee_id": ws.Agent.ID.String()}).Want(t, 200)
	rows, err := e.D.DB.Pool.Query(e.Ctx, `SELECT data FROM activities WHERE ticket_id = $1 AND type = 'state_changed' ORDER BY created_at, id`, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range raws {
		var d struct{ From, To string }
		_ = json.Unmarshal(r, &d)
		got = append(got, d.From+">"+d.To)
	}
	if len(got) != 2 || got[0] != "new>in_progress" || got[1] != "in_progress>new" {
		t.Errorf("timeline: %v", got)
	}
	if n := countRows(t, e, `SELECT count(*) FROM activities WHERE ticket_id = $1 AND type = 'status_changed'`, tk.ID); n != 0 {
		t.Errorf("%d status changes logged for a ticket that stayed open", n)
	}
}

func TestProgressListsAndCounts(t *testing.T) {
	e, ws := newEnv(t)
	agent := ws.Agent.As(ws)
	team := addTeam(t, e, ws, ws.Agent.ID)
	fresh := newTicket(t, e, ws, map[string]any{"team_id": team.String()})
	started := newTicket(t, e, ws, map[string]any{"team_id": team.String()})
	pending := newTicket(t, e, ws, map[string]any{"team_id": team.String()})
	e.Do("PATCH", "/v1/tickets/"+started.ID.String(), agent, map[string]any{"progress": "in_progress"}).Want(t, 200)
	e.Do("PATCH", "/v1/tickets/"+pending.ID.String(), agent, map[string]any{"status": "pending"}).Want(t, 200)

	for q, want := range map[string]int{
		"status=open":                      2,
		"state=new":                        1,
		"state=in_progress":                1,
		"state=new,pending":                2,
		"status=pending&state=new":         0,
		"team_id=mine&status=open,pending": 3,
	} {
		if got := idsOf(list(t, e, agent, q)); len(got) != want {
			t.Errorf("%s: %d tickets, want %d", q, len(got), want)
		}
	}
	if got := idsOf(list(t, e, agent, "state=new")); len(got) != 1 || got[0] != fresh.ID {
		t.Errorf("new: %v", got)
	}
	e.Do("GET", "/v1/tickets?state=half", agent, nil).Want(t, 422)

	var c tickets.TicketCounts
	e.Do("GET", "/v1/tickets/counts", agent, nil).Want(t, 200).JSON(t, &c)
	if c.Open != 2 || c.New != 1 || c.InProgress != 1 || c.Pending != 1 {
		t.Errorf("counts: open %d new %d in progress %d pending %d", c.Open, c.New, c.InProgress, c.Pending)
	}
	if tc := c.Teams[team.String()]; tc.New != 1 || tc.Open != 3 || c.MyTeams.New != 1 {
		t.Errorf("team counts: %+v, mine %+v", tc, c.MyTeams)
	}
	if tc := c.Teams[team.String()]; tc.InProgress != 1 || tc.Pending != 1 || c.MyTeams.InProgress != 1 || c.MyTeams.Pending != 1 {
		t.Errorf("team counts by status: %+v, mine %+v", tc, c.MyTeams)
	}
	if s := c.Stats["ticket_folder:new"]; s.Awaiting != 1 {
		t.Errorf("new folder stats: %+v", s)
	}
}

type ownStatus struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Color    string    `json:"color"`
	State    string    `json:"state"`
	Position int       `json:"position"`
}

func addStatus(t *testing.T, e *hdtest.Env, ws hdtest.WS, state, name string) ownStatus {
	t.Helper()
	var s ownStatus
	e.Do("POST", "/v1/ticket-statuses", ws.Admin.As(ws), map[string]any{"state": state, "name": name}).Want(t, 201).JSON(t, &s)
	return s
}

func newStatusEnv(t *testing.T) (*hdtest.Env, hdtest.WS) {
	t.Helper()
	e := hdtest.New(t, tickets.Register, resources.Register)
	return e, e.NewWorkspace()
}

func TestOwnStatusesAreManagedByAdmins(t *testing.T) {
	e, ws := newStatusEnv(t)
	admin, agent := ws.Admin.As(ws), ws.Agent.As(ws)
	parts := addStatus(t, e, ws, "on_hold", "  Waiting   for parts ")
	if parts.Name != "Waiting for parts" || parts.State != "on_hold" || parts.Color != "violet" {
		t.Errorf("created %+v", parts)
	}
	supplier := addStatus(t, e, ws, "on_hold", "Supplier")
	triage := addStatus(t, e, ws, "new", "Triage")

	e.Do("POST", "/v1/ticket-statuses", agent, map[string]any{"state": "new", "name": "Mine"}).Want(t, 403)
	e.Do("POST", "/v1/ticket-statuses", admin, map[string]any{"state": "new", "name": "waiting FOR parts"}).Want(t, 409)
	e.Do("POST", "/v1/ticket-statuses", admin, map[string]any{"state": "open", "name": "Whatever"}).Want(t, 422)
	e.Do("POST", "/v1/ticket-statuses", admin, map[string]any{"state": "new", "name": "<b>"}).Want(t, 422)
	e.Do("PATCH", "/v1/ticket-statuses/"+supplier.ID.String(), admin, map[string]any{"name": "With the supplier", "color": "pink"}).Want(t, 200)
	e.Do("POST", "/v1/ticket-statuses/reorder", admin, map[string]any{"state": "on_hold", "ids": []any{supplier.ID, parts.ID}}).Want(t, 200)
	e.Do("POST", "/v1/ticket-statuses/reorder", admin, map[string]any{"state": "on_hold", "ids": []any{triage.ID}}).Want(t, 422)

	var l struct {
		Data []ownStatus `json:"data"`
	}
	e.Do("GET", "/v1/ticket-statuses", agent, nil).Want(t, 200).JSON(t, &l)
	var names []string
	for _, s := range l.Data {
		names = append(names, s.Name)
	}
	if want := []string{"Triage", "With the supplier", "Waiting for parts"}; !slices.Equal(names, want) {
		t.Errorf("listed %v, want %v", names, want)
	}
}

func TestOwnStatusOnATicket(t *testing.T) {
	e, ws := newStatusEnv(t)
	agent := ws.Agent.As(ws)
	parts, triage, escalated := addStatus(t, e, ws, "on_hold", "Waiting for parts"), addStatus(t, e, ws, "new", "Triage"), addStatus(t, e, ws, "in_progress", "Escalated")
	tk := newTicket(t, e, ws, nil)
	path := "/v1/tickets/" + tk.ID.String()
	at := func(what, status, progress, own string) {
		t.Helper()
		got := getTicket(t, e, ws, tk.ID)
		p, o := "", ""
		if got.Progress != nil {
			p = *got.Progress
		}
		if got.CustomStatus != nil {
			o = got.CustomStatus.Name
		}
		if got.Status != status || p != progress || o != own {
			t.Errorf("%s: %s/%s/%q, want %s/%s/%q", what, got.Status, p, o, status, progress, own)
		}
	}
	patch := func(body map[string]any) { t.Helper(); e.Do("PATCH", path, agent, body).Want(t, 200) }

	patch(map[string]any{"custom_status_id": triage.ID})
	at("triage", "open", "new", "Triage")
	patch(map[string]any{"priority": "high"})
	at("another change keeps it", "open", "new", "Triage")
	e.Do("POST", path+"/messages", agent, map[string]any{"kind": "reply", "body_html": "<p>On it</p>"}).Want(t, 201)
	at("answered, so no longer new", "open", "in_progress", "")
	patch(map[string]any{"custom_status_id": escalated.ID})
	e.Do("POST", path+"/messages", agent, map[string]any{"kind": "reply", "body_html": "<p>Still on it</p>"}).Want(t, 201)
	at("a reply in progress keeps it", "open", "in_progress", "Escalated")
	patch(map[string]any{"custom_status_id": parts.ID})
	at("on hold", "on_hold", "", "Waiting for parts")
	patch(map[string]any{"status": "on_hold"})
	at("the status it has keeps it", "on_hold", "", "Waiting for parts")
	patch(map[string]any{"custom_status_id": nil})
	at("back to the built-in one", "on_hold", "", "")
	patch(map[string]any{"custom_status_id": parts.ID})
	inbound(t, e, ws, tk.ID, "Any news?")
	at("the customer wrote back", "open", "in_progress", "")

	e.Do("PATCH", path, agent, map[string]any{"custom_status_id": parts.ID, "status": "solved"}).Want(t, 422)
	e.Do("PATCH", path, agent, map[string]any{"custom_status_id": uuid.New()}).Want(t, 422)
	other := e.NewWorkspace()
	foreign := addStatus(t, e, other, "new", "Theirs")
	e.Do("PATCH", path, agent, map[string]any{"custom_status_id": foreign.ID}).Want(t, 422)
}

// A row's and a list's numbers by status add up to the row and the list, and each is what the
// list shows filtered by that status.
func TestTicketsByStatus(t *testing.T) {
	e, ws := newStatusEnv(t)
	agent := ws.Agent.As(ws)
	parts := addStatus(t, e, ws, "on_hold", "Waiting for parts").ID.String()
	mine := func(patch map[string]any) {
		patch["assignee_id"] = ws.Agent.ID
		e.Do("PATCH", "/v1/tickets/"+newTicket(t, e, ws, nil).ID.String(), agent, patch).Want(t, 200)
	}
	mine(map[string]any{"progress": "new"})
	mine(map[string]any{"progress": "in_progress"})
	mine(map[string]any{"progress": "in_progress"})
	mine(map[string]any{"status": "pending"})
	mine(map[string]any{"status": "on_hold"})
	mine(map[string]any{"custom_status_id": parts})
	mine(map[string]any{"status": "solved"})
	newTicket(t, e, ws, nil)

	var c tickets.TicketCounts
	e.Do("GET", "/v1/tickets/counts", agent, nil).Want(t, 200).JSON(t, &c)
	want := map[string]int{"new": 1, "in_progress": 2, "pending": 1, "on_hold": 1, parts: 1}
	if got := c.States["ticket_folder:mine"]; !maps.Equal(got, want) || c.Mine != 6 {
		t.Errorf("my tickets: %d, by status %v, want %v", c.Mine, got, want)
	}
	if got := c.States["ticket_folder:unassigned"]; !maps.Equal(got, map[string]int{"new": 1}) {
		t.Errorf("unassigned by status: %v", got)
	}

	const list1 = "assignee=me&status=open,pending,on_hold"
	var s tickets.TicketListSummary
	e.Do("GET", "/v1/tickets/summary?"+list1, agent, nil).Want(t, 200).JSON(t, &s)
	if !maps.Equal(s.States, want) || s.Total != 6 {
		t.Errorf("summary: %d, by status %v", s.Total, s.States)
	}
	for state, n := range want {
		q := state
		if state != parts {
			q = "only:" + state
		}
		if got := idsOf(list(t, e, agent, list1+"&state="+q)); len(got) != n {
			t.Errorf("state=%s: %d tickets, want %d", q, len(got), n)
		}
	}
	if got := idsOf(list(t, e, agent, list1+"&state=on_hold")); len(got) != 2 {
		t.Errorf("state=on_hold: %d tickets, want 2", len(got))
	}
	e.Do("GET", "/v1/tickets?state=only:"+parts, agent, nil).Want(t, 422)
}

func TestOwnStatusInListsCountsAndAutomations(t *testing.T) {
	e, ws := newStatusEnv(t)
	admin, agent := ws.Admin.As(ws), ws.Agent.As(ws)
	parts := addStatus(t, e, ws, "on_hold", "Waiting for parts")
	inParts, onHold := newTicket(t, e, ws, nil), newTicket(t, e, ws, nil)
	newTicket(t, e, ws, nil)
	e.Do("PATCH", "/v1/tickets/"+inParts.ID.String(), agent, map[string]any{"custom_status_id": parts.ID}).Want(t, 200)
	e.Do("PATCH", "/v1/tickets/"+onHold.ID.String(), agent, map[string]any{"status": "on_hold"}).Want(t, 200)
	for q, want := range map[string]int{
		"state=on_hold":                  2,
		"state=" + parts.ID.String():     1,
		"state=new," + parts.ID.String(): 2,
		"status=on_hold":                 2,
	} {
		if got := idsOf(list(t, e, agent, q)); len(got) != want {
			t.Errorf("%s: %d tickets, want %d", q, len(got), want)
		}
	}
	var c tickets.TicketCounts
	e.Do("GET", "/v1/tickets/counts", agent, nil).Want(t, 200).JSON(t, &c)
	if c.OnHold != 2 || c.Custom[parts.ID.String()] != 1 {
		t.Errorf("counts: on hold %d, custom %v", c.OnHold, c.Custom)
	}

	var view struct {
		ID string `json:"id"`
	}
	e.Do("POST", "/v1/views", admin, map[string]any{"name": "Parts", "shared": true, "filters": map[string]any{"state": []any{parts.ID}}}).Want(t, 201).JSON(t, &view)
	var auto struct {
		ID         string `json:"id"`
		Conditions []struct{ Value string }
		Actions    []struct{ Value string }
	}
	e.Do("POST", "/v1/automations", admin, map[string]any{"name": "Urgent waits", "trigger": "ticket_updated", "enabled": true,
		"conditions": []any{map[string]any{"field": "priority", "op": "equals", "value": "urgent"}, map[string]any{"field": "status", "op": "not_equals", "value": parts.ID}},
		"actions":    []any{map[string]any{"type": "set_status", "value": parts.ID}}}).Want(t, 201).JSON(t, &auto)
	urgent := newTicket(t, e, ws, nil)
	e.Do("PATCH", "/v1/tickets/"+urgent.ID.String(), agent, map[string]any{"priority": "urgent"}).Want(t, 200)
	runTriggers(t, e, ws.ID)
	if got := getTicket(t, e, ws, urgent.ID); got.CustomStatus == nil || got.CustomStatus.ID != parts.ID || got.Status != "on_hold" {
		t.Errorf("the automation left it %s, %v", got.Status, got.CustomStatus)
	}

	// Deleting it leaves its tickets, views and automations with the state it belonged to.
	e.Do("DELETE", "/v1/ticket-statuses/"+parts.ID.String(), admin, nil).Want(t, 204)
	if got := getTicket(t, e, ws, inParts.ID); got.CustomStatus != nil || got.Status != "on_hold" {
		t.Errorf("after deleting: %s, %v", got.Status, got.CustomStatus)
	}
	if got := idsOf(list(t, e, agent, "view_id="+view.ID)); len(got) != 3 {
		t.Errorf("the view lists %d tickets, want the 3 on hold", len(got))
	}
	e.Do("GET", "/v1/automations/"+auto.ID, admin, nil).Want(t, 200).JSON(t, &auto)
	if auto.Actions[0].Value != "on_hold" || auto.Conditions[1].Value != "on_hold" {
		t.Errorf("the automation names %+v %+v", auto.Conditions, auto.Actions)
	}
}
