package core

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/config"
	"github.com/useopendesk/opendesk/internal/crypto"
)

var sixDigits = regexp.MustCompile(`(?m)^\d{6}$`)

func emailSignInOn(c *config.Config) { c.EmailSignIn = true }

// askEmailCode starts an email sign-in and does the worker's part. It returns the session,
// and the code and link of the email, empty when none went out.
func (c *client) askEmailCode(email string) (session, code, link string) {
	c.e.t.Helper()
	r := c.do("POST", "/v1/auth/email-code/start", map[string]any{"email": email, "redirect_to": "/inbox"})
	if r.Status != 200 {
		c.e.t.Fatalf("start: %d %s", r.Status, r.Raw)
	}
	session = r.str("session")
	ctx := context.Background()
	args := emailCodeArgs{}
	if err := c.e.d.DB.Pool.QueryRow(ctx, `SELECT id FROM email_sign_ins WHERE session_hash = $1`, crypto.HashToken(session)).Scan(&args.ID); err != nil {
		c.e.t.Fatal(err)
	}
	if err := (&emailCodeWorker{s: c.e.s}).Work(ctx, &river.Job[emailCodeArgs]{Args: args}); err != nil {
		c.e.t.Fatal(err)
	}
	var made bool
	if err := c.e.d.DB.Pool.QueryRow(ctx, `SELECT code_hash IS NOT NULL FROM email_sign_ins WHERE id = $1`, args.ID).Scan(&made); err != nil {
		c.e.t.Fatal(err)
	}
	if !made {
		return session, "", ""
	}
	_, text := c.e.lastMail(strings.ToLower(email))
	return session, sixDigits.FindString(text), tokenFromText(text, "/auth/email#")
}

func (e *testEnv) confirm(email string) {
	e.t.Helper()
	if _, err := e.d.DB.Pool.Exec(context.Background(), `UPDATE users SET email_verified_at = now() WHERE email = $1`, email); err != nil {
		e.t.Fatal(err)
	}
}

// otherCode is a six-digit code that is not code.
func otherCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestEmailCodeSignsIn(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	_, email := e.signup("ada")
	e.confirm(email)

	c := e.client()
	session, code, link := c.askEmailCode(strings.ToUpper(email))
	if code == "" || link == "" {
		t.Fatalf("mail: code %q link %q", code, link)
	}
	if r := e.client().do("POST", "/v1/auth/email-code/verify", map[string]any{"session": "someone-elses", "code": code}); r.str("code") != "code_expired" {
		t.Fatalf("a code without its session: %d %s", r.Status, r.Raw)
	}
	if r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": otherCode(code)}); r.Status != 400 || r.str("code") != "invalid_code" {
		t.Fatalf("wrong code: %d %s", r.Status, r.Raw)
	}
	r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": code[:3] + " " + code[3:]})
	if r.Status != 200 || r.str("access_token") == "" || r.str("user", "email") != email || r.str("redirect_to") != "/inbox" {
		t.Fatalf("right code: %d %s", r.Status, r.Raw)
	}
	for _, body := range []map[string]any{{"session": session, "code": code}, {"link": link}} {
		if r := c.do("POST", "/v1/auth/email-code/verify", body); r.str("code") != "code_expired" {
			t.Fatalf("used twice: %d %s", r.Status, r.Raw)
		}
	}
	// The password still works: the address was confirmed, so nothing was taken away.
	if r := e.client().do("POST", "/v1/auth/login", map[string]any{"email": email, "password": goodPassword}); r.str("access_token") == "" {
		t.Fatalf("password after a code: %d %s", r.Status, r.Raw)
	}
}

func TestEmailLinkSignsInAnywhere(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	_, email := e.signup("lin")
	e.confirm(email)
	_, _, link := e.client().askEmailCode(email)
	if r := e.client().do("POST", "/v1/auth/email-code/verify", map[string]any{"link": link}); r.str("access_token") == "" {
		t.Fatalf("link: %d %s", r.Status, r.Raw)
	}
}

func TestEmailCodeStopsGuesses(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	_, email := e.signup("gus")
	c := e.client()
	session, code, _ := c.askEmailCode(email)
	for i := range codeAttempts {
		if r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": otherCode(code)}); r.str("code") != "invalid_code" {
			t.Fatalf("guess %d: %d %s", i, r.Status, r.Raw)
		}
	}
	if r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": code}); r.str("code") != "code_expired" {
		t.Fatalf("the right code after too many wrong ones: %d %s", r.Status, r.Raw)
	}
}

func TestEmailCodeAsksForTheSecondFactor(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	_, email := e.signup("tia")
	e.confirm(email)
	if _, err := e.d.DB.Pool.Exec(context.Background(), `UPDATE users SET totp_enabled = true WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	c := e.client()
	session, code, _ := c.askEmailCode(email)
	r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": code})
	if r.Body["mfa_required"] != true || r.str("access_token") != "" {
		t.Fatalf("two-factor account: %d %s", r.Status, r.Raw)
	}
}

func TestEmailCodeOpensAnAccount(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	email := uniqueEmail(t, "nova")
	c := e.client()
	session, code, _ := c.askEmailCode(email)
	r := c.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": code})
	token := r.str("signup_token")
	if r.Body["signup_required"] != true || token == "" || r.str("email") != email || r.str("access_token") != "" {
		t.Fatalf("new address: %d %s", r.Status, r.Raw)
	}
	if r := c.do("POST", "/v1/auth/email-code/register", map[string]any{"signup_token": token, "name": "see https://spam.example"}); r.str("code") != "invalid_name" {
		t.Fatalf("a link for a name: %d %s", r.Status, r.Raw)
	}
	r = c.do("POST", "/v1/auth/email-code/register", map[string]any{"signup_token": token, "name": "Nova Ito"})
	user, _ := r.Body["user"].(map[string]any)
	if r.str("access_token") == "" || user["email"] != email || user["email_verified"] != true || user["name"] != "Nova Ito" {
		t.Fatalf("register: %d %s", r.Status, r.Raw)
	}
	if r := c.do("POST", "/v1/auth/email-code/register", map[string]any{"signup_token": token, "name": "Again"}); r.str("code") != "code_expired" {
		t.Fatalf("token used twice: %d %s", r.Status, r.Raw)
	}
}

func TestEmailCodeRespectsClosedSignup(t *testing.T) {
	e := newEnv(t, emailSignInOn, func(c *config.Config) { c.SignupEnabled = false })
	// The endpoint says nothing, and no email goes out.
	if _, code, _ := e.client().askEmailCode(uniqueEmail(t, "shut")); code != "" {
		t.Fatal("a stranger was sent a code while sign-up is closed")
	}
	off := newEnv(t)
	if r := off.client().do("POST", "/v1/auth/email-code/start", map[string]any{"email": uniqueEmail(t, "off")}); r.str("code") != "email_sign_in_off" {
		t.Fatalf("off: %d %s", r.Status, r.Raw)
	}
}

// Someone else may have signed up with an address before its owner did.
func TestEmailCodeTakesBackAnUnconfirmedAddress(t *testing.T) {
	e := newEnv(t, emailSignInOn)
	squatter, email := e.signup("vic")
	owner := e.client()
	session, code, _ := owner.askEmailCode(email)
	r := owner.do("POST", "/v1/auth/email-code/verify", map[string]any{"session": session, "code": code})
	if r.str("access_token") == "" {
		t.Fatalf("owner: %d %s", r.Status, r.Raw)
	}
	if r := squatter.do("GET", "/v1/me", nil); r.Status != 401 {
		t.Fatalf("the earlier session still works: %d", r.Status)
	}
	if r := e.client().do("POST", "/v1/auth/login", map[string]any{"email": email, "password": goodPassword}); r.Status != 401 {
		t.Fatalf("the earlier password still works: %d %s", r.Status, r.Raw)
	}
	if subject, _ := e.lastMail(email); subject != "Your email address was confirmed" {
		t.Fatalf("no security notice, last mail: %q", subject)
	}
}
