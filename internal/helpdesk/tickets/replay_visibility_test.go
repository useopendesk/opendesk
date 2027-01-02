package tickets_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/core"
	"github.com/useopendesk/opendesk/internal/events"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/helpdesk/resources"
	"github.com/useopendesk/opendesk/internal/helpdesk/tickets"
)

// replayOf is GET /v1/events from the start, as a.
func replayOf(t *testing.T, e *hdtest.Env, a hdtest.Auth) []events.Envelope {
	t.Helper()
	var page struct {
		Data   []events.Envelope `json:"data"`
		Latest int64             `json:"latest_seq"`
		Resync bool              `json:"resync"`
	}
	e.Do("GET", "/v1/events?since=0&limit=1000", a, nil).Want(t, 200).JSON(t, &page)
	if page.Resync || int64(len(page.Data)) != page.Latest {
		t.Fatalf("replay of %d events up to %d, resync %v", len(page.Data), page.Latest, page.Resync)
	}
	for i, ev := range page.Data {
		if ev.Seq != int64(i)+1 {
			t.Fatalf("seq %d at %d", ev.Seq, i)
		}
	}
	return page.Data
}

func replayHas(evs []events.Envelope, text string) bool {
	for _, ev := range evs {
		if strings.Contains(string(ev.Data), text) {
			return true
		}
	}
	return false
}

func replayHasType(evs []events.Envelope, typ string, id uuid.UUID) bool {
	for _, ev := range evs {
		if ev.Type == typ && strings.Contains(string(ev.Data), id.String()) {
			return true
		}
	}
	return false
}

// A replay follows who may read a ticket now, not when its events were written: a ticket
// moved to a private team, one whose team became private, and a deleted one.
func TestReplayFollowsTicketVisibility(t *testing.T) {
	e := hdtest.New(t, core.Register, tickets.Register)
	ws := e.NewWorkspace()
	priv := addPrivateTeam(t, e, ws, map[uuid.UUID]string{ws.Admin.ID: hd.TeamLead})
	later := addPrivateTeam(t, e, ws, map[uuid.UUID]string{ws.Admin.ID: hd.TeamLead})
	e.Exec(`UPDATE teams SET private = false WHERE id = $1`, later)
	admin := ws.Admin.As(ws)

	write := func(word string, body map[string]any) uuid.UUID {
		body["subject"], body["body_html"], body["kind"] = word+" subject", "<p>"+word+" first</p>", "note"
		tk := createTicket(t, e, ws, body)
		inbound(t, e, ws, tk.ID, word+" customer")
		e.Do("POST", "/v1/tickets/"+tk.ID.String()+"/messages", admin, map[string]any{"kind": "note", "body_html": "<p>" + word + " note</p>"}).Want(t, 201)
		return tk.ID
	}
	moved := write("quokka", map[string]any{})
	write("numbat", map[string]any{"team_id": later.String()})
	deleted := write("bilby", map[string]any{})
	write("wombat", map[string]any{})
	assigned := write("dugong", map[string]any{})

	key := hdtest.Auth{Bearer: e.APIKey(ws, "tickets:read")}
	for _, word := range []string{"quokka", "numbat", "bilby", "wombat", "dugong"} {
		if !replayHas(replayOf(t, e, ws.Viewer.As(ws)), word) {
			t.Fatalf("%s is not replayed while everyone sees it", word)
		}
	}

	e.Do("PATCH", "/v1/tickets/"+moved.String(), admin, map[string]any{"team_id": priv.String()}).Want(t, 200)
	e.Do("PATCH", "/v1/teams/"+later.String(), admin, map[string]any{"private": true}).Want(t, 200)
	e.Do("DELETE", "/v1/tickets/"+deleted.String(), admin, nil).Want(t, 204)
	e.Exec(`UPDATE tickets SET team_id = $2, assignee_id = $3 WHERE id = $1`, assigned, priv, ws.Agent.ID)
	newcomer := e.AddUser(ws, auth.RoleViewer, "Newcomer")

	for name, a := range map[string]hdtest.Auth{"viewer": ws.Viewer.As(ws), "newcomer": newcomer.As(ws), "owner": ws.Owner.As(ws), "api key": key} {
		evs := replayOf(t, e, a)
		for _, word := range []string{"quokka", "numbat", "bilby", "dugong"} {
			if replayHas(evs, word) {
				t.Errorf("%s is replayed %s", name, word)
			}
		}
		if !replayHas(evs, "wombat note") {
			t.Errorf("%s is not replayed a ticket they see", name)
		}
		// What tells a client to drop a ticket carries ids alone and still reaches it.
		if !replayHasType(evs, "ticket.hidden", moved) || !replayHasType(evs, "ticket.deleted", deleted) {
			t.Errorf("%s is not told to drop the tickets", name)
		}
	}
	// The team's members read it all but the deleted ticket; an assignee reads their ticket.
	evs := replayOf(t, e, admin)
	if !replayHas(evs, "quokka note") || !replayHas(evs, "numbat note") || replayHas(evs, "bilby") {
		t.Error("a member of the private teams is not replayed what they see")
	}
	if evs := replayOf(t, e, ws.Agent.As(ws)); !replayHas(evs, "dugong note") || replayHas(evs, "quokka") {
		t.Error("an assignee is not replayed what they see")
	}
	// A restored ticket reads again.
	e.Do("POST", "/v1/tickets/"+deleted.String()+"/restore", admin, nil).Want(t, 200)
	if !replayHas(replayOf(t, e, ws.Viewer.As(ws)), "bilby note") {
		t.Error("a restored ticket is not replayed")
	}
}

// A merge moves the conversation: events of the source are replayed to those who see the
// ticket its messages are in now.
func TestReplayFollowsMergedMessages(t *testing.T) {
	e := hdtest.New(t, core.Register, tickets.Register)
	ws := e.NewWorkspace()
	target, _ := privateTicket(t, e, ws)
	src := createTicket(t, e, ws, map[string]any{"kind": "note", "body_html": "<p>quokka first</p>"})
	inbound(t, e, ws, src.ID, "quokka customer")
	e.Do("POST", "/v1/tickets/"+src.ID.String()+"/messages", ws.Agent.As(ws), map[string]any{"kind": "note", "body_html": "<p>quokka note</p>"}).Want(t, 201)
	thread := uuid.New()
	e.Exec(`INSERT INTO ticket_threads (id, workspace_id, ticket_id, subject) VALUES ($1, $2, $3, 'numbat thread')`, thread, ws.ID, src.ID)
	publish(t, e, events.Event{WorkspaceID: ws.ID, Type: "thread.created", TicketID: &src.ID,
		Data: map[string]any{"ticket_id": src.ID, "thread": map[string]any{"id": thread, "ticket_id": src.ID, "subject": "numbat thread"}}})
	viewer := ws.Viewer.As(ws)
	if evs := replayOf(t, e, viewer); !replayHas(evs, "quokka note") || !replayHas(evs, "numbat") {
		t.Fatal("the source is not replayed while everyone sees it")
	}
	e.Do("POST", "/v1/tickets/"+src.ID.String()+"/merge", ws.Admin.As(ws), map[string]any{"into_id": target.ID.String()}).Want(t, 200)
	e.Do("GET", "/v1/tickets/"+src.ID.String(), viewer, nil).Want(t, 200)
	evs := replayOf(t, e, viewer)
	// The customer's words stay on the source as its preview, which the viewer still reads there.
	for _, text := range []string{"quokka first", "quokka note", "numbat"} {
		if replayHas(evs, text) {
			t.Errorf("replayed %q, now in a ticket the viewer cannot see", text)
		}
	}
	for _, ev := range evs {
		if strings.HasPrefix(ev.Type, "message.") && strings.Contains(string(ev.Data), "quokka") {
			t.Errorf("replayed %s of a moved message", ev.Type)
		}
	}
	if evs := replayOf(t, e, ws.Admin.As(ws)); !replayHas(evs, "quokka note") || !replayHas(evs, "numbat") {
		t.Error("a member of the target's team is not replayed the conversation")
	}
}

// Saved replies and views of a team are replayed to those who see the team now.
func TestReplayFollowsTeamResources(t *testing.T) {
	e := hdtest.New(t, core.Register, tickets.Register, resources.Register)
	ws := e.NewWorkspace()
	admin := ws.Admin.As(ws)
	team := addPrivateTeam(t, e, ws, map[uuid.UUID]string{ws.Admin.ID: hd.TeamLead})
	priv := addPrivateTeam(t, e, ws, map[uuid.UUID]string{ws.Admin.ID: hd.TeamLead})
	e.Exec(`UPDATE teams SET private = false WHERE id = $1`, team)
	var moved struct {
		ID string `json:"id"`
	}
	e.Do("POST", "/v1/saved-replies", admin, map[string]any{"title": "One", "body_html": "<p>quokka</p>", "team_id": team.String()}).Want(t, 201)
	e.Do("POST", "/v1/saved-replies", admin, map[string]any{"title": "Two", "body_html": "<p>numbat</p>"}).Want(t, 201).JSON(t, &moved)
	e.Do("POST", "/v1/saved-replies", admin, map[string]any{"title": "Three", "body_html": "<p>wombat</p>"}).Want(t, 201)
	e.Do("POST", "/v1/views", admin, map[string]any{"name": "bilby", "team_id": team.String()}).Want(t, 201)
	viewer := ws.Viewer.As(ws)
	evs := replayOf(t, e, viewer)
	for _, word := range []string{"quokka", "numbat", "wombat", "bilby"} {
		if !replayHas(evs, word) {
			t.Fatalf("%s is not replayed while everyone sees it", word)
		}
	}
	e.Do("PATCH", "/v1/teams/"+team.String(), admin, map[string]any{"private": true}).Want(t, 200)
	e.Exec(`UPDATE saved_replies SET team_id = $2 WHERE id = $1`, moved.ID, priv)
	evs = replayOf(t, e, viewer)
	for _, word := range []string{"quokka", "numbat", "bilby"} {
		if replayHas(evs, word) {
			t.Errorf("replayed %s of a private team", word)
		}
	}
	if !replayHas(evs, "wombat") {
		t.Error("a saved reply of no team is not replayed")
	}
	if evs := replayOf(t, e, admin); !replayHas(evs, "quokka") || !replayHas(evs, "bilby") {
		t.Error("the team is not replayed its own")
	}
}

// A team event keeps the team, and its members only for those who see the team now.
func TestReplayFollowsTeamMembers(t *testing.T) {
	e := hdtest.New(t, core.Register, tickets.Register)
	ws := e.NewWorkspace()
	admin, viewer := ws.Admin.As(ws), ws.Viewer.As(ws)
	var team struct {
		ID uuid.UUID `json:"id"`
	}
	e.Do("POST", "/v1/teams", admin, map[string]any{"name": "Quokka", "members": []map[string]any{{"user_id": ws.Admin.ID, "role": "lead"}, {"user_id": ws.Agent.ID, "role": "member"}}}).
		Want(t, 201).JSON(t, &team)
	names := func(a hdtest.Auth) (found, members bool) {
		for _, ev := range replayOf(t, e, a) {
			if ev.Type == "team.created" && strings.Contains(string(ev.Data), team.ID.String()) {
				return strings.Contains(string(ev.Data), "Quokka"), strings.Contains(string(ev.Data), ws.Agent.ID.String())
			}
		}
		return false, false
	}
	if found, members := names(viewer); !found || !members {
		t.Fatalf("a public team: named %v, with members %v", found, members)
	}
	e.Do("PATCH", "/v1/teams/"+team.ID.String(), admin, map[string]any{"private": true}).Want(t, 200)
	if found, members := names(viewer); !found || members {
		t.Errorf("a private team to a viewer outside it: named %v, with members %v", found, members)
	}
	if found, members := names(admin); !found || !members {
		t.Errorf("a private team to its lead: named %v, with members %v", found, members)
	}
}

func publish(t *testing.T, e *hdtest.Env, ev events.Event) {
	t.Helper()
	if err := e.D.DB.Tx(e.Ctx, func(tx pgx.Tx) error { _, err := events.Publish(e.Ctx, tx, ev); return err }); err != nil {
		t.Fatal(err)
	}
}
