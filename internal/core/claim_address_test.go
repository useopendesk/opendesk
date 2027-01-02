package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

// addPasskey gives the signed-in c a passkey and returns what holds it.
func (c *client) addPasskey(name string) *softKey {
	c.e.t.Helper()
	k := newSoftKey(c.e.t)
	begin := c.do("POST", "/v1/me/passkeys/register/begin", map[string]any{})
	r := c.do("POST", "/v1/me/passkeys/register/finish", map[string]any{"passkey_token": begin.str("passkey_token"), "name": name,
		"credential": k.register(optionsOf(c.e.t, begin))})
	if r.Status != 201 {
		c.e.t.Fatalf("add passkey: %d %s", r.Status, r.Raw)
	}
	return k
}

// passkeySignIn signs a new client in with k.
func (e *testEnv) passkeySignIn(k *softKey, count uint32) resp {
	e.t.Helper()
	c := e.client()
	begin := c.do("POST", "/v1/auth/passkey/login/begin", map[string]any{})
	return c.do("POST", "/v1/auth/passkey/login/finish", map[string]any{"passkey_token": begin.str("passkey_token"),
		"credential": k.assert(optionsOf(e.t, begin), count, true)})
}

// resetPassword goes through the emailed reset link and returns the notice that follows.
func (e *testEnv) resetPassword(email, password string) (notice string) {
	e.t.Helper()
	if err := (&forgotWorker{s: e.s}).Work(context.Background(), jobOf(forgotArgs{Email: email})); err != nil {
		e.t.Fatal(err)
	}
	_, text := e.lastMail(email)
	if r := e.client().do("POST", "/v1/auth/password/reset", map[string]any{"token": tokenFromText(text, "/reset?token="), "password": password}); r.Status != 204 {
		e.t.Fatalf("reset: %d %s", r.Status, r.Raw)
	}
	subject, notice := e.lastMail(email)
	if subject != "Your password was reset" {
		e.t.Fatalf("notice: %q", subject)
	}
	return notice
}

// A reset proves the address as an emailed code does: what was set up before anyone had
// confirmed it signs nobody in afterwards, and asks the owner for nothing they do not have.
func TestPasswordResetClaimsAnUnconfirmedAddress(t *testing.T) {
	e := newEnv(t)
	earlier, email := e.signup("claimed")
	key := earlier.addPasskey("Earlier key")
	setup := earlier.do("POST", "/v1/auth/totp/setup", nil)
	code, _ := totp.GenerateCode(setup.str("secret"), time.Now())
	if r := earlier.do("POST", "/v1/auth/totp/enable", map[string]any{"code": code}); r.Status != 200 {
		t.Fatalf("totp: %d %s", r.Status, r.Raw)
	}
	if r := e.passkeySignIn(key, 1); r.Status != 200 {
		t.Fatalf("the passkey before the reset: %d %s", r.Status, r.Raw)
	}
	const password = "the owner picks this 77"
	notice := e.resetPassword(email, password)
	if r := e.passkeySignIn(key, 2); r.Status != 401 {
		t.Errorf("a passkey from before the address was confirmed: %d %s", r.Status, r.Raw)
	}
	if r := earlier.do("GET", "/v1/me", nil); r.Status != 401 {
		t.Errorf("the earlier session: %d", r.Status)
	}
	if r := e.client().do("POST", "/v1/auth/login", map[string]any{"email": email, "password": password}); r.str("access_token") == "" {
		t.Errorf("the owner signs in with the new password: %d %s", r.Status, r.Raw)
	}
	if !strings.Contains(notice, "passkeys and authenticator set before then were removed") {
		t.Errorf("notice: %s", notice)
	}
}

// Who confirmed the address keeps their passkeys and second factor over a reset, and the
// notice names the passkeys that still sign in.
func TestPasswordResetKeepsAConfirmedAccount(t *testing.T) {
	e := newEnv(t)
	owner, email := e.signup("kept")
	e.confirm(email)
	key := owner.addPasskey("Work laptop")
	notice := e.resetPassword(email, "the owner picks this 77")
	if r := e.passkeySignIn(key, 1); r.Status != 200 {
		t.Errorf("the owner's passkey: %d %s", r.Status, r.Raw)
	}
	if !strings.Contains(notice, "Work laptop") {
		t.Errorf("the notice does not name the passkey: %s", notice)
	}
}

// A sign-in provider that proves the address of an account without a working password
// claims it the same way.
func TestProviderSignInClaimsAnUnconfirmedAddress(t *testing.T) {
	e := newEnv(t)
	earlier, email := e.signup("provider")
	key := earlier.addPasskey("Earlier key")
	if _, err := e.d.DB.Pool.Exec(context.Background(), `UPDATE users SET password_expires_at = now() - interval '1 hour' WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	id := &fedIdentity{Provider: "google", Issuer: "https://accounts.google.com", Subject: "sub-" + email, Email: email, EmailVerified: true, Name: "Owner"}
	if code, errCode := e.s.resolveIdentity(context.Background(), id, "/inbox", "", reqInfo{}); code == "" || errCode != "" {
		t.Fatalf("provider sign-in: %q", errCode)
	}
	if r := e.passkeySignIn(key, 1); r.Status != 401 {
		t.Errorf("a passkey from before the address was confirmed: %d %s", r.Status, r.Raw)
	}
	if r := earlier.do("GET", "/v1/me", nil); r.Status != 401 {
		t.Errorf("the earlier session: %d", r.Status)
	}
}
