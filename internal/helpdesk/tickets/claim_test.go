package tickets_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/ids"
	"github.com/useopendesk/opendesk/internal/jobs"
)

func assigneeOf(t *testing.T, e *hdtest.Env, ws hdtest.WS, id uuid.UUID) uuid.UUID {
	t.Helper()
	if a := getTicket(t, e, ws, id).Assignee; a != nil {
		return a.ID
	}
	return uuid.Nil
}

// claimedVia is how the ticket's latest assignment came about ("" when it does not say).
func claimedVia(e *hdtest.Env, id uuid.UUID) string {
	var via string
	e.Scalar(`SELECT COALESCE((SELECT data->>'via' FROM activities WHERE ticket_id = $1 AND type = 'assigned' ORDER BY created_at DESC, id DESC LIMIT 1), '')`, &via, id)
	return via
}

func TestWorkingOnATicketTakesIt(t *testing.T) {
	e, ws := newEnv(t)
	me, other := ws.Agent.ID, ws.Admin.ID
	agent := ws.Agent.As(ws)
	key := hdtest.Auth{Bearer: e.APIKey(ws, auth.ScopeTicketsRead, auth.ScopeTicketsWrite)}
	patch := func(a hdtest.Auth, body map[string]any) func(uuid.UUID) {
		return func(id uuid.UUID) { e.Do("PATCH", "/v1/tickets/"+id.String(), a, body).Want(t, 200) }
	}
	post := func(a hdtest.Auth, body map[string]any) func(uuid.UUID) {
		return func(id uuid.UUID) { e.Do("POST", "/v1/tickets/"+id.String()+"/messages", a, body).Want(t, 201) }
	}
	reply := map[string]any{"kind": "reply", "body_html": "<p>On it</p>"}
	team := ids.New()
	e.Exec(`INSERT INTO teams (id, workspace_id, name) VALUES ($1, $2, 'Tier 2')`, team, ws.ID)
	handOver := ids.New()
	e.Exec(`INSERT INTO saved_replies (id, workspace_id, title, body_html, actions) VALUES ($1, $2, 'Escalate', '<p>Passed on</p>', jsonb_build_object('team_id', $3::text))`,
		handOver, ws.ID, team.String())

	for _, c := range []struct {
		name string
		do   func(uuid.UUID)
		want uuid.UUID
		via  string
	}{
		{"a reply", post(agent, reply), me, "reply"},
		{"a reply that solves", post(agent, map[string]any{"kind": "reply", "body_html": "<p>Done</p>", "status": "solved"}), me, "reply"},
		{"a status", patch(agent, map[string]any{"status": "pending"}), me, "status"},
		{"solving", patch(agent, map[string]any{"status": "solved"}), me, "status"},
		{"in progress", patch(agent, map[string]any{"progress": "in_progress"}), me, "status"},
		{"snoozing", patch(agent, map[string]any{"snoozed_until": time.Now().Add(time.Hour).Format(time.RFC3339)}), me, "status"},
		{"a note with a status", post(agent, map[string]any{"kind": "note", "body_html": "<p>Parts ordered</p>", "status": "on_hold"}), me, "status"},

		{"a note", post(agent, map[string]any{"kind": "note", "body_html": "<p>Odd</p>"}), uuid.Nil, ""},
		{"a priority", patch(agent, map[string]any{"priority": "high"}), uuid.Nil, ""},
		{"the status it has", patch(agent, map[string]any{"status": "open"}), uuid.Nil, ""},
		{"marking it new", patch(agent, map[string]any{"progress": "new"}), uuid.Nil, ""},
		{"spam", patch(agent, map[string]any{"spam": true, "status": "closed"}), uuid.Nil, ""},
		{"a status left unassigned", patch(agent, map[string]any{"status": "pending", "assignee_id": nil}), uuid.Nil, ""},
		{"a status for someone else", patch(agent, map[string]any{"status": "pending", "assignee_id": other.String()}), other, ""},
		{"a status with a team", patch(agent, map[string]any{"status": "pending", "team_id": team.String()}), uuid.Nil, ""},
		{"a saved reply that hands over", post(agent, map[string]any{"kind": "reply", "body_html": "<p>Passed on</p>", "saved_reply_ids": []string{handOver.String()}}), uuid.Nil, ""},
		{"an API key's reply", post(key, reply), uuid.Nil, ""},
		{"an API key's status", patch(key, map[string]any{"status": "pending"}), uuid.Nil, ""},
		{"a bulk change", func(id uuid.UUID) {
			e.Do("POST", "/v1/tickets/bulk", agent, map[string]any{"ids": []string{id.String()}, "patch": map[string]any{"status": "solved"}}).Want(t, 200)
		}, uuid.Nil, ""},
	} {
		tk := newTicket(t, e, ws, nil)
		c.do(tk.ID)
		if got := assigneeOf(t, e, ws, tk.ID); got != c.want {
			t.Errorf("%s: assigned to %s, want %s", c.name, got, c.want)
		}
		if got := claimedVia(e, tk.ID); got != c.via {
			t.Errorf("%s: via %q, want %q", c.name, got, c.via)
		}
	}

	// A merge closes one ticket and may open the other: nobody takes either.
	src, dst := newTicket(t, e, ws, nil), newTicket(t, e, ws, nil)
	e.Exec(`UPDATE tickets SET status = 'solved', solved_at = now() WHERE id = $1`, dst.ID)
	e.Do("POST", "/v1/tickets/"+src.ID.String()+"/merge", agent, map[string]any{"into_id": dst.ID.String()}).Want(t, 200)
	if a, b := assigneeOf(t, e, ws, src.ID), assigneeOf(t, e, ws, dst.ID); a != uuid.Nil || b != uuid.Nil {
		t.Errorf("merged tickets assigned to %s and %s", a, b)
	}

	// Someone's ticket stays theirs.
	theirs := newTicket(t, e, ws, map[string]any{"assignee_id": other.String()})
	post(agent, reply)(theirs.ID)
	patch(agent, map[string]any{"status": "solved"})(theirs.ID)
	if got := assigneeOf(t, e, ws, theirs.ID); got != other {
		t.Errorf("a colleague's ticket went to %s", got)
	}

	e.Do("PATCH", "/v1/tickets/"+newTicket(t, e, ws, nil).ID.String(), ws.Viewer.As(ws), map[string]any{"status": "pending"}).Want(t, 403)
}

func TestWorkingOnATicketTurnedOff(t *testing.T) {
	e, ws := newEnv(t)
	e.SetSettings(ws, map[string]any{"assign_on_action": false})
	tk := newTicket(t, e, ws, nil)
	path := "/v1/tickets/" + tk.ID.String()
	e.Do("POST", path+"/messages", ws.Agent.As(ws), map[string]any{"kind": "reply", "body_html": "<p>Hi</p>"}).Want(t, 201)
	e.Do("PATCH", path, ws.Agent.As(ws), map[string]any{"status": "solved"}).Want(t, 200)
	if got := assigneeOf(t, e, ws, tk.ID); got != uuid.Nil {
		t.Errorf("assigned to %s with the setting off", got)
	}
}

// An automation that assigns tickets nobody has decides who gets them; others change nothing.
func TestWorkingOnATicketWithAnAssigningAutomation(t *testing.T) {
	unassigned := []map[string]string{{"field": "assignee_id", "op": "equals", "value": "none"}}
	urgent := []map[string]string{{"field": "priority", "op": "equals", "value": "urgent"}}
	replier := []map[string]string{{"type": "assign_replier", "value": ""}}
	tag := []map[string]string{{"type": "add_tag", "value": "seen"}}
	for _, c := range []struct {
		name, trigger      string
		conds, acts        []map[string]string
		onReply, onPending bool
	}{
		{"assigns on a reply", jobs.TriggerAgentReplied, unassigned, replier, false, true},
		{"assigns on a change", jobs.TriggerTicketUpdated, unassigned, replier, true, false},
		{"only labels", jobs.TriggerAgentReplied, unassigned, tag, true, true},
		{"assigns whoever has it", jobs.TriggerAgentReplied, urgent, replier, true, true},
	} {
		e, ws := newEnv(t)
		id := addAutomation(t, e, ws, c.trigger, 0, c.conds, c.acts)
		check := func(when string, want bool, do func(path string)) {
			t.Helper()
			tk := newTicket(t, e, ws, nil)
			do("/v1/tickets/" + tk.ID.String())
			if got := assigneeOf(t, e, ws, tk.ID) == ws.Agent.ID; got != want {
				t.Errorf("%s: taken by %s = %v, want %v", c.name, when, got, want)
			}
		}
		reply := func(path string) {
			e.Do("POST", path+"/messages", ws.Agent.As(ws), map[string]any{"kind": "reply", "body_html": "<p>Hi</p>"}).Want(t, 201)
		}
		pending := func(path string) {
			e.Do("PATCH", path, ws.Agent.As(ws), map[string]any{"status": "pending"}).Want(t, 200)
		}
		check("a reply", c.onReply, reply)
		check("a status", c.onPending, pending)
		e.Exec(`UPDATE automations SET enabled = false WHERE id = $1`, id)
		check("a reply, automation off", true, reply)
		check("a status, automation off", true, pending)
	}
}

// A person who turned it off takes nothing by working on it; their colleagues still do.
func TestWorkingOnATicketTurnedOffByOnePerson(t *testing.T) {
	e, ws := newEnv(t)
	e.Exec(`UPDATE users SET assign_on_action = false WHERE id = $1`, ws.Agent.ID)
	tk := newTicket(t, e, ws, nil)
	path := "/v1/tickets/" + tk.ID.String()
	reply := map[string]any{"kind": "reply", "body_html": "<p>Hi</p>"}
	e.Do("POST", path+"/messages", ws.Agent.As(ws), reply).Want(t, 201)
	e.Do("PATCH", path, ws.Agent.As(ws), map[string]any{"status": "pending"}).Want(t, 200)
	if got := assigneeOf(t, e, ws, tk.ID); got != uuid.Nil {
		t.Errorf("assigned to %s, who turned it off", got)
	}
	e.Do("POST", path+"/messages", ws.Admin.As(ws), reply).Want(t, 201)
	if got := assigneeOf(t, e, ws, tk.ID); got != ws.Admin.ID {
		t.Errorf("assigned to %s, want the admin", got)
	}
}

func TestWorkingOnATeamsTicket(t *testing.T) {
	e, ws := newEnv(t)
	team := ids.New()
	e.Exec(`INSERT INTO teams (id, workspace_id, name) VALUES ($1, $2, 'Billing')`, team, ws.ID)
	e.Exec(`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'observer')`, team, ws.Agent.ID)
	reply := func(u hdtest.User, id uuid.UUID) {
		t.Helper()
		e.Do("POST", "/v1/tickets/"+id.String()+"/messages", u.As(ws), map[string]any{"kind": "reply", "body_html": "<p>Hi</p>"}).Want(t, 201)
	}
	tk := newTicket(t, e, ws, map[string]any{"team_id": team.String()})
	reply(ws.Agent, tk.ID)
	if got := assigneeOf(t, e, ws, tk.ID); got != uuid.Nil {
		t.Errorf("an observer took it: %s", got)
	}
	// Someone who is not on an open team may still take its ticket.
	reply(ws.Admin, tk.ID)
	if got := assigneeOf(t, e, ws, tk.ID); got != ws.Admin.ID {
		t.Errorf("assigned to %s, want the admin", got)
	}
}

func TestFilingAwayABotsConversation(t *testing.T) {
	e, ws := newEnv(t)
	agent := ws.Agent.As(ws)
	botAnswered := func() uuid.UUID {
		t.Helper()
		tk := newTicket(t, e, ws, nil)
		if err := e.D.DB.Tx(e.Ctx, func(tx pgx.Tx) error {
			_, err := domain.AddMessage(e.Ctx, tx, e.D.Jobs, domain.NewMessage{WorkspaceID: ws.ID, TicketID: tk.ID, Kind: "reply", Direction: "outbound",
				AuthorType: "system", BodyHTML: "<p>Try again</p>", BodyText: "Try again", Trigger: "none", AI: true})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}
	set := func(id uuid.UUID, status string) {
		t.Helper()
		e.Do("PATCH", "/v1/tickets/"+id.String(), agent, map[string]any{"status": status}).Want(t, 200)
	}

	filed := botAnswered()
	set(filed, "solved")
	if got := assigneeOf(t, e, ws, filed); got != uuid.Nil {
		t.Errorf("solving the bot's conversation assigned it to %s", got)
	}
	taken := botAnswered()
	set(taken, "pending")
	if got := assigneeOf(t, e, ws, taken); got != ws.Agent.ID {
		t.Errorf("working on the bot's conversation: %s, want the agent", got)
	}
	handed := botAnswered()
	e.Exec(`UPDATE tickets SET custom = custom || '{"ai_handoff": true}' WHERE id = $1`, handed)
	set(handed, "solved")
	if got := assigneeOf(t, e, ws, handed); got != ws.Agent.ID {
		t.Errorf("solving after a hand-over: %s, want the agent", got)
	}
}
