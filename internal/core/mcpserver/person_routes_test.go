package mcpserver

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/useopendesk/opendesk/internal/ids"
)

// A route that is a person's own refuses an AI client connected as them, whatever it was
// granted, as it refuses an API key (contracts/agent.md "OAuth"), and the person keeps it.
func TestPersonRoutesRefuseAIClients(t *testing.T) {
	e := newEnv(t)
	tk := e.ticket("Login issue", "I can't sign in.")
	person := e.WS.Admin.As(e.WS)
	contact, mailbox := ids.New(), ids.New()
	e.Exec(`INSERT INTO contacts (id, workspace_id, name, email) VALUES ($1, $2, 'Ana', $3)`, contact, e.WS.ID, "ana-"+contact.String()[24:]+"@example.com")
	e.Exec(`INSERT INTO mailboxes (id, workspace_id, name, email, inbound_kind, forwarding_token, outbound_kind, brand_id)
		VALUES ($1, $2, 'Support', $3, 'forwarding', $4, 'system', $5)`, mailbox, e.WS.ID, "support-"+mailbox.String()[24:]+"@example.com", "fw-"+mailbox.String(), e.WS.BrandID)
	var note struct {
		ID uuid.UUID `json:"id"`
	}
	base := "/v1/tickets/" + tk.ID.String()
	e.Do("POST", base+"/messages", person, map[string]any{"kind": "note", "body_html": "<p>Remember this.</p>"}).Want(t, 201).JSON(t, &note)
	msg := base + "/messages/" + note.ID.String()

	_, granted := e.connectAs(e.WS.Admin, "")
	s := e.session(granted.AccessToken)
	if !slices.Contains(strings.Fields(granted.Scope), "tickets:write") {
		t.Fatalf("scope %q", granted.Scope)
	}
	target := map[string]any{"ids": []uuid.UUID{contact}}
	send := map[string]any{"ids": []uuid.UUID{contact}, "mailbox_id": mailbox, "subject": "Notice", "body_html": "<p>Hello</p>", "label": "Notice"}
	for _, r := range []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/v1/contacts/message/preview", target},
		{"POST", "/v1/contacts/message", send},
		{"POST", "/v1/contact-messages/" + ids.New().String() + "/cancel", nil},
		{"GET", base + "/reply-draft", nil},
		{"PUT", base + "/reply-draft", map[string]any{"body_html": "<p>Hello</p>"}},
		{"DELETE", base + "/reply-draft", nil},
		{"POST", base + "/reply-draft/schedule", map[string]any{"send_at": "2099-01-01T00:00:00Z", "reply": map[string]any{"kind": "reply", "body_html": "<p>Hello</p>"}}},
		{"DELETE", base + "/reply-draft/schedule", nil},
		{"POST", base + "/reply-draft/send", nil},
		{"POST", base + "/typing", nil},
		{"DELETE", msg, nil},
		{"POST", msg + "/restore", nil},
		{"POST", msg + "/purge", nil},
		{"POST", base + "/panels/" + ids.New().String() + "/actions", map[string]any{"action": "refund"}},
	} {
		tool, args := "api_write", map[string]any{"method": r.method, "path": r.path}
		if r.method == http.MethodGet {
			tool, args = "api_read", map[string]any{"path": r.path}
		}
		if r.body != nil {
			args["body"] = r.body
		}
		res := call(t, s, tool, args, nil)
		if out := text(res); !res.IsError || !strings.Contains(out, "not allowed") && !strings.Contains(out, "signed-in member") && !strings.Contains(out, "permission") {
			t.Errorf("%s %s as an AI client: %s", r.method, r.path, out)
		}
	}
	var n int
	e.Scalar(`SELECT (SELECT count(*) FROM contact_messages WHERE workspace_id = $1) + (SELECT count(*) FROM ticket_reply_drafts WHERE workspace_id = $1)
		+ (SELECT count(*) FROM messages WHERE workspace_id = $1 AND deleted_at IS NOT NULL)`, &n, e.WS.ID)
	if n != 0 {
		t.Errorf("%d rows written for an AI client", n)
	}

	// What a connection is for still works, and the person has every one of these routes.
	if res := call(t, s, "add_note", map[string]any{"ticket": tk.ID.String(), "body": "Looked into it."}, nil); res.IsError {
		t.Errorf("add_note: %s", text(res))
	}
	e.Do("POST", "/v1/contacts/message/preview", person, target).Want(t, 200)
	e.Do("POST", "/v1/contacts/message", person, send).Want(t, 202)
	e.Do("PUT", base+"/reply-draft", person, map[string]any{"body_html": "<p>Hello</p>"}).Want(t, 200)
	e.Do("POST", base+"/typing", person, nil).Want(t, 204)
	e.Do("DELETE", msg, person, nil).Want(t, 204)
	e.Do("POST", msg+"/restore", person, nil).Want(t, 200)
}
