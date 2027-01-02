package core

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/useopendesk/opendesk/internal/config"
	"github.com/useopendesk/opendesk/internal/core/oauthgrant"
	"github.com/useopendesk/opendesk/internal/crypto"
)

type startedAgent struct{ device, user string }

func (c *client) startAgent(body map[string]any) startedAgent {
	c.e.t.Helper()
	r := c.do("POST", "/v1/auth/agent/start", body)
	if r.Status != 200 {
		c.e.t.Fatalf("agent start: %d %s", r.Status, r.Raw)
	}
	a := startedAgent{r.str("device_code"), r.str("user_code")}
	if r.str("verification_uri_complete") != "http://app.test/connect?code="+a.user {
		c.e.t.Fatalf("link: %s", r.Raw)
	}
	return a
}

func (r resp) strings(key string) []string {
	var out []string
	list, _ := r.Body[key].([]any)
	for _, v := range list {
		out = append(out, v.(string))
	}
	return out
}

// An agent on an earlier copy of the guide still sends an address and asks for a key with a
// code. It gets the link, and nobody gets an email.
func TestAgentWithAnAddressGetsTheLink(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	ctx := context.Background()
	jobs := func() (n int) {
		if err := e.d.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	owner, known := e.signup("ben")
	c := e.client()
	before := jobs()
	for _, email := range []string{known, uniqueEmail(t, "jane.doe"), "not an address"} {
		r := c.do("POST", "/v1/auth/agent/start", map[string]any{"client_name": "Codex", "email": email, "workspace_name": "Example support"})
		if r.Status != 200 || r.Body["code_emailed"] != false || !strings.Contains(r.str("verification_uri_complete"), "/connect?code=") {
			t.Fatalf("start with %s: %d %s", email, r.Status, r.Raw)
		}
		if v := c.do("POST", "/v1/auth/agent/verify", map[string]any{"device_code": r.str("device_code"), "code": "123456"}); v.Status != 409 || v.str("code") != "agent_approval_required" {
			t.Fatalf("verify: %d %s", v.Status, v.Raw)
		}
		if l := owner.do("POST", "/v1/agent-requests/lookup", map[string]any{"code": r.str("user_code")}); l.str("workspace_name") != "Example support" {
			t.Fatalf("the request is gone: %d %s", l.Status, l.Raw)
		}
	}
	if after := jobs(); after != before {
		t.Fatalf("starting queued %d jobs", after-before)
	}
}

func TestAgentApproval(t *testing.T) {
	e := newEnv(t)
	owner, email := e.signup("ola")
	wid := owner.newWorkspace("Ola desk")
	agent := e.client()
	a := agent.startAgent(map[string]any{"client_name": "Claude Code", "scopes": []string{"tickets:read", "settings:write"}})

	poll := func() resp { return agent.do("POST", "/v1/auth/agent/poll", map[string]any{"device_code": a.device}) }
	if r := poll(); r.str("status") != "pending" {
		t.Fatalf("before: %d %s", r.Status, r.Raw)
	}
	r := owner.do("POST", "/v1/agent-requests/lookup", map[string]any{"code": strings.ToLower(strings.ReplaceAll(a.user, "-", " "))})
	if r.Status != 200 || r.str("client_name") != "Claude Code" || r.str("user_code") != a.user {
		t.Fatalf("lookup: %d %s", r.Status, r.Raw)
	}
	if r := e.client().do("POST", "/v1/agent-requests/lookup", map[string]any{"code": a.user}); r.Status != 401 {
		t.Fatalf("lookup signed out: %d", r.Status)
	}
	// Like creating a key: a sign-in from long ago has to be renewed first.
	ctx := context.Background()
	age := func(d time.Duration) {
		if _, err := e.d.DB.Pool.Exec(ctx, `UPDATE sessions SET created_at = $2 WHERE user_id = (SELECT id FROM users WHERE email = $1)`, email, time.Now().Add(-d)); err != nil {
			t.Fatal(err)
		}
	}
	age(13 * time.Hour)
	if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user}); r.str("code") != "reauth_required" {
		t.Fatalf("old sign-in: %d %s", r.Status, r.Raw)
	}
	age(0)
	if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user}); r.Status != 204 {
		t.Fatalf("approve: %d %s", r.Status, r.Raw)
	}
	r = poll()
	if r.str("status") != "approved" || r.str("workspace", "id") != wid || !slices.Contains(r.strings("scopes"), "settings:write") {
		t.Fatalf("collect: %d %s", r.Status, r.Raw)
	}
	key := e.client()
	key.token = r.str("api_key")
	if w := key.do("PATCH", "/v1/workspace", map[string]any{"name": "Ola help"}); w.Status != 200 {
		t.Fatalf("an approved scope does not work: %d %s", w.Status, w.Raw)
	}
	if r := poll(); r.str("code") != "request_expired" {
		t.Fatalf("collected twice: %d %s", r.Status, r.Raw)
	}
}

// An agent works in the mail accounts its approver picks, and in no mail without any.
func TestAgentApprovalPicksMail(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Collab = true })
	owner, email := e.signup("mia")
	wid := uuid.MustParse(owner.newWorkspace("Mia desk"))
	ctx := context.Background()
	account := uuid.New()
	if _, err := e.d.DB.Pool.Exec(ctx, `INSERT INTO collab_accounts (id, workspace_id, owner_id, provider, email)
		VALUES ($1, $2, (SELECT id FROM users WHERE email = $3), 'microsoft', 'mia@example.test')`, account, wid, email); err != nil {
		t.Fatal(err)
	}
	agent := e.client()
	for name, picked := range map[string][]uuid.UUID{"none": nil, "one": {account}} {
		a := agent.startAgent(map[string]any{"client_name": "Claude Code"})
		r := owner.do("POST", "/v1/agent-requests/lookup", map[string]any{"code": a.user})
		if !strings.Contains(string(r.Raw), "mia@example.test") {
			t.Fatalf("%s: lookup offers no account: %s", name, r.Raw)
		}
		if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user, "mail_account_ids": []uuid.UUID{uuid.New()}}); r.Status != 404 {
			t.Fatalf("%s: unknown account: %d %s", name, r.Status, r.Raw)
		}
		if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user, "mail_account_ids": picked}); r.Status != 204 {
			t.Fatalf("%s: approve: %d %s", name, r.Status, r.Raw)
		}
		r = agent.do("POST", "/v1/auth/agent/poll", map[string]any{"device_code": a.device})
		if r.str("status") != "approved" || slices.Contains(r.strings("scopes"), "collab:draft") != (len(picked) > 0) {
			t.Fatalf("%s: collect: %d %s", name, r.Status, r.Raw)
		}
		var draft, mail, send []uuid.UUID
		if err := e.d.DB.Pool.QueryRow(ctx, `SELECT draft_account_ids, mail_account_ids, send_account_ids FROM api_keys WHERE key_hash = $1`,
			crypto.HashToken(r.str("api_key"))).Scan(&draft, &mail, &send); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(draft, picked) || !slices.Equal(mail, picked) || !slices.Equal(send, picked) {
			t.Fatalf("%s: accounts %v %v %v", name, draft, mail, send)
		}
	}
}

func TestAgentApprovalNeedsAnAdmin(t *testing.T) {
	e := newEnv(t)
	owner, email := e.signup("ida")
	owner.newWorkspace("Ida desk")
	agent := e.client()
	role := func(r string) {
		if _, err := e.d.DB.Pool.Exec(context.Background(), `UPDATE members SET role = $2 WHERE user_id = (SELECT id FROM users WHERE email = $1)`, email, r); err != nil {
			t.Fatal(err)
		}
	}
	a := agent.startAgent(map[string]any{"client_name": "Cursor"})
	role("agent")
	if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user}); r.Status != 403 {
		t.Fatalf("an agent approved: %d %s", r.Status, r.Raw)
	}
	role("owner")
	if r := owner.do("POST", "/v1/agent-requests/approve", map[string]any{"code": a.user}); r.Status != 204 {
		t.Fatalf("approve: %d %s", r.Status, r.Raw)
	}
	// Losing the role before the agent collects the key counts.
	role("viewer")
	if r := agent.do("POST", "/v1/auth/agent/poll", map[string]any{"device_code": a.device}); r.str("api_key") != "" || r.Status != 410 {
		t.Fatalf("collected for a viewer: %d %s", r.Status, r.Raw)
	}
}

func TestAgentDeniedAndRefused(t *testing.T) {
	e := newEnv(t)
	owner, _ := e.signup("dee")
	agent := e.client()
	a := agent.startAgent(map[string]any{"client_name": "Cursor"})
	if r := owner.do("POST", "/v1/agent-requests/deny", map[string]any{"code": a.user}); r.Status != 204 {
		t.Fatalf("deny: %d %s", r.Status, r.Raw)
	}
	if r := agent.do("POST", "/v1/auth/agent/poll", map[string]any{"device_code": a.device}); r.str("status") != "denied" {
		t.Fatalf("after deny: %d %s", r.Status, r.Raw)
	}
	for name, body := range map[string]map[string]any{
		"notes scope":   {"client_name": "Cursor", "scopes": []string{"collab:notes"}},
		"unknown scope": {"client_name": "Cursor", "scopes": []string{"everything"}},
		"no name":       {"client_name": " "},
		"a link":        {"client_name": "Go to https://spam.example"},
	} {
		if r := agent.do("POST", "/v1/auth/agent/start", body); r.Status < 400 || r.Status >= 500 {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
}

func TestAgentGuide(t *testing.T) {
	for name, open := range map[string]bool{"open": true, "closed": false} {
		e := newEnv(t, emailSignInOn, func(c *config.Config) { c.SignupEnabled = open })
		r := e.client().do("GET", "/auth.md", nil)
		text := string(r.Raw)
		if r.Status != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/markdown") || !strings.Contains(text, "http://api.test/v1/auth/agent/start") {
			t.Fatalf("%s: %d %s", name, r.Status, text)
		}
		if strings.Contains(text, "by invitation") == open || strings.Contains(text, "agent/verify") || strings.Contains(text, "{{") || strings.Contains(text, "\n\n\n") || strings.Contains(text, "—") {
			t.Errorf("%s: %s", name, text)
		}
		for _, s := range oauthgrant.Scopes {
			if !strings.Contains(text, "`"+s+"`") {
				t.Errorf("%s: scope %s missing", name, s)
			}
		}
	}
}
