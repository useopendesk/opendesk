package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/riverqueue/river"
)

// emailToken reads the confirmation link last sent to addr.
func (e *testEnv) emailToken(addr string) string {
	e.t.Helper()
	subject, text := e.lastMail(addr)
	tok := tokenFromText(text, "/verify?token=")
	if subject != "Confirm your new email" || tok == "" {
		e.t.Fatalf("no confirmation link: %q %s", subject, text)
	}
	return tok
}

func (e *testEnv) wantStatus(what string, r resp, status int, code string) {
	e.t.Helper()
	if r.Status != status || (code != "" && r.str("code") != code) {
		e.t.Fatalf("%s: %d %s, want %d %s", what, r.Status, r.Raw, status, code)
	}
}

func TestChangeEmail(t *testing.T) {
	e := newEnv(t)
	u, old := e.signup("mover")
	wid := u.newWorkspace("Movers")
	_, other := e.signup("other")
	next := uniqueEmail(t, "moved")
	ask := func(email, password string) resp {
		return u.do("POST", "/v1/me/email", map[string]any{"email": email, "password": password})
	}

	e.wantStatus("wrong password", ask(next, "not the password"), 401, "invalid_credentials")
	e.wantStatus("bad address", ask("nope", goodPassword), 422, "invalid_email")
	e.wantStatus("same address", ask(strings.ToUpper(old), goodPassword), 422, "email_unchanged")
	e.wantStatus("address in use", ask(other, goodPassword), 409, "email_taken")

	r := ask("  "+strings.ToUpper(next), goodPassword)
	e.wantStatus("ask", r, 200, "")
	if r.str("email") != old || r.str("pending_email") != next || r.str("expires_at") == "" {
		t.Fatalf("pending: %s", r.Raw)
	}
	subject, text := e.lastMail(old)
	if subject != "Your sign-in email is about to change" || strings.Contains(text, next) {
		t.Fatalf("notice to the old address: %q %s", subject, text)
	}
	first := e.emailToken(next)

	// Nothing moved yet: the old address signs in, the new one does not.
	e.wantStatus("old signs in", e.client().do("POST", "/v1/auth/login", map[string]any{"email": old, "password": goodPassword}), 200, "")
	e.wantStatus("new does not yet", e.client().do("POST", "/v1/auth/login", map[string]any{"email": next, "password": goodPassword}), 401, "")

	// Asking again replaces the link.
	e.wantStatus("ask again", ask(next, goodPassword), 200, "")
	verify := func(tok string) resp {
		return e.client().do("POST", "/v1/auth/email/verify", map[string]any{"token": tok})
	}
	e.wantStatus("replaced link", verify(first), 400, "invalid_token")

	// A reset link that went to the old address stops working once the account left it.
	if err := (&forgotWorker{s: e.s}).Work(context.Background(), &river.Job[forgotArgs]{Args: forgotArgs{Email: old}}); err != nil {
		t.Fatal(err)
	}
	_, text = e.lastMail(old)
	reset := tokenFromText(text, "/reset?token=")

	tok := e.emailToken(next)
	e.wantStatus("confirm", verify(tok), 204, "")
	e.wantStatus("link reused", verify(tok), 400, "invalid_token")
	me := u.do("GET", "/v1/me", nil)
	if me.str("user", "email") != next || me.Body["user"].(map[string]any)["email_verified"] != true {
		t.Fatalf("me: %s", me.Raw)
	}
	if c := u.do("GET", "/v1/me/email", nil); c.str("email") != next || c.Body["pending_email"] != nil {
		t.Fatalf("still pending: %s", c.Raw)
	}
	e.wantStatus("new signs in", e.client().do("POST", "/v1/auth/login", map[string]any{"email": next, "password": goodPassword}), 200, "")
	e.wantStatus("old does not", e.client().do("POST", "/v1/auth/login", map[string]any{"email": old, "password": goodPassword}), 401, "")
	e.wantStatus("old reset link", e.client().do("POST", "/v1/auth/password/reset", map[string]any{"token": reset, "password": goodPassword + "!"}), 400, "invalid_token")
	if subject, _ := e.lastMail(old); subject != "Your sign-in email was changed" {
		t.Fatalf("old address told: %q", subject)
	}
	var audits, events int
	if err := e.d.DB.Pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM audit_logs WHERE workspace_id = $1 AND action IN ('email.change_requested', 'email.changed')),
		(SELECT count(*) FROM events WHERE workspace_id = $1 AND type = 'member.updated' AND data::text LIKE '%' || $2 || '%')`, wid, next).Scan(&audits, &events); err != nil {
		t.Fatal(err)
	}
	if audits != 3 || events != 1 {
		t.Fatalf("audit rows %d, member events %d", audits, events)
	}
}

// Cancelling, changing the password and someone else taking the address all end a change.
func TestChangeEmailEnds(t *testing.T) {
	e := newEnv(t)
	verify := func(tok string) resp {
		return e.client().do("POST", "/v1/auth/email/verify", map[string]any{"token": tok})
	}
	start := func(tag string) (*client, string) {
		u, _ := e.signup(tag)
		next := uniqueEmail(t, tag+"-next")
		e.wantStatus("ask", u.do("POST", "/v1/me/email", map[string]any{"email": next, "password": goodPassword}), 200, "")
		return u, next
	}

	u, next := start("cancel")
	e.wantStatus("cancel", u.do("DELETE", "/v1/me/email", nil), 204, "")
	e.wantStatus("cancel twice", u.do("DELETE", "/v1/me/email", nil), 204, "")
	e.wantStatus("cancelled link", verify(e.emailToken(next)), 400, "invalid_token")

	u, next = start("password")
	e.wantStatus("password", u.do("POST", "/v1/me/password", map[string]any{"current_password": goodPassword, "new_password": goodPassword + " new"}), 204, "")
	e.wantStatus("link after a password change", verify(e.emailToken(next)), 400, "invalid_token")

	u, next = start("raced")
	e.wantStatus("someone signs up with it", e.client().do("POST", "/v1/auth/register",
		map[string]any{"email": next, "password": goodPassword, "name": "Racer"}), 200, "")
	if _, err := e.d.DB.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = 'mail.system' AND args->>'to' = $1 AND args->>'subject' = 'Confirm your email'`, next); err != nil {
		t.Fatal(err)
	}
	e.wantStatus("address taken meanwhile", verify(e.emailToken(next)), 409, "email_taken")
	if r := u.do("GET", "/v1/me/email", nil); r.str("email") == next {
		t.Fatalf("moved to a taken address: %s", r.Raw)
	}
}

func TestChangeEmailSecondFactor(t *testing.T) {
	e := newEnv(t)
	u, _ := e.signup("factor")
	secret := u.do("POST", "/v1/auth/totp/setup", nil).str("secret")
	code, _ := totp.GenerateCode(secret, time.Now())
	e.wantStatus("enable", u.do("POST", "/v1/auth/totp/enable", map[string]any{"code": code}), 200, "")
	next := uniqueEmail(t, "factor-next")
	ask := func(code string) resp {
		return u.do("POST", "/v1/me/email", map[string]any{"email": next, "password": goodPassword, "code": code})
	}
	e.wantStatus("no code", ask(""), 403, "mfa_required")
	e.wantStatus("wrong code", ask("000000"), 401, "invalid_code")
	later, _ := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	e.wantStatus("right code", ask(later), 200, "")
}
